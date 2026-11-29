package sonos

import (
	"strings"
	"testing"
)

func TestStreamURI(t *testing.T) {
	for in, want := range map[string]string{
		"http://stream.example/live.mp3":  "x-rincon-mp3radio://stream.example/live.mp3",
		"https://stream.example/live.aac": "x-rincon-mp3radio://https://stream.example/live.aac",
		"http://s.example:8000/a?b=c&d=e": "x-rincon-mp3radio://s.example:8000/a?b=c&d=e",
	} {
		if got := StreamURI(in); got != want || !IsStream(got) {
			t.Errorf("StreamURI(%q) = %q, want %q", in, got, want)
		}
	}
	if IsStream("http://192.168.0.10:9080/music/a.mp3?go-fs-play=1") {
		t.Error("a file is taken for a stream")
	}
}

func TestStreamDIDLNamesTheStation(t *testing.T) {
	meta := streamDIDL("x-rincon-mp3radio://s.example/a", "WDR 2 & mehr")
	if titleOf(meta) != "WDR 2 & mehr" || !strings.Contains(meta, "audioBroadcast") {
		t.Errorf("the description %s", meta)
	}
}

func TestStreamOf(t *testing.T) {
	meta := `<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:r="urn:schemas-rinconnetworks-com:metadata-1-0/" ` +
		`xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"><item><dc:title>stream</dc:title>` +
		`<r:streamContent>Adele - Water Under The Bridge</r:streamContent></item></DIDL-Lite>`
	if got := streamOf(meta); got != "Adele - Water Under The Bridge" {
		t.Errorf("streamOf = %q", got)
	}
	if got := streamOf(strings.Replace(meta, "Adele - Water Under The Bridge", "ZPSTR_CONNECTING", 1)); got != "" {
		t.Errorf("a marker is taken for what plays: %q", got)
	}
}
