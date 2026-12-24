// Package atomicfile replaces files through a same-directory temp file and
// a rename, so readers never observe a partial write.
package atomicfile

import (
	"os"
	"path/filepath"
)

// Write replaces path with data atomically. The payload lands in a temp
// file next to the target first, then a rename swaps it in. The parent
// directory is created when missing.
func Write(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".atomic-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
