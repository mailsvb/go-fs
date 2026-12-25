package smb

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/mailsvb/go-fs/internal/vfs"
)

// Text crosses the wire as UTF-16.

func encodeText(b []byte, s string) []byte {
	for _, unit := range utf16.Encode([]rune(s)) {
		b = le.AppendUint16(b, unit)
	}
	return b
}

func decodeText(b []byte) string {
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = le.Uint16(b[2*i:])
	}
	return string(utf16.Decode(units))
}

// A name on a disk may hold characters a name in SMB cannot, such as a colon,
// or end with a dot or a space. macOS sends those as characters of the private
// use area, the mapping of Services for Macintosh, and shows them as what they
// stand for; Windows and Linux show a placeholder, and open the file all the
// same. A server on Windows keeps them on its disk as they were sent, which is
// what Windows does itself, since its own names cannot hold the plain ones.
var toPrivate = map[rune]rune{
	'"': 0xF020, '*': 0xF021, ':': 0xF022, '<': 0xF023, '>': 0xF024, '?': 0xF025, '\\': 0xF026, '|': 0xF027,
}

var fromPrivate = func() map[rune]rune {
	back := map[rune]rune{0xF028: ' ', 0xF029: '.'}
	for plain, private := range toPrivate {
		back[private] = plain
	}
	return back
}()

// wireName is the name of a file on disk as a client is told it.
func wireName(name string) string {
	plain := !strings.HasSuffix(name, " ") && !strings.HasSuffix(name, ".")
	if plain && !strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || toPrivate[r] != 0 }) {
		return name
	}
	mapped := []rune(name)
	for i, r := range mapped {
		if private := toPrivate[r]; private != 0 {
			mapped[i] = private
		} else if r < ' ' {
			mapped[i] = 0xF000 + r
		}
	}
	if last := len(mapped) - 1; last >= 0 {
		switch mapped[last] {
		case ' ':
			mapped[last] = 0xF028
		case '.':
			mapped[last] = 0xF029
		}
	}
	return string(mapped)
}

// onWindows says that the disk has the rules of Windows. The tests change it.
var onWindows = runtime.GOOS == "windows"

// diskName is the name a client means, as it is on disk.
func diskName(name string) string {
	if onWindows {
		return name
	}
	return strings.Map(func(r rune) rune {
		if plain, ok := fromPrivate[r]; ok {
			return plain
		}
		if r > 0xF000 && r < 0xF020 {
			return r - 0xF000
		}
		return r
	}, name)
}

var (
	errNameInvalid = errors.New("the name is not valid")
	errStream      = errors.New("the name is of an alternate stream")
)

// splitStream takes the name of a stream off a path a client sent, as in
// "folder\\file:stream" and "folder\\file:stream:$DATA". The content of a file
// is its stream without a name, and there are no kinds of streams but $DATA.
func splitStream(sent string) (path, stream string, err error) {
	last := strings.LastIndex(sent, `\`) + 1
	name, stream, found := strings.Cut(sent[last:], ":")
	if !found {
		return sent, "", nil
	}
	stream, kind, typed := strings.Cut(stream, ":")
	if typed && !strings.EqualFold(kind, "$DATA") || !typed && stream == "" ||
		name == "" && stream == "" ||
		strings.ContainsFunc(stream, func(r rune) bool { return r < ' ' || r == '/' || r == utf8.RuneError }) {
		return "", "", errNameInvalid
	}
	return sent[:last] + name, stream, nil
}

// virtualPath turns the path a client sent, its folders separated by
// backslashes and without one in front, into a path of the share.
func virtualPath(sent string) (string, error) {
	sent = strings.Trim(sent, `\`)
	if sent == "" {
		return "/", nil
	}
	segments := strings.Split(sent, `\`)
	for i, segment := range segments {
		if strings.Contains(segment, ":") {
			return "", errStream
		}
		if segment == "" || segment == "." || segment == ".." ||
			strings.ContainsFunc(segment, func(r rune) bool { return r < ' ' || strings.ContainsRune(`"*<>?|/`, r) }) {
			return "", errNameInvalid
		}
		// what the private characters stand for is as little allowed to
		// climb out of the folder as what was sent plainly, nor to separate
		// folders where the system takes a backslash for that; the vfs
		// refuses the latter
		segments[i] = diskName(segment)
		if segments[i] == "." || segments[i] == ".." {
			return "", errNameInvalid
		}
	}
	return "/" + strings.Join(segments, "/"), nil
}

// locate resolves a path of the share. The clients of SMB take no notice of
// case, so on a filesystem that does, a name that is not there is looked for
// in its folder ignoring it, and ignoring how accents are composed.
func locate(root *vfs.Root, virtual string) vfs.Target {
	target := root.Resolve("/", virtual)
	if !target.Valid || target.IsRoot() {
		return target
	}
	if _, err := os.Lstat(target.Path); err == nil || !os.IsNotExist(err) || root.CaseInsensitive() {
		return target
	}
	// folder by folder from the top: found is what is there of the path
	found := "/"
	segments := strings.Split(virtual[1:], "/")
	for i, segment := range segments {
		next := vfs.AsFolder(found) + segment
		at := root.Resolve("/", next)
		if !at.Valid {
			return at
		}
		if _, err := os.Lstat(at.Path); err != nil {
			name, ok := similar(root, filepath.Dir(at.Path), segment)
			if !ok {
				return root.Resolve("/", vfs.AsFolder(found)+strings.Join(segments[i:], "/"))
			}
			next = vfs.AsFolder(found) + name
		}
		found = next
	}
	return root.Resolve("/", found)
}

// similar looks for a name that differs from the given one only in case and
// composition.
func similar(root *vfs.Root, folder, name string) (string, bool) {
	entries, err := root.ReadFolder(folder)
	if err != nil {
		return "", false
	}
	want := norm.NFC.String(name)
	for _, entry := range entries {
		if strings.EqualFold(norm.NFC.String(entry.Name()), want) {
			return entry.Name(), true
		}
	}
	return "", false
}

// matches reports whether name is one of those pattern asks for, by the rules
// of [MS-FSCC] 2.1.4.4: * and ? as everywhere, and the three characters
// Windows turns them into for a pattern written for DOS.
func matches(pattern, name string) bool {
	if pattern == "*" || pattern == "" {
		return true
	}
	return matchRunes(foldRunes(pattern), foldRunes(name))
}

func foldRunes(s string) []rune {
	runes := []rune(s)
	for i, r := range runes {
		runes[i] = unicode.ToUpper(r)
	}
	return runes
}

// matchRunes keeps the set of places in the pattern the name may be at, so
// that no pattern takes longer than its length times that of the name.
func matchRunes(pattern, name []rune) bool {
	lastDot := -1
	for i, r := range name {
		if r == '.' {
			lastDot = i
		}
	}
	at := make([]bool, len(pattern)+1)
	// reach marks a place and those that follow it without a character of
	// the name
	reach := func(set []bool, i int, end bool) {
		for {
			set[i] = true
			if i == len(pattern) {
				return
			}
			switch pattern[i] {
			case '*', '<':
			case '>', '"':
				// a DOS question mark or dot matches nothing at the end
				if !end {
					return
				}
			default:
				return
			}
			i++
		}
	}
	reach(at, 0, len(name) == 0)
	for k, r := range name {
		next := make([]bool, len(pattern)+1)
		end := k == len(name)-1
		for i, here := range at {
			if !here || i == len(pattern) {
				continue
			}
			switch p := pattern[i]; p {
			case '*':
				reach(next, i, end)
			case '<':
				// a DOS star stops at the last dot, which it may match
				if r != '.' || k != lastDot {
					reach(next, i, end)
				} else {
					next[i] = true
				}
			case '?':
				reach(next, i+1, end)
			case '>':
				if r == '.' {
					// nothing of the name in front of a dot
					if i+1 < len(pattern) && (pattern[i+1] == '.' || pattern[i+1] == '"') {
						reach(next, i+2, end)
					}
				} else {
					reach(next, i+1, end)
				}
			case '"':
				if r == '.' {
					reach(next, i+1, end)
				}
			default:
				if p == r {
					reach(next, i+1, end)
				}
			}
		}
		at = next
	}
	return at[len(pattern)]
}
