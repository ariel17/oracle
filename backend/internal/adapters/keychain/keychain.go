// Package keychain implements ports.Secrets with the operating system's
// keychain (NFR-07): the macOS login keychain through `security`, and the
// Secret Service (GNOME Keyring, KWallet) on Linux through `secret-tool`.
//
// Secrets go to those tools on stdin, never on the command line, where any
// local user could read them from the process list.
package keychain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"

	"github.com/ariel17/oracle/backend/internal/ports"
)

// Service is the keychain service name every Oracle secret is stored under.
const Service = "dev.oracle.app"

// Runner runs a command with stdin and returns its stdout. Tests replace it.
type Runner func(ctx context.Context, stdin string, name string, args ...string) (stdout string, err error)

// ExecRunner runs real commands.
func ExecRunner(ctx context.Context, stdin, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", &ExitError{Code: exit.ExitCode(), Stderr: strings.TrimSpace(errOut.String())}
		}
		return "", err
	}
	return out.String(), nil
}

// ExitError is a tool that exited with a non-zero status.
type ExitError struct {
	Code   int
	Stderr string
}

func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d: %s", e.Code, e.Stderr) }

// Keychain implements ports.Secrets.
type Keychain struct {
	goos string
	run  Runner
}

var _ ports.Secrets = (*Keychain)(nil)

// New returns a keychain for this operating system. run nil means ExecRunner.
func New(run Runner) (*Keychain, error) {
	return newFor(runtime.GOOS, run)
}

func newFor(goos string, run Runner) (*Keychain, error) {
	if run == nil {
		run = ExecRunner
	}
	switch goos {
	case "darwin", "linux":
		return &Keychain{goos: goos, run: run}, nil
	default:
		return nil, fmt.Errorf("keychain: %s is not supported (decision 0001)", goos)
	}
}

// Get implements ports.Secrets.
func (k *Keychain) Get(ctx context.Context, key string) (string, error) {
	var (
		out string
		err error
	)
	if k.goos == "darwin" {
		out, err = k.run(ctx, "", "security", "find-generic-password", "-s", Service, "-a", key, "-w")
	} else {
		out, err = k.run(ctx, "", "secret-tool", "lookup", "service", Service, "account", key)
	}
	if err != nil {
		if notFound(err) {
			return "", fmt.Errorf("keychain: %q: %w", key, ports.ErrNotFound)
		}
		return "", fmt.Errorf("keychain: get %q: %w", key, err)
	}
	v := strings.TrimRight(out, "\r\n")
	if v == "" {
		return "", fmt.Errorf("keychain: %q: %w", key, ports.ErrNotFound)
	}
	return v, nil
}

// Set implements ports.Secrets.
func (k *Keychain) Set(ctx context.Context, key, value string) error {
	if strings.ContainsAny(value, "\r\n\"\\") {
		return errors.New("keychain: secret contains characters that can't be stored safely")
	}
	var err error
	if k.goos == "darwin" {
		// `security -i` reads commands from stdin, so the secret never
		// appears in argv. -U updates an existing item.
		cmd := fmt.Sprintf("add-generic-password -U -s %q -a %q -w %q\n", Service, key, value)
		_, err = k.run(ctx, cmd, "security", "-i")
	} else {
		_, err = k.run(ctx, value, "secret-tool", "store", "--label=Oracle: "+key, "service", Service, "account", key)
	}
	if err != nil {
		return fmt.Errorf("keychain: set %q: %w", key, redact(err, value))
	}
	return nil
}

// Delete implements ports.Secrets.
func (k *Keychain) Delete(ctx context.Context, key string) error {
	var err error
	if k.goos == "darwin" {
		_, err = k.run(ctx, "", "security", "delete-generic-password", "-s", Service, "-a", key)
	} else {
		_, err = k.run(ctx, "", "secret-tool", "clear", "service", Service, "account", key)
	}
	if err != nil && !notFound(err) {
		return fmt.Errorf("keychain: delete %q: %w", key, err)
	}
	return nil
}

// notFound reports a missing item: `security` exits 44, `secret-tool lookup`
// exits 1 with no output.
func notFound(err error) bool {
	var exit *ExitError
	if !errors.As(err, &exit) {
		return false
	}
	return exit.Code == 44 || (exit.Code == 1 && exit.Stderr == "")
}

// redact keeps a secret out of an error message, in case a tool echoed it.
func redact(err error, secret string) error {
	if secret == "" || !strings.Contains(err.Error(), secret) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), secret, "[redacted]"))
}
