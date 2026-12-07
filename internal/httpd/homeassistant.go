package httpd

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mailsvb/go-fs/internal/config"
	"github.com/mailsvb/go-fs/internal/jellyfin"
	"github.com/mailsvb/go-fs/internal/logging"
	"github.com/mailsvb/go-fs/internal/radio"
	"github.com/mailsvb/go-fs/internal/sonos"
)

// Home Assistant shows go-fs on a dashboard through the go-fs card, a custom
// Lovelace card that go-fs serves itself at /.go-fs/ha/gofs-card.js and that
// Home Assistant loads as a dashboard resource. The card calls the API below
// /.go-fs/ha/api/ from the browser, with a bearer token that sets
// allowHomeAssistant, which its configuration holds:
//
//   - the repositories that set homeAssistant: the stations of a radio one,
//     and the artists, albums, genres and tracks of a jellyfin or a subsonic
//     one, with their logos and covers;
//   - every speaker the background search found, grouped, with what each
//     group plays and the volume of each speaker;
//   - playing a station, a track, an album, an artist or a genre on a
//     group, or on rooms named, which are grouped for it; and pausing, resuming,
//     stopping, skipping, seeking, the volume and the mute of a group or of
//     a speaker, and grouping the speakers.
//
// The token reaches the repositories that set homeAssistant and nothing else
// of the served folder, whatever its paths. A track is played as the
// listing plays one: the speaker is told a link to the file that needs no
// login, and a queue of an album goes on in a session in the server. A
// station is played from its stream, which the speaker fetches itself.
//
// The browser of whoever looks at the dashboard calls the API from the
// origin of Home Assistant, so it answers with the CORS headers that let it:
// to the origins of http.services.homeAssistantOrigins, or to any origin
// where that is empty. A browser never sends a bearer token by itself, so
// no page another site serves can make it call the API.

const (
	// haRoot is where the card and its API are.
	haRoot = "/.go-fs/ha/"
	// haCard is the card.
	haCard = haRoot + "gofs-card.js"
	// haAPI is where the endpoints of the API are, by their name.
	haAPI = haRoot + "api/"
	// maxHARequest bounds the body of a request of the API.
	maxHARequest = 16 << 10
	// maxHAResults bounds a list of a search.
	maxHAResults = 50
)

//go:embed assets/ha/gofs-card.js
var haCardScript []byte

// haCardTag identifies the card as it is now, so a dashboard that has it
// asks only whether it changed.
var haCardTag = func() string {
	sum := sha256.Sum256(haCardScript)
	return `"` + hex.EncodeToString(sum[:8]) + `"`
}()

// haPath reports a request for the card or its API.
func (s *Server) haPath(requestPath string) bool {
	if s.root.CaseInsensitive() {
		return len(requestPath) >= len(haRoot) && strings.EqualFold(requestPath[:len(haRoot)], haRoot)
	}
	return strings.HasPrefix(requestPath, haRoot)
}

// handleHomeAssistant answers the card and its API.
func (s *Server) handleHomeAssistant(set *settings, w http.ResponseWriter, r *http.Request) {
	rest := r.URL.Path[len(haRoot):]
	if strings.EqualFold(rest, "gofs-card.js") {
		s.serveHACard(w, r)
		return
	}
	op, ok := strings.CutPrefix(rest, "api/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !s.haCORS(set, w, r) {
		return
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	endpoint, known := haEndpoints[op]
	if !known {
		http.NotFound(w, r)
		return
	}
	if r.Method != endpoint.method && !(endpoint.method == http.MethodGet && r.Method == http.MethodHead) {
		w.Header().Set("Allow", endpoint.method)
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	token, ok := s.haToken(set, w, r)
	if !ok {
		return
	}
	if endpoint.sonos && !sonosOn(set) {
		http.Error(w, "Sonos is switched off: set http.services.sonos.", http.StatusServiceUnavailable)
		return
	}
	q := &haRequest{s: s, set: set, w: w, r: r, token: token, log: s.logFor(r).With("user", token.name)}
	if r.Method == http.MethodPost {
		if err := json.NewDecoder(io.LimitReader(r.Body, maxHARequest)).Decode(&q.body); err != nil && !errors.Is(err, io.EOF) {
			http.Error(w, "The request is not valid JSON.", http.StatusBadRequest)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), sonosCallTime)
	defer cancel()
	q.ctx = ctx
	endpoint.serve(q)
}

// serveHACard sends the card, to anyone: it is the code of the card and
// nothing else. A module script is fetched with CORS, from the origin of Home
// Assistant.
func (s *Server) serveHACard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("ETag", haCardTag)
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "gofs-card.js", time.Time{}, strings.NewReader(string(haCardScript)))
}

// haCORS sets the CORS headers of an answer of the API, and refuses a
// browser of an origin http.services.homeAssistantOrigins does not list.
func (s *Server) haCORS(set *settings, w http.ResponseWriter, r *http.Request) bool {
	h := w.Header()
	h.Add("Vary", "Origin")
	origin := r.Header.Get("Origin")
	allowed := "*"
	if len(set.cfg.HomeAssistantOrigins) > 0 && origin != "" {
		allowed = ""
		for _, raw := range set.cfg.HomeAssistantOrigins {
			if listed, err := config.HomeAssistantOrigin(raw); err == nil && strings.EqualFold(listed, origin) {
				allowed = origin
			}
		}
		if allowed == "" {
			s.logFor(r).Info("http home assistant refused, the origin is not in http.services.homeAssistantOrigins",
				"origin", origin, "address", clientAddress(set, r))
			http.Error(w, "Forbidden", http.StatusForbidden)
			return false
		}
	}
	h.Set("Access-Control-Allow-Origin", allowed)
	h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	h.Set("Access-Control-Max-Age", "600")
	return true
}

// haToken is the bearer token of a request of the API, which has to set
// allowHomeAssistant.
func (s *Server) haToken(set *settings, w http.ResponseWriter, r *http.Request) (*account, bool) {
	if wait, locked := s.lockedOut(set, r); locked {
		s.logFor(r).Info("http home assistant refused, the address is locked out", "for", wait,
			"address", clientAddress(set, r))
		http.Error(w, "Too many failed logins; try again later.", http.StatusTooManyRequests)
		return nil, false
	}
	presented, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer realm="`+realm+`"`)
		http.Error(w, "The API takes a bearer token that sets allowHomeAssistant.", http.StatusUnauthorized)
		return nil, false
	}
	token := s.checkBearer(set, r, presented)
	if token == nil {
		s.refuseBearer(set, w)
		return nil, false
	}
	if !token.perms.HomeAssistant {
		s.logFor(r).Info("http home assistant refused, the token does not set allowHomeAssistant",
			"user", token.name, "address", clientAddress(set, r))
		http.Error(w, "The token does not set allowHomeAssistant.", http.StatusForbidden)
		return nil, false
	}
	return token, true
}

// haSources are the repositories Home Assistant may browse.
func haSources(set *settings) []config.MediaSource {
	var sources []config.MediaSource
	for _, src := range set.cfg.MediaSources {
		if src.HomeAssistant {
			sources = append(sources, src)
		}
	}
	return sources
}

// haMayPlay reports whether a token may still have a file of a repository
// played: it sets allowHomeAssistant, has not expired, and the repository
// still sets homeAssistant and holds the file.
func (s *Server) haMayPlay(set *settings, owner, source, virtual string) bool {
	token := accountNamed(set.tokens, owner)
	if token == nil || tokenExpired(token) || !token.perms.HomeAssistant {
		return false
	}
	for _, src := range haSources(set) {
		if src.Name == source && strings.HasPrefix(virtual, strings.TrimSuffix(src.Folder, "/")+"/") {
			return true
		}
	}
	return false
}

// haRequest is a request of the API.
type haRequest struct {
	s     *Server
	set   *settings
	w     http.ResponseWriter
	r     *http.Request
	ctx   context.Context
	token *account
	log   *slog.Logger
	body  haBody
}

// haBody is what a POST of the API may carry.
type haBody struct {
	// Group is the id of a group, and Rooms the rooms to play on in its
	// place, as ?go-fs=sonos takes them.
	Group string   `json:"group,omitempty"`
	Rooms []string `json:"rooms,omitempty"`
	// Join is more groups whose speakers join Group to play along.
	Join []string `json:"join,omitempty"`
	// Speaker is the uuid of one speaker.
	Speaker string `json:"speaker,omitempty"`
	Volume  *int   `json:"volume,omitempty"`
	Muted   *bool  `json:"muted,omitempty"`
	// Position is where seek goes, seconds from the start.
	Position *int `json:"position,omitempty"`

	// What play plays: a station of a radio repository, or a track, an
	// album, an artist or a genre of a music one, from the track at Index.
	Source  string `json:"source,omitempty"`
	Station string `json:"station,omitempty"`
	Track   string `json:"track,omitempty"`
	Album   string `json:"album,omitempty"`
	Artist  string `json:"artist,omitempty"`
	Genre   string `json:"genre,omitempty"`
	Index   *int   `json:"index,omitempty"`
}

type haEndpoint struct {
	method string
	// sonos says the endpoint needs http.services.sonos.
	sonos bool
	serve func(*haRequest)
}

var haEndpoints = map[string]haEndpoint{
	"info":           {method: http.MethodGet, serve: (*haRequest).info},
	"stations":       {method: http.MethodGet, serve: (*haRequest).stations},
	"logo":           {method: http.MethodGet, serve: (*haRequest).logo},
	"artists":        {method: http.MethodGet, serve: (*haRequest).artists},
	"albums":         {method: http.MethodGet, serve: (*haRequest).albums},
	"genres":         {method: http.MethodGet, serve: (*haRequest).genres},
	"tracks":         {method: http.MethodGet, serve: (*haRequest).tracks},
	"cover":          {method: http.MethodGet, serve: (*haRequest).cover},
	"search":         {method: http.MethodGet, serve: (*haRequest).search},
	"speakers":       {method: http.MethodGet, sonos: true, serve: (*haRequest).speakers},
	"refresh":        {method: http.MethodPost, sonos: true, serve: (*haRequest).refresh},
	"play":           {method: http.MethodPost, sonos: true, serve: (*haRequest).play},
	"pause":          {method: http.MethodPost, sonos: true, serve: (*haRequest).control},
	"resume":         {method: http.MethodPost, sonos: true, serve: (*haRequest).control},
	"stop":           {method: http.MethodPost, sonos: true, serve: (*haRequest).control},
	"volume":         {method: http.MethodPost, sonos: true, serve: (*haRequest).control},
	"mute":           {method: http.MethodPost, sonos: true, serve: (*haRequest).control},
	"seek":           {method: http.MethodPost, sonos: true, serve: (*haRequest).control},
	"next":           {method: http.MethodPost, sonos: true, serve: (*haRequest).skip},
	"previous":       {method: http.MethodPost, sonos: true, serve: (*haRequest).skip},
	"ungroup":        {method: http.MethodPost, sonos: true, serve: (*haRequest).ungroup},
	"join":           {method: http.MethodPost, sonos: true, serve: (*haRequest).join},
	"leave":          {method: http.MethodPost, sonos: true, serve: (*haRequest).leave},
	"speaker-volume": {method: http.MethodPost, sonos: true, serve: (*haRequest).speaker},
	"speaker-mute":   {method: http.MethodPost, sonos: true, serve: (*haRequest).speaker},
}

// op is the name of the endpoint the request is for.
func (q *haRequest) op() string { return strings.TrimPrefix(q.r.URL.Path[len(haRoot):], "api/") }

func (q *haRequest) fail(status int, text string) { http.Error(q.w, text, status) }

// --- what there is to play --------------------------------------------------

type haSourceJSON struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
}

func (q *haRequest) info() {
	sources := []haSourceJSON{}
	for _, src := range haSources(q.set) {
		sources = append(sources, haSourceJSON{ID: src.Name, Type: src.Type, Title: src.Title})
	}
	writeJSON(q.w, http.StatusOK, map[string]any{"sources": sources, "sonos": sonosOn(q.set)})
}

// source is the repository the query names, which Home Assistant may browse
// and is of a kind in kinds.
func (q *haRequest) source(name string, kinds ...string) (config.MediaSource, bool) {
	for _, src := range haSources(q.set) {
		if src.Name == name && slices.Contains(kinds, src.Type) {
			return src, true
		}
	}
	q.fail(http.StatusNotFound, "There is no such repository for Home Assistant.")
	return config.MediaSource{}, false
}

func (q *haRequest) stations() {
	src, ok := q.source(q.r.URL.Query().Get("source"), config.RepositoryTypeRadio)
	if !ok {
		return
	}
	stations, _, err := radio.List(q.s.onDisk(src))
	if err != nil {
		q.log.Warn("http home assistant cannot read the stations", "repository", src.Name, "error", err)
		q.fail(http.StatusInternalServerError, "The stations cannot be read.")
		return
	}
	views := make([]radioStationJSON, 0, len(stations))
	for _, e := range stations {
		views = append(views, stationJSON(e))
	}
	writeJSON(q.w, http.StatusOK, map[string]any{"stations": views})
}

func (q *haRequest) logo() {
	src, ok := q.source(q.r.URL.Query().Get("source"), config.RepositoryTypeRadio)
	if !ok {
		return
	}
	q.s.serveRadioLogo(q.w, q.r, src, q.r.URL.Query().Get("id"))
}

// library is the library of a music repository the query names, built
// already or empty.
func (q *haRequest) library() (*jellyfin.Library, config.MediaSource, bool) {
	src, ok := q.source(q.r.URL.Query().Get("source"), config.RepositoryTypeJellyfin, config.RepositoryTypeSubsonic)
	if !ok {
		return nil, src, false
	}
	return haLibrary(src), src, true
}

func haLibrary(src config.MediaSource) *jellyfin.Library {
	for _, l := range jellyfin.Libraries(src.Type) {
		if l.Name == src.Name {
			return l
		}
	}
	return &jellyfin.Library{Name: src.Name, Title: src.Title, Folder: src.Folder}
}

type haArtistJSON struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Albums int    `json:"albums"`
	Cover  string `json:"cover,omitempty"`
}

type haAlbumJSON struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Artist string `json:"artist"`
	Year   int    `json:"year,omitempty"`
	Tracks int    `json:"tracks"`
	Cover  string `json:"cover,omitempty"`
}

type haGenreJSON struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Albums int    `json:"albums"`
	Tracks int    `json:"tracks"`
	Cover  string `json:"cover,omitempty"`
}

type haTrackJSON struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Artist   string `json:"artist"`
	Album    string `json:"album"`
	AlbumID  string `json:"albumId"`
	Number   int    `json:"number,omitempty"`
	Disc     int    `json:"disc,omitempty"`
	Duration int    `json:"duration"`
	Cover    string `json:"cover,omitempty"`
	// Playable says a Sonos speaker plays the kind of file it is.
	Playable bool `json:"playable"`
}

// coverID is the item whose cover the card asks for, "" for one without.
func coverID(item jellyfin.Item) string {
	if _, _, ok := jellyfin.CoverOf(item); ok {
		return item.ItemID()
	}
	return ""
}

func artistJSON(a *jellyfin.Artist) haArtistJSON {
	return haArtistJSON{ID: a.ID, Name: a.Name, Albums: len(a.Albums), Cover: coverID(a)}
}

func albumJSON(a *jellyfin.Album) haAlbumJSON {
	view := haAlbumJSON{ID: a.ID, Name: a.Name, Year: a.Year, Tracks: len(a.Tracks), Cover: coverID(a)}
	if a.Artist != nil {
		view.Artist = a.Artist.Name
	}
	return view
}

func genreJSON(g *jellyfin.Genre) haGenreJSON {
	return haGenreJSON{ID: g.ID, Name: g.Name, Albums: len(g.Albums), Tracks: len(g.Tracks), Cover: coverID(g)}
}

func trackJSON(t *jellyfin.Track) haTrackJSON {
	view := haTrackJSON{ID: t.ID, Name: t.Name, Number: t.Number, Disc: t.Disc,
		Duration: int(t.Duration.Seconds()), Playable: sonosPlayable(t.Href)}
	if t.Artist != nil {
		view.Artist = t.Artist.Name
	}
	if t.Album != nil {
		view.Album, view.AlbumID, view.Cover = t.Album.Name, t.Album.ID, coverID(t.Album)
	}
	return view
}

func (q *haRequest) artists() {
	l, _, ok := q.library()
	if !ok {
		return
	}
	views := make([]haArtistJSON, 0, len(l.Artists))
	for _, a := range l.Artists {
		views = append(views, artistJSON(a))
	}
	writeJSON(q.w, http.StatusOK, map[string]any{"artists": views})
}

func (q *haRequest) albums() {
	l, _, ok := q.library()
	if !ok {
		return
	}
	albums := l.Albums
	if id := q.r.URL.Query().Get("artist"); id != "" {
		a, ok := l.Item(id).(*jellyfin.Artist)
		if !ok {
			q.fail(http.StatusNotFound, "There is no such artist.")
			return
		}
		albums = a.Albums
	}
	views := make([]haAlbumJSON, 0, len(albums))
	for _, a := range albums {
		views = append(views, albumJSON(a))
	}
	writeJSON(q.w, http.StatusOK, map[string]any{"albums": views})
}

// genres are the genres the tracks of the library are tagged with, by name.
func (q *haRequest) genres() {
	l, _, ok := q.library()
	if !ok {
		return
	}
	views := make([]haGenreJSON, 0, len(l.Genres))
	for _, g := range l.Genres {
		views = append(views, genreJSON(g))
	}
	writeJSON(q.w, http.StatusOK, map[string]any{"genres": views})
}

func (q *haRequest) tracks() {
	l, _, ok := q.library()
	if !ok {
		return
	}
	var tracks []*jellyfin.Track
	query := q.r.URL.Query()
	switch {
	case query.Get("album") != "":
		a, ok := l.Item(query.Get("album")).(*jellyfin.Album)
		if !ok {
			q.fail(http.StatusNotFound, "There is no such album.")
			return
		}
		tracks = a.Tracks
	case query.Get("artist") != "":
		a, ok := l.Item(query.Get("artist")).(*jellyfin.Artist)
		if !ok {
			q.fail(http.StatusNotFound, "There is no such artist.")
			return
		}
		tracks = a.Tracks
	case query.Get("genre") != "":
		g, ok := l.Item(query.Get("genre")).(*jellyfin.Genre)
		if !ok {
			q.fail(http.StatusNotFound, "There is no such genre.")
			return
		}
		tracks = g.Tracks
	default:
		// every track of the library, by title, as the card lists them where
		// it shows tracks alone
		tracks = slices.Clone(l.Tracks)
		slices.SortStableFunc(tracks, func(a, b *jellyfin.Track) int {
			return strings.Compare(jellyfin.SortName(a.Name), jellyfin.SortName(b.Name))
		})
	}
	views := make([]haTrackJSON, 0, len(tracks))
	for _, t := range tracks {
		views = append(views, trackJSON(t))
	}
	writeJSON(q.w, http.StatusOK, map[string]any{"tracks": views})
}

func (q *haRequest) cover() {
	l, _, ok := q.library()
	if !ok {
		return
	}
	item := l.Item(q.r.URL.Query().Get("id"))
	if item == nil || !q.s.serveCover(q.w, q.r, item, "home assistant") {
		http.NotFound(q.w, q.r)
	}
}

// search finds the stations, artists, albums and tracks whose names hold
// what is asked, in every repository Home Assistant may browse, or in the
// one named.
func (q *haRequest) search() {
	needle := strings.ToLower(strings.TrimSpace(q.r.URL.Query().Get("q")))
	only := q.r.URL.Query().Get("source")
	type stationHit struct {
		Source string `json:"source"`
		radioStationJSON
	}
	type hit[T any] struct {
		Source string `json:"source"`
		Item   T      `json:"item"`
	}
	out := struct {
		Stations []stationHit        `json:"stations"`
		Artists  []hit[haArtistJSON] `json:"artists"`
		Albums   []hit[haAlbumJSON]  `json:"albums"`
		Tracks   []hit[haTrackJSON]  `json:"tracks"`
	}{Stations: []stationHit{}, Artists: []hit[haArtistJSON]{}, Albums: []hit[haAlbumJSON]{}, Tracks: []hit[haTrackJSON]{}}
	if needle == "" {
		writeJSON(q.w, http.StatusOK, out)
		return
	}
	has := func(name string) bool { return strings.Contains(strings.ToLower(name), needle) }
	for _, src := range haSources(q.set) {
		if only != "" && src.Name != only {
			continue
		}
		if src.Type == config.RepositoryTypeRadio {
			stations, _, _ := radio.List(q.s.onDisk(src))
			for _, e := range stations {
				if len(out.Stations) < maxHAResults && has(e.Display()) {
					out.Stations = append(out.Stations, stationHit{src.Name, stationJSON(e)})
				}
			}
			continue
		}
		l := haLibrary(src)
		for _, a := range l.Artists {
			if len(out.Artists) < maxHAResults && has(a.Name) {
				out.Artists = append(out.Artists, hit[haArtistJSON]{src.Name, artistJSON(a)})
			}
		}
		for _, a := range l.Albums {
			if len(out.Albums) < maxHAResults && has(a.Name) {
				out.Albums = append(out.Albums, hit[haAlbumJSON]{src.Name, albumJSON(a)})
			}
		}
		for _, t := range l.Tracks {
			if len(out.Tracks) < maxHAResults && has(t.Name) {
				out.Tracks = append(out.Tracks, hit[haTrackJSON]{src.Name, trackJSON(t)})
			}
		}
	}
	writeJSON(q.w, http.StatusOK, out)
}

// --- the speakers -----------------------------------------------------------

type haMemberJSON struct {
	UUID   string `json:"uuid"`
	Room   string `json:"room"`
	Model  string `json:"model,omitempty"`
	Volume int    `json:"volume"`
	Muted  bool   `json:"muted"`
	// Error is why the speaker could not be asked.
	Error string `json:"error,omitempty"`
}

type haGroupJSON struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Coordinator string         `json:"coordinator"`
	Members     []haMemberJSON `json:"members"`
	State       *sonos.State   `json:"state,omitempty"`
	// Station says the group plays an internet radio stream.
	Station bool `json:"station"`
	// Session is the queue go-fs plays on the group, if it plays one.
	Session *sonosSessionView `json:"session,omitempty"`
	// Art is the image of what the group plays, where go-fs knows one.
	Art   *haArtJSON `json:"art,omitempty"`
	Error string     `json:"error,omitempty"`
}

// haArtJSON names the image of what a group plays: the logo of a station,
// as logo asks for it, or the cover of an album, as cover does.
type haArtJSON struct {
	Kind   string `json:"kind"` // logo or cover
	Source string `json:"source"`
	ID     string `json:"id"`
	// V changes with the image, so the card fetches it again.
	V int64 `json:"v,omitempty"`
}

// haStation is a station Home Assistant had a group play, and the address
// its speaker was told.
type haStation struct {
	source string
	entry  radio.Entry
	uri    string
}

// rememberStation keeps the station a group was told to play, for haArt.
func (s *Server) rememberStation(lead, source string, entry radio.Entry) {
	st := &s.sonos
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.stations == nil {
		st.stations = map[string]haStation{}
	}
	st.stations[lead] = haStation{source: source, entry: entry, uri: sonos.StreamURI(entry.URL)}
}

// haArt is the image of what a group plays: the logo of the station Home
// Assistant had it play, while it still plays that, or the cover of the
// album of the track a queue of Home Assistant plays on it. nil where there
// is none, as for what the Sonos app played.
func (s *Server) haArt(set *settings, g sonos.Group, st sonos.State, ss *sonosSession) *haArtJSON {
	if ss != nil {
		name, href := ss.playing()
		if name == "" || href == "" {
			return nil
		}
		i := slices.IndexFunc(haSources(set), func(src config.MediaSource) bool { return src.Name == name })
		if i < 0 {
			return nil
		}
		lib := haLibrary(haSources(set)[i])
		if lib == nil {
			return nil
		}
		j := slices.IndexFunc(lib.Tracks, func(t *jellyfin.Track) bool { return t.Href == href })
		if j < 0 || lib.Tracks[j].Album == nil {
			return nil
		}
		if id := coverID(lib.Tracks[j].Album); id != "" {
			return &haArtJSON{Kind: "cover", Source: name, ID: id}
		}
		return nil
	}
	if !sonos.IsStream(st.URI) {
		return nil
	}
	s.sonos.mu.Lock()
	played, ok := s.sonos.stations[g.Coordinator.UUID]
	s.sonos.mu.Unlock()
	if ok && played.uri == st.URI && played.entry.Logo != "" &&
		slices.ContainsFunc(haSources(set), func(src config.MediaSource) bool { return src.Name == played.source }) {
		return &haArtJSON{Kind: "logo", Source: played.source, ID: played.entry.File, V: played.entry.ModTime.UnixMilli()}
	}
	return s.haStationArt(set, st)
}

// haStationArt is the logo of the station of a radio repository a group
// plays, found by its stream, or else by the title the speaker gives, as
// for a station played before go-fs started, or by the Sonos app.
func (s *Server) haStationArt(set *settings, st sonos.State) *haArtJSON {
	var byTitle *haArtJSON
	for _, src := range haSources(set) {
		if src.Type != config.RepositoryTypeRadio {
			continue
		}
		stations, _, err := radio.List(s.onDisk(src))
		if err != nil {
			continue
		}
		for _, e := range stations {
			if e.Logo == "" {
				continue
			}
			art := &haArtJSON{Kind: "logo", Source: src.Name, ID: e.File, V: e.ModTime.UnixMilli()}
			if sonos.StreamURI(e.URL) == st.URI {
				return art
			}
			if byTitle == nil && st.Title != "" && strings.EqualFold(st.Title, e.Display()) {
				byTitle = art
			}
		}
	}
	return byTitle
}

// speakers answers every group of speakers with what it does, and every
// speaker the searches know of.
func (q *haRequest) speakers() {
	groups, err := q.s.sonosGroups(q.ctx, q.set, false)
	if err != nil {
		q.fail(http.StatusBadGateway, "The speakers cannot be searched for: "+err.Error())
		return
	}
	q.writeSpeakers(groups)
}

func (q *haRequest) refresh() {
	groups, err := q.s.sonosGroups(q.ctx, q.set, true)
	if err != nil {
		q.fail(http.StatusBadGateway, "The speakers cannot be searched for: "+err.Error())
		return
	}
	q.log.Info("http home assistant searched for the speakers", "groups", len(groups))
	q.writeSpeakers(groups)
}

func (q *haRequest) writeSpeakers(groups []sonos.Group) {
	client := q.s.sonos.clientOf()
	views := make([]haGroupJSON, len(groups))
	var wg sync.WaitGroup
	for i, g := range groups {
		views[i] = haGroupJSON{ID: g.ID, Name: g.Name(), Coordinator: g.Coordinator.UUID,
			Members: make([]haMemberJSON, len(g.Members))}
		wg.Go(func() {
			st, err := client.State(q.ctx, g.Coordinator.Host)
			if err != nil {
				views[i].Error = err.Error()
				return
			}
			if st.Source == sonos.SourceTV {
				st.Input = q.audioInput(g, st.URI)
			}
			views[i].State, views[i].Station = &st, sonos.IsStream(st.URI)
		})
		for j, m := range g.Members {
			views[i].Members[j] = haMemberJSON{UUID: m.UUID, Room: m.Room, Model: m.Model}
			wg.Go(func() {
				volume, muted, err := client.Volume(q.ctx, m.Host)
				if err != nil {
					views[i].Members[j].Error = err.Error()
					return
				}
				views[i].Members[j].Volume, views[i].Members[j].Muted = volume, muted
			})
		}
	}
	wg.Wait()
	for i, g := range groups {
		ss := q.s.sonosSessionOn(g)
		if ss != nil {
			view := ss.view()
			views[i].Session = &view
		}
		var st sonos.State
		if views[i].State != nil {
			st = *views[i].State
		}
		views[i].Art = q.s.haArt(q.set, g, st, ss)
	}
	writeJSON(q.w, http.StatusOK, map[string]any{"groups": views, "speakers": q.s.sonos.speakerList()})
}

// audioInput is the format of the sound of the TV a group plays at uri, as
// the home theatre of that TV reads it; "" where it cannot be asked.
func (q *haRequest) audioInput(g sonos.Group, uri string) string {
	host := g.Coordinator.Host
	if id := sonos.TVSpeaker(uri); id != "" {
		if i := slices.IndexFunc(g.Members, func(m sonos.Player) bool { return m.UUID == id }); i >= 0 {
			host = g.Members[i].Host
		}
	}
	input, err := q.s.sonos.clientOf().AudioInput(q.ctx, host)
	if err != nil {
		q.log.Debug("http home assistant cannot read the input of the TV", "room", g.Coordinator.Room, "error", err)
	}
	return input
}

// sonosSessionOn is the session that runs on the group, nil for none.
func (s *Server) sonosSessionOn(g sonos.Group) *sonosSession {
	running := s.sonos.sessions.matching(func(ss *sonosSession) bool {
		ss.mu.Lock()
		defer ss.mu.Unlock()
		return ss.group.Coordinator.UUID == g.Coordinator.UUID
	})
	var newest *sonosSession
	for _, ss := range running {
		if newest == nil || ss.started.After(newest.started) {
			newest = ss
		}
	}
	return newest
}

// group is the group the body names, by its id or by the first of its rooms,
// answering the request where there is none.
func (q *haRequest) group() (sonos.Group, bool) {
	var group sonos.Group
	var ok bool
	var err error
	if q.body.Group == "" && len(q.body.Rooms) > 0 {
		var players []sonos.Player
		var groups []sonos.Group
		players, groups, err = q.s.sonosFindRooms(q.ctx, q.set, q.body.Rooms[:1])
		if len(players) == 1 {
			group, ok = groups[0], true
		}
	} else if q.body.Group != "" {
		group, ok, err = q.s.sonosGroup(q.ctx, q.set, q.body.Group)
	} else {
		q.fail(http.StatusBadRequest, "Name a group or a room.")
		return group, false
	}
	if err != nil {
		var missing *sonosMissingRoom
		if errors.As(err, &missing) {
			q.fail(http.StatusNotFound, err.Error())
			return group, false
		}
		q.fail(http.StatusBadGateway, "The speakers cannot be searched for: "+err.Error())
		return group, false
	}
	if !ok {
		q.fail(http.StatusNotFound, "That speaker is not on the network any more.")
		return group, false
	}
	return group, true
}

// player is the speaker the body names by its uuid.
func (q *haRequest) player() (sonos.Player, sonos.Group, bool) {
	if q.body.Speaker == "" {
		q.fail(http.StatusBadRequest, "Name a speaker.")
		return sonos.Player{}, sonos.Group{}, false
	}
	groups, err := q.s.sonosGroups(q.ctx, q.set, false)
	if err != nil {
		q.fail(http.StatusBadGateway, "The speakers cannot be searched for: "+err.Error())
		return sonos.Player{}, sonos.Group{}, false
	}
	for _, g := range groups {
		for _, m := range g.Members {
			if m.UUID == q.body.Speaker {
				return m, g, true
			}
		}
	}
	q.fail(http.StatusNotFound, "That speaker is not on the network any more.")
	return sonos.Player{}, sonos.Group{}, false
}

// done answers a call to the speakers.
func (q *haRequest) done(group sonos.Group, err error) {
	if err != nil {
		q.s.sonosFailed(q.w, group, q.op(), err)
		return
	}
	q.log.Debug("http home assistant "+q.op(), "room", group.Coordinator.Room)
	q.w.WriteHeader(http.StatusNoContent)
}

// control pauses, resumes, stops, seeks, mutes or sets the volume of a group.
func (q *haRequest) control() {
	group, ok := q.group()
	if !ok {
		return
	}
	client := q.s.sonos.clientOf()
	host := group.Coordinator.Host
	var err error
	switch q.op() {
	case "pause":
		err = client.Pause(q.ctx, host)
	case "resume":
		err = client.Resume(q.ctx, host)
	case "stop":
		// a session on the group would take the stop for the end of a file
		// and play on
		q.s.sonosEnd("Stopped.", group)
		err = client.Stop(q.ctx, host)
	case "volume":
		if q.body.Volume == nil {
			q.fail(http.StatusBadRequest, "The request names no volume.")
			return
		}
		err = client.SetGroupVolume(q.ctx, host, *q.body.Volume)
	case "mute":
		if q.body.Muted == nil {
			q.fail(http.StatusBadRequest, "The request says neither to mute nor to unmute.")
			return
		}
		err = client.SetGroupMute(q.ctx, host, *q.body.Muted)
	case "seek":
		if q.body.Position == nil {
			q.fail(http.StatusBadRequest, "The request names no position.")
			return
		}
		err = client.Seek(q.ctx, host, *q.body.Position)
		if ss := q.s.sonosSessionOn(group); err == nil && ss != nil {
			ss.seeked(*q.body.Position)
		}
	}
	q.done(group, err)
}

// skip plays the next or the previous file of the queue go-fs plays on the
// group.
func (q *haRequest) skip() {
	group, ok := q.group()
	if !ok {
		return
	}
	ss := q.s.sonosSessionOn(group)
	if ss == nil {
		q.fail(http.StatusConflict, "go-fs plays no queue on "+group.Name()+".")
		return
	}
	ss.mu.Lock()
	index := ss.index
	ss.mu.Unlock()
	if q.op() == "next" {
		index++
	} else {
		index--
	}
	if !ss.skip(index) {
		q.fail(http.StatusConflict, "There is no file to play there.")
		return
	}
	q.log.Debug("http home assistant "+q.op(), "room", group.Coordinator.Room, "index", index)
	q.w.WriteHeader(http.StatusNoContent)
}

// ungroup has every room of the group play on its own.
func (q *haRequest) ungroup() {
	group, ok := q.group()
	if !ok {
		return
	}
	q.s.sonosUngroup(q.ctx, q.set, q.w, q.r, credential{user: q.token, method: "bearer"}, group)
}

// join has a speaker leave its group and play along with another.
func (q *haRequest) join() {
	player, its, ok := q.player()
	if !ok {
		return
	}
	group, ok := q.group()
	if !ok {
		return
	}
	if groupHas(group, player.UUID) {
		q.w.WriteHeader(http.StatusNoContent)
		return
	}
	if its.Coordinator.UUID == player.UUID {
		// the queue it led ends: it plays what the group plays now
		q.s.sonosEnd("Its speaker joined "+group.Name()+".", its)
	}
	err := q.s.sonos.clientOf().Join(q.ctx, player.Host, group.Coordinator.UUID)
	q.s.sonos.forget()
	if err == nil {
		q.log.Info("http home assistant speaker joined", "room", player.Room, "group", group.Coordinator.Room)
	}
	q.done(group, err)
}

// leave has a speaker leave its group and play on its own.
func (q *haRequest) leave() {
	player, its, ok := q.player()
	if !ok {
		return
	}
	if len(its.Members) <= 1 {
		q.w.WriteHeader(http.StatusNoContent)
		return
	}
	err := q.s.sonos.clientOf().Leave(q.ctx, player.Host)
	q.s.sonos.forget()
	if err == nil {
		q.log.Info("http home assistant speaker left its group", "room", player.Room, "group", its.Coordinator.Room)
	}
	q.done(sonos.Group{ID: player.UUID, Coordinator: player, Members: []sonos.Player{player}}, err)
}

// speaker sets the volume or the mute of one speaker.
func (q *haRequest) speaker() {
	player, _, ok := q.player()
	if !ok {
		return
	}
	alone := sonos.Group{ID: player.UUID, Coordinator: player, Members: []sonos.Player{player}}
	client := q.s.sonos.clientOf()
	switch q.op() {
	case "speaker-volume":
		if q.body.Volume == nil {
			q.fail(http.StatusBadRequest, "The request names no volume.")
			return
		}
		q.done(alone, client.SetVolume(q.ctx, player.Host, *q.body.Volume))
	case "speaker-mute":
		if q.body.Muted == nil {
			q.fail(http.StatusBadRequest, "The request says neither to mute nor to unmute.")
			return
		}
		q.done(alone, client.SetMute(q.ctx, player.Host, *q.body.Muted))
	}
}

// --- playing ----------------------------------------------------------------

// play has a group play a station, or a track, an album or an artist from
// the track at index.
func (q *haRequest) play() {
	body := q.body
	var station radio.Entry
	var lib *jellyfin.Library
	var src config.MediaSource
	var queue []*jellyfin.Track
	index := 0
	switch {
	case body.Station != "":
		var ok bool
		if src, ok = q.source(body.Source, config.RepositoryTypeRadio); !ok {
			return
		}
		var err error
		if station, err = radio.Find(q.s.onDisk(src), body.Station); err != nil {
			q.fail(http.StatusNotFound, "There is no such station.")
			return
		}
	case body.Track != "" || body.Album != "" || body.Artist != "" || body.Genre != "":
		var ok bool
		if src, ok = q.source(body.Source, config.RepositoryTypeJellyfin, config.RepositoryTypeSubsonic); !ok {
			return
		}
		lib = haLibrary(src)
		var first *jellyfin.Track
		switch {
		case body.Track != "":
			// a track plays with the rest of its album after it, as a file
			// of the listing plays with the rest of its folder
			t, ok := lib.Item(body.Track).(*jellyfin.Track)
			if !ok {
				q.fail(http.StatusNotFound, "There is no such track.")
				return
			}
			queue, first = t.Album.Tracks, t
		case body.Album != "":
			a, ok := lib.Item(body.Album).(*jellyfin.Album)
			if !ok {
				q.fail(http.StatusNotFound, "There is no such album.")
				return
			}
			queue = a.Tracks
		case body.Genre != "":
			g, ok := lib.Item(body.Genre).(*jellyfin.Genre)
			if !ok {
				q.fail(http.StatusNotFound, "There is no such genre.")
				return
			}
			queue = g.Tracks
		default:
			a, ok := lib.Item(body.Artist).(*jellyfin.Artist)
			if !ok {
				q.fail(http.StatusNotFound, "There is no such artist.")
				return
			}
			queue = a.Tracks
		}
		// a speaker plays only some kinds of file; the others are left out
		queue = slices.DeleteFunc(slices.Clone(queue), func(t *jellyfin.Track) bool { return !sonosPlayable(t.Href) })
		if len(queue) > maxSonosFiles {
			queue = queue[:maxSonosFiles]
		}
		switch {
		case len(queue) == 0:
			q.fail(http.StatusUnsupportedMediaType, "None of the tracks is of a kind Sonos speakers play.")
			return
		case first != nil:
			if index = slices.Index(queue, first); index < 0 {
				q.fail(http.StatusUnsupportedMediaType, "Sonos speakers do not play this kind of file.")
				return
			}
		case body.Index != nil:
			if index = *body.Index; index < 0 || index >= len(queue) {
				q.fail(http.StatusBadRequest, "There is no track at that index.")
				return
			}
		}
	default:
		q.fail(http.StatusBadRequest, "Name a station, a track, an album, an artist or a genre to play.")
		return
	}

	group, joining, failed, ok := q.playGroup()
	if !ok {
		return
	}
	// a session that plays on any of the speakers ends: they play this now
	q.s.sonosEnd("Something else plays on its speakers now.", append([]sonos.Group{group}, joining...)...)
	group, joinFailed := q.s.sonosJoin(q.ctx, group, joining)
	failed = append(failed, joinFailed...)
	client := q.s.sonos.clientOf()
	if body.Volume != nil {
		if err := client.SetGroupVolume(q.ctx, group.Coordinator.Host, *body.Volume); err != nil {
			q.log.Warn("http home assistant volume not set", "room", group.Coordinator.Room, "error", err)
			failed = append(failed, "The volume could not be set: "+err.Error())
		}
	}
	answer := map[string]any{}
	if station.File != "" {
		err := client.PlayStream(q.ctx, group.Coordinator.Host, station.URL, station.Display())
		if sonos.NotCoordinator(err) {
			if regrouped, ok := q.s.sonosRegrouped(q.ctx, q.set, group.Coordinator.UUID); ok {
				group = regrouped
				err = client.PlayStream(q.ctx, group.Coordinator.Host, station.URL, station.Display())
			}
		}
		if err != nil {
			q.s.sonosFailed(q.w, group, "play", err)
			return
		}
		q.s.rememberStation(group.Coordinator.UUID, src.Name, station)
		q.log.Info("http home assistant plays a station", "repository", src.Name, "station", station.Display(),
			"stream", station.URL, "room", group.Coordinator.Room, "rooms", len(group.Members))
		answer["title"] = station.Display()
	} else {
		folder := strings.TrimSuffix(lib.Folder, "/") + "/"
		files := make([]string, len(queue))
		for i, t := range queue {
			files[i] = t.Href
		}
		target := q.s.root.Resolve("/", folder+files[index])
		info, err := logging.Stat(q.log, target.Path)
		if !target.Valid || err != nil || !info.Mode().IsRegular() {
			q.fail(http.StatusNotFound, "The file of the track is not there any more.")
			return
		}
		var track sonos.Track
		group, track, err = q.s.sonosStartTrack(q.ctx, q.set, group, target, info)
		if err != nil {
			if linkErr := (*sonosLinkError)(nil); errors.As(err, &linkErr) {
				q.fail(http.StatusServiceUnavailable, err.Error())
				return
			}
			q.s.sonosFailed(q.w, group, "play", err)
			return
		}
		session, err := q.s.sonosStartSession(q.token.name, folder, files, index, group, track.Title, src.Name)
		if err != nil {
			q.fail(http.StatusInternalServerError, "Server Error")
			return
		}
		q.log.Info("http home assistant plays", "repository", src.Name, "file", path.Join(folder, files[index]),
			"queue", len(files), "room", group.Coordinator.Room, "rooms", len(group.Members))
		answer["title"] = track.Title
		answer["session"] = session.view()
	}
	answer["group"], answer["name"], answer["rooms"] = group.ID, group.Name(), roomsOf(group)
	if len(failed) > 0 {
		answer["failed"] = failed
	}
	writeJSON(q.w, http.StatusOK, answer)
}

// playGroup is the group play plays on, and the groups whose speakers are to
// join it: the group the body names and those of join, or the rooms it
// names, which are grouped for it.
func (q *haRequest) playGroup() (sonos.Group, []sonos.Group, []string, bool) {
	body := q.body
	if body.Group == "" && len(body.Rooms) > 0 {
		players, groups, err := q.s.sonosFindRooms(q.ctx, q.set, body.Rooms)
		if err != nil {
			var missing *sonosMissingRoom
			if errors.As(err, &missing) {
				q.fail(http.StatusNotFound, err.Error())
				return sonos.Group{}, nil, nil, false
			}
			q.fail(http.StatusBadGateway, "The speakers cannot be searched for: "+err.Error())
			return sonos.Group{}, nil, nil, false
		}
		group, joining, failed, err := q.s.sonosRegroup(q.ctx, players, groups)
		if err != nil {
			q.s.sonosFailed(q.w, group, "play", err)
			return sonos.Group{}, nil, nil, false
		}
		return group, joining, failed, true
	}
	group, ok := q.group()
	if !ok {
		return sonos.Group{}, nil, nil, false
	}
	var joining []sonos.Group
	for _, id := range body.Join {
		if id == group.ID || slices.ContainsFunc(joining, func(g sonos.Group) bool { return g.ID == id }) {
			continue
		}
		g, ok, err := q.s.sonosGroup(q.ctx, q.set, id)
		if err != nil {
			q.fail(http.StatusBadGateway, "The speakers cannot be searched for: "+err.Error())
			return sonos.Group{}, nil, nil, false
		}
		if !ok {
			q.fail(http.StatusNotFound, "That speaker is not on the network any more.")
			return sonos.Group{}, nil, nil, false
		}
		joining = append(joining, g)
	}
	return group, joining, nil, true
}
