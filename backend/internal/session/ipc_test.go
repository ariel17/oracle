package session

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/adapters/replay"
	"github.com/ariel17/oracle/backend/internal/adapters/stdioipc"
	"github.com/ariel17/oracle/backend/internal/adapters/sysclock"
	"github.com/ariel17/oracle/backend/internal/core"
	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/ports/fakes"
)

func TestRegisterRoutesSessionMessages(t *testing.T) {
	src := fakes.NewSpecSource()
	src.Add(ports.SpecRef{Source: domain.SourceFile, Path: "/s.md"}, "S", specMD)
	var out syncBuffer
	srv := stdioipc.NewServer(&out, core.NewStatus("t"), nil)
	m := Register(srv, context.Background(), func(emit Emit) *Manager {
		return New(Deps{Source: src, LLM: &replay.LLM{Default: explanation}, Clock: sysclock.Clock{}, WordsPerMinute: 30, Window: 10 * time.Millisecond}, emit)
	})
	defer m.Stop()
	send := func(typ, id, payload string) stdioipc.Message {
		reply, ok := srv.Handle(stdioipc.Frame{Kind: stdioipc.KindJSON, Payload: []byte(`{"type":"` + typ + `","id":"` + id + `","payload":` + payload + `}`)})
		if !ok {
			t.Fatalf("%s: no reply", typ)
		}
		return reply
	}
	if r := send(TypeStart, "1", `{"path":"/s.md","mode":"skim"}`); r.Type != "ok" || r.ID != "1" {
		t.Fatalf("start: %+v", r)
	}
	if r := send(TypeControl, "2", `{"action":"pause"}`); r.Type != "ok" {
		t.Fatalf("control: %+v", r)
	}
	if r := send(TypeMode, "3", `{"mode":"explain-only"}`); r.Type != "ok" {
		t.Fatalf("mode: %+v", r)
	}
	for _, bad := range [][3]string{{TypeStart, "4", `{}`}, {TypeStart, "5", `"x"`}, {TypeControl, "6", `"x"`}, {TypeControl, "7", `{"action":"fly"}`}, {TypeMode, "8", `"x"`}, {TypeMode, "9", `{"mode":"aloud"}`}} {
		if r := send(bad[0], bad[1], bad[2]); r.Type != stdioipc.TypeError || r.ID != bad[1] {
			t.Errorf("%v: %+v", bad, r)
		}
	}
	// Outline and state messages reached the app as frames.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if bytes.Contains(out.Bytes(), []byte(`"type":"session_outline"`)) && bytes.Contains(out.Bytes(), []byte(`"type":"session_state"`)) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	var seen []string
	r := bytes.NewReader(out.Bytes())
	for {
		f, err := stdioipc.ReadFrame(r)
		if err != nil {
			break
		}
		var msg stdioipc.Message
		_ = json.Unmarshal(f.Payload, &msg)
		seen = append(seen, msg.Type)
	}
	has := func(typ string) bool {
		for _, s := range seen {
			if s == typ {
				return true
			}
		}
		return false
	}
	if !has(TypeOutline) || !has(TypeState) {
		t.Errorf("frames sent: %v", seen)
	}
}

// syncBuffer is a bytes.Buffer safe for the session goroutine and the test.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}
