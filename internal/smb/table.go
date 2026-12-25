package smb

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/mailsvb/go-fs/internal/vfs"
)

// fileID names an open file to its client. The two halves are the same here.
type fileID struct{ persistent, volatile uint64 }

var relatedFile = fileID{^uint64(0), ^uint64(0)}

func readFileID(b []byte) fileID { return fileID{le.Uint64(b), le.Uint64(b[8:])} }

// open is a file or a folder a client has open.
type open struct {
	id    uint64
	sess  *session
	tree  *tree
	isDir bool
	// stream is the name of the stream of the target that is open, "" for the
	// target itself. One of a folder is no folder.
	stream string
	// access is what the client was granted, and share what it lets others
	// do to the file meanwhile.
	access, share uint32
	// created says that this open made the file, and fillable that the file
	// was empty, so that writing it takes the right to create one rather than
	// that to overwrite one.
	created, fillable bool

	// node and target are guarded by the mutex of the table, since renaming
	// a folder moves what is open below it.
	node          *node
	target        vfs.Target
	deleteOnClose bool

	// fileMu guards file, which a rename on Windows has to close for a
	// moment. The rename has the table locked meanwhile, so the table must
	// not be asked for anything with fileMu held.
	fileMu sync.RWMutex
	file   *os.File
	flags  int

	began       time.Time
	read, wrote atomic.Int64
	// modified is the time the client gave the file, zero when it gave none.
	modified time.Time
	failed   error

	pipe    *pipe
	listing *listing
	watch   *watch
}

// node is a file that is open, once for all who have it open.
type node struct {
	key   string
	opens map[*open]struct{}
	// doomed says that the file goes once nobody has it open any more.
	doomed bool
	locks  []lockRange
}

type lockRange struct {
	owner         *open
	offset, count uint64
	exclusive     bool
}

// fileTable is every file that is open on the server.
type fileTable struct {
	mu    sync.Mutex
	nodes map[string]*node
	// unlocked is closed, and made anew, whenever a lock is given back.
	unlocked chan struct{}
}

func newFileTable() *fileTable {
	return &fileTable{nodes: make(map[string]*node), unlocked: make(chan struct{})}
}

// fileKey is what a file is known by, whichever share and whichever spelling
// it is opened by.
func fileKey(root *vfs.Root, at string) string {
	if real, err := filepath.EvalSymlinks(at); err == nil {
		at = real
	} else if folder, err := filepath.EvalSymlinks(filepath.Dir(at)); err == nil {
		at = filepath.Join(folder, filepath.Base(at))
	}
	if root.CaseInsensitive() {
		at = strings.ToLower(norm.NFC.String(at))
	}
	return at
}

// at is where the file is now.
func (t *fileTable) at(o *open) vfs.Target {
	t.mu.Lock()
	defer t.mu.Unlock()
	return o.target
}

const (
	shareRead   = 1
	shareWrite  = 2
	shareDelete = 4
)

// conflicts reports whether one open keeps another from being made: each says
// what it lets others do. Opens that touch neither the content nor the name
// are in nobody's way.
func conflicts(access, share, otherAccess, otherShare uint32) bool {
	const touches = accessRead | accessExecute | accessWrite | accessAppend | accessDelete
	if access&touches == 0 || otherAccess&touches == 0 {
		return false
	}
	denied := func(access, share uint32) bool {
		return access&(accessRead|accessExecute) != 0 && share&shareRead == 0 ||
			access&(accessWrite|accessAppend) != 0 && share&shareWrite == 0 ||
			access&accessDelete != 0 && share&shareDelete == 0
	}
	return denied(access, otherShare) || denied(otherAccess, share)
}

// check reports whether a file may be opened as asked. The table is locked.
func (t *fileTable) check(key string, access, share uint32) status {
	n := t.nodes[key]
	if n == nil {
		return statusSuccess
	}
	if n.doomed {
		return statusDeletePending
	}
	for other := range n.opens {
		if conflicts(access, share, other.access, other.share) {
			return statusSharingViolation
		}
	}
	return statusSuccess
}

// add notes that a file is open. The table is locked.
func (t *fileTable) add(key string, o *open) {
	n := t.nodes[key]
	if n == nil {
		n = &node{key: key, opens: make(map[*open]struct{})}
		t.nodes[key] = n
	}
	n.opens[o] = struct{}{}
	o.node = n
}

// remove notes that a file is closed, and reports whether it is to be deleted
// now. If it is, the caller deletes it and then calls gone; until then nobody
// can open it.
func (t *fileTable) remove(o *open) (doomed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := o.node
	delete(n.opens, o)
	kept := n.locks[:0]
	for _, l := range n.locks {
		if l.owner != o {
			kept = append(kept, l)
		}
	}
	n.locks = kept
	// for a request that waits for a lock on the file that was closed, too
	t.wake()
	if o.deleteOnClose {
		n.doomed = true
	}
	if len(n.opens) > 0 {
		return false
	}
	if n.doomed {
		return true
	}
	delete(t.nodes, n.key)
	return false
}

func (t *fileTable) gone(n *node) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.nodes[n.key] == n {
		delete(t.nodes, n.key)
	}
}

// moved changes the names of what is open at and below a path that was
// renamed. The table is locked.
func (t *fileTable) moved(root *vfs.Root, from, to vfs.Target, oldKey, newKey string) {
	separator := string(os.PathSeparator)
	var changed []*node
	for key, n := range t.nodes {
		if key != oldKey && !strings.HasPrefix(key, oldKey+separator) && !strings.HasPrefix(key, streamKey(oldKey, "")) {
			continue
		}
		delete(t.nodes, key)
		n.key = newKey + strings.TrimPrefix(key, oldKey)
		changed = append(changed, n)
		for o := range n.opens {
			// an open by way of another share has another path to it; where
			// the file is on disk is the same for both
			if rest, below := strings.CutPrefix(o.target.Path, from.Path); below {
				o.target.Path = to.Path + rest
			}
			if rest, below := strings.CutPrefix(o.target.Virtual, from.Virtual); below && o.tree.root.Base() == root.Base() {
				o.target.Virtual = to.Virtual + rest
			}
		}
	}
	for _, n := range changed {
		t.nodes[n.key] = n
	}
}

func (t *fileTable) wake() {
	close(t.unlocked)
	t.unlocked = make(chan struct{})
}

func overlap(l lockRange, offset, count uint64) bool {
	if l.count == 0 || count == 0 {
		return false
	}
	// the last byte rather than the one after it, which may not be a number
	return offset <= l.offset+(l.count-1) && l.offset <= offset+(count-1)
}

// lock takes a range of a file, or returns a channel that is closed when it
// is worth trying again. There is none for a file that was closed.
func (t *fileTable) lock(o *open, offset, count uint64, exclusive bool) (bool, <-chan struct{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := o.node.opens[o]; !ok {
		return false, nil
	}
	for _, l := range o.node.locks {
		if overlap(l, offset, count) && (exclusive || l.exclusive) {
			return false, t.unlocked
		}
	}
	o.node.locks = append(o.node.locks, lockRange{owner: o, offset: offset, count: count, exclusive: exclusive})
	return true, nil
}

func (t *fileTable) unlock(o *open, offset, count uint64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i, l := range o.node.locks {
		if l.owner == o && l.offset == offset && l.count == count {
			o.node.locks = append(o.node.locks[:i:i], o.node.locks[i+1:]...)
			t.wake()
			return true
		}
	}
	return false
}

// locked reports whether a lock of someone else is in the way of a read or a
// write.
func (t *fileTable) locked(o *open, offset, count uint64, write bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, l := range o.node.locks {
		if overlap(l, offset, count) && (l.exclusive && l.owner != o || write && !l.exclusive) {
			return true
		}
	}
	return false
}

// lock handles the request to lock or unlock ranges of a file.
func (r *request) lock() (status, []byte) {
	o, state := r.openFile(readFileID(r.body[8:]))
	if state != statusSuccess {
		return state, nil
	}
	if o.isDir || o.pipe != nil {
		return statusInvalidParameter, nil
	}
	count := int(le.Uint16(r.body[2:]))
	list, ok := part(r.msg, headerSize+24, uint32(24*count))
	if !ok || count == 0 || count > 64 {
		return statusInvalidParameter, nil
	}
	const (
		exclusive = 2
		unlock    = 4
		noWait    = 16
	)
	table := r.c.server.files
	type taken struct{ offset, count uint64 }
	var held []taken
	for i := range count {
		item := list[24*i:]
		offset, length, flags := le.Uint64(item), le.Uint64(item[8:]), le.Uint32(item[16:])
		if length > 0 && offset+(length-1) < offset {
			return statusInvalidParameter, nil
		}
		if flags&unlock != 0 {
			if !table.unlock(o, offset, length) {
				return statusRangeNotLocked, nil
			}
			continue
		}
		got, retry := table.lock(o, offset, length, flags&exclusive != 0)
		if got {
			held = append(held, taken{offset, length})
			continue
		}
		if flags&noWait != 0 || count > 1 {
			// all of them or none
			for _, l := range held {
				table.unlock(o, l.offset, l.count)
			}
			return statusLockNotGranted, nil
		}
		r.later = func(op *asyncOp, ctx context.Context) {
			for {
				select {
				case <-ctx.Done():
					r.c.finish(r, op, statusCancelled, nil)
					return
				case <-retry:
				}
				got, retry = table.lock(o, offset, length, flags&exclusive != 0)
				if got {
					r.c.finish(r, op, statusSuccess, []byte{4, 0, 0, 0})
					return
				}
				if retry == nil {
					r.c.finish(r, op, statusRangeNotLocked, nil)
					return
				}
			}
		}
		return statusPending, nil
	}
	return statusSuccess, []byte{4, 0, 0, 0}
}
