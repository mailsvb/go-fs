package smb

import (
	"context"
	"errors"
	"hash/fnv"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mailsvb/go-fs/internal/logging"
	"github.com/mailsvb/go-fs/internal/vfs"
)

const (
	attributeHidden    = 0x02
	attributeDirectory = 0x10
	attributeArchive   = 0x20
)

// description is what a client is told of a file.
type description struct {
	created, accessed, modified, changed time.Time
	size, allocated                      uint64
	attributes                           uint32
	id                                   uint64
}

func describe(info os.FileInfo, target vfs.Target) description {
	d := description{modified: info.ModTime(), attributes: attributeArchive}
	d.created, d.accessed, d.changed, d.id = systemInfo(info)
	if d.id == 0 {
		h := fnv.New64a()
		h.Write([]byte(target.Path))
		d.id = h.Sum64()
	}
	if info.IsDir() {
		d.attributes = attributeDirectory
	} else {
		d.size = uint64(info.Size())
		d.allocated = (d.size + 4095) &^ 4095
	}
	// what begins with a dot is hidden where it comes from, which Windows
	// would not know
	if strings.HasPrefix(info.Name(), ".") && !target.IsRoot() {
		d.attributes |= attributeHidden
	}
	return d
}

func (d description) appendTimes(b []byte) []byte {
	b = u64(b, filetime(d.created))
	b = u64(b, filetime(d.accessed))
	b = u64(b, filetime(d.modified))
	return u64(b, filetime(d.changed))
}

// volumeID tells the shares apart.
func volumeID(t *tree) uint64 {
	h := fnv.New64a()
	if t.root != nil {
		h.Write([]byte(t.root.Base()))
	}
	return h.Sum64()
}

const (
	infoFile       = 1
	infoFilesystem = 2
	infoSecurity   = 3
)

// queryInfo tells about a file, the filesystem it is on, or who may access
// it.
func (r *request) queryInfo() (status, []byte) {
	kind, class, room := r.body[2], r.body[3], le.Uint32(r.body[4:])
	o, state := r.openFile(readFileID(r.body[24:]))
	if state != statusSuccess {
		return state, nil
	}
	if room > maxTransfer {
		return statusInvalidParameter, nil
	}
	if o.pipe != nil {
		if kind == infoFile && class == 5 {
			b := u32(u64(u64(nil, 4096), 0), 1)
			return bounded(append(b, 1, 0, 0, 0), 24, room)
		}
		return statusInvalidParameter, nil
	}
	switch kind {
	case infoFile:
		return r.fileInfo(o, class, room)
	case infoFilesystem:
		return r.filesystemInfo(o, class, room)
	case infoSecurity:
		target := r.c.server.files.at(o)
		info, err := os.Stat(target.Path)
		if err != nil {
			return r.failed(target.Virtual, err), nil
		}
		b := securityDescriptor(le.Uint32(r.body[16:]), r.maximal(o, o.describe(info, target)))
		if uint32(len(b)) > room {
			r.errorData = u32(nil, uint32(len(b)))
			return statusBufferTooSmall, nil
		}
		return bounded(b, 0, room)
	}
	return statusNotSupported, nil
}

// bounded is the body that carries b, of which the first bytes are the least
// a client has to have room for. What it has no room for beyond that is left
// out, and the client is told so.
func bounded(b []byte, least int, room uint32) (status, []byte) {
	if int(room) < least {
		return statusInfoLengthMismatch, nil
	}
	state := statusSuccess
	if len(b) > int(room) {
		b, state = b[:room], statusBufferOverflow
	}
	return state, outputBody(b)
}

func outputBody(b []byte) []byte {
	body := u16(make([]byte, 0, 8+len(b)), 9)
	body = u16(body, headerSize+8)
	body = u32(body, uint32(len(b)))
	return append(body, b...)
}

func (r *request) fileInfo(o *open, class byte, room uint32) (status, []byte) {
	table := r.c.server.files
	target := table.at(o)
	info, err := os.Stat(target.Path)
	if err != nil {
		return r.failed(target.Virtual, err), nil
	}
	d := o.describe(info, target)
	table.mu.Lock()
	doomed := o.node.doomed || o.deleteOnClose
	table.mu.Unlock()

	basic := func(b []byte) []byte { return u32(u32(d.appendTimes(b), d.attributes), 0) }
	standard := func(b []byte) []byte {
		b = u32(u64(u64(b, d.allocated), d.size), 1)
		return append(b, flag(doomed), flag(o.isDir), 0, 0)
	}
	name := func(b []byte, prefix string) []byte {
		var parts []string
		for _, part := range strings.Split(strings.Trim(target.Virtual, "/"), "/") {
			parts = append(parts, wireName(part))
		}
		text := encodeText(nil, prefix+strings.Join(parts, `\`))
		if o.stream != "" {
			text = encodeText(text, ":"+o.stream)
		}
		return append(u32(b, uint32(len(text))), text...)
	}
	var b []byte
	least := 0
	switch class {
	case 4: // FileBasicInformation
		b = basic(nil)
	case 5: // FileStandardInformation
		b = standard(nil)
	case 6: // FileInternalInformation
		b = u64(nil, d.id)
	case 7: // FileEaInformation
		b = u32(nil, 0)
	case 8: // FileAccessInformation
		b = u32(nil, o.access)
	case 14: // FilePositionInformation
		b = u64(nil, 0)
	case 16, 17: // FileModeInformation, FileAlignmentInformation
		b = u32(nil, 0)
	case 18: // FileAllInformation
		b = standard(basic(nil))
		b = u32(u32(u64(b, d.id), 0), o.access)
		b = u32(u32(u64(b, 0), 0), 0)
		b = name(b, `\`)
		least = 100
	case 22: // FileStreamInformation
		of := describe(info, target)
		if b, err = streamList(target.Path, of, info.IsDir()); err != nil {
			return r.failed(target.Virtual, err), nil
		}
		if len(b) > 0 {
			least = 24
		}
	case 28: // FileCompressionInformation
		b = zeros(u64(nil, d.size), 8)
	case 34: // FileNetworkOpenInformation
		b = u64(u64(d.appendTimes(nil), d.allocated), d.size)
		b = u32(u32(b, d.attributes), 0)
	case 35: // FileAttributeTagInformation
		b = u32(u32(nil, d.attributes), 0)
	case 48: // FileNormalizedNameInformation
		b = name(nil, "")
		least = 4
	case 59: // FileIdInformation
		b = zeros(u64(u64(nil, volumeID(o.tree)), d.id), 8)
	case 15, 20, 21: // extended attributes, of which there are none, and the short name
		return statusObjectNameNotFound, nil
	default:
		return statusInvalidInfoClass, nil
	}
	if least == 0 {
		least = len(b)
	}
	return bounded(b, least, room)
}

func flag(on bool) byte {
	if on {
		return 1
	}
	return 0
}

func (r *request) filesystemInfo(o *open, class byte, room uint32) (status, []byte) {
	const unit, sector = 4096, 512
	total, free := diskSpace(o.tree.root.Base())
	var b []byte
	least := 0
	switch class {
	case 1: // FileFsVolumeInformation
		label := encodeText(nil, o.tree.name)
		b = u32(u64(nil, 0), uint32(volumeID(o.tree)))
		b = append(u32(b, uint32(len(label))), 0, 0)
		b = append(b, label...)
		least = 18
	case 3: // FileFsSizeInformation
		b = u32(u32(u64(u64(nil, total/unit), free/unit), unit/sector), sector)
	case 4: // FileFsDeviceInformation: a disk, which is there
		b = u32(u32(nil, 7), 0x20)
	case 5: // FileFsAttributeInformation
		const keepsCase, unicode, namedStreams = 2, 4, 0x00040000
		features := uint32(keepsCase | unicode)
		if o.tree.keepsStreams() {
			features |= namedStreams
		}
		// the name by which Windows tells what to expect of a filesystem
		text := encodeText(nil, "NTFS")
		b = u32(u32(nil, features), 255)
		b = append(u32(b, uint32(len(text))), text...)
		least = 12
	case 7: // FileFsFullSizeInformation
		b = u32(u32(u64(u64(u64(nil, total/unit), free/unit), free/unit), unit/sector), sector)
	case 8: // FileFsObjectIdInformation
		b = zeros(u64(nil, volumeID(o.tree)), 56)
	case 11: // FileFsSectorSizeInformation
		b = u32(u32(u32(u32(nil, sector), unit), unit), unit)
		b = u32(u32(u32(b, 3), 0), 0)
	default:
		return statusInvalidInfoClass, nil
	}
	if least == 0 {
		least = len(b)
	}
	return bounded(b, least, room)
}

// securityDescriptor says that everyone may do what the account may, which
// is all a client can be told: go-fs has rights of its own, by account.
func securityDescriptor(asked, access uint32) []byte {
	const owner, group, dacl = 1, 2, 4
	everyone := []byte{1, 1, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0}
	b := append([]byte{1, 0}, 0, 0x80)
	b = zeros(b, 16)
	if asked&owner != 0 {
		le.PutUint32(b[4:], uint32(len(b)))
		b = append(b, everyone...)
	}
	if asked&group != 0 {
		le.PutUint32(b[8:], uint32(len(b)))
		b = append(b, everyone...)
	}
	if asked&dacl != 0 {
		const inherited = 3
		le.PutUint16(b[2:], 0x8004)
		le.PutUint32(b[16:], uint32(len(b)))
		b = append(b, 2, 0, 28, 0, 1, 0, 0, 0)
		b = append(b, 0, inherited, 20, 0)
		b = append(u32(b, access), everyone...)
	}
	return b
}

// setInfo changes something about a file: its times, its size, its name, or
// whether it is there at all.
func (r *request) setInfo() (status, []byte) {
	kind, class := r.body[2], r.body[3]
	data, ok := part(r.msg, uint32(le.Uint16(r.body[8:])), le.Uint32(r.body[4:]))
	o, state := r.openFile(readFileID(r.body[16:]))
	if state != statusSuccess {
		return state, nil
	}
	if !ok || o.pipe != nil {
		return statusInvalidParameter, nil
	}
	if kind != infoFile {
		if kind == infoSecurity {
			return r.denied(r.c.server.files.at(o).Virtual, "changing who may access a file"), nil
		}
		return statusNotSupported, nil
	}
	if state := r.setFileInfo(o, class, data); state != statusSuccess {
		return state, nil
	}
	return statusSuccess, []byte{2, 0}
}

func (r *request) setFileInfo(o *open, class byte, data []byte) status {
	need := map[byte]int{4: 40, 10: 20, 13: 1, 14: 8, 19: 8, 20: 8, 64: 4, 65: 20}[class]
	if len(data) < need {
		return statusInfoLengthMismatch
	}
	switch class {
	case 4: // FileBasicInformation
		return r.setTimes(o, data)
	case 10, 65: // FileRenameInformation, FileRenameInformationEx
		// the name counts from the top of the share
		if le.Uint64(data[8:]) != 0 {
			return statusInvalidParameter
		}
		name, ok := part(data, 20, le.Uint32(data[16:]))
		if !ok || len(name) == 0 || len(name)%2 != 0 {
			return statusInvalidParameter
		}
		return r.rename(o, decodeText(name), data[0]&1 != 0)
	case 13, 64: // FileDispositionInformation, FileDispositionInformationEx
		return r.setDisposition(o, data[0]&1 != 0)
	case 14: // FilePositionInformation, which a client keeps for itself
		return statusSuccess
	case 19: // FileAllocationInformation
		// room is not set aside, but less of it than there is cuts the file
		size := le.Uint64(data)
		now, err := r.c.server.files.size(o)
		if err != nil {
			return r.failed("", err)
		}
		if size >= uint64(now) {
			return r.mayChange(o)
		}
		return r.truncate(o, size)
	case 20: // FileEndOfFileInformation
		return r.truncate(o, le.Uint64(data))
	case 15: // FileFullEaInformation
		return statusEasNotSupported
	case 11: // FileLinkInformation
		return statusNotSupported
	}
	return statusInvalidInfoClass
}

// setTimes changes the time a file was changed last. That takes the right to
// overwrite, as it does over FTP and SFTP; without it the times are taken and
// not kept, or a client that may only add files could not copy one, since it
// sets them on what it has written.
func (r *request) setTimes(o *open, data []byte) status {
	if r.tree.grant.readOnly || o.access&accessWriteAttr == 0 {
		return r.denied(r.c.server.files.at(o).Virtual, "allowUserFileOverwrite")
	}
	accessed, _ := fromFiletime(le.Uint64(data[8:]))
	modified, set := fromFiletime(le.Uint64(data[16:]))
	target := r.c.server.files.at(o)
	if !set && accessed.IsZero() || target.IsRoot() {
		return statusSuccess
	}
	if !r.tree.grant.perms.FileOverwrite && (!o.created || o.stream != "") {
		r.log.Debug("smb times not kept, the account lacks the right", "path", target.Virtual, "right", "allowUserFileOverwrite")
		return statusSuccess
	}
	if err := logging.Chtimes(r.log, target.Path, accessed, modified); err != nil {
		return r.failed(target.Virtual, err)
	}
	if set {
		o.modified = modified
	}
	return statusSuccess
}

// setDisposition marks a file to be deleted once it is closed, or takes that
// back.
func (r *request) setDisposition(o *open, doomed bool) status {
	table := r.c.server.files
	target := table.at(o)
	if doomed {
		// a file is its maker's to take back while it is being written
		own := o.created && !o.isDir && !r.tree.grant.readOnly
		may := r.tree.grant.mayDelete(o.isDir) && !target.IsRoot()
		if o.stream != "" {
			may = r.tree.grant.mayDeleteStream()
		}
		if o.access&accessDelete == 0 || !own && !may {
			return r.denied(target.Virtual, missingRight(accessDelete, o.isDir))
		}
		if o.isDir && !isEmpty(target.Path) {
			return statusDirectoryNotEmpty
		}
	}
	table.mu.Lock()
	defer table.mu.Unlock()
	o.node.doomed = doomed
	return statusSuccess
}

// listing is how far a client is with reading a folder.
type listing struct {
	pattern string
	entries []fs.DirEntry
	next    int
	found   bool
}

func (r *request) queryDirectory() (status, []byte) {
	const restart, single, reopen = 1, 2, 0x10
	class, flags, room := r.body[2], r.body[3], le.Uint32(r.body[28:])
	o, state := r.openFile(readFileID(r.body[8:]))
	if state != statusSuccess {
		return state, nil
	}
	sent, ok := part(r.msg, uint32(le.Uint16(r.body[24:])), uint32(le.Uint16(r.body[26:])))
	if !ok || !o.isDir || room > maxTransfer || !r.paid(room) {
		return statusInvalidParameter, nil
	}
	if !listed(class) {
		return statusInvalidInfoClass, nil
	}
	if o.access&accessRead == 0 {
		return statusAccessDenied, nil
	}
	target := r.c.server.files.at(o)
	if o.listing == nil || flags&(restart|reopen) != 0 {
		pattern := decodeText(sent)
		if len(sent) == 0 && o.listing != nil {
			pattern = o.listing.pattern
		}
		entries, known := lookUp(o.tree.root, target, pattern)
		if !known {
			var err error
			entries, err = o.tree.root.ReadDir(target)
			logging.FileOp(r.log, "readdir", target.Path, err, slog.Int("entries", len(entries)))
			if err != nil && len(entries) == 0 {
				return r.failed(target.Virtual, err), nil
			}
		}
		o.listing = &listing{pattern: pattern, entries: entries}
	}

	l := o.listing
	var b []byte
	last := -1
	for l.next < len(l.entries)+2 {
		name, d, ok := r.entry(o, target, l.next)
		if name != "." && name != ".." {
			name = wireName(name)
		}
		if !ok || !matches(l.pattern, name) {
			l.next++
			continue
		}
		start := len(b)
		if last >= 0 {
			start = (len(b) + 7) &^ 7
		}
		one := appendEntry(nil, class, name, d)
		if start+len(one) > int(room) {
			if last < 0 {
				return statusInfoLengthMismatch, nil
			}
			break
		}
		if last >= 0 {
			b = zeros(b, start-len(b))
			le.PutUint32(b[last:], uint32(start-last))
		}
		b = append(b, one...)
		last = start
		l.found = true
		l.next++
		if flags&single != 0 {
			break
		}
	}
	if last < 0 {
		if !l.found {
			return statusNoSuchFile, nil
		}
		return statusNoMoreFiles, nil
	}
	return statusSuccess, outputBody(b)
}

// lookUp looks a name up without reading the folder, for a pattern that is one:
// macOS asks for the "._" file of everything it shows, most of which there is
// none of. It reports false when the folder has to be read after all, since on
// a disk that takes no notice of case only that tells how a name is spelled.
func lookUp(root *vfs.Root, folder vfs.Target, pattern string) ([]fs.DirEntry, bool) {
	if pattern == "" || pattern == "." || pattern == ".." || strings.ContainsAny(pattern, `*?<>"`) {
		return nil, false
	}
	name, err := virtualPath(pattern)
	if err != nil || strings.Contains(name[1:], "/") {
		return nil, true
	}
	target := locate(root, vfs.AsFolder(folder.Virtual)+name[1:])
	info, err := os.Lstat(target.Path)
	if !target.Valid || err != nil {
		return nil, true
	}
	if root.CaseInsensitive() {
		return nil, false
	}
	return []fs.DirEntry{fs.FileInfoToDirEntry(info)}, true
}

// entry is what a folder has at a place of its listing, the folder itself and
// the one above it first. An entry that went since the folder was read is left
// out, and so is a link that leads out of the share.
func (r *request) entry(o *open, folder vfs.Target, at int) (string, description, bool) {
	if at < 2 {
		info, err := os.Stat(folder.Path)
		if err != nil {
			return "", description{}, false
		}
		// where the one above the share is, is nobody's business
		return []string{".", ".."}[at], describe(info, vfs.Target{Virtual: "/", Path: folder.Path}), true
	}
	entry := o.listing.entries[at-2]
	target := vfs.Target{Virtual: vfs.AsFolder(folder.Virtual) + entry.Name(), Path: filepath.Join(folder.Path, entry.Name())}
	info, err := entry.Info()
	if err == nil && entry.Type()&fs.ModeSymlink != 0 {
		if !o.tree.root.Contains(target.Path) {
			return "", description{}, false
		}
		if info, err = os.Stat(target.Path); err == nil {
			info = named{info, entry.Name()}
		}
	}
	if err != nil {
		return "", description{}, false
	}
	return entry.Name(), describe(info, target), true
}

// named is a FileInfo by another name, that of the link to the file.
type named struct {
	os.FileInfo
	name string
}

func (n named) Name() string { return n.name }

// The kinds of listing there are, by their number in [MS-FSCC] 2.4.
const (
	listDirectory = 1
	listFull      = 2
	listBoth      = 3
	listNames     = 12
	listIDBoth    = 37
	listIDFull    = 38
)

func listed(class byte) bool {
	switch class {
	case listDirectory, listFull, listBoth, listNames, listIDBoth, listIDFull:
		return true
	}
	return false
}

// appendEntry writes one entry of a listing, in the form the client asked
// for.
func appendEntry(b []byte, class byte, name string, d description) []byte {
	text := encodeText(nil, name)
	b = u64(b, 0)
	if class == listNames {
		return append(u32(b, uint32(len(text))), text...)
	}
	b = d.appendTimes(b)
	b = u64(u64(b, d.size), d.allocated)
	b = u32(u32(b, d.attributes), uint32(len(text)))
	switch class {
	case listFull:
		b = zeros(b, 4)
	case listBoth:
		b = zeros(b, 4+2+24)
	case listIDBoth:
		b = u64(zeros(b, 4+2+24+2), d.id)
	case listIDFull:
		b = u64(zeros(b, 4+4), d.id)
	}
	return append(b, text...)
}

// changeNotify waits for something to change in a folder.
func (r *request) changeNotify() (status, []byte) {
	const wholeTree = 1
	flags, room, filter := le.Uint16(r.body[2:]), le.Uint32(r.body[4:]), le.Uint32(r.body[24:])
	o, state := r.openFile(readFileID(r.body[8:]))
	if state != statusSuccess {
		return state, nil
	}
	if !o.isDir || room > maxTransfer {
		return statusInvalidParameter, nil
	}
	if o.access&accessRead == 0 {
		return statusAccessDenied, nil
	}
	if o.watch == nil {
		o.watch = r.c.server.watch.add(o.tree.root, r.c.server.files.at(o).Path, flags&wholeTree != 0, filter)
	}
	watched := o.watch
	r.later = func(op *asyncOp, ctx context.Context) {
		changes, err := watched.wait(ctx)
		switch {
		case errors.Is(err, errWatchEnded):
			r.c.finish(r, op, statusNotifyCleanup, outputBody(nil))
		case err != nil:
			r.c.finish(r, op, statusCancelled, nil)
		default:
			b := encodeChanges(changes)
			if len(changes) == 0 || len(b) > int(room) {
				// more than there is room for: the client reads the folder anew
				r.c.finish(r, op, statusNotifyEnumDir, outputBody(nil))
				return
			}
			r.c.finish(r, op, statusSuccess, outputBody(b))
		}
	}
	return statusPending, nil
}
