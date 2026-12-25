//go:build darwin || linux

package streams

import (
	"errors"
	"io/fs"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// told is an error as the callers of this package know it.
func told(err error) error {
	switch {
	case errors.Is(err, errNoAttribute):
		return fs.ErrNotExist
	case errors.Is(err, unix.E2BIG):
		return syscall.ENOSPC
	case errors.Is(err, unix.ERANGE):
		// of the name: the content is always given all the room it takes
		return syscall.ENAMETOOLONG
	}
	return err
}

// whole calls read with as much room as it says it needs, which may change
// between two calls.
func whole(read func([]byte) (int, error)) ([]byte, error) {
	for {
		size, err := read(nil)
		if err != nil || size == 0 {
			return nil, told(err)
		}
		b := make([]byte, size)
		size, err = read(b)
		if errors.Is(err, unix.ERANGE) {
			continue
		}
		if err != nil {
			return nil, told(err)
		}
		return b[:size], nil
	}
}

func get(path, attribute string) ([]byte, error) {
	return whole(func(b []byte) (int, error) { return unix.Getxattr(path, attribute, b) })
}

func set(path, attribute string, content []byte) error {
	return told(unix.Setxattr(path, attribute, content, 0))
}

func remove(path, attribute string) error { return told(unix.Removexattr(path, attribute)) }

func list(path string) ([]string, error) {
	b, err := whole(func(b []byte) (int, error) { return unix.Listxattr(path, b) })
	if len(b) == 0 {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00"), nil
}
