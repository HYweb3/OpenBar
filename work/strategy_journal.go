package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Write a complete replacement beside the old journal so an interrupted write
// cannot truncate the history that survived the previous order.
func writeAutoJournal(path string, value any) error {
	if path == "" {
		return nil
	}
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("journal directory is not a regular directory")
	}
	if err = os.Chmod(dir, 0o700); err != nil {
		return err
	}
	if info, err = os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return errors.New("journal is not a regular file")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := os.CreateTemp(dir, ".auto-journal-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	err = f.Chmod(0o600)
	if err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	return err
}
