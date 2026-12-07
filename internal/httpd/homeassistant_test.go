package httpd

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb/go-fs/internal/audio"
	"github.com/mailsvb/go-fs/internal/audio/audiotest"
	"github.com/mailsvb/go-fs/internal/config"
	"github.com/mailsvb/go-fs/internal/jellyfin"
	"github.com/mailsvb/go-fs/internal/sonos"
)

// haServer is a server with Sonos, a speaker, a radio repository at /radio
// and a jellyfin library at /music that Home Assistant may browse, a
// subsonic one at /hidden it may not, and the token Home Assistant calls
// with, besides one that does not set allowHomeAssistant.
func haServer(t *testing.T, tune func(*httpConfig)) (*testServer, *speaker, string, string) {
	t.Helper()
	sp := newSpeaker(t)
	ha, haPlain := sonosToken(t, func(tk *config.Token) {
		tk.Paths, tk.AllowUserFileRetrieve, tk.AllowSonos, tk.AllowHomeAssistant = nil, nil, nil, new(true)
	})
	other, otherPlain := sonosToken(t, func(tk *config.Token) { tk.Name = "other" })
	server := sonosServer(t, sp, func(cfg *httpConfig) {
		cfg.Tokens = []config.Token{ha, other}
		cfg.MediaSources = []config.MediaSource{
			{Name: "radio", Type: config.RepositoryTypeRadio, Title: "Sender", Folder: "/radio", HomeAssistant: true},
			{Name: "music", Type: config.RepositoryTypeJellyfin, Title: "Music", Folder: "/music", HomeAssistant: true},
			{Name: "hidden", Type: config.RepositoryTypeSubsonic, Title: "Hidden", Folder: "/hidden"},
		}
		if tune != nil {
			tune(cfg)
		}
	})
	server.write(t, "radio/1LIVE.m3u", "#EXTM3U\n#EXTINF:-1,1LIVE\nhttp://stream.example/1live.mp3\n")
	server.write(t, "radio/1live.png", string(audiotest.PNG))
	sources := []jellyfin.Source{}
	for i, name := range []string{"01 One.mp3", "02 Two.mp3", "03 Three.wma"} {
		href := "Band/First/" + name
		server.write(t, "music/"+href, "track")
		// the first two are tagged with a genre, the third with none
		genre := ""
		if i < 2 {
			genre = "Rock"
		}
		sources = append(sources, jellyfin.Source{Href: href, Size: 5, ModTime: time.Now(), Track: audio.Track{
			Title: strings.TrimSuffix(name[3:], filepath.Ext(name)), Artist: "Band", Album: "First", Number: i + 1,
			Genre: genre}})
	}
	server.write(t, "music/Band/First/cover.png", string(audiotest.PNG))
	onDisk := filepath.Join(server.base, "music")
	jellyfin.Publish(config.RepositoryTypeJellyfin, jellyfin.Build("music", "Music", "/music", onDisk, sources,
		jellyfin.Covers(onDisk, jellyfin.Folders([]string{"Band/First/01 One.mp3"})), time.Now()))
	t.Cleanup(func() { jellyfin.Retire(config.RepositoryTypeJellyfin, "music") })
	return server, sp, haPlain, otherPlain
}

// haAsk calls the API as the card does, from the origin of Home Assistant.
func haAsk(t *testing.T, server *testServer, token, method, op string, body any) (*http.Response, string) {
	t.Helper()
	header := http.Header{"Origin": {"https://ha.example"}}
	if token != "" {
		header.Set("Authorization", "Bearer "+token)
	}
	return sonosAsk(t, server, nil, method, haAPI+op, body, header)
}

func haDecode[T any](t *testing.T, text string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, text)
	}
	return v
}

func TestHomeAssistantCardIsServedToAnyone(t *testing.T) {
	server, _, _, _ := haServer(t, nil)
	res, body := get(t, server, haCard)
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/javascript") ||
		res.Header.Get("Access-Control-Allow-Origin") != "*" || !strings.Contains(body, "customElements.define") {
		t.Fatalf("the card = %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
}

func TestHomeAssistantAPINeedsATokenThatSetsAllowHomeAssistant(t *testing.T) {
	server, sp, plain, other := haServer(t, nil)
	if res, _ := haAsk(t, server, "", http.MethodGet, "info", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a token = %d", res.StatusCode)
	}
	if res, _ := haAsk(t, server, "gofs_wrong", http.MethodGet, "info", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("a wrong token = %d", res.StatusCode)
	}
	if res, _ := haAsk(t, server, other, http.MethodPost, "play", haBody{Rooms: []string{"Kitchen"}, Source: "radio",
		Station: "1LIVE.m3u"}); res.StatusCode != http.StatusForbidden {
		t.Errorf("a token without allowHomeAssistant = %d", res.StatusCode)
	}
	if calls, _ := sp.taken(); len(commands(calls)) != 0 {
		t.Errorf("a refused token had the speaker called %v", calls)
	}

	// the preflight of the browser needs no token
	req, _ := http.NewRequest(http.MethodOptions, server.url(haAPI+"play"), nil)
	req.Header.Set("Origin", "https://ha.example")
	req.Header.Set("Access-Control-Request-Headers", "authorization, content-type")
	res := do(t, req)
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent || res.Header.Get("Access-Control-Allow-Origin") != "*" ||
		!strings.Contains(res.Header.Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Errorf("the preflight = %d %v", res.StatusCode, res.Header)
	}

	res, body := haAsk(t, server, plain, http.MethodGet, "info", nil)
	info := haDecode[struct {
		Sources []haSourceJSON `json:"sources"`
		Sonos   bool           `json:"sonos"`
	}](t, body)
	if res.StatusCode != http.StatusOK || len(info.Sources) != 2 || info.Sources[0].ID != "radio" ||
		info.Sources[1].ID != "music" || !info.Sonos {
		t.Fatalf("info = %d %s", res.StatusCode, body)
	}
	if res, _ := haAsk(t, server, plain, http.MethodGet, "artists?source=hidden", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("a repository that does not set homeAssistant = %d", res.StatusCode)
	}
}

func TestHomeAssistantAPIKeepsToTheOriginsListed(t *testing.T) {
	server, _, plain, _ := haServer(t, func(cfg *httpConfig) {
		cfg.HomeAssistantOrigins = []string{"https://HA.example/"}
	})
	if res, _ := haAsk(t, server, plain, http.MethodGet, "info", nil); res.StatusCode != http.StatusOK ||
		res.Header.Get("Access-Control-Allow-Origin") != "https://ha.example" {
		t.Errorf("the origin listed = %d %q", res.StatusCode, res.Header.Get("Access-Control-Allow-Origin"))
	}
	res, _ := sonosAsk(t, server, nil, http.MethodGet, haAPI+"info", nil,
		http.Header{"Origin": {"https://evil.example"}, "Authorization": {"Bearer " + plain}})
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("another origin = %d", res.StatusCode)
	}
}

func TestHomeAssistantBrowsesTheRepositories(t *testing.T) {
	server, _, plain, _ := haServer(t, nil)
	_, body := haAsk(t, server, plain, http.MethodGet, "stations?source=radio", nil)
	stations := haDecode[struct{ Stations []radioStationJSON }](t, body).Stations
	if len(stations) != 1 || stations[0].Name != "1LIVE" || !stations[0].Logo {
		t.Fatalf("stations %s", body)
	}
	res, logo := haAsk(t, server, plain, http.MethodGet, "logo?source=radio&id=1LIVE.m3u", nil)
	if res.StatusCode != http.StatusOK || logo != string(audiotest.PNG) {
		t.Errorf("the logo = %d", res.StatusCode)
	}

	_, body = haAsk(t, server, plain, http.MethodGet, "artists?source=music", nil)
	artists := haDecode[struct{ Artists []haArtistJSON }](t, body).Artists
	if len(artists) != 1 || artists[0].Name != "Band" || artists[0].Albums != 1 {
		t.Fatalf("artists %s", body)
	}
	_, body = haAsk(t, server, plain, http.MethodGet, "albums?source=music&artist="+artists[0].ID, nil)
	albums := haDecode[struct{ Albums []haAlbumJSON }](t, body).Albums
	if len(albums) != 1 || albums[0].Name != "First" || albums[0].Tracks != 3 {
		t.Fatalf("albums %s", body)
	}
	_, body = haAsk(t, server, plain, http.MethodGet, "tracks?source=music&album="+albums[0].ID, nil)
	tracks := haDecode[struct{ Tracks []haTrackJSON }](t, body).Tracks
	if len(tracks) != 3 || tracks[0].Name != "One" || !tracks[0].Playable || tracks[2].Playable {
		t.Fatalf("tracks %s", body)
	}
	// without an album or an artist, every track of the library, by title
	_, body = haAsk(t, server, plain, http.MethodGet, "tracks?source=music", nil)
	all := haDecode[struct{ Tracks []haTrackJSON }](t, body).Tracks
	if len(all) != 3 || all[0].Name != "One" || all[1].Name != "Three" || all[2].Name != "Two" || all[0].Album != "First" {
		t.Fatalf("every track %s", body)
	}
	_, body = haAsk(t, server, plain, http.MethodGet, "genres?source=music", nil)
	genres := haDecode[struct{ Genres []haGenreJSON }](t, body).Genres
	if len(genres) != 1 || genres[0].Name != "Rock" || genres[0].Tracks != 2 || genres[0].Albums != 1 || genres[0].Cover == "" {
		t.Fatalf("genres %s", body)
	}
	_, body = haAsk(t, server, plain, http.MethodGet, "tracks?source=music&genre="+genres[0].ID, nil)
	if rock := haDecode[struct{ Tracks []haTrackJSON }](t, body).Tracks; len(rock) != 2 || rock[0].Name != "One" || rock[1].Name != "Two" {
		t.Fatalf("the tracks of a genre %s", body)
	}
	if res, _ := haAsk(t, server, plain, http.MethodGet, "tracks?source=music&genre="+albums[0].ID, nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("the tracks of an album asked for as a genre = %d, want 404", res.StatusCode)
	}
	_, body = haAsk(t, server, plain, http.MethodGet, "search?q=on", nil)
	if hits := haDecode[struct {
		Stations []json.RawMessage
		Tracks   []json.RawMessage
	}](t, body); len(hits.Stations) != 0 || len(hits.Tracks) != 1 {
		t.Errorf("search %s", body)
	}
	_, body = haAsk(t, server, plain, http.MethodGet, "search?q=live", nil)
	if hits := haDecode[struct{ Stations []json.RawMessage }](t, body); len(hits.Stations) != 1 {
		t.Errorf("search for a station %s", body)
	}
}

func TestHomeAssistantPlaysAStation(t *testing.T) {
	server, sp, plain, _ := haServer(t, nil)
	res, body := haAsk(t, server, plain, http.MethodPost, "play", haBody{Rooms: []string{"kitchen"}, Source: "radio",
		Station: "1LIVE.m3u", Volume: new(12)})
	if res.StatusCode != http.StatusOK || !strings.Contains(body, `"title":"1LIVE"`) {
		t.Fatalf("play = %d %s", res.StatusCode, body)
	}
	if _, uri := sp.taken(); uri != "x-rincon-mp3radio://stream.example/1live.mp3" {
		t.Errorf("the speaker was told %q", uri)
	}
	if record := server.logs.find("http home assistant plays a station"); record == nil || record["user"] != "token:ha" {
		t.Errorf("the play is logged as %v", record)
	}
	// the card shows the logo of the station the group plays
	_, body = haAsk(t, server, plain, http.MethodGet, "speakers", nil)
	view := haDecode[struct{ Groups []haGroupJSON }](t, body)
	if art := view.Groups[0].Art; art == nil || art.Kind != "logo" || art.Source != "radio" || art.ID != "1LIVE.m3u" || art.V == 0 {
		t.Errorf("the art of the station %+v: %s", art, body)
	}
	// and still once go-fs forgot it played it, as after a restart: the
	// stream the group plays names the station
	server.sonos.mu.Lock()
	clear(server.sonos.stations)
	server.sonos.mu.Unlock()
	_, body = haAsk(t, server, plain, http.MethodGet, "speakers", nil)
	view = haDecode[struct{ Groups []haGroupJSON }](t, body)
	if art := view.Groups[0].Art; art == nil || art.Kind != "logo" || art.Source != "radio" || art.ID != "1LIVE.m3u" {
		t.Errorf("the art of the station played before %+v: %s", art, body)
	}
	for name, asked := range map[string]haBody{
		"a station that is not there":   {Rooms: []string{"Kitchen"}, Source: "radio", Station: "gone.m3u"},
		"a repository that is not open": {Rooms: []string{"Kitchen"}, Source: "hidden", Station: "1LIVE.m3u"},
		"a room that is not there":      {Rooms: []string{"Garage"}, Source: "radio", Station: "1LIVE.m3u"},
		"nothing":                       {Rooms: []string{"Kitchen"}},
	} {
		if res, _ := haAsk(t, server, plain, http.MethodPost, "play", asked); res.StatusCode < 400 {
			t.Errorf("%s was played: %d", name, res.StatusCode)
		}
	}
}

func TestHomeAssistantPlaysAnAlbumAndControlsTheSpeakers(t *testing.T) {
	server, sp, plain, _ := haServer(t, nil)
	_, body := haAsk(t, server, plain, http.MethodGet, "speakers", nil)
	view := haDecode[struct{ Groups []haGroupJSON }](t, body)
	if len(view.Groups) != 1 || view.Groups[0].Name != "Kitchen" || len(view.Groups[0].Members) != 1 {
		t.Fatalf("speakers %s", body)
	}
	group := view.Groups[0].ID

	l := haLibrary(config.MediaSource{Name: "music", Type: config.RepositoryTypeJellyfin})
	res, body := haAsk(t, server, plain, http.MethodPost, "play", haBody{Group: group, Source: "music",
		Album: l.Albums[0].ID, Index: new(1)})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("play = %d %s", res.StatusCode, body)
	}
	answer := haDecode[struct{ Session sonosSessionView }](t, body)
	// the file a speaker does not play is left out of the queue
	if answer.Session.Files != 2 || answer.Session.Index != 1 || answer.Session.Folder != "/music/" {
		t.Errorf("the session %+v", answer.Session)
	}
	_, uri := sp.taken()
	if !strings.Contains(uri, "/music/Band/First/02%20Two.mp3?go-fs-play=") {
		t.Errorf("the speaker was told %q", uri)
	}

	_, body = haAsk(t, server, plain, http.MethodGet, "speakers", nil)
	if view := haDecode[struct{ Groups []haGroupJSON }](t, body); view.Groups[0].Session == nil {
		t.Errorf("the speakers do not say go-fs plays a queue: %s", body)
	} else if art := view.Groups[0].Art; art == nil || art.Kind != "cover" || art.Source != "music" || art.ID != l.Albums[0].ID {
		t.Errorf("the art of the album %+v: %s", art, body)
	}
	if res, body := haAsk(t, server, plain, http.MethodPost, "previous", haBody{Group: group}); res.StatusCode != http.StatusNoContent {
		t.Errorf("previous = %d %s", res.StatusCode, body)
	}
	eventually(t, "the speaker to play the first track", func() bool {
		_, uri := sp.taken()
		return strings.Contains(uri, "01%20One.mp3")
	})

	for op, asked := range map[string]haBody{
		"pause":          {Group: group},
		"resume":         {Group: group},
		"volume":         {Group: group, Volume: new(20)},
		"mute":           {Group: group, Muted: new(true)},
		"seek":           {Group: group, Position: new(30)},
		"speaker-volume": {Speaker: speakerID, Volume: new(25)},
		"speaker-mute":   {Speaker: speakerID, Muted: new(false)},
		"stop":           {Group: group},
	} {
		if res, body := haAsk(t, server, plain, http.MethodPost, op, asked); res.StatusCode != http.StatusNoContent {
			t.Errorf("%s = %d %s", op, res.StatusCode, body)
		}
	}
	calls, _ := sp.taken()
	for _, call := range []string{"Pause", "SetGroupVolume", "SetGroupMute", "Seek", "SetVolume", "SetMute", "Stop"} {
		if count(calls, call) == 0 {
			t.Errorf("the speaker was not told %s: %v", call, calls)
		}
	}
	if res, _ := haAsk(t, server, plain, http.MethodPost, "next", haBody{Group: group}); res.StatusCode != http.StatusConflict {
		t.Errorf("next after the stop = %d, want 409: no queue plays", res.StatusCode)
	}
	if res, _ := haAsk(t, server, plain, http.MethodPost, "volume", haBody{Group: "RINCON_GONE"}); res.StatusCode != http.StatusNotFound {
		t.Errorf("a group that is not there = %d", res.StatusCode)
	}
}

func TestHomeAssistantSpeakersNameTheTVAndItsSound(t *testing.T) {
	server, sp, plain, _ := haServer(t, nil)
	sp.told("x-sonos-htastream:" + speakerID + ":spdif")
	sp.playing("PLAYING", "NOT_IMPLEMENTED", "NOT_IMPLEMENTED")
	sp.mu.Lock()
	sp.htAudioIn = "61"
	sp.mu.Unlock()
	_, body := haAsk(t, server, plain, http.MethodGet, "speakers", nil)
	view := haDecode[struct{ Groups []haGroupJSON }](t, body)
	if len(view.Groups) != 1 || view.Groups[0].State == nil {
		t.Fatalf("speakers %s", body)
	}
	if st := view.Groups[0].State; st.Source != sonos.SourceTV || st.Input != "Dolby Atmos (TrueHD)" || view.Groups[0].Station {
		t.Errorf("the TV is shown as %+v", st)
	}

	// what plays no TV is not asked for the sound of one
	sp.told("x-rincon-stream:" + speakerID)
	before, _ := sp.taken()
	_, body = haAsk(t, server, plain, http.MethodGet, "speakers", nil)
	if st := haDecode[struct{ Groups []haGroupJSON }](t, body).Groups[0].State; st.Source != sonos.SourceLineIn || st.Input != "" {
		t.Errorf("line-in is shown as %+v", st)
	}
	if after, _ := sp.taken(); count(after, "GetZoneInfo") != count(before, "GetZoneInfo") {
		t.Errorf("the speaker was asked for the sound of a TV it does not play: %v", after[len(before):])
	}
}

// haSession is the state of the session of the id.
func haSession(server *testServer, id string) string {
	all := &server.sonos.sessions
	all.mu.Lock()
	ss := all.byID[id]
	all.mu.Unlock()
	if ss == nil {
		return ""
	}
	return ss.view().State
}

func TestHomeAssistantSeekTakesTheQueueBackFromTheEnd(t *testing.T) {
	server, sp, plain, _ := haServer(t, nil)
	l := haLibrary(config.MediaSource{Name: "music", Type: config.RepositoryTypeJellyfin})
	res, body := haAsk(t, server, plain, http.MethodPost, "play", haBody{Rooms: []string{"Kitchen"}, Source: "music",
		Album: l.Albums[0].ID})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("play = %d %s", res.StatusCode, body)
	}
	id := haDecode[struct{ Session sonosSessionView }](t, body).Session.ID
	sp.playing("PLAYING", "0:02:58", "0:03:00")
	sp.polled(t)
	// back to the start of the file, which the session would otherwise take
	// for it having ended there
	sp.playing("PLAYING", "0:00:10", "0:03:00")
	if res, body := haAsk(t, server, plain, http.MethodPost, "seek", haBody{Rooms: []string{"Kitchen"}, Position: new(10)}); res.StatusCode != http.StatusNoContent {
		t.Fatalf("seek = %d %s", res.StatusCode, body)
	}
	sp.polled(t)
	sp.playing("STOPPED", "0:00:10", "0:03:00")
	eventually(t, "the session to stop", func() bool { return haSession(server, id) == sessionStopped })
	if _, uri := sp.taken(); !strings.Contains(uri, "01%20One.mp3") {
		t.Errorf("a stop after seeking back played on: the speaker plays %q", uri)
	}
}

func TestHomeAssistantPlaysAGenre(t *testing.T) {
	server, sp, plain, _ := haServer(t, nil)
	l := haLibrary(config.MediaSource{Name: "music", Type: config.RepositoryTypeJellyfin})
	res, body := haAsk(t, server, plain, http.MethodPost, "play", haBody{Rooms: []string{"Kitchen"}, Source: "music",
		Genre: l.Genres[0].ID})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("play = %d %s", res.StatusCode, body)
	}
	if answer := haDecode[struct{ Session sonosSessionView }](t, body); answer.Session.Files != 2 || answer.Session.Index != 0 {
		t.Errorf("the session %+v", answer.Session)
	}
	if _, uri := sp.taken(); !strings.Contains(uri, "/music/Band/First/01%20One.mp3?go-fs-play=") {
		t.Errorf("the speaker was told %q", uri)
	}
	if res, _ := haAsk(t, server, plain, http.MethodPost, "play", haBody{Rooms: []string{"Kitchen"}, Source: "music",
		Genre: l.Albums[0].ID}); res.StatusCode != http.StatusNotFound {
		t.Errorf("an album played as a genre = %d, want 404", res.StatusCode)
	}
}

func TestHomeAssistantNeedsSonosForTheSpeakers(t *testing.T) {
	server, _, plain, _ := haServer(t, func(cfg *httpConfig) { cfg.Sonos = false })
	if res, _ := haAsk(t, server, plain, http.MethodGet, "speakers", nil); res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("speakers without Sonos = %d", res.StatusCode)
	}
	if res, _ := haAsk(t, server, plain, http.MethodGet, "stations?source=radio", nil); res.StatusCode != http.StatusOK {
		t.Errorf("stations without Sonos = %d", res.StatusCode)
	}
}

// the session of Home Assistant stops when the repository no longer sets
// homeAssistant
func TestHomeAssistantMayPlay(t *testing.T) {
	server, _, _, _ := haServer(t, nil)
	set := server.settings()
	if !server.haMayPlay(set, "token:ha", "music", "/music/Band/First/01 One.mp3") {
		t.Error("the token may not play a track of the repository")
	}
	for name, args := range map[string][3]string{
		"another repository": {"token:ha", "hidden", "/hidden/x.mp3"},
		"outside its folder": {"token:ha", "music", "/musical/x.mp3"},
		"another token":      {"token:other", "music", "/music/Band/First/01 One.mp3"},
	} {
		if server.haMayPlay(set, args[0], args[1], args[2]) {
			t.Errorf("%s may be played", name)
		}
	}
}
