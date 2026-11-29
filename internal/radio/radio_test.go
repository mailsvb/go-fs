package radio

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		name, file, content string
		want                Station
		err                 error
	}{
		{name: "m3u", file: "1LIVE DIGGI.m3u",
			content: "#EXTM3U\n#EXTINF:-1,1LIVE diggi\nhttps://wdr-1live-diggi.icecastssl.wdr.de/wdr/1live/diggi/mp3/128/stream.mp3\n",
			want: Station{Name: "1LIVE DIGGI", URL: "https://wdr-1live-diggi.icecastssl.wdr.de/wdr/1live/diggi/mp3/128/stream.mp3", Ext: ".mp3",
				Title: "1LIVE diggi"}},
		{name: "m3u without EXTINF, AAC", file: "bigFM.m3u", content: "\xef\xbb\xbfhttp://stream.example/nrw.aac\r\n",
			want: Station{Name: "bigFM", URL: "http://stream.example/nrw.aac", Ext: ".aac"}},
		{name: "a stream that says nothing of its kind", file: "x.m3u8", content: "http://stream.example/live\n",
			want: Station{Name: "x", URL: "http://stream.example/live", Ext: ".mp3"}},
		{name: "pls", file: "Gay FM.pls",
			content: "[playlist]\nNumberOfEntries=2\nFile1=http://stream.example/gay.ogg\nTitle1=Gay FM\nFile2=http://other.example/\n",
			want:    Station{Name: "Gay FM", URL: "http://stream.example/gay.ogg", Ext: ".ogg", Title: "Gay FM"}},
		{name: "pls in Latin-1", file: ".pls", content: "[playlist]\nfile1=http://s.example/a\ntitle1=K\xfcche\n",
			want: Station{Name: "Küche", URL: "http://s.example/a", Ext: ".mp3", Title: "Küche"}},
		{name: "strm", file: "Trance.strm", content: "https://s.example/trance.opus\n",
			want: Station{Name: "Trance", URL: "https://s.example/trance.opus", Ext: ".opus"}},
		{name: "HLS", file: "hls.m3u8", content: "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:10\nseg1.ts\n", err: ErrNotStation},
		{name: "local files", file: "album.m3u", content: "#EXTM3U\n01 One.mp3\n02 Two.mp3\n", err: ErrNotStation},
		{name: "no stream", file: "empty.pls", content: "[playlist]\n", err: ErrNotStation},
		{name: "another scheme", file: "f.strm", content: "file:///etc/passwd\n", err: ErrNotStation},
		{name: "no host", file: "h.m3u", content: "http:///x.mp3\n", err: ErrNotStation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.file, strings.NewReader(tc.content))
			if tc.err != nil {
				if !errors.Is(err, tc.err) {
					t.Fatalf("err %v, want %v", err, tc.err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestReadRefusesALargeFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "big.m3u")
	if err := os.WriteFile(file, []byte(strings.Repeat("#\n", MaxSize)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(file); err == nil || errors.Is(err, ErrNotStation) {
		t.Errorf("a large file: %v", err)
	}
}

func TestIsStationFile(t *testing.T) {
	for name, want := range map[string]bool{"a.M3U": true, "a.pls": true, "a.strm": true, "a.m3u8": true, "a.mp3": false, "m3u": false} {
		if got := IsStationFile(name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
