package radio

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// png is the smallest PNG http.DetectContentType knows as one.
var png = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")

// jpeg is the start of a JPEG.
var jpeg = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00")

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestSaveListAndRemoveAStation(t *testing.T) {
	dir := t.TempDir()
	saved, err := Save(dir, Change{Name: "  AC/DC   Radio ", URL: "http://stream.example/acdc.mp3", Logo: png})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Display() != "AC/DC Radio" || saved.File != "AC_DC Radio.m3u" || saved.Logo != "AC_DC Radio.png" ||
		saved.URL != "http://stream.example/acdc.mp3" {
		t.Fatalf("saved %+v", saved)
	}
	content, _ := os.ReadFile(filepath.Join(dir, saved.File))
	if string(content) != "#EXTM3U\n#EXTINF:-1,AC/DC Radio\nhttp://stream.example/acdc.mp3\n" {
		t.Fatalf("the station file is %q", content)
	}

	// a station put there by hand is listed beside it, with its logo
	if err := os.WriteFile(filepath.Join(dir, "bigFM.pls"), []byte("[playlist]\nFile1=https://s.example/big.aac\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "BIGFM.JPG"), jpeg, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.strm"), []byte("file:///etc/passwd\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	list, skipped, err := List(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Display() != "AC/DC Radio" || list[1].Display() != "bigFM" || list[1].Logo != "BIGFM.JPG" {
		t.Fatalf("listed %+v", list)
	}
	if len(skipped) != 1 || skipped[0].File != "broken.strm" {
		t.Fatalf("skipped %+v", skipped)
	}

	// a name that another station has is refused, whatever its case
	if _, err := Save(dir, Change{Name: "BIGFM", URL: "http://x.example/"}); !errors.Is(err, ErrExists) {
		t.Fatalf("a name that is taken: %v", err)
	}

	// editing the station by hand writes it anew as an .m3u, and takes its
	// logo along
	edited, err := Save(dir, Change{Was: "bigFM.pls", Name: "big FM NRW", URL: "https://s.example/nrw.aac"})
	if err != nil {
		t.Fatal(err)
	}
	if edited.File != "big FM NRW.m3u" || edited.Logo != "big FM NRW.jpg" || edited.Ext != ".aac" {
		t.Fatalf("edited %+v", edited)
	}
	if got := names(t, dir); !slices.Equal(got, []string{"AC_DC Radio.m3u", "AC_DC Radio.png", "big FM NRW.jpg", "big FM NRW.m3u", "broken.strm"}) {
		t.Fatalf("the folder holds %q", got)
	}

	// the logo is replaced, and then dropped
	if edited, err = Save(dir, Change{Was: edited.File, Name: edited.Display(), URL: edited.URL, Logo: png}); err != nil || edited.Logo != "big FM NRW.png" {
		t.Fatalf("replaced the logo: %+v, %v", edited, err)
	}
	if edited, err = Save(dir, Change{Was: edited.File, Name: edited.Display(), URL: edited.URL, DropLogo: true}); err != nil || edited.Logo != "" {
		t.Fatalf("dropped the logo: %+v, %v", edited, err)
	}

	if err := Remove(dir, saved.File); err != nil {
		t.Fatal(err)
	}
	if got := names(t, dir); !slices.Equal(got, []string{"big FM NRW.m3u", "broken.strm"}) {
		t.Fatalf("after the removal the folder holds %q", got)
	}
}

func TestSaveRenamesInCaseOnly(t *testing.T) {
	dir := t.TempDir()
	saved, err := Save(dir, Change{Name: "wdr 2", URL: "http://s.example/wdr2"})
	if err != nil {
		t.Fatal(err)
	}
	renamed, err := Save(dir, Change{Was: saved.File, Name: "WDR 2", URL: saved.URL})
	if err != nil {
		t.Fatal(err)
	}
	if renamed.File != "WDR 2.m3u" || renamed.Display() != "WDR 2" {
		t.Fatalf("renamed %+v", renamed)
	}
	if got := names(t, dir); !slices.Equal(got, []string{"WDR 2.m3u"}) {
		t.Fatalf("the folder holds %q", got)
	}
}

func TestSaveRefusals(t *testing.T) {
	dir := t.TempDir()
	for _, change := range []Change{
		{Name: "", URL: "http://s.example/"},
		{Name: "x", URL: "ftp://s.example/"},
		{Name: "x", URL: "http:///nohost"},
		{Name: "x", URL: "http://s.example/", Logo: []byte("<svg/>")},
		{Name: "x\x07", URL: "http://s.example/"},
		{Was: "../etc.m3u", Name: "x", URL: "http://s.example/"},
		{Was: "missing.m3u", Name: "x", URL: "http://s.example/"},
	} {
		if _, err := Save(dir, change); err == nil {
			t.Errorf("%+v was saved", change)
		}
	}
	if err := Remove(dir, "../x.m3u"); err == nil {
		t.Error("a file outside the folder was removed")
	}
}
