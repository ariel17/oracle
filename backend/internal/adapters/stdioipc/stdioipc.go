// Package stdioipc is the temporary transport between Electron and the
// backend: newline-delimited JSON over stdin/stdout. It exists so the
// scaffold can prove the process lifecycle end to end; issue #6 replaces it
// with the localhost WebSocket.
package stdioipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/ariel17/oracle/backend/internal/core"
)

// Message types.
const (
	TypeReady = "ready"
	TypePing  = "ping"
	TypePong  = "pong"
	TypeError = "error"
)

// Message is one line of the protocol.
type Message struct {
	Type    string `json:"type"`
	ID      string `json:"id,omitempty"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Handle returns the reply to a single incoming line.
func Handle(line []byte) Message {
	var in Message
	if err := json.Unmarshal(line, &in); err != nil {
		return Message{Type: TypeError, Error: "invalid json"}
	}
	switch in.Type {
	case TypePing:
		return Message{Type: TypePong, ID: in.ID}
	default:
		return Message{Type: TypeError, ID: in.ID, Error: fmt.Sprintf("unknown message type %q", in.Type)}
	}
}

// Serve announces readiness on w, then answers every line read from r until
// r reaches EOF (the parent process went away) or ctx is cancelled.
//
// The reading goroutine is owned by Serve: it ends when r is exhausted. If
// ctx is cancelled first, Serve returns and the process is expected to exit,
// which closes r.
func Serve(ctx context.Context, r io.Reader, w io.Writer, status core.Status) error {
	enc := json.NewEncoder(w)
	var mu sync.Mutex
	write := func(m Message) error {
		mu.Lock()
		defer mu.Unlock()
		if err := enc.Encode(m); err != nil {
			return fmt.Errorf("write %s: %w", m.Type, err)
		}
		return nil
	}

	if err := write(Message{Type: TypeReady, Version: status.Version}); err != nil {
		return err
	}

	lines := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			line := append([]byte(nil), sc.Bytes()...)
			select {
			case lines <- line:
			case <-ctx.Done():
				return
			}
		}
		readErr <- sc.Err()
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case line, ok := <-lines:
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
			if len(line) == 0 {
				continue
			}
			if err := write(Handle(line)); err != nil {
				return err
			}
		}
	}
}
