package httpd

import (
	"bytes"
	"embed"
	"html"
	"html/template"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/mailsvb/go-fs/internal/config"
	"github.com/mailsvb/go-fs/internal/httpd/viewer"
	"github.com/mailsvb/go-fs/internal/mp3edit"
	"github.com/mailsvb/go-fs/internal/vfs"
	"github.com/mailsvb/go-fs/internal/webui"
)

// entry is one line of a directory listing.
type entry struct {
	// Name carries a trailing slash for a folder, as the Node implementation's
	// cnam does, because that is also the href the browser follows.
	Name    string
	IsFile  bool
	Kind    string
	Size    int64
	ModTime time.Time
}

// isFolder reports whether an entry is a folder. The trailing slash is what
// says so rather than IsFile, which is also false for a socket or a device
// node — those are files as far as the listing is concerned.
func (e entry) isFolder() bool {
	return strings.HasSuffix(e.Name, "/")
}

// bare is the name without the trailing slash a folder carries.
func (e entry) bare() string {
	return strings.TrimSuffix(e.Name, "/")
}

// readDirectory lists a folder of root: the folders first in the order the
// filesystem reports them, then the files newest first. What the root hides,
// its reserved folder, is not listed; a nil root is a folder outside the
// served tree, the trash, which hides nothing.
//
// This order is the one the legacy dls_directory_reader endpoint answers with,
// so it is left as it was; the browsable page sorts the result itself.
func readDirectory(root *vfs.Root, folder string) ([]entry, error) {
	read := os.ReadDir
	if root != nil {
		read = root.ReadFolder
	}
	items, err := read(folder)
	if err != nil {
		return nil, err
	}

	var folders, files []entry
	for _, item := range items {
		info, err := item.Info()
		if err != nil {
			// a name that vanished between the read and the stat is skipped
			// rather than failing the whole listing
			continue
		}
		found := entry{
			Name:    info.Name(),
			IsFile:  info.Mode().IsRegular(),
			Kind:    typeOf(info.Name()).Kind,
			Size:    info.Size(),
			ModTime: info.ModTime(),
		}
		if info.IsDir() {
			found.Name += "/"
			folders = append(folders, found)
			continue
		}
		files = append(files, found)
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].ModTime.After(files[j].ModTime) })
	return append(folders, files...), nil
}

// The columns a listing can be ordered by. An empty key is the default, which
// is not a column order at all: it groups the folders above the files.
const (
	sortName = "name"
	sortDate = "date"
	sortSize = "size"
	sortType = "type"
)

// sortOrder is what the query string asked the listing to be ordered by.
type sortOrder struct {
	key  string
	desc bool
}

// parseSort reads the order out of a query string. Anything that is not one of
// the four columns falls back to the default rather than being an error: the
// query string is part of a link a user can edit.
func parseSort(query url.Values) sortOrder {
	switch key := query.Get("sort"); key {
	case sortName, sortDate, sortSize, sortType:
		return sortOrder{key: key, desc: query.Get("dir") == "desc"}
	default:
		return sortOrder{}
	}
}

// query is the link that asks for this order.
func (o sortOrder) query() string {
	if o.key == "" {
		return "?"
	}
	if o.desc {
		return "?sort=" + o.key + "&dir=desc"
	}
	return "?sort=" + o.key + "&dir=asc"
}

func (o sortOrder) direction() string {
	if o.desc {
		return "desc"
	}
	return "asc"
}

// nextOrder is the order a click on a column asks for: ascending, then
// descending, then no order at all. The third step is the grouped default the
// listing opens in, so every column has a way to turn itself off rather than
// leaving a sort that can only be swapped for another one.
//
// The script does the same, so a click behaves identically whether or not it
// ran.
func nextOrder(current sortOrder, key string) sortOrder {
	if current.key != key {
		return sortOrder{key: key}
	}
	if !current.desc {
		return sortOrder{key: key, desc: true}
	}
	return sortOrder{}
}

// sortEntries returns the entries in the asked-for order, leaving the slice it
// was given alone. Ties break on the name so that two files of the same size
// keep a fixed order between reloads.
func sortEntries(entries []entry, order sortOrder) []entry {
	sorted := make([]entry, len(entries))
	copy(sorted, entries)

	byName := func(a, b entry) bool {
		return strings.ToLower(a.bare()) < strings.ToLower(b.bare())
	}
	if order.key == "" {
		// the order a file browser opens in: folders above files, both by name
		sort.SliceStable(sorted, func(i, j int) bool {
			if sorted[i].isFolder() != sorted[j].isFolder() {
				return sorted[i].isFolder()
			}
			return byName(sorted[i], sorted[j])
		})
		return sorted
	}

	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		var before, after bool
		switch order.key {
		case sortDate:
			before, after = a.ModTime.Before(b.ModTime), b.ModTime.Before(a.ModTime)
		case sortSize:
			before, after = sizeOf(a) < sizeOf(b), sizeOf(b) < sizeOf(a)
		case sortType:
			before, after = kindOf(a) < kindOf(b), kindOf(b) < kindOf(a)
		default:
			before, after = byName(a, b), byName(b, a)
		}
		switch {
		case before:
			return !order.desc
		case after:
			return order.desc
		default:
			return byName(a, b)
		}
	})
	return sorted
}

// sizeOf is what a row sorts by in the size column. A folder has a size on
// disk, but it is the size of the folder itself and says nothing about what is
// in it, so it sorts as nothing.
func sizeOf(item entry) int64 {
	if item.isFolder() {
		return 0
	}
	return item.Size
}

// kindOf is the word the Type column shows.
func kindOf(item entry) string {
	if item.isFolder() {
		return "Folder"
	}
	return item.Kind
}

//go:embed assets
var assets embed.FS

// listingTemplate is parsed once: a page that cannot be built is a bug in the
// embedded template rather than something a request can cause.
var listingTemplate = withCredentials(template.ParseFS(assets, "assets/listing.html", "assets/partials.html"))

// loginTemplate is the page that asks for a password. It is a template of its
// own rather than a branch inside the listing, so that "the login page shows no
// folder content" holds because there is nothing there to show, rather than
// because an {{if}} is right.
var loginTemplate = template.Must(template.ParseFS(assets, "assets/login.html"))

// listingStyle and listingScript are inlined into every page. Keeping them out
// of the URL space is deliberate: every path this server answers is a path in
// the served folder, so an asset URL would shadow a real name.
var (
	listingStyle  = template.CSS(mustRead("assets/listing.css")) + webui.CredentialsStyle()
	listingScript = withCredentialsScript(mustRead("assets/listing.js"))
)

// withCredentials adds the Credentials overlay to a page's template, which
// every page with the session menu has; see internal/webui.
func withCredentials(page *template.Template, err error) *template.Template {
	return template.Must(template.Must(page, err).Parse(webui.CredentialsTemplate()))
}

// withCredentialsScript is a page's script followed by the overlay's.
func withCredentialsScript(script string) template.JS {
	return template.JS(script+"\n;\n") + webui.CredentialsScript()
}

func mustRead(name string) string {
	body, err := assets.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return string(body)
}

// rights is what the page may offer to the account looking at it.
type rights struct {
	// Download is Download on a file or a folder, and the link on a file's
	// name; the page of a stored server leaves them out where the server
	// does not allow downloads.
	Download     bool
	Upload       bool
	DeleteFile   bool
	DeleteFolder bool
	Mkdir        bool
	Rename       bool
	// Overwrite is replacing a file that is there, which Edit on a file of
	// text does when it saves. A stored server's page leaves it out: what
	// it saves to is the served tree alone.
	Overwrite bool
	// Fetch is the Fetch button, which downloads a URL into the folder. It
	// is offered to a session only; see mayFetch.
	Fetch bool
	// FetchMedia is Download as in the Fetch dialog, which fetches the video
	// or the audio of a page such as a YouTube video, by yt-dlp: offered with
	// Fetch while yt-dlp was found.
	FetchMedia bool
	// Downloads is the status of the transfers of the account in the header,
	// shown to a session wherever it is; see mayFollowFetches.
	Downloads bool
	// Import is Import into registry on an image archive, offered to a
	// session of an account of the registry, which is what importing takes.
	Import bool
	// Share is Share on a file, which hands out a link that downloads it
	// without an account; it is offered to anyone signed in.
	Share bool
	// Send is Send File on a file, which uploads it to another host. It is
	// offered to a session that may read the files here; see maySend.
	Send bool
	// Sonos is Play on Sonos on an audio file, which has a speaker of the
	// local network play it: offered, while http.services.sonos is on, where Send
	// is; see sonos.go.
	Sonos bool
	// RemoteFetch is Fetch on a file of the page of a stored server, which
	// stores it in a folder of the served tree. It is offered to a session
	// that may create files; the folder chosen decides the rest.
	RemoteFetch bool
	// RemoteFetchFolder is Fetch on a folder there, which stores it with all
	// that is below it, and so also needs the right to create folders.
	RemoteFetchFolder bool
	// MP3Tags is Edit MP3 Tag on an MP3 file and Edit MP3 Tags in the header,
	// which save the file again: offered where the account may replace a
	// file, and on the page of a stored server where the server allows
	// uploads too. A binary without the editor offers neither.
	MP3Tags bool
	// Trash says Delete moves to the trash rather than deleting for good,
	// which is what its question says.
	Trash bool
}

// sendView is what the Send File dialog offers: the stored servers, by name
// alone, and the protocols a login typed in may use.
type sendView struct {
	Servers   []string
	Protocols []config.ServerType
	// Manual is the name of the login typed in, the first choice.
	Manual string
}

// sendViewOf is the dialog for the stored servers.
func sendViewOf(servers []config.Server) sendView {
	view := sendView{Manual: config.ManualServer}
	for _, protocol := range config.ServerTypes {
		// a container registry is pulled from, never sent to
		if !protocol.Registry {
			view.Protocols = append(view.Protocols, protocol)
		}
	}
	for _, server := range servers {
		// a server only takes a file it allows uploads of
		if !server.Rights().Upload {
			continue
		}
		view.Servers = append(view.Servers, server.Name)
	}
	return view
}

type crumb struct {
	Name string
	// Link is empty for the folder being shown, which is not a link to itself.
	Link string
	Sep  bool
}

type column struct {
	Key    string
	Label  string
	Class  string
	Link   string
	Active bool
	Order  string
	Caret  string
}

type listingRow struct {
	Name  string
	Label string
	Link  string
	// View says Link shows the file rather than downloads it, which opens it
	// in a tab of its own.
	View bool
	// Viewer is how the document viewer shows the file, "" for a file it does
	// not; ViewerSrc is where it reads the file from, the link with the view
	// marker whatever the type, so that the log says it was viewed.
	Viewer    string
	ViewerSrc string
	// ViewerType is the media type of audio and video, which the script asks
	// the browser whether it plays before it offers to play it.
	ViewerType string
	// EditSrc is where the viewer reads a file it opens to be edited, as
	// ViewerSrc; "" for a file it cannot edit or the account may not replace.
	EditSrc  string
	IsDir    bool
	Group    string
	Bytes    int64
	Unix     int64
	Kind     string
	Size     string
	Modified string
}

// sessionView is what the page says about who is looking at it.
type sessionView struct {
	// User is the signed in account, empty when nobody is. It is filled only
	// for a request that came in with a session token: someone who
	// authenticated with a header has no session to log out of, and offering
	// the button would be a lie.
	User string
	// CanLogin says an account that may use the form exists and nobody is
	// signed in, which is what puts the Log in button on the page.
	CanLogin bool
	Login    string
	Logout   string
	// Credentials is where the Credentials overlay posts a password change,
	// empty where nobody is signed in with a session or passwords cannot be
	// changed here.
	Credentials string
	// Admin is the link to the admin interface, empty for everyone but an
	// admin account signed in with a session while the interface is on.
	Admin string
	// Registry is the link to the registry page, empty while the registry is
	// off or for an account that is signed in and may not use it.
	Registry string
	// Trash is the link to the Trash page, empty while there is no trash and
	// for everyone but an admin account signed in with a session.
	Trash string
	// Disks is the link to the Disks page, empty while there is no disks
	// folder and for everyone but an admin account signed in with a session.
	Disks string
	// Radio is the link to the Radio page, empty for everyone but an
	// account signed in with a session that may read a radio repository.
	Radio string
	// Page is the name of the page the header is on, which is what its menu
	// is labelled with, and Files the link back to the listing from a page
	// that is not it.
	Page  string
	Files string
	// Sonos is what the account has speakers play, as the bar shows it,
	// JSON, while it plays; see sonos_session.go. The page opens its bar on
	// it, so that what plays on Sonos is in hand again after the page was
	// closed.
	Sonos string
	// Servers are the stored servers the menu opens, between the registry and
	// the admin interface, for a session that may browse them; see
	// mayBrowseRemote. Remote says the page is one of them.
	Servers []serverLink
	Remote  bool
}

// serverLink is a stored server in the menu.
type serverLink struct {
	Name string
	Link string
}

// loginData is the login page.
type loginData struct {
	Path    string
	Action  string
	Cancel  string
	Message string
	Nonce   string
	Style   template.CSS
}

func renderLogin(data loginData) ([]byte, error) {
	var page bytes.Buffer
	if err := loginTemplate.Execute(&page, data); err != nil {
		return nil, err
	}
	return page.Bytes(), nil
}

type listingData struct {
	Path    string
	Folder  string
	Crumbs  []crumb
	Parent  string
	Columns []column
	Entries []listingRow
	Sort    string
	Dir     string
	Rights  rights
	// Send is the Send File dialog, when Rights.Send offers it.
	Send    sendView
	Session sessionView
	// Remote and Query are what a listing of a stored server carries for the
	// script; see listingPlace.
	Remote string
	Query  string
	// Error is a problem the page opens with in its banner: a stored server
	// that could not be reached shows its listing empty, and why.
	Error string
	// ByName is the registry a repository is opened in by its name; see
	// listingPlace.
	ByName string
	Nonce  string
	Style  template.CSS
	Script template.JS
	// MaxChunkSize is what the client splits a large upload into pieces of; 0
	// means chunked upload is off and a large file is sent as one request, as
	// before.
	MaxChunkSize int64
	// Viewer is the page of the document viewer the script opens a file in,
	// "" in a binary without one.
	Viewer string
	// Player is the page of the bar the script plays audio in, "" in a
	// binary without the viewer.
	Player string
	// ShareInternal and ShareExternal are general.internalAddress and
	// general.externalAddress, the addresses the Share dialog builds its link
	// on; "" for one that is not set.
	ShareInternal string
	ShareExternal string
	// HasMP3 says the folder lists an MP3 file, which Edit MP3 Tags in the
	// header edits with the others; Genres are what its genre fields
	// suggest, filled only where Rights.MP3Tags offers the editor.
	HasMP3 bool
	Genres []string
}

// listingPlace is what a listing is of: a folder of the served tree, or one
// of a stored server. Everything else about the page is the same for both.
type listingPlace struct {
	// Path is the folder as the page shows it, with a trailing slash.
	Path string
	// Folder is the folder of the served tree the page is on, escaped, which
	// the script appends a name to and asks after the transfers under.
	Folder string
	Crumbs []crumb
	Parent string
	// Remote is the link to the folder of a stored server, ending in the
	// escaped path the script appends an escaped name to; "" for the served
	// tree.
	Remote string
	// Query is the part of the query string every link of the page keeps,
	// before the order: "" for the served tree, whose links are relative.
	Query string
	// Error is why the folder could not be read, which the page shows over
	// an empty listing.
	Error string
	// ByName is the stored container registry whose page offers to open a
	// repository by its name, which one that lists no catalog needs; "" for
	// any other page.
	ByName string
	// link is where a row leads.
	link func(item entry) string
	// view is what the link of a file is given to show it rather than
	// download it.
	view string
}

// localPlace is a folder of the served tree, whose rows are relative links.
func localPlace(virtual string) listingPlace {
	return listingPlace{
		Path:   virtual,
		Folder: (&url.URL{Path: virtual}).String(),
		Crumbs: crumbsOf(virtual),
		Parent: parentOf(virtual),
		link: func(item entry) string {
			return (&url.URL{Path: item.Name}).String()
		},
		view: "?" + sessionParam + "=" + actionView,
	}
}

// listingPage renders the browsable directory page.
func listingPage(place listingPlace, entries []entry, order sortOrder, allowed rights, send sendView, who sessionView, nonce string, cfg config.HTTP) ([]byte, error) {
	if who.Page == "" {
		who.Page = "Files"
	}
	rows := make([]listingRow, 0, len(entries))
	hasMP3 := false
	for _, item := range sortEntries(entries, order) {
		hasMP3 = hasMP3 || (!item.isFolder() && mp3edit.IsMP3(item.Name))
		row := listingRow{
			Name:     item.bare(),
			Label:    item.Name,
			Link:     place.link(item),
			IsDir:    item.isFolder(),
			Group:    "0",
			Bytes:    sizeOf(item),
			Unix:     item.ModTime.Unix(),
			Kind:     kindOf(item),
			Size:     readableSize(item.Size),
			Modified: item.ModTime.Format("2006-01-02 15:04"),
		}
		if item.ModTime.IsZero() {
			// a host that does not say when, as a registry for its tags
			row.Modified = "—"
		}
		if item.isFolder() {
			row.Group = "1"
			// a folder has no size worth showing, but it does have a date, and
			// without it the date column could not be sorted on
			row.Size = "—"
		} else {
			if kind := viewer.Kind(item.Name); kind != "" && place.view != "" {
				row.Viewer = kind
				row.ViewerSrc = row.Link + place.view
				if kind == "audio" || kind == "video" {
					row.ViewerType = typeOf(item.Name).Media
				}
			}
			if allowed.Download && allowed.Overwrite && place.view != "" && viewer.Editable(item.Name) {
				row.EditSrc = row.Link + place.view
			}
			if _, ok := viewTypeOf(item.Name); ok {
				row.Link += place.view
				row.View = true
			}
		}
		rows = append(rows, row)
	}

	data := listingData{
		Path:    place.Path,
		Folder:  place.Folder,
		Crumbs:  place.Crumbs,
		Parent:  place.Parent,
		Columns: columnsOf(order, place.Query),
		Session: who,
		Entries: rows,
		Sort:    order.key,
		Dir:     order.direction(),
		Rights:  allowed,
		Send:    send,
		Remote:  place.Remote,
		Query:   place.Query,
		Error:   place.Error,
		ByName:  place.ByName,
		Nonce:   nonce,
		Style:   listingStyle,
		Script:  listingScript,

		MaxChunkSize:  cfg.MaxChunkSize,
		ShareInternal: cfg.ShareInternalAddress,
		ShareExternal: cfg.ShareExternalAddress,
		Viewer:        viewer.Page(),
		Player:        viewer.Player(),
		HasMP3:        hasMP3,
	}
	if allowed.MP3Tags {
		data.Genres = mp3edit.Genres()
	}
	var page bytes.Buffer
	if err := listingTemplate.Execute(&page, data); err != nil {
		return nil, err
	}
	return page.Bytes(), nil
}

// columnsOf are the headers of the listing. kept is the query the links
// keep before the order, "" for none.
func columnsOf(order sortOrder, kept string) []column {
	defined := []column{
		{Key: sortName, Label: "Name", Class: "c-name"},
		{Key: sortDate, Label: "Modified", Class: "c-mod"},
		{Key: sortType, Label: "Type", Class: "c-kind"},
		{Key: sortSize, Label: "Size", Class: "c-size num"},
	}
	for i := range defined {
		defined[i].Link = keepQuery(nextOrder(order, defined[i].Key).query(), kept)
		if defined[i].Key != order.key || order.key == "" {
			continue
		}
		defined[i].Active = true
		if order.desc {
			defined[i].Order, defined[i].Caret = "descending", "▼"
		} else {
			defined[i].Order, defined[i].Caret = "ascending", "▲"
		}
	}
	return defined
}

// keepQuery puts the query a page keeps in front of an order's.
func keepQuery(query, kept string) string {
	switch {
	case kept == "":
		return query
	case query == "?":
		return "?" + kept
	}
	return "?" + kept + "&" + strings.TrimPrefix(query, "?")
}

// crumbsOf breaks the path into the links above it. The first one is the root,
// whose name is the leading slash, so the trail reads as the path itself.
func crumbsOf(virtual string) []crumb {
	root := crumb{Name: "/", Link: "/"}
	parts := strings.Split(strings.Trim(virtual, "/"), "/")
	if len(parts) == 1 && parts[0] == "" {
		root.Link = ""
		return []crumb{root}
	}
	crumbs := make([]crumb, 0, len(parts)+1)
	crumbs = append(crumbs, root)
	walked := "/"
	for i, part := range parts {
		walked += part + "/"
		step := crumb{Name: part, Sep: i < len(parts)-1}
		if i < len(parts)-1 {
			step.Link = (&url.URL{Path: walked}).String()
		}
		crumbs = append(crumbs, step)
	}
	return crumbs
}

// parentOf is the link to the folder above, empty at the root.
func parentOf(virtual string) string {
	cleaned := strings.TrimSuffix(virtual, "/")
	if cleaned == "" || cleaned == "/" {
		return ""
	}
	parent := path.Dir(cleaned)
	if !strings.HasSuffix(parent, "/") {
		parent += "/"
	}
	return parent
}

// readerPage is the answer of the dls_directory_reader endpoint, a plain list
// of links rather than the browsable page. It is what a client that is not a
// browser parses, so it is left exactly as the Node implementation wrote it.
func readerPage(folder string, entries []entry) []byte {
	var page strings.Builder
	page.WriteString("listing directory: ")
	page.WriteString(html.EscapeString(folder))
	page.WriteString("\n")
	for _, item := range entries {
		kind := "dir"
		if item.IsFile {
			kind = "file"
		}
		link := (&url.URL{Path: item.Name}).String()
		page.WriteString(`<a href="`)
		page.WriteString(link)
		page.WriteString(`">`)
		page.WriteString(html.EscapeString(item.Name))
		page.WriteString(`</a> - filetype: `)
		page.WriteString(kind)
		page.WriteString(" filesize: ")
		page.WriteString(itoa(item.Size))
		page.WriteString("<br/>\n")
	}
	return []byte(page.String())
}
