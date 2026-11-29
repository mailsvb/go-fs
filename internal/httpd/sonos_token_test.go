package httpd

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mailsvb/go-fs/internal/config"
)

// sonosToken is a token that may read /music and have the speakers play
// there, as Home Assistant's is, tuned by tune.
func sonosToken(t *testing.T, tune func(*config.Token)) (config.Token, string) {
	t.Helper()
	plain, hash, err := config.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	token := config.Token{Name: "ha", Hash: hash, Paths: []string{"^/music(/.*)?$"},
		AllowUserFileRetrieve: new(true), AllowSonos: new(true)}
	if tune != nil {
		tune(&token)
	}
	return token, plain
}

// tokenAsk sends a request of a program with a bearer token, which carries
// no cookie, no Origin and no Sec-Fetch-Site, as Home Assistant's does.
func tokenAsk(t *testing.T, server *testServer, token, method, path string, body any) (*http.Response, string) {
	t.Helper()
	return sonosAsk(t, server, nil, method, path, body, http.Header{"Authorization": {"Bearer " + token}})
}

func TestSonosTokenNeedsAllowSonosAndThePath(t *testing.T) {
	sp := newSpeaker(t)
	allowed, plain := sonosToken(t, nil)
	without, withoutPlain := sonosToken(t, func(tk *config.Token) { tk.Name, tk.AllowSonos = "plain", nil })
	elsewhere, elsewherePlain := sonosToken(t, func(tk *config.Token) { tk.Name, tk.Paths = "elsewhere", []string{"^/other/.*"} })
	unread, unreadPlain := sonosToken(t, func(tk *config.Token) { tk.Name, tk.AllowUserFileRetrieve = "unread", nil })
	server := sonosServer(t, sp, func(cfg *httpConfig) {
		cfg.Tokens = []config.Token{allowed, without, elsewhere, unread}
	})
	server.write(t, "music/song.mp3", "song")
	play := sonosRequest{Rooms: []string{"Kitchen"}}

	for name, token := range map[string]string{"without allowSonos": withoutPlain,
		"outside its paths": elsewherePlain, "without allowUserFileRetrieve": unreadPlain} {
		if res, body := tokenAsk(t, server, token, http.MethodPost, "/music/song.mp3?go-fs=sonos&sonos=play", play); res.StatusCode != http.StatusForbidden {
			t.Errorf("a token %s: %d %s", name, res.StatusCode, body)
		}
	}
	if calls, _ := sp.taken(); len(commands(calls)) != 0 {
		t.Errorf("a refused token had the speaker called %v", calls)
	}
	if res, body := tokenAsk(t, server, plain, http.MethodPost, "/music/song.mp3?go-fs=sonos&sonos=play", play); res.StatusCode != http.StatusOK {
		t.Fatalf("the token that sets allowSonos: %d %s", res.StatusCode, body)
	}
	if !sp.plays("song.mp3") {
		t.Error("the speaker does not play the file")
	}
	if record := server.logs.find("http sonos play"); record == nil || record["user"] != "token:ha" {
		t.Errorf("the play is logged as %v", record)
	}
}

// TestSonosTokenPlaysAFolder plays a folder as Home Assistant does: the
// audio files in it, by name, past the first, which the session plays on
// for the token as it does for an account.
func TestSonosTokenPlaysAFolder(t *testing.T) {
	sp := newSpeaker(t)
	token, plain := sonosToken(t, nil)
	server := sonosServer(t, sp, func(cfg *httpConfig) { cfg.Tokens = []config.Token{token} })
	for _, name := range []string{"b.mp3", "A.mp3", "c.flac", "notes.txt", "._A.mp3", "sub/d.mp3"} {
		server.write(t, "music/"+name, name)
	}
	volume := 12
	res, body := tokenAsk(t, server, plain, http.MethodPost, "/music/?go-fs=sonos&sonos=play",
		sonosRequest{Rooms: []string{"kitchen"}, Volume: &volume})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("play answered %d: %s", res.StatusCode, body)
	}
	var answer struct {
		Session sonosSessionView `json:"session"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatal(err)
	}
	view := answer.Session
	if view.Files != 3 || view.Index != 0 || view.Name != "A.mp3" || view.Folder != "/music/" {
		t.Fatalf("session %+v", view)
	}
	if !sp.plays("A.mp3") {
		t.Fatal("the speaker does not play the first file")
	}
	if calls, _ := sp.taken(); count(calls, "SetGroupVolume") != 1 {
		t.Errorf("the volume was not set: %v", calls)
	}

	ask := func() sonosSessionView {
		res, body := tokenAsk(t, server, plain, http.MethodGet, "/music/?go-fs=sonos&sonos=session&id="+view.ID, nil)
		var v sonosSessionView
		if res.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &v) != nil {
			t.Fatalf("session answered %d: %s", res.StatusCode, body)
		}
		return v
	}
	sp.playing("PLAYING", "0:02:59", "0:03:00")
	eventually(t, "the session to see the end near", func() bool { return ask().Position == 179 })
	sp.playing("STOPPED", "0:00:00", "0:03:00")
	eventually(t, "the next file", func() bool { return sp.plays("b.mp3") })

	// from an index, and a folder with nothing to play
	index := 2
	if res, body := tokenAsk(t, server, plain, http.MethodPost, "/music/?go-fs=sonos&sonos=play",
		sonosRequest{Rooms: []string{"Kitchen"}, Index: &index}); res.StatusCode != http.StatusOK || !sp.plays("c.flac") {
		t.Errorf("play from index 2: %d %s", res.StatusCode, body)
	}
	index = 3
	if res, body := tokenAsk(t, server, plain, http.MethodPost, "/music/?go-fs=sonos&sonos=play",
		sonosRequest{Rooms: []string{"Kitchen"}, Index: &index}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("play from an index past the end: %d %s", res.StatusCode, body)
	}
	server.write(t, "music/empty/readme.txt", "nothing")
	if res, body := tokenAsk(t, server, plain, http.MethodPost, "/music/empty/?go-fs=sonos&sonos=play",
		sonosRequest{Rooms: []string{"Kitchen"}}); res.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("a folder of no audio: %d %s", res.StatusCode, body)
	}
}

// TestSonosRoomsChooseTheSpeakers names the speakers by their rooms: those
// play, and no other, whatever they were grouped with.
func TestSonosRoomsChooseTheSpeakers(t *testing.T) {
	server, j, rooms := threeRooms(t)
	server.write(t, "music/song.mp3", "song")
	session := login(t, server, "/music/", "john", "doe")
	file := "/music/song.mp3"
	play := func(rooms ...string) (int, string) {
		res, body := sonosAsk(t, server, session, http.MethodPost, file+"?go-fs=sonos&sonos=play",
			sonosRequest{Rooms: rooms}, nil)
		return res.StatusCode, body
	}

	if status, body := play("office", "PORCH", "Office"); status != http.StatusOK ||
		!strings.Contains(body, `"rooms":["Office","Porch"]`) {
		t.Fatalf("play on two rooms answered %d: %s", status, body)
	}
	if _, uri := rooms[2].taken(); uri != "x-rincon:RINCON_B01400" {
		t.Errorf("Porch was told %s", uri)
	}
	if calls, _ := rooms[0].taken(); len(commands(calls)) != 0 {
		t.Errorf("Kitchen, not named, was called %v", calls)
	}

	// Office alone: Porch, which plays along with it, leaves
	if status, body := play("Office"); status != http.StatusOK || !strings.Contains(body, `"rooms":["Office"]`) {
		t.Fatalf("play on Office answered %d: %s", status, body)
	}
	if got := count(j.all(), "Porch:BecomeCoordinatorOfStandaloneGroup"); got != 1 {
		t.Errorf("Porch left its group %d times", got)
	}

	if status, body := play("Office", "Cellar"); status != http.StatusNotFound || !strings.Contains(body, `"Cellar"`) {
		t.Errorf("an unknown room answered %d: %s", status, body)
	}
	if status, body := play(); status != http.StatusBadRequest && status != http.StatusNotFound {
		t.Errorf("no room answered %d: %s", status, body)
	}

	// the other calls take the group of the first room
	res, body := sonosAsk(t, server, session, http.MethodGet, file+"?go-fs=sonos&sonos=state&room=office", nil, nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(body, `"file":true`) {
		t.Errorf("state of a room answered %d: %s", res.StatusCode, body)
	}
	if res, body := sonosAsk(t, server, session, http.MethodPost, file+"?go-fs=sonos&sonos=pause",
		sonosRequest{Rooms: []string{"Office"}}, nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("pause of a room answered %d: %s", res.StatusCode, body)
	}
}
