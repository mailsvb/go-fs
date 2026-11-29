package repository

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/mailsvb/go-fs/internal/audio/audiotest"
	"github.com/mailsvb/go-fs/internal/config"
	"github.com/mailsvb/go-fs/internal/jellyfin"
)

func newJellyfinRunner(t *testing.T) (*runner, string) {
	t.Helper()
	base := t.TempDir()
	folder := filepath.Join(base, "music")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := newRunner(config.Repository{Name: "music", Type: config.RepositoryTypeJellyfin, Folder: "/music",
		Title: "Our music"}, base, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { jellyfin.Retire("jellyfin", "music") })
	return r, folder
}

func putFile(t *testing.T, folder, href string, data []byte) {
	t.Helper()
	path := filepath.Join(folder, filepath.FromSlash(href))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// published is the library of the repository music that clients browse.
func published(t *testing.T) *jellyfin.Library {
	t.Helper()
	for _, l := range jellyfin.Libraries("jellyfin") {
		if l.Name == "music" {
			return l
		}
	}
	t.Fatal("the library is not published")
	return nil
}

func titles(l *jellyfin.Library) []string {
	var out []string
	for _, tr := range l.Tracks {
		out = append(out, tr.Name)
	}
	return out
}

func TestJellyfinPublishesTheLibrary(t *testing.T) {
	r, folder := newJellyfinRunner(t)
	putFile(t, folder, "Band/First/01.mp3", audiotest.MP3(audiotest.Tags{Title: "One", Artist: "Band",
		Album: "First", Track: 1}, 20, true))
	putFile(t, folder, "Band/First/02.flac", audiotest.FLAC(audiotest.Tags{Title: "Two", Artist: "Band",
		Album: "First", Track: 2}, 3))
	putFile(t, folder, "Band/First/notes.txt", []byte("not music"))
	putFile(t, folder, "broken.mp3", []byte("not music either"))
	if err := r.update(time.Now()); err != nil {
		t.Fatal(err)
	}
	l := published(t)
	if l.Title != "Our music" || l.Folder != "/music" || !slices.Equal(titles(l), []string{"One", "Two"}) {
		t.Errorf("library %q at %q with %q", l.Title, l.Folder, titles(l))
	}
	if r.status.Packages != 2 || r.status.Albums != 1 || r.status.KeyID != "" {
		t.Errorf("status %+v", r.status)
	}
	if _, ok := r.skipped["broken.mp3"]; !ok || len(r.skipped) != 1 {
		t.Errorf("skipped %v", r.skipped)
	}

	// nothing changed, nothing is built
	if err := r.update(time.Now()); err != nil {
		t.Fatal(err)
	}
	if published(t) != l {
		t.Error("the library was built again with nothing changed")
	}

	// a cover is a change
	putFile(t, folder, "Band/First/cover.png", audiotest.PNG)
	if err := r.update(time.Now()); err != nil {
		t.Fatal(err)
	}
	next := published(t)
	if next == l {
		t.Fatal("a new cover did not build the library again")
	}
	if file, _, ok := jellyfin.CoverOf(next.Albums[0]); !ok || filepath.Base(file) != "cover.png" {
		t.Errorf("cover %q", file)
	}

	// so is a track that is taken away
	if err := os.Remove(filepath.Join(folder, "Band", "First", "01.mp3")); err != nil {
		t.Fatal(err)
	}
	if err := r.update(time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := titles(published(t)); !slices.Equal(got, []string{"Two"}) {
		t.Errorf("after the removal %q", got)
	}
}

func TestJellyfinRemovesNothing(t *testing.T) {
	r, folder := newJellyfinRunner(t)
	// two versions of one song are two songs
	putFile(t, folder, "a.mp3", audiotest.MP3(audiotest.Tags{Title: "Song"}, 5, true))
	putFile(t, folder, "b.mp3", audiotest.MP3(audiotest.Tags{Title: "Song"}, 5, true))
	r.repo.Keep = 1
	if err := r.update(time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.mp3", "b.mp3"} {
		if _, err := os.Stat(filepath.Join(folder, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestJellyfinRetiresWithTheRepository(t *testing.T) {
	base := t.TempDir()
	putFile(t, filepath.Join(base, "music"), "song.mp3", audiotest.MP3(audiotest.Tags{Title: "Song"}, 5, true))
	cfg := config.Config{
		General:      config.General{BaseFolderFiles: base},
		Repositories: []config.Repository{{Name: "music", Type: config.RepositoryTypeJellyfin, Folder: "/music"}},
	}
	m, err := New(cfg, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown(context.Background())
	deadline := time.Now().Add(10 * time.Second)
	for Statuses()["music"].Packages != 1 {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if published(t).Title != "music" {
		t.Error("a library without a title is not called after its repository")
	}
	cfg.Repositories = nil
	if err := m.Reload(cfg); err != nil {
		t.Fatal(err)
	}
	for _, l := range jellyfin.Libraries("jellyfin") {
		if l.Name == "music" {
			t.Error("the library of a repository taken out is still published")
		}
	}
}

// A restart takes the tracks read from the cache and publishes the library
// without reading any again.
func TestJellyfinRestartReadsNoTrackAgain(t *testing.T) {
	r, folder := newJellyfinRunner(t)
	withCache(t, r)
	putFile(t, folder, "Band/First/01.mp3", audiotest.MP3(audiotest.Tags{Title: "One", Artist: "Band",
		Album: "First", Track: 1}, 20, true))
	if err := r.update(time.Now()); err != nil {
		t.Fatal(err)
	}
	disguise(t, filepath.Join(folder, "Band", "First", "01.mp3"))
	jellyfin.Retire("jellyfin", "music")

	again := restart(t, r)
	if err := again.update(time.Now()); err != nil {
		t.Fatal(err)
	}
	if l := published(t); !slices.Equal(titles(l), []string{"One"}) || len(again.skipped) != 0 {
		t.Errorf("after a restart the library has %q and skipped %v", titles(l), again.skipped)
	}
	if again.status.Packages != 1 || again.status.Albums != 1 {
		t.Errorf("after a restart the status is %+v", again.status)
	}
}

// radioOf is the radio library of the repository music, nil when none is
// published.
func radioOf() *jellyfin.Library {
	for _, l := range jellyfin.Libraries("jellyfin") {
		if l.Name == "music/radio" {
			return l
		}
	}
	return nil
}

func TestJellyfinRadioListsTheStationFiles(t *testing.T) {
	r, folder := newJellyfinRunner(t)
	t.Cleanup(func() { jellyfin.Retire("jellyfin", "music/radio") })
	putFile(t, folder, "Band/01.mp3", audiotest.MP3(audiotest.Tags{Title: "One", Artist: "Band", Album: "First"}, 20, true))
	putFile(t, folder, "Sender/1LIVE.m3u", []byte("#EXTM3U\nhttps://stream.example/1live.mp3\n"))
	putFile(t, folder, "Band/album.m3u", []byte("01.mp3\n"))

	// without radio, a playlist is no package
	if err := r.update(time.Now()); err != nil {
		t.Fatal(err)
	}
	if radioOf() != nil || r.status.Packages != 1 || len(r.skipped) != 0 {
		t.Fatalf("without radio: %+v, skipped %v", r.status, r.skipped)
	}

	// a reload with radio set makes a runner of its own
	r.repo.Radio = true
	r.kind.(*musicKind).repo.Radio = true
	r.listed = ""
	if err := r.update(time.Now()); err != nil {
		t.Fatal(err)
	}
	l := radioOf()
	if l == nil || !l.Radio || l.Title != "Radio" || len(l.Tracks) != 1 || l.Tracks[0].Name != "1LIVE" ||
		l.Tracks[0].Station == nil || len(l.Albums) != 1 || l.Albums[0].Name != "Sender" || len(l.Artists) != 0 {
		t.Fatalf("the radio library %+v", l)
	}
	if !slices.Equal(titles(published(t)), []string{"One"}) {
		t.Errorf("the music library holds %q", titles(published(t)))
	}
	if r.status.Stations != 1 || r.status.Packages != 2 {
		t.Errorf("status %+v", r.status)
	}
	// a playlist of files is no station, and is said to be skipped
	if _, ok := r.skipped["Band/album.m3u"]; !ok {
		t.Errorf("skipped %v", r.skipped)
	}

	// a logo is a change
	putFile(t, folder, "Sender/1live.png", audiotest.PNG)
	if err := r.update(time.Now()); err != nil {
		t.Fatal(err)
	}
	if next := radioOf(); next == l {
		t.Error("a new logo did not build the radio again")
	} else if file, _, ok := jellyfin.CoverOf(next.Tracks[0]); !ok || filepath.Base(file) != "1live.png" {
		t.Errorf("the logo %q", file)
	}

	// the last station taken away takes the radio library away
	if err := os.Remove(filepath.Join(folder, "Sender", "1LIVE.m3u")); err != nil {
		t.Fatal(err)
	}
	if err := r.update(time.Now()); err != nil {
		t.Fatal(err)
	}
	if radioOf() != nil {
		t.Error("the radio library without a station is still published")
	}
}

// A folder of stations alone is the radio library only, with no empty music
// library beside it; one of music again publishes that once more.
func TestJellyfinRadioAloneHasNoEmptyLibrary(t *testing.T) {
	r, folder := newJellyfinRunner(t)
	t.Cleanup(func() { jellyfin.Retire("jellyfin", "music/radio") })
	r.repo.Radio = true
	r.kind.(*musicKind).repo.Radio = true
	putFile(t, folder, "1LIVE.m3u", []byte("https://stream.example/1live.mp3\n"))
	if err := r.update(time.Now()); err != nil {
		t.Fatal(err)
	}
	if radioOf() == nil {
		t.Fatal("the radio library is not published")
	}
	for _, l := range jellyfin.Libraries("jellyfin") {
		if l.Name == "music" {
			t.Errorf("an empty music library is published beside the radio: %q", titles(l))
		}
	}

	putFile(t, folder, "song.mp3", audiotest.MP3(audiotest.Tags{Title: "Song"}, 5, true))
	if err := r.update(time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := titles(published(t)); !slices.Equal(got, []string{"Song"}) || radioOf() == nil {
		t.Errorf("with a song the music library holds %q", got)
	}
}
