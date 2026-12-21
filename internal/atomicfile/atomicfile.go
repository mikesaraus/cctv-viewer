// Package atomicfile writes private files so a crash or a failed write never
// leaves a half-written file behind.
package atomicfile

import (
	"errors"
	"fmt"
	iofs "io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// Write replaces path with data, mode 0600: it writes a temp file in the same
// directory (created 0600), fsyncs it, closes it, renames it over path and
// fsyncs the directory, so the new file survives a power cut.
// On any error before the rename the old file is untouched and the temp file
// is removed.
func Write(path string, data []byte) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(f.Name())
		}
	}()
	if err = f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// syncDir fsyncs a directory, making a rename in it durable. A variable for tests.
var syncDir = func(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// EnsureDir makes sure dir is a private directory: it creates it with mode
// 700, or accepts an existing one only if it already is a directory (not a
// symlink) with mode 700 owned by us. It never changes the mode of a
// directory it did not create.
func EnsureDir(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	err := os.Mkdir(dir, 0o700)
	if err == nil {
		return os.Chmod(dir, 0o700) // exactly 700 whatever the umask
	}
	if !errors.Is(err, iofs.ErrExist) {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() || st.Mode().Perm() != 0o700 || !ok || int(sys.Uid) != os.Getuid() {
		return fmt.Errorf("%s must be a directory with mode 700 owned by you (it is %v); fix it or pass another directory", dir, st.Mode())
	}
	return nil
}
