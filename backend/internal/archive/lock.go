// One writer per archive: an operating-system lock on `_homedeck.lock`.

package archive

import "os"

// ArchiveLock is held for as long as the process writes to the archive. The system releases it
// when the process ends in any way, so a crash leaves nothing to clean up. Functions that change a
// whole archive take one, which makes forgetting it a compile error.
type ArchiveLock struct {
	root string
	file *os.File
}

// AcquireLock gives a LockedError when another writer holds the archive. It creates the root.
func AcquireLock(root string) (*ArchiveLock, error) {
	if err := createDir(root); err != nil {
		return nil, err
	}
	file, err := lockFile(LockPath(root), root)
	if err != nil {
		return nil, err
	}

	return &ArchiveLock{root, file}, nil
}

// Root is the locked archive.
func (l *ArchiveLock) Root() string { return l.root }

// Release gives the lock up.
func (l *ArchiveLock) Release() error { return l.file.Close() }
