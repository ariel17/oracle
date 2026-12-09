//go:build integration

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/adapters/stdioipc"
)

type backend struct {
	t     *testing.T
	cmd   *exec.Cmd
	stdin io.WriteCloser
	out   *bufio.Reader
}

func startBackend(t *testing.T) *backend {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "oracle-backend")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	cmd := exec.Command(bin)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return &backend{t: t, cmd: cmd, stdin: stdin, out: bufio.NewReader(stdout)}
}

func (b *backend) send(m stdioipc.Message) {
	b.t.Helper()
	p, _ := json.Marshal(m)
	if err := stdioipc.WriteFrame(b.stdin, stdioipc.Frame{Kind: stdioipc.KindJSON, Payload: p}); err != nil {
		b.t.Fatal(err)
	}
}

func (b *backend) next() stdioipc.Message {
	b.t.Helper()
	f, err := stdioipc.ReadFrame(b.out)
	if err != nil {
		b.t.Fatalf("read frame: %v", err)
	}
	var m stdioipc.Message
	if err := json.Unmarshal(f.Payload, &m); err != nil {
		b.t.Fatalf("decode %q: %v", f.Payload, err)
	}
	return m
}

// TestBinaryLifecycle checks the ready/ping protocol on the real binary and
// that the process exits when its stdin closes (no orphans).
func TestBinaryLifecycle(t *testing.T) {
	b := startBackend(t)
	if m := b.next(); m.Type != stdioipc.TypeReady || m.Version == "" || m.Protocol != stdioipc.ProtocolVersion {
		t.Fatalf("first message = %+v, want ready with version and protocol %d", m, stdioipc.ProtocolVersion)
	}
	b.send(stdioipc.Message{Type: stdioipc.TypePing, ID: "42"})
	if m := b.next(); m.Type != stdioipc.TypePong || m.ID != "42" {
		t.Fatalf("reply = %+v, want pong 42", m)
	}

	_ = b.stdin.Close()
	exited := make(chan error, 1)
	go func() { exited <- b.cmd.Wait() }()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("backend exited with error after stdin closed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("backend did not exit after stdin closed")
	}
}

// TestPingLatency checks the round trip stays under 5 ms at p95 (issue #6).
func TestPingLatency(t *testing.T) {
	b := startBackend(t)
	b.next() // ready
	const n = 500
	lat := make([]time.Duration, n)
	for i := range n {
		start := time.Now()
		b.send(stdioipc.Message{Type: stdioipc.TypePing, ID: fmt.Sprint(i)})
		if m := b.next(); m.Type != stdioipc.TypePong {
			t.Fatalf("reply %d = %+v", i, m)
		}
		lat[i] = time.Since(start)
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	p50, p95 := lat[n/2], lat[n*95/100]
	t.Logf("ping round trip over stdio: p50 %v, p95 %v", p50, p95)
	if p95 > 5*time.Millisecond {
		t.Fatalf("ping p95 = %v, want under 5ms", p95)
	}
}

// TestTenMinutesOfAudio streams 10 minutes of 20 ms frames (16 kHz mono
// PCM) as fast as possible and checks none were lost.
func TestTenMinutesOfAudio(t *testing.T) {
	b := startBackend(t)
	b.next()                    // ready
	const frames = 10 * 60 * 50 // 10 minutes of 20 ms frames
	pcm := make([]byte, 320*2)  // 320 samples = 20 ms at 16 kHz
	start := time.Now()
	for seq := range frames {
		payload := stdioipc.EncodeAudio(stdioipc.AudioFrame{Stream: 1, Seq: uint32(seq), SampleRate: 16000, PCM: pcm})
		if err := stdioipc.WriteFrame(b.stdin, stdioipc.Frame{Kind: stdioipc.KindAudio, Payload: payload}); err != nil {
			t.Fatalf("frame %d: %v", seq, err)
		}
	}
	b.send(stdioipc.Message{Type: stdioipc.TypeAudioStats, ID: "stats"})
	m := b.next()
	var st stdioipc.AudioStats
	if err := json.Unmarshal(m.Payload, &st); err != nil {
		t.Fatalf("stats %+v: %v", m, err)
	}
	t.Logf("sent %d frames in %v", frames, time.Since(start))
	if st.Frames != frames || st.Gaps != 0 || st.Samples != frames*320 {
		t.Fatalf("backend saw %+v, want %d frames, no gaps", st, frames)
	}
}
