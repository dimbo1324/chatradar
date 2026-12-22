// The advisory lock of the archive on Linux: flock, as the Rust services take it.

//go:build unix

package archive

import (
	"errors"
	"os"
	"syscall"
)

func lockFile(path, root string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, fileMode)
	if err != nil {
		return nil, ioError("open", path, err)
	}
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return file, nil
	}
	_ = file.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, &LockedError{root}
	}

	return nil, ioError("lock", path, err)
}
