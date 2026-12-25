package smb

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mailsvb/go-fs/internal/config"
	"github.com/mailsvb/go-fs/internal/streams"
)

const (
	readWrite      = accessRead | accessWrite
	classStreams   = 22
	classAll       = 18
	classEndOfFile = 20
	classDelete    = 13
)

// withStreams is a server on a disk that keeps streams, or no test.
func withStreams(t *testing.T, tune func(*config.SMB), users ...config.User) *fixture {
	t.Helper()
	f := start(t, tune, users...)
	if !streams.Supported(f.dir) {
		t.Skip("the disk has no extended attributes")
	}
	return f
}

func (f *fixture) file(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(f.dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func (r *rawClient) content(id fileID) string {
	r.t.Helper()
	a := r.ask(cmdRead, readRequest(id, 0, 60000))
	if a.state == statusEndOfFile {
		return ""
	}
	if a.state != statusSuccess {
		r.t.Fatalf("read: %v", a.state)
	}
	return string(a.body[16 : 16+le.Uint32(a.body[4:])])
}

// put makes a stream or opens it, and writes to it.
func (r *rawClient) put(name, content string) status {
	r.t.Helper()
	id, state := r.open(name, accessWrite, shareAll, dispositionOpenIf, 0)
	if state != statusSuccess {
		return state
	}
	state = r.ask(cmdWrite, writeBody(id, 0, []byte(content))).state
	r.close(id)
	return state
}

func (r *rawClient) streams(name string) (names []string) {
	r.t.Helper()
	id, state := r.open(name, accessReadAttr, shareAll, dispositionOpen, 0)
	if state != statusSuccess {
		r.t.Fatalf("open: %v", state)
	}
	defer r.close(id)
	a := r.ask(cmdQueryInfo, queryBody(infoFile, classStreams, id, 4096))
	if a.state != statusSuccess {
		r.t.Fatalf("streams: %v", a.state)
	}
	b := a.body[8 : 8+le.Uint32(a.body[4:])]
	for len(b) > 0 {
		names = append(names, decodeText(b[24:24+le.Uint32(b[4:])]))
		next := le.Uint32(b)
		if next == 0 {
			break
		}
		b = b[next:]
	}
	return names
}

func (r *rawClient) features() uint32 {
	r.t.Helper()
	id, _ := r.open("", accessReadAttr, shareAll, dispositionOpen, 0)
	defer r.close(id)
	return le.Uint32(r.ask(cmdQueryInfo, queryBody(infoFilesystem, 5, id, 100)).body[8:])
}

// The Files app of iOS takes a share that does not say it has named streams
// for read-only.
func TestStreamsAreAnnounced(t *testing.T) {
	const namedStreams = 0x00040000
	f := withStreams(t, nil)
	f.file(t, "a", "content")
	r := f.raw(t)
	if r.features()&namedStreams == 0 {
		t.Error("the share does not say that it has streams")
	}
	was := keepsStreams
	keepsStreams = func(string) bool { return false }
	defer func() { keepsStreams = was }()
	if r.features()&namedStreams != 0 {
		t.Error("the share says that it has streams the disk does not keep")
	}
	_, state := r.open("a:s", accessRead, shareAll, dispositionOpen, 0)
	want(t, state, statusObjectNameNotFound)
	_, state = r.open("a:s", accessWrite, shareAll, dispositionCreate, 0)
	want(t, state, statusObjectNameInvalid)
}

func TestStreams(t *testing.T) {
	f := withStreams(t, nil)
	r := f.raw(t)
	path := f.file(t, "a", "content")
	if err := os.Mkdir(filepath.Join(f.dir, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "dir", ""} {
		_, state := r.open(name+":s", accessRead, shareAll, dispositionOpen, 0)
		want(t, state, statusObjectNameNotFound)
		id, state := r.open(name+":s:$DATA", readWrite|accessDelete, shareAll, dispositionCreate, 0)
		want(t, state, statusSuccess)
		_, state = r.open(name+":S", accessRead, shareAll, dispositionCreate, 0)
		want(t, state, statusObjectNameCollision)

		want(t, r.ask(cmdWrite, writeBody(id, 2, []byte("cd"))).state, statusSuccess)
		want(t, r.ask(cmdWrite, writeBody(id, 0, []byte("ab"))).state, statusSuccess)
		want(t, r.ask(cmdWrite, writeBody(id, ^uint64(0), []byte("ef"))).state, statusSuccess)
		if got := r.content(id); got != "abcdef" {
			t.Errorf("%q holds %q", name, got)
		}
		want(t, r.ask(cmdSetInfo, infoBody(infoFile, classEndOfFile, id, u64(nil, 3))).state, statusSuccess)
		if got := r.content(id); got != "abc" {
			t.Errorf("%q holds %q", name, got)
		}
		want(t, r.ask(cmdWrite, writeBody(id, streams.MaxSize, []byte("x"))).state, statusDiskFull)
		want(t, r.ask(cmdRead, readRequest(id, 3, 1)).state, statusEndOfFile)
		want(t, r.ask(cmdSetInfo, renameBody(id, "other")).state, statusNotSupported)

		all := r.ask(cmdQueryInfo, queryBody(infoFile, classAll, id, 1000)).body[8:]
		if size, folder := le.Uint64(all[48:]), all[61]; size != 3 || folder != 0 {
			t.Errorf("size = %d, folder = %d", size, folder)
		}
		wanted := []string{"::$DATA", ":s:$DATA"}
		if name != "a" {
			wanted = wanted[1:]
		}
		if got := r.streams(name); !slices.Equal(got, wanted) {
			t.Errorf("streams of %q = %v", name, got)
		}
		want(t, r.ask(cmdSetInfo, infoBody(infoFile, classDelete, id, []byte{1})).state, statusSuccess)
		_, state = r.open(name+":s", accessRead, shareAll, dispositionOpen, 0)
		want(t, state, statusDeletePending)
		want(t, r.close(id), statusSuccess)
		if got := r.streams(name); !slices.Equal(got, wanted[:len(wanted)-1]) {
			t.Errorf("streams of %q = %v", name, got)
		}
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "content" {
		t.Errorf("the file holds %q, %v", got, err)
	}
	if entries, _ := os.ReadDir(f.dir); len(entries) != 2 {
		t.Errorf("entries = %v", entries)
	}
	if len(f.files.nodes) != 0 {
		t.Errorf("%d files are still open", len(f.files.nodes))
	}

	for name, wanted := range map[string]status{
		"none:s": statusObjectNameNotFound, "a:s:$INDEX_ALLOCATION": statusObjectNameInvalid, "a:": statusObjectNameInvalid,
		`dir:s\a`: statusObjectNameInvalid, ":": statusObjectNameInvalid,
	} {
		if _, state := r.open(name, accessWrite, shareAll, dispositionOpenIf, 0); state != wanted {
			t.Errorf("%q: %v, want %v", name, state, wanted)
		}
	}
	id, state := r.open("a::$DATA", accessRead, shareAll, dispositionOpen, 0)
	want(t, state, statusSuccess)
	if got := r.content(id); got != "content" {
		t.Errorf("the content is %q", got)
	}
}

// A stream goes where its file goes, also while it is open, and is not mixed
// up with a file whose name has a colon.
func TestStreamsFollowTheirFile(t *testing.T) {
	f := withStreams(t, nil)
	r := f.raw(t)
	f.file(t, "a", "content")
	f.file(t, "a:s", "a file")
	want(t, r.put("a:s", "one"), statusSuccess)
	stream, _ := r.open("a:s", readWrite, shareAll, dispositionOpen, 0)
	other, state := r.open("a\uf022s", readWrite, shareAll, dispositionOpen, 0)
	want(t, state, statusSuccess)
	file, _ := r.open("a", accessDelete, shareAll, dispositionOpen, 0)
	want(t, r.ask(cmdSetInfo, renameBody(file, "b")).state, statusSuccess)
	want(t, r.ask(cmdWrite, writeBody(stream, 3, []byte("two"))).state, statusSuccess)
	if got := r.content(stream); got != "onetwo" {
		t.Errorf("the stream holds %q", got)
	}
	if got := r.content(other); got != "a file" {
		t.Errorf("the file holds %q", got)
	}
	want(t, r.close(stream), statusSuccess)
	if got := r.streams("b"); !slices.Equal(got, []string{"::$DATA", ":s:$DATA"}) {
		t.Errorf("streams = %v", got)
	}

	// what replaces the content of a file does not keep its streams
	id, state := r.open("b", accessWrite, shareAll, dispositionOverwriteIf, 0)
	want(t, state, statusSuccess)
	want(t, r.close(id), statusSuccess)
	if got := r.streams("b"); !slices.Equal(got, []string{"::$DATA"}) {
		t.Errorf("streams = %v", got)
	}
}

// macOS has the server copy the streams of a file along with its content.
func TestStreamsAreCopied(t *testing.T) {
	f := withStreams(t, nil)
	r := f.raw(t)
	f.file(t, "a", "")
	f.file(t, "b", "")
	want(t, r.put("a:s", "content"), statusSuccess)
	from, _ := r.open("a:s", accessRead, shareAll, dispositionOpen, 0)
	to, _ := r.open("b:s", readWrite, shareAll, dispositionCreate, 0)
	input := u32(u32(zeros(u64(nil, from.volatile), 16), 1), 0)
	input = u32(u32(u64(u64(input, 0), 0), 7), 0)
	want(t, r.ask(cmdIoctl, ioctlRequest(ioctlCopyChunk, to, input)).state, statusSuccess)
	if got := r.content(to); got != "content" {
		t.Errorf("the copy holds %q", got)
	}
}

func TestRightsOnStreams(t *testing.T) {
	yes := true
	for name, each := range map[string]struct {
		grant                     func(*config.User)
		readOnly                  bool
		read, add, change, remove status
	}{
		"nothing": {func(*config.User) {}, false, statusAccessDenied, statusAccessDenied, statusAccessDenied, statusAccessDenied},
		"retrieve": {func(u *config.User) { u.AllowUserFileRetrieve = &yes }, false,
			statusSuccess, statusAccessDenied, statusAccessDenied, statusAccessDenied},
		"create": {func(u *config.User) { u.AllowUserFileCreate = &yes }, false,
			statusAccessDenied, statusSuccess, statusAccessDenied, statusAccessDenied},
		"overwrite": {func(u *config.User) { u.AllowUserFileOverwrite = &yes }, false,
			statusAccessDenied, statusSuccess, statusSuccess, statusSuccess},
		"delete": {func(u *config.User) { u.AllowUserFileDelete = &yes }, false,
			statusAccessDenied, statusAccessDenied, statusAccessDenied, statusAccessDenied},
		"read-only share": {func(u *config.User) { *u = everything("john") }, true,
			statusSuccess, statusAccessDenied, statusAccessDenied, statusAccessDenied},
	} {
		t.Run(name, func(t *testing.T) {
			john := config.User{Username: "john", Password: "x", SMB: true}
			each.grant(&john)
			f := withStreams(t, func(cfg *config.SMB) {
				cfg.Shares = []config.SMBShare{{Name: "files", Folder: "/", ReadOnly: each.readOnly}}
			}, john)
			path := f.file(t, "a", "content")
			if err := streams.Write(path, "old", []byte("x")); err != nil {
				t.Fatal(err)
			}
			r := f.raw(t)
			_, state := r.open("a:old", accessRead, shareAll, dispositionOpen, 0)
			want(t, state, each.read)
			want(t, r.put("a:new", "content"), each.add)
			want(t, r.put("a:old", "y"), each.change)
			_, state = r.open("a:old", accessWrite, shareAll, dispositionOverwriteIf, 0)
			want(t, state, each.change)
			_, state = r.open("a:old", accessDelete, shareAll, dispositionOpen, optionDeleteOnClose)
			want(t, state, each.remove)
			if got, err := streams.Read(path, "new"); each.add == statusSuccess && (err != nil || !bytes.Equal(got, []byte("content"))) {
				t.Errorf("the new one holds %q, %v", got, err)
			}
		})
	}
}
