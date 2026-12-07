// The go-fs card for Home Assistant dashboards. go-fs serves it itself, at
// /.go-fs/ha/gofs-card.js, and Home Assistant loads it as a dashboard
// resource of the type JavaScript module. It calls the API of go-fs below
// /.go-fs/ha/api/ with a bearer token that sets allowHomeAssistant:
//
//   type: custom:gofs-card
//   url: https://files.example.com     # where go-fs is, as the browser reaches it
//   token: gofs_...                    # a token that sets allowHomeAssistant
//   title: Music                       # optional, shown while nothing plays; Music or Musik
//   language: de                       # optional, de or en; else the language of Home Assistant
//   view: speakers                     # optional, speakers or the name of a repository
//   search: false                      # optional, a search box on the tab of a repository
//   default_speaker: Küche             # optional, the rooms to play on while nothing plays
//   ignore_speakers: [Bad, "Sub*"]     # optional, rooms the card leaves out
//   full_height: false                 # optional, fill the height the dashboard gives the card
//   background_cover: false            # optional, the cover of what plays behind Speakers
//   repositories:                      # optional, by the name or title of a repository
//     music:
//       browse: artist_album           # tracks, artist, album, genre or artist_album
//
// default_speaker and ignore_speakers name rooms, a list or one name, and
// take * for any characters and ? for one, whatever their case. browse is
// how a music library is shown: every track, its artists and their tracks,
// its albums and their tracks, its genres and their tracks, or its artists,
// their albums and the albums' tracks, which is the default.
//
// Speakers controls one group of Sonos speakers, switched with the arrows
// beside the cover, or by a swipe across it, where there are several: what
// it plays, with the logo or the cover, play and pause, the previous and the
// next file of a queue go-fs plays, a bar of progress that seeks, and a
// volume that sets every room of the group to the same. A TV, line-in,
// AirPlay and Spotify are named, the TV with the format of its sound. With background_cover, the cover or the logo of what
// it plays lies zoomed and blurred behind the whole card. Below it are all
// rooms, each with its own volume and mute; ticking one has it join the
// group, and unticking it has it leave. Each radio, jellyfin and subsonic
// repository that sets homeAssistant has a tab of its own: a station, a
// track, an album, an artist or a genre chosen plays on the rooms chosen at
// the top, grouped for it, shown as tiles or as a list, tracks too, with
// their covers where they span albums. The card is as high on every tab as
// Speakers is, or as high as the dashboard lets it be with full_height, and
// what a repository holds scrolls within that height. The line at the top
// shows what plays, and the title while nothing does. The card speaks German where Home Assistant does, English otherwise.
//
// The token is part of the configuration of the dashboard, so whoever may
// edit the dashboard sees it. Give the card a token of its own that sets
// allowHomeAssistant and nothing else.

const CARD_VERSION = "7";

// STRINGS are the words of the card, in English and German; {0} and {1}
// stand for what is filled in.
const STRINGS = {
  en: {
    speakers: "Speakers", music: "Music", playOn: "Play on", refresh: "Search for speakers again",
    searching: "Searching for speakers…", listView: "List view", tileView: "Tile view",
    noSpeaker: "go-fs has found no Sonos speaker yet.", sonosOff: "Sonos is switched off in go-fs: set http.services.sonos.",
    unreachable: "go-fs cannot be reached at {0}: {1}", refused: "go-fs refuses the token: {0}", notValid: "it is not valid",
    answered: "go-fs answered {0}", stopped: "Stopped", nOfM: "{0} of {1}", quieter: "Quieter", louder: "Louder",
    previous: "Previous", next: "Next", play: "Play", pause: "Pause", stop: "Stop",
    previousGroup: "Previous group", nextGroup: "Next group", groupVolume: "Volume of every room of {0}",
    volumeOf: "Volume of {0}", mute: "Mute {0}", unmute: "Unmute {0}", alone: "Let {0} play on its own", along: "Let {0} play along",
    pickSpeaker: "Pick a speaker to play on.", noSpeakerToPlay: "go-fs has found no speaker to play on.", playingOn: "Playing on {0}.",
    search: "Search {0}", loading: "Loading…", searchingFor: "Searching…", nothingFound: "Nothing found.", noTracks: "No tracks.",
    noStations: "There are no stations yet: add them on the Radio page of go-fs.", noLibrary: "The library has no tracks yet.",
    notPlayable: "Sonos speakers do not play this kind of file", back: "Back", playAlbum: "Play album", playAll: "Play all",
    album: "{0} album", albums: "{0} albums", stations: "Stations", artists: "Artists", albumsHeading: "Albums", tracks: "Tracks",
    plays: "Plays", tv: "TV", lineIn: "Line-in", airplay: "AirPlay", spotify: "Spotify", position: "Position in {0}",
    edUrl: "Address of go-fs", edToken: "Token that sets allowHomeAssistant", edTitle: "Title, shown while nothing plays",
    edLanguage: "Language", edAuto: "As Home Assistant", edOpens: "Opens on", edFirst: "The first repository",
    edDefault: "Default speaker", edDefaultHelp: "Played on while nothing plays. * stands for any characters, ? for one.",
    edIgnore: "Ignore speakers", edIgnoreHelp: "Rooms the card leaves out, apart by commas. * and ? as above.",
    edSearch: "Show a search box on the tab of a repository",
    edFullHeight: "Fill the height the dashboard gives the card",
    edBackgroundCover: "Show the cover of what plays behind Speakers",
    edBrowse: "Show {0}", browseTracks: "Tracks", browseArtist: "By artist", browseAlbum: "By album",
    browseArtistAlbum: "By artist and album", browseGenre: "By genre",
    track: "{0} track", tracksCount: "{0} tracks", noGenres: "No track is tagged with a genre.",
  },
  de: {
    speakers: "Lautsprecher", music: "Musik", playOn: "Wiedergabe auf", refresh: "Erneut nach Lautsprechern suchen",
    searching: "Suche nach Lautsprechern…", listView: "Listenansicht", tileView: "Kachelansicht",
    noSpeaker: "go-fs hat noch keinen Sonos-Lautsprecher gefunden.", sonosOff: "Sonos ist in go-fs ausgeschaltet: setze http.services.sonos.",
    unreachable: "go-fs ist unter {0} nicht erreichbar: {1}", refused: "go-fs lehnt das Token ab: {0}", notValid: "es ist ungültig",
    answered: "go-fs antwortete {0}", stopped: "Gestoppt", nOfM: "{0} von {1}", quieter: "Leiser", louder: "Lauter",
    previous: "Zurück", next: "Weiter", play: "Wiedergabe", pause: "Pause", stop: "Stopp",
    previousGroup: "Vorherige Gruppe", nextGroup: "Nächste Gruppe", groupVolume: "Lautstärke aller Räume von {0}",
    volumeOf: "Lautstärke von {0}", mute: "{0} stummschalten", unmute: "Ton von {0} an", alone: "{0} allein spielen lassen", along: "{0} mitspielen lassen",
    pickSpeaker: "Wähle einen Lautsprecher für die Wiedergabe.", noSpeakerToPlay: "go-fs hat keinen Lautsprecher für die Wiedergabe gefunden.",
    playingOn: "Wiedergabe auf {0}.",
    search: "{0} durchsuchen", loading: "Lädt…", searchingFor: "Sucht…", nothingFound: "Nichts gefunden.", noTracks: "Keine Titel.",
    noStations: "Noch keine Sender: füge sie auf der Radio-Seite von go-fs hinzu.", noLibrary: "Die Bibliothek hat noch keine Titel.",
    notPlayable: "Sonos-Lautsprecher spielen diese Art Datei nicht ab", back: "Zurück", playAlbum: "Album abspielen", playAll: "Alle abspielen",
    album: "{0} Album", albums: "{0} Alben", stations: "Sender", artists: "Interpreten", albumsHeading: "Alben", tracks: "Titel",
    plays: "Spielt", tv: "Fernseher", lineIn: "Line-In", airplay: "AirPlay", spotify: "Spotify", position: "Position in {0}",
    edUrl: "Adresse von go-fs", edToken: "Token, das allowHomeAssistant setzt", edTitle: "Titel, gezeigt solange nichts spielt",
    edLanguage: "Sprache", edAuto: "Wie Home Assistant", edOpens: "Öffnet mit", edFirst: "Das erste Repository",
    edDefault: "Standard-Lautsprecher", edDefaultHelp: "Spielt, solange nichts spielt. * steht für beliebige Zeichen, ? für eines.",
    edIgnore: "Lautsprecher ignorieren", edIgnoreHelp: "Räume, die die Karte auslässt, durch Kommas getrennt. * und ? wie oben.",
    edSearch: "Suchfeld auf dem Tab eines Repositorys zeigen",
    edFullHeight: "Die Höhe füllen, die das Dashboard der Karte gibt",
    edBackgroundCover: "Das Cover dessen, was spielt, hinter Lautsprecher zeigen",
    edBrowse: "{0} zeigen", browseTracks: "Titel", browseArtist: "Nach Interpret", browseAlbum: "Nach Album",
    browseArtistAlbum: "Nach Interpret und Album", browseGenre: "Nach Genre",
    track: "{0} Titel", tracksCount: "{0} Titel", noGenres: "Kein Titel ist mit einem Genre getaggt.",
  },
};

// language is de or en: the one of the configuration, or else the one Home
// Assistant shows.
const language = (config, hass) => {
  const want = String((config && config.language) || (hass && ((hass.locale && hass.locale.language) || hass.language)) || "en");
  return want.toLowerCase().startsWith("de") ? "de" : "en";
};

const translate = (lang, key, ...args) =>
  String((STRINGS[lang] || STRINGS.en)[key] ?? STRINGS.en[key] ?? key).replace(/\{(\d)\}/g, (_, i) => args[Number(i)] ?? "");

const esc = (value) =>
  String(value ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);

const clock = (seconds) => {
  seconds = Math.max(0, Math.floor(seconds || 0));
  const h = Math.floor(seconds / 3600);
  const m = Math.floor(seconds / 60) % 60;
  const s = String(seconds % 60).padStart(2, "0");
  return h > 0 ? `${h}:${String(m).padStart(2, "0")}:${s}` : `${m}:${s}`;
};

// names is a list of names of the configuration, given as a list or as one
// string of names apart by commas.
const names = (value) =>
  (Array.isArray(value) ? value : String(value ?? "").split(","))
    .map((name) => String(name ?? "").trim())
    .filter(Boolean);

// BROWSE are the ways a music library is shown, the default first.
const BROWSE = ["artist_album", "artist", "album", "genre", "tracks"];

// browseMode is how the configuration shows a music library: by the id of the
// repository, or else by its title, whatever its case.
const browseMode = (config, source) => {
  const repositories = (config && config.repositories) || {};
  const key = Object.keys(repositories).find((k) => k === source.id) ||
    Object.keys(repositories).find((k) => k.toLowerCase() === String(source.title || "").toLowerCase());
  const want = key && repositories[key] ? String(repositories[key].browse || "").toLowerCase() : "";
  return BROWSE.includes(want) ? want : BROWSE[0];
};

// matcher tells whether a room is one the names mean: a whole name, whatever
// its case, where * stands for any characters and ? for one.
const matcher = (value) => {
  const patterns = names(value).map((name) => new RegExp("^" + name
    .replace(/[.+^${}()|[\]\\]/g, "\\$&")
    .replace(/\*/g, ".*")
    .replace(/\?/g, ".") + "$", "i"));
  return (room) => patterns.some((pattern) => pattern.test(room));
};

// stepVolume is the next even volume up or down from volume: 11 goes to 10
// or 12, 12 to 10 or 14.
const stepVolume = (volume, up) => volume % 2 ? volume + (up ? 1 : -1) : volume + (up ? 2 : -2);

const playing = (g) => {
  const transport = g.state && g.state.transport;
  return transport === "PLAYING" || transport === "TRANSITIONING";
};

const ICONS = {
  play: "M8 5v14l11-7z",
  pause: "M6 19h4V5H6v14zm8-14v14h4V5h-4z",
  stop: "M6 6h12v12H6z",
  next: "M6 18l8.5-6L6 6v12zM16 6v12h2V6h-2z",
  previous: "M6 6h2v12H6zm3.5 6 8.5 6V6z",
  volume: "M3 9v6h4l5 5V4L7 9H3zm13.5 3A4.5 4.5 0 0 0 14 8v8a4.5 4.5 0 0 0 2.5-4z",
  mute: "M16.5 12A4.5 4.5 0 0 0 14 8v2.18l2.45 2.45c.03-.2.05-.41.05-.63zM19 12c0 .94-.2 1.82-.54 2.64l1.51 1.51A8.8 8.8 0 0 0 21 12c0-4.28-2.99-7.86-7-8.77v2.06c2.89.86 5 3.54 5 6.71zM4.27 3 3 4.27 7.73 9H3v6h4l5 5v-6.73l4.25 4.25c-.67.52-1.42.93-2.25 1.18v2.06a8.99 8.99 0 0 0 3.69-1.81L19.73 21 21 19.73l-9-9L4.27 3zM12 4 9.91 6.09 12 8.18V4z",
  refresh: "M17.65 6.35A7.96 7.96 0 0 0 12 4a8 8 0 1 0 7.73 10h-2.08A6 6 0 1 1 12 6c1.66 0 3.14.69 4.22 1.78L13 11h7V4l-2.35 2.35z",
  radio: "M3.24 6.15C2.51 6.43 2 7.17 2 8v12a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V8c0-1.11-.89-2-2-2H8.3l8.26-3.34L15.88 1 3.24 6.15zM7 20a3 3 0 1 1 0-6 3 3 0 0 1 0 6zm13-8h-2v-2h-2v2H4V8h16v4z",
  music: "M12 3v10.55A4 4 0 1 0 14 17V7h4V3h-6z",
  tv: "M21 17H3V5h18m0-2H3a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h5v2h8v-2h5a2 2 0 0 0 2-2V5a2 2 0 0 0-2-2z",
  input: "M21 3.01H3c-1.1 0-2 .9-2 2V9h2V4.99h18v14.03H3V15H1v4.01c0 1.1.9 1.98 2 1.98h18c1.1 0 2-.88 2-1.98v-14a2 2 0 0 0-2-2zM11 16l4-4-4-4v3H1v2h10v3z",
  speaker: "M17 2H7a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V4a2 2 0 0 0-2-2zm-5 2a2 2 0 1 1 0 4 2 2 0 0 1 0-4zm0 16a5 5 0 1 1 0-10 5 5 0 0 1 0 10zm0-8a3 3 0 1 0 0 6 3 3 0 0 0 0-6z",
  back: "M20 11H7.83l5.59-5.59L12 4l-8 8 8 8 1.41-1.41L7.83 13H20v-2z",
  ungroup: "M19 13H5v-2h14v2z",
  plus: "M19 13h-6v6h-2v-6H5v-2h6V5h2v6h6v2z",
  leave: "M10.09 15.59 11.5 17l5-5-5-5-1.41 1.41L12.67 11H3v2h9.67l-2.58 2.59zM19 3H5a2 2 0 0 0-2 2v4h2V5h14v14H5v-4H3v4a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2V5a2 2 0 0 0-2-2z",
  "volume-down": "M3 9h4l5-5v16l-5-5H3V9m11 2h8v2h-8v-2z",
  "volume-up": "M3 9h4l5-5v16l-5-5H3V9m11 2h3V8h2v3h3v2h-3v3h-2v-3h-3v-2z",
  ticked: "M12 2C6.5 2 2 6.5 2 12s4.5 10 10 10 10-4.5 10-10S17.5 2 12 2m-2 15-5-5 1.41-1.41L10 14.17l7.59-7.59L19 8l-9 9z",
  unticked: "M12 20a8 8 0 1 1 0-16 8 8 0 0 1 0 16m0-18a10 10 0 1 0 0 20 10 10 0 0 0 0-20z",
  "chevron-left": "M15.41 7.41 14 6l-6 6 6 6 1.41-1.41L10.83 12z",
  "chevron-right": "M10 6 8.59 7.41 13.17 12l-4.58 4.59L10 18l6-6z",
  "view-list": "M3 14h4v-4H3v4zm0 5h4v-4H3v4zM3 9h4V5H3v4zm5 5h13v-4H8v4zm0 5h13v-4H8v4zM8 5v4h13V5H8z",
  "view-grid": "M3 11h8V3H3v8zm0 10h8v-8H3v8zm10 0h8v-8h-8v8zm0-18v8h8V3h-8z",
  search: "M15.5 14h-.79l-.28-.27A6.47 6.47 0 0 0 16 9.5 6.5 6.5 0 1 0 9.5 16c1.61 0 3.09-.59 4.23-1.57l.27.28v.79l5 4.99L20.49 19l-4.99-5zm-6 0C7.01 14 5 11.99 5 9.5S7.01 5 9.5 5 14 7.01 14 9.5 11.99 14 9.5 14z",
};

const icon = (name) => `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${ICONS[name]}"/></svg>`;

const STYLE = `
:host { display: block; }
ha-card { overflow: hidden; position: relative; isolation: isolate; }
.backdrop { position: absolute; inset: -15%; z-index: -2; pointer-events: none; background-size: cover; background-position: center;
  filter: blur(32px) saturate(1.4); opacity: 0.6; }
.backdrop.fresh { animation: gofs-fade 0.6s ease-out; }
@keyframes gofs-fade { from { opacity: 0; } }
@media (prefers-reduced-motion: reduce) { .backdrop.fresh { animation: none; } }
.backdrop-shade { position: absolute; inset: 0; z-index: -1; pointer-events: none;
  background: linear-gradient(to bottom, color-mix(in srgb, var(--card-background-color, #fff) 30%, transparent),
    color-mix(in srgb, var(--card-background-color, #fff) 70%, transparent) 45%, var(--card-background-color, #fff) 90%); }
:host([full]) { height: 100%; min-height: 0; }
ha-card.full { height: 100%; box-sizing: border-box; display: flex; flex-direction: column; }
.full .body { flex: 1; min-height: 0; display: flex; flex-direction: column; }
.full .stage-area { flex: 1; min-height: 0; }
.full .speakers-panel { position: absolute; inset: 0; overflow-y: auto; scrollbar-width: thin; }
.head { display: flex; align-items: center; gap: 8px; padding: 12px 16px 0; }
.head h1 { flex: 1; min-width: 0; margin: 0; font-size: 1.2em; font-weight: 500; color: var(--primary-text-color);
  white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.head h1 .where { margin-left: 8px; font-size: 0.75em; font-weight: 400; color: var(--secondary-text-color); }
.tabs { display: flex; gap: 8px; padding: 10px 16px 12px; border-bottom: 1px solid var(--divider-color); overflow-x: auto; scrollbar-width: thin; }
.tabs button { flex: none; white-space: nowrap; background: none; border: 1px solid var(--divider-color); border-radius: 20px;
  padding: 8px 18px; min-height: 40px; cursor: pointer; color: var(--secondary-text-color); font: inherit; font-weight: 500; }
.tabs button:hover { border-color: var(--primary-color); }
.tabs button.on { color: var(--primary-color); border-color: var(--primary-color);
  background: color-mix(in srgb, var(--primary-color) 14%, transparent); }
.body { padding: 12px 16px 16px; }
.problem { margin: 0 0 12px; padding: 8px 12px; border-radius: 6px; color: var(--error-color, #db4437);
  background: color-mix(in srgb, var(--error-color, #db4437) 12%, transparent); }
.empty { color: var(--secondary-text-color); margin: 8px 0; }
button.icon { display: inline-flex; align-items: center; justify-content: center; width: 44px; height: 44px; padding: 0;
  border: none; border-radius: 50%; background: none; color: var(--primary-text-color); cursor: pointer; }
button.icon:hover { background: color-mix(in srgb, var(--primary-text-color) 8%, transparent); }
button.icon:disabled { opacity: 0.35; cursor: default; background: none; }
button.icon.big { width: 44px; height: 44px; color: var(--primary-color); }
button.icon svg { width: 26px; height: 26px; fill: currentColor; }
button.icon.big svg { width: 30px; height: 30px; }
button.text { border: 1px solid var(--divider-color); border-radius: 18px; padding: 8px 14px; min-height: 36px; background: none; cursor: pointer;
  color: var(--primary-text-color); font: inherit; font-size: 0.9em; }
button.text:hover { border-color: var(--primary-color); }
button.text.on { border-color: var(--primary-color); color: var(--primary-color);
  background: color-mix(in srgb, var(--primary-color) 14%, transparent); }
.art { flex: none; width: 56px; height: 56px; border-radius: 8px; object-fit: cover; display: flex; align-items: center;
  justify-content: center; background: var(--secondary-background-color); color: var(--secondary-text-color); }
.art svg { width: 28px; height: 28px; fill: currentColor; }
.stage-area { position: relative; min-height: 360px; }
.speakers-panel.hidden { visibility: hidden; }
.browse-panel { position: absolute; inset: 0; display: flex; flex-direction: column; }
.browse-panel > .fixed { flex: none; }
.scroller { flex: 1; min-height: 0; overflow-y: auto; scrollbar-width: thin; }
.stage { position: relative; touch-action: pan-y; user-select: none; -webkit-user-select: none; }
button.icon.nav { position: absolute; top: 50%; transform: translateY(-50%); width: 56px; height: 72px;
  border-radius: 12px; color: var(--secondary-text-color); background: color-mix(in srgb, var(--primary-text-color) 5%, transparent); }
button.icon.nav:hover { color: var(--primary-text-color); background: color-mix(in srgb, var(--primary-text-color) 12%, transparent); }
button.icon.nav svg { width: 40px; height: 40px; }
button.icon.nav.prev { left: 0; }
button.icon.nav.next { right: 0; }
.dots { display: flex; justify-content: center; gap: 6px; margin-top: 8px; }
.dots span { width: 6px; height: 6px; border-radius: 50%; box-sizing: border-box; border: 1px solid var(--secondary-text-color); }
.dots span.plays { border-color: var(--primary-color); }
.dots span.on { background: var(--secondary-text-color); }
.dots span.on.plays { background: var(--primary-color); }
.hero { position: relative; display: flex; justify-content: center; margin: 4px 0 12px; }
.hero img, .hero .icon-art { width: min(200px, 60%); aspect-ratio: 1; object-fit: contain; border-radius: 12px; }
.hero .icon-art { display: flex; align-items: center; justify-content: center; background: var(--secondary-background-color);
  color: var(--secondary-text-color); }
.hero .icon-art svg { width: 45%; height: 45%; fill: currentColor; }
.what { text-align: center; min-width: 0; }
.what .name { color: var(--secondary-text-color); font-size: 0.85em; }
.what .title { font-weight: 500; font-size: 1.05em; color: var(--primary-text-color); }
.what .name, .what .title, .what .sub { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.what .sub { color: var(--secondary-text-color); font-size: 0.9em; }
.controls { display: flex; align-items: center; justify-content: center; gap: 12px; margin: 12px 0; }
button.icon.play { width: 64px; height: 64px; background: var(--primary-color); color: var(--text-primary-color, #fff); }
button.icon.play:hover { background: color-mix(in srgb, var(--primary-color) 85%, #000); }
button.icon.play svg { width: 34px; height: 34px; }
.seek.none, .times.none { visibility: hidden; }
input.seek { -webkit-appearance: none; appearance: none; display: block; width: 100%; height: 16px; margin: 0 0 -4px;
  padding: 0; background: none; cursor: pointer; --v: 0%; }
input.seek:disabled { cursor: default; }
input.seek::-webkit-slider-runnable-track { height: 4px; border-radius: 2px;
  background: linear-gradient(to right, var(--primary-color) var(--v), var(--divider-color) var(--v)); }
input.seek::-moz-range-track { height: 4px; border-radius: 2px;
  background: linear-gradient(to right, var(--primary-color) var(--v), var(--divider-color) var(--v)); }
input.seek::-webkit-slider-thumb { -webkit-appearance: none; width: 14px; height: 14px; margin-top: -5px; border-radius: 50%;
  background: var(--primary-color); opacity: 0; transition: opacity 0.15s; }
input.seek::-moz-range-thumb { width: 14px; height: 14px; border: none; border-radius: 50%;
  background: var(--primary-color); opacity: 0; transition: opacity 0.15s; }
input.seek:not(:disabled):hover::-webkit-slider-thumb, input.seek:focus-visible::-webkit-slider-thumb,
  input.seek.held::-webkit-slider-thumb { opacity: 1; }
input.seek:not(:disabled):hover::-moz-range-thumb, input.seek:focus-visible::-moz-range-thumb,
  input.seek.held::-moz-range-thumb { opacity: 1; }
input.seek:focus-visible { outline: none; }
.times { display: flex; justify-content: space-between; color: var(--secondary-text-color); font-size: 0.75em; }
input.bar { -webkit-appearance: none; appearance: none; display: block; width: 100%; height: 48px; margin: 0; border-radius: 12px;
  cursor: pointer; --fill: var(--primary-color);
  background: linear-gradient(to right, var(--fill) var(--v), color-mix(in srgb, var(--primary-text-color) 7%, transparent) var(--v)); }
input.bar::-webkit-slider-runnable-track { height: 48px; background: none; }
input.bar::-webkit-slider-thumb { -webkit-appearance: none; width: 4px; height: 24px; margin-top: 12px; border-radius: 2px;
  background: #fff; box-shadow: 0 0 0 6px transparent; }
input.bar::-moz-range-track { height: 48px; background: none; }
input.bar::-moz-range-thumb { width: 4px; height: 24px; border: none; border-radius: 2px; background: #fff; }
input.bar:focus-visible { outline: 2px solid var(--primary-color); outline-offset: 2px; }
.scale { position: relative; height: 1.4em; margin-top: 4px; color: var(--secondary-text-color); font-size: 0.85em; }
.scale span { position: absolute; top: 0; }
.scale .lo { left: 0; }
.scale .hi { right: 0; }
.scale .at { transform: translateX(-50%); font-weight: 700; color: var(--primary-text-color); }
.members { margin-top: 16px; border-top: 1px solid var(--divider-color); padding-top: 8px; }
.member { display: flex; align-items: center; gap: 8px; padding: 6px 0; }
.member .tick { flex: none; display: inline-flex; width: 44px; height: 44px; padding: 0; align-items: center; justify-content: center;
  border: none; background: none; cursor: pointer; color: var(--secondary-text-color); border-radius: 50%; }
.member .tick svg { width: 28px; height: 28px; fill: currentColor; }
.member .tick[aria-pressed="true"] { color: var(--primary-text-color); }
.member .tick:disabled { cursor: default; opacity: 0.6; }
.member .col { flex: 1; min-width: 0; }
.member .label { color: var(--secondary-text-color); font-size: 0.9em; margin: 0 0 4px 48px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.member .line { display: flex; align-items: center; gap: 4px; }
.member .line input.bar { flex: 1; width: auto; }
.member.lead input.bar { --fill: var(--accent-color, #ff9800); }
.member .n { flex: none; width: 3em; text-align: right; color: var(--secondary-text-color); font-weight: 700; font-size: 0.9em; align-self: flex-end;
  line-height: 48px; }
select { font: inherit; padding: 4px 8px; border-radius: 6px; border: 1px solid var(--divider-color);
  background: var(--card-background-color); color: var(--primary-text-color); }
.target { display: flex; align-items: center; gap: 8px; margin-bottom: 12px; color: var(--secondary-text-color); }
.target > span { flex: none; }
.picks { flex: 1; min-width: 0; display: flex; flex-wrap: nowrap; gap: 6px; overflow-x: auto; padding: 2px 0; scrollbar-width: thin; }
.picks button { flex: none; white-space: nowrap; }
.searchbar { display: flex; align-items: center; gap: 4px; margin-bottom: 12px; }
.searchbar input { flex: 1; font: inherit; padding: 6px 10px; border-radius: 6px; border: 1px solid var(--divider-color);
  background: var(--card-background-color); color: var(--primary-text-color); }
.crumbs { display: flex; align-items: center; gap: 4px; margin-bottom: 8px; color: var(--secondary-text-color); }
.crumbs .here { color: var(--primary-text-color); font-weight: 500; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.tiles { display: grid; grid-template-columns: repeat(auto-fill, minmax(96px, 1fr)); gap: 10px; }
.tile { display: flex; flex-direction: column; gap: 4px; border: none; background: none; padding: 0; cursor: pointer; text-align: left;
  color: var(--primary-text-color); font: inherit; min-width: 0; }
.tile .art { width: 100%; height: auto; aspect-ratio: 1; box-sizing: border-box; padding: 4px; object-fit: contain;
  border: 1px solid var(--divider-color); }
.tile .art svg { width: 40%; height: 40%; }
.tile .label { font-size: 0.85em; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.tile .sub { font-size: 0.75em; color: var(--secondary-text-color); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.tile:hover .art, .tile:focus-visible .art { border-color: var(--primary-color); }
.tile:focus-visible { outline: none; }
.tile.off { cursor: default; opacity: 0.45; }
.tile.off:hover .art { border-color: var(--divider-color); }
.art.num { font-size: 1.6em; font-weight: 500; color: var(--secondary-text-color); }
.crumbs .art { width: 40px; height: 40px; }
.list { list-style: none; margin: 0; padding: 0; }
.list li { display: flex; align-items: center; gap: 10px; padding: 6px 4px; min-height: 36px; border-radius: 6px; cursor: pointer; }
.list li:hover { background: color-mix(in srgb, var(--primary-text-color) 6%, transparent); }
.list li.off { cursor: default; opacity: 0.45; }
.list .no { width: 2em; text-align: right; color: var(--secondary-text-color); font-size: 0.85em; }
.list .label { flex: 1; min-width: 0; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; color: var(--primary-text-color); }
.list .len { color: var(--secondary-text-color); font-size: 0.85em; }
.list .art { width: 44px; height: 44px; box-sizing: border-box; padding: 2px; object-fit: contain; border: 1px solid var(--divider-color); }
.list .art svg { width: 24px; height: 24px; }
.list .label .sub { margin-left: 8px; color: var(--secondary-text-color); font-size: 0.85em; }
h2 { font-size: 0.95em; font-weight: 500; margin: 12px 0 6px; color: var(--secondary-text-color); }
.toast { margin-top: 8px; color: var(--secondary-text-color); font-size: 0.9em; min-height: 1.2em; }
`;

class GofsCard extends HTMLElement {
  static getStubConfig() {
    return { url: "https://files.example.com", token: "gofs_" };
  }

  static getConfigElement() {
    return document.createElement("gofs-card-editor");
  }

  constructor() {
    super();
    this.attachShadow({ mode: "open" });
    this._view = "speakers"; // speakers, or the id of a repository
    this._viewChosen = false; // the view of the configuration has been taken
    this._groups = [];
    this._sources = [];
    this._problem = "";
    this._toast = "";
    this._images = new Map();
    this._browse = null; // { source, path: [{kind, id, name}] }
    this._items = null;
    this._query = "";
    this._busy = false; // a slider is held
    this._selected = new Set(); // the rooms to play on
    this._preselect = false; // the rooms are to be chosen for a repository opened
    this._active = ""; // the group Speakers controls
    this._activeRoom = ""; // a speaker of it, which it is found by once it is regrouped
    this._layout = "tiles"; // how a repository is shown: tiles or list
    try {
      this._layout = window.localStorage.getItem("gofs-card-layout") === "list" ? "list" : "tiles";
    } catch (e) {
      // without storage the card shows tiles
    }
  }

  // t is the words of key in the language of the card.
  _t(key, ...args) {
    return translate(language(this._config, this._hass), key, ...args);
  }

  setConfig(config) {
    if (!config || !config.url) {
      throw new Error("Set url: where go-fs is, such as https://files.example.com");
    }
    if (!config.token) {
      throw new Error("Set token: a bearer token of go-fs that sets allowHomeAssistant");
    }
    const changed = !this._config || this._config.url !== config.url || this._config.token !== config.token;
    const viewChanged = !this._config || this._config.view !== config.view;
    const modeChanged = !!this._source() && browseMode(this._config, this._source()) !== browseMode(config, this._source());
    this._config = config;
    this.toggleAttribute("full", config.full_height === true);
    this._base = String(config.url).replace(/\/+$/, "");
    this._ignored = matcher(config.ignore_speakers);
    this._default = matcher(config.default_speaker);
    if (changed) {
      this._images.forEach((url) => URL.revokeObjectURL(url));
      this._images.clear();
      this._sources = [];
      this._groups = [];
      this._polled = false;
      this._viewChosen = false;
      this._openTab("speakers", true);
      if (this.isConnected) {
        this._start();
      }
    } else if (viewChanged) {
      this._viewChosen = false;
      this._chooseView();
    } else if (modeChanged) {
      // the library is shown otherwise from its top
      this._browse.path = [];
      this._items = null;
    }
    if (!this._config.search && this._query) {
      this._query = "";
      this._results = null;
    }
    this._render();
  }

  set hass(hass) {
    const before = language(this._config, this._hass);
    this._hass = hass;
    if (this._config && language(this._config, hass) !== before) {
      this._render();
    }
  }

  getCardSize() {
    return 6;
  }

  connectedCallback() {
    this._start();
    window.clearInterval(this._ticker);
    this._ticker = window.setInterval(() => this._tick(), 1000);
    this._visible = () => {
      if (document.visibilityState === "visible") {
        this._poll();
      }
    };
    document.addEventListener("visibilitychange", this._visible);
  }

  disconnectedCallback() {
    window.clearTimeout(this._timer);
    this._timer = null;
    window.clearInterval(this._ticker);
    this._ticker = null;
    document.removeEventListener("visibilitychange", this._visible);
  }

  // --- talking to go-fs --------------------------------------------------

  async _call(op, body) {
    const options = { headers: { Authorization: "Bearer " + this._config.token } };
    if (body !== undefined) {
      options.method = "POST";
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    let res;
    try {
      res = await fetch(this._base + "/.go-fs/ha/api/" + op, options);
    } catch (e) {
      throw new Error(this._t("unreachable", this._base, e.message));
    }
    if (!res.ok) {
      const text = (await res.text()).trim();
      if (res.status === 401) {
        throw new Error(this._t("refused", text || this._t("notValid")));
      }
      throw new Error(text || this._t("answered", res.status));
    }
    if (res.status === 204) {
      return null;
    }
    const type = res.headers.get("Content-Type") || "";
    return type.includes("json") ? res.json() : res.blob();
  }

  // image is an object URL of an image of the API, which needs the token, so
  // it is fetched rather than linked; null until it has arrived.
  _image(op) {
    if (this._images.has(op)) {
      return this._images.get(op);
    }
    this._images.set(op, null);
    this._call(op).then((blob) => {
      if (blob instanceof Blob) {
        this._images.set(op, URL.createObjectURL(blob));
        this._render();
      }
    }, () => {
      // asked for again as the card is drawn next
      this._images.delete(op);
    });
    return null;
  }

  async _start() {
    window.clearTimeout(this._timer);
    try {
      const info = await this._call("info");
      this._sources = info.sources || [];
      this._sonos = info.sonos;
      this._problem = info.sonos ? "" : this._t("sonosOff");
    } catch (e) {
      this._problem = e.message;
      this._render();
      this._timer = window.setTimeout(() => this._start(), 15000);
      return;
    }
    if (this._source()) {
      // the repository may have changed since
      const source = this._sources.find((s) => s.id === this._view);
      this._browse.source = source || this._browse.source;
    }
    if (!this._viewChosen) {
      this._chooseView();
    } else if (this._view !== "speakers" && !this._source()) {
      this._openTab("speakers", true);
    }
    this._render();
    this._poll();
  }

  async _poll() {
    window.clearTimeout(this._timer);
    if (!this.isConnected || !this._sonos) {
      return;
    }
    const before = this._signature();
    const problem = this._problem;
    try {
      const view = await this._call("speakers");
      const at = Date.now();
      this._groups = (view.groups || []).map((g) => ({ ...g, at }));
      this._polled = true;
      if (this._problem && this._problem !== this._t("sonosOff")) {
        this._problem = "";
      }
    } catch (e) {
      this._problem = e.message;
    }
    // a repository shows the rooms only in its row of where to play, so it is
    // drawn again only when they changed, which keeps the search typed and
    // the place scrolled to
    const changed = this._view === "speakers" || this._signature() !== before || this._problem !== problem;
    if (!this._busy && changed) {
      this._render();
    } else {
      // the line at the top follows what plays, without drawing the rest
      const head = this.shadowRoot.querySelector(".head h1");
      if (head) {
        head.innerHTML = this._headHTML();
      }
    }
    if (document.visibilityState === "visible") {
      this._timer = window.setTimeout(() => this._poll(), 3000);
    }
  }

  // signature is what a repository shows of the groups: their rooms, and
  // whether they play, which the rooms chosen may follow.
  _signature() {
    return this._groups.map((g) => g.id + "\u0000" + (playing(g) ? "1" : "0") + "\u0000" +
      this._rooms(g).map((m) => m.room).join("\u0000")).join("\u0001");
  }

  async _act(op, body, done) {
    try {
      const answer = await this._call(op, body);
      this._toast = done || "";
      if (answer && answer.failed) {
        this._toast = answer.failed.join(" ");
      }
    } catch (e) {
      this._toast = e.message;
    }
    this._render();
    this._poll();
  }

  // --- the rooms ---------------------------------------------------------

  // rooms are the rooms of a group the card shows, without those ignored.
  _rooms(g) {
    return (g.members || []).filter((m) => !this._ignored(m.room));
  }

  // groups are the groups with a room the card shows.
  _shownGroups() {
    return this._groups.filter((g) => this._rooms(g).length > 0);
  }

  // groupName is the name of a group by the rooms the card shows of it.
  _groupName(g) {
    const rooms = this._rooms(g);
    if (rooms.length === (g.members || []).length) {
      return g.name;
    }
    const lead = rooms.find((m) => m.uuid === g.coordinator) || rooms[0];
    return lead.room + (rooms.length > 1 ? ` + ${rooms.length - 1}` : "");
  }

  // allRooms is every room the card shows, with its group.
  _allRooms() {
    return this._groups.flatMap((g) => this._rooms(g).map((m) => ({ room: m.room, uuid: m.uuid, group: g })));
  }

  // choose picks the rooms to play on as a repository is opened: those of
  // the group that plays, or else those of default_speaker.
  _choose() {
    if (!this._preselect || !this._polled || this._groups.length === 0) {
      return;
    }
    this._preselect = false;
    const busy = this._shownGroups().find(playing);
    const rooms = busy ? this._rooms(busy) : this._allRooms().filter((r) => this._default(r.room));
    this._selected = new Set(rooms.map((r) => r.room));
  }

  // --- views -------------------------------------------------------------

  // source is the repository whose tab is open, null on Speakers.
  _source() {
    return this._browse ? this._browse.source : null;
  }

  // chooseView opens the view of the configuration once the repositories are
  // known: speakers, the id or the title of a repository, or browse for the
  // first one.
  _chooseView() {
    if (this._sources.length === 0 && !this._polled && this._sonos === undefined) {
      return;
    }
    this._viewChosen = true;
    const want = String(this._config.view || "speakers");
    let source = this._sources.find((s) => s.id === want) ||
      this._sources.find((s) => String(s.title).toLowerCase() === want.toLowerCase());
    if (!source && want === "browse") {
      source = this._sources[0];
    }
    this._openTab(source ? source.id : "speakers", true);
  }

  _openTab(view, quiet) {
    const source = this._sources.find((s) => s.id === view);
    this._view = source ? source.id : "speakers";
    this._browse = source ? { source, path: [] } : null;
    this._items = null;
    this._query = "";
    this._results = null;
    this._preselect = !!source;
    if (!quiet) {
      this._toast = "";
      this._render();
    }
  }

  // --- what is drawn -----------------------------------------------------

  _render() {
    if (!this._config) {
      return;
    }
    // where the card was scrolled to is kept while it shows the same place,
    // as it is drawn again for an image that arrived or a poll
    const place = this._view + "\u0000" + this._place() + "\u0000" + this._query + "\u0000" + this._layout;
    const same = place === this._drawn;
    const picks = this.shadowRoot.querySelector(".picks");
    const scroller = this.shadowRoot.querySelector(".scroller");
    const left = same && picks ? picks.scrollLeft : 0;
    const top = same && scroller ? scroller.scrollTop : 0;
    this._drawn = place;
    const tabs = [{ id: "speakers", title: this._t("speakers") }, ...this._sources];
    const browsing = !!this._source();
    const layout = browsing ? `<button class="icon" data-do="layout" title="${this._t(this._layout === "list" ? "tileView" : "listView")}">
      ${icon(this._layout === "list" ? "view-grid" : "view-list")}</button>` : "";
    // Speakers is always drawn, and hidden on the tab of a repository, so the
    // card is as high on every tab: a repository scrolls within that height
    this.shadowRoot.innerHTML = `
      <style>${STYLE}</style>
      <ha-card class="${this._config.full_height === true ? "full" : ""}">
        ${this._backdropHTML()}
        <div class="head"><h1>${this._headHTML()}</h1>${layout}
          <button class="icon" data-do="refresh" title="${this._t("refresh")}">${icon("refresh")}</button></div>
        <div class="tabs" role="tablist">
          ${tabs.map((t) => `<button role="tab" data-tab="${esc(t.id)}" class="${this._view === t.id ? "on" : ""}"
            aria-selected="${this._view === t.id}">${esc(t.title)}</button>`).join("")}
        </div>
        <div class="body">
          ${this._problem ? `<p class="problem">${esc(this._problem)}</p>` : ""}
          <div class="stage-area">
            <div class="speakers-panel ${browsing ? "hidden" : ""}" ${browsing ? "inert" : ""}>${this._speakersHTML()}</div>
            ${browsing ? `<div class="browse-panel">${this._browseHTML()}</div>` : ""}
          </div>
          <div class="toast">${esc(this._toast)}</div>
        </div>
      </ha-card>`;
    const again = this.shadowRoot.querySelector(".picks");
    if (again && left) {
      again.scrollLeft = left;
    }
    const scrollerAgain = this.shadowRoot.querySelector(".scroller");
    if (scrollerAgain && top) {
      scrollerAgain.scrollTop = top;
    }
    this._wire();
  }

  // headHTML is the line at the top: what plays, on the group Speakers
  // controls if it plays, or else on the first that does, with the rooms it
  // plays in; the title where nothing plays.
  _headHTML() {
    const active = this._shownGroups().length > 0 ? this._activeGroup() : null;
    const g = active && playing(active) ? active : this._shownGroups().find(playing);
    const now = g ? this._nowPlaying(g) : null;
    if (!now || !now.title) {
      return esc(this._config.title || this._t("music"));
    }
    const line = now.title + (g.station && now.sub ? " – " + now.sub : "");
    return `${esc(line)}<span class="where">${esc(this._groupName(g))}</span>`;
  }

  // nowPlaying is what a group plays: its title, and below it what the
  // station says it plays or the place in the queue.
  _nowPlaying(g) {
    const st = g.state || {};
    const session = g.session && (g.session.state === "playing" || g.session.state === "paused") ? g.session : null;
    const source = st.source || "";
    let title = st.title || (session ? session.title || session.name : "");
    if (!title && (source === "tv" || source === "line-in")) {
      title = this._t(source === "tv" ? "tv" : "lineIn");
    }
    let sub = "";
    if (g.station || source === "radio") {
      sub = st.stream || "";
    } else if (session) {
      sub = this._t("nOfM", session.index + 1, session.files);
    } else if (source === "tv") {
      sub = st.input || "";
    } else {
      sub = [st.artist, st.album].filter(Boolean).join(" – ");
    }
    return { title, sub };
  }

  // position is how far into what it plays a group is now: as far as it
  // said when it was last asked, and on since while it plays.
  _position(g) {
    const st = g.state || {};
    let position = st.position || 0;
    if (st.transport === "PLAYING" && g.at) {
      position += (Date.now() - g.at) / 1000;
    }
    return st.duration > 0 ? Math.min(position, st.duration) : position;
  }

  // seekable says the group can be told to go to a point of what it plays:
  // of a file whose length it knows, and not of a station, a TV or line-in.
  _seekable(g) {
    const st = g.state || {};
    return st.duration > 0 && !g.station && !["radio", "tv", "line-in"].includes(st.source || "");
  }

  // tick moves the bar of progress of the group Speakers shows on, each
  // second between two answers of go-fs, without drawing the card again.
  _tick() {
    if (this._busy || this._view !== "speakers" || !this.shadowRoot) {
      return;
    }
    const main = this.shadowRoot.querySelector(".main[data-group]");
    const g = main && this._groups.find((o) => o.id === main.dataset.group);
    const st = g && g.state;
    if (!st || st.transport !== "PLAYING" || !(st.duration > 0)) {
      return;
    }
    const position = this._position(g);
    const seek = main.querySelector("input.seek");
    if (seek) {
      seek.value = String(Math.floor(position));
      seek.style.setProperty("--v", (100 * position) / st.duration + "%");
    }
    const at = main.querySelector(".times span");
    if (at) {
      at.textContent = clock(position);
    }
  }

  // activeGroup is the group Speakers controls: the one its speaker plays
  // in now, which follows it as rooms join and leave, or the one picked, or
  // else the one that plays, the one of default_speaker, or the first.
  _activeGroup() {
    const groups = this._shownGroups();
    if (groups.length === 0) {
      return null;
    }
    const has = (g, uuid) => (g.members || []).some((m) => m.uuid === uuid);
    const g = (this._activeRoom ? groups.find((o) => has(o, this._activeRoom)) : null) ||
      groups.find((o) => o.id === this._active) ||
      groups.find(playing) ||
      groups.find((o) => this._rooms(o).some((m) => this._default(m.room))) ||
      groups[0];
    this._active = g.id;
    if (!has(g, this._activeRoom)) {
      this._activeRoom = this._rooms(g)[0].uuid;
    }
    return g;
  }

  // loudest is the volume of the loudest speaker of a group, which the
  // bar of the group shows.
  _loudest(g) {
    return Math.max(0, ...(g.members || []).map((m) => m.volume || 0));
  }

  _speakersHTML() {
    if (!this._sonos) {
      return "";
    }
    const groups = this._shownGroups();
    if (groups.length === 0) {
      return `<p class="empty">${this._t("noSpeaker")}</p>`;
    }
    const g = this._activeGroup();
    return this._mainHTML(g, groups) + this._membersHTML(g);
  }

  // switchGroup has Speakers control the group step after the one it does,
  // round the groups shown.
  _switchGroup(step) {
    const groups = this._shownGroups();
    if (groups.length < 2) {
      return;
    }
    const at = Math.max(0, groups.findIndex((o) => o.id === this._active));
    const g = groups[(at + step + groups.length) % groups.length];
    this._active = g.id;
    this._activeRoom = this._rooms(g)[0].uuid;
    this._toast = "";
    this._render();
  }

  // artURL is the image of what a group plays, the logo of its station or
  // the cover of its album; null while it has none or it has not arrived.
  _artURL(g) {
    if (!g || !g.art) {
      return null;
    }
    const source = encodeURIComponent(g.art.source);
    const id = encodeURIComponent(g.art.id);
    return this._image(g.art.kind === "logo" ? `logo?source=${source}&id=${id}&v=${g.art.v || 0}` : `cover?source=${source}&id=${id}`);
  }

  // backdropHTML is the image of what the group Speakers controls plays,
  // zoomed and blurred behind the whole card, with background_cover. It
  // fades in only as it changes, not each time the card is drawn again.
  _backdropHTML() {
    const groups = this._sonos && !this._source() && this._config.background_cover === true ? this._shownGroups() : [];
    const art = groups.length > 0 ? this._artURL(this._activeGroup()) : null;
    const fresh = !!art && art !== this._backdropDrawn;
    this._backdropDrawn = art;
    return art ? `<div class="backdrop ${fresh ? "fresh" : ""}" style="background-image:url('${art}')" aria-hidden="true"></div>
      <div class="backdrop-shade" aria-hidden="true"></div>` : "";
  }

  _mainHTML(g, groups) {
    const st = g.state || {};
    const session = g.session && (g.session.state === "playing" || g.session.state === "paused") ? g.session : null;
    const plays = playing(g);
    const now = this._nowPlaying(g);
    const title = now.title || (st.transport === "STOPPED" ? this._t("stopped") : "");
    const sub = now.sub;
    const position = this._position(g);
    const progress = st.duration > 0 ? Math.min(100, (100 * position) / st.duration) : 0;
    const art = this._artURL(g);
    const center = plays ? (g.station ? "stop" : "pause") : "resume";
    const volume = this._loudest(g);
    const name = this._groupName(g);
    const via = st.source === "airplay" || st.source === "spotify" ? this._t(st.source) : "";
    const still = st.source === "tv" ? "tv" : st.source === "line-in" ? "input" : g.station ? "radio" : "speaker";
    const several = groups.length > 1;
    // the place of the bar of progress is kept while nothing has one, so
    // Speakers is as high whatever plays
    const timed = st.duration > 0;
    return `
      <div class="main" data-group="${esc(g.id)}">
        <div class="stage">
          <div class="hero">${art ? `<img src="${art}" alt="" draggable="false">` : `<div class="icon-art">${icon(still)}</div>`}
            ${several ? `<button class="icon nav prev" data-nav="-1" title="${this._t("previousGroup")}">${icon("chevron-left")}</button>
              <button class="icon nav next" data-nav="1" title="${this._t("nextGroup")}">${icon("chevron-right")}</button>` : ""}</div>
          <div class="what">
            <div class="name">${esc(name)}${via ? " · " + esc(via) : ""}</div>
            <div class="title">${esc(title) || "&nbsp;"}</div>
            <div class="sub">${esc(sub) || "&nbsp;"}</div>
          </div>
          ${several ? `<div class="dots" aria-hidden="true">${groups.map((o) =>
            `<span class="${o.id === g.id ? "on" : ""} ${playing(o) ? "plays" : ""}" title="${esc(this._groupName(o))}"></span>`).join("")}</div>` : ""}
        </div>
        ${g.error ? `<p class="problem">${esc(g.error)}</p>` : ""}
        <input type="range" class="seek ${timed ? "" : "none"}" min="0" max="${timed ? st.duration : 1}" step="1"
          value="${timed ? Math.floor(position) : 0}" style="--v:${progress}%" data-do="seek"
          aria-label="${esc(this._t("position", title || name))}" ${this._seekable(g) ? "" : "disabled"}>
        <div class="times ${timed ? "" : "none"}"><span>${timed ? clock(position) : "&nbsp;"}</span><span>${timed ? clock(st.duration) : ""}</span></div>
        <div class="controls">
          <button class="icon" data-do="volume-down" title="${this._t("quieter")}">${icon("volume-down")}</button>
          <button class="icon" data-do="previous" title="${this._t("previous")}" ${session && session.index > 0 ? "" : "disabled"}>${icon("previous")}</button>
          <button class="icon play" data-do="${center}" title="${this._t(center === "resume" ? "play" : center)}">${icon(center === "resume" ? "play" : center)}</button>
          <button class="icon" data-do="next" title="${this._t("next")}" ${session && session.index < session.files - 1 ? "" : "disabled"}>${icon("next")}</button>
          <button class="icon" data-do="volume-up" title="${this._t("louder")}">${icon("volume-up")}</button>
        </div>
        <input type="range" class="bar" min="0" max="100" value="${volume}" style="--v:${volume}%" data-do="group-volume"
          aria-label="${esc(this._t("groupVolume", name))}">
        <div class="scale">${this._scaleHTML(volume)}</div>
      </div>`;
  }

  // scale is what is written under the bar of the group: 0%, the volume
  // under the thumb, and 100%, the ends left out where the volume is near.
  _scaleHTML(volume) {
    return `${volume > 10 ? `<span class="lo">0%</span>` : ""}
      <span class="at" style="left:${Math.min(96, Math.max(4, volume))}%">${volume}%</span>
      ${volume < 88 ? `<span class="hi">100%</span>` : ""}`;
  }

  // members are every room shown, ticked where it plays in the group
  // Speakers controls; ticking one has it join the group, and unticking it
  // has it leave.
  _membersHTML(active) {
    return `<div class="members">${this._allRooms().map((r) => {
      const m = r.group.members.find((x) => x.uuid === r.uuid);
      const ticked = r.group.id === active.id;
      const alone = ticked && active.members.length <= 1;
      const lead = ticked && r.uuid === active.coordinator;
      const volume = m.volume || 0;
      return `
        <div class="member ${lead ? "lead" : ""}" data-speaker="${esc(r.uuid)}">
          <button class="tick" data-do="tick" aria-pressed="${ticked}" ${alone ? "disabled" : ""}
            title="${alone ? "" : esc(this._t(ticked ? "alone" : "along", r.room))}">${icon(ticked ? "ticked" : "unticked")}</button>
          <div class="col">
            <div class="label" title="${esc(m.model || "")}">${esc(r.room)}</div>
            <div class="line">
              <button class="icon" data-do="speaker-mute" data-muted="${m.muted ? "0" : "1"}" title="${esc(this._t(m.muted ? "unmute" : "mute", r.room))}">${icon(m.muted ? "mute" : "volume")}</button>
              <input type="range" class="bar" min="0" max="100" value="${volume}" style="--v:${volume}%" data-do="speaker-volume"
                aria-label="${esc(this._t("volumeOf", r.room))}">
            </div>
          </div>
          <span class="n">${volume}%</span>
        </div>`;
    }).join("")}</div>`;
  }

  // setAll gives every speaker of a group the same volume, which the bar of
  // the group then shows; until it moves, each keeps its own.
  async _setAll(g, volume) {
    volume = Math.max(0, Math.min(100, Math.round(volume)));
    const members = g.members || [];
    members.forEach((m) => { m.volume = volume; });
    this._render();
    const answers = await Promise.allSettled(members.map((m) => this._call("speaker-volume", { speaker: m.uuid, volume })));
    const failed = answers.filter((a) => a.status === "rejected").map((a) => a.reason.message);
    this._toast = failed.length > 0 ? failed[0] : "";
    this._render();
    this._poll();
  }

  _targetHTML() {
    if (!this._sonos) {
      return "";
    }
    this._choose();
    const rooms = this._allRooms();
    if (rooms.length === 0) {
      return this._polled ? `<p class="empty">${this._t("noSpeaker")}</p>` : "";
    }
    return `<div class="target"><span>${this._t("playOn")}</span>
      <div class="picks" role="group" aria-label="${this._t("playOn")}">
        ${rooms.map((r) => {
          const on = this._selected.has(r.room);
          return `<button class="text ${on ? "on" : ""}" data-room="${esc(r.room)}" aria-pressed="${on}">${esc(r.room)}</button>`;
        }).join("")}
      </div></div>`;
  }

  _browseHTML() {
    const b = this._browse;
    const search = this._config.search ? `<div class="searchbar"><input type="search" placeholder="${esc(this._t("search", b.source.title))}"
      value="${esc(this._query)}" data-do="search" aria-label="${esc(this._t("search", b.source.title))}"></div>` : "";
    let content;
    if (this._query) {
      content = this._searchHTML();
    } else if (!this._items) {
      this._load();
      content = `<p class="empty">${this._t("loading")}</p>`;
    } else if (this._items.error) {
      content = `<p class="problem">${esc(this._items.error)}</p>`;
    } else {
      content = b.source.type === "radio" ? this._stationsHTML(b.source, this._items.stations) : this._libraryHTML();
    }
    // where to play and the search stay, what is browsed scrolls below them
    return `<div class="fixed">${this._targetHTML()}${search}</div><div class="scroller">${content}</div>`;
  }

  _stationsHTML(source, stations) {
    if (!stations || stations.length === 0) {
      return `<p class="empty">${this._t("noStations")}</p>`;
    }
    return this._itemsHTML(stations.map((s) => this._stationItem(source.id, s)));
  }

  // stationItem is a station as itemsHTML shows it.
  _stationItem(source, s) {
    return {
      attrs: `data-play="station" data-source="${esc(source)}" data-id="${esc(s.id)}" title="${esc(s.name)}"`,
      art: s.logo ? this._image(`logo?source=${encodeURIComponent(source)}&id=${encodeURIComponent(s.id)}&v=${s.modified}`) : null,
      icon: "radio",
      label: s.name,
    };
  }

  // itemsHTML shows stations, artists, albums, genres or tracks as tiles or
  // as a list, as chosen at the top: each with its attributes, its image or
  // icon, or else its number, its name, what is written under it, and its
  // length. One that is off is greyed out and does nothing.
  _itemsHTML(items) {
    const pictured = (it) => !!(it.art || it.icon);
    const art = (it) => it.art ? `<img class="art" src="${it.art}" alt="">`
      : it.icon ? `<div class="art">${icon(it.icon)}</div>` : `<div class="art num">${esc(it.no)}</div>`;
    const attrs = (it) => it.off ? `aria-disabled="true" title="${esc(this._t("notPlayable"))}"` : it.attrs;
    if (this._layout === "list") {
      return `<ul class="list">${items.map((it) => `<li class="${it.off ? "off" : ""}" ${attrs(it)}>
        ${pictured(it) ? art(it) : `<span class="no">${esc(it.no)}</span>`}
        <span class="label">${esc(it.label)}${it.sub ? `<span class="sub">${esc(it.sub)}</span>` : ""}</span>
        ${it.len ? `<span class="len">${esc(it.len)}</span>` : ""}</li>`).join("")}</ul>`;
    }
    // a tile without a line of its own under it shows the length there
    return `<div class="tiles">${items.map((it) => {
      const sub = it.sub !== undefined ? it.sub : it.len;
      return `<button class="tile ${it.off ? "off" : ""}" ${attrs(it)}>${art(it)}
        <span class="label">${esc(it.label)}</span>${sub !== undefined ? `<span class="sub">${esc(sub) || "&nbsp;"}</span>` : ""}</button>`;
    }).join("")}</div>`;
  }

  _cover(source, id) {
    return id ? this._image(`cover?source=${encodeURIComponent(source)}&id=${encodeURIComponent(id)}`) : null;
  }

  _libraryHTML() {
    const b = this._browse;
    const here = b.path[b.path.length - 1];
    const items = this._items;
    // an album shows its cover once, beside its name, and its tracks their
    // numbers
    const first = here && here.kind === "album" && items.tracks && items.tracks[0];
    const cover = first ? this._cover(b.source.id, first.cover) : null;
    const crumbs = b.path.length > 0 ? `<div class="crumbs">
      <button class="icon" data-do="back" title="${this._t("back")}">${icon("back")}</button>
      ${cover ? `<img class="art" src="${cover}" alt="">` : ""}
      <span class="here">${esc(here.name)}</span>
      ${here.kind === "album" ? `<button class="text" data-play="album" data-source="${esc(b.source.id)}" data-id="${esc(here.id)}">${this._t("playAlbum")}</button>` : ""}
      ${here.kind === "artist" || here.kind === "genre" ? `<button class="text" data-play="${here.kind}" data-source="${esc(b.source.id)}" data-id="${esc(here.id)}">${this._t("playAll")}</button>` : ""}
    </div>` : "";
    if (items.artists) {
      if (items.artists.length === 0) {
        return `<p class="empty">${this._t("noLibrary")}</p>`;
      }
      return crumbs + this._itemsHTML(items.artists.map((a) => ({
        attrs: `data-open="artist" data-id="${esc(a.id)}" data-name="${esc(a.name)}"`,
        art: this._cover(b.source.id, a.cover), icon: "music", label: a.name,
        sub: this._t(a.albums === 1 ? "album" : "albums", a.albums),
      })));
    }
    if (items.genres) {
      if (items.genres.length === 0) {
        return `<p class="empty">${this._t("noGenres")}</p>`;
      }
      return this._itemsHTML(items.genres.map((g) => ({
        attrs: `data-open="genre" data-id="${esc(g.id)}" data-name="${esc(g.name)}"`,
        art: this._cover(b.source.id, g.cover), icon: "music", label: g.name,
        sub: this._t(g.tracks === 1 ? "track" : "tracksCount", g.tracks),
      })));
    }
    // where the albums are those of the whole library, each shows its artist
    if (items.albums) {
      if (items.albums.length === 0 && !here) {
        return `<p class="empty">${this._t("noLibrary")}</p>`;
      }
      return crumbs + this._itemsHTML(items.albums.map((a) => ({
        attrs: `data-open="album" data-id="${esc(a.id)}" data-name="${esc(a.name)}"`,
        art: this._cover(b.source.id, a.cover), icon: "music", label: a.name,
        sub: here ? String(a.year || "") : [a.artist, a.year].filter(Boolean).join(" · "),
      })));
    }
    const tracks = items.tracks || [];
    if (tracks.length === 0 && !here) {
      return `<p class="empty">${this._t("noLibrary")}</p>`;
    }
    // the tracks of an artist, a genre or the whole library span albums, so
    // each shows its cover, its artist and its album
    return crumbs + this._tracksHTML(b.source.id, tracks, !here || here.kind !== "album");
  }

  _tracksHTML(source, tracks, spans) {
    if (tracks.length === 0) {
      return `<p class="empty">${this._t("noTracks")}</p>`;
    }
    return this._itemsHTML(tracks.map((t) => this._trackItem(source, t, spans)));
  }

  // trackItem is a track as itemsHTML shows it: with its cover, its artist
  // and its album where tracks span albums, or else with its number.
  _trackItem(source, t, spans) {
    return {
      attrs: `data-play="track" data-source="${esc(source)}" data-id="${esc(t.id)}" title="${esc(t.name)}"`,
      off: !t.playable,
      art: spans ? this._cover(source, t.cover) : null,
      icon: spans ? "music" : "",
      no: t.number || "",
      label: t.name,
      sub: spans ? [t.artist, t.album].filter(Boolean).join(" · ") : undefined,
      len: t.duration ? clock(t.duration) : "",
    };
  }

  _searchHTML() {
    const r = this._results;
    if (!r) {
      return `<p class="empty">${this._t("searchingFor")}</p>`;
    }
    if (r.error) {
      return `<p class="problem">${esc(r.error)}</p>`;
    }
    let html = "";
    if (r.stations.length > 0) {
      html += `<h2>${this._t("stations")}</h2>` + this._itemsHTML(r.stations.map((s) => this._stationItem(s.source, s)));
    }
    // an artist or an album found plays at once
    if (r.artists.length > 0) {
      html += `<h2>${this._t("artists")}</h2>` + this._itemsHTML(r.artists.map((h) => ({
        attrs: `data-play="artist" data-source="${esc(h.source)}" data-id="${esc(h.item.id)}" title="${esc(h.item.name)}"`,
        art: this._cover(h.source, h.item.cover), icon: "music", label: h.item.name,
        sub: this._t(h.item.albums === 1 ? "album" : "albums", h.item.albums),
      })));
    }
    if (r.albums.length > 0) {
      html += `<h2>${this._t("albumsHeading")}</h2>` + this._itemsHTML(r.albums.map((h) => ({
        attrs: `data-play="album" data-source="${esc(h.source)}" data-id="${esc(h.item.id)}" title="${esc(h.item.name)}"`,
        art: this._cover(h.source, h.item.cover), icon: "music", label: h.item.name,
        sub: [h.item.artist, h.item.year].filter(Boolean).join(" · "),
      })));
    }
    if (r.tracks.length > 0) {
      html += `<h2>${this._t("tracks")}</h2>` + this._itemsHTML(r.tracks.map((h) => this._trackItem(h.source, h.item, true)));
    }
    return html || `<p class="empty">${this._t("nothingFound")}</p>`;
  }

  // --- browsing ----------------------------------------------------------

  async _load() {
    const b = this._browse;
    if (!b || this._loading === this._place()) {
      return;
    }
    const place = this._place();
    this._loading = place;
    const source = encodeURIComponent(b.source.id);
    const here = b.path[b.path.length - 1];
    const mode = browseMode(this._config, b.source);
    let op;
    if (b.source.type === "radio") {
      op = `stations?source=${source}`;
    } else if (!here) {
      // the top of the library: every track, its albums, its genres or its
      // artists
      op = mode === "tracks" ? `tracks?source=${source}` : mode === "album" ? `albums?source=${source}`
        : mode === "genre" ? `genres?source=${source}` : `artists?source=${source}`;
    } else if (here.kind === "artist") {
      // by artist alone, an artist opens on its tracks, else on its albums
      op = mode === "artist" ? `tracks?source=${source}&artist=${encodeURIComponent(here.id)}`
        : `albums?source=${source}&artist=${encodeURIComponent(here.id)}`;
    } else if (here.kind === "genre") {
      // a genre opens on its tracks, and nothing below them
      op = `tracks?source=${source}&genre=${encodeURIComponent(here.id)}`;
    } else {
      op = `tracks?source=${source}&album=${encodeURIComponent(here.id)}`;
    }
    let items;
    try {
      items = await this._call(op);
    } catch (e) {
      items = { error: e.message };
    }
    if (this._loading === place) {
      this._loading = null;
    }
    // what was asked for is shown only where the card still is
    if (this._place() === place) {
      this._items = items;
      this._render();
    }
  }

  // place names where the card browses, and how it shows the library, which
  // an answer is kept for.
  _place() {
    const b = this._browse;
    return b ? browseMode(this._config, b.source) + ":" + b.source.id + "/" + b.path.map((p) => p.id).join("/") : "";
  }

  _open_(kind, id, name) {
    this._browse.path.push({ kind, id, name });
    this._items = null;
    this._render();
  }

  // search searches the repository whose tab is open.
  async _search(query) {
    this._query = query;
    this._results = null;
    window.clearTimeout(this._searchTimer);
    if (!query || !this._source()) {
      this._render();
      return;
    }
    const source = this._source().id;
    this._searchTimer = window.setTimeout(async () => {
      let results;
      try {
        results = await this._call("search?q=" + encodeURIComponent(query) + "&source=" + encodeURIComponent(source));
      } catch (e) {
        results = { error: e.message };
      }
      if (this._query === query && this._source() && this._source().id === source) {
        this._results = results;
        const input = this.shadowRoot.querySelector("input[data-do='search']");
        const at = input ? input.selectionStart : null;
        this._render();
        const again = this.shadowRoot.querySelector("input[data-do='search']");
        if (again && at !== null) {
          again.focus();
          again.setSelectionRange(at, at);
        }
      }
    }, 300);
  }

  // play plays on the rooms chosen, which go-fs groups for it. The room that
  // already leads others of them leads them, so a group chosen as it is
  // stays as it is.
  _play(kind, source, id) {
    const rooms = this._allRooms().filter((r) => this._selected.has(r.room));
    if (rooms.length === 0) {
      this._toast = this._t(this._allRooms().length > 0 ? "pickSpeaker" : "noSpeakerToPlay");
      this._render();
      return;
    }
    const lead = rooms.find((r) => r.group.coordinator === r.uuid &&
      rooms.some((o) => o !== r && o.group.id === r.group.id)) || rooms[0];
    const order = [lead, ...rooms.filter((r) => r !== lead)].map((r) => r.room);
    const body = { rooms: order, source };
    body[kind] = id;
    this._act("play", body, this._t("playingOn", order.join(", ")));
  }

  // --- what the card does ------------------------------------------------

  _wire() {
    const root = this.shadowRoot;
    root.querySelectorAll("[data-tab]").forEach((tab) => tab.addEventListener("click", () => {
      this._openTab(tab.dataset.tab);
    }));
    root.querySelector("[data-do='refresh']").addEventListener("click", () => {
      this._toast = this._t("searching");
      this._render();
      this._act("refresh", {}, "");
    });
    const layout = root.querySelector("[data-do='layout']");
    if (layout) {
      layout.addEventListener("click", () => {
        this._layout = this._layout === "list" ? "tiles" : "list";
        try {
          window.localStorage.setItem("gofs-card-layout", this._layout);
        } catch (e) {
          // kept for this page only
        }
        this._render();
      });
    }
    root.querySelectorAll("[data-nav]").forEach((button) => button.addEventListener("click", () => {
      this._switchGroup(Number(button.dataset.nav));
    }));
    // a swipe across the cover and what plays switches the group, to the
    // next one leftwards; one that starts on a button is a press of it
    const stage = root.querySelector(".speakers-panel:not(.hidden) .stage");
    if (stage && this._shownGroups().length > 1) {
      // the pointer is held by the stage, and the card not drawn again by a
      // poll, until it is lifted
      let from = null;
      stage.addEventListener("pointerdown", (e) => {
        if (e.button > 0 || e.target.closest("button")) {
          return;
        }
        from = { x: e.clientX, y: e.clientY, id: e.pointerId };
        this._busy = true;
        stage.setPointerCapture(e.pointerId);
      });
      stage.addEventListener("pointercancel", () => {
        from = null;
        this._busy = false;
      });
      stage.addEventListener("pointerup", (e) => {
        if (!from || from.id !== e.pointerId) {
          return;
        }
        const dx = e.clientX - from.x;
        const dy = e.clientY - from.y;
        from = null;
        this._busy = false;
        if (Math.abs(dx) > 40 && Math.abs(dx) > Math.abs(dy)) {
          this._switchGroup(dx < 0 ? 1 : -1);
        }
      });
    }

    const main = root.querySelector(".main[data-group]");
    if (main) {
      const group = main.dataset.group;
      const g = this._groups.find((o) => o.id === group);
      main.querySelectorAll("button[data-do]").forEach((button) => button.addEventListener("click", () => {
        const op = button.dataset.do;
        if (op === "volume-down" || op === "volume-up") {
          this._setAll(g, stepVolume(this._loudest(g), op === "volume-up"));
        } else {
          this._act(op, { group });
        }
      }));
    }

    root.querySelectorAll(".member[data-speaker]").forEach((row) => {
      const speaker = row.dataset.speaker;
      row.querySelector("[data-do='tick']").addEventListener("click", () => {
        const active = this._groups.find((o) => o.id === this._active);
        if (!active) {
          return;
        }
        if (active.members.some((m) => m.uuid === speaker)) {
          // the group is found by a speaker that stays in it
          if (this._activeRoom === speaker) {
            const stays = this._rooms(active).find((m) => m.uuid !== speaker) || active.members.find((m) => m.uuid !== speaker);
            this._activeRoom = stays ? stays.uuid : "";
          }
          this._act("leave", { speaker });
        } else {
          this._act("join", { group: active.id, speaker });
        }
      });
      const mute = row.querySelector("[data-do='speaker-mute']");
      mute.addEventListener("click", () => this._act("speaker-mute", { speaker, muted: mute.dataset.muted === "1" }));
    });

    root.querySelectorAll("input.seek").forEach((seek) => {
      const hold = () => {
        this._busy = true;
        seek.classList.add("held");
      };
      const release = () => {
        this._busy = false;
        seek.classList.remove("held");
      };
      seek.addEventListener("pointerdown", hold);
      // a press that moves nothing fires no change
      seek.addEventListener("pointerup", release);
      seek.addEventListener("pointercancel", release);
      seek.addEventListener("blur", release);
      seek.addEventListener("input", () => {
        hold();
        const max = Number(seek.max) || 1;
        seek.style.setProperty("--v", (100 * Number(seek.value)) / max + "%");
        const at = seek.nextElementSibling && seek.nextElementSibling.querySelector("span");
        if (at) {
          at.textContent = clock(Number(seek.value));
        }
      });
      seek.addEventListener("change", () => {
        release();
        const g = this._groups.find((o) => o.id === seek.closest("[data-group]").dataset.group);
        if (!g || !g.state) {
          return;
        }
        const position = Number(seek.value);
        g.state.position = position;
        g.at = Date.now();
        this._act("seek", { group: g.id, position });
      });
    });

    root.querySelectorAll("input.bar").forEach((slider) => {
      const hold = () => { this._busy = true; };
      slider.addEventListener("pointerdown", hold);
      slider.addEventListener("blur", () => { this._busy = false; });
      slider.addEventListener("input", () => {
        hold();
        slider.style.setProperty("--v", slider.value + "%");
        if (slider.dataset.do === "group-volume") {
          slider.nextElementSibling.innerHTML = this._scaleHTML(Number(slider.value));
        } else {
          slider.closest(".member").querySelector(".n").textContent = slider.value + "%";
        }
      });
      slider.addEventListener("change", () => {
        this._busy = false;
        const volume = Number(slider.value);
        if (slider.dataset.do === "group-volume") {
          const g = this._groups.find((o) => o.id === slider.closest("[data-group]").dataset.group);
          if (g) {
            this._setAll(g, volume);
          }
        } else {
          const speaker = slider.closest("[data-speaker]").dataset.speaker;
          const m = this._groups.flatMap((o) => o.members || []).find((x) => x.uuid === speaker);
          if (m) {
            m.volume = volume;
          }
          this._act("speaker-volume", { speaker, volume });
        }
      });
    });

    // a room chosen is marked where it is, which keeps the row scrolled
    root.querySelectorAll("[data-room]").forEach((button) => button.addEventListener("click", () => {
      const room = button.dataset.room;
      const on = !this._selected.has(room);
      if (on) {
        this._selected.add(room);
      } else {
        this._selected.delete(room);
      }
      this._preselect = false;
      button.classList.toggle("on", on);
      button.setAttribute("aria-pressed", String(on));
    }));
    const search = root.querySelector("input[data-do='search']");
    if (search) {
      search.addEventListener("input", () => this._search(search.value.trim()));
    }
    const back = root.querySelector("[data-do='back']");
    if (back) {
      back.addEventListener("click", () => {
        this._browse.path.pop();
        this._items = null;
        this._render();
      });
    }
    root.querySelectorAll("[data-open]").forEach((tile) => tile.addEventListener("click", () => {
      this._open_(tile.dataset.open, tile.dataset.id, tile.dataset.name);
    }));
    root.querySelectorAll("[data-play]").forEach((item) => item.addEventListener("click", () => {
      this._play(item.dataset.play, item.dataset.source, item.dataset.id);
    }));
  }
}

// The editor asks for the address of go-fs and the token, which is all the
// card needs, and for how the card shows the speakers and the repositories.
class GofsCardEditor extends HTMLElement {
  setConfig(config) {
    this._config = { ...config };
    if (!this._drawn) {
      this._draw();
    }
    this._loadSources();
  }

  set hass(hass) {
    const before = language(this._config, this._hass);
    this._hass = hass;
    if (this._drawn && language(this._config, hass) !== before) {
      this._draw();
    }
  }

  _t(key, ...args) {
    return translate(language(this._config, this._hass), key, ...args);
  }

  _draw() {
    this._drawn = true;
    this.innerHTML = `
      <style>
        .gofs-editor { display: grid; gap: 12px; }
        .gofs-editor label { display: grid; gap: 4px; font-size: 0.9em; color: var(--secondary-text-color); }
        .gofs-editor label.check { display: flex; align-items: center; gap: 8px; color: var(--primary-text-color); }
        .gofs-editor input:not([type="checkbox"]), .gofs-editor select { font: inherit; padding: 8px; border-radius: 6px;
          border: 1px solid var(--divider-color); background: var(--card-background-color); color: var(--primary-text-color); }
        .gofs-editor small { color: var(--secondary-text-color); }
        .gofs-browse { display: grid; gap: 12px; }
        .gofs-browse:empty { display: none; }
      </style>
      <div class="gofs-editor">
        <label>${this._t("edUrl")}<input name="url" placeholder="https://files.example.com"></label>
        <label>${this._t("edToken")}<input name="token" type="password" autocomplete="off" placeholder="gofs_…"></label>
        <label>${this._t("edTitle")}<input name="title" placeholder="${this._t("music")}"></label>
        <label>${this._t("edLanguage")}<select name="language"><option value="">${this._t("edAuto")}</option>
          <option value="en">English</option><option value="de">Deutsch</option></select></label>
        <label>${this._t("edOpens")}<select name="view"></select></label>
        <div class="gofs-browse"></div>
        <label>${this._t("edDefault")}<input name="default_speaker" placeholder="Küche">
          <small>${this._t("edDefaultHelp")}</small></label>
        <label>${this._t("edIgnore")}<input name="ignore_speakers" placeholder="Bad, Sub*">
          <small>${this._t("edIgnoreHelp")}</small></label>
        <label class="check"><input name="search" type="checkbox"> ${this._t("edSearch")}</label>
        <label class="check"><input name="full_height" type="checkbox"> ${this._t("edFullHeight")}</label>
        <label class="check"><input name="background_cover" type="checkbox"> ${this._t("edBackgroundCover")}</label>
      </div>`;
    this._fillViews();
    this.querySelectorAll("input, select").forEach((field) => {
      if (field.type === "checkbox") {
        field.checked = this._config[field.name] === true;
      } else if (field.name === "ignore_speakers") {
        field.value = names(this._config.ignore_speakers).join(", ");
      } else if (field.name !== "view") {
        field.value = this._config[field.name] || "";
      }
      field.addEventListener("change", () => {
        const config = { ...this._config };
        let value = field.type === "checkbox" ? field.checked : field.value.trim();
        if (field.name === "ignore_speakers") {
          value = names(value);
          value = value.length > 0 ? value : "";
        }
        if (value) {
          config[field.name] = value;
        } else {
          delete config[field.name];
        }
        const relabel = field.name === "language" && language(config, this._hass) !== language(this._config, this._hass);
        this._config = config;
        this.dispatchEvent(new CustomEvent("config-changed", { detail: { config }, bubbles: true, composed: true }));
        if (relabel) {
          this._draw();
        }
      });
    });
  }

  // fillViews offers Speakers and the repositories go-fs answered, and the
  // view of the configuration if it is none of them.
  _fillViews() {
    const select = this.querySelector("select[name='view']");
    if (!select) {
      return;
    }
    const want = this._config.view || "speakers";
    const views = [{ id: "speakers", title: this._t("speakers") }, ...(this._sources || [])];
    if (!views.some((v) => v.id === want)) {
      views.push({ id: want, title: want === "browse" ? this._t("edFirst") : want });
    }
    select.innerHTML = views.map((v) => `<option value="${esc(v.id)}">${esc(v.title)}</option>`).join("");
    select.value = want;
    this._fillBrowse();
  }

  // fillBrowse asks, for each music library go-fs answered, how the card
  // shows it, which is kept under repositories by the id of the repository.
  _fillBrowse() {
    const box = this.querySelector(".gofs-browse");
    if (!box) {
      return;
    }
    const libraries = (this._sources || []).filter((s) => s.type !== "radio");
    const labels = { artist_album: "browseArtistAlbum", artist: "browseArtist", album: "browseAlbum", genre: "browseGenre",
      tracks: "browseTracks" };
    box.innerHTML = libraries.map((s) => `<label>${esc(this._t("edBrowse", s.title))}<select data-browse="${esc(s.id)}">
      ${BROWSE.map((m) => `<option value="${m}">${esc(this._t(labels[m]))}</option>`).join("")}</select></label>`).join("");
    box.querySelectorAll("select[data-browse]").forEach((select) => {
      const source = libraries.find((s) => s.id === select.dataset.browse);
      select.value = browseMode(this._config, source);
      select.addEventListener("change", () => {
        const repositories = { ...(this._config.repositories || {}) };
        // a title used as the key gives way to the id
        let entry = { ...(repositories[source.id] || {}) };
        Object.keys(repositories).forEach((k) => {
          if (k !== source.id && k.toLowerCase() === String(source.title || "").toLowerCase()) {
            entry = { ...repositories[k], ...entry };
            delete repositories[k];
          }
        });
        if (select.value === BROWSE[0]) {
          delete entry.browse;
        } else {
          entry.browse = select.value;
        }
        if (Object.keys(entry).length > 0) {
          repositories[source.id] = entry;
        } else {
          delete repositories[source.id];
        }
        const config = { ...this._config };
        if (Object.keys(repositories).length > 0) {
          config.repositories = repositories;
        } else {
          delete config.repositories;
        }
        this._config = config;
        this.dispatchEvent(new CustomEvent("config-changed", { detail: { config }, bubbles: true, composed: true }));
      });
    });
  }

  async _loadSources() {
    const { url, token } = this._config;
    const key = (url || "") + "\u0000" + (token || "");
    if (!url || !token || this._fetched === key) {
      this._fillViews();
      return;
    }
    this._fetched = key;
    try {
      const res = await fetch(String(url).replace(/\/+$/, "") + "/.go-fs/ha/api/info",
        { headers: { Authorization: "Bearer " + token } });
      this._sources = res.ok ? ((await res.json()).sources || []) : [];
    } catch (e) {
      this._sources = [];
    }
    if (this._fetched === key) {
      this._fillViews();
    }
  }
}

if (!customElements.get("gofs-card")) {
  customElements.define("gofs-card", GofsCard);
  customElements.define("gofs-card-editor", GofsCardEditor);
  window.customCards = window.customCards || [];
  window.customCards.push({
    type: "gofs-card",
    name: "go-fs",
    description: "Play the radio stations and the music of go-fs on Sonos speakers, and control them.",
    preview: false,
    documentationURL: "https://github.com/mailsvb/go-fs/blob/main/docs/HOMEASSISTANT.md",
  });
  console.info("%c go-fs card %c " + CARD_VERSION, "color: white; background: #2f6f4f; font-weight: 700;", "");
}
