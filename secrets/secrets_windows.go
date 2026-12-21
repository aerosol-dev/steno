//go:build windows

// Windows backend: Credential Manager generic credentials via advapi32.
// The account is stored under target "steno:<account>". The secret value is
// stored as UTF-8 bytes in CredentialBlob, never in config or logs.
package secrets

import (
	"errors"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	credTypeGeneric         = 1
	credPersistLocalMachine = 2
	errorNotFound           = syscall.Errno(1168) // ERROR_NOT_FOUND
)

var (
	advapi32 = windows.NewLazySystemDLL("advapi32.dll")

	procCredWriteW  = advapi32.NewProc("CredWriteW")
	procCredReadW   = advapi32.NewProc("CredReadW")
	procCredDeleteW = advapi32.NewProc("CredDeleteW")
	procCredFree    = advapi32.NewProc("CredFree")
)

type filetime struct {
	low  uint32
	high uint32
}

type credentialW struct {
	flags              uint32
	typ                uint32
	targetName         *uint16
	comment            *uint16
	lastWritten        filetime
	credentialBlobSize uint32
	credentialBlob     *byte
	persist            uint32
	attributeCount     uint32
	attributes         uintptr
	targetAlias        *uint16
	userName           *uint16
}

func targetName(account string) (string, error) {
	if account == "" {
		return "", errors.New("secrets: empty account")
	}
	return "steno:" + account, nil
}

func winErr(err error) error {
	if err == nil || errors.Is(err, syscall.Errno(0)) {
		return errors.New("windows credential manager failed")
	}
	return err
}

// Get returns the secret for account, or ErrNotFound.
func Get(account string) (string, error) {
	target, err := targetName(account)
	if err != nil {
		return "", err
	}
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return "", err
	}
	var cred *credentialW
	r1, _, callErr := procCredReadW.Call(
		uintptr(unsafe.Pointer(name)),
		credTypeGeneric,
		0,
		uintptr(unsafe.Pointer(&cred)),
	)
	if r1 == 0 {
		if errors.Is(callErr, errorNotFound) {
			return "", ErrNotFound
		}
		return "", winErr(callErr)
	}
	if cred == nil {
		return "", ErrNotFound
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(cred)))
	if cred.credentialBlobSize == 0 || cred.credentialBlob == nil {
		return "", nil
	}
	blob := unsafe.Slice(cred.credentialBlob, cred.credentialBlobSize)
	return string(blob), nil
}

// Set stores (replaces) the secret for account.
func Set(account, value string) error {
	target, err := targetName(account)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	comment, _ := windows.UTF16PtrFromString("steno secret")
	user, _ := windows.UTF16PtrFromString("steno")
	var blob []byte
	var blobPtr *byte
	blobSize := uint32(0)
	if value != "" {
		blob = []byte(value)
		blobPtr = &blob[0]
		blobSize = uint32(len(blob))
	}
	cred := credentialW{
		typ:                credTypeGeneric,
		targetName:         name,
		comment:            comment,
		credentialBlobSize: blobSize,
		credentialBlob:     blobPtr,
		persist:            credPersistLocalMachine,
		userName:           user,
	}
	r1, _, callErr := procCredWriteW.Call(uintptr(unsafe.Pointer(&cred)), 0)
	if r1 == 0 {
		return winErr(callErr)
	}
	return nil
}

// Delete removes the secret for account. Missing entries are not an error.
func Delete(account string) error {
	target, err := targetName(account)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	r1, _, callErr := procCredDeleteW.Call(
		uintptr(unsafe.Pointer(name)),
		credTypeGeneric,
		0,
	)
	if r1 == 0 {
		if errors.Is(callErr, errorNotFound) {
			return nil
		}
		return winErr(callErr)
	}
	return nil
}
