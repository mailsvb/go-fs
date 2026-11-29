package httpd

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb/go-fs/internal/audio/audiotest"
	"github.com/mailsvb/go-fs/internal/config"
	"github.com/mailsvb/go-fs/internal/jellyfin"
	"github.com/mailsvb/go-fs/internal/radio"
)

const diggi = "https://wdr-1live-diggi.icecastssl.wdr.de/wdr/1live/diggi/mp3/128/stream.mp3"

// publishRadio publishes the radio library of /music, of kind, as a
// repository that sets radio does: two stations in Radio, one with a logo.
func publishRadio(t *testing.T, server *testServer, kind string) *jellyfin.Library {
	t.Helper()
	files := map[string]string{
		"Radio/1LIVE DIGGI.m3u": "#EXTM3U\n#EXTINF:-1,1LIVE diggi\n" + diggi + "\n",
		"Radio/bigFM.pls":       "[playlist]\nFile1=https://stream.bigfm.de/nrw/aac-128/stream.aac\n",
	}
	var sources []jellyfin.Source
	var hrefs []string
	for href, content := range files {
		path := server.write(t, "music/"+href, content)
		station, err := radio.Read(path)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, jellyfin.Source{Href: href, Size: int64(len(content)), ModTime: time.Now(),
			Station: &station})
		hrefs = append(hrefs, href)
	}
	server.write(t, "music/Radio/1live diggi.PNG", string(audiotest.PNG))
	onDisk := filepath.Join(server.base, "music")
	library := jellyfin.BuildRadio("music/radio", "Radio", "/music", onDisk, sources,
		jellyfin.Covers(onDisk, jellyfin.Folders(hrefs)), jellyfin.Logos(onDisk, hrefs), time.Now())
	jellyfin.Publish(kind, library)
	t.Cleanup(func() { jellyfin.Retire(kind, "music/radio") })
	return library
}

// TestJellyfinRadioAsHomeAssistantBrowsesIt browses the stations as Home
// Assistant does, which finds a library with no artists by its albums, and
// plays one as the speaker it hands the URL to does.
func TestJellyfinRadioAsHomeAssistantBrowsesIt(t *testing.T) {
	server, _ := newJellyfinServer(t, nil)
	publishRadio(t, server, config.RepositoryTypeJellyfin)
	token := jfToken(t, server, "john", "doe")

	folders := jfList(t, server, "/Library/MediaFolders", token)
	if names := folders.names(); len(names) != 2 || names[1] != "Radio" {
		t.Fatalf("the libraries %q", names)
	}
	radioLib := folders.Items[1].Id
	if artists := jfList(t, server, "/Artists/AlbumArtists?ParentId="+radioLib, token); len(artists.Items) != 0 {
		t.Errorf("the radio has artists %q", artists.names())
	}
	albums := jfList(t, server, "/Users/x/Items?ParentId="+radioLib+"&IncludeItemTypes=MusicAlbum&Recursive=true", token)
	if names := albums.names(); len(names) != 1 || names[0] != "Radio" {
		t.Fatalf("the albums of the radio %q", names)
	}
	stations := jfList(t, server, "/Users/x/Items?ParentId="+albums.Items[0].Id+"&IncludeItemTypes=Audio&Recursive=true&SortBy=SortName", token)
	if names := stations.names(); len(names) != 2 || names[0] != "1LIVE DIGGI" || names[1] != "bigFM" {
		t.Fatalf("the stations %q", names)
	}
	one, big := stations.Items[0], stations.Items[1]
	if s := one.MediaSources; len(s) != 1 || s[0].Path != "1LIVE DIGGI.mp3" || !s[0].IsInfiniteStream || s[0].Protocol != "Http" {
		t.Errorf("the media source of a station %+v", s)
	}
	if s := big.MediaSources; len(s) != 1 || s[0].Path != "bigFM.aac" || s[0].Container != "aac" {
		t.Errorf("the media source of an AAC station %+v", s)
	}
	if one.ImageTags["Primary"] == "" || big.ImageTags["Primary"] != "" {
		t.Errorf("the logos %v %v", one.ImageTags, big.ImageTags)
	}
	res, body := get(t, server, "/Items/"+one.Id+"/Images/Primary")
	if res.StatusCode != http.StatusOK || body != string(audiotest.PNG) {
		t.Errorf("the logo answered %d, %d bytes", res.StatusCode, len(body))
	}

	// the speaker is sent to the stream, which go-fs does not fetch
	req, _ := http.NewRequest(http.MethodGet, server.url("/Audio/"+one.Id+"/universal?UserId=u&DeviceId=ha&api_key="+token), nil)
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != diggi || res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("the stream answered %d to %q", res.StatusCode, res.Header.Get("Location"))
	}
	// a Sonos speaker refuses a redirect of type text/html, as http.Redirect
	// gives one, with UPnP error 714
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req, _ := http.NewRequest(method, server.url("/Audio/"+one.Id+"/universal?api_key="+token), nil)
		res, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if typ := res.Header.Get("Content-Type"); typ != "" || len(body) != 0 {
			t.Errorf("%s: the redirect has type %q and %d bytes of body", method, typ, len(body))
		}
	}
	if record := server.logs.find("http radio station"); record == nil || record["station"] != "1LIVE DIGGI" {
		t.Errorf("the station is logged as %v", record)
	}
	if res := jf(t, server, http.MethodGet, "/Audio/"+one.Id+"/main.m3u8", token, nil); res.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("a station as HLS: %d", res.StatusCode)
	}

	// the stations are not tracks of every library
	all := jfList(t, server, "/Users/x/Items?IncludeItemTypes=Audio&Recursive=true", token)
	for _, name := range all.names() {
		if name == "1LIVE DIGGI" || name == "bigFM" {
			t.Errorf("the tracks of every library hold the station %s", name)
		}
	}

	// anna reads the band only, not the radio
	annas := jfList(t, server, "/Library/MediaFolders", jfToken(t, server, "anna", "secret"))
	if names := annas.names(); len(names) != 1 || names[0] == "Radio" {
		t.Errorf("anna sees the libraries %q", names)
	}
}

func TestSubsonicListsTheRadioStations(t *testing.T) {
	server, _ := newSubsonicServer(t, nil)
	publishRadio(t, server, config.RepositoryTypeSubsonic)

	r := subOK(t, server, "getInternetRadioStations", subParams())
	if r.InternetRadioStations == nil || len(r.InternetRadioStations.Station) != 2 {
		t.Fatalf("the stations %+v", r.InternetRadioStations)
	}
	var found bool
	for _, s := range r.InternetRadioStations.Station {
		found = found || s.Name == "1LIVE DIGGI" && s.StreamURL == diggi && s.ID != ""
	}
	if !found {
		t.Errorf("the stations %+v", r.InternetRadioStations.Station)
	}
	// and they are no songs of the library
	songs := subOK(t, server, "search3", subParams("query", "1LIVE"))
	if songs.SearchResult3 != nil && len(songs.SearchResult3.Song) != 0 {
		t.Errorf("a search finds the station as a song: %+v", songs.SearchResult3.Song)
	}
	xml := subGet(t, server, "getInternetRadioStations", subParams("f", ""))
	if body := bodyOf(t, xml); !strings.Contains(body, `<internetRadioStation id="`) || !strings.Contains(body, `streamUrl="`+diggi+`"`) {
		t.Errorf("the XML answer %s", body)
	}
}
