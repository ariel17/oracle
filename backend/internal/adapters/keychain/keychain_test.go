package keychain

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ariel17/oracle/backend/internal/ports"
)

type call struct {
	stdin string
	argv  []string
}

type fakeRunner struct {
	calls []call
	out   string
	err   error
}

func (f *fakeRunner) run(_ context.Context, stdin, name string, args ...string) (string, error) {
	f.calls = append(f.calls, call{stdin, append([]string{name}, args...)})
	return f.out, f.err
}

const secret = "gho_SuperSecretToken123"

func TestSetNeverPutsTheSecretOnTheCommandLine(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			f := &fakeRunner{}
			k, err := newFor(goos, f.run)
			if err != nil {
				t.Fatal(err)
			}
			if err := k.Set(context.Background(), "github", secret); err != nil {
				t.Fatal(err)
			}
			c := f.calls[0]
			if strings.Contains(strings.Join(c.argv, " "), secret) {
				t.Errorf("secret in argv: %q", c.argv)
			}
			if !strings.Contains(c.stdin, secret) {
				t.Errorf("secret not sent on stdin: %q", c.stdin)
			}
		})
	}
}

func TestCommands(t *testing.T) {
	tests := []struct {
		goos, op string
		want     string
	}{
		{"darwin", "get", "security find-generic-password -s dev.oracle.app -a github -w"},
		{"darwin", "set", "security -i"},
		{"darwin", "delete", "security delete-generic-password -s dev.oracle.app -a github"},
		{"linux", "get", "secret-tool lookup service dev.oracle.app account github"},
		{"linux", "set", "secret-tool store --label=Oracle: github service dev.oracle.app account github"},
		{"linux", "delete", "secret-tool clear service dev.oracle.app account github"},
	}
	for _, tt := range tests {
		t.Run(tt.goos+" "+tt.op, func(t *testing.T) {
			f := &fakeRunner{out: secret + "\n"}
			k, _ := newFor(tt.goos, f.run)
			ctx := context.Background()
			switch tt.op {
			case "get":
				v, err := k.Get(ctx, "github")
				if err != nil || v != secret {
					t.Fatalf("Get = %q, %v", v, err)
				}
			case "set":
				_ = k.Set(ctx, "github", secret)
			case "delete":
				_ = k.Delete(ctx, "github")
			}
			if got := strings.Join(f.calls[0].argv, " "); got != tt.want {
				t.Errorf("argv = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNotFoundAndErrors(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name     string
		goos     string
		err      error
		out      string
		notFound bool
	}{
		{"macOS item not found", "darwin", &ExitError{Code: 44, Stderr: "The specified item could not be found"}, "", true},
		{"linux lookup miss", "linux", &ExitError{Code: 1}, "", true},
		{"empty output", "linux", nil, "", true},
		{"locked keychain", "darwin", &ExitError{Code: 51, Stderr: "user interaction is not allowed"}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k, _ := newFor(tt.goos, (&fakeRunner{err: tt.err, out: tt.out}).run)
			_, err := k.Get(ctx, "github")
			if err == nil {
				t.Fatal("want error")
			}
			if errors.Is(err, ports.ErrNotFound) != tt.notFound {
				t.Errorf("ErrNotFound = %v, want %v (%v)", !tt.notFound, tt.notFound, err)
			}
		})
	}

	k, _ := newFor("darwin", (&fakeRunner{err: &ExitError{Code: 44}}).run)
	if err := k.Delete(ctx, "github"); err != nil {
		t.Errorf("deleting a missing item: %v", err)
	}
	k, _ = newFor("darwin", (&fakeRunner{err: &ExitError{Code: 51, Stderr: "locked"}}).run)
	if err := k.Delete(ctx, "github"); err == nil {
		t.Error("delete error swallowed")
	}

	k, _ = newFor("linux", (&fakeRunner{err: &ExitError{Code: 2, Stderr: "bad input " + secret}}).run)
	err := k.Set(ctx, "github", secret)
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Errorf("Set error leaks the secret: %v", err)
	}
	if err := k.Set(ctx, "github", "a\"b"); err == nil {
		t.Error("unsafe characters accepted")
	}
	if _, err := newFor("windows", nil); err == nil {
		t.Error("windows accepted")
	}
	if _, err := New(nil); err != nil && !strings.Contains(err.Error(), "not supported") {
		t.Error(err)
	}
}

func TestExecRunner(t *testing.T) {
	out, err := ExecRunner(context.Background(), "hola", "cat")
	if err != nil || out != "hola" {
		t.Fatalf("cat = %q, %v", out, err)
	}
	_, err = ExecRunner(context.Background(), "", "sh", "-c", "echo oops >&2; exit 3")
	var exit *ExitError
	if !errors.As(err, &exit) || exit.Code != 3 || exit.Stderr != "oops" {
		t.Fatalf("err = %#v", err)
	}
}
