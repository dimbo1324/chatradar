package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The references that name a part: `p<n>:<key>` for keys, `p<n>/<path>` for media. Part 1 has no
// prefix.

// ErrBadReference is a reference that does not parse.
var ErrBadReference = errors.New("not a valid storage reference")

// Errors of resolving a stored path.
var (
	ErrMalformedPath = errors.New("the path is not a valid storage path")
	ErrUnsafePath    = errors.New("the path could leave the archive")
	ErrMissingFile   = errors.New("the file is missing or is not a plain file")
)

// PartOfflineError says which part is not there.
type PartOfflineError struct{ Part uint32 }

func (e *PartOfflineError) Error() string { return fmt.Sprintf("part %d is not attached", e.Part) }

const keyForbidden = ":/\\\x00"

func prefixedNumber(digits string) (uint32, bool) {
	if digits == "" || len(digits) > 2 || digits[0] == '0' || strings.Trim(digits, "0123456789") != "" {
		return 0, false
	}
	number, err := strconv.ParseUint(digits, 10, 32)
	if err != nil || number <= FirstPart || number > MaxPart {
		return 0, false
	}

	return uint32(number), true
}

// PartKey prefixes a key with its part.
func PartKey(part uint32, key string) string {
	if part <= FirstPart {
		return key
	}

	return fmt.Sprintf("p%d:%s", part, key)
}

// ParsePartKey splits what PartKey made.
func ParsePartKey(text string) (uint32, string, error) {
	if rest, found := strings.CutPrefix(text, "p"); found && rest != "" && rest[0] >= '0' && rest[0] <= '9' {
		digits, key, split := strings.Cut(rest, ":")
		number, ok := prefixedNumber(digits)
		if !split || !ok || key == "" || strings.ContainsAny(key, keyForbidden) {
			return 0, "", ErrBadReference
		}

		return number, key, nil
	}
	if text == "" || strings.ContainsAny(text, keyForbidden) {
		return 0, "", ErrBadReference
	}

	return FirstPart, text, nil
}

// MediaPath prefixes a path relative to the archive with its part.
func MediaPath(part uint32, relative string) string {
	if part <= FirstPart {
		return relative
	}

	return fmt.Sprintf("p%d/%s", part, relative)
}

// ParseMediaPath splits what MediaPath made.
func ParseMediaPath(text string) (uint32, string, error) {
	if text == "" {
		return 0, "", ErrBadReference
	}
	first, rest, _ := strings.Cut(text, "/")
	if digits, found := strings.CutPrefix(first, "p"); found && digits != "" && strings.Trim(digits, "0123456789") == "" {
		number, ok := prefixedNumber(digits)
		if !ok || rest == "" {
			return 0, "", ErrBadReference
		}

		return number, rest, nil
	}

	return FirstPart, text, nil
}

// ResolvePlainFile is the file at a relative path under root: no `..`, no links, a plain file.
func ResolvePlainFile(root, relative string) (string, error) {
	if strings.ContainsAny(relative, "\\\x00") {
		return "", ErrUnsafePath
	}
	full := root
	var last fs.FileInfo
	for _, part := range strings.Split(relative, "/") {
		if part == "" || part == "." || part == ".." || filepath.VolumeName(part) != "" {
			return "", ErrUnsafePath
		}
		full = filepath.Join(full, part)
		info, err := os.Lstat(full)
		if err != nil {
			return "", ErrMissingFile
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return "", ErrUnsafePath
		}
		last = info
	}
	if last == nil || !last.Mode().IsRegular() {
		return "", ErrMissingFile
	}

	return full, nil
}

// ResolveMedia finds the file of a stored media path.
func (s *Storage) ResolveMedia(stored string) (string, error) {
	number, relative, err := ParseMediaPath(stored)
	if err != nil {
		return "", ErrMalformedPath
	}
	dirs, ok := s.Dirs(number)
	if !ok {
		return "", fmt.Errorf("part %d: %w", number, ErrUnknownPart)
	}
	if !s.IsOnline(number) {
		return "", &PartOfflineError{number}
	}

	return ResolvePlainFile(dirs.Archive, relative)
}
