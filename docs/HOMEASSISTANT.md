# Home Assistant

go-fs ships a card for [Home Assistant](https://www.home-assistant.io)
dashboards, the **go-fs card**. It plays the internet radio stations of a
[radio repository](REPOSITORIES.md#radio-repository) and the music of a
[jellyfin](REPOSITORIES.md#jellyfin-music-library) or a
[subsonic](REPOSITORIES.md#opensubsonic-music-library) repository on Sonos
speakers, and controls every speaker go-fs finds.

The card has a tab for the speakers and one for each repository. The line
at the top shows what plays, and in which rooms: on the group shown under
Speakers if it plays, or else on the first group that does. While nothing
plays it shows the `title`, **Music** by default. The card speaks German
(**Lautsprecher**, **Wiedergabe auf**, **Musik**) where Home Assistant
does, and English otherwise; `language: de` or `en` sets it.

- **Speakers:** one group of speakers at a time: at first the one that
  plays, or else the one of `default_speaker`. Where there are several,
  the arrows beside the cover, or a swipe across it, switch to the next
  group, and a dot under it for each group shows which one is shown and
  which play. It shows what the group plays, with the logo of the station
  of a radio repository or the cover of the album go-fs plays, how far
  into it, and the place in the queue. Where what plays has a length, a
  file go-fs plays or a track of the Sonos queue, dragging or tapping the
  bar of how far into it the group is goes there; the bar moves on each
  second between two answers of go-fs. A room that plays its TV shows
  **TV** (**Fernseher**) and, under it, the format of the sound the TV
  sends, such as Dolby Atmos (TrueHD) or PCM 2.0; line-in is named
  **Line-in**, AirPlay and Spotify beside the name of the group, and a
  track that go-fs does not play shows its artist and album. Below are the volume −,
  previous, play and pause (stop for a station), next and volume + buttons,
  and the volume of the group.

  Under it are all rooms, each with a tick, its own volume and mute. A
  ticked room plays in the group; ticking another has it join, and
  unticking one has it leave and play on its own. The bar of the room that
  leads the group is orange.

  With `background_cover: true`, the cover or the logo of what the group
  plays lies behind the whole card on this tab, zoomed, blurred and fading
  into the colour of the card towards the rooms.

  The volume of the group shows the loudest of its rooms. Moving it, or
  volume − and +, sets every room of the group to that volume; − and + go
  to the next even volume, so 11 goes to 10 or 12, and 12 to 10 or 14. Moving the
  volume of one room changes that room alone, so rooms keep volumes of
  their own until the volume of the group moves again.
- **A tab for each repository that sets `homeAssistant`**, named by its
  title. A radio repository shows its stations with their logos, and a music
  library its artists, their albums and the albums' tracks, with their
  covers, each shown whole in its tile, or as `browse` sets for it (see
  below). The button beside the refresh
  button at the top shows them as a list instead, or as tiles again; the
  browser keeps that choice. Tracks follow it too: where they span albums,
  as every track of the library, of an artist or of a genre does, each shows
  the cover of its album with its artist and album; the tracks of one album
  show their numbers, and the cover once, beside the name of the album. Without such a repository the card shows
  Speakers alone.

  The card is as high on every tab as Speakers is, or with
  `full_height: true` as high as the dashboard lets it be; the stations,
  artists, albums and tracks of a repository scroll within that height.

  **Play on** at the top is a row of the rooms: pick one or several, and a
  station, a track, **Play album** or **Play all** of an artist plays on
  exactly those, grouped for it. A room that already leads others of those
  picked leads the group, so a group picked as it is stays as it is. As a
  tab is opened, the rooms of the group that plays are picked; while
  nothing plays, those of `default_speaker`.

  With `search: true`, a search box finds stations, artists, albums and
  tracks in the repository of the tab.

go-fs serves the card itself, at `/.go-fs/ha/gofs-card.js`. Nothing is
installed into Home Assistant apart from the dashboard resource that loads
it, and a new go-fs brings a new card with it.

## What go-fs needs

1. **Sonos on:** `http.services.sonos = true`. go-fs then searches the network
   for speakers in the background, at the start and every
   `http.services.sonosDiscoveryInterval` seconds (600, ten minutes; the
   refresh button of the card searches at once, and the next search in the
   background comes a whole interval after it), and the card controls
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
   title: Musik          # optional: shown while nothing plays; Music or Musik by default
   language: de          # optional: de or en; else the language of Home Assistant
   view: speakers        # optional: speakers, or the name or title of a repository
   search: false         # optional: a search box on the tab of a repository
   default_speaker: Küche          # optional: the rooms picked while nothing plays
   ignore_speakers: [Bad, "Sub*"]  # optional: rooms the card leaves out
   full_height: false   # optional: fill the height the dashboard gives the card
   background_cover: false  # optional: the cover of what plays behind Speakers
   repositories:        # optional: settings of a repository, by its name or title
     music:
       browse: artist_album   # tracks, artist, album, genre or artist_album
   ```

   `default_speaker` and `ignore_speakers` take one room or a list, and
   match the whole name of a room, whatever its case, with `*` for any
   characters and `?` for one: `K*` picks every room whose name starts with
   K, all of them together. An ignored room is shown neither under Speakers
   nor in **Play on**, and a group of ignored rooms alone not at all.

   `browse` is how a jellyfin or subsonic repository is shown:

   | `browse` | First | Then |
   | --- | --- | --- |
   | `artist_album` (the default) | its artists | an artist's albums, and an album's tracks |
   | `artist` | its artists | an artist's tracks, with **Play all** |
   | `album` | all its albums, with their artists | an album's tracks, with **Play album** |
   | `genre` | the genres its tracks are tagged with | a genre's tracks, with **Play all** |
   | `tracks` | every track, by title, with its artist and album | – |

   A track plays with the rest of its album after it, whichever way it is
   shown.

   `full_height: true` stretches the card to the height the view of the
   dashboard gives it, and the Speakers tab and what a repository holds
   scroll within it. A panel view gives a card the height of the page, and
   so does a cell of a [layout-card](https://github.com/thomasloven/lovelace-layout-card)
   grid that is as high as the page (`layout: {height: 100%}` with a row of
   `1fr`). A masonry or sidebar view gives a card no height of its own, so
   there the card stays as it is: that is the layout of the dashboard, which
   a card cannot change. The editor of the card asks for all of these.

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
  the album from its first track, and **Play all** every track of the artist
  or of the genre, album by album. The speaker fetches each file from go-fs by a link that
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
| `genres?source=` | GET | the genres of a music library, with how many `albums` and `tracks` each has |
| `tracks?source=[&album=`, `&artist=` or `&genre=]` | GET | the tracks of an album, an artist or a genre, or every track of the library by title, with `playable` |
| `cover?source=&id=` | GET | the cover of an artist, an album or a genre |
| `search?q=[&source=]` | GET | stations, artists, albums and tracks whose names hold `q`, at most 50 of each |
| `speakers` | GET | the groups with their `state` (`source` is `tv`, `line-in`, `airplay`, `spotify` or `radio` where it is one of these, `input` the format of the sound of a TV, `artist` and `album` those of the track), their rooms with their volume, the queue go-fs plays on each, its `art` (the `logo` of the station of a radio repository it plays, or the `cover` of the album of the queue go-fs plays there, as `source` and `id`), and every speaker found |
| `refresh` | POST | searches for the speakers at once, and answers as `speakers` |
| `play` | POST | plays on `group` (and the groups of `join`), or on `rooms`: `source` and one of `station`, `track`, `album`, `artist`, `genre`, with `index` and `volume` optional |
| `pause`, `resume`, `stop` | POST | `{"group": "…"}` |
| `next`, `previous` | POST | the next or the previous file of the queue go-fs plays on `group`; `409` where it plays none |
| `volume`, `mute`, `seek` | POST | the volume (0 to 100), the mute (`muted`) or the position (`position`, seconds) of `group`; a queue go-fs plays there goes on from the position |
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
