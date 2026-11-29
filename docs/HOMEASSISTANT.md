# Home Assistant

go-fs ships a card for [Home Assistant](https://www.home-assistant.io)
dashboards, the **go-fs card**. It plays the internet radio stations of a
[radio repository](REPOSITORIES.md#radio-repository) and the music of a
[jellyfin](REPOSITORIES.md#jellyfin-music-library) or a
[subsonic](REPOSITORIES.md#opensubsonic-music-library) repository on Sonos
speakers, and controls every speaker go-fs finds.

The card has two views:

- **Speakers:** every group of speakers, with what it plays, how far into
  it, and the station or the place in the queue. Play and pause, the previous
  and the next file of a queue go-fs plays, stop, and the volume and mute of
  the group. Under **Rooms**, the volume and mute of each room, a room
  leaving its group, another room joining it, and **Ungroup**.
- **Browse:** the repositories that set `homeAssistant`. A radio repository
  shows its stations with their logos, and a music library its artists,
  their albums and the albums' tracks, with their covers. **Play on** at the
  top picks the group, and a station, a track, **Play album** or **Play all**
  of an artist plays there. A search finds stations, artists, albums and
  tracks in every repository.

go-fs serves the card itself, at `/.go-fs/ha/gofs-card.js`. Nothing is
installed into Home Assistant apart from the dashboard resource that loads
it, and a new go-fs brings a new card with it.

## What go-fs needs

1. **Sonos on:** `http.services.sonos = true`. go-fs then searches the network
   for speakers in the background, at the start and every
   `http.services.sonosDiscoveryInterval` seconds (60), and the card controls
   the speakers it found. See [Playing on Sonos](BROWSER.md#playing-on-sonos)
   for how it finds them, and the address the speakers fetch files from.
2. **Repositories that set `homeAssistant`:** a radio, jellyfin or subsonic
   repository is browsed by the card only with `homeAssistant = true`, on the
   REPOSITORY tab of the admin page or in the file:

   ```toml
   [[repositories]]
   name = "radio"
   type = "radio"
   folder = "/radio"
   title = "Sender"
   homeAssistant = true

   [[repositories]]
   name = "music"
   type = "jellyfin"
   folder = "/music"
   homeAssistant = true
   ```

3. **A token for the card:** a bearer token that sets `allowHomeAssistant`.
   It reaches the repositories that set `homeAssistant` and controls the
   speakers, whatever its `paths` and other rights, which it needs none of.
   Make one on the TOKENS tab of the admin page; it is shown once.

   ```toml
   [[tokens]]
   name = "home-assistant"
   hash = "…"
   allowHomeAssistant = true
   ```

4. **An address the browser reaches:** the card calls go-fs from the browser
   of whoever looks at the dashboard, the Home Assistant app included, not
   from Home Assistant itself. go-fs has to be reachable from there, and
   over `https` where Home Assistant is, or the browser refuses to mix the
   two. The speakers still fetch files over plain `http`, from
   `general.internalAddress` or the plain listener; see
   [Playing on Sonos](BROWSER.md#playing-on-sonos).
5. **Optional, the origins:** `http.services.homeAssistantOrigins` lists the
   origins of Home Assistant, such as `["https://ha.example.com"]`. The API
   then answers the browser only from a page of those. Empty, any page may
   call it, which is safe enough since it takes nothing but the token,
   which no browser sends by itself.

## Adding the card

1. In your Home Assistant profile, switch on **Advanced mode**.
2. **Settings → Dashboards → ⋮ → Resources → Add resource**, with the URL
   `https://files.example.com/.go-fs/ha/gofs-card.js` and the type
   **JavaScript module**.
3. Reload the browser, edit a dashboard, **Add card**, and pick **go-fs**. Or
   add it in YAML:

   ```yaml
   type: custom:gofs-card
   url: https://files.example.com
   token: gofs_…
   title: Musik          # optional
   view: speakers        # optional: speakers or browse
   ```

The card asks go-fs for the speakers every three seconds while it is in
view. go-fs answers the card with `Cache-Control: no-cache`, so a new
version after an update of go-fs is fetched once the browser checks again;
a reload of the dashboard does it at once.

The token is part of the configuration of the dashboard: whoever may edit
the dashboard can read it. Give the card a token of its own, that sets
`allowHomeAssistant` and nothing else, and replace it on the TOKENS tab if it
leaks.

## What is played

- **A station** is played from its stream, which the speaker fetches
  itself: an `http` stream as `x-rincon-mp3radio://` and the rest of its
  address, an `https` one as `x-rincon-mp3radio://` and the address whole,
  as the Sonos app tells its own stations. go-fs never connects to a
  station. What the station says plays now is shown under its name.
- **A track** plays with the rest of its album after it, **Play album** plays
  the album from its first track, and **Play all** every track of the artist,
  album by album. The speaker fetches each file from go-fs by a link that
  needs no login, as [Play on Sonos](BROWSER.md#playing-on-sonos) hands it
  one, and go-fs tells it the next file once one ends. Files a Sonos speaker
  does not play, such as `.opus` or `.wma`, are greyed out and left out of a
  queue.
- A queue ends as one of the listing does, and also when the token no
  longer sets `allowHomeAssistant` or the repository no longer sets
  `homeAssistant`.

## The API

The card calls the API below `/.go-fs/ha/api/`, which a script or an
automation may call as well, with the header `Authorization: Bearer gofs_…`
of a token that sets `allowHomeAssistant`. Every answer is JSON, but for the
images; a `POST` takes JSON, and an endpoint that changes something answers
`204` or the JSON it names. An error is plain text with its status.

| Endpoint | Method | What it does |
| --- | --- | --- |
| `info` | GET | the repositories that set `homeAssistant` (`id`, `type`, `title`), and whether Sonos is on |
| `stations?source=` | GET | the stations of a radio repository: `id`, `name`, `url`, `kind`, `logo` |
| `logo?source=&id=` | GET | the logo of a station |
| `artists?source=` | GET | the artists of a music library |
| `albums?source=[&artist=]` | GET | the albums of the library, or of an artist |
| `tracks?source=&album=` or `&artist=` | GET | the tracks of an album or an artist, with `playable` |
| `cover?source=&id=` | GET | the cover of an artist or an album |
| `search?q=[&source=]` | GET | stations, artists, albums and tracks whose names hold `q`, at most 50 of each |
| `speakers` | GET | the groups with their `state`, their rooms with their volume, the queue go-fs plays on each, and every speaker found |
| `refresh` | POST | searches for the speakers at once, and answers as `speakers` |
| `play` | POST | plays on `group` (and the groups of `join`), or on `rooms`: `source` and one of `station`, `track`, `album`, `artist`, with `index` and `volume` optional |
| `pause`, `resume`, `stop` | POST | `{"group": "…"}` |
| `next`, `previous` | POST | the next or the previous file of the queue go-fs plays on `group`; `409` where it plays none |
| `volume`, `mute`, `seek` | POST | the volume (0 to 100), the mute (`muted`) or the position (`position`, seconds) of `group` |
| `speaker-volume`, `speaker-mute` | POST | the same of one room alone: `{"speaker": "RINCON_…", "volume": 20}` |
| `join` | POST | the room of `speaker` joins `group` |
| `leave` | POST | the room of `speaker` plays on its own |
| `ungroup` | POST | every room of `group` plays on its own |

A group is named by its `id`, the id of the speaker that leads it, as
`speakers` lists it, or by `rooms`, whatever their case: `play` then plays on
exactly those rooms, led by the first, and the other endpoints take the
group the first room plays in. The endpoints of the speakers answer `503`
while `http.services.sonos` is off.

```sh
curl -H "Authorization: Bearer gofs_…" -H "Content-Type: application/json" \
  -d '{"rooms": ["Küche", "Wohnzimmer"], "source": "radio", "station": "1LIVE.m3u", "volume": 15}' \
  https://files.example.com/.go-fs/ha/api/play
```
