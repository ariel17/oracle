//go:build integration

package main

import (
	"bufio"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/adapters/stdioipc"
)

// TestBinaryLifecycle builds the real binary, checks the ready/ping protocol,
// and checks that the process exits when its stdin closes (no orphans).
func TestBinaryLifecycle(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "oracle-backend")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	cmd := exec.Command(bin)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	lines := bufio.NewScanner(stdout)
	next := func() stdioipc.Message {
		t.Helper()
		if !lines.Scan() {
			t.Fatalf("no output: %v", lines.Err())
		}
		var m stdioipc.Message
		if err := json.Unmarshal(lines.Bytes(), &m); err != nil {
			t.Fatalf("decode %q: %v", lines.Text(), err)
		}
		return m
	}

	if m := next(); m.Type != stdioipc.TypeReady || m.Version == "" {
		t.Fatalf("first message = %+v, want ready with a version", m)
	}

	if _, err := stdin.Write([]byte("{\"type\":\"ping\",\"id\":\"42\"}\n")); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	if m := next(); m.Type != stdioipc.TypePong || m.ID != "42" {
		t.Fatalf("reply = %+v, want pong 42", m)
	}

	_ = stdin.Close()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("backend exited with error after stdin closed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("backend did not exit after stdin closed")
	}
}
