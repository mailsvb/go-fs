package httpd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/mailsvb/go-fs/internal/config"
	"github.com/mailsvb/go-fs/internal/logging"
	"github.com/mailsvb/go-fs/internal/radio"
)

// The Radio page keeps the internet radio stations of the radio
// repositories: it lists each repository's stations with their logos, and
// adds, edits and removes them. It is served under the go-fs marker like the
// Disks page, and decides for itself who may be there: the session of an
// account that may read the folder of a radio repository. Adding a station
// takes the right to create files there, editing one the right to overwrite
// them, and removing one the right to delete them, as the files would.
//
// The stations are the station files and the logos directly in the folder;
// see radio.List. The page does not need the file listing, and is there
// while http.services.files is off.

// actionRadio, the page itself, is named in session.go, which a login
// returns to.
const (
	actionRadioState  = "radio-state"
	actionRadioSave   = "radio-save"
	actionRadioDelete = "radio-delete"
	actionRadioLogo   = "radio-logo"
)

// radioPageMethods are the methods each endpoint of the page answers.
var radioPageMethods = map[string]string{
	actionRadio:       "GET, HEAD",
	actionRadioState:  "GET, HEAD",
	actionRadioLogo:   "GET, HEAD",
	actionRadioSave:   "POST",
	actionRadioDelete: "POST",
}

// radioPageAction reports which endpoint of the Radio page a request is for,
// or "" for any other request.
func radioPageAction(r *http.Request) string {
	action := r.URL.Query().Get(sessionParam)
	if _, ok := radioPageMethods[action]; ok {
		return action
	}
	return ""
}

// radioURL is the Radio page.
func radioURL() string {
	return "/?" + sessionParam + "=" + actionRadio
}

// radioSources are the radio repositories an account may read.
func (s *Server) radioSources(set *settings, user *account) []config.MediaSource {
	if user == nil {
		return nil
	}
	var sources []config.MediaSource
	for _, src := range set.cfg.MediaSources {
		if src.Type == config.RepositoryTypeRadio && fetchGranted(user, src.Folder, actRead) {
			sources = append(sources, src)
		}
	}
	return sources
}

// offersRadio reports whether the request behind cred may use the Radio page.
func (s *Server) offersRadio(set *settings, cred credential) bool {
	return cred.token && cred.user != nil && len(s.radioSources(set, cred.user)) > 0
}

// radioSource is the radio repository of the name the account may read.
func (s *Server) radioSource(set *settings, user *account, name string) (config.MediaSource, bool) {
	for _, src := range s.radioSources(set, user) {
		if src.Name == name {
			return src, true
		}
	}
	return config.MediaSource{}, false
}

// onDisk is where the folder of a repository is.
func (s *Server) onDisk(src config.MediaSource) string {
	return s.root.Resolve("/", src.Folder).Path
}

// handleRadio guards the Radio page and its endpoints and hands the request
// over.
func (s *Server) handleRadio(set *settings, w http.ResponseWriter, r *http.Request, action string) {
	w.Header().Set("Vary", "Cookie")
	w.Header().Set("Cache-Control", "no-store")
	cred := s.identify(set, w, r)
	if !cred.token || cred.user == nil {
		s.logFor(r).Info("http radio refused, no session", "credentials", cred.method,
			"address", clientAddress(set, r))
		if action == actionRadio && browserRequest(r) && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			http.Redirect(w, r, loginURL(r.URL), http.StatusSeeOther)
			return
		}
		http.Error(w, "Not authenticated", http.StatusUnauthorized)
		return
	}
	if len(s.radioSources(set, cred.user)) == 0 {
		// no radio repository the account may read: the page is not there
		http.NotFound(w, r)
		return
	}

	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	switch {
	case action == actionRadio && read:
		s.radioPage(set, w, r, cred)
	case action == actionRadioState && read:
		writeJSON(w, http.StatusOK, s.radioState(set, cred.user))
	case action == actionRadioLogo && read:
		src, ok := s.radioSource(set, cred.user, r.URL.Query().Get("source"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		s.serveRadioLogo(w, r, src, r.URL.Query().Get("id"))
	case radioPageMethods[action] == "POST" && r.Method == http.MethodPost:
		if s.sameSite(set, w, r) {
			s.radioChange(set, w, r, cred.user, action)
		}
	default:
		w.Header().Set("Allow", radioPageMethods[action])
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	}
}

// --- the page ---------------------------------------------------------------

type radioData struct {
	Title   string
	State   radioStateJSON
	Session sessionView
	Nonce   string
	Style   template.CSS
	Script  template.JS
}

var radioTemplate = withCredentials(template.ParseFS(assets, "assets/radio.html", "assets/partials.html"))

var radioScript = withCredentialsScript(mustRead("assets/radio.js"))

func (s *Server) radioPage(set *settings, w http.ResponseWriter, r *http.Request, cred credential) {
	nonce, err := pageNonce()
	if err != nil {
		s.logFor(r).Error("http cannot render the radio page", "error", err)
		http.Error(w, "Server Error", http.StatusInternalServerError)
		return
	}
	who := s.sessionViewFor(set, r, cred)
	who.Page, who.Radio = "Radio", ""
	if filesOn(set) {
		who.Files = "/"
	}
	data := radioData{
		Title:   "Radio",
		State:   s.radioState(set, cred.user),
		Session: who,
		Nonce:   nonce,
		Style:   listingStyle,
		Script:  radioScript,
	}
	var page bytes.Buffer
	if err := radioTemplate.Execute(&page, data); err != nil {
		s.logFor(r).Error("http cannot render the radio page", "error", err)
		http.Error(w, "Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	w.Header().Set("Content-Security-Policy", contentPolicy(nonce))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(page.Bytes())
	}
}

// --- the state --------------------------------------------------------------

type radioStateJSON struct {
	Sources []radioSourceJSON `json:"sources"`
}

type radioSourceJSON struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Folder string `json:"folder"`
	// HomeAssistant says Home Assistant plays the stations.
	HomeAssistant bool `json:"homeAssistant"`
	// Add, Edit and Remove are what the account may do with the stations.
	Add      bool               `json:"add"`
	Edit     bool               `json:"edit"`
	Remove   bool               `json:"remove"`
	Stations []radioStationJSON `json:"stations"`
	Skipped  []radio.Skipped    `json:"skipped"`
	// Error is why the folder could not be read.
	Error string `json:"error,omitempty"`
}

type radioStationJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	// Kind is what the stream is played as, mp3, aac and the like.
	Kind     string `json:"kind"`
	Logo     bool   `json:"logo"`
	Modified int64  `json:"modified"`
}

func stationJSON(e radio.Entry) radioStationJSON {
	return radioStationJSON{ID: e.File, Name: e.Display(), URL: e.URL, Kind: strings.TrimPrefix(e.Ext, "."),
		Logo: e.Logo != "", Modified: e.ModTime.UnixMilli()}
}

func (s *Server) radioState(set *settings, user *account) radioStateJSON {
	state := radioStateJSON{Sources: []radioSourceJSON{}}
	for _, src := range s.radioSources(set, user) {
		row := radioSourceJSON{Name: src.Name, Title: src.Title, Folder: src.Folder, HomeAssistant: src.HomeAssistant,
			Add:      fetchGranted(user, src.Folder+"/", actCreate),
			Edit:     fetchGranted(user, src.Folder+"/", actOverwrite),
			Remove:   fetchGranted(user, src.Folder+"/", actDeleteFile),
			Stations: []radioStationJSON{}, Skipped: []radio.Skipped{}}
		stations, skipped, err := radio.List(s.onDisk(src))
		if err != nil {
			row.Error = "The stations cannot be read: " + err.Error()
		}
		for _, e := range stations {
			row.Stations = append(row.Stations, stationJSON(e))
		}
		if skipped != nil {
			row.Skipped = skipped
		}
		state.Sources = append(state.Sources, row)
	}
	return state
}

// serveRadioLogo sends the logo of a station.
func (s *Server) serveRadioLogo(w http.ResponseWriter, r *http.Request, src config.MediaSource, id string) {
	entry, err := radio.Find(s.onDisk(src), id)
	if err != nil || entry.Logo == "" {
		http.NotFound(w, r)
		return
	}
	file, err := logging.Open(s.logFor(r), filepath.Join(s.onDisk(src), entry.Logo))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	// what is sent is an image of the kind its content is, never anything a
	// browser would run
	head := make([]byte, 512)
	n, _ := io.ReadFull(file, head)
	kind := http.DetectContentType(head[:n])
	if kind != "image/png" && kind != "image/jpeg" && kind != "image/webp" {
		http.NotFound(w, r)
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeContent(w, r, entry.Logo, info.ModTime(), file)
}

// --- what the page asks for -------------------------------------------------

// maxRadioRequest bounds the body of a change: a station and its logo, in
// base64.
const maxRadioRequest = radio.MaxLogo*4/3 + 64<<10

type radioRequest struct {
	Source string `json:"source"`
	// ID is the station edited or removed, "" for a new one.
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	// Logo is the image of a new logo, base64; "" keeps the one there is,
	// and DropLogo removes it.
	Logo     string `json:"logo"`
	DropLogo bool   `json:"dropLogo"`
}

// radioChange saves or removes a station.
func (s *Server) radioChange(set *settings, w http.ResponseWriter, r *http.Request, user *account, action string) {
	var asked radioRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxRadioRequest)).Decode(&asked); err != nil {
		http.Error(w, "The request is not valid JSON, or the logo is too large.", http.StatusBadRequest)
		return
	}
	src, ok := s.radioSource(set, user, asked.Source)
	if !ok {
		http.Error(w, "There is no such radio repository.", http.StatusNotFound)
		return
	}
	log := s.logFor(r).With("user", user.name, "repository", src.Name, "address", clientAddress(set, r))
	folder := src.Folder + "/"
	switch action {
	case actionRadioSave:
		act := actCreate
		if asked.ID != "" {
			act = actOverwrite
		}
		if !fetchGranted(user, folder, act) {
			http.Error(w, "You may not change the stations here.", http.StatusForbidden)
			return
		}
		change := radio.Change{Was: asked.ID, Name: asked.Name, URL: asked.URL, DropLogo: asked.DropLogo}
		if asked.Logo != "" {
			logo, err := base64.StdEncoding.DecodeString(asked.Logo)
			if err != nil {
				http.Error(w, "The logo cannot be read.", http.StatusBadRequest)
				return
			}
			change.Logo = logo
		}
		saved, err := radio.Save(s.onDisk(src), change)
		if err != nil {
			s.radioFailed(w, log, "save", asked.Name, err)
			return
		}
		log.Info("http radio station saved", "station", saved.Display(), "file", saved.File, "was", asked.ID,
			"stream", saved.URL, "logo", saved.Logo != "")
	case actionRadioDelete:
		if !fetchGranted(user, folder, actDeleteFile) {
			http.Error(w, "You may not remove the stations here.", http.StatusForbidden)
			return
		}
		if err := radio.Remove(s.onDisk(src), asked.ID); err != nil {
			s.radioFailed(w, log, "remove", asked.ID, err)
			return
		}
		log.Info("http radio station removed", "file", asked.ID)
	}
	writeJSON(w, http.StatusOK, s.radioState(set, user))
}

// radioFailed answers a change that failed, in words the page can show.
func (s *Server) radioFailed(w http.ResponseWriter, log interface {
	Warn(string, ...any)
}, op, name string, err error) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		http.Error(w, "That station is no longer there; reload the page.", http.StatusNotFound)
	case errors.Is(err, radio.ErrExists):
		http.Error(w, "Another station has that name.", http.StatusConflict)
	case errors.Is(err, fs.ErrPermission):
		log.Warn("http radio station could not be written", "op", op, "station", name, "error", err)
		http.Error(w, "The folder cannot be written to.", http.StatusInternalServerError)
	default:
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			log.Warn("http radio station could not be written", "op", op, "station", name, "error", err)
			http.Error(w, "The station could not be written: "+pathErr.Err.Error(), http.StatusInternalServerError)
			return
		}
		// what the station was refused for: a name, an address or a logo
		http.Error(w, capitalized(err.Error())+".", http.StatusBadRequest)
	}
}

// capitalized is text with its first letter upper case, for a sentence.
func capitalized(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}
