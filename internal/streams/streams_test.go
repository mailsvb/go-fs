package streams

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func file(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a")
	if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !Supported(path) {
		if runtime.GOOS == "darwin" {
			t.Fatal("not supported")
		}
		t.Skip("the disk has no extended attributes")
	}
	return path
}

func TestStreams(t *testing.T) {
	a, b := file(t), file(t)
	for name, content := range map[string]string{"two": "", "One": "first"} {
		if err := Write(a, name, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	want := []Stream{{"One", 5}, {"two", 0}}
	if err := Copy(a, b); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{a, b} {
		if got, err := List(path); err != nil || !slices.Equal(got, want) {
			t.Fatalf("%v, %v", got, err)
		}
	}
	if got, err := Read(b, "One"); err != nil || !bytes.Equal(got, []byte("first")) {
		t.Fatalf("%q, %v", got, err)
	}
	if got, err := Find(a, "oNE"); err != nil || got.Name != "One" {
		t.Fatalf("%v, %v", got, err)
	}
	if err := Remove(a, "two"); err != nil {
		t.Fatal(err)
	}
	if _, err := Find(a, "two"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := Read(a, "two"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := Clear(b); err != nil {
		t.Fatal(err)
	}
	if got, err := List(b); err != nil || len(got) != 0 {
		t.Fatalf("%v, %v", got, err)
	}
	if err := Write(a, "big", make([]byte, MaxSize+1)); !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	if err := Write(a, strings.Repeat("n", 300), nil); !errors.Is(err, syscall.ENAMETOOLONG) {
		t.Fatal(err)
	}
}

// A stream grows to whatever the disk takes at once, and one that does not fit
// leaves what was there.
func TestAStreamGrows(t *testing.T) {
	for _, sizes := range [][2]int{{4000, 16000}, {12000, 16000}, {3000, 40000}} {
		grown, fresh := file(t), file(t)
		old, content := bytes.Repeat([]byte("o"), sizes[0]), bytes.Repeat([]byte("n"), sizes[1])
		if err := Write(grown, "s", old); err != nil {
			t.Skip("the disk keeps no stream of that size")
		}
		want := content
		wanted := Write(fresh, "s", content)
		if wanted != nil {
			want = old
		}
		if err := Write(grown, "s", content); (err == nil) != (wanted == nil) || err != nil && !errors.Is(err, syscall.ENOSPC) {
			t.Errorf("%v: %v, by itself %v", sizes, err, wanted)
		}
		if got, err := Read(grown, "s"); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%v: %d bytes are left, %v", sizes, len(got), err)
		}
	}
}
