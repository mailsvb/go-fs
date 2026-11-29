// Package radio reads and writes the station files of a radio repository: a
// playlist that names the stream of an internet radio station, as .m3u,
// .m3u8, .pls or .strm, with an image of the same name beside it as its
// logo. The Radio page adds, edits and removes them, and Home Assistant
// plays them on Sonos speakers. go-fs never connects to a station; a speaker
// is told the stream the file names.
package radio

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Station is the station a file names.
type Station struct {
	// Name is what clients show: the file's name, without its extension,
	// or the title the playlist gives where that is empty.
	Name string `json:"name"`
	// URL is the stream, http or https.
	URL string `json:"url"`
	// Ext is the extension the stream is played as, .mp3 where its URL
	// does not say otherwise: clients tell the kind of a track by it.
	Ext string `json:"ext"`
	// Title is the title the playlist gives the station, #EXTINF or
	// Title1, "" where it gives none. A file the Radio page wrote has the
	// name it was given here, which a file name cannot always hold.
	Title string `json:"title,omitempty"`
}

// Types are the extensions of station files.
var Types = []string{".m3u", ".m3u8", ".pls", ".strm"}

// IsStationFile reports whether a file's name is that of a station file.
func IsStationFile(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	for _, t := range Types {
		if ext == t {
			return true
		}
	}
	return false
}

// MaxSize bounds a station file, which names one stream.
const MaxSize = 64 << 10

// ErrNotStation is a station file that names no stream: a playlist of files
// on disk, or one of an HLS stream's segments rather than of a station.
var ErrNotStation = errors.New("names no http or https stream of a station")

// streamTypes are the extensions a stream's URL may say it is played as.
var streamTypes = []string{".mp3", ".aac", ".ogg", ".opus", ".flac"}

// Read reads the station file at file.
func Read(file string) (Station, error) {
	f, err := os.Open(file)
	if err != nil {
		return Station{}, err
	}
	defer func() { _ = f.Close() }()
	return Parse(filepath.Base(file), f)
}

// Parse reads a station file of the name.
func Parse(name string, r io.Reader) (Station, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxSize+1))
	if err != nil {
		return Station{}, err
	}
	if len(raw) > MaxSize {
		return Station{}, fmt.Errorf("is larger than %d bytes", MaxSize)
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	text := string(raw)
	if !utf8.Valid(raw) {
		// a .pls of Windows is Latin-1 as often as not
		runes := make([]rune, len(raw))
		for i, b := range raw {
			runes[i] = rune(b)
		}
		text = string(runes)
	}
	var stream, title string
	switch strings.ToLower(path.Ext(name)) {
	case ".pls":
		stream, title = readPLS(text)
	case ".m3u", ".m3u8":
		if strings.Contains(text, "#EXT-X-") {
			return Station{}, fmt.Errorf("is an HLS playlist, which %w", ErrNotStation)
		}
		stream, title = readM3U(text)
	case ".strm":
		stream, _ = readM3U(text)
	default:
		return Station{}, fmt.Errorf("is not a station file")
	}
	u, err := url.Parse(stream)
	if stream == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Station{}, ErrNotStation
	}
	s := Station{Name: strings.TrimSpace(strings.TrimSuffix(name, path.Ext(name))), URL: u.String(), Ext: ".mp3",
		Title: title}
	if s.Name == "" {
		s.Name = title
	}
	if s.Name == "" {
		s.Name = u.Host
	}
	ext := strings.ToLower(path.Ext(u.Path))
	for _, t := range streamTypes {
		if ext == t {
			s.Ext = t
		}
	}
	return s, nil
}

// readM3U is the first entry of an M3U playlist and the title #EXTINF gives
// it.
func readM3U(text string) (stream, title string) {
	scanner := bufio.NewScanner(strings.NewReader(text))
	scanner.Buffer(make([]byte, 0, 4096), MaxSize)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case line == "":
		case strings.HasPrefix(line, "#EXTINF:"):
			if _, t, ok := strings.Cut(line, ","); ok && title == "" {
				title = strings.TrimSpace(t)
			}
		case strings.HasPrefix(line, "#"):
		default:
			return line, title
		}
	}
	return "", title
}

// readPLS is the first entry of a PLS playlist, File1, and its Title1.
func readPLS(text string) (stream, title string) {
	scanner := bufio.NewScanner(strings.NewReader(text))
	scanner.Buffer(make([]byte, 0, 4096), MaxSize)
	for scanner.Scan() {
		key, value, ok := strings.Cut(strings.TrimSpace(scanner.Text()), "=")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "file1":
			stream = strings.TrimSpace(value)
		case "title1":
			title = strings.TrimSpace(value)
		}
	}
	return stream, title
}
