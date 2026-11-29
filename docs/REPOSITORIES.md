# Repositories

go-fs can host an rpm repository for zypper and dnf, an
[F-Droid repository](#f-droid-repository) for Android, a music library for
[Jellyfin](#jellyfin-music-library) or
[OpenSubsonic](#opensubsonic-music-library) clients, or
[internet radio stations](#radio-repository), in a folder it
serves over HTTP, and keep it up to date by itself. Put an rpm into the folder over any of
the servers (an HTTP `PUT`, S3, FTP, SFTP, TFTP) or copy it there on disk. At
the next look at the folder, go-fs:

1. **checks** the package against the digests it carries. A package still being
   uploaded fails that check, is left out and is tried again at the next look.
2. **removes old versions**: per package name and architecture, only the newest
   `keep` versions by epoch, version and release stay, and older files are
   deleted. Each removal is logged.
3. **signs** each package that is not signed with the repository's key yet. It
   replaces any other signature and writes the file anew in place, leaving the
   header and payload untouched.
4. **writes the metadata**, as `createrepo_c` does: `repodata/` with
   `primary.xml.gz`, `filelists.xml.gz`, `other.xml.gz` and `repomd.xml`,
   signed as `repomd.xml.asc`, with the public key as `repomd.xml.key`.

The metadata is written only when the set of packages changed. The lists are
named by their checksum and `repomd.xml` is replaced last, so a client never
reads half a repository. The lists of the build before are kept for one more
build, for a client that read the old `repomd.xml` a moment earlier.
Subfolders are looked into, except `repodata` and those whose name starts
with a dot. Source rpms are left out.

```toml
[[repositories]]
name = "go-fs"                  # the id clients give it
type = "rpm"
folder = "/rpm/go-fs"           # in general.baseFolderFiles, as the listing shows it
signingKey = "…"                # armored OpenPGP private key, base64, no passphrase
keep = 5                        # versions per package and architecture; 0 keeps all
pollInterval = 60               # seconds between two looks at the folder
url = "https://files.example.com/rpm/go-fs"   # optional, see below
```

They are added and edited on the **REPOSITORY** tab of the admin interface. Its
dialog makes the folder when it is not there yet, and generates an RSA 4096
signing key or takes an uploaded one. An uploaded key has to be armored
(`gpg --armor --export-secret-keys <id>`) and have no passphrase, because go-fs
signs with nobody there to type one. Only RSA keys are accepted, because older
rpm versions still in use do not verify EdDSA signatures. The repository is
written to the file at once and starts at the next reload. Its record shows how
many packages it lists, when it last looked, the files it left out and why, and
the commands a client adds it with.

With `url` set, the repository also writes `<name>.repo` into its folder:

```shell
# openSUSE and SLES
sudo zypper addrepo https://files.example.com/rpm/go-fs/go-fs.repo
# Fedora, RHEL and Rocky Linux
sudo dnf config-manager addrepo --from-repofile=https://files.example.com/rpm/go-fs/go-fs.repo
```

zypper and dnf read the folder without logging in, so it has to be public:
listed in `pathsWithoutAuth`. Uploading to it is protected as any upload is.

## F-Droid repository

With `type = "fdroid"` the folder is a repository of APKs that the
[F-Droid](https://f-droid.org) app adds as a third-party repository. It works
like an rpm repository, with these differences:

- **The APKs are not signed again.** They keep their developer's signature,
  which Android checks when it installs one. An APK that is not signed at all
  is left out. What is signed is the index.
- **`keep`** counts versions per package name, by `versionCode`.
- **The index** is version 2 of the F-Droid format: `index-v2.json`, and
  `entry.json` signed into `entry.jar`. The app checks `entry.jar` against the
  fingerprint the repository was added with. The launcher icons of the apps are
  extracted into `icons/`. F-Droid apps from before 2023 read only the first
  version of the index, which is not written.
- **`signingKey`** is a self-signed certificate and its RSA private key, PEM,
  one after the other. The dialog generates one (RSA 4096, valid for 10000
  days, as `fdroid init` makes it), or takes an uploaded PEM file. The
  repository's fingerprint is the SHA-256 of that certificate, so keep the key
  once clients use the repository.
- **`url` is required and has to end in `/repo`**, for example
  `https://files.example.com/android/repo` for the folder `/android/repo`.
  Given any other address, the app looks for the repository at
  `<address>/fdroid/repo`.

```toml
[[repositories]]
name = "android"
type = "fdroid"
folder = "/android/repo"
signingKey = "…"                # certificate and RSA private key, PEM, base64
keep = 3                        # versions per package name; 0 keeps all
url = "https://files.example.com/android/repo"
title = "Example apps"          # optional, the name the app shows; name when not set
description = "The apps of example.com."   # optional
icon = "/icon.png"              # optional, an image in the folder
```

The repository's record on the REPOSITORY tab shows its address with the
fingerprint, `https://files.example.com/android/repo?fingerprint=<SHA-256>`.
Add that in the F-Droid app under Settings › Repositories, or open the
`fdroidrepos://` link the record gives on the phone.

The app's name and icon come from the APK. More can be put beside the APKs in
the fastlane layout, per app and language, and every file is optional:

```text
<folder>/<packageName>/<locale>/          e.g. org.example.app/en-US/
  title.txt                 name, instead of the APK's label
  short_description.txt     summary, up to 80 characters
  full_description.txt      description
  video.txt                 address of a video
  changelogs/<versionCode>.txt, changelogs/default.txt
  icon.png, featureGraphic.png, promoGraphic.png, tvBanner.png
  phoneScreenshots/, sevenInchScreenshots/, tenInchScreenshots/,
  tvScreenshots/, wearScreenshots/
```

fdroidserver's names (`name.txt`, `summary.txt`, `description.txt`) work too.
The default language is `en-US`. A change to these files is picked up at the
next look, as a new APK is. As for rpm, the folder has to be public for
reading.

## Jellyfin music library

With `type = "jellyfin"` the folder is a music library that
[Jellyfin](https://jellyfin.org) clients such as Finamp, Symfonium, Feishin and
the Jellyfin apps browse, play and download from, as they would from a
Jellyfin server. go-fs is not a Jellyfin server: it answers the part of the
API those clients need for music, and plays every file as it is. Nothing is
transcoded, so a client gets the FLAC or Opus file itself and has to be able
to play it.

```toml
[[repositories]]
name = "music"
type = "jellyfin"
folder = "/music"
title = "Our music"             # optional, the library's name in the clients; name when not set
url = "https://files.example.com"   # optional, the address the admin page tells clients to add
homeAssistant = true            # optional, Home Assistant browses and plays it, see below
```

It differs from the package repositories in these ways:

- **Nothing is removed or signed.** There is no `signingKey`, and `keep` is 0.
  The audio files are `.mp3`, `.flac`, `.m4a`, `.aac`, `.ogg`, `.oga`,
  `.opus` and `.wav`, in any folder below the library's.
- **The index is kept in memory**, not written into the folder. It is built
  at start and again whenever a file or a cover changes. Albums, artists and
  genres come from the tags: ID3, Vorbis comments, MP4. A file without tags is
  named after itself, its album after its folder, and its artist after the
  folder above. Tracks with an album artist tag are grouped by album artist
  and album. Tracks without one are grouped by album within one folder, so a
  compilation stays one album, by Various Artists.
- **Covers** are `cover`, `folder`, `front` or `album` `.jpg`, `.jpeg`,
  `.png` or `.webp` beside the tracks. Otherwise the picture embedded in a
  track is used. Images are sent at their own size. A library and a genre
  show the cover of their first album that has one. **Covers are sent without
  a token**, as Jellyfin sends them, because Finamp asks for them without one:
  anyone who knows the id of an item gets its cover, whatever the `paths` of
  an account. A request with a token gets only the covers its account may
  read.
- **The API is answered at the root of the HTTP server.** In the client, add
  `https://files.example.com`, the server rather than the folder. Requests
  that come from a Jellyfin client are recognized by the `MediaBrowser`
  Authorization header or the token they carry, so a browser still reaches
  the files. Only the few paths a client asks before it has logged in are
  always the API: `/System/Info/Public`, `/System/Ping`, `/Users/Public`,
  `/Branding/…`, `/QuickConnect/Enabled`, and the covers,
  `/Items/{id}/Images/…`. go-fs logs a warning when the
  served folder has a `System`, `Users`, `Branding` or `QuickConnect` folder
  those paths would hide.
- **Clients show the server by the libraries' names** and the version of
  go-fs, such as `Our music · go-fs 1.2.0`. The version it reports as a
  Jellyfin server stays one of Jellyfin, because clients refuse a server they
  take to be too old.
- **Clients on the local network can find the server** with
  `http.services.jellyfinDiscovery = true`. Finamp and the Jellyfin apps ask for
  servers by a broadcast to UDP port 7359, and go-fs answers with the `url`
  of the library, or else its own address on the network the question came
  from. To receive a broadcast it listens on every interface, unless
  `http.main.address` is `127.0.0.1`, where no other host finds it. A Jellyfin
  server on the same host holds that port already; go-fs then logs a warning
  and serves on without it.
- **Clients log in with the accounts of go-fs** that set `http`. A client is
  given a token that lasts a year and stops working when the account's
  password changes, or when the client logs out with it. An account sees the tracks it may read, by its `paths` and
  `allowUserFileRetrieve`, and the albums, artists and genres of those. A
  library it can read nothing of is not shown to it.
- **The folder needs an account,** over HTTP and WebDAV, even where a pattern of
  `pathsWithoutAuth` matches it. TFTP knows no accounts and serves
  it like any other folder, so keep TFTP off, or its folder elsewhere, where
  the music is private.
- **What an account plays is kept** in the
  [persistent data file](INSTALL.md#run), across clients and restarts. A track
  counts as played once half of it, or four minutes, was heard, as Last.fm
  counts a scrobble, and each play goes into the account's history. Albums,
  artists, genres and tracks can be favorites. A track of ten minutes or more,
  a mix or a chapter, is resumed where it was stopped. The views a client sets
  are kept per client. Playlists are not kept: a client sees none.

The record of a library on the REPOSITORY tab shows how many tracks and
albums it has, and the address clients add.

## OpenSubsonic music library

With `type = "subsonic"` the folder is a music library that
[OpenSubsonic](https://opensubsonic.netlify.app) and Subsonic clients such as
Symfonium, Feishin, Tempo, DSub, Ultrasonic, Substreamer and Amperfy browse,
play and download from, as they would from Navidrome or another server of the
API. go-fs speaks version 1.16.1 of the API with the OpenSubsonic additions,
and plays every file as it is. Nothing is transcoded, so a client gets the
FLAC or Opus file itself and has to be able to play it: turn transcoding off
in the client, or leave it at "raw" or "original".

```toml
[[repositories]]
name = "music-subsonic"
type = "subsonic"
folder = "/music"
title = "Our music"             # optional, the name of the music folder in the clients; name when not set
url = "https://files.example.com"   # optional, the address the admin page tells clients to add
```

It is read like a [Jellyfin library](#jellyfin-music-library): the same audio
files, tags, albums, artists, genres and covers, the folder needs an account,
and an account sees the tracks it may read. Where it differs:

- **A jellyfin and a subsonic repository may share a folder**, so one music
  folder serves both kinds of client. No two other repositories may overlap.
  Each builds its own index of the folder.
- **The API is answered below `/rest`**, as every server of it has it. In the
  client, add `https://files.example.com`, the server rather than the folder.
  A request is one of the API when its path is `/rest/<method>` or
  `/rest/<method>.view` and the method is one of the API's, or when it is any
  path below `/rest` that ends in `.view`. Other files of a folder `rest` of
  the served folder are still reached. go-fs logs a warning when the served
  folder has a `rest` folder.
- **Clients log in with the accounts of go-fs** that set `http`, and send the
  name and password with every request: as the password itself, hex encoded
  (`enc:`), or as the MD5 of the password and a salt, which go-fs can check
  because it keeps the passwords as they are. Clients that offer an **API
  key** (OpenSubsonic's `apiKeyAuthentication`) can use a bearer token of
  `[[tokens]]` instead, which reads what its `paths` and
  `allowUserFileRetrieve` allow and stops working when it expires. A wrong
  password or key counts towards `http.auth.loginAttempts`, as on every other
  login. go-fs logs a client's login once an hour, since it logs in with
  every request.
- **Covers need an account**, unlike Jellyfin's, because every client of the
  API sends its credentials with them.
- **Stars and plays are kept** in the
  [persistent data file](INSTALL.md#run), by account, apart from what Jellyfin
  clients keep: a track starred in Symfonium is not a favorite in Finamp. A
  scrobble counts a play of the track, at the time the client says, and goes
  into the account's history; a "now playing" scrobble counts nothing.
- **Not kept:** ratings, playlists, the play queue, bookmarks, podcasts,
  shares and lyrics. A client sees none of them, and is told
  that saving a rating, a play queue or a bookmark worked. Creating a
  playlist or a share is refused. Artist biographies, similar songs and top
  songs are empty.

The record of a library on the REPOSITORY tab shows how many tracks and
albums it has, and the address clients add.

## Radio repository

With `type = "radio"` the folder keeps internet radio stations, which the
**Radio** page adds, edits and removes, and [Home Assistant](HOMEASSISTANT.md)
plays on Sonos speakers.

```toml
[[repositories]]
name = "radio"
type = "radio"
folder = "/radio"
title = "Sender"                # optional, what the Radio page and Home Assistant show; name when not set
homeAssistant = true            # optional, Home Assistant browses and plays the stations
```

- **Station files:** a station is a `.m3u`, `.m3u8`, `.pls` or `.strm` file
  directly in the folder that names the `http` or `https` stream of a
  station; subfolders are not looked into. The first stream of the file is
  played. The station is named by the title the playlist gives it,
  `#EXTINF` or `Title1`, or else after the file:

  ```text
  #EXTM3U
  #EXTINF:-1,1LIVE diggi
  https://wdr-1live-diggi.icecastssl.wdr.de/wdr/1live/diggi/mp3/128/stream.mp3
  ```

- **Logos:** an image with the name of the station file beside it is its
  logo, `.png`, `.jpg`, `.jpeg` or `.webp`, whatever its case, such as
  `1LIVE DIGGI.png` beside `1LIVE DIGGI.m3u`.
- **What is skipped:** a playlist of files on disk, or one that is an HLS
  stream's own playlist, is not a station. It is listed among the
  repository's skipped files, and on the Radio page.
- **Nothing is removed or signed.** There is no `signingKey`, and `keep` is 0.
  A radio repository may share its folder, or a folder of it, with a
  jellyfin or a subsonic repository, which leave the station files alone.

### The Radio page

**Radio** in the menu in the corner of every page, beside Files and
Registry, opens the Radio page for an account, logged in through the form,
that may read the folder of a radio repository. It lists the stations of each
radio repository the account may read, with their logos, streams and kinds,
and works whether or not `http.services.files` is on.

- **Add station** asks for the name, the address of the stream and,
  optionally, a logo: a PNG, JPEG or WebP image of at most 2 MiB. It takes an
  account that may create files in the folder.
- **Edit** changes them, and replaces or removes the logo. It takes an
  account that may overwrite files there.
- **Remove** removes the station file and its logo. It takes an account that
  may delete files there.

A station saved here is written as an `.m3u`, named after the station, with
the name in its `#EXTINF` line, which a file name cannot always hold: `/`,
`\`, `:` and the like are `_` in the file's name. A station put into the
folder by hand keeps its file until it is edited here, when it is written
anew as an `.m3u` and its logo renamed along. Two stations of a repository
cannot have the same name, whatever its case.

The record of the repository on the REPOSITORY tab counts its stations.

### Removed: radio in a music library

Before, a jellyfin or a subsonic repository that set `radio = true` listed
the station files in its folder as a second library, Radio. It does no
longer: the stations are kept by a radio repository, and a file that still
sets `radio` is read with the key left aside. Jellyfin clients see no Radio
library, and `getInternetRadioStations` answers OpenSubsonic clients an
empty list. To keep the stations, add a radio repository on the folder that
holds them, or move them into one.

## Home Assistant

The **go-fs card** for Home Assistant dashboards plays the stations of a radio
repository and the music of a jellyfin or a subsonic repository that set
`homeAssistant` on Sonos speakers, and controls them: see
[Home Assistant](HOMEASSISTANT.md).

Home Assistant also plays a library on its media players, Sonos speakers
included, through its **Jellyfin** integration:

- **Set up the integration:** add the Jellyfin integration with the address
  of the HTTP server, such as `http://192.168.0.10:9080`, and an account of
  go-fs.
- **What it shows:** the media browser shows the libraries, by artist, then
  album, then track. Home Assistant plays single tracks, not whole albums. It tells a track's type by
  its extension, which go-fs gives as the file's name in `Path`.
- **Use an account of its own** that may only read the music. Home
  Assistant hands a speaker the URL of the stream with the account's
  Jellyfin token in its query, over plain `http` where the speaker can't
  check a certificate, so anyone on the network who sees that URL can play
  with the account for the year the token lasts.

To play a whole folder in order on a set of Sonos speakers, Home Assistant
calls go-fs's own [Play on Sonos](BROWSER.md#playing-on-sonos) instead:

- **Its own token:** a bearer token, with `paths` that cover the music,
  `allowUserFileRetrieve` and `allowSonos`, and `http.services.sonos = true`.
- **The call:** a `rest_command` posts the rooms to the folder:

```yaml
rest_command:
  gofs_play_folder:
    url: "http://192.168.0.10:9080{{ folder }}?go-fs=sonos&sonos=play"
    method: post
    headers:
      Authorization: !secret gofs_sonos_token
    content_type: application/json
    payload: '{"rooms": {{ rooms | to_json }}, "volume": {{ volume | default(15) }}}'
```

- **Calling it from a script:** call it with `folder: /music/Weihnachten/`
  (its path, URL-encoded where it has spaces) and `rooms: ["Wohnzimmer",
  "Küche"]`, and store the secret as `"Bearer gofs_…"`.
- **What go-fs does:** it groups the rooms, plays the folder's audio files by
  name and moves on to the next file itself, as the queue the listing starts
  does.
