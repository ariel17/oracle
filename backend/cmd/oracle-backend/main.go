// Command oracle-backend is Oracle's Go backend. Electron starts it as a
// child process and talks to it over stdin/stdout (see package stdioipc).
// It exits when stdin closes, so it never outlives the app.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/ariel17/oracle/backend/internal/adapters/anthropic"
	"github.com/ariel17/oracle/backend/internal/adapters/localfile"
	"github.com/ariel17/oracle/backend/internal/adapters/replay"
	"github.com/ariel17/oracle/backend/internal/adapters/stdioipc"
	"github.com/ariel17/oracle/backend/internal/adapters/sysclock"
	"github.com/ariel17/oracle/backend/internal/core"
	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/session"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "0.1.0-dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	llm, err := newLLM()
	if err != nil {
		fmt.Fprintf(os.Stderr, "oracle-backend: %v\n", err)
		os.Exit(1)
	}
	wpm, _ := strconv.Atoi(os.Getenv("ORACLE_CAPTION_WPM"))

	var sessions *session.Manager
	err = stdioipc.Serve(ctx, os.Stdin, os.Stdout, core.NewStatus(version), nil, func(srv *stdioipc.Server) {
		sessions = session.Register(srv, ctx, func(emit session.Emit) *session.Manager {
			return session.New(session.Deps{
				Source: localfile.Source{}, LLM: llm, Clock: sysclock.Clock{}, WordsPerMinute: wpm,
			}, emit)
		})
	})
	if sessions != nil {
		sessions.Stop()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "oracle-backend: %v\n", err)
		os.Exit(1)
	}
}

// newLLM picks the model provider: Claude when ANTHROPIC_API_KEY is set,
// recorded responses when ORACLE_LLM_FIXTURES names a fixture file (tests and
// demos), otherwise none.
func newLLM() (ports.LLM, error) {
	if key := os.Getenv("ANTHROPIC_API_KEY"); key != "" {
		return anthropic.New(anthropic.Config{APIKey: key})
	}
	if path := os.Getenv("ORACLE_LLM_FIXTURES"); path != "" {
		return replay.Load(path)
	}
	return nil, nil // sessions refuse to start and say why
}
