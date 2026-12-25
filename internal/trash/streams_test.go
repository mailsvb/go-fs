package trash

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/mailsvb/go-fs/internal/streams"
)

// What a client keeps with a file goes along to a trash on another disk.
func TestCopyKeepsStreams(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "from"), filepath.Join(t.TempDir(), "to")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a"), []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !streams.Supported(src) {
		t.Skip("the disk has no extended attributes")
	}
	for _, at := range []string{src, filepath.Join(src, "a")} {
		if err := streams.Write(at, "tag", []byte("red")); err != nil {
			t.Fatal(err)
		}
	}
	// read-only files keep theirs as well
	if err := os.Chmod(filepath.Join(src, "a"), 0o400); err != nil {
		t.Fatal(err)
	}
	if err := copyTree(slog.New(slog.DiscardHandler), src, dst); err != nil {
		t.Fatal(err)
	}
	for _, at := range []string{dst, filepath.Join(dst, "a")} {
		if got, err := streams.Read(at, "tag"); err != nil || string(got) != "red" {
			t.Errorf("%s: %q, %v", at, got, err)
		}
	}
}
