// Package stdioipc is the transport between Electron and the backend:
// length-prefixed frames over the backend's stdin and stdout (decision 0003,
// docs/ipc.md). JSON frames carry control messages; audio frames carry PCM.
// stdout is reserved for frames; logs go to stderr.
package stdioipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/ariel17/oracle/backend/internal/core"
	"github.com/ariel17/oracle/backend/internal/ports"
)

// Message types.
const (
	TypeReady      = "ready"
	TypePing       = "ping"
	TypePong       = "pong"
	TypeAudioStats = "audio_stats"
	TypeError      = "error"
	TypeBargeIn    = "barge_in"
)

// Message is the envelope of every JSON frame.
type Message struct {
	Type     string          `json:"type"`
	ID       string          `json:"id,omitempty"`
	Payload  json.RawMessage `json:"payload,omitempty"`
	Error    string          `json:"error,omitempty"`
	Version  string          `json:"version,omitempty"`  // ready only
	Protocol int             `json:"protocol,omitempty"` // ready only
}

// BargeIn is the payload of a barge_in message: the app already muted TTS
// locally (#27) and reports where, and how long the cut took.
type BargeIn struct {
	Generation int     `json:"generation"`
	Sentence   int     `json:"sentence"`
	Word       int     `json:"word"`
	Playing    bool    `json:"playing"` // false: voice while nothing was playing
	CutMs      float64 `json:"cutMs"`   // voice onset to TTS muted, measured in the app
}

// AudioStats is the payload of an audio_stats reply.
type AudioStats struct {
	Frames  uint64 `json:"frames"`
	Samples uint64 `json:"samples"`
	Gaps    uint64 `json:"gaps"` // missing sequence numbers within a stream
}

// Server answers frames from the app.
type Server struct {
	status core.Status

	mu      sync.Mutex
	w       io.Writer
	stats   AudioStats
	lastSeq map[uint32]uint32
	metrics ports.Metrics
	routes  map[string]Route
}

// Route handles one message type registered with On. It returns the reply
// to send, if any.
type Route func(Message) (Message, bool)

// NewServer returns a server that writes frames to w.
// metrics may be nil.
func NewServer(w io.Writer, status core.Status, metrics ports.Metrics) *Server {
	if metrics == nil {
		metrics = ports.NoopMetrics{}
	}
	return &Server{w: w, status: status, lastSeq: map[uint32]uint32{}, metrics: metrics, routes: map[string]Route{}}
}

// On registers a handler for a message type the server doesn't know, such
// as the session messages (#28). Register before Serve reads frames.
func (s *Server) On(typ string, fn Route) {
	s.routes[typ] = fn
}

// Send writes a JSON message. Safe for concurrent use.
func (s *Server) Send(m Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("encode %s: %w", m.Type, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return WriteFrame(s.w, Frame{Kind: KindJSON, Payload: b})
}

// Handle processes one frame and returns the reply to send, if any.
func (s *Server) Handle(f Frame) (Message, bool) {
	switch f.Kind {
	case KindJSON:
		var in Message
		if err := json.Unmarshal(f.Payload, &in); err != nil {
			return Message{Type: TypeError, Error: "invalid json"}, true
		}
		switch in.Type {
		case TypePing:
			return Message{Type: TypePong, ID: in.ID}, true
		case TypeAudioStats:
			s.mu.Lock()
			b, _ := json.Marshal(s.stats)
			s.mu.Unlock()
			return Message{Type: TypeAudioStats, ID: in.ID, Payload: b}, true
		case TypeBargeIn:
			var b BargeIn
			if err := json.Unmarshal(in.Payload, &b); err != nil {
				return Message{Type: TypeError, ID: in.ID, Error: "invalid barge_in payload"}, true
			}
			s.recordBargeIn(b)
			return Message{}, false
		default:
			if fn, ok := s.routes[in.Type]; ok {
				return fn(in)
			}
			return Message{Type: TypeError, ID: in.ID, Error: fmt.Sprintf("unknown message type %q", in.Type)}, true
		}
	case KindAudio:
		a, err := DecodeAudio(f.Payload)
		if err != nil {
			return Message{Type: TypeError, Error: err.Error()}, true
		}
		s.recordAudio(a)
		return Message{}, false
	default:
		return Message{Type: TypeError, Error: fmt.Sprintf("unknown frame kind 0x%02x", f.Kind)}, true
	}
}

// recordBargeIn records NFR-01 when something was playing. Handing the
// position to the orchestrator comes with session wiring (#28).
func (s *Server) recordBargeIn(b BargeIn) {
	if b.Playing && b.CutMs >= 0 {
		s.metrics.Record(context.Background(), ports.MetricBargeInCut, b.CutMs/1000)
	}
}

func (s *Server) recordAudio(a AudioFrame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	last, seen := s.lastSeq[a.Stream]
	if !seen {
		s.metrics.Add(context.Background(), ports.MetricAudioUtterances, 1)
	}
	if seen && a.Seq > last+1 {
		gaps := uint64(a.Seq - last - 1)
		s.stats.Gaps += gaps
		s.metrics.Add(context.Background(), ports.MetricAudioGaps, int64(gaps))
	}
	s.lastSeq[a.Stream] = a.Seq
	s.stats.Frames++
	s.stats.Samples += uint64(len(a.PCM) / 2)
	if a.SampleRate > 0 {
		s.metrics.Record(context.Background(), ports.MetricAudioFrame, float64(len(a.PCM)/2)/float64(a.SampleRate))
	}
}

// Serve announces readiness, then answers frames read from r until r ends
// (the app went away) or ctx is cancelled.
//
// The reading goroutine ends when r is exhausted. If ctx is cancelled first,
// Serve returns and the process is expected to exit, which closes r.
//
// setup, if given, runs before the ready message, to register routes.
func Serve(ctx context.Context, r io.Reader, w io.Writer, status core.Status, metrics ports.Metrics, setup ...func(*Server)) error {
	s := NewServer(w, status, metrics)
	for _, fn := range setup {
		fn(s)
	}
	if err := s.Send(Message{Type: TypeReady, Version: status.Version, Protocol: ProtocolVersion}); err != nil {
		return err
	}

	frames := make(chan Frame)
	readErr := make(chan error, 1)
	go func() {
		defer close(frames)
		for {
			f, err := ReadFrame(r)
			if err != nil {
				readErr <- err
				return
			}
			select {
			case frames <- f:
			case <-ctx.Done():
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case f, ok := <-frames:
			if !ok {
				select {
				case err := <-readErr:
					if err != nil && !errors.Is(err, io.EOF) {
						return fmt.Errorf("read stdin: %w", err)
					}
				default:
				}
				return nil
			}
			if reply, ok := s.Handle(f); ok {
				if err := s.Send(reply); err != nil {
					return err
				}
			}
		}
	}
}
