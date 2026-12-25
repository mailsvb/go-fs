package smb

import (
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mailsvb/go-fs/internal/logging"
	"github.com/mailsvb/go-fs/internal/streams"
	"github.com/mailsvb/go-fs/internal/trash"
	"github.com/mailsvb/go-fs/internal/vfs"
)

// The bits of an access mask. The first ones mean something else for a
// folder: to list it, to add a file to it and to add a folder.
const (
	accessRead        = 0x00000001
	accessWrite       = 0x00000002
	accessAppend      = 0x00000004
	accessReadEA      = 0x00000008
	accessWriteEA     = 0x00000010
	accessExecute     = 0x00000020
	accessDeleteChild = 0x00000040
	accessReadAttr    = 0x00000080
	accessWriteAttr   = 0x00000100
	accessDelete      = 0x00010000
	accessReadControl = 0x00020000
	accessWriteDAC    = 0x00040000
	accessWriteOwner  = 0x00080000
	accessSync        = 0x00100000

	accessMaximum = 0x02000000

	accessLook = accessReadAttr | accessReadEA | accessReadControl | accessSync
	// accessOwn is everything about the file itself, less who may do what
	// with it, which is not a client's to change.
	accessOwn  = 0x001F01FF &^ (accessWriteDAC | accessWriteOwner)
	accessPipe = 0x0012019F
)

// mapGeneric spells out the generic rights of an access mask.
func mapGeneric(access uint32) uint32 {
	for generic, meaning := range map[uint32]uint32{
		0x80000000: accessLook | accessRead,
		0x40000000: accessReadControl | accessSync | accessWrite | accessAppend | accessWriteEA | accessWriteAttr,
		0x20000000: accessReadAttr | accessReadControl | accessSync | accessExecute,
		0x10000000: accessOwn,
	} {
		if access&generic != 0 {
			access = access&^generic | meaning
		}
	}
	return access
}

// mayWrite reports whether the content of a file may be changed. Filling an
// empty one is part of creating it: Finder and Explorer make a file first and
// open it again to write what is in it.
func (g *grant) mayWrite(empty bool) bool {
	return !g.readOnly && (g.perms.FileOverwrite || empty && g.perms.FileCreate)
}

func (g *grant) mayRename() bool {
	return !g.readOnly && g.perms.FileCreate && g.perms.FileDelete
}

func (g *grant) mayDelete(folder bool) bool {
	return !g.readOnly && (folder && g.perms.FolderDelete || !folder && g.perms.FileDelete)
}

// fileAccess is the most an account may ask for of a file.
func (g *grant) fileAccess(empty bool) uint32 {
	access := uint32(accessLook)
	if g.perms.FileRetrieve {
		access |= accessRead | accessExecute
	}
	if !g.readOnly {
		access |= accessWriteAttr | accessWriteEA
	}
	if g.mayWrite(empty) {
		access |= accessWrite | accessAppend
	}
	if g.mayDelete(false) {
		access |= accessDelete
	}
	return access
}

// folderAccess is the most an account may ask for of a folder. Everyone may
// list one, as over FTP and SFTP.
func (g *grant) folderAccess() uint32 {
	access := uint32(accessLook | accessRead | accessExecute)
	if g.readOnly {
		return access
	}
	access |= accessWriteAttr | accessWriteEA
	if g.perms.FileCreate {
		access |= accessWrite
	}
	if g.perms.FolderCreate {
		access |= accessAppend
	}
	if g.perms.FileDelete {
		access |= accessDeleteChild
	}
	if g.mayDelete(true) || g.mayRename() {
		access |= accessDelete
	}
	return access
}

// denied records a request the account's rights do not cover. The client is
// told "access denied" and nothing more, so this is the only place that says
// which right it was.
func (r *request) denied(path, right string) status {
	if r.tree.grant.readOnly {
		right = "the share is read-only"
	}
	r.log.Debug("smb request refused, the account lacks the right",
		"command", commandName(r.command), "path", path, "right", right)
	return statusAccessDenied
}

func (r *request) failed(path string, err error) status {
	r.log.Debug("smb request failed", "command", commandName(r.command), "path", path, "error", err)
	return statusOf(err)
}

// How a file is opened, and the options that go with it.
const (
	dispositionSupersede = iota
	dispositionOpen
	dispositionCreate
	dispositionOpenIf
	dispositionOverwrite
	dispositionOverwriteIf

	optionFolder        = 0x00000001
	optionFile          = 0x00000040
	optionDeleteOnClose = 0x00001000
	optionByID          = 0x00002000

	actionSuperseded = 0
	actionOpened     = 1
	actionCreated    = 2
	actionOverwrote  = 3
)

// create opens a file or a folder, and makes it when that is asked for.
func (r *request) create() (status, []byte) {
	sent, ok := part(r.msg, uint32(le.Uint16(r.body[44:])), uint32(le.Uint16(r.body[46:])))
	if !ok || len(sent)%2 != 0 {
		return statusInvalidParameter, nil
	}
	contexts, ok := createContexts(r.msg, le.Uint32(r.body[48:]), le.Uint32(r.body[52:]))
	if !ok {
		return statusInvalidParameter, nil
	}
	if len(r.sess.files) >= 4096 {
		return statusInsufficientResources, nil
	}
	name := decodeText(sent)
	if r.tree.pipe {
		return r.createPipe(name)
	}

	desired, share := mapGeneric(le.Uint32(r.body[24:])), le.Uint32(r.body[32:])
	disposition, options := le.Uint32(r.body[36:]), le.Uint32(r.body[40:])
	if disposition > dispositionOverwriteIf || options&optionFolder != 0 && options&optionFile != 0 {
		return statusInvalidParameter, nil
	}
	if options&optionByID != 0 {
		return statusNotSupported, nil
	}
	if stamp := contexts["TWrp"]; len(stamp) == 8 && le.Uint64(stamp) != 0 {
		// an earlier version of the file, of which none are kept
		return statusObjectNameNotFound, nil
	}
	path, stream := name, ""
	var err error
	if r.tree.keepsStreams() {
		path, stream, err = splitStream(name)
	}
	virtual := ""
	if err == nil {
		virtual, err = virtualPath(path)
	}
	if err != nil {
		r.log.Debug("smb name refused", "path", name, "error", err)
		if errors.Is(err, errStream) && (disposition == dispositionOpen || disposition == dispositionOverwrite) {
			return statusObjectNameNotFound, nil
		}
		return statusObjectNameInvalid, nil
	}
	target := locate(r.tree.root, virtual)
	if !target.Valid {
		r.log.Debug("smb path refused", "path", virtual)
		return statusAccessDenied, nil
	}

	o := &open{sess: r.sess, tree: r.tree, target: target, stream: stream, share: share, began: time.Now()}
	opening := r.openTarget
	if stream != "" {
		opening = r.openStream
	}
	info, action, state := opening(o, desired, disposition, options)
	if state != statusSuccess {
		return state, nil
	}
	o.id = r.sess.nextFile
	r.sess.nextFile++
	r.sess.files[o.id] = o
	if !o.isDir {
		r.c.openFiles.Add(1)
	}
	r.chain.file, r.chain.has = fileID{o.id, o.id}, true
	if o.created && o.stream == "" {
		r.c.server.watch.changed(target.Path, changeAdded)
		if o.isDir {
			r.log.Info("smb mkdir", "folder", target.Virtual, "share", r.tree.name)
		}
	}

	d := o.describe(info, target)
	b := append(u16(nil, 89), 0, 0)
	b = u32(b, action)
	b = d.appendTimes(b)
	b = u64(b, d.allocated)
	b = u64(b, d.size)
	b = u32(b, d.attributes)
	b = u32(b, 0)
	b = u64(u64(b, o.id), o.id)
	answers := r.answerContexts(contexts, o, d)
	if len(answers) == 0 {
		return statusSuccess, u64(b, 0)
	}
	b = u32(b, headerSize+88)
	b = u32(b, uint32(len(answers)))
	return statusSuccess, append(b, answers...)
}

// openTarget does the opening. The table of open files is locked over it, so
// that what was checked still holds when the file is opened.
func (r *request) openTarget(o *open, desired, disposition, options uint32) (os.FileInfo, uint32, status) {
	g, target, table := r.tree.grant, o.target, r.c.server.files
	table.mu.Lock()
	defer table.mu.Unlock()

	info, err := logging.Stat(r.log, target.Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, 0, r.failed(target.Virtual, err)
	}
	if err != nil {
		if state := table.check(fileKey(r.tree.root, target.Path), desired, o.share); state == statusDeletePending {
			// on its way into the trash
			return nil, 0, state
		}
		if parent, err := os.Stat(filepath.Dir(target.Path)); err != nil || !parent.IsDir() {
			return nil, 0, statusObjectPathNotFound
		}
		if disposition == dispositionOpen || disposition == dispositionOverwrite {
			return nil, 0, statusObjectNameNotFound
		}
		return r.makeTarget(o, desired, options)
	}

	o.isDir = info.IsDir()
	switch {
	case disposition == dispositionCreate:
		return nil, 0, statusObjectNameCollision
	case o.isDir && options&optionFile != 0:
		return nil, 0, statusFileIsADirectory
	case !o.isDir && options&optionFolder != 0:
		return nil, 0, statusNotADirectory
	case !o.isDir && !info.Mode().IsRegular():
		// a pipe or a device, which opening could wait on for ever
		return nil, 0, r.failed(target.Virtual, fs.ErrPermission)
	}
	replaces := disposition == dispositionSupersede || disposition == dispositionOverwrite || disposition == dispositionOverwriteIf
	if replaces && o.isDir {
		return nil, 0, statusObjectNameCollision
	}

	empty := !o.isDir && info.Size() == 0
	allowed := g.folderAccess()
	if !o.isDir {
		allowed = g.fileAccess(empty)
	}
	o.fillable = empty
	if replaces && !g.mayWrite(empty) {
		return nil, 0, r.denied(target.Virtual, "allowUserFileOverwrite")
	}
	o.access = desired &^ accessMaximum
	if missing := o.access &^ allowed; missing != 0 {
		return nil, 0, r.denied(target.Virtual, missingRight(missing, o.isDir))
	}
	if desired&accessMaximum != 0 {
		o.access |= allowed
	}
	if options&optionDeleteOnClose != 0 {
		if o.access&accessDelete == 0 || !g.mayDelete(o.isDir) || target.IsRoot() {
			return nil, 0, r.denied(target.Virtual, missingRight(accessDelete, o.isDir))
		}
		if o.isDir && !isEmpty(target.Path) {
			return nil, 0, statusDirectoryNotEmpty
		}
	}
	key := fileKey(r.tree.root, target.Path)
	held := o.access
	if replaces {
		held |= accessWrite
	}
	if state := table.check(key, held, o.share); state != statusSuccess {
		return nil, 0, state
	}

	if !o.isDir {
		reads, writes := o.access&(accessRead|accessExecute) != 0, o.access&(accessWrite|accessAppend) != 0 || replaces
		switch {
		case reads && writes:
			o.flags = os.O_RDWR
		case writes:
			o.flags = os.O_WRONLY
		}
		if reads || writes {
			flags := o.flags
			if replaces {
				flags |= os.O_TRUNC
			}
			if o.file, err = logging.OpenFile(r.log, target.Path, flags, 0); err != nil && desired&accessMaximum != 0 && !replaces {
				// as much as the file on disk allows was asked for
				o.flags = os.O_RDONLY
				o.access &^= accessWrite | accessAppend
				o.file, err = logging.OpenFile(r.log, target.Path, o.flags, 0)
			}
			if err != nil {
				return nil, 0, r.failed(target.Virtual, err)
			}
		}
	}
	action := uint32(actionOpened)
	if replaces {
		action = actionOverwrote
		if disposition == dispositionSupersede {
			action = actionSuperseded
		}
		// what is in it from here on is this client's own, and the streams
		// went with what was in it before
		o.fillable = true
		if r.tree.keepsStreams() {
			logging.FileOp(r.log, "clear streams", target.Path, streams.Clear(target.Path))
		}
		if info, err = o.file.Stat(); err != nil {
			_ = o.file.Close()
			return nil, 0, r.failed(target.Virtual, err)
		}
	}
	o.deleteOnClose = options&optionDeleteOnClose != 0
	table.add(key, o)
	return info, action, statusSuccess
}

// makeTarget makes a file or a folder that is not there. Whoever makes a file
// may do what it likes with it for as long as it has it open: it only sees
// and changes what it wrote itself.
func (r *request) makeTarget(o *open, desired, options uint32) (os.FileInfo, uint32, status) {
	g, target, table := r.tree.grant, o.target, r.c.server.files
	o.isDir = options&optionFolder != 0
	o.created, o.fillable = true, true
	// macOS and Samba ask for the right to change who may access a file along
	// with everything else when they make one. It is left out rather than
	// refused, and so is what there is no such right for.
	o.access = desired & accessOwn
	if desired&accessMaximum != 0 {
		o.access |= accessOwn
	}
	var info os.FileInfo
	var err error
	if o.isDir {
		if g.readOnly || !g.perms.FolderCreate {
			return nil, 0, r.denied(target.Virtual, "allowUserFolderCreate")
		}
		if err = logging.Mkdir(r.log, target.Path, 0o755); err == nil {
			info, err = os.Stat(target.Path)
		}
	} else {
		if g.readOnly || !g.perms.FileCreate {
			return nil, 0, r.denied(target.Virtual, "allowUserFileCreate")
		}
		o.flags = os.O_RDWR
		if o.file, err = logging.OpenFile(r.log, target.Path, o.flags|os.O_CREATE|os.O_EXCL, 0o644); err == nil {
			if info, err = o.file.Stat(); err != nil {
				_ = o.file.Close()
			}
		}
	}
	if err != nil {
		return nil, 0, r.failed(target.Virtual, err)
	}
	o.deleteOnClose = options&optionDeleteOnClose != 0
	table.add(fileKey(r.tree.root, target.Path), o)
	return info, actionCreated, statusSuccess
}

// missingRight names the right of an account that the access asked for takes.
func missingRight(missing uint32, folder bool) string {
	switch {
	case missing&(accessWriteDAC|accessWriteOwner) != 0:
		return "changing who may access a file"
	case folder && missing&accessWrite != 0:
		return "allowUserFileCreate"
	case folder && missing&accessAppend != 0:
		return "allowUserFolderCreate"
	case folder && missing&accessDelete != 0:
		return "allowUserFolderDelete"
	case missing&(accessWrite|accessAppend) != 0:
		return "allowUserFileOverwrite"
	case missing&(accessDelete|accessDeleteChild) != 0:
		return "allowUserFileDelete"
	case missing&(accessRead|accessExecute) != 0:
		return "allowUserFileRetrieve"
	}
	return "access " + hex32(missing)
}

func isEmpty(folder string) bool {
	f, err := os.Open(folder)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = f.Readdirnames(1)
	return errors.Is(err, io.EOF)
}

// createContexts reads the extras of a request to open a file, by their name.
func createContexts(msg []byte, offset, length uint32) (map[string][]byte, bool) {
	rest, ok := part(msg, offset, length)
	if !ok {
		return nil, false
	}
	contexts := make(map[string][]byte)
	for len(rest) > 0 {
		if len(rest) < 16 || len(contexts) > 32 {
			return nil, false
		}
		next := le.Uint32(rest)
		one := rest
		if next != 0 {
			if next < 16 || uint64(next) > uint64(len(rest)) {
				return nil, false
			}
			one = rest[:next]
		}
		name, ok1 := part(one, uint32(le.Uint16(one[4:])), uint32(le.Uint16(one[6:])))
		data, ok2 := part(one, uint32(le.Uint16(one[10:])), le.Uint32(one[12:]))
		if !ok1 || !ok2 {
			return nil, false
		}
		contexts[string(name)] = append([]byte{}, data...)
		if next == 0 {
			break
		}
		rest = rest[next:]
	}
	return contexts, true
}

// answerContexts answers the extras that this server knows. It leaves out
// what it does not grant, a lease or a handle that outlives the connection,
// which is how a client is told so.
func (r *request) answerContexts(asked map[string][]byte, o *open, d description) []byte {
	var b []byte
	last := -1
	add := func(name string, data []byte) {
		if last >= 0 {
			b = pad(b, 8)
			le.PutUint32(b[last:], uint32(len(b)-last))
		}
		last = len(b)
		b = u32(b, 0)
		b = u16(b, 16)
		b = u16(b, uint16(len(name)))
		b = u16(b, 0)
		b = u16(b, 24)
		b = u32(b, uint32(len(data)))
		b = append(b, name...)
		b = zeros(b, 8-len(name))
		b = append(b, data...)
	}
	if _, ok := asked["MxAc"]; ok {
		add("MxAc", u32(u32(nil, 0), r.maximal(o, d)))
	}
	if _, ok := asked["QFid"]; ok {
		add("QFid", zeros(u64(u64(nil, d.id), volumeID(o.tree)), 16))
	}
	return b
}

// maximal is the most the account could ask for of a file that is open.
func (r *request) maximal(o *open, d description) uint32 {
	if o.isDir {
		return r.tree.grant.folderAccess()
	}
	if o.stream != "" {
		return r.tree.grant.streamAccess(d.size == 0) | o.access
	}
	return r.tree.grant.fileAccess(d.size == 0) | o.access
}

// openFile finds the file a request is about.
func (r *request) openFile(id fileID) (*open, status) {
	if id == relatedFile && r.flags&flagRelated != 0 {
		if !r.chain.has {
			return nil, statusFileClosed
		}
		id = r.chain.file
	}
	o := r.sess.files[id.volatile]
	if o == nil || id.persistent != id.volatile || o.tree != r.tree {
		return nil, statusFileClosed
	}
	r.chain.file, r.chain.has = id, true
	return o, statusSuccess
}

func (r *request) closeFile() (status, []byte) {
	o, state := r.openFile(readFileID(r.body[8:]))
	if state != statusSuccess {
		return state, nil
	}
	const wantsAttributes = 1
	b := u16(nil, 60)
	if le.Uint16(r.body[2:])&wantsAttributes == 0 || o.pipe != nil {
		b = zeros(b, 58)
	} else {
		target := r.c.server.files.at(o)
		info, err := os.Stat(target.Path)
		if err != nil {
			b = zeros(b, 58)
		} else {
			d := o.describe(info, target)
			b = zeros(u16(b, wantsAttributes), 4)
			b = d.appendTimes(b)
			b = u64(u64(b, d.allocated), d.size)
			b = u32(b, d.attributes)
		}
	}
	r.sess.closeOpen(o)
	return statusSuccess, b
}

// closeOpen closes a file: it is recorded if something was read or written,
// and deleted if that was asked for and nobody else has it open.
func (s *session) closeOpen(o *open) {
	delete(s.files, o.id)
	if o.pipe != nil {
		return
	}
	server := s.conn.server
	if !o.isDir {
		s.conn.openFiles.Add(-1)
	}
	if o.watch != nil {
		server.watch.remove(o.watch)
	}
	var err error
	o.fileMu.Lock()
	if o.file != nil {
		err = o.file.Close()
		o.file = nil
	}
	o.fileMu.Unlock()

	target := server.files.at(o)
	if o.wrote.Load() > 0 && !o.modified.IsZero() {
		// The time a client gave the file is the one it keeps, whatever was
		// written before or after; Windows puts in that of the last write
		// when the file is closed.
		err = errors.Join(err, logging.Chtimes(s.log, target.Path, time.Time{}, o.modified))
	}
	o.record(target, errors.Join(o.failed, err))
	if o.wrote.Load() > 0 {
		server.watch.changed(target.Path, changeModified)
	}
	if server.files.remove(o) {
		s.discard(o, target)
		server.files.gone(o.node)
	}
}

// record writes what was transferred, as the other servers do.
func (o *open) record(target vfs.Target, err error) {
	log := o.sess.log.With("file", target.Virtual, "share", o.tree.name)
	took := time.Since(o.began).Round(time.Millisecond)
	if o.stream != "" {
		// a part of what a client keeps with a file rather than a transfer
		log.Debug("smb stream closed", "stream", o.stream, "read", o.read.Load(), "wrote", o.wrote.Load(), "took", took, "error", err)
		return
	}
	if wrote := o.wrote.Load(); wrote > 0 || o.created && !o.isDir {
		if err != nil {
			log.Warn("smb upload failed", "bytes", wrote, "took", took, "error", err)
		} else {
			log.Info("smb upload", "bytes", wrote, "took", took)
		}
		return
	}
	if read := o.read.Load(); read > 0 {
		if err != nil {
			log.Info("smb download failed", "bytes", read, "took", took, "error", err)
		} else {
			log.Info("smb download", "bytes", read, "took", took)
		}
	}
}

// discard deletes a file or an empty folder: into the trash, as the HTTP
// server does, or for good when there is none or the folder is one the trash
// has no place for. A file that the client made only to have it deleted when
// it closes it, as a temporary one is, was never there for anyone else.
func (s *session) discard(o *open, target vfs.Target) {
	server := s.conn.server
	log := s.log.With("share", o.tree.name)
	if o.stream != "" {
		err := streams.Remove(target.Path, o.stream)
		logging.FileOp(log, "remove stream", target.Path, err, slog.String("stream", o.stream))
		if err == nil {
			server.watch.changed(target.Path, changeModified)
		}
		return
	}
	info, err := logging.Lstat(log, target.Path)
	if err != nil {
		log.Debug("smb delete found nothing to delete", "file", target.Virtual, "error", err)
		return
	}
	trashFolder := server.settings().cfg.TrashFolder
	served := ""
	if o.tree.folder != "" {
		served = strings.TrimSuffix(o.tree.folder, "/") + target.Virtual
	}
	trashed := trashFolder != "" && served != "" && !trash.IsIndex(served) && !o.created
	switch {
	case o.isDir && !isEmpty(target.Path):
		// something was put into it since it was asked for
		err = errors.New("the folder is not empty")
	case trashed:
		err = trash.Move(log, trashFolder, target.Path, served)
	default:
		err = logging.Remove(log, target.Path)
	}
	if err != nil {
		log.Warn("smb delete failed", "file", target.Virtual, "error", err)
		return
	}
	server.watch.changed(target.Path, changeRemoved)
	if o.isDir {
		log.Info("smb folder delete", "folder", target.Virtual, "trash", trashed)
	} else {
		log.Info("smb delete", "file", target.Virtual, "bytes", info.Size(), "trash", trashed)
	}
}

func (r *request) flush() (status, []byte) {
	o, state := r.openFile(readFileID(r.body[8:]))
	if state != statusSuccess {
		return state, nil
	}
	at := r.c.server.files.at(o).Virtual
	o.fileMu.RLock()
	defer o.fileMu.RUnlock()
	if o.file != nil && o.flags != os.O_RDONLY {
		if err := o.file.Sync(); err != nil {
			return r.failed(at, err), nil
		}
	}
	return statusSuccess, []byte{4, 0, 0, 0}
}

func (r *request) read() (status, []byte) {
	length, offset, least := le.Uint32(r.body[4:]), le.Uint64(r.body[8:]), le.Uint32(r.body[32:])
	o, state := r.openFile(readFileID(r.body[16:]))
	if state != statusSuccess {
		return state, nil
	}
	if length > maxTransfer || !r.paid(length) {
		return statusInvalidParameter, nil
	}
	if o.pipe != nil {
		data, more := o.pipe.next(int(length))
		if data == nil {
			return statusEndOfFile, nil
		}
		if more {
			return statusBufferOverflow, readBody(data)
		}
		return statusSuccess, readBody(data)
	}
	if o.isDir {
		return statusInvalidDeviceRequest, nil
	}
	if o.access&(accessRead|accessExecute) == 0 || !o.created && !r.tree.grant.perms.FileRetrieve {
		return r.denied(r.c.server.files.at(o).Virtual, "allowUserFileRetrieve"), nil
	}
	if offset > 1<<63-1-maxTransfer {
		return statusInvalidParameter, nil
	}
	if r.c.server.files.locked(o, offset, uint64(length), false) {
		return statusFileLockConflict, nil
	}
	b := append(u16(make([]byte, 0, 16+length), 17), headerSize+16, 0)
	b = zeros(b, 12)[:16+length]
	at := r.c.server.files.at(o).Virtual
	n, err := r.c.server.files.readAt(o, b[16:], int64(offset))
	if err != nil && !errors.Is(err, io.EOF) {
		o.failed = err
		return r.failed(at, err), nil
	}
	if n == 0 && length > 0 || n < int(least) {
		return statusEndOfFile, nil
	}
	o.read.Add(int64(n))
	le.PutUint32(b[4:], uint32(n))
	return statusSuccess, b[:16+n]
}

// paid reports whether a request that moves that many bytes used up the
// message numbers for it.
func (r *request) paid(length uint32) bool {
	return length <= uint32(max(r.charge, 1))*(64<<10)
}

func readBody(data []byte) []byte {
	b := append(u16(nil, 17), headerSize+16, 0)
	b = u32(b, uint32(len(data)))
	b = zeros(b, 8)
	return append(b, data...)
}

func (r *request) write() (status, []byte) {
	length, offset := le.Uint32(r.body[4:]), le.Uint64(r.body[8:])
	data, ok := part(r.msg, uint32(le.Uint16(r.body[2:])), length)
	if !ok || length > maxTransfer || !r.paid(length) {
		return statusInvalidParameter, nil
	}
	o, state := r.openFile(readFileID(r.body[16:]))
	if state != statusSuccess {
		return state, nil
	}
	written := func(n int) []byte { return zeros(u32(u32(nil, 17), uint32(n)), 8) }
	if o.pipe != nil {
		if !o.pipe.call(r, data) {
			return statusInvalidParameter, nil
		}
		return statusSuccess, written(len(data))
	}
	if o.isDir {
		return statusInvalidDeviceRequest, nil
	}
	if state := r.mayChange(o); state != statusSuccess {
		return state, nil
	}
	if offset == ^uint64(0) {
		// at the end, wherever that is
		size, err := r.c.server.files.size(o)
		if err != nil {
			return r.failed("", err), nil
		}
		offset = uint64(size)
	}
	if offset > 1<<63-1-maxTransfer {
		return statusInvalidParameter, nil
	}
	if r.c.server.files.locked(o, offset, uint64(length), true) {
		return statusFileLockConflict, nil
	}
	at := r.c.server.files.at(o).Virtual
	n, err := r.c.server.files.writeAt(o, data, int64(offset))
	o.wrote.Add(int64(n))
	if err != nil {
		o.failed = err
		return r.failed(at, err), nil
	}
	return statusSuccess, written(n)
}

// mayChange checks that the content of an open file may be changed, by how it
// was opened and by what the account may do now.
func (r *request) mayChange(o *open) status {
	if o.isDir || o.access&(accessWrite|accessAppend) == 0 || !r.tree.grant.mayWrite(o.fillable) {
		return r.denied(r.c.server.files.at(o).Virtual, "allowUserFileOverwrite")
	}
	return statusSuccess
}

// truncate sets the size of a file.
func (r *request) truncate(o *open, size uint64) status {
	if state := r.mayChange(o); state != statusSuccess {
		return state
	}
	if size > 1<<63-1 {
		return statusInvalidParameter
	}
	at := r.c.server.files.at(o).Virtual
	if err := r.c.server.files.truncate(o, int64(size)); err != nil {
		return r.failed(at, err)
	}
	r.log.Debug("smb truncate", "file", at, "size", size)
	return statusSuccess
}

// rename gives a file or a folder another name, or another folder.
func (r *request) rename(o *open, to string, replace bool) status {
	g, table := r.tree.grant, r.c.server.files
	if o.stream != "" {
		return statusNotSupported
	}
	virtual, err := virtualPath(to)
	if err != nil {
		return statusObjectNameInvalid
	}
	from := table.at(o)
	if o.access&accessDelete == 0 || !g.mayRename() || from.IsRoot() {
		return r.denied(from.Virtual, "allowUserFileCreate and allowUserFileDelete")
	}
	folder := locate(r.tree.root, parentOf(virtual))
	if !folder.Valid {
		return statusAccessDenied
	}
	// the last part keeps the spelling the client gave it, which may be all
	// that is to change
	wanted := vfs.AsFolder(folder.Virtual) + virtual[strings.LastIndex(virtual, "/")+1:]
	target := r.tree.root.Resolve("/", wanted)
	if existing := locate(r.tree.root, wanted); existing.Valid && fileKey(r.tree.root, existing.Path) != fileKey(r.tree.root, from.Path) {
		if _, err := os.Lstat(existing.Path); err == nil {
			target = existing
		}
	}
	if !target.Valid || target.IsRoot() {
		return statusAccessDenied
	}

	table.mu.Lock()
	defer table.mu.Unlock()
	from = o.target
	oldKey, newKey := fileKey(r.tree.root, from.Path), fileKey(r.tree.root, target.Path)
	if parent, err := os.Stat(filepath.Dir(target.Path)); err != nil || !parent.IsDir() {
		return statusObjectPathNotFound
	}
	if strings.HasPrefix(newKey, oldKey+string(os.PathSeparator)) {
		return statusInvalidParameter
	}
	if info, err := logging.Lstat(r.log, target.Path); err == nil && oldKey != newKey {
		if !replace {
			return statusObjectNameCollision
		}
		if info.IsDir() || o.isDir {
			return statusAccessDenied
		}
		if !g.perms.FileOverwrite {
			return r.denied(target.Virtual, "allowUserFileOverwrite")
		}
		if table.nodes[newKey] != nil {
			return statusAccessDenied
		}
	}
	reopen := func() {}
	if onWindows {
		reopen = table.release(oldKey)
	}
	err = logging.Rename(r.log, from.Path, target.Path)
	if err == nil {
		table.moved(r.tree.root, from, target, oldKey, newKey)
	}
	reopen()
	if err != nil {
		return r.failed(from.Virtual, err)
	}
	r.c.server.watch.moved(from.Path, target.Path)
	r.log.Info("smb rename", "from", from.Virtual, "to", target.Virtual, "share", r.tree.name)
	return statusSuccess
}

// release closes a file, or all the files in a folder, for everyone who has
// them open, and returns what opens them again. Windows renames neither while
// one of them is open. The table is locked, and stays so until then. Whoever
// reads or writes locks one file at a time, so nobody waits for another of
// these with one of them locked.
func (t *fileTable) release(key string) func() {
	var opens, held []*open
	for other, n := range t.nodes {
		if other == key || strings.HasPrefix(other, key+string(os.PathSeparator)) {
			opens = slices.AppendSeq(opens, maps.Keys(n.opens))
		}
	}
	for _, o := range opens {
		o.fileMu.Lock()
		if o.file == nil {
			o.fileMu.Unlock()
			continue
		}
		_ = o.file.Close()
		o.file = nil
		held = append(held, o)
	}
	return func() {
		for _, o := range held {
			var err error
			if o.file, err = os.OpenFile(o.target.Path, o.flags, 0); err != nil {
				o.file, o.failed = nil, err
			}
			o.fileMu.Unlock()
		}
	}
}

func parentOf(virtual string) string {
	if i := strings.LastIndex(virtual, "/"); i > 0 {
		return virtual[:i]
	}
	return "/"
}
