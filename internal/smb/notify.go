package smb

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mailsvb/go-fs/internal/vfs"
)

// The kinds of change, as they go over the wire.
const (
	changeAdded    = 1
	changeRemoved  = 2
	changeModified = 3
	changeOldName  = 4
	changeNewName  = 5

	// filterNames and filterContent are what of a filter asks for changes of
	// the names in a folder, and of the files behind them.
	filterNames   = 0x00000003
	filterContent = 0x0000005C
)

const (
	// pollInterval is how often a watched folder is looked at for what did
	// not come in by this server.
	pollInterval = 2 * time.Second
	// maxPolled is how many folders are looked at, and maxCompared how many
	// entries of one are looked at closer than by their names.
	maxPolled   = 256
	maxCompared = 2000
	// maxChanges is how many changes wait for a client that does not ask.
	maxChanges = 1024
	// gather is how long a change waits for the ones that come with it.
	gather = 50 * time.Millisecond
)

var errWatchEnded = errors.New("the folder was closed")

type change struct {
	action uint32
	// path is that in the watched folder.
	path string
}

// stamp is what a change of a file is told by.
type stamp struct {
	modified time.Time
	size     int64
	dir      bool
}

// watch is one folder that a client wants to hear about.
type watch struct {
	root   *vfs.Root
	tree   bool
	filter uint32
	// signal has something in it while changes wait, and ended is closed when
	// the folder is.
	signal chan struct{}
	ended  chan struct{}

	// the rest is guarded by the mutex of the watcher
	owner    *watcher
	folder   string
	changes  []change
	overflow bool
	// seen is what the folder held when it was looked at last, nil before
	// that. version counts what was noted since, so that a look that was
	// under way meanwhile is not believed.
	seen    map[string]stamp
	version int
	// gone says that the folder could not be read.
	gone bool
}

// watcher tells clients what changes in the folders they show. What is done
// over SMB it hears at once; for the rest, which comes in by another protocol
// or on the disk itself, it looks at the watched folders every now and then.
type watcher struct {
	log     *slog.Logger
	mu      sync.Mutex
	watches map[*watch]struct{}
	polling bool
	stop    chan struct{}
	stopped bool
	wg      sync.WaitGroup
}

func newWatcher(log *slog.Logger) *watcher {
	return &watcher{log: log, watches: make(map[*watch]struct{}), stop: make(chan struct{})}
}

func (w *watcher) close() {
	w.mu.Lock()
	if !w.stopped {
		w.stopped = true
		close(w.stop)
	}
	w.mu.Unlock()
	w.wg.Wait()
}

func (w *watcher) add(root *vfs.Root, folder string, tree bool, filter uint32) *watch {
	added := &watch{root: root, folder: folder, tree: tree, filter: filter, owner: w,
		signal: make(chan struct{}, 1), ended: make(chan struct{})}
	added.seen, _ = look(root, folder)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.watches[added] = struct{}{}
	if !w.polling && !w.stopped {
		w.polling = true
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			w.poll()
		}()
	}
	return added
}

func (w *watcher) remove(gone *watch) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.watches[gone]; ok {
		delete(w.watches, gone)
		close(gone.ended)
	}
}

// wait returns the changes since it was last asked. Without any, there were
// more than were kept.
func (w *watch) wait(ctx context.Context) ([]change, error) {
	select {
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	case <-w.ended:
		return nil, errWatchEnded
	case <-w.signal:
	}
	select {
	case <-ctx.Done():
	case <-w.ended:
	case <-time.After(gather):
	}
	w.owner.mu.Lock()
	defer w.owner.mu.Unlock()
	changes := w.changes
	if w.overflow {
		changes = nil
	}
	w.changes, w.overflow = nil, false
	// what came while it gathered is in there as well
	select {
	case <-w.signal:
	default:
	}
	return changes, nil
}

// note adds a change, with the watcher locked.
func (w *watch) note(action uint32, path string) {
	wanted := uint32(filterNames)
	if action == changeModified {
		wanted = filterContent
	}
	if w.filter&wanted == 0 {
		return
	}
	if n := len(w.changes); n > 0 && w.changes[n-1] == (change{action, path}) {
		return
	}
	if len(w.changes) >= maxChanges {
		w.overflow, w.changes = true, nil
	}
	if !w.overflow {
		w.changes = append(w.changes, change{action, path})
	}
	select {
	case w.signal <- struct{}{}:
	default:
	}
}

// below is the path of a file in the watched folder, or false when the watch
// is not about it.
func (w *watch) below(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, strings.TrimSuffix(w.folder, string(os.PathSeparator))+string(os.PathSeparator))
	if !ok || rest == "" || !w.tree && strings.ContainsRune(rest, os.PathSeparator) {
		return "", false
	}
	return rest, true
}

// changed tells of a change that was made over SMB.
func (w *watcher) changed(path string, action uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for each := range w.watches {
		if rest, ok := each.below(path); ok {
			each.note(action, rest)
			each.know(path, rest)
		}
	}
}

// moved tells of a file that was renamed over SMB.
func (w *watcher) moved(from, to string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for each := range w.watches {
		if rest, inside := strings.CutPrefix(each.folder, from); inside && (rest == "" || rest[0] == os.PathSeparator) {
			each.folder = to + rest
			continue
		}
		before, was := each.below(from)
		after, is := each.below(to)
		switch {
		case was && is:
			each.note(changeOldName, before)
			each.note(changeNewName, after)
		case was:
			each.note(changeRemoved, before)
		case is:
			each.note(changeAdded, after)
		}
		if was {
			each.know(from, before)
		}
		if is {
			each.know(to, after)
		}
	}
}

// know brings up to date what is known of a file, so that the next look does
// not find the same change again. The watcher is locked.
func (w *watch) know(path, rest string) {
	if w.seen == nil || strings.ContainsRune(rest, os.PathSeparator) {
		return
	}
	w.version++
	info, err := os.Lstat(path)
	if err != nil {
		delete(w.seen, rest)
		return
	}
	w.seen[rest] = stampOf(info)
}

func stampOf(info os.FileInfo) stamp {
	if info.IsDir() {
		// what changes in a folder below is not a change of this one
		return stamp{dir: true}
	}
	return stamp{modified: info.ModTime(), size: info.Size()}
}

// look reads what a folder holds. In one with a great many files only their
// names are looked at.
func look(root *vfs.Root, folder string) (map[string]stamp, error) {
	entries, err := root.ReadFolder(folder)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]stamp, len(entries))
	for _, entry := range entries {
		if len(entries) > maxCompared {
			seen[entry.Name()] = stamp{dir: entry.IsDir()}
			continue
		}
		if info, err := entry.Info(); err == nil {
			seen[entry.Name()] = stampOf(info)
		}
	}
	return seen, nil
}

func (w *watcher) poll() {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-ticker.C:
		}
		w.mu.Lock()
		if len(w.watches) == 0 {
			w.polling = false
			w.mu.Unlock()
			return
		}
		all := make([]*watch, 0, len(w.watches))
		for each := range w.watches {
			if len(all) < maxPolled {
				all = append(all, each)
			}
		}
		w.mu.Unlock()
		for _, each := range all {
			each.compare()
		}
	}
}

// compare looks at a folder and notes what is different from the last time.
func (w *watch) compare() {
	w.owner.mu.Lock()
	folder, version := w.folder, w.version
	w.owner.mu.Unlock()
	now, err := look(w.root, folder)
	w.owner.mu.Lock()
	defer w.owner.mu.Unlock()
	if w.version != version || w.folder != folder {
		// something was noted meanwhile, so the next look tells
		return
	}
	if err != nil {
		if !w.gone {
			w.gone = true
			w.owner.log.Debug("smb watched folder cannot be read", "path", folder, "error", err)
		}
		return
	}
	w.gone = false
	before := w.seen
	w.seen = now
	if before == nil {
		return
	}
	compared := len(before) <= maxCompared && len(now) <= maxCompared
	for name := range before {
		if _, still := now[name]; !still {
			w.note(changeRemoved, name)
		}
	}
	for name, stamp := range now {
		was, known := before[name]
		switch {
		case !known:
			w.note(changeAdded, name)
		case compared && (!was.modified.Equal(stamp.modified) || was.size != stamp.size):
			w.note(changeModified, name)
		}
	}
}

// encodeChanges writes changes as FILE_NOTIFY_INFORMATION.
func encodeChanges(changes []change) []byte {
	var b []byte
	last := -1
	for _, c := range changes {
		if last >= 0 {
			b = pad(b, 4)
			le.PutUint32(b[last:], uint32(len(b)-last))
		}
		last = len(b)
		parts := strings.Split(filepath.ToSlash(c.path), "/")
		for i := range parts {
			parts[i] = wireName(parts[i])
		}
		text := encodeText(nil, strings.Join(parts, `\`))
		b = u32(u32(u32(b, 0), c.action), uint32(len(text)))
		b = append(b, text...)
	}
	return b
}
