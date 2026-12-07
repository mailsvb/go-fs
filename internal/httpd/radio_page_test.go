package httpd

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mailsvb/go-fs/internal/audio/audiotest"
	"github.com/mailsvb/go-fs/internal/config"
)

// radioServer is a server with a radio repository at /radio, which john/doe
// may change and reader/secret only read, holding a station with a logo.
func radioServer(t *testing.T, tune func(*httpConfig)) *testServer {
	t.Helper()
	server := newServer(t, func(cfg *httpConfig) {
		cfg.Users = []config.User{fullUser("john", "doe"), readOnlyUser("reader", "secret")}
		cfg.MediaSources = []config.MediaSource{{Name: "radio", Type: config.RepositoryTypeRadio, Title: "Sender",
			Folder: "/radio", HomeAssistant: true}}
		if tune != nil {
			tune(cfg)
		}
	})
	server.write(t, "radio/1LIVE.m3u", "#EXTM3U\n#EXTINF:-1,1LIVE\nhttps://stream.example/1live.mp3\n")
	server.write(t, "radio/1live.png", string(audiotest.PNG))
	return server
}

func radioPost(t *testing.T, server *testServer, action string, session *http.Cookie, payload any) (*http.Response, string) {
	t.Helper()
	body, _ := json.Marshal(payload)
	return trashPost(t, server, "/?go-fs="+action, session, string(body), "")
}

func radioStateOf(t *testing.T, body string) radioStateJSON {
	t.Helper()
	var state radioStateJSON
	if err := json.Unmarshal([]byte(body), &state); err != nil {
		t.Fatalf("the state is not JSON: %v\n%s", err, body)
	}
	return state
}

func TestTheRadioPageListsTheStations(t *testing.T) {
	server := radioServer(t, nil)
	res := browserGet(t, server, "/?go-fs=radio")
	if location := res.Header.Get("Location"); res.StatusCode != http.StatusSeeOther ||
		!strings.Contains(location, "go-fs-then=radio") {
		t.Errorf("an anonymous browser = %d to %q, want the login that returns here", res.StatusCode, location)
	}
	if res, _ := get(t, server, "/?go-fs=radio-state"); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("an anonymous fetch = %d", res.StatusCode)
	}

	reader := login(t, server, "/", "reader", "secret")
	if _, listing := getWith(t, server, "/", reader); !strings.Contains(listing, "go-fs=radio") {
		t.Error("the menu does not offer the Radio page")
	}
	res = withSession(t, server, http.MethodGet, "/?go-fs=radio", reader)
	page := bodyOf(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(page, `"name":"1LIVE"`) || !strings.Contains(page, `"logo":true`) {
		t.Fatalf("the page = %d:\n%s", res.StatusCode, page)
	}
	// Add station is a tool of the header, as Fetch is in the listing, and a
	// station's actions are behind one button, as a file's are
	for _, want := range []string{`<div class="tools">`, `id="add-station"`, `id="labels"`,
		`<div id="menu" class="menu" role="menu" hidden>`, `data-do="copy"`, `data-do="edit"`, `data-do="remove"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	if tools := page[strings.Index(page, `<div class="tools">`):]; strings.Index(tools, `id="add-station"`) > strings.Index(tools, "</header>") {
		t.Error("Add station is not in the header")
	}
	state := radioStateOf(t, bodyOf(t, withSession(t, server, http.MethodGet, "/?go-fs=radio-state", reader)))
	if len(state.Sources) != 1 || state.Sources[0].Add || state.Sources[0].Edit || state.Sources[0].Remove ||
		!state.Sources[0].HomeAssistant || len(state.Sources[0].Stations) != 1 {
		t.Fatalf("the state for an account that only reads %+v", state)
	}
	res = withSession(t, server, http.MethodGet, "/?go-fs=radio-logo&source=radio&id=1LIVE.m3u", reader)
	if logo := bodyOf(t, res); res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/png" ||
		logo != string(audiotest.PNG) {
		t.Errorf("the logo = %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if res, _ := radioPost(t, server, "radio-save", reader, map[string]string{"source": "radio", "name": "x",
		"url": "http://s.example/"}); res.StatusCode != http.StatusForbidden {
		t.Errorf("an account that only reads added a station: %d", res.StatusCode)
	}
	if res, _ := radioPost(t, server, "radio-delete", reader, map[string]string{"source": "radio",
		"id": "1LIVE.m3u"}); res.StatusCode != http.StatusForbidden {
		t.Errorf("an account that only reads removed a station: %d", res.StatusCode)
	}
}

func TestTheRadioPageChangesTheStations(t *testing.T) {
	server := radioServer(t, nil)
	john := login(t, server, "/", "john", "doe")

	res, body := radioPost(t, server, "radio-save", john, map[string]string{"source": "radio", "name": "WDR 2",
		"url": "https://stream.example/wdr2.mp3", "logo": base64.StdEncoding.EncodeToString(audiotest.PNG)})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("add = %d %s", res.StatusCode, body)
	}
	state := radioStateOf(t, body)
	if got := state.Sources[0].Stations; len(got) != 2 || got[1].Name != "WDR 2" || !got[1].Logo {
		t.Fatalf("after the add %+v", got)
	}
	if _, err := os.Stat(filepath.Join(server.base, "radio", "WDR 2.png")); err != nil {
		t.Errorf("the logo was not written: %v", err)
	}

	res, body = radioPost(t, server, "radio-save", john, map[string]any{"source": "radio", "id": "WDR 2.m3u",
		"name": "WDR 2 Rheinland", "url": "https://stream.example/wdr2-rheinland.mp3", "dropLogo": true})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("edit = %d %s", res.StatusCode, body)
	}
	if got := radioStateOf(t, body).Sources[0].Stations; got[1].ID != "WDR 2 Rheinland.m3u" || got[1].Logo {
		t.Fatalf("after the edit %+v", got)
	}

	for name, asked := range map[string]map[string]string{
		"a name that is taken": {"source": "radio", "name": "1live", "url": "http://s.example/"},
		"no address":           {"source": "radio", "name": "x", "url": ""},
		"a logo that is none":  {"source": "radio", "name": "x", "url": "http://s.example/", "logo": base64.StdEncoding.EncodeToString([]byte("<svg/>"))},
		"another repository":   {"source": "other", "name": "x", "url": "http://s.example/"},
		"a file outside":       {"source": "radio", "id": "../x.m3u", "name": "x", "url": "http://s.example/"},
	} {
		if res, _ := radioPost(t, server, "radio-save", john, asked); res.StatusCode < 400 {
			t.Errorf("%s was saved: %d", name, res.StatusCode)
		}
	}

	res, body = radioPost(t, server, "radio-delete", john, map[string]string{"source": "radio", "id": "1LIVE.m3u"})
	if res.StatusCode != http.StatusOK || len(radioStateOf(t, body).Sources[0].Stations) != 1 {
		t.Fatalf("delete = %d %s", res.StatusCode, body)
	}
	for _, gone := range []string{"1LIVE.m3u", "1live.png"} {
		if _, err := os.Stat(filepath.Join(server.base, "radio", gone)); !os.IsNotExist(err) {
			t.Errorf("%s is still there", gone)
		}
	}

	// a post from another origin changes nothing
	if res, _ := trashPost(t, server, "/?go-fs=radio-delete", john, `{"source":"radio","id":"WDR 2 Rheinland.m3u"}`,
		"https://evil.example"); res.StatusCode != http.StatusForbidden {
		t.Errorf("a post from another origin = %d", res.StatusCode)
	}
}

func TestTheRadioPageIsNotThereWithoutARadioRepository(t *testing.T) {
	server := newServer(t, nil)
	john := login(t, server, "/", "john", "doe")
	if res := withSession(t, server, http.MethodGet, "/?go-fs=radio", john); res.StatusCode != http.StatusNotFound {
		t.Errorf("the page without a radio repository = %d", res.StatusCode)
	}
	if _, listing := getWith(t, server, "/", john); strings.Contains(listing, "go-fs=radio") {
		t.Error("the menu offers the Radio page without a radio repository")
	}
}
