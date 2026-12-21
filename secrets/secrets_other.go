//go:build !linux && !windows

// Non-Linux stubs - Windows Credential Manager / macOS Keychain backends
// land with their ports behind the same Get/Set/Delete API.
package secrets

import "errors"

var errUnsupported = errors.New("secrets: keyring backend not implemented on this OS yet")

// Get is a stub on non-Linux platforms.
func Get(account string) (string, error) { return "", errUnsupported }

// Set is a stub on non-Linux platforms.
func Set(account, value string) error { return errUnsupported }

// Delete is a stub on non-Linux platforms.
func Delete(account string) error { return errUnsupported }
