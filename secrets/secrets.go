// Package secrets stores sensitive values (API keys, tokens) in the OS
// keyring - never in config files or logs (DESIGN.md: secrets resolve at
// use time; the config only holds references).
//
// Backends: Linux = libsecret via secret-tool (gnome-keyring Secret
// Service); other platforms are behind the same API (Windows Credential
// Manager / macOS Keychain land with their ports).
package secrets

import "errors"

// ErrNotFound is returned when there is no stored secret for an account.
var ErrNotFound = errors.New("secrets: not found")
