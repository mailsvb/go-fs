package sonos

import (
	"context"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

// Track is what a speaker is told of the file it plays, which its app shows.
type Track struct {
	Title  string
	Artist string
	Album  string
	// MIME is the type of the file, audio/mpeg and the like.
	MIME string
}

// didl is the DIDL-Lite description of a file at uri, as the metadata of
// SetAVTransportURI carries it.
func didl(uri string, t Track) string {
	var b strings.Builder
	esc := func(s string) {
		_ = xml.EscapeText(&b, []byte(s))
	}
	b.WriteString(`<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" ` +
		`xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" ` +
		`xmlns:r="urn:schemas-rinconnetworks-com:metadata-1-0/" ` +
		`xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">` +
		`<item id="-1" parentID="-1" restricted="true">`)
	b.WriteString(`<res protocolInfo="http-get:*:`)
	esc(t.MIME)
	b.WriteString(`:*">`)
	esc(uri)
	b.WriteString(`</res><dc:title>`)
	esc(t.Title)
	b.WriteString(`</dc:title>`)
	if t.Artist != "" {
		b.WriteString(`<dc:creator>`)
		esc(t.Artist)
		b.WriteString(`</dc:creator>`)
	}
	if t.Album != "" {
		b.WriteString(`<upnp:album>`)
		esc(t.Album)
		b.WriteString(`</upnp:album>`)
	}
	b.WriteString(`<upnp:class>object.item.audioItem.musicTrack</upnp:class></item></DIDL-Lite>`)
	return b.String()
}

var instance = arg{"InstanceID", "0"}

// Play has the group whose coordinator is at host play the file at uri,
// in place of whatever it played; its queue is left as it was.
func (c *Client) Play(ctx context.Context, host, uri string, t Track) error {
	if _, err := c.call(ctx, host, avTransport, "SetAVTransportURI", instance,
		arg{"CurrentURI", uri}, arg{"CurrentURIMetaData", didl(uri, t)}); err != nil {
		return err
	}
	return c.Resume(ctx, host)
}

// Join has the speaker at host leave the group it is in and play along with
// the group whose coordinator has the id coordinator. The speakers that are
// part of its room, the satellites of a home theatre or the second speaker of
// a stereo pair, come along. The grouping lasts until it is changed, here or
// in the Sonos app.
func (c *Client) Join(ctx context.Context, host, coordinator string) error {
	_, err := c.call(ctx, host, avTransport, "SetAVTransportURI", instance,
		arg{"CurrentURI", "x-rincon:" + coordinator}, arg{"CurrentURIMetaData", ""})
	return err
}

// Leave has the speaker at host leave its group and play on its own.
func (c *Client) Leave(ctx context.Context, host string) error {
	_, err := c.call(ctx, host, avTransport, "BecomeCoordinatorOfStandaloneGroup", instance)
	return err
}

// Resume plays on what the group was playing.
func (c *Client) Resume(ctx context.Context, host string) error {
	_, err := c.call(ctx, host, avTransport, "Play", instance, arg{"Speed", "1"})
	return err
}

// Pause pauses the group.
func (c *Client) Pause(ctx context.Context, host string) error {
	_, err := c.call(ctx, host, avTransport, "Pause", instance)
	return err
}

// Stop stops the group.
func (c *Client) Stop(ctx context.Context, host string) error {
	_, err := c.call(ctx, host, avTransport, "Stop", instance)
	return err
}

// State is what a group is doing.
type State struct {
	// Transport is PLAYING, PAUSED_PLAYBACK, STOPPED or TRANSITIONING.
	Transport string `json:"transport"`
	// Title is the title of what it plays, when its metadata names one.
	Title string `json:"title,omitempty"`
	// URI is what it plays.
	URI string `json:"-"`
	// Volume is the volume of the group, 0 to 100.
	Volume int `json:"volume"`
	// Position is how far into what it plays the group is, and Duration
	// how long that is, in seconds; 0 where the speaker does not say.
	Position int `json:"position"`
	Duration int `json:"duration"`
	// Stream is what a radio station says plays on it now, "" where it
	// says nothing or the group plays no station.
	Stream string `json:"stream,omitempty"`
	// Muted says the group is muted.
	Muted bool `json:"muted"`
	// Source is where what it plays comes from, as SourceOf names it.
	Source string `json:"source,omitempty"`
	// Artist and Album are those of the track it plays, where its metadata
	// names them.
	Artist string `json:"artist,omitempty"`
	Album  string `json:"album,omitempty"`
	// Input is the format of the sound of a TV the group plays, Dolby Atmos
	// and the like, as AudioInput reads it. State leaves it to the caller.
	Input string `json:"input,omitempty"`
}

// State reads what the group whose coordinator is at host is doing.
func (c *Client) State(ctx context.Context, host string) (State, error) {
	info, err := c.call(ctx, host, avTransport, "GetTransportInfo", instance)
	if err != nil {
		return State{}, err
	}
	st := State{Transport: info["CurrentTransportState"]}
	if pos, err := c.call(ctx, host, avTransport, "GetPositionInfo", instance); err == nil {
		st.URI = pos["TrackURI"]
		st.Source = SourceOf(st.URI)
		meta := metaOf(pos["TrackMetaData"])
		st.Title, st.Stream, st.Artist, st.Album = meta.title, meta.stream, meta.artist, meta.album
		if IsStream(st.URI) {
			// what a station plays is told as the track's; the station's own
			// name is the title of what the group was told to play
			if media, err := c.call(ctx, host, avTransport, "GetMediaInfo", instance); err == nil {
				if title := titleOf(media["CurrentURIMetaData"]); title != "" {
					st.Title = title
				}
			}
		}
		st.Position = clock(pos["RelTime"])
		st.Duration = clock(pos["TrackDuration"])
	}
	if vol, err := c.GroupVolume(ctx, host); err == nil {
		st.Volume = vol
	}
	if muted, err := c.GroupMute(ctx, host); err == nil {
		st.Muted = muted
	}
	return st, nil
}

// trackMeta is what a DIDL-Lite description says of a track.
type trackMeta struct {
	title, artist, album string
	// stream is what a radio station says plays on it now.
	stream string
}

// metaOf reads a DIDL-Lite description; nothing of one that is none.
func metaOf(meta string) trackMeta {
	if meta == "" || meta == "NOT_IMPLEMENTED" {
		return trackMeta{}
	}
	var doc struct {
		Item struct {
			Title  string `xml:"http://purl.org/dc/elements/1.1/ title"`
			Artist string `xml:"http://purl.org/dc/elements/1.1/ creator"`
			Album  string `xml:"urn:schemas-upnp-org:metadata-1-0/upnp/ album"`
			Stream string `xml:"urn:schemas-rinconnetworks-com:metadata-1-0/ streamContent"`
		} `xml:"item"`
	}
	if xml.Unmarshal([]byte(meta), &doc) != nil {
		return trackMeta{}
	}
	m := trackMeta{
		title:  strings.TrimSpace(doc.Item.Title),
		artist: strings.TrimSpace(doc.Item.Artist),
		album:  strings.TrimSpace(doc.Item.Album),
		stream: strings.TrimSpace(doc.Item.Stream),
	}
	// a station that says nothing sends a marker of its own
	if strings.HasPrefix(m.stream, "ZPSTR_") {
		m.stream = ""
	}
	return m
}

// streamOf is the r:streamContent of a DIDL-Lite description, what a radio
// station says it plays, "" where it says nothing.
func streamOf(meta string) string { return metaOf(meta).stream }

// titleOf is the dc:title of a DIDL-Lite description, "" where there is none.
func titleOf(meta string) string { return metaOf(meta).title }

// clock is the seconds of a time as a speaker gives it, H:MM:SS, 0 for
// anything else, NOT_IMPLEMENTED of a stream with no end among it.
func clock(text string) int {
	parts := strings.Split(strings.TrimSpace(text), ":")
	if len(parts) != 3 {
		return 0
	}
	total := 0
	for _, part := range parts {
		// a fraction of a second, 0:01:02.500, is left out
		whole, _, _ := strings.Cut(part, ".")
		n, err := strconv.Atoi(whole)
		if err != nil || n < 0 {
			return 0
		}
		total = total*60 + n
	}
	return total
}

// GroupVolume reads the volume of the group, 0 to 100.
func (c *Client) GroupVolume(ctx context.Context, host string) (int, error) {
	out, err := c.call(ctx, host, groupRendering, "GetGroupVolume", instance)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out["CurrentVolume"])
}

// SetGroupVolume sets the volume of the group, keeping the volumes of its
// rooms in the proportion they were in.
func (c *Client) SetGroupVolume(ctx context.Context, host string, volume int) error {
	volume = min(max(volume, 0), 100)
	// the proportions are taken from a snapshot, which has to be made first
	if _, err := c.call(ctx, host, groupRendering, "SnapshotGroupVolume", instance); err != nil {
		return err
	}
	_, err := c.call(ctx, host, groupRendering, "SetGroupVolume", instance,
		arg{"DesiredVolume", strconv.Itoa(volume)})
	return err
}

// streamScheme is what a speaker is told an internet radio stream by, so that
// it plays it as a station, and does not refuse it for its type, which a
// stream often does not say, or say as a speaker expects.
const streamScheme = "x-rincon-mp3radio://"

// StreamURI is the URI a speaker plays the stream at url by: http streams
// with the scheme in place of http://, https streams with it in front, which
// is how the Sonos app tells its own stations.
func StreamURI(url string) string {
	if rest, ok := strings.CutPrefix(url, "http://"); ok {
		return streamScheme + rest
	}
	return streamScheme + url
}

// IsStream reports whether a URI a group plays is an internet radio stream.
func IsStream(uri string) bool {
	return strings.HasPrefix(uri, streamScheme)
}

// The sources a group plays from, as SourceOf names them.
const (
	SourceTV      = "tv"
	SourceLineIn  = "line-in"
	SourceAirPlay = "airplay"
	SourceSpotify = "spotify"
	SourceRadio   = "radio"
)

// tvScheme is what a home theatre plays the sound of its TV by, followed by
// its own id: x-sonos-htastream:RINCON_…:spdif.
const tvScheme = "x-sonos-htastream:"

// SourceOf names where the track a group plays at uri comes from: the TV of
// a home theatre (HDMI or optical), the line-in of a speaker, AirPlay,
// Spotify, or a radio station. It is "" for a file and for anything else.
func SourceOf(uri string) string {
	switch {
	case strings.HasPrefix(uri, tvScheme):
		return SourceTV
	case strings.HasPrefix(uri, "x-rincon-stream:"):
		return SourceLineIn
	case strings.HasPrefix(uri, "x-sonos-vli:") && strings.Contains(uri, ",airplay:"):
		return SourceAirPlay
	case strings.HasPrefix(uri, "x-sonos-vli:") && strings.Contains(uri, ",spotify:"),
		strings.HasPrefix(uri, "x-sonos-spotify:"):
		return SourceSpotify
	case IsStream(uri), strings.HasPrefix(uri, "x-sonosapi-stream:"), strings.HasPrefix(uri, "x-sonosapi-radio:"),
		strings.HasPrefix(uri, "x-sonosapi-hls:"), strings.HasPrefix(uri, "hls-radio:"):
		return SourceRadio
	}
	return ""
}

// TVSpeaker is the id of the home theatre whose TV a group plays at uri, ""
// where it plays no TV.
func TVSpeaker(uri string) string {
	rest, ok := strings.CutPrefix(uri, tvScheme)
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(rest, ":")
	return id
}

// audioInputFormats names the formats of the sound a home theatre takes from
// its TV, by the code GetZoneInfo gives as HTAudioIn. 0, 21, 22 and 33554454 say
// there is no input or no sound, and are left out.
var audioInputFormats = map[int]string{
	2:         "Stereo",
	7:         "Dolby 2.0",
	18:        "Dolby 5.1",
	59:        "Dolby Atmos (DD+)",
	61:        "Dolby Atmos (TrueHD)",
	63:        "Dolby Atmos (MAT 2.0)",
	33554434:  "PCM 2.0",
	33554488:  "Dolby 2.0",
	33554490:  "Dolby Digital Plus 2.0",
	33554492:  "Dolby TrueHD 2.0",
	33554494:  "Dolby Multichannel PCM 2.0",
	84934658:  "Multichannel PCM 5.1",
	84934713:  "Dolby 5.1",
	84934714:  "Dolby Digital Plus 5.1",
	84934716:  "Dolby TrueHD 5.1",
	84934718:  "Dolby Multichannel PCM 5.1",
	84934721:  "DTS 5.1",
	118489090: "Multichannel PCM 7.1",
	118489146: "Dolby Digital Plus 7.1",
	118489148: "Dolby TrueHD 7.1",
}

// AudioInput reads the format of the sound the home theatre at host takes
// from its TV, such as Dolby Atmos (TrueHD); "" where it takes none, or
// one it does not name as known.
func (c *Client) AudioInput(ctx context.Context, host string) (string, error) {
	out, err := c.call(ctx, host, deviceProperties, "GetZoneInfo")
	if err != nil {
		return "", err
	}
	code, err := strconv.Atoi(strings.TrimSpace(out["HTAudioIn"]))
	if err != nil {
		return "", nil
	}
	return audioInputFormats[code], nil
}

// streamDIDL is the DIDL-Lite description of a stream, which names the
// station, as the metadata of SetAVTransportURI carries it.
func streamDIDL(uri, title string) string {
	var b strings.Builder
	esc := func(s string) {
		_ = xml.EscapeText(&b, []byte(s))
	}
	b.WriteString(`<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" ` +
		`xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" ` +
		`xmlns:r="urn:schemas-rinconnetworks-com:metadata-1-0/" ` +
		`xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">` +
		`<item id="R:0/0/0" parentID="R:0/0" restricted="true">`)
	b.WriteString(`<res protocolInfo="x-rincon-mp3radio:*:*:*">`)
	esc(uri)
	b.WriteString(`</res><dc:title>`)
	esc(title)
	b.WriteString(`</dc:title><upnp:class>object.item.audioItem.audioBroadcast</upnp:class>` +
		`<desc id="cdudn" nameSpace="urn:schemas-rinconnetworks-com:metadata-1-0/">SA_RINCON65031_</desc>` +
		`</item></DIDL-Lite>`)
	return b.String()
}

// PlayStream has the group whose coordinator is at host play the internet
// radio stream at url, of the station title, in place of whatever it played.
// The speaker fetches the stream itself.
func (c *Client) PlayStream(ctx context.Context, host, url, title string) error {
	uri := StreamURI(url)
	if _, err := c.call(ctx, host, avTransport, "SetAVTransportURI", instance,
		arg{"CurrentURI", uri}, arg{"CurrentURIMetaData", streamDIDL(uri, title)}); err != nil {
		return err
	}
	return c.Resume(ctx, host)
}

// GroupMute reads whether the group is muted.
func (c *Client) GroupMute(ctx context.Context, host string) (bool, error) {
	out, err := c.call(ctx, host, groupRendering, "GetGroupMute", instance)
	if err != nil {
		return false, err
	}
	return out["CurrentMute"] == "1", nil
}

// SetGroupMute mutes or unmutes the group.
func (c *Client) SetGroupMute(ctx context.Context, host string, muted bool) error {
	_, err := c.call(ctx, host, groupRendering, "SetGroupMute", instance, arg{"DesiredMute", boolArg(muted)})
	return err
}

var master = arg{"Channel", "Master"}

// Volume reads the volume of the speaker at host alone, 0 to 100, and
// whether it is muted.
func (c *Client) Volume(ctx context.Context, host string) (volume int, muted bool, err error) {
	out, err := c.call(ctx, host, rendering, "GetVolume", instance, master)
	if err != nil {
		return 0, false, err
	}
	if volume, err = strconv.Atoi(out["CurrentVolume"]); err != nil {
		return 0, false, err
	}
	if out, err := c.call(ctx, host, rendering, "GetMute", instance, master); err == nil {
		muted = out["CurrentMute"] == "1"
	}
	return volume, muted, nil
}

// SetVolume sets the volume of the speaker at host alone.
func (c *Client) SetVolume(ctx context.Context, host string, volume int) error {
	volume = min(max(volume, 0), 100)
	_, err := c.call(ctx, host, rendering, "SetVolume", instance, master,
		arg{"DesiredVolume", strconv.Itoa(volume)})
	return err
}

// SetMute mutes or unmutes the speaker at host alone.
func (c *Client) SetMute(ctx context.Context, host string, muted bool) error {
	_, err := c.call(ctx, host, rendering, "SetMute", instance, master, arg{"DesiredMute", boolArg(muted)})
	return err
}

// Seek has the group whose coordinator is at host go to a point of what it
// plays, in seconds from its start.
func (c *Client) Seek(ctx context.Context, host string, seconds int) error {
	seconds = max(seconds, 0)
	target := fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	_, err := c.call(ctx, host, avTransport, "Seek", instance, arg{"Unit", "REL_TIME"}, arg{"Target", target})
	return err
}

func boolArg(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
