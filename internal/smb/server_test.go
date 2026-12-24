package smb

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/cloudsoda/go-smb2"

	"github.com/mailsvb/go-fs/internal/config"
	"github.com/mailsvb/go-fs/internal/service"
)

type fixture struct {
	*Server
	dir string
	cfg config.SMB
}

func everything(name string) config.User {
	yes := true
	return config.User{Username: name, Password: "secret of " + name, SMB: true,
		AllowUserFileCreate: &yes, AllowUserFileRetrieve: &yes, AllowUserFileOverwrite: &yes,
		AllowUserFileDelete: &yes, AllowUserFolderDelete: &yes, AllowUserFolderCreate: &yes}
}

func start(t *testing.T, tune func(*config.SMB), users ...config.User) *fixture {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default().SMB
	cfg.Enabled, cfg.Port, cfg.Basefolder, cfg.TrashFolder, cfg.LoginFailureDelay = true, 0, dir, "", 0
	if tune != nil {
		tune(&cfg)
	}
	if len(users) == 0 {
		users = []config.User{everything("john")}
	}
	level := slog.LevelDebug
	var out io.Writer = io.Discard
	if testing.Verbose() {
		out = t.Output()
	}
	s, err := New(cfg, users, slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: level})))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = s.Shutdown(context.Background()) })
	return &fixture{Server: s, dir: dir, cfg: cfg}
}

func (f *fixture) login(t *testing.T, dialect uint16, user, password string) (*smb2.Session, error) {
	t.Helper()
	raw, err := net.Dial("tcp", f.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d := &smb2.Dialer{Negotiator: smb2.Negotiator{SpecifiedDialect: dialect},
		Initiator: &smb2.NTLMInitiator{User: user, Password: password}}
	session, err := d.DialConn(ctx, raw, f.Addr().String())
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	t.Cleanup(func() { _ = raw.Close() })
	return session, nil
}

func (f *fixture) mount(t *testing.T, user, share string) *smb2.Share {
	t.Helper()
	session, err := f.login(t, 0, user, "secret of "+user)
	if err != nil {
		t.Fatal(err)
	}
	mounted, err := session.Mount(share)
	if err != nil {
		t.Fatal(err)
	}
	return mounted
}

func TestLoginInEveryDialect(t *testing.T) {
	for _, encrypted := range []bool{true, false} {
		f := start(t, func(cfg *config.SMB) { cfg.RequireEncryption = encrypted })
		for _, dialect := range []uint16{0, dialect210, dialect300, dialect302, dialect311} {
			name := versionName(dialect)
			t.Run(map[bool]string{true: "encrypted ", false: "signed "}[encrypted]+name, func(t *testing.T) {
				session, err := f.login(t, dialect, "John", "secret of john")
				if encrypted && dialect == dialect210 {
					if err == nil {
						t.Fatal("SMB 2.1 was let in, which cannot encrypt")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				names, err := session.ListSharenames()
				if err != nil || !slices.Equal(names, []string{"files", "IPC$"}) {
					t.Fatalf("shares = %q, %v", names, err)
				}
				share, err := session.Mount("files")
				if err != nil {
					t.Fatal(err)
				}
				content := make([]byte, 3<<20+17)
				rand.Read(content)
				if err := share.WriteFile("a.bin", content, 0o644); err != nil {
					t.Fatal(err)
				}
				got, err := share.ReadFile("a.bin")
				if err != nil || !bytes.Equal(got, content) {
					t.Fatalf("read %d bytes back, %v", len(got), err)
				}
				if on, _ := os.ReadFile(filepath.Join(f.dir, "a.bin")); !bytes.Equal(on, content) {
					t.Fatal("the file on disk differs")
				}
				if err := share.Remove("a.bin"); err != nil {
					t.Fatal(err)
				}
				if err := session.Logoff(); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestAWrongLoginIsRefused(t *testing.T) {
	f := start(t, nil)
	for _, each := range [][2]string{{"john", "wrong"}, {"jane", "secret of john"}, {"john", ""}, {"", ""}} {
		if _, err := f.login(t, 0, each[0], each[1]); err == nil {
			t.Errorf("logged in as %q", each)
		}
	}
}

func TestFilesAndFolders(t *testing.T) {
	f := start(t, nil)
	share := f.mount(t, "john", "files")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(share.Mkdir("Dir", 0o755))
	// as macOS sends a colon and a question mark
	const odd = "Dir\\Ünï\uf022 \uf025.txt"
	must(share.WriteFile(odd, []byte("one"), 0o644))
	if _, err := os.Stat(filepath.Join(f.dir, "Dir", "Ünï: ?.txt")); runtime.GOOS != "windows" && err != nil {
		t.Fatal(err)
	}
	entries, err := share.ReadDir("dir")
	must(err)
	if len(entries) != 1 || entries[0].Size() != 3 {
		t.Fatalf("entries = %v", entries)
	}
	must(share.Rename(odd, `Dir\b.txt`))
	must(share.Mkdir("Other", 0o755))
	must(share.Rename(`Dir\b.txt`, `Other\c.txt`))
	if got, err := os.ReadFile(filepath.Join(f.dir, "Other", "c.txt")); err != nil || string(got) != "one" {
		t.Fatalf("%q, %v", got, err)
	}
	must(share.Rename("Other", "Third"))
	if err := share.Remove("Third"); err == nil {
		t.Fatal("a folder with a file in it was deleted")
	}
	stamp := time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC)
	must(share.Chtimes(`Third\c.txt`, stamp, stamp))
	info, err := share.Stat(`Third\c.txt`)
	must(err)
	if !info.ModTime().Equal(stamp) {
		t.Fatalf("modified %v", info.ModTime())
	}
	must(share.Truncate(`Third\c.txt`, 1))
	must(share.RemoveAll("Third"))
	must(share.Remove("Dir"))
	if _, err := share.Stat("Third"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v", err)
	}
	if left, _ := os.ReadDir(f.dir); len(left) != 0 {
		t.Fatalf("left = %v", left)
	}
	stat, err := share.Statfs("")
	must(err)
	if stat.TotalBlockCount() == 0 {
		t.Fatal("no size of the disk")
	}
}

func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

// A change of the accounts and the shares reaches a client that is connected.
func TestReload(t *testing.T) {
	f := start(t, nil)
	share := f.mount(t, "john", "files")
	if err := share.WriteFile("a", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	reload := func(tune func(*config.SMB), users ...config.User) error {
		cfg := f.cfg
		tune(&cfg)
		return f.Reload(cfg, users)
	}
	if err := reload(func(c *config.SMB) { c.Port = 1 }, everything("john")); !errors.Is(err, service.ErrNeedsRestart) {
		t.Fatalf("err = %v", err)
	}
	if err := reload(func(c *config.SMB) {
		c.Shares = []config.SMBShare{{Name: "files", Folder: "/", ReadOnly: true}}
	}, everything("john")); err != nil {
		t.Fatal(err)
	}
	if err := share.WriteFile("b", []byte("x"), 0o644); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("err = %v", err)
	}
	if _, err := share.ReadFile("a"); err != nil {
		t.Error(err)
	}
	if err := reload(func(c *config.SMB) {
		c.Shares = []config.SMBShare{{Name: "files", Folder: "/", AllowedUsers: []string{"jane"}}}
	}, everything("john"), everything("jane")); err != nil {
		t.Fatal(err)
	}
	if _, err := share.ReadFile("a"); err == nil {
		t.Error("a share that was taken away is still read")
	}
}

func TestTooManyConnections(t *testing.T) {
	f := start(t, func(cfg *config.SMB) { cfg.MaxConnections = 1 })
	if _, err := f.login(t, 0, "john", "secret of john"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.login(t, 0, "john", "secret of john"); err == nil {
		t.Fatal("a second connection was let in")
	}
}

// A link in the share leads no further than the share, even where what it
// leads to is served elsewhere, and nothing reaches the reserved folder.
func TestNothingOutsideTheShare(t *testing.T) {
	f := start(t, func(cfg *config.SMB) {
		cfg.Shares = []config.SMBShare{{Name: "files", Folder: "/in"}, {Name: "top", Folder: "/"}}
		for _, folder := range []string{"in", "out", ".go-fs"} {
			if err := os.Mkdir(filepath.Join(cfg.Basefolder, folder), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(cfg.Basefolder, "out", "secret"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(cfg.Basefolder, "out"), filepath.Join(cfg.Basefolder, "in", "link")); err != nil {
			t.Skip(err)
		}
	})
	r := f.raw(t)
	for _, name := range []string{`link\secret`, `link`, `..\out\secret`, `link\new`} {
		if _, state := r.open(name, accessRead, shareAll, dispositionOpenIf, 0); state == statusSuccess {
			t.Errorf("%s was opened", name)
		}
	}
	share := f.mount(t, "john", "files")
	if entries, err := share.ReadDir(""); err != nil || len(entries) != 0 {
		t.Errorf("entries = %v, %v", entries, err)
	}
	top := f.mount(t, "john", "top")
	entries, err := top.ReadDir("")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() == ".go-fs" {
			t.Error("the reserved folder is listed")
		}
	}
	if err := top.WriteFile(`.GO-FS\x`, nil, 0o644); err == nil && f.root.CaseInsensitive() {
		t.Error("a file was written to the reserved folder")
	}
	if err := top.WriteFile(`.go-fs\x`, nil, 0o644); err == nil {
		t.Error("a file was written to the reserved folder")
	}
}

// The greeting of SMB 1, with which Windows and others begin, leads on to
// SMB 2 and 3.
func TestTheOldGreeting(t *testing.T) {
	f := start(t, nil)
	greet := func(dialects string) []byte {
		raw, err := net.Dial("tcp", f.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		m := append([]byte("\xffSMB\x72"), make([]byte, 28)...)
		m = append(append(m, byte(len(dialects)), 0), dialects...)
		_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := raw.Write(append([]byte{0, 0, 0, byte(len(m))}, m...)); err != nil {
			t.Fatal(err)
		}
		answer := make([]byte, 100)
		if _, err := io.ReadFull(raw, answer); err != nil {
			return nil
		}
		return answer[4:]
	}
	if a := greet("\x02NT LM 0.12\x00\x02SMB 2.002\x00\x02SMB 2.???\x00"); a == nil || string(a[:4]) != "\xfeSMB" ||
		le.Uint16(a[headerSize+4:]) != dialectWildcard {
		t.Errorf("answer = %x", a)
	}
	if a := greet("\x02NT LM 0.12\x00"); a != nil {
		t.Errorf("SMB 1 was answered: %x", a)
	}
}
