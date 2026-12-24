package e2e

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/mailsvb/go-fs/internal/config"
)

// A share narrows what an account may do and never widens it, and an account
// with a folder of its own sees that one alone.
func TestSMBShares(t *testing.T) {
	trashFolder := t.TempDir()
	c := newCluster(t, nil, func(cfg *config.Config) {
		own := account("own", "secret", allRights...)
		own.Basefolder = filepath.Join(cfg.SMB.Basefolder)
		cfg.Users = []config.User{account("john", "doe", allRights...), account("jane", "roe", allRights...), own}
		cfg.SMB.TrashFolder = trashFolder
		cfg.SMB.MaxConnections = 20
		cfg.SMB.Shares = []config.SMBShare{
			{Name: "all", Folder: "/", AllowedUsers: []string{"john"}},
			{Name: "Look", Folder: "/share", ReadOnly: true},
		}
	})
	fixture(t, c)

	for _, each := range []struct {
		user, password, share string
		seen                  bool
	}{
		{"john", "doe", "all", true}, {"john", "doe", "look", true}, {"john", "doe", "own", false},
		{"jane", "roe", "all", false}, {"jane", "roe", "Look", true}, {"jane", "roe", "files", false},
		{"own", "secret", "own", true}, {"own", "secret", "Look", false}, {"own", "secret", "all", false},
	} {
		if _, err := mountSMB(t, c, each.user, each.password, each.share); (err == nil) != each.seen {
			t.Errorf("%s on %s: %v", each.user, each.share, err)
		}
	}

	look, err := mountSMB(t, c, "john", "doe", "look")
	if err != nil {
		t.Fatal(err)
	}
	cl := &smbClient{look}
	if got, err := cl.get("/seed.txt"); err != nil || !bytes.Equal(got, seed) {
		t.Errorf("a read-only share does not let read: %q, %v", got, err)
	}
	for name, err := range map[string]error{
		"write": cl.put("/seed.txt", written), "create": cl.put("/new.txt", written), "delete": cl.remove("/seed.txt"),
		"mkdir": cl.mkdir("/made"), "rmdir": cl.rmdir("/empty"), "rename": cl.rename("/seed.txt", "/x.txt"),
	} {
		if err == nil {
			t.Errorf("a read-only share let the client %s", name)
		}
	}
	if got := c.read(t, "/share/seed.txt"); !bytes.Equal(got, seed) || c.exists("/share/new.txt") || c.exists("/share/made") {
		t.Error("a read-only share was changed")
	}

	// what is deleted goes where the browser's trash has it
	all, err := mountSMB(t, c, "john", "doe", "all")
	if err != nil {
		t.Fatal(err)
	}
	if err := (&smbClient{all}).remove("/share/seed.txt"); err != nil {
		t.Fatal(err)
	}
	c.base = trashFolder
	if got := c.read(t, "/share/seed.txt"); !bytes.Equal(got, seed) {
		t.Errorf("the trash holds %q", got)
	}
}
