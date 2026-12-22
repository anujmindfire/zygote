package harness

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
)

var errDone = errors.New("harness session done")

// Handler interface defines how the server responds to JSON-RPC methods.
type Handler interface {
	Handshake(version int) (int, error)
	Effect(op, key string, value []byte) ([]byte, error)
	Step(name string) (*StepResult, error)
}

// ActorHandler extends Handler to support multi-actor effects and nested steps (FR-8.6, FR-3.10).
type ActorHandler interface {
	Handler
	EffectWithActor(actor, op, key string, value []byte) ([]byte, error)
	StepWithActor(actor, name string) (*StepResult, error)
	StepWithParent(actor, name string, parentID *int) (*StepResult, error)
}

// ChunkedHandler is an optional Handler extension that carries streamed chunk sizes with an effect.
type ChunkedHandler interface {
	Handler
	EffectChunks(op, key string, value []byte, chunks []int) ([]byte, []int, error)
}

// ActorChunkedHandler extends Handler to support both multi-actor attribution and streamed chunk sizes.
type ActorChunkedHandler interface {
	Handler
	EffectChunksWithActor(actor, op, key string, value []byte, chunks []int) ([]byte, []int, error)
}

// Server is a JSON-RPC 2.0 server over line-delimited stdio.
type Server struct {
	in               io.Reader
	out              io.Writer
	outMu            sync.Mutex
	handler          Handler
	requireHandshake bool
	handshook        atomic.Bool
}

// NewServer creates a new JSON-RPC stdio server.
func NewServer(in io.Reader, out io.Writer, handler Handler) *Server {
	return &Server{
		in:      in,
		out:     out,
		handler: handler,
	}
}

// SetRequireHandshake configures whether the server enforces a successful
// handshake RPC before accepting any other method (FR-6.3, FR-6.5).
func (s *Server) SetRequireHandshake(required bool) {
	s.requireHandshake = required
}

// Serve reads line-by-line from the input and dispatches valid JSON-RPC 2.0 requests
// onto per-actor FIFO queues so an actor waiting on the strict replay scheduler does
// not block reading requests from other actors. Invalid JSON is echoed to os.Stderr.
func (s *Server) Serve() error {
	linesCh := make(chan []byte)
	scanErrCh := make(chan error, 1)
	stopCh := make(chan struct{})
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			close(stopCh)
			if closer, ok := s.handler.(interface{ Close() }); ok {
				closer.Close()
			}
		})
	}

	go func() {
		defer close(linesCh)
		scanner := bufio.NewScanner(s.in)
		buf := make([]byte, 0, 64*1024)
		scanner.Buffer(buf, 1024*1024*10)
		for scanner.Scan() {
			raw := scanner.Bytes()
			if len(raw) == 0 {
				continue
			}
			cp := make([]byte, len(raw))
			copy(cp, raw)
			select {
			case linesCh <- cp:
			case <-stopCh:
				return
			}
		}
		scanErrCh <- scanner.Err()
	}()

	queues := make(map[string]chan *Request)
	var wg sync.WaitGroup
	errCh := make(chan error, 1)

	drainQueues := func() {
		for actor, ch := range queues {
			close(ch)
			delete(queues, actor)
		}
		wg.Wait()
	}

	dispatch := func(actor string, req *Request) bool {
		ch, ok := queues[actor]
		if !ok {
			ch = make(chan *Request, 64)
			queues[actor] = ch
			wg.Add(1)
			go func(q <-chan *Request) {
				defer wg.Done()
				for {
					select {
					case <-stopCh:
						return
					case r, open := <-q:
						if !open {
							return
						}
						if err := s.handleRequest(r); err != nil {
							select {
							case errCh <- err:
							default:
							}
							stop()
							return
						}
					}
				}
			}(ch)
		}
		select {
		case ch <- req:
			return true
		case <-stopCh:
			return false
		}
	}

	for {
		select {
		case err := <-errCh:
			stop()
			drainQueues()
			if errors.Is(err, errDone) {
				return nil
			}
			return err
		case line, ok := <-linesCh:
			if !ok {
				drainQueues()
				select {
				case err := <-errCh:
					if errors.Is(err, errDone) {
						return nil
					}
					return err
				default:
				}
				return <-scanErrCh
			}

			var req Request
			if err := json.Unmarshal(line, &req); err != nil {
				fmt.Fprintf(os.Stderr, "[Agent] %s\n", string(line))
				continue
			}

			if req.JSONRPC != "2.0" {
				fmt.Fprintf(os.Stderr, "[Agent] %s\n", string(line))
				continue
			}

			if req.Method == "handshake" {
				if err := s.handleRequest(&req); err != nil {
					stop()
					drainQueues()
					return err
				}
				continue
			}

			if req.Method == "done" {
				drainQueues()
				stop()
				select {
				case err := <-errCh:
					if errors.Is(err, errDone) {
						return nil
					}
					return err
				default:
				}
				if err := s.handleRequest(&req); err != nil {
					if errors.Is(err, errDone) {
						return nil
					}
					return err
				}
				continue
			}

			if !dispatch(requestActor(&req), &req) {
				drainQueues()
				select {
				case err := <-errCh:
					if errors.Is(err, errDone) {
						return nil
					}
					return err
				default:
					return nil
				}
			}
		}
	}
}

func requestActor(req *Request) string {
	switch req.Method {
	case "effect":
		var p EffectParams
		if json.Unmarshal(req.Params, &p) == nil {
			if a := p.GetActor(); a != "" {
				return a
			}
		}
	case "step":
		var p StepParams
		if json.Unmarshal(req.Params, &p) == nil {
			if a := p.GetActor(); a != "" {
				return a
			}
		}
	}
	return "default"
}

func (s *Server) handleRequest(req *Request) error {
	res := Response{JSONRPC: "2.0", ID: req.ID}

	if s.requireHandshake && req.Method != "handshake" && !s.handshook.Load() {
		res.Error = &Error{Code: ErrInvalidRequest, Message: fmt.Sprintf("handshake required before %s", req.Method)}
		if req.ID != nil {
			_ = s.sendResponse(res)
		}
		return fmt.Errorf("protocol error (%d): %s", res.Error.Code, res.Error.Message)
	}

	switch req.Method {
	case "handshake":
		var p HandshakeParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			res.Error = &Error{Code: ErrInvalidParams, Message: "Invalid handshake params"}
		} else {
			v, err := s.handler.Handshake(p.Version)
			if err != nil {
				res.Error = &Error{Code: ErrInternal, Message: err.Error()}
				if req.ID != nil {
					_ = s.sendResponse(res)
				}
				return err
			}
			s.handshook.Store(true)
			var mode string
			if mr, ok := s.handler.(ModeReporter); ok {
				mode = mr.Mode()
			}
			res.Result = HandshakeResult{Version: v, Mode: mode}
		}

	case "effect":
		var p EffectParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			res.Error = &Error{Code: ErrInvalidParams, Message: "Invalid effect params"}
		} else {
			actor := p.GetActor()
			ach, hasACH := s.handler.(ActorChunkedHandler)
			ah, hasAH := s.handler.(ActorHandler)
			ch, hasCH := s.handler.(ChunkedHandler)
			handlerMode := func() string {
				if mr, ok := s.handler.(ModeReporter); ok {
					return mr.Mode()
				}
				return ""
			}
			switch {
			case hasACH:
				val, chunks, err := ach.EffectChunksWithActor(actor, p.Op, p.Key, p.Value, p.Chunks)
				if err != nil {
					return err // Fail closed immediately, propagate Go error
				}
				res.Result = EffectResult{Value: val, Chunks: chunks, Mode: handlerMode()}
			case actor != "" && len(p.Chunks) > 0:
				res.Error = &Error{Code: ErrInvalidParams, Message: "Handler does not support actor with chunks"}
			case actor != "":
				if !hasAH {
					res.Error = &Error{Code: ErrInvalidParams, Message: "Handler does not support actor"}
					break
				}
				val, err := ah.EffectWithActor(actor, p.Op, p.Key, p.Value)
				if err != nil {
					return err // Fail closed immediately, propagate Go error
				}
				res.Result = EffectResult{Value: val, Mode: handlerMode()}
			case hasCH:
				val, chunks, err := ch.EffectChunks(p.Op, p.Key, p.Value, p.Chunks)
				if err != nil {
					return err // Fail closed immediately, propagate Go error
				}
				res.Result = EffectResult{Value: val, Chunks: chunks, Mode: handlerMode()}
			case len(p.Chunks) > 0:
				res.Error = &Error{Code: ErrInvalidParams, Message: "Handler does not support chunks"}
			default:
				val, err := s.handler.Effect(p.Op, p.Key, p.Value)
				if err != nil {
					return err // Fail closed immediately, propagate Go error
				}
				res.Result = EffectResult{Value: val, Mode: handlerMode()}
			}
		}

	case "step":
		var p StepParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			res.Error = &Error{Code: ErrInvalidParams, Message: "Invalid step params"}
		} else {
			actor := p.GetActor()
			parentID := p.ParentID
			var result *StepResult
			var err error
			if actor != "" || parentID != nil {
				ah, ok := s.handler.(ActorHandler)
				if !ok {
					res.Error = &Error{Code: ErrInvalidParams, Message: "Handler does not support actor or parent_id"}
					break
				}
				result, err = ah.StepWithParent(actor, p.Name, parentID)
			} else {
				result, err = s.handler.Step(p.Name)
			}
			if err != nil {
				return err // Fail closed immediately, propagate Go error
			}
			res.Result = result
		}

	case "input":
		eh, ok := s.handler.(ExtendedHandler)
		if !ok {
			res.Error = &Error{Code: ErrMethodNotFound, Message: "Handler does not support input"}
			break
		}
		var p InputParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			res.Error = &Error{Code: ErrInvalidParams, Message: "Invalid input params"}
		} else {
			result, err := eh.Input(p.Name, p.Files)
			if err != nil {
				return err
			}
			res.Result = result
		}

	case "fs.read", "fs.write", "fs.list", "materialise":
		if err := s.handleExtendedFS(req, &res); err != nil {
			return err
		}

	case "done":
		if eh, ok := s.handler.(ExtendedHandler); ok {
			if err := eh.Done(); err != nil {
				return err
			}
		}
		res.Result = DoneResult{OK: true}
		if req.ID != nil {
			if err := s.sendResponse(res); err != nil {
				return err
			}
		}
		return errDone

	default:
		res.Error = &Error{Code: ErrMethodNotFound, Message: "Method not found"}
	}

	if res.Error != nil {
		if req.ID != nil {
			_ = s.sendResponse(res)
		}
		return fmt.Errorf("protocol error (%d): %s", res.Error.Code, res.Error.Message)
	}
	if req.ID == nil {
		return nil
	}

	return s.sendResponse(res)
}

func (s *Server) handleExtendedFS(req *Request, res *Response) error {
	eh, ok := s.handler.(ExtendedHandler)
	if !ok {
		res.Error = &Error{Code: ErrMethodNotFound, Message: "Handler does not support " + req.Method}
		return nil
	}
	fail := func(code int, msg string, err error) error {
		res.Error = &Error{Code: code, Message: msg}
		if req.ID != nil {
			_ = s.sendResponse(*res)
		}
		return err
	}

	switch req.Method {
	case "fs.read":
		var p FSReadParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return fail(ErrInvalidParams, "Invalid fs.read params", fmt.Errorf("invalid fs.read params: %w", err))
		}
		data, err := eh.FSRead(p.Path)
		if err != nil {
			return fail(ErrInternal, err.Error(), err)
		}
		res.Result = FSReadResult{Data: data}

	case "fs.write":
		var p FSWriteParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return fail(ErrInvalidParams, "Invalid fs.write params", fmt.Errorf("invalid fs.write params: %w", err))
		}
		if err := eh.FSWrite(p.Path, p.Data, p.Mode); err != nil {
			return fail(ErrInternal, err.Error(), err)
		}
		res.Result = FSWriteResult{OK: true}

	case "fs.list":
		var p FSListParams
		if len(req.Params) > 0 {
			if err := json.Unmarshal(req.Params, &p); err != nil {
				return fail(ErrInvalidParams, "Invalid fs.list params", fmt.Errorf("invalid fs.list params: %w", err))
			}
		}
		entries, err := eh.FSList(p.Path)
		if err != nil {
			return fail(ErrInternal, err.Error(), err)
		}
		res.Result = FSListResult{Entries: entries}

	case "materialise":
		var p MaterialiseParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return fail(ErrInvalidParams, "Invalid materialise params", fmt.Errorf("invalid materialise params: %w", err))
		}
		if err := eh.Materialise(p.Dir); err != nil {
			return fail(ErrInternal, err.Error(), err)
		}
		res.Result = MaterialiseResult{OK: true}
	}
	return nil
}

func (s *Server) sendResponse(res Response) error {
	out, err := json.Marshal(res)
	if err != nil {
		return err
	}
	out = append(out, '\n')

	s.outMu.Lock()
	defer s.outMu.Unlock()
	_, err = s.out.Write(out)
	return err
}
