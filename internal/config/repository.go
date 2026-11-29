package config

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mailsvb/go-fs/internal/vfs"
)

// Repository is a package repository go-fs keeps in a folder it serves over
// HTTP. A package put into the folder by any of the servers, or copied there on
// disk, is picked up at the next look at the folder: it is signed with the
// repository's key, the oldest versions of it beyond Keep are removed, and the
// metadata clients read the repository by is written anew and signed. The
// admin interface adds and edits repositories, on the REPOSITORY tab.
type Repository struct {
	// Name names the repository, in the admin interface and as the id of
	// the repository a client adds. Letters, digits, dots, dashes and
	// underscores; unique, whatever its case.
	Name string `toml:"name"`
	// Type is the kind of repository: rpm, for zypper and dnf, fdroid, for
	// the F-Droid app on Android, jellyfin, a music library Jellyfin clients
	// browse and play, subsonic, one OpenSubsonic clients do, or radio, the
	// internet radio stations the Radio page keeps.
	Type string `toml:"type"`
	// Folder is where the repository is, a folder of general.baseFolderFiles
	// as the file listing shows it, such as /rpm/go-fs. It has to exist.
	Folder string `toml:"folder"`
	// SigningKey is the key the repository signs with, base64 as the other
	// keys in this file are, without a passphrase, and RSA only. For rpm it
	// is an armored OpenPGP private key, which signs the packages and the
	// metadata. For fdroid it is a certificate and its private key, PEM, one
	// after the other, which sign the index; clients add the repository by
	// the fingerprint of the certificate, so it is not to change. It is kept
	// as it is, so keep this file private. A jellyfin or a subsonic
	// repository signs nothing and has none.
	SigningKey string `toml:"signingKey"`
	// Keep is how many versions of each package, by name and architecture,
	// stay in the folder; older ones are removed. 0 keeps every version. An
	// APK is a version of its package name, by its versionCode. A jellyfin
	// or a subsonic repository removes nothing, and keep is 0 for it.
	Keep int `toml:"keep"`
	// PollInterval is how often, in seconds, the folder is looked at for
	// packages that were added, replaced or removed. 60 when not set.
	PollInterval int `toml:"pollInterval,omitempty"`
	// URL is where clients reach the folder, such as
	// https://files.example.com/rpm/go-fs. When set, the repository writes
	// <name>.repo into the folder, the definition zypper and dnf add. An
	// fdroid repository has to have one, ending in /repo, which is the
	// address the client is given and the index names.
	URL string `toml:"url,omitempty"`
	// Title is the name the F-Droid app shows of an fdroid repository, the
	// name of the library music clients show of a jellyfin or a subsonic
	// one, or what the Radio page and Home Assistant show of a radio one;
	// the name when not set.
	Title string `toml:"title,omitempty"`
	// Description is the text the F-Droid app shows of an fdroid
	// repository.
	Description string `toml:"description,omitempty"`
	// Icon is the image the F-Droid app shows of an fdroid repository, a
	// file in its folder by its path in it, such as /icon.png.
	Icon string `toml:"icon,omitempty"`
	// HomeAssistant lets Home Assistant browse and play the repository
	// through the go-fs card, with a bearer token that sets
	// allowHomeAssistant: the stations of a radio repository, the artists,
	// albums and tracks of a jellyfin or a subsonic one. False when not set,
	// and for a repository of any other type.
	HomeAssistant bool `toml:"homeAssistant,omitempty"`
}

// DisplayName is the name a client shows of the repository.
func (r Repository) DisplayName() string {
	if r.Title != "" {
		return r.Title
	}
	return r.Name
}

// DefaultPollInterval is how often a repository's folder is looked at when
// its pollInterval is not set, in seconds.
const DefaultPollInterval = 60

// minPollInterval is the shortest pollInterval accepted: each look reads the
// whole folder.
const minPollInterval = 5

// Interval is how often the folder is looked at, in seconds.
func (r Repository) Interval() int {
	if r.PollInterval == 0 {
		return DefaultPollInterval
	}
	return r.PollInterval
}

// RepositoryType is a kind of repository.
type RepositoryType struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// RepositoryTypeRPM is an rpm-md repository, read by zypper and dnf.
const RepositoryTypeRPM = "rpm"

// RepositoryTypeFDroid is an F-Droid repository of APKs, read by the F-Droid
// app on Android.
const RepositoryTypeFDroid = "fdroid"

// RepositoryTypeJellyfin is a music library, which Jellyfin clients browse
// and play over the HTTP server.
const RepositoryTypeJellyfin = "jellyfin"

// RepositoryTypeSubsonic is a music library, which OpenSubsonic clients
// browse and play over the HTTP server.
const RepositoryTypeSubsonic = "subsonic"

// RepositoryTypeRadio is a folder of internet radio stations, one station
// file each, which the Radio page adds, edits and removes, and Home
// Assistant plays on Sonos speakers.
const RepositoryTypeRadio = "radio"

// IsMusicType reports whether a repository of type typ is a music library,
// which keeps its index in memory and writes nothing into its folder.
func IsMusicType(typ string) bool {
	return typ == RepositoryTypeJellyfin || typ == RepositoryTypeSubsonic
}

// IsMediaType reports whether a repository of type typ is music or radio:
// it signs nothing, removes nothing, and Home Assistant may be let browse
// it.
func IsMediaType(typ string) bool {
	return IsMusicType(typ) || typ == RepositoryTypeRadio
}

// RepositoryTypes are the kinds a repository may be. Another one is added
// here and given an implementation in internal/repository.
var RepositoryTypes = []RepositoryType{
	{ID: RepositoryTypeRPM, Label: "rpm (zypper, dnf)"},
	{ID: RepositoryTypeFDroid, Label: "F-Droid (Android)"},
	{ID: RepositoryTypeJellyfin, Label: "Jellyfin (music)"},
	{ID: RepositoryTypeSubsonic, Label: "OpenSubsonic (music)"},
	{ID: RepositoryTypeRadio, Label: "Radio (internet radio stations)"},
}

// UsableRepositories are the repositories of the file the binary can keep:
// those of a kind it knows.
func (c Config) UsableRepositories() []Repository {
	var usable []Repository
	for _, repo := range c.Repositories {
		if _, ok := RepositoryTypeOf(repo.Type); ok {
			usable = append(usable, repo)
		}
	}
	return usable
}

// NeedsSigningKey reports whether a repository of type typ signs, and has to
// have a signingKey: a music library or a radio one writes nothing a client
// checks.
func NeedsSigningKey(typ string) bool {
	return !IsMediaType(typ)
}

// SigningKeyKind is the kind of key material a repository of type typ signs
// with, "" for one that signs nothing.
func SigningKeyKind(typ string) string {
	switch typ {
	case RepositoryTypeFDroid:
		return KindJARKey
	case RepositoryTypeJellyfin, RepositoryTypeSubsonic, RepositoryTypeRadio:
		return ""
	}
	return KindPGPKey
}

// MediaSource is a radio, a jellyfin or a subsonic repository as the HTTP
// server sees it: the Radio page keeps the stations of a radio one, and Home
// Assistant browses those that set homeAssistant.
type MediaSource struct {
	Name   string
	Type   string
	Title  string
	Folder string
	// HomeAssistant lets Home Assistant browse it.
	HomeAssistant bool
}

// MediaSources are the radio, jellyfin and subsonic repositories the binary
// keeps, in the order of the file.
func (c Config) MediaSources() []MediaSource {
	var sources []MediaSource
	for _, repo := range c.UsableRepositories() {
		if IsMediaType(repo.Type) {
			sources = append(sources, MediaSource{Name: repo.Name, Type: repo.Type, Title: repo.DisplayName(),
				Folder: repo.Folder, HomeAssistant: repo.HomeAssistant})
		}
	}
	return sources
}

// JellyfinFolders are the folders of the jellyfin repositories the binary
// keeps, which only an account reads.
func (c Config) JellyfinFolders() []string {
	return c.foldersOf(RepositoryTypeJellyfin)
}

// SubsonicFolders are the folders of the subsonic repositories the binary
// keeps, which only an account reads.
func (c Config) SubsonicFolders() []string {
	return c.foldersOf(RepositoryTypeSubsonic)
}

func (c Config) foldersOf(typ string) []string {
	var folders []string
	for _, repo := range c.UsableRepositories() {
		if repo.Type == typ {
			folders = append(folders, repo.Folder)
		}
	}
	return folders
}

// JellyfinServer is what Jellyfin clients are told of the server: its name,
// the names the jellyfin repositories show, and the address to reach it at,
// the first url one of them sets, "" for none.
func (c Config) JellyfinServer() (name, address string) {
	var names []string
	for _, repo := range c.UsableRepositories() {
		if repo.Type != RepositoryTypeJellyfin {
			continue
		}
		names = append(names, repo.DisplayName())
		if address == "" {
			address = repo.URL
		}
	}
	return strings.Join(names, ", "), address
}

// RepositoryTypeOf looks a kind of repository up by its ID.
func RepositoryTypeOf(id string) (RepositoryType, bool) {
	for _, t := range RepositoryTypes {
		if t.ID == id {
			return t, true
		}
	}
	return RepositoryType{}, false
}

// repositoryName is what a name may be: it is the id a client gives the
// repository, and the name of the .repo file.
var repositoryName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// RepositoryFolder reads the folder of a repository as it is written in the
// file: a path from the top of the served folder, with a slash in front and
// none behind. The top itself is not one: the repository writes into its
// folder.
func RepositoryFolder(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("name the folder")
	}
	if strings.ContainsAny(raw, "\x00\r\n\\") {
		return "", fmt.Errorf("%q is not a folder", raw)
	}
	for _, part := range strings.Split(raw, "/") {
		if part == ".." {
			return "", fmt.Errorf("%q leaves the served folder", raw)
		}
	}
	clean := path.Clean("/" + raw)
	if clean == "/" {
		return "", errors.New("the repository needs a folder of its own, not the top of the served folder")
	}
	if err := notReserved(raw, clean); err != nil {
		return "", err
	}
	return clean, nil
}

// notReserved refuses a folder of the served tree in the folder go-fs keeps
// for itself at its top, which no protocol reaches. The name is matched
// ignoring case, as it is wherever the filesystem does: a folder that only
// differs in case is too close to be worth telling apart in a setting.
func notReserved(raw, clean string) error {
	first, _, _ := strings.Cut(strings.TrimPrefix(clean, "/"), "/")
	if strings.EqualFold(first, vfs.ReservedName) {
		return fmt.Errorf("%q is in /%s, which go-fs keeps for itself", raw, vfs.ReservedName)
	}
	return nil
}

// RepositoryPath is where the folder of the repository is on disk, inside
// basefolder, the folder the servers serve.
func RepositoryPath(basefolder, folder string) string {
	return filepath.Join(basefolder, filepath.FromSlash(strings.TrimPrefix(folder, "/")))
}

// RepositoryURL reads the address clients reach a repository at, without a
// slash at its end; "" is none.
func RepositoryURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "", fmt.Errorf("%q is not an address", raw)
	case u.Scheme != "http" && u.Scheme != "https":
		return "", fmt.Errorf("%q has to begin with https:// or http://", raw)
	case u.Host == "":
		return "", fmt.Errorf("%q names no host", raw)
	case u.RawQuery != "" || u.Fragment != "":
		return "", fmt.Errorf("%q has to be the address alone, without a query", raw)
	}
	return strings.TrimRight(raw, "/"), nil
}

// FindRepository finds a repository by its name, whatever its case.
func FindRepository(repositories []Repository, name string) (Repository, bool) {
	for _, r := range repositories {
		if strings.EqualFold(r.Name, name) {
			return r, true
		}
	}
	return Repository{}, false
}

// validateRepositories checks the package repositories. Their folders are in
// the folder the http server serves, which is where clients read them.
func (c Config) validateRepositories() error {
	names := map[string]bool{}
	type kept struct{ onDisk, typ string }
	var folders []kept
	for i, repo := range c.Repositories {
		where := fmt.Sprintf("repositories[%d]", i)
		if repo.Name == "" {
			return fmt.Errorf("%s has no name", where)
		}
		if !repositoryName.MatchString(repo.Name) {
			return fmt.Errorf("%s %q: a name is letters, digits, dots, dashes and underscores", where, repo.Name)
		}
		if names[strings.ToLower(repo.Name)] {
			return fmt.Errorf("%s: %q is configured twice", where, repo.Name)
		}
		names[strings.ToLower(repo.Name)] = true
		where = fmt.Sprintf("%s %q", where, repo.Name)
		if _, ok := RepositoryTypeOf(repo.Type); !ok {
			known := make([]string, len(RepositoryTypes))
			for k, t := range RepositoryTypes {
				known[k] = t.ID
			}
			return fmt.Errorf("%s: type %q is not one of %s", where, repo.Type, strings.Join(known, ", "))
		}
		folder, err := RepositoryFolder(repo.Folder)
		if err != nil {
			return fmt.Errorf("%s: folder: %w", where, err)
		}
		if folder != repo.Folder {
			return fmt.Errorf("%s: folder %q has to be %q", where, repo.Folder, folder)
		}
		onDisk := RepositoryPath(c.General.BaseFolderFiles, folder)
		if err := checkFolder(where+": folder", onDisk); err != nil {
			return err
		}
		for k, other := range folders {
			// a jellyfin and a subsonic library write nothing into their
			// folders, so one folder serves both kinds of client; and the
			// station files of a radio repository are no music, so its
			// stations may be kept beside the music
			shared := IsMediaType(repo.Type) && IsMediaType(other.typ) && repo.Type != other.typ
			if !shared && overlaps(comparablePath(onDisk), comparablePath(other.onDisk)) {
				return fmt.Errorf("%s: folder %q overlaps the folder of repositories[%d]", where, folder, k)
			}
		}
		folders = append(folders, kept{onDisk, repo.Type})

		switch {
		case !NeedsSigningKey(repo.Type):
			if strings.TrimSpace(repo.SigningKey) != "" {
				return fmt.Errorf("%s: a %s repository signs nothing and has no signingKey", where, repo.Type)
			}
		case strings.TrimSpace(repo.SigningKey) == "":
			return fmt.Errorf("%s has no signingKey", where)
		default:
			if _, err := Decode(SigningKeyKind(repo.Type), repo.SigningKey); err != nil {
				return fmt.Errorf("%s: signingKey %w", where, err)
			}
		}
		if repo.Keep < 0 {
			return fmt.Errorf("%s: keep cannot be negative", where)
		}
		if repo.PollInterval != 0 && repo.PollInterval < minPollInterval {
			return fmt.Errorf("%s: pollInterval has to be at least %d seconds", where, minPollInterval)
		}
		if address, err := RepositoryURL(repo.URL); err != nil {
			return fmt.Errorf("%s: url: %w", where, err)
		} else if address != repo.URL {
			return fmt.Errorf("%s: url %q has to be %q", where, repo.URL, address)
		}
		if err := repo.validateFDroid(); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		if err := repo.validateMusic(); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
	}
	return nil
}

// maxTitle is the longest title the F-Droid app shows whole.
const maxTitle = 50

// validateFDroid checks what is particular to an fdroid repository, and
// that a repository of another type sets none of it.
func (r Repository) validateFDroid() error {
	if r.Type != RepositoryTypeFDroid {
		if r.Title != "" && !IsMediaType(r.Type) {
			return errors.New("title is for an fdroid, a jellyfin, a subsonic or a radio repository only")
		}
		for key, value := range map[string]string{"description": r.Description, "icon": r.Icon} {
			if value != "" {
				return fmt.Errorf("%s is for an fdroid repository only", key)
			}
		}
		return nil
	}
	if r.URL == "" {
		return errors.New("an fdroid repository needs its url, the address the F-Droid app is given")
	}
	if u, _ := url.Parse(r.URL); !strings.HasSuffix(u.Path, "/repo") {
		// the client appends /fdroid/repo to any other address it is given
		return fmt.Errorf("url %q has to end in /repo, or the F-Droid app looks for the repository at %s/fdroid/repo",
			r.URL, r.URL)
	}
	if len([]rune(r.Title)) > maxTitle {
		return fmt.Errorf("title has to be at most %d characters", maxTitle)
	}
	if r.Icon != "" {
		icon, err := RepositoryFolder(r.Icon)
		if err != nil {
			return fmt.Errorf("icon: %w", err)
		}
		if icon != r.Icon {
			return fmt.Errorf("icon %q has to be %q", r.Icon, icon)
		}
		ext := strings.ToLower(path.Ext(icon))
		if ext != ".png" && ext != ".jpg" && ext != ".webp" {
			return fmt.Errorf("icon %q has to be a .png, .jpg or .webp image", r.Icon)
		}
	}
	return nil
}

// validateMusic checks what is particular to a jellyfin, a subsonic or a
// radio repository: its files are music or stations, of which there are no
// versions to remove.
func (r Repository) validateMusic() error {
	if !IsMediaType(r.Type) {
		if r.HomeAssistant {
			return errors.New("homeAssistant is for a jellyfin, a subsonic or a radio repository only")
		}
		return nil
	}
	if r.Keep != 0 {
		return fmt.Errorf("keep is 0 for a %s repository, which removes nothing", r.Type)
	}
	if len([]rune(r.Title)) > maxTitle {
		return fmt.Errorf("title has to be at most %d characters", maxTitle)
	}
	return nil
}

// KindPGPKey is the OpenPGP signing key of an rpm repository.
const KindPGPKey = "pgpkey"

// KindJARKey is the key the index of an fdroid repository is signed with.
const KindJARKey = "jarkey"
