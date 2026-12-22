// The lock of the archive on Windows: the file is opened shared with nobody, which the system
// ends together with the process.

package archive

import (
	"errors"
	"os"
	"syscall"
)

func lockFile(path, root string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, ioError("open", path, err)
	}
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
		syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, errorSharingViolation) {
		return nil, &LockedError{root}
	}
	if err != nil {
		return nil, ioError("open", path, err)
	}

	return os.NewFile(uintptr(handle), path), nil
}
