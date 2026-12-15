package harness

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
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
	in      io.Reader
	out     io.Writer
	outMu   sync.Mutex
	handler Handler
}

// NewServer creates a new JSON-RPC stdio server.
func NewServer(in io.Reader, out io.Writer, handler Handler) *Server {
	return &Server{
		in:      in,
		out:     out,
		handler: handler,
	}
}

// Serve reads line-by-line from the input and dispatches valid JSON-RPC 2.0 requests
// onto per-actor FIFO queues so an actor waiting on the strict replay scheduler does
// not block reading requests from other actors. Invalid JSON is echoed to os.Stderr.
func (s *Server) Serve() error {
	linesCh := make(chan []byte)
	scanErrCh := make(chan error, 1)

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
			linesCh <- cp
		}
		scanErrCh <- scanner.Err()
	}()

	queues := make(map[string]chan *Request)
	var wg sync.WaitGroup
	errCh := make(chan error, 1)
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

			if req.Method == "done" {
				drainQueues()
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

	switch req.Method {
	case "handshake":
		var p HandshakeParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			res.Error = &Error{Code: ErrInvalidParams, Message: "Invalid handshake params"}
		} else {
			v, err := s.handler.Handshake(p.Version)
			if err != nil {
				res.Error = &Error{Code: ErrInternal, Message: err.Error()}
			} else {
				var mode string
				if mr, ok := s.handler.(ModeReporter); ok {
					mode = mr.Mode()
				}
				res.Result = HandshakeResult{Version: v, Mode: mode}
			}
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

	case "fs.read":
		eh, ok := s.handler.(ExtendedHandler)
		if !ok {
			res.Error = &Error{Code: ErrMethodNotFound, Message: "Handler does not support fs.read"}
			break
		}
		var p FSReadParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			res.Error = &Error{Code: ErrInvalidParams, Message: "Invalid fs.read params"}
		} else {
			data, err := eh.FSRead(p.Path)
			if err != nil {
				res.Error = &Error{Code: ErrInternal, Message: err.Error()}
			} else {
				res.Result = FSReadResult{Data: data}
			}
		}

	case "fs.write":
		eh, ok := s.handler.(ExtendedHandler)
		if !ok {
			res.Error = &Error{Code: ErrMethodNotFound, Message: "Handler does not support fs.write"}
			break
		}
		var p FSWriteParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			res.Error = &Error{Code: ErrInvalidParams, Message: "Invalid fs.write params"}
		} else if err := eh.FSWrite(p.Path, p.Data, p.Mode); err != nil {
			res.Error = &Error{Code: ErrInternal, Message: err.Error()}
		} else {
			res.Result = FSWriteResult{OK: true}
		}

	case "fs.list":
		eh, ok := s.handler.(ExtendedHandler)
		if !ok {
			res.Error = &Error{Code: ErrMethodNotFound, Message: "Handler does not support fs.list"}
			break
		}
		var p FSListParams
		if len(req.Params) > 0 {
			if err := json.Unmarshal(req.Params, &p); err != nil {
				res.Error = &Error{Code: ErrInvalidParams, Message: "Invalid fs.list params"}
				break
			}
		}
		entries, err := eh.FSList(p.Path)
		if err != nil {
			res.Error = &Error{Code: ErrInternal, Message: err.Error()}
		} else {
			res.Result = FSListResult{Entries: entries}
		}

	case "materialise":
		eh, ok := s.handler.(ExtendedHandler)
		if !ok {
			res.Error = &Error{Code: ErrMethodNotFound, Message: "Handler does not support materialise"}
			break
		}
		var p MaterialiseParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			res.Error = &Error{Code: ErrInvalidParams, Message: "Invalid materialise params"}
		} else if err := eh.Materialise(p.Dir); err != nil {
			res.Error = &Error{Code: ErrInternal, Message: err.Error()}
		} else {
			res.Result = MaterialiseResult{OK: true}
		}

	case "done":
		if eh, ok := s.handler.(ExtendedHandler); ok {
			if err := eh.Done(); err != nil {
				return err
			}
		}
		res.Result = DoneResult{OK: true}
		if req.ID != nil {
			out, err := json.Marshal(res)
			if err != nil {
				return err
			}
			s.outMu.Lock()
			_, err = s.out.Write(append(out, '\n'))
			s.outMu.Unlock()
			if err != nil {
				return err
			}
		}
		return errDone

	default:
		res.Error = &Error{Code: ErrMethodNotFound, Message: "Method not found"}
	}

	if req.ID == nil {
		if res.Error != nil {
			return fmt.Errorf("fatal protocol error on notification: %s", res.Error.Message)
		}
		return nil
	}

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
