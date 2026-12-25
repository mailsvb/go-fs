package smb

import (
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"syscall"

	"github.com/mailsvb/go-fs/internal/logging"
	"github.com/mailsvb/go-fs/internal/streams"
	"github.com/mailsvb/go-fs/internal/vfs"
)

// A file has streams beside its content, which a client opens as "file:name".
// macOS and iOS keep the tags of a file and what Finder knows of it in them,
// and since iOS 18 the Files app writes to no share without them: it shows the
// share as read-only.

// keepsStreams reports whether the disk a folder is on keeps streams. A share
// on one that does not has none, and says so. The tests change it.
var keepsStreams = streams.Supported

func (t *tree) keepsStreams() bool { return keepsStreams(t.root.Base()) }

// streamKey is what a stream is known by in the table of open files, key being
// that of its file. No name on a disk holds the character between the two.
func streamKey(key, stream string) string { return key + "\x00" + strings.ToLower(stream) }

// mayDeleteStream reports whether a stream may be deleted, which is to change
// its file rather than to delete it.
func (g *grant) mayDeleteStream() bool { return g.mayWrite(false) }

// streamAccess is the most an account may ask for of a stream. An empty one may
// be filled by whoever may create files, as an empty file may.
func (g *grant) streamAccess(empty bool) uint32 {
	access := g.fileAccess(empty) &^ accessDelete
	if g.mayDeleteStream() {
		access |= accessDelete
	}
	return access
}

// openStream opens a stream of a file or a folder that is there, and makes the
// stream when that is asked for. It is to a stream what openTarget is to a file.
func (r *request) openStream(o *open, desired, disposition, options uint32) (os.FileInfo, uint32, status) {
	g, target, table := r.tree.grant, o.target, r.c.server.files
	if options&optionFolder != 0 {
		return nil, 0, statusNotADirectory
	}
	table.mu.Lock()
	defer table.mu.Unlock()

	info, err := logging.Stat(r.log, target.Path)
	if err != nil {
		return nil, 0, r.failed(target.Virtual, err)
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil, 0, r.failed(target.Virtual, fs.ErrPermission)
	}
	file := fileKey(r.tree.root, target.Path)
	if n := table.nodes[file]; n != nil && n.doomed {
		return nil, 0, statusDeletePending
	}

	found, err := streams.Find(target.Path, o.stream)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, 0, r.failed(target.Virtual, err)
	}
	exists := err == nil
	replaces := disposition == dispositionSupersede || disposition == dispositionOverwrite || disposition == dispositionOverwriteIf
	action := uint32(actionOpened)
	switch {
	case exists && disposition == dispositionCreate:
		return nil, 0, statusObjectNameCollision
	case !exists && (disposition == dispositionOpen || disposition == dispositionOverwrite):
		return nil, 0, statusObjectNameNotFound
	case !exists:
		if !g.mayWrite(true) {
			return nil, 0, r.denied(target.Virtual, "allowUserFileCreate")
		}
		// whoever makes one may do with it what it likes, as with a file
		action, o.created, o.fillable = actionCreated, true, true
		o.access = desired & accessOwn
		if desired&accessMaximum != 0 {
			o.access |= accessOwn
		}
	default:
		// by the name it has, whichever way the client spelled it
		o.stream, o.fillable = found.Name, found.Size == 0
		allowed := g.streamAccess(o.fillable)
		if replaces && !g.mayWrite(o.fillable) {
			return nil, 0, r.denied(target.Virtual, "allowUserFileOverwrite")
		}
		o.access = desired &^ accessMaximum
		if missing := o.access &^ allowed; missing != 0 {
			right := missingRight(missing, false)
			if missing&accessDelete != 0 {
				right = "allowUserFileOverwrite"
			}
			return nil, 0, r.denied(target.Virtual, right)
		}
		if desired&accessMaximum != 0 {
			o.access |= allowed
		}
		if replaces {
			action, o.fillable = actionOverwrote, true
			if disposition == dispositionSupersede {
				action = actionSuperseded
			}
		}
	}
	if options&optionDeleteOnClose != 0 && o.access&accessDelete == 0 {
		return nil, 0, r.denied(target.Virtual, "allowUserFileOverwrite")
	}

	key, held := streamKey(file, o.stream), o.access
	if replaces {
		held |= accessWrite
	}
	if state := table.check(key, held, o.share); state != statusSuccess {
		return nil, 0, state
	}
	if !exists || replaces {
		if err := writeStream(r.log, target.Path, o.stream, nil); err != nil {
			return nil, 0, r.failed(target.Virtual, err)
		}
	}
	o.deleteOnClose = options&optionDeleteOnClose != 0
	table.add(key, o)
	return info, action, statusSuccess
}

func writeStream(log *slog.Logger, path, name string, content []byte) error {
	err := streams.Write(path, name, content)
	logging.FileOp(log, "write stream", path, err, slog.String("stream", name), slog.Int("size", len(content)))
	return err
}

// describe is what a client is told of what it has open: of a stream, its size
// and otherwise what its file is.
func (o *open) describe(info os.FileInfo, target vfs.Target) description {
	d := describe(info, target)
	if o.stream == "" {
		return d
	}
	d.attributes = d.attributes&^attributeDirectory | attributeArchive
	content, _ := streams.Read(target.Path, o.stream)
	d.size = uint64(len(content))
	d.allocated = (d.size + 4095) &^ 4095
	return d
}

// What follows reads and changes the content of an open file, or of an open
// stream. A stream is read and written as a whole, with the table locked over
// it, so that neither another write nor a rename comes between.

// inStream calls f with the stream that is open, unless it was closed.
func (t *fileTable) inStream(o *open, f func(path string) error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := o.node.opens[o]; !ok {
		return fs.ErrClosed
	}
	return f(o.target.Path)
}

// readAt reads as os.File.ReadAt does.
func (t *fileTable) readAt(o *open, b []byte, offset int64) (n int, err error) {
	if o.stream == "" {
		o.fileMu.RLock()
		defer o.fileMu.RUnlock()
		if o.file == nil {
			return 0, fs.ErrClosed
		}
		return o.file.ReadAt(b, offset)
	}
	err = t.inStream(o, func(path string) error {
		content, err := streams.Read(path, o.stream)
		if err != nil {
			return err
		}
		if offset < int64(len(content)) {
			n = copy(b, content[offset:])
		}
		if n < len(b) {
			return io.EOF
		}
		return nil
	})
	return n, err
}

// writeAt writes as os.File.WriteAt does.
func (t *fileTable) writeAt(o *open, b []byte, offset int64) (n int, err error) {
	if o.stream == "" {
		o.fileMu.RLock()
		defer o.fileMu.RUnlock()
		if o.file == nil {
			return 0, fs.ErrClosed
		}
		return o.file.WriteAt(b, offset)
	}
	if len(b) == 0 {
		return 0, nil
	}
	err = t.inStream(o, func(path string) error {
		if offset > streams.MaxSize-int64(len(b)) {
			return syscall.ENOSPC
		}
		content, err := streams.Read(path, o.stream)
		if err != nil {
			return err
		}
		if end := int(offset) + len(b); end > len(content) {
			content = zeros(content, end-len(content))
		}
		copy(content[offset:], b)
		return writeStream(o.sess.log, path, o.stream, content)
	})
	if err != nil {
		return 0, err
	}
	return len(b), nil
}

func (t *fileTable) truncate(o *open, size int64) error {
	if o.stream == "" {
		o.fileMu.RLock()
		defer o.fileMu.RUnlock()
		if o.file == nil {
			return fs.ErrClosed
		}
		return o.file.Truncate(size)
	}
	return t.inStream(o, func(path string) error {
		if size > streams.MaxSize {
			return syscall.ENOSPC
		}
		content, err := streams.Read(path, o.stream)
		if err != nil {
			return err
		}
		if more := int(size) - len(content); more > 0 {
			content = zeros(content, more)
		}
		return writeStream(o.sess.log, path, o.stream, content[:size])
	})
}

// size is how much an open file or stream holds.
func (t *fileTable) size(o *open) (size int64, err error) {
	if o.stream == "" {
		info, err := os.Stat(t.at(o).Path)
		if err != nil {
			return 0, err
		}
		return info.Size(), nil
	}
	err = t.inStream(o, func(path string) error {
		content, err := streams.Read(path, o.stream)
		size = int64(len(content))
		return err
	})
	return size, err
}

// streamList is what a client is told of the streams of a file, its content
// being the first of them. A folder has none of that.
func streamList(path string, d description, isDir bool) ([]byte, error) {
	all, err := streams.List(path)
	if err != nil && !errors.Is(err, errors.ErrUnsupported) {
		return nil, err
	}
	var b []byte
	last := -1
	add := func(name string, size, allocated uint64) {
		if last >= 0 {
			b = pad(b, 8)
			le.PutUint32(b[last:], uint32(len(b)-last))
		}
		last = len(b)
		text := encodeText(nil, ":"+name+":$DATA")
		b = u32(u32(b, 0), uint32(len(text)))
		b = append(u64(u64(b, size), allocated), text...)
	}
	if !isDir {
		add("", d.size, d.allocated)
	}
	for _, one := range all {
		add(one.Name, uint64(one.Size), (uint64(one.Size)+4095)&^4095)
	}
	return b, nil
}
