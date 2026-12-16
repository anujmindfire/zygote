// Package journal provides effects.
package journal

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// SchedulerMode defines how concurrent effects are coordinated during replay.
type SchedulerMode int

const (
	// SchedulerStrict coordinates concurrent actors to follow the exact recorded
	// interleaving schedule. Actors wait for their turn according to the recorded sequence.
	SchedulerStrict SchedulerMode = iota

	// SchedulerRelaxed substitutes effects from each actor's independent stream
	// without coordinating interleaving between actors.
	SchedulerRelaxed
)

// normalizeActor returns a standard canonical actor name. Empty strings default to "default".
func normalizeActor(actor string) string {
	if actor == "" {
		return "default"
	}
	return actor
}

// Recorder maintains an append-only log of non-deterministic effects.
type Recorder struct {
	mu        sync.Mutex
	entries   []Entry
	seq       int
	actorSeqs map[string]int
}

// NewRecorder initializes a new empty recorder.
func NewRecorder() *Recorder {
	return &Recorder{
		entries:   make([]Entry, 0),
		seq:       0,
		actorSeqs: make(map[string]int),
	}
}

// NewRecorderFrom initializes a recorder pre-populated with an existing prefix of entries.
// Subsequent recorded effects continue numbering from len(prefix).
func NewRecorderFrom(prefix []Entry) *Recorder {
	entries := make([]Entry, len(prefix))
	actorSeqs := make(map[string]int)
	for i, e := range prefix {
		e.Value = append([]byte(nil), e.Value...)
		e.Chunks = cloneChunks(e.Chunks)
		entries[i] = e

		norm := normalizeActor(e.Actor)
		if e.ActorSeq >= actorSeqs[norm] {
			actorSeqs[norm] = e.ActorSeq + 1
		} else {
			actorSeqs[norm]++
		}
	}
	return &Recorder{
		entries:   entries,
		seq:       len(entries),
		actorSeqs: actorSeqs,
	}
}

// Record invokes the provided function and, if successful, logs the result.
// Fulfills FR-2.5: A failed effect aborts the recording and is not logged.
func (r *Recorder) Record(op, key string, fn func() ([]byte, error)) ([]byte, error) {
	return r.RecordWithActor("", op, key, fn)
}

// RecordWithActor invokes the function and logs the result under a specific actor/thread identifier.
// Fulfills FR-8.6 and OD-4 for multi-actor interleaved effect tracking.
func (r *Recorder) RecordWithActor(actor, op, key string, fn func() ([]byte, error)) ([]byte, error) {
	val, _, err := r.RecordChunksWithActor(actor, op, key, func() ([]byte, []int, error) {
		v, err := fn()
		return v, nil, err
	})
	return val, err
}

// RecordChunks records an effect whose value was streamed, keeping the chunk sizes as metadata (FR-2.8).
func (r *Recorder) RecordChunks(op, key string, fn func() ([]byte, []int, error)) ([]byte, []int, error) {
	return r.RecordChunksWithActor("", op, key, fn)
}

// RecordChunksWithActor records a streamed effect under a specific actor/thread identifier (FR-2.8, FR-8.6, OD-4).
func (r *Recorder) RecordChunksWithActor(actor, op, key string, fn func() ([]byte, []int, error)) ([]byte, []int, error) {
	val, chunks, err := fn()
	if err != nil {
		return nil, nil, err
	}
	if err := ValidateChunks(chunks, len(val)); err != nil {
		return nil, nil, fmt.Errorf("invalid chunks for %s %q: %w", op, key, err)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	norm := normalizeActor(actor)
	actorSeq := r.actorSeqs[norm]
	r.actorSeqs[norm]++

	entry := Entry{
		Seq:      r.seq,
		Actor:    actor,
		ActorSeq: actorSeq,
		Op:       op,
		Key:      key,
		Value:    val,
		Chunks:   cloneChunks(chunks),
	}
	r.entries = append(r.entries, entry)
	r.seq++

	return val, chunks, nil
}

func cloneChunks(chunks []int) []int {
	if len(chunks) == 0 {
		return nil
	}
	return append([]int(nil), chunks...)
}

// Len returns the number of recorded effects in O(1) time without copying the log.
func (r *Recorder) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}

// Entries returns a copy of the recorded effect log.
func (r *Recorder) Entries() []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]Entry, len(r.entries))
	copy(out, r.entries)
	for i := range out {
		out[i].Chunks = cloneChunks(out[i].Chunks)
	}
	return out
}

// Truncate discards recorded effects at index >= n and resets the sequence counters (FR-3.6).
func (r *Recorder) Truncate(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n < 0 {
		n = 0
	}
	if n < len(r.entries) {
		r.entries = r.entries[:n]
		r.seq = n
		actorSeqs := make(map[string]int)
		for _, e := range r.entries {
			norm := normalizeActor(e.Actor)
			if e.ActorSeq >= actorSeqs[norm] {
				actorSeqs[norm] = e.ActorSeq + 1
			} else {
				actorSeqs[norm]++
			}
		}
		r.actorSeqs = actorSeqs
	}
}

// ActorEntries returns a copy of the recorded effect log for a specific actor.
func (r *Recorder) ActorEntries(actor string) []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()

	norm := normalizeActor(actor)
	var out []Entry
	for _, e := range r.entries {
		if normalizeActor(e.Actor) == norm {
			e.Chunks = cloneChunks(e.Chunks)
			out = append(out, e)
		}
	}
	return out
}

// Schedule returns the recorded interleaving sequence of actors.
func (r *Recorder) Schedule() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]string, len(r.entries))
	for i, e := range r.entries {
		out[i] = normalizeActor(e.Actor)
	}
	return out
}

// Actors returns all distinct actors observed during recording.
func (r *Recorder) Actors() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	seen := make(map[string]bool)
	var out []string
	for _, e := range r.entries {
		norm := normalizeActor(e.Actor)
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out
}

// Resolver loads the value an entry references by value_ref.
type Resolver func(Entry) ([]byte, error)

// ReplayOption configures a Replayer.
type ReplayOption func(*Replayer)

// WithResolver supplies the resolver used for entries that reference their value by hash.
func WithResolver(fn Resolver) ReplayOption {
	return func(r *Replayer) {
		r.resolve = fn
	}
}

// Replayer strictly substitutes recorded effects for live execution.
// Supports deterministic replay scheduling across concurrent actors (FR-8.6, OD-4).
type Replayer struct {
	mu            sync.Mutex
	entries       []Entry
	actorStreams  map[string][]Entry
	actorPos      map[string]int
	schedule      []string
	globalPos     int
	step          int
	mode          SchedulerMode
	timeout       time.Duration
	wakeCh        chan struct{}
	closed        bool
	divergenceErr error
	resolve       Resolver
}

// NewReplayer initializes a replayer with a pre-recorded log.
func NewReplayer(entries []Entry, opts ...ReplayOption) *Replayer {
	cloned := make([]Entry, len(entries))
	copy(cloned, entries)

	r := &Replayer{
		entries:      cloned,
		actorStreams: make(map[string][]Entry),
		actorPos:     make(map[string]int),
		schedule:     make([]string, len(cloned)),
		wakeCh:       make(chan struct{}),
		mode:         SchedulerStrict,
		timeout:      5 * time.Second,
	}

	for i, e := range cloned {
		norm := normalizeActor(e.Actor)
		r.actorStreams[norm] = append(r.actorStreams[norm], e)
		r.schedule[i] = norm
	}

	for _, opt := range opts {
		opt(r)
	}
	return r
}

// SetStep updates the current step number for divergence reporting.
func (r *Replayer) SetStep(step int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.step = step
}

// Substitute replaces the recorded value for the effect with sequence seq in memory (FR-5.7).
// If the effect had streaming chunks (FR-2.8) or a CAS value_ref (FR-2.9), they are cleared.
// Returns an error if the sequence number is not found.
func (r *Replayer) Substitute(seq int, val []byte) error {
	if seq < 0 {
		return fmt.Errorf("invalid effect sequence %d", seq)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	var valCopy []byte
	if val == nil {
		valCopy = []byte{}
	} else {
		valCopy = append([]byte(nil), val...)
	}

	found := false
	for i := range r.entries {
		if r.entries[i].Seq == seq {
			r.entries[i].Value = valCopy
			r.entries[i].ValueRef = ""
			r.entries[i].ValueSize = 0
			r.entries[i].Chunks = nil
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("effect sequence %d not found in recording", seq)
	}

	for actor, stream := range r.actorStreams {
		for i := range stream {
			if stream[i].Seq == seq {
				stream[i].Value = valCopy
				stream[i].ValueRef = ""
				stream[i].ValueSize = 0
				stream[i].Chunks = nil
				r.actorStreams[actor] = stream
				break
			}
		}
	}

	return nil
}

// SetSchedulerMode sets the replay scheduler mode (Strict or Relaxed).
func (r *Replayer) SetSchedulerMode(mode SchedulerMode) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.mode = mode
}

// SetTimeout sets the maximum duration to wait for an actor's turn in the interleaving schedule.
func (r *Replayer) SetTimeout(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.timeout = d
}

// Close aborts waiting actors and closes the replayer.
func (r *Replayer) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.broadcast()
}

func (r *Replayer) broadcast() {
	close(r.wakeCh)
	r.wakeCh = make(chan struct{})
}

// Replay returns the recorded value for the requested operation for the default actor.
// Fulfills FR-2.2: The underlying effect function is never invoked.
// Fulfills FR-2.3 and FR-2.4: Mismatches and exhaustion return DivergenceError.
func (r *Replayer) Replay(op, key string) ([]byte, error) {
	val, _, err := r.ReplayChunksWithActor("", op, key)
	return val, err
}

// ReplayWithActor returns the recorded value for the requested operation for a specific actor.
// In SchedulerStrict mode, coordinates with the deterministic interleaving schedule (FR-8.6, OD-4).
func (r *Replayer) ReplayWithActor(actor, op, key string) ([]byte, error) {
	val, _, err := r.ReplayChunksWithActor(actor, op, key)
	return val, err
}

// ReplayChunks replays an effect and also returns the recorded chunk sizes, nil when it was not streamed.
func (r *Replayer) ReplayChunks(op, key string) ([]byte, []int, error) {
	return r.ReplayChunksWithActor("", op, key)
}

// ReplayChunksWithActor replays an effect for a specific actor and returns the recorded chunk sizes.
func (r *Replayer) ReplayChunksWithActor(actor, op, key string) ([]byte, []int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	norm := normalizeActor(actor)

	if r.closed {
		return nil, nil, errors.New("replayer is closed")
	}
	if r.divergenceErr != nil {
		return nil, nil, r.divergenceErr
	}

	stream := r.actorStreams[norm]
	pos := r.actorPos[norm]

	if pos >= len(stream) {
		return nil, nil, &DivergenceError{
			Class:   ClassExhausted,
			Message: "run wants more effects than recorded",
			Step:    r.step,
		}
	}

	if r.mode == SchedulerStrict {
		// Wait until it is this actor's turn according to the recorded interleaving schedule.
		// Lazily allocate at most one timer when waiting is actually needed, keeping the
		// uncontended fast path allocation-free and avoiding timer leaks on busy wakeups.
		var timer *time.Timer
		var timerCh <-chan time.Time
		for r.globalPos < len(r.schedule) && r.schedule[r.globalPos] != norm {
			if r.closed {
				return nil, nil, errors.New("replayer is closed")
			}
			if r.divergenceErr != nil {
				return nil, nil, r.divergenceErr
			}
			if timer == nil && r.timeout > 0 {
				timer = time.NewTimer(r.timeout)
				defer timer.Stop()
				timerCh = timer.C
			}

			wakeCh := r.wakeCh
			r.mu.Unlock()

			select {
			case <-wakeCh:
				r.mu.Lock()
			case <-timerCh:
				r.mu.Lock()
				if r.closed {
					return nil, nil, errors.New("replayer is closed")
				}
				if r.divergenceErr != nil {
					return nil, nil, r.divergenceErr
				}
				if r.globalPos < len(r.schedule) && r.schedule[r.globalPos] != norm {
					err := &DivergenceError{
						Class:   ClassEffectMismatch,
						Message: fmt.Sprintf("timed out waiting for actor %q turn in interleaving schedule (turn %d is %q)", actor, r.globalPos, r.schedule[r.globalPos]),
						Step:    r.step,
					}
					r.divergenceErr = err
					r.broadcast()
					return nil, nil, err
				}
			}
		}

		if r.closed {
			return nil, nil, errors.New("replayer is closed")
		}
		if r.divergenceErr != nil {
			return nil, nil, r.divergenceErr
		}

		if r.globalPos >= len(r.schedule) {
			return nil, nil, &DivergenceError{
				Class:   ClassExhausted,
				Message: "run wants more effects than recorded",
				Step:    r.step,
			}
		}
	}

	// Verify the effect against the actor's stream
	entry := stream[pos]
	if entry.Op != op || entry.Key != key {
		err := &DivergenceError{
			Class:   ClassEffectMismatch,
			Message: "different op/key requested than recorded",
			Step:    r.step,
		}
		r.divergenceErr = err
		r.broadcast()
		return nil, nil, err
	}

	val, err := r.value(entry)
	if err != nil {
		return nil, nil, err
	}

	r.actorPos[norm]++
	if r.mode == SchedulerStrict {
		r.globalPos++
		r.broadcast()
	}

	return val, cloneChunks(entry.Chunks), nil
}

func (r *Replayer) value(entry Entry) ([]byte, error) {
	if entry.ValueRef == "" {
		if entry.Value == nil {
			return []byte{}, nil
		}
		return entry.Value, nil
	}
	if len(entry.Value) > 0 {
		return nil, r.missing("effect carries both value and value_ref")
	}
	if r.resolve == nil {
		return nil, r.missing("effect references value " + entry.ValueRef + " but no resolver is configured")
	}
	val, err := r.resolve(entry)
	if err != nil {
		return nil, r.missing(err.Error())
	}
	return val, nil
}

func (r *Replayer) missing(msg string) error {
	return &DivergenceError{Class: ClassMissingObject, Message: msg, Step: r.step}
}

// Len returns the total number of recorded effects in the replayer's log in O(1) time.
func (r *Replayer) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}

// Consumed returns the total number of recorded effects replayed so far.
func (r *Replayer) Consumed() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.globalPos
}

// Schedule returns the recorded interleaving sequence of actors.
func (r *Replayer) Schedule() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]string, len(r.schedule))
	copy(out, r.schedule)
	return out
}

// Actors returns all distinct actors in the replayer's log.
func (r *Replayer) Actors() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	seen := make(map[string]bool)
	var out []string
	for _, a := range r.schedule {
		if !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	return out
}

// ActorEntries returns a copy of the recorded effect log for a specific actor.
func (r *Replayer) ActorEntries(actor string) []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()

	norm := normalizeActor(actor)
	stream := r.actorStreams[norm]
	out := make([]Entry, len(stream))
	copy(out, stream)
	for i := range out {
		out[i].Chunks = cloneChunks(out[i].Chunks)
	}
	return out
}
