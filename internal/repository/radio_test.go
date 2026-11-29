package repository

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mailsvb/go-fs/internal/config"
)

// TestRadioCountsTheStationsOfItsFolder has a radio repository count the
// station files directly in its folder, skip one that names no stream, and
// leave its subfolders alone.
func TestRadioCountsTheStationsOfItsFolder(t *testing.T) {
	base := t.TempDir()
	folder := filepath.Join(base, "radio")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := newRunner(config.Repository{Name: "radio", Type: config.RepositoryTypeRadio, Folder: "/radio"},
		base, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	putFile(t, folder, "1LIVE.m3u", []byte("#EXTM3U\n#EXTINF:-1,1LIVE\nhttps://stream.example/1live.mp3\n"))
	putFile(t, folder, "bigFM.pls", []byte("[playlist]\nFile1=https://stream.example/big.aac\n"))
	putFile(t, folder, "album.m3u", []byte("01.mp3\n"))
	putFile(t, folder, "Old/WDR 2.m3u", []byte("https://stream.example/wdr2.mp3\n"))
	if err := r.update(time.Now()); err != nil {
		t.Fatal(err)
	}
	if r.status.Stations != 2 || r.status.Packages != 2 {
		t.Errorf("status %+v", r.status)
	}
	if _, ok := r.skipped["album.m3u"]; !ok || len(r.skipped) != 1 {
		t.Errorf("skipped %v", r.skipped)
	}
}
