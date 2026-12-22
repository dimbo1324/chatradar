// Crash-safe file primitives: a temporary file next to the target, sync, rename; synced appends.
// Data files are never kept open. The retries are for Windows folders, where another program
// holds a file for a moment.

package archive

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
)

// FS is every change to the disk, so that a test can make the N-th one fail.
type FS interface {
	// WriteNew creates a file that must not exist, writes everything and syncs it.
	WriteNew(path string, data []byte) error
	// Append adds to a file, creating it, and syncs.
	Append(path string, data []byte) error
	Rename(from, to string) error
	RemoveFile(path string) error
	// Truncate cuts an existing file and syncs it.
	Truncate(path string, length int64) error
	SyncDir(folder string) error
}

const (
	fileMode = 0o644
	dirMode  = 0o755
)

// RealFS is the disk.
type RealFS struct{}

func writeAndSync(path string, flags int, data []byte) error {
	file, err := os.OpenFile(path, flags, fileMode)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Sync()
	}

	return errors.Join(writeErr, file.Close())
}

// WriteNew implements FS.
func (RealFS) WriteNew(path string, data []byte) error {
	return writeAndSync(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, data)
}

// Append implements FS.
func (RealFS) Append(path string, data []byte) error {
	return writeAndSync(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, data)
}

// Rename implements FS.
func (RealFS) Rename(from, to string) error { return os.Rename(from, to) }

// RemoveFile implements FS; unlike os.Remove it refuses a folder.
func (RealFS) RemoveFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return &fs.PathError{Op: "remove", Path: path, Err: syscall.EISDIR}
	}

	return os.Remove(path)
}

// Truncate implements FS.
func (RealFS) Truncate(path string, length int64) error {
	file, err := os.OpenFile(path, os.O_WRONLY, fileMode)
	if err != nil {
		return err
	}
	cutErr := file.Truncate(length)
	if cutErr == nil {
		cutErr = file.Sync()
	}

	return errors.Join(cutErr, file.Close())
}

// SyncDir implements FS. Windows has nothing to sync a folder with.
func (RealFS) SyncDir(folder string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	file, err := os.Open(folder)
	if err != nil {
		return err
	}

	return errors.Join(file.Sync(), file.Close())
}

// FailingFS breaks on a chosen call: the writing operations are counted from 1. With StaysDown
// every later call fails too, as if the process had died there.
type FailingFS struct {
	Inner     FS
	FailAt    int64
	StaysDown bool
	calls     atomic.Int64
}

// Calls is how many writing operations were asked for.
func (f *FailingFS) Calls() int64 { return f.calls.Load() }

func (f *FailingFS) gate() error {
	call := f.calls.Add(1)
	if call == f.FailAt || (f.StaysDown && call > f.FailAt) {
		return fmt.Errorf("injected failure at call %d", call)
	}

	return nil
}

// WriteNew implements FS.
func (f *FailingFS) WriteNew(path string, data []byte) error {
	if err := f.gate(); err != nil {
		return err
	}

	return f.Inner.WriteNew(path, data)
}

// Append implements FS.
func (f *FailingFS) Append(path string, data []byte) error {
	if err := f.gate(); err != nil {
		return err
	}

	return f.Inner.Append(path, data)
}

// Rename implements FS.
func (f *FailingFS) Rename(from, to string) error {
	if err := f.gate(); err != nil {
		return err
	}

	return f.Inner.Rename(from, to)
}

// RemoveFile implements FS.
func (f *FailingFS) RemoveFile(path string) error {
	if err := f.gate(); err != nil {
		return err
	}

	return f.Inner.RemoveFile(path)
}

// Truncate implements FS.
func (f *FailingFS) Truncate(path string, length int64) error {
	if err := f.gate(); err != nil {
		return err
	}

	return f.Inner.Truncate(path, length)
}

// SyncDir implements FS.
func (f *FailingFS) SyncDir(folder string) error { return f.Inner.SyncDir(folder) }

var retryDelaysMS = [...]int{20, 40, 80, 160, 320, 640, 800, 800, 800, 800}

// Windows error codes: an antivirus or an indexer holds the file for a moment.
const (
	errorAccessDenied     = syscall.Errno(5)
	errorSharingViolation = syscall.Errno(32)
)

// isSharingViolation is Windows only: elsewhere 5 is EIO, which must never be retried.
func isSharingViolation(err error) bool {
	var code syscall.Errno

	return runtime.GOOS == "windows" && errors.As(err, &code) &&
		(code == errorAccessDenied || code == errorSharingViolation)
}

func retrySharing(operation func() error) error {
	for _, delay := range retryDelaysMS {
		err := operation()
		if !isSharingViolation(err) {
			return err
		}
		time.Sleep(time.Duration(delay) * time.Millisecond)
	}

	return operation()
}

func replaceFile(disk FS, source, target string) error {
	if err := retrySharing(func() error { return disk.Rename(source, target) }); err != nil {
		return ioError("replace", target, err)
	}

	return nil
}

func unlinkFile(disk FS, path string, missingOK bool) error {
	err := retrySharing(func() error { return disk.RemoveFile(path) })
	if err == nil || (missingOK && errors.Is(err, fs.ErrNotExist)) {
		return nil
	}

	return ioError("remove", path, err)
}

// UnlinkFile removes a file, waiting for a program that holds it.
func UnlinkFile(path string, missingOK bool) error { return unlinkFile(RealFS{}, path, missingOK) }

var tempCounter atomic.Uint64

const tempNameAttempts = 16

func tempPath(path string) string {
	unique := fmt.Sprintf("%x%x", os.Getpid(), tempCounter.Add(1)-1)

	return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+"."+unique+".tmp")
}

func writeTemporary(disk FS, path string, data []byte) (string, error) {
	for range tempNameAttempts {
		temporary := tempPath(path)
		err := disk.WriteNew(temporary, data)
		if err == nil {
			return temporary, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			_ = disk.RemoveFile(temporary)

			return "", ioError("write", temporary, err)
		}
	}

	return "", ioError("write", path, fmt.Errorf("no free temporary name: %w", fs.ErrExist))
}

// atomicWrite writes so that after a crash the file is either the old one or the new one.
func atomicWrite(disk FS, path string, data []byte) error {
	temporary, err := writeTemporary(disk, path, data)
	if err != nil {
		return err
	}
	if err := replaceFile(disk, temporary, path); err != nil {
		_ = disk.RemoveFile(temporary)

		return err
	}
	folder := filepath.Dir(path)
	if err := disk.SyncDir(folder); err != nil {
		return ioError("sync", folder, err)
	}

	return nil
}

// AtomicWrite replaces a file through a synced temporary one.
func AtomicWrite(path string, data []byte) error { return atomicWrite(RealFS{}, path, data) }

// IOBlockBytes is the block read when a file is hashed or copied.
const IOBlockBytes = 64 * 1024

func createDir(folder string) error {
	if err := os.MkdirAll(folder, dirMode); err != nil {
		return ioError("create", folder, err)
	}

	return nil
}

// appendLine appends and syncs before returning; the file is closed again right away.
func appendLine(disk FS, path string, data []byte) error {
	if err := createDir(filepath.Dir(path)); err != nil {
		return err
	}
	if err := disk.Append(path, data); err != nil {
		return ioError("append to", path, err)
	}

	return nil
}

// AppendLine appends bytes to a file of the archive.
func AppendLine(path string, data []byte) error { return appendLine(RealFS{}, path, data) }
