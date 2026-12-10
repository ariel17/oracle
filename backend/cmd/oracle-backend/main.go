// Command oracle-backend is Oracle's Go backend. Electron starts it as a
// child process and talks to it over stdin/stdout (see package stdioipc).
// It exits when stdin closes, so it never outlives the app.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/ariel17/oracle/backend/internal/adapters/stdioipc"
	"github.com/ariel17/oracle/backend/internal/core"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "0.1.0-dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := stdioipc.Serve(ctx, os.Stdin, os.Stdout, core.NewStatus(version), nil); err != nil {
		fmt.Fprintf(os.Stderr, "oracle-backend: %v\n", err)
		os.Exit(1)
	}
}
