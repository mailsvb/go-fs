package radio

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The stations of a radio repository are the station files directly in its
// folder, each with its logo beside it: an image of the same name, whatever
// its case, such as "1LIVE.png" beside "1LIVE.m3u". Subfolders are not looked
// into. A station is known by the name of its file, which the Radio page and
// Home Assistant pass back to name it.
//
// A station the Radio page saves is written as an .m3u, named after the
// station, with the name in its #EXTINF line as well, since a file name
// cannot hold every character a name can. A station file put there by hand
// keeps its own kind and name until it is edited, when it is written anew as
// an .m3u.

// Entry is a station of a radio repository's folder.
type Entry struct {
	Station
	// File is the name of the station file in the folder, which is the id
	// of the station.
	File string `json:"id"`
	// Logo is the name of the logo beside it, "" for none.
	Logo    string    `json:"logo,omitempty"`
	ModTime time.Time `json:"modified"`
}

// Display is the name the station is shown by: the title its playlist gives,
// or else the name of its file.
func (e Entry) Display() string {
	if e.Title != "" {
		return e.Title
	}
	return e.Name
}

// LogoTypes are the extensions of the images a logo may be, in the order one
// is preferred where a station has several.
var LogoTypes = []string{".png", ".jpg", ".jpeg", ".webp"}

// MaxLogo bounds the image of a logo.
const MaxLogo = 2 << 20

// maxName bounds the name of a station, in characters.
const maxName = 100

// Skipped is a station file of the folder that could not be read.
type Skipped struct {
	File   string `json:"file"`
	Reason string `json:"reason"`
}

// List reads the stations of the folder onDisk, by their name ignoring case.
// A station file that cannot be read is listed in skipped rather than among
// the stations.
func List(onDisk string) (stations []Entry, skipped []Skipped, err error) {
	entries, err := os.ReadDir(onDisk)
	if err != nil {
		return nil, nil, err
	}
	logos := map[string]string{} // by the lower case base name
	rank := map[string]int{}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		name := e.Name()
		ext := strings.ToLower(filepath.Ext(name))
		t := slices.Index(LogoTypes, ext)
		if t < 0 {
			continue
		}
		base := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
		if r, ok := rank[base]; !ok || t < r {
			logos[base], rank[base] = name, t
		}
	}
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") || !IsStationFile(name) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		station, err := Read(filepath.Join(onDisk, name))
		if err != nil {
			skipped = append(skipped, Skipped{File: name, Reason: err.Error()})
			continue
		}
		stations = append(stations, Entry{Station: station, File: name, ModTime: info.ModTime(),
			Logo: logos[strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))]})
	}
	slices.SortFunc(stations, func(a, b Entry) int {
		if c := strings.Compare(strings.ToLower(a.Display()), strings.ToLower(b.Display())); c != 0 {
			return c
		}
		return strings.Compare(a.File, b.File)
	})
	return stations, skipped, nil
}

// Find reads the station of the file in the folder onDisk.
func Find(onDisk, file string) (Entry, error) {
	if err := checkFile(file); err != nil {
		return Entry{}, err
	}
	stations, _, err := List(onDisk)
	if err != nil {
		return Entry{}, err
	}
	for _, s := range stations {
		if s.File == file {
			return s, nil
		}
	}
	return Entry{}, os.ErrNotExist
}

// checkFile refuses a name that is not that of a file directly in the
// folder.
func checkFile(file string) error {
	if file == "" || file == "." || file == ".." || strings.ContainsAny(file, "/\\\x00") || !IsStationFile(file) {
		return fmt.Errorf("%q is not a station file", file)
	}
	return nil
}

// Change is what the Radio page saves of a station.
type Change struct {
	// Was is the file of the station that is edited, "" for a new one.
	Was  string
	Name string
	URL  string
	// Logo is the image of a new logo, nil to keep the one there is, and
	// DropLogo removes it.
	Logo     []byte
	DropLogo bool
}

// ErrExists is a name another station of the folder has.
var ErrExists = errors.New("another station has that name")

// CheckName reads the name of a station: what is shown of it.
func CheckName(raw string) (string, error) {
	name := strings.Join(strings.Fields(raw), " ")
	switch {
	case name == "":
		return "", errors.New("name the station")
	case utf8.RuneCountInString(name) > maxName:
		return "", fmt.Errorf("a name has at most %d characters", maxName)
	case strings.ContainsFunc(name, unicode.IsControl):
		return "", errors.New("the name holds a control character")
	}
	return name, nil
}

// CheckURL reads the address of the stream of a station.
func CheckURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if raw == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("the address of the stream has to begin with http:// or https:// and name a host")
	}
	if strings.ContainsAny(raw, " \r\n\t") {
		return "", errors.New("the address of the stream holds a space")
	}
	return u.String(), nil
}

// LogoType is the extension of a logo by its content: a PNG, a JPEG or a
// WebP image, and nothing else, so that what a page shows as an image is
// one.
func LogoType(image []byte) (string, error) {
	if len(image) > MaxLogo {
		return "", fmt.Errorf("a logo is at most %d MiB", MaxLogo>>20)
	}
	switch http.DetectContentType(image) {
	case "image/png":
		return ".png", nil
	case "image/jpeg":
		return ".jpg", nil
	case "image/webp":
		return ".webp", nil
	}
	return "", errors.New("a logo has to be a PNG, a JPEG or a WebP image")
}

// fileBase is the name of the file of a station of the name: the name, with
// what a file name cannot hold on any of the systems go-fs runs on replaced.
func fileBase(name string) string {
	base := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, name)
	base = strings.Trim(base, " .")
	if base == "" {
		base = "station"
	}
	return base
}

// Save writes a station into the folder onDisk: a new one, or one that was
// there, which is renamed where its name changed. It answers the station as
// it is now.
func Save(onDisk string, change Change) (Entry, error) {
	name, err := CheckName(change.Name)
	if err != nil {
		return Entry{}, err
	}
	stream, err := CheckURL(change.URL)
	if err != nil {
		return Entry{}, err
	}
	var logoExt string
	if change.Logo != nil {
		if logoExt, err = LogoType(change.Logo); err != nil {
			return Entry{}, err
		}
	}
	stations, _, err := List(onDisk)
	if err != nil {
		return Entry{}, err
	}
	var was *Entry
	if change.Was != "" {
		if err := checkFile(change.Was); err != nil {
			return Entry{}, err
		}
		for i := range stations {
			if stations[i].File == change.Was {
				was = &stations[i]
			}
		}
		if was == nil {
			return Entry{}, os.ErrNotExist
		}
	}
	for _, s := range stations {
		if (was == nil || s.File != was.File) && strings.EqualFold(s.Display(), name) {
			return Entry{}, ErrExists
		}
	}

	// the file keeps its name where the station keeps its own
	file := fileBase(name) + ".m3u"
	if was != nil && was.Display() == name && strings.EqualFold(filepath.Ext(was.File), ".m3u") {
		file = was.File
	}
	taken := func(candidate string) bool {
		if was != nil && strings.EqualFold(candidate, was.File) {
			return false
		}
		if _, err := os.Lstat(filepath.Join(onDisk, candidate)); err == nil {
			return true
		}
		return false
	}
	for n := 2; taken(file); n++ {
		file = fileBase(name) + " (" + strconv.Itoa(n) + ").m3u"
	}
	base := strings.TrimSuffix(file, filepath.Ext(file))

	if was != nil && was.File != file && strings.EqualFold(was.File, file) {
		// a name that only changes in case is a rename, which a folder that
		// ignores case would otherwise take for the same file
		if err := os.Rename(filepath.Join(onDisk, was.File), filepath.Join(onDisk, file)); err != nil {
			return Entry{}, err
		}
	}

	var content bytes.Buffer
	content.WriteString("#EXTM3U\n#EXTINF:-1,")
	content.WriteString(name)
	content.WriteString("\n")
	content.WriteString(stream)
	content.WriteString("\n")
	if err := writeFile(filepath.Join(onDisk, file), content.Bytes()); err != nil {
		return Entry{}, err
	}

	// the logo follows the station, or is replaced, or removed
	logo := ""
	if was != nil {
		logo = was.Logo
	}
	switch {
	case change.Logo != nil:
		if logo != "" && logo != base+logoExt {
			_ = os.Remove(filepath.Join(onDisk, logo))
		}
		if err := writeFile(filepath.Join(onDisk, base+logoExt), change.Logo); err != nil {
			return Entry{}, err
		}
		logo = base + logoExt
	case change.DropLogo && logo != "":
		if err := os.Remove(filepath.Join(onDisk, logo)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return Entry{}, err
		}
		logo = ""
	case logo != "" && strings.TrimSuffix(logo, filepath.Ext(logo)) != base:
		moved := base + strings.ToLower(filepath.Ext(logo))
		if err := os.Rename(filepath.Join(onDisk, logo), filepath.Join(onDisk, moved)); err != nil {
			return Entry{}, err
		}
		logo = moved
	}
	if was != nil && !strings.EqualFold(was.File, file) {
		if err := os.Remove(filepath.Join(onDisk, was.File)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return Entry{}, err
		}
	}
	return Find(onDisk, file)
}

// Remove removes a station of the folder onDisk, and its logo.
func Remove(onDisk, file string) error {
	entry, err := Find(onDisk, file)
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(onDisk, entry.File)); err != nil {
		return err
	}
	if entry.Logo != "" {
		if err := os.Remove(filepath.Join(onDisk, entry.Logo)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// writeFile writes a file whole or not at all: into a file beside it, which
// then takes its place.
func writeFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".go-fs-radio-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmp.Name(), 0o644)
	return os.Rename(tmp.Name(), path)
}
