//go:build windows

package secrets

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestCredentialManagerRoundTrip(t *testing.T) {
	account := fmt.Sprintf("test-%d-%d", os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() { _ = Delete(account) })
	if err := Set(account, "sk-test-value"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, err := Get(account)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got != "sk-test-value" {
		t.Fatalf("Get = %q", got)
	}
	if err := Delete(account); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := Get(account); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Delete error = %v, want ErrNotFound", err)
	}
	if err := Delete(account); err != nil {
		t.Fatalf("Delete missing: %v", err)
	}
}
