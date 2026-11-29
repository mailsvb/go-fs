package repository

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/mailsvb/go-fs/internal/config"
	"github.com/mailsvb/go-fs/internal/radio"
)

// The radio repository: the station files directly in its folder, which the
// Radio page adds, edits and removes and Home Assistant plays. It signs and
// prunes nothing and writes no metadata: the Radio page and Home Assistant
// read the folder itself (see radio.List), so that a station saved is there
// at once. What the runner adds is the status the admin interface shows,
// and the files it could not read.
func init() { kinds[config.RepositoryTypeRadio] = newRadioKind }

func newRadioKind(repo config.Repository, folder string, _ *slog.Logger) (kind, Status, error) {
	return &radioKind{repo: repo, folder: folder}, Status{}, nil
}

type radioKind struct {
	repo     config.Repository
	folder   string
	looked   bool
	stations int
}

// radioRelease is a station file that was read, and radioEntry one ready to
// be counted. Each file is a package of its own, of which there are no
// versions.
type radioRelease struct {
	path    string
	station radio.Station
}

type radioEntry struct {
	Href    string        `json:"href"`
	Size    int64         `json:"size"`
	ModTime time.Time     `json:"modTime"`
	Station radio.Station `json:"station"`
}

func (r *radioRelease) group() string       { return r.path }
func (r *radioRelease) version() string     { return "" }
func (r *radioRelease) compare(release) int { return 0 }

func (e radioEntry) group() string       { return e.Href }
func (e radioEntry) version() string     { return "" }
func (e radioEntry) compare(release) int { return 0 }
func (e radioEntry) listing() string {
	return fmt.Sprintf("%s %d %d", e.Href, e.Size, e.ModTime.UnixNano())
}

func (k *radioKind) keyID() string              { return "" }
func (k *radioKind) isPackage(name string) bool { return radio.IsStationFile(name) }

// skipDir leaves out every folder: the stations are the files directly in
// the repository's.
func (k *radioKind) skipDir(string) bool { return true }

func (k *radioKind) open(path string) (release, error) {
	station, err := radio.Read(path)
	if err != nil {
		return nil, err
	}
	return &radioRelease{path: path, station: station}, nil
}

func (k *radioKind) admit(r release, href string) (entry, error) {
	info, err := os.Stat(filepath.Join(k.folder, filepath.FromSlash(href)))
	if err != nil {
		return nil, err
	}
	return radioEntry{Href: href, Size: info.Size(), ModTime: info.ModTime(), Station: r.(*radioRelease).station}, nil
}

func (k *radioKind) decode(raw []byte) (entry, error) {
	var e radioEntry
	if err := json.Unmarshal(raw, &e); err != nil {
		return nil, err
	}
	return e, nil
}

func (k *radioKind) inputs([]entry) string { return "" }

func (k *radioKind) write(entries []entry, _ time.Time) error {
	k.looked = true
	k.stations = len(entries)
	return nil
}

func (k *radioKind) written() bool { return k.looked }

func (k *radioKind) report(status *Status) {
	status.Stations = k.stations
}
