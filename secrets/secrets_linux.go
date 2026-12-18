//go:build linux

// Linux backend: libsecret via the secret-tool CLI (gnome-keyring's
// Secret Service on this desktop). Stored under attributes
// service=steno, account=<name>.
package secrets

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

func run(ctx context.Context, stdin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "secret-tool", args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("secret-tool %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimRight(string(out), "\n"), nil
}

// Get returns the secret for account, or ErrNotFound.
func Get(account string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return run(ctx, "", "lookup", "service", "steno", "account", account)
}

// Set stores (replaces) the secret for account.
func Set(account, value string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := run(ctx, value, "store", "--label", "steno: "+account, "service", "steno", "account", account)
	return err
}

// Delete removes the secret for account (best-effort).
func Delete(account string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := run(ctx, "", "clear", "service", "steno", "account", account)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}
