package smb

import (
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// rawClient sends requests as they are written, for what no client library
// does. Its session is made up rather than logged in.
type rawClient struct {
	t    testing.TB
	conn net.Conn
	c    *conn
	sess *session
	tree uint32
	next uint64
}

// established is a connection with a session of john, as it is after a login
// by SMB 2.1.
func established(s *Server, raw net.Conn) (*conn, *session) {
	c := newConn(s, raw)
	c.negotiated, c.dialect = true, dialect210
	c.loggedIn.Store(true)
	sess := &session{conn: c, log: c.log, user: "john", established: true, sign: hmacSigner{[]byte("sixteen byte key")},
		trees: make(map[uint32]*tree), files: make(map[uint64]*open), nextTree: 1, nextFile: 1, began: time.Now()}
	s.addSession(sess)
	c.sessions[sess.id] = sess
	return c, sess
}

func (f *fixture) raw(t *testing.T) *rawClient {
	t.Helper()
	here, there := net.Pipe()
	c, sess := established(f.Server, there)
	ended := make(chan struct{})
	go func() { defer close(ended); c.serve() }()
	t.Cleanup(func() { _ = here.Close(); <-ended })
	r := &rawClient{t: t, conn: here, c: c, sess: sess}
	path := encodeText(nil, `\\server\files`)
	body := append(u16(u16(u16(u16(nil, 9), 0), headerSize+8), uint16(len(path))), path...)
	a := r.ask(cmdTreeConnect, body)
	if a.state != statusSuccess {
		t.Fatalf("no share: %v", a.state)
	}
	r.tree = a.tree
	return r
}

func (r *rawClient) message(command uint16, body []byte, flags uint32, next uint32) []byte {
	b := append([]byte(nil), "\xfeSMB"...)
	b = u16(u16(b, headerSize), 1)
	b = u32(b, 0)
	b = u16(u16(b, command), 64)
	b = u32(u32(b, flags|flagSigned), next)
	b = u64(b, r.next)
	r.next++
	b = u32(u32(b, 0), r.tree)
	b = zeros(u64(b, r.sess.id), 16)
	b = append(b, body...)
	if next != 0 {
		b = zeros(b, int(next)-len(b))
	}
	tag := r.sess.sign.sum(b)
	copy(b[48:], tag[:])
	return b
}

func (r *rawClient) send(messages ...[]byte) {
	r.t.Helper()
	var all []byte
	for _, m := range messages {
		all = append(all, m...)
	}
	_ = r.conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := r.conn.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(all))), all...)); err != nil {
		r.t.Fatal(err)
	}
}

type answer struct {
	state status
	id    uint64
	tree  uint32
	async uint64
	body  []byte
}

// receive reads one message, which holds one answer or several.
func (r *rawClient) receive() ([]answer, error) {
	var length [4]byte
	if _, err := io.ReadFull(r.conn, length[:]); err != nil {
		return nil, err
	}
	b := make([]byte, binary.BigEndian.Uint32(length[:]))
	if _, err := io.ReadFull(r.conn, b); err != nil {
		return nil, err
	}
	var all []answer
	for {
		next := le.Uint32(b[20:])
		one := b
		if next != 0 {
			one = b[:next]
		}
		if !verify(r.sess.sign, one) {
			r.t.Error("an answer is not signed")
		}
		a := answer{state: status(le.Uint32(one[8:])), id: le.Uint64(one[24:]), body: one[headerSize:]}
		if le.Uint32(one[16:])&flagAsync != 0 {
			a.async = le.Uint64(one[32:])
		} else {
			a.tree = le.Uint32(one[36:])
		}
		all = append(all, a)
		if next == 0 {
			return all, nil
		}
		b = b[next:]
	}
}

func (r *rawClient) hear() answer {
	r.t.Helper()
	_ = r.conn.SetDeadline(time.Now().Add(10 * time.Second))
	all, err := r.receive()
	if err != nil {
		r.t.Fatal(err)
	}
	return all[0]
}

func (r *rawClient) ask(command uint16, body []byte) answer {
	r.t.Helper()
	r.send(r.message(command, body, 0, 0))
	return r.hear()
}

func createBody(name string, access, share, disposition, options uint32) []byte {
	text := encodeText(nil, name)
	b := zeros(u32(zeros(u16(nil, 57), 2), 2), 16)
	b = u32(u32(u32(b, access), 0), share)
	b = u32(u32(b, disposition), options)
	b = u16(u16(b, headerSize+56), uint16(len(text)))
	b = u32(u32(b, 0), 0)
	return append(append(b, text...), 0)
}

const shareAll = shareRead | shareWrite | shareDelete

func (r *rawClient) open(name string, access, share, disposition, options uint32) (fileID, status) {
	r.t.Helper()
	a := r.ask(cmdCreate, createBody(name, access, share, disposition, options))
	if a.state != statusSuccess {
		return fileID{}, a.state
	}
	return readFileID(a.body[64:]), a.state
}

func withFile(b []byte, id fileID) []byte { return u64(u64(b, id.persistent), id.volatile) }

func (r *rawClient) close(id fileID) status {
	r.t.Helper()
	return r.ask(cmdClose, withFile(u32(u16(u16(nil, 24), 0), 0), id)).state
}

func writeBody(id fileID, offset uint64, data []byte) []byte {
	b := u32(u16(u16(nil, 49), headerSize+48), uint32(len(data)))
	b = withFile(u64(b, offset), id)
	return append(zeros(b, 16), data...)
}

func readRequest(id fileID, offset uint64, length uint32) []byte {
	b := u32(append(u16(nil, 49), 0, 0), length)
	b = withFile(u64(b, offset), id)
	return append(zeros(b, 16), 0)
}

func lockBody(id fileID, offset, length uint64, flags uint32) []byte {
	b := withFile(u32(u16(u16(nil, 48), 1), 0), id)
	return u32(u32(u64(u64(b, offset), length), flags), 0)
}

func notifyBody(id fileID, room, filter uint32) []byte {
	return u32(u32(withFile(u32(u16(u16(nil, 32), 0), room), id), filter), 0)
}

func infoBody(kind, class byte, id fileID, data []byte) []byte {
	b := u32(append(u16(nil, 33), kind, class), uint32(len(data)))
	b = u32(u16(u16(b, headerSize+32), 0), 0)
	return append(withFile(b, id), data...)
}

func queryBody(kind, class byte, id fileID, room uint32) []byte {
	b := u32(append(u16(nil, 41), kind, class), room)
	b = zeros(b, 16)
	return append(withFile(b, id), 0)
}

func ioctlRequest(code uint32, id fileID, input []byte) []byte {
	b := withFile(u32(u16(u16(nil, 57), 0), code), id)
	b = u32(u32(u32(b, headerSize+56), uint32(len(input))), 0)
	b = u32(u32(u32(u32(u32(b, 0), 0), 4096), 1), 0)
	return append(b, input...)
}

func renameBody(id fileID, to string) []byte {
	name := encodeText(nil, to)
	return infoBody(infoFile, 10, id, append(u32(zeros(nil, 16), uint32(len(name))), name...))
}

func want(t *testing.T, got, wanted status) {
	t.Helper()
	if got != wanted {
		t.Fatalf("status %q, want %q", got, wanted)
	}
}

func TestLocks(t *testing.T) {
	f := start(t, nil)
	one, two := f.raw(t), f.raw(t)
	const rw = accessRead | accessWrite
	a, state := one.open("a", rw, shareAll, dispositionCreate, 0)
	want(t, state, statusSuccess)
	b, state := two.open("A", rw, shareAll, dispositionOpen, 0)
	if !f.root.CaseInsensitive() {
		// found by locate all the same
		want(t, state, statusSuccess)
	}
	want(t, one.ask(cmdWrite, writeBody(a, 0, make([]byte, 100))).state, statusSuccess)

	const exclusive, unlock, noWait = 2, 4, 16
	want(t, one.ask(cmdLock, lockBody(a, 10, 10, exclusive|noWait)).state, statusSuccess)
	want(t, two.ask(cmdLock, lockBody(b, 19, 5, exclusive|noWait)).state, statusLockNotGranted)
	want(t, two.ask(cmdLock, lockBody(b, 20, 5, exclusive|noWait)).state, statusSuccess)
	want(t, two.ask(cmdWrite, writeBody(b, 15, []byte("x"))).state, statusFileLockConflict)
	want(t, two.ask(cmdRead, readRequest(b, 0, 11)).state, statusFileLockConflict)
	want(t, two.ask(cmdRead, readRequest(b, 0, 10)).state, statusSuccess)
	want(t, one.ask(cmdWrite, writeBody(a, 15, []byte("x"))).state, statusSuccess)
	want(t, one.ask(cmdLock, lockBody(a, 10, 9, unlock)).state, statusRangeNotLocked)

	// one that waits is told so, and gets the lock once it is free
	want(t, two.ask(cmdLock, lockBody(b, 10, 10, exclusive)).state, statusPending)
	want(t, one.ask(cmdLock, lockBody(a, 10, 10, unlock)).state, statusSuccess)
	want(t, two.hear().state, statusSuccess)
	// and closing the file gives it back
	want(t, one.ask(cmdLock, lockBody(a, 10, 10, exclusive)).state, statusPending)
	want(t, two.close(b), statusSuccess)
	want(t, one.hear().state, statusSuccess)
	want(t, one.close(a), statusSuccess)
	if len(f.files.nodes) != 0 {
		t.Fatalf("%d files are still open", len(f.files.nodes))
	}
}

// A file that is closed while it waits for a lock must not get it.
func TestAWaitingLockEndsWithItsFile(t *testing.T) {
	f := start(t, nil)
	one, two := f.raw(t), f.raw(t)
	a, _ := one.open("a", accessWrite, shareAll, dispositionCreate, 0)
	b, _ := two.open("a", accessWrite, shareAll, dispositionOpen, 0)
	want(t, one.ask(cmdLock, lockBody(a, 0, 10, 2)).state, statusSuccess)
	want(t, two.ask(cmdLock, lockBody(b, 0, 10, 2)).state, statusPending)
	two.send(two.message(cmdClose, withFile(u32(u16(u16(nil, 24), 0), 0), b), 0, 0))
	got := map[status]bool{two.hear().state: true, two.hear().state: true}
	if !got[statusSuccess] || !got[statusRangeNotLocked] {
		t.Fatalf("got %v", got)
	}
}

func TestSharing(t *testing.T) {
	f := start(t, nil)
	one, two := f.raw(t), f.raw(t)
	a, _ := one.open("a", accessWrite, shareRead, dispositionCreate, 0)
	_, state := two.open("a", accessWrite, shareAll, dispositionOpen, 0)
	want(t, state, statusSharingViolation)
	_, state = two.open("a", accessRead, shareRead, dispositionOpen, 0)
	want(t, state, statusSharingViolation) // it does not let the first go on writing
	b, state := two.open("a", accessRead, shareRead|shareWrite, dispositionOpen, 0)
	want(t, state, statusSuccess)
	c, state := two.open("a", accessReadAttr, 0, dispositionOpen, 0)
	want(t, state, statusSuccess)
	for _, id := range []fileID{b, c} {
		want(t, two.close(id), statusSuccess)
	}
	want(t, one.close(a), statusSuccess)

	// a file goes when the last one closes it, and nobody opens it meanwhile
	a, _ = one.open("a", accessDelete, shareAll, dispositionOpen, 0)
	b, _ = two.open("a", accessRead, shareAll, dispositionOpen, 0)
	want(t, one.ask(cmdSetInfo, infoBody(infoFile, 13, a, []byte{1})).state, statusSuccess)
	want(t, one.close(a), statusSuccess)
	_, state = one.open("a", accessRead, shareAll, dispositionOpen, 0)
	want(t, state, statusDeletePending)
	if _, err := os.Stat(filepath.Join(f.dir, "a")); err != nil {
		t.Fatal("the file went while it was open")
	}
	want(t, two.close(b), statusSuccess)
	if _, err := os.Stat(filepath.Join(f.dir, "a")); err == nil {
		t.Fatal("the file is still there")
	}
}

// A folder that is renamed takes what is open below it along.
func TestRenamedFolderKeepsOpenFiles(t *testing.T) {
	f := start(t, nil)
	r := f.raw(t)
	folder, _ := r.open("one", accessDelete|accessRead, shareAll, dispositionCreate, optionFolder)
	file, _ := r.open(`one\a`, accessWrite|accessDelete, shareAll, dispositionCreate, 0)
	want(t, r.ask(cmdSetInfo, renameBody(folder, "two")).state, statusSuccess)
	want(t, r.ask(cmdWrite, writeBody(file, 0, []byte("x"))).state, statusSuccess)
	want(t, r.ask(cmdSetInfo, infoBody(infoFile, 13, file, []byte{1})).state, statusSuccess)
	want(t, r.close(file), statusSuccess)
	if left, _ := os.ReadDir(filepath.Join(f.dir, "two")); len(left) != 0 {
		t.Fatalf("left = %v", left)
	}
	// into itself it cannot go
	want(t, r.ask(cmdSetInfo, renameBody(folder, `two\three`)).state, statusInvalidParameter)
}

// asOnWindows has the server go by the rules of Windows, for as long as the
// test runs. It is called before the server is started.
func asOnWindows(t *testing.T) {
	was := onWindows
	onWindows = true
	t.Cleanup(func() { onWindows = was })
}

// Windows renames no folder while a file in it is open, so the files are
// closed for it and opened again, whoever has them open, also while they are
// in use.
func TestRenamedFolderOnWindows(t *testing.T) {
	asOnWindows(t)
	f := start(t, nil)
	r, other := f.raw(t), f.raw(t)
	folder, _ := r.open("0", accessDelete|accessRead, shareAll, dispositionCreate, optionFolder)
	const rw = accessRead | accessWrite
	a, state := other.open(`0\a`, rw, shareAll, dispositionCreate, 0)
	want(t, state, statusSuccess)
	b, state := other.open(`0\b`, rw, shareAll, dispositionCreate, 0)
	want(t, state, statusSuccess)
	want(t, other.ask(cmdWrite, writeBody(a, 0, []byte("content"))).state, statusSuccess)
	want(t, other.ask(cmdWrite, writeBody(b, 0, []byte("content"))).state, statusSuccess)
	before := other.sess.files[a.volatile].file

	copied := make(chan status)
	go func() {
		defer close(copied)
		for i := range 300 {
			from, to := a, b
			if i%2 == 1 {
				from, to = b, a
			}
			input := u32(u32(zeros(u64(nil, from.volatile), 16), 1), 0)
			input = u32(u32(u64(u64(input, 0), 0), 7), 0)
			if state := other.ask(cmdIoctl, ioctlRequest(ioctlCopyChunk, to, input)).state; state != statusSuccess {
				copied <- state
				return
			}
		}
	}()
	name := ""
	for i := 1; ; i++ {
		name = strconv.Itoa(i)
		want(t, r.ask(cmdSetInfo, renameBody(folder, name)).state, statusSuccess)
		select {
		case state, failed := <-copied:
			if failed {
				t.Fatalf("a copy failed: %v", state)
			}
		default:
			continue
		}
		break
	}
	if other.sess.files[a.volatile].file == before {
		t.Error("the file was not closed for the rename")
	}
	want(t, other.ask(cmdWrite, writeBody(a, 7, []byte("!"))).state, statusSuccess)
	if got, err := os.ReadFile(filepath.Join(f.dir, name, "a")); err != nil || string(got) != "content!" {
		t.Fatalf("%q, %v", got, err)
	}
}

// The names macOS makes of those Windows cannot have stay as they are there.
func TestNamesOnWindows(t *testing.T) {
	asOnWindows(t)
	f := start(t, nil)
	r := f.raw(t)
	const sent = "a\uf022b\uf029"
	id, state := r.open(sent, accessWrite, shareAll, dispositionCreate, 0)
	want(t, state, statusSuccess)
	want(t, r.close(id), statusSuccess)
	entries, err := f.mount(t, "john", "files").ReadDir("")
	if err != nil || len(entries) != 1 || entries[0].Name() != sent {
		t.Fatalf("entries = %v, %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, sent)); err != nil {
		t.Fatal(err)
	}
}

// A copy sets the time of the original and closes the file, which keeps it.
func TestAGivenTimeIsKept(t *testing.T) {
	f := start(t, nil)
	r := f.raw(t)
	stamp := time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC)
	id, _ := r.open("a", accessWrite|accessWriteAttr, shareAll, dispositionCreate, 0)
	want(t, r.ask(cmdWrite, writeBody(id, 0, []byte("one"))).state, statusSuccess)
	times := zeros(u64(zeros(nil, 16), filetime(stamp)), 16)
	want(t, r.ask(cmdSetInfo, infoBody(infoFile, 4, id, times)).state, statusSuccess)
	want(t, r.ask(cmdWrite, writeBody(id, 3, []byte("two"))).state, statusSuccess)
	want(t, r.close(id), statusSuccess)
	info, err := os.Stat(filepath.Join(f.dir, "a"))
	if err != nil || !info.ModTime().Equal(stamp) || info.Size() != 6 {
		t.Fatalf("%v, %v", info, err)
	}
}

func changesOf(t *testing.T, a answer) (list []change) {
	t.Helper()
	want(t, a.state, statusSuccess)
	b := a.body[8:]
	for {
		next, size := le.Uint32(b), le.Uint32(b[8:])
		list = append(list, change{le.Uint32(b[4:]), decodeText(b[12 : 12+size])})
		if next == 0 {
			return list
		}
		b = b[next:]
	}
}

func TestChangesAreTold(t *testing.T) {
	f := start(t, nil)
	r, other := f.raw(t), f.raw(t)
	const all = filterNames | filterContent
	folder, _ := r.open("", accessRead, shareAll, dispositionOpen, optionFolder)
	watch := func() uint64 {
		a := r.ask(cmdChangeNotify, notifyBody(folder, 4096, all))
		want(t, a.state, statusPending)
		return a.async
	}

	// what is done over SMB, at once
	watch()
	began := time.Now()
	id, _ := other.open("new", accessWrite, shareAll, dispositionCreate, 0)
	if got := changesOf(t, r.hear()); got[0] != (change{changeAdded, "new"}) {
		t.Fatalf("changes = %v", got)
	}
	if took := time.Since(began); took > time.Second {
		t.Errorf("it took %v", took)
	}
	want(t, other.close(id), statusSuccess)

	// what is done on the disk, before long, and nothing twice
	watch()
	if err := os.WriteFile(filepath.Join(f.dir, "disk"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := changesOf(t, r.hear()); len(got) != 1 || got[0].path != "disk" || got[0].action != changeAdded {
		t.Fatalf("changes = %v", got)
	}

	// a request the client gives up
	watch()
	r.next-- // a cancel has the number of what it cancels
	r.send(r.message(cmdCancel, []byte{4, 0, 0, 0}, 0, 0))
	want(t, r.hear().state, statusCancelled)

	// and one whose folder is closed
	watch()
	r.send(r.message(cmdClose, withFile(u32(u16(u16(nil, 24), 0), 0), folder), 0, 0))
	got := map[status]bool{r.hear().state: true, r.hear().state: true}
	if !got[statusSuccess] || !got[statusNotifyCleanup] {
		t.Fatalf("got %v", got)
	}
}

// What clients send in one message: open, ask, close, by way of a file they
// do not know the number of yet.
func TestRelatedRequests(t *testing.T) {
	f := start(t, nil)
	r := f.raw(t)
	three := func(name string) []answer {
		body := createBody(name, accessReadAttr, shareAll, dispositionOpen, 0)
		r.send(
			r.message(cmdCreate, body, 0, uint32(headerSize+len(body)+7)&^7),
			r.message(cmdQueryInfo, queryBody(infoFile, 5, relatedFile, 100), flagRelated, headerSize+48),
			r.message(cmdClose, withFile(u32(u16(u16(nil, 24), 0), 0), relatedFile), flagRelated, 0))
		_ = r.conn.SetDeadline(time.Now().Add(10 * time.Second))
		all, err := r.receive()
		if err != nil || len(all) != 3 {
			t.Fatalf("%d answers, %v", len(all), err)
		}
		return all
	}
	for _, a := range three("") {
		want(t, a.state, statusSuccess)
	}
	for _, a := range three("nothing") {
		want(t, a.state, statusObjectNameNotFound)
	}
	if len(r.sess.files) != 0 {
		t.Fatal("a file is still open")
	}
}

func TestTamperedRequestsEndTheConnection(t *testing.T) {
	f := start(t, nil)
	gone := func(r *rawClient) {
		t.Helper()
		_ = r.conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := r.receive(); err == nil {
			t.Error("it was answered")
		}
	}
	echo := []byte{4, 0, 0, 0}

	r := f.raw(t)
	m := r.message(cmdEcho, echo, 0, 0)
	m[len(m)-1] ^= 1
	r.send(m)
	gone(r)

	// a message that was recorded and is sent again
	r = f.raw(t)
	m = r.message(cmdEcho, echo, 0, 0)
	r.send(m)
	want(t, r.hear().state, statusSuccess)
	r.send(m)
	gone(r)

	// more than any request may have
	r = f.raw(t)
	if _, err := r.conn.Write(binary.BigEndian.AppendUint32(nil, maxMessage+1)); err != nil {
		t.Fatal(err)
	}
	gone(r)

	// one that is not signed is refused
	r = f.raw(t)
	m = r.message(cmdEcho, echo, 0, 0)
	le.PutUint32(m[16:], 0)
	r.send(m)
	want(t, r.hear().state, statusAccessDenied)
}

// Before it has logged in, a client gets nothing but the login.
func TestNothingBeforeTheLogin(t *testing.T) {
	f := start(t, nil)
	here, there := net.Pipe()
	c := newConn(f.Server, there)
	go c.serve()
	defer func() { _ = here.Close(); <-c.done }()
	_ = here.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := here.Write(binary.BigEndian.AppendUint32(nil, maxEarlyMessage+1)); err != nil {
		t.Fatal(err)
	}
	if _, err := here.Read(make([]byte, 1)); err == nil {
		t.Fatal("a long message was taken before the login")
	}
}

func FuzzRequest(f *testing.F) {
	id := fileID{1, 1}
	text := encodeText(nil, "*")
	list := withFile(u32(append(u16(nil, 33), listIDBoth, 0), 0), id)
	list = append(u32(u16(u16(list, headerSize+32), uint16(len(text))), 4096), text...)
	ioctl := func(code uint32, input []byte) []byte { return ioctlRequest(code, id, input) }
	for command, bodies := range map[uint16][][]byte{
		cmdNegotiate:    {append(zeros(u16(u16(nil, 36), 1), 32), 0x11, 3)},
		cmdSessionSetup: {append(zeros(u16(nil, 25), 22), spnegoOffer()...)},
		cmdTreeConnect:  {append(u16(u16(u16(u16(nil, 9), 0), headerSize+8), 2), 'a', 0)},
		cmdCreate: {createBody(`dir\b`, 0x80000000, 7, 3, 0), createBody("dir", 1, 7, 1, 1),
			createBody("file:s", 0x02000000, 7, 5, 0), createBody("dir:s:$DATA", accessOwn, 7, 0, optionDeleteOnClose)},
		cmdClose:          {withFile(u32(u16(u16(nil, 24), 1), 0), id)},
		cmdFlush:          {withFile(zeros(u16(nil, 24), 6), id)},
		cmdRead:           {readRequest(id, 0, 100)},
		cmdWrite:          {writeBody(id, 0, []byte("abc")), writeBody(fileID{4, 4}, 1, []byte("abc")), writeBody(fileID{3, 3}, 0, []byte("abc"))},
		cmdLock:           {lockBody(id, 0, 10, 18)},
		cmdIoctl:          {ioctl(ioctlValidate, zeros(nil, 24)), ioctl(ioctlCopyChunk, zeros(nil, 56)), ioctl(ioctlResumeKey, nil)},
		cmdQueryDirectory: {list},
		cmdChangeNotify:   {notifyBody(fileID{2, 2}, 100, 3)},
		cmdQueryInfo:      {queryBody(1, 18, id, 1000), queryBody(1, 22, id, 1000), queryBody(1, 18, fileID{4, 4}, 1000), queryBody(2, 5, id, 1000), queryBody(3, 0, id, 1000)},
		cmdSetInfo:        {infoBody(1, 20, fileID{4, 4}, u64(nil, 9)), infoBody(1, 13, id, []byte{1}), infoBody(1, 10, id, append(u32(zeros(nil, 16), 2), 'z', 0)), infoBody(1, 4, id, zeros(nil, 40))},
		cmdOplockBreak:    {zeros(nil, 24)},
	} {
		for _, body := range bodies {
			f.Add(command, uint32(1), body)
		}
	}
	f.Fuzz(func(t *testing.T, command uint16, treeID uint32, body []byte) {
		if len(body) > maxEarlyMessage {
			return
		}
		x := start(t, nil)
		if err := os.MkdirAll(filepath.Join(x.dir, "dir"), 0o755); err != nil {
			t.Fatal(err)
		}
		here, there := net.Pipe()
		defer here.Close()
		c, sess := established(x.Server, there)
		drained := make(chan struct{})
		go func() {
			defer close(drained)
			for {
				select {
				case m := <-c.out:
					if len(m.wire()) > maxMessage {
						t.Error("the answer is too long")
					}
				case <-c.ended:
					return
				}
			}
		}()
		g := x.grant("john", "files")
		root, err := g.root()
		if err != nil {
			t.Fatal(err)
		}
		sess.trees[1] = &tree{id: 1, name: "files", root: root, folder: "/", grant: g}
		sess.trees[2] = &tree{id: 2, name: "IPC$", pipe: true}
		r := &rawClient{t: t, sess: sess, tree: 1}
		for _, body := range [][]byte{
			createBody("file", accessOwn, 7, 3, 0), createBody("", accessRead, 7, 1, 1), createBody("other", accessOwn, 7, 3, 0),
			createBody("other:stream", accessOwn, 7, 3, 0),
		} {
			if err := c.process(r.message(cmdCreate, body, 0, 0), sess); err != nil {
				t.Fatal(err)
			}
		}
		r.tree = treeID
		_ = c.process(r.message(command, body, 0, 0), sess)
		_ = c.process(r.message(command, body, flagRelated, 0), sess)
		sess.close("done")
		c.end()
		<-drained
		// whatever was asked for, it stayed in the folder
		if entries, err := os.ReadDir(filepath.Dir(x.dir)); err != nil || len(entries) != 1 {
			t.Fatalf("entries beside the folder: %v, %v", entries, err)
		}
	})
}

func FuzzMessage(f *testing.F) {
	f.Add([]byte("\xfeSMB"))
	f.Add([]byte("\xffSMB\x72" + string(make([]byte, 30)) + "\x02SMB 2.???\x00"))
	f.Add([]byte("\xfdSMB" + string(make([]byte, 60))))
	h := append([]byte("\xfeSMB\x40\x00\x01\x00"), make([]byte, 56)...)
	hello := zeros(u16(u16(nil, 36), 1), 32)
	f.Add(append(append(h[:len(h):len(h)], hello...), 0x11, 3))
	s := &Server{log: discard(), sessions: make(map[uint64]*session), conns: make(map[*conn]struct{}), files: newFileTable()}
	s.snapshot.Store(&settings{users: make(map[string]*account)})
	f.Fuzz(func(t *testing.T, message []byte) {
		here, there := net.Pipe()
		defer here.Close()
		c := newConn(s, there)
		defer c.end()
		for range 3 {
			if c.receive(append([]byte(nil), message...)) != nil {
				return
			}
		}
	})
}

func FuzzLogin(f *testing.F) {
	f.Add(spnegoOffer())
	f.Add([]byte("NTLMSSP\x00\x01\x00\x00\x00\x07\x82\x08\xa2"))
	f.Fuzz(func(t *testing.T, token []byte) {
		var l login
		who := func(string) (string, string, bool) { return "john", "x", true }
		for range 2 {
			if _, done, _, err := l.step(token, "server", who); err != nil {
				return
			} else if done != nil {
				t.Fatal("logged in")
			}
		}
		_, _ = (&ntlmLogin{}).begin(token, "server")
	})
}

func FuzzPipe(f *testing.F) {
	bind := u32(u16(u16(nil, 4280), 4280), 0)
	bind = append(u32(bind, 1), 0, 0, 1, 0)
	bind = append(append(bind, interfaceSrvsvc...), syntaxNDR...)
	x := &request{c: &conn{server: &Server{name: "server", log: discard()}}, sess: &session{user: "john"}}
	x.c.server.snapshot.Store(&settings{users: map[string]*account{}})
	if p := (&pipe{}); !p.call(x, rpcMessage(rpcBind, 3, 1, bind)) || !p.bound {
		f.Fatal("the bind was not taken")
	}
	for operation, stub := range map[uint16][]byte{
		callShareEnum:     u32(u32(nil, 0), 1),
		callShareGetInfo:  u32(appendNDRText(u32(nil, 0), "files"), 1),
		callServerGetInfo: u32(u32(nil, 0), 101),
	} {
		f.Add(append(u16(u16(u32(nil, uint32(len(stub))), 0), operation), stub...))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		if len(body) > 60000 {
			return
		}
		p := &pipe{bound: true}
		p.call(x, rpcMessage(rpcRequest, 3, 1, body))
		for range 100 {
			if data, _ := p.next(1000); data == nil {
				break
			}
		}
		p.call(x, rpcMessage(rpcBind, 3, 1, body))
		p.call(x, body)
	})
}

func FuzzNames(f *testing.F) {
	f.Add(`dir\a*b?.txt`, `dir`)
	f.Add("<.\"\uf022\uf028", "a.b.c")
	f.Add(`dir\a:b:$DATA`, `a::$DATA`)
	f.Fuzz(func(t *testing.T, a, b string) {
		matches(a, b)
		if len(a) < 100 && len(b) < 100 {
			matches(b, a)
		}
		if path, stream, err := splitStream(a); err == nil && strings.ContainsAny(stream, ":/\\\x00") {
			t.Fatalf("%q became %q and the stream %q", a, path, stream)
		}
		if virtual, err := virtualPath(a); err == nil && (virtual[0] != '/' || filepath.Clean(virtual) != virtual) {
			t.Fatalf("%q became %q", a, virtual)
		}
	})
}
