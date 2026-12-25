// Package streams keeps the named streams of a file: content it has beside its
// own, each under a name. Windows calls them alternate data streams, and macOS
// and iOS put into them what they know of a file, such as its tags.
//
// Each is an extended attribute of the file or folder it belongs to, so it goes
// where that goes when it is renamed, and nothing but the SMB server sees it.
// How much one may hold is up to the filesystem: about 16 KB on btrfs, and
// 4 KB for all of a file together on ext4.
package streams

import (
	"cmp"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"syscall"
)

// MaxSize is the most a stream may hold, which is the most Linux takes for an
// extended attribute.
const MaxSize = 64 << 10

// An attribute has the name Samba gives it.
const (
	prefix = "user.DosStream."
	suffix = ":$DATA"
)

// Stream is one stream of a file.
type Stream struct {
	Name string
	Size int
}

// Supported reports whether the filesystem a file or folder is on keeps
// streams.
func Supported(path string) bool {
	_, err := get(path, prefix+suffix)
	return err == nil || errors.Is(err, fs.ErrNotExist)
}

// List returns the streams of a file by name.
func List(path string) ([]Stream, error) {
	attributes, err := list(path)
	if err != nil {
		return nil, err
	}
	var all []Stream
	for _, attribute := range attributes {
		name, ours := strings.CutPrefix(attribute, prefix)
		name, whole := strings.CutSuffix(name, suffix)
		if !ours || !whole || name == "" {
			continue
		}
		content, err := get(path, attribute)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		all = append(all, Stream{Name: name, Size: len(content)})
	}
	slices.SortFunc(all, func(a, b Stream) int { return cmp.Compare(a.Name, b.Name) })
	return all, nil
}

// Find looks for a stream by its name, in which case does not matter. The
// error is fs.ErrNotExist when there is none.
func Find(path, name string) (Stream, error) {
	all, err := List(path)
	if err != nil {
		return Stream{}, err
	}
	for _, one := range all {
		if strings.EqualFold(one.Name, name) {
			return one, nil
		}
	}
	return Stream{}, fs.ErrNotExist
}

// Read returns the content of a stream.
func Read(path, name string) ([]byte, error) { return get(path, prefix+name+suffix) }

// Write sets the content of a stream, and makes the stream if there is none. One
// there is no room for fails with syscall.ENOSPC.
func Write(path, name string, content []byte) error {
	if len(content) > MaxSize {
		return syscall.ENOSPC
	}
	attribute := prefix + name + suffix
	err := set(path, attribute, content)
	if !errors.Is(err, syscall.ENOSPC) {
		return err
	}
	// btrfs finds room for the new content beside the old, so that one that
	// fits by itself may not fit while the old is there
	old, failed := get(path, attribute)
	if failed != nil || len(old) == 0 || remove(path, attribute) != nil {
		return err
	}
	if err = set(path, attribute, content); err != nil {
		return errors.Join(err, set(path, attribute, old))
	}
	return nil
}

// Remove deletes a stream.
func Remove(path, name string) error { return remove(path, prefix+name+suffix) }

// Clear deletes all streams of a file.
func Clear(path string) error {
	all, err := List(path)
	for _, one := range all {
		err = errors.Join(err, Remove(path, one.Name))
	}
	return err
}

// Copy gives a file the streams of another.
func Copy(from, to string) error {
	all, err := List(from)
	for _, one := range all {
		content, failed := Read(from, one.Name)
		if failed == nil {
			failed = Write(to, one.Name, content)
		}
		err = errors.Join(err, failed)
	}
	return err
}
