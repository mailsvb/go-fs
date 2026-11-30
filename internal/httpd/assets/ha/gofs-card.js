// The go-fs card for Home Assistant dashboards. go-fs serves it itself, at
// /.go-fs/ha/gofs-card.js, and Home Assistant loads it as a dashboard
// resource of the type JavaScript module. It calls the API of go-fs below
// /.go-fs/ha/api/ with a bearer token that sets allowHomeAssistant:
//
//   type: custom:gofs-card
//   url: https://files.example.com     # where go-fs is, as the browser reaches it
//   token: gofs_...                    # a token that sets allowHomeAssistant
//   title: Music                       # optional
//   view: speakers                     # optional, speakers or the name of a repository
//   search: false                      # optional, a search box on the tab of a repository
//   default_speaker: Küche             # optional, the rooms to play on while nothing plays
//   ignore_speakers: [Bad, "Sub*"]     # optional, rooms the card leaves out
//
// default_speaker and ignore_speakers name rooms, a list or one name, and
// take * for any characters and ? for one, whatever their case.
//
// Speakers controls one group of Sonos speakers, switched with the arrows
// beside the cover, or by a swipe across it, where there are several: what
// it plays, with the logo or the cover, play and pause, the previous and the
// next file of a queue go-fs plays, and a volume that sets every room of the
// group to the same. Below it are all rooms, each
// with its own volume and mute; ticking one has it join the group, and
// unticking it has it leave. Each radio, jellyfin and subsonic
// repository that sets homeAssistant has a tab of its own: a station, a
// track, an album or an artist chosen plays on the rooms chosen at the top,
// grouped for it. The card is as high on every tab as Speakers is, and
// what a repository holds scrolls within that height.
//
// The token is part of the configuration of the dashboard, so whoever may
// edit the dashboard sees it. Give the card a token of its own that sets
// allowHomeAssistant and nothing else.

const CARD_VERSION = "3";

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

// matcher tells whether a room is one the names mean: a whole name, whatever
// its case, where * stands for any characters and ? for one.
const matcher = (value) => {
  const patterns = names(value).map((name) => new RegExp("^" + name
    .replace(/[.+^${}()|[\]\\]/g, "\\$&")
    .replace(/\*/g, ".*")
    .replace(/\?/g, ".") + "$", "i"));
  return (room) => patterns.some((pattern) => pattern.test(room));
};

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
  search: "M15.5 14h-.79l-.28-.27A6.47 6.47 0 0 0 16 9.5 6.5 6.5 0 1 0 9.5 16c1.61 0 3.09-.59 4.23-1.57l.27.28v.79l5 4.99L20.49 19l-4.99-5zm-6 0C7.01 14 5 11.99 5 9.5S7.01 5 9.5 5 14 7.01 14 9.5 11.99 14 9.5 14z",
};

const icon = (name) => `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${ICONS[name]}"/></svg>`;

const STYLE = `
:host { display: block; }
ha-card { overflow: hidden; }
.head { display: flex; align-items: center; gap: 8px; padding: 12px 16px 0; }
.head h1 { flex: 1; margin: 0; font-size: 1.2em; font-weight: 500; color: var(--primary-text-color); }
.tabs { display: flex; gap: 4px; padding: 8px 16px 0; border-bottom: 1px solid var(--divider-color); overflow-x: auto; scrollbar-width: thin; }
.tabs button { flex: none; white-space: nowrap; background: none; border: none; border-bottom: 2px solid transparent; padding: 8px 12px; cursor: pointer;
  color: var(--secondary-text-color); font: inherit; font-weight: 500; }
.tabs button.on { color: var(--primary-color); border-bottom-color: var(--primary-color); }
.body { padding: 12px 16px 16px; }
.problem { margin: 0 0 12px; padding: 8px 12px; border-radius: 6px; color: var(--error-color, #db4437);
  background: color-mix(in srgb, var(--error-color, #db4437) 12%, transparent); }
.empty { color: var(--secondary-text-color); margin: 8px 0; }
button.icon { display: inline-flex; align-items: center; justify-content: center; width: 36px; height: 36px; padding: 0;
  border: none; border-radius: 50%; background: none; color: var(--primary-text-color); cursor: pointer; }
button.icon:hover { background: color-mix(in srgb, var(--primary-text-color) 8%, transparent); }
button.icon:disabled { opacity: 0.35; cursor: default; background: none; }
button.icon.big { width: 44px; height: 44px; color: var(--primary-color); }
button.icon svg { width: 22px; height: 22px; fill: currentColor; }
button.icon.big svg { width: 30px; height: 30px; }
button.text { border: 1px solid var(--divider-color); border-radius: 16px; padding: 4px 12px; background: none; cursor: pointer;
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
button.icon.nav { position: absolute; top: 50%; transform: translateY(-50%); width: 48px; height: 64px;
  border-radius: 12px; color: var(--secondary-text-color); background: color-mix(in srgb, var(--primary-text-color) 5%, transparent); }
button.icon.nav:hover { color: var(--primary-text-color); background: color-mix(in srgb, var(--primary-text-color) 12%, transparent); }
button.icon.nav svg { width: 36px; height: 36px; }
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
button.icon.play { width: 56px; height: 56px; background: var(--primary-color); color: var(--text-primary-color, #fff); }
button.icon.play:hover { background: color-mix(in srgb, var(--primary-color) 85%, #000); }
button.icon.play svg { width: 30px; height: 30px; }
.progress.none, .times.none { visibility: hidden; }
.progress { height: 4px; border-radius: 2px; background: var(--divider-color); margin: 8px 0 0; overflow: hidden; }
.progress div { height: 100%; background: var(--primary-color); }
.times { display: flex; justify-content: space-between; color: var(--secondary-text-color); font-size: 0.75em; }
input.bar { -webkit-appearance: none; appearance: none; display: block; width: 100%; height: 40px; margin: 0; border-radius: 12px;
  cursor: pointer; --fill: var(--primary-color);
  background: linear-gradient(to right, var(--fill) var(--v), color-mix(in srgb, var(--primary-text-color) 7%, transparent) var(--v)); }
input.bar::-webkit-slider-runnable-track { height: 40px; background: none; }
input.bar::-webkit-slider-thumb { -webkit-appearance: none; width: 4px; height: 20px; margin-top: 10px; border-radius: 2px;
  background: #fff; box-shadow: 0 0 0 6px transparent; }
input.bar::-moz-range-track { height: 40px; background: none; }
input.bar::-moz-range-thumb { width: 4px; height: 20px; border: none; border-radius: 2px; background: #fff; }
input.bar:focus-visible { outline: 2px solid var(--primary-color); outline-offset: 2px; }
.scale { position: relative; height: 1.4em; margin-top: 4px; color: var(--secondary-text-color); font-size: 0.85em; }
.scale span { position: absolute; top: 0; }
.scale .lo { left: 0; }
.scale .hi { right: 0; }
.scale .at { transform: translateX(-50%); font-weight: 700; color: var(--primary-text-color); }
.members { margin-top: 16px; border-top: 1px solid var(--divider-color); padding-top: 8px; }
.member { display: flex; align-items: center; gap: 8px; padding: 6px 0; }
.member .tick { flex: none; display: inline-flex; width: 36px; height: 36px; padding: 0; align-items: center; justify-content: center;
  border: none; background: none; cursor: pointer; color: var(--secondary-text-color); border-radius: 50%; }
.member .tick svg { width: 26px; height: 26px; fill: currentColor; }
.member .tick[aria-pressed="true"] { color: var(--primary-text-color); }
.member .tick:disabled { cursor: default; opacity: 0.6; }
.member .col { flex: 1; min-width: 0; }
.member .label { color: var(--secondary-text-color); font-size: 0.9em; margin: 0 0 4px 40px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.member .line { display: flex; align-items: center; gap: 4px; }
.member .line input.bar { flex: 1; width: auto; }
.member.lead input.bar { --fill: var(--accent-color, #ff9800); }
.member .n { flex: none; width: 3em; text-align: right; color: var(--secondary-text-color); font-weight: 700; font-size: 0.9em; align-self: flex-end;
  line-height: 40px; }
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
.list { list-style: none; margin: 0; padding: 0; }
.list li { display: flex; align-items: center; gap: 8px; padding: 6px 4px; border-radius: 6px; cursor: pointer; }
.list li:hover { background: color-mix(in srgb, var(--primary-text-color) 6%, transparent); }
.list li.off { cursor: default; opacity: 0.45; }
.list .no { width: 2em; text-align: right; color: var(--secondary-text-color); font-size: 0.85em; }
.list .label { flex: 1; min-width: 0; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; color: var(--primary-text-color); }
.list .len { color: var(--secondary-text-color); font-size: 0.85em; }
h2 { font-size: 0.95em; font-weight: 500; margin: 12px 0 6px; color: var(--secondary-text-color); }
.toast { margin-top: 8px; color: var(--secondary-text-color); font-size: 0.9em; min-height: 1.2em; }
`;

class GofsCard extends HTMLElement {
  static getStubConfig() {
    return { url: "https://files.example.com", token: "gofs_", title: "go-fs" };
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
    this._config = config;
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
    }
    if (!this._config.search && this._query) {
      this._query = "";
      this._results = null;
    }
    this._render();
  }

  set hass(hass) {
    this._hass = hass;
  }

  getCardSize() {
    return 6;
  }

  connectedCallback() {
    this._start();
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
      throw new Error("go-fs cannot be reached at " + this._base + ": " + e.message);
    }
    if (!res.ok) {
      const text = (await res.text()).trim();
      if (res.status === 401) {
        throw new Error("go-fs refuses the token: " + (text || "it is not valid"));
      }
      throw new Error(text || "go-fs answered " + res.status);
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
      this._problem = info.sonos ? "" : "Sonos is switched off in go-fs: set http.services.sonos.";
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
      this._groups = view.groups || [];
      this._polled = true;
      if (this._problem.startsWith("go-fs")) {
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
    const place = this._view + "\u0000" + this._place() + "\u0000" + this._query;
    const same = place === this._drawn;
    const picks = this.shadowRoot.querySelector(".picks");
    const scroller = this.shadowRoot.querySelector(".scroller");
    const left = same && picks ? picks.scrollLeft : 0;
    const top = same && scroller ? scroller.scrollTop : 0;
    this._drawn = place;
    const title = this._config.title || "go-fs";
    const tabs = [{ id: "speakers", title: "Speakers" }, ...this._sources];
    const browsing = !!this._source();
    // Speakers is always drawn, and hidden on the tab of a repository, so the
    // card is as high on every tab: a repository scrolls within that height
    this.shadowRoot.innerHTML = `
      <style>${STYLE}</style>
      <ha-card>
        <div class="head"><h1>${esc(title)}</h1>
          <button class="icon" data-do="refresh" title="Search for speakers again">${icon("refresh")}</button></div>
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
      return `<p class="empty">go-fs has found no Sonos speaker yet.</p>`;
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

  _mainHTML(g, groups) {
    const st = g.state || {};
    const session = g.session && (g.session.state === "playing" || g.session.state === "paused") ? g.session : null;
    const plays = playing(g);
    const title = st.title || (session ? session.title || session.name : "") || (st.transport === "STOPPED" ? "Stopped" : "");
    const sub = g.station ? (st.stream || "") : session ? `${session.index + 1} of ${session.files}` : "";
    const progress = st.duration > 0 ? Math.min(100, (100 * st.position) / st.duration) : 0;
    const art = g.art ? this._image(g.art.kind === "logo"
      ? `logo?source=${encodeURIComponent(g.art.source)}&id=${encodeURIComponent(g.art.id)}&v=${g.art.v || 0}`
      : `cover?source=${encodeURIComponent(g.art.source)}&id=${encodeURIComponent(g.art.id)}`) : null;
    const center = plays ? (g.station ? "stop" : "pause") : "resume";
    const volume = this._loudest(g);
    const name = this._groupName(g);
    const several = groups.length > 1;
    // the place of the bar of progress is kept while nothing has one, so
    // Speakers is as high whatever plays
    const timed = st.duration > 0;
    return `
      <div class="main" data-group="${esc(g.id)}">
        <div class="stage">
          <div class="hero">${art ? `<img src="${art}" alt="" draggable="false">` : `<div class="icon-art">${icon(g.station ? "radio" : "speaker")}</div>`}
            ${several ? `<button class="icon nav prev" data-nav="-1" title="Previous group">${icon("chevron-left")}</button>
              <button class="icon nav next" data-nav="1" title="Next group">${icon("chevron-right")}</button>` : ""}</div>
          <div class="what">
            <div class="name">${esc(name)}</div>
            <div class="title">${esc(title) || "&nbsp;"}</div>
            <div class="sub">${esc(sub) || "&nbsp;"}</div>
          </div>
          ${several ? `<div class="dots" aria-hidden="true">${groups.map((o) =>
            `<span class="${o.id === g.id ? "on" : ""} ${playing(o) ? "plays" : ""}" title="${esc(this._groupName(o))}"></span>`).join("")}</div>` : ""}
        </div>
        ${g.error ? `<p class="problem">${esc(g.error)}</p>` : ""}
        <div class="progress ${timed ? "" : "none"}"><div style="width:${progress}%"></div></div>
        <div class="times ${timed ? "" : "none"}"><span>${timed ? clock(st.position) : "&nbsp;"}</span><span>${timed ? clock(st.duration) : ""}</span></div>
        <div class="controls">
          <button class="icon" data-do="volume-down" title="Quieter">${icon("volume-down")}</button>
          <button class="icon" data-do="previous" title="Previous" ${session && session.index > 0 ? "" : "disabled"}>${icon("previous")}</button>
          <button class="icon play" data-do="${center}" title="${center === "resume" ? "Play" : center === "stop" ? "Stop" : "Pause"}">${icon(center === "resume" ? "play" : center)}</button>
          <button class="icon" data-do="next" title="Next" ${session && session.index < session.files - 1 ? "" : "disabled"}>${icon("next")}</button>
          <button class="icon" data-do="volume-up" title="Louder">${icon("volume-up")}</button>
        </div>
        <input type="range" class="bar" min="0" max="100" value="${volume}" style="--v:${volume}%" data-do="group-volume"
          aria-label="Volume of every room of ${esc(name)}">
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
            title="${alone ? "" : ticked ? `Let ${esc(r.room)} play on its own` : `Let ${esc(r.room)} play along`}">${icon(ticked ? "ticked" : "unticked")}</button>
          <div class="col">
            <div class="label" title="${esc(m.model || "")}">${esc(r.room)}</div>
            <div class="line">
              <button class="icon" data-do="speaker-mute" data-muted="${m.muted ? "0" : "1"}" title="${m.muted ? "Unmute" : "Mute"} ${esc(r.room)}">${icon(m.muted ? "mute" : "volume")}</button>
              <input type="range" class="bar" min="0" max="100" value="${volume}" style="--v:${volume}%" data-do="speaker-volume"
                aria-label="Volume of ${esc(r.room)}">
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
      return this._polled ? `<p class="empty">go-fs has found no Sonos speaker yet.</p>` : "";
    }
    return `<div class="target"><span>Play on</span>
      <div class="picks" role="group" aria-label="Play on">
        ${rooms.map((r) => {
          const on = this._selected.has(r.room);
          return `<button class="text ${on ? "on" : ""}" data-room="${esc(r.room)}" aria-pressed="${on}">${esc(r.room)}</button>`;
        }).join("")}
      </div></div>`;
  }

  _browseHTML() {
    const b = this._browse;
    const search = this._config.search ? `<div class="searchbar"><input type="search" placeholder="Search ${esc(b.source.title)}"
      value="${esc(this._query)}" data-do="search" aria-label="Search ${esc(b.source.title)}"></div>` : "";
    let content;
    if (this._query) {
      content = this._searchHTML();
    } else if (!this._items) {
      this._load();
      content = `<p class="empty">Loading…</p>`;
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
      return `<p class="empty">There are no stations yet: add them on the Radio page of go-fs.</p>`;
    }
    return `<div class="tiles">${stations.map((s) => {
      const logo = s.logo ? this._image(`logo?source=${encodeURIComponent(source.id)}&id=${encodeURIComponent(s.id)}&v=${s.modified}`) : null;
      return `<button class="tile" data-play="station" data-source="${esc(source.id)}" data-id="${esc(s.id)}" title="Play ${esc(s.name)}">
        ${logo ? `<img class="art" src="${logo}" alt="">` : `<div class="art">${icon("radio")}</div>`}
        <span class="label">${esc(s.name)}</span></button>`;
    }).join("")}</div>`;
  }

  _cover(source, id) {
    return id ? this._image(`cover?source=${encodeURIComponent(source)}&id=${encodeURIComponent(id)}`) : null;
  }

  _libraryHTML() {
    const b = this._browse;
    const here = b.path[b.path.length - 1];
    const crumbs = b.path.length > 0 ? `<div class="crumbs">
      <button class="icon" data-do="back" title="Back">${icon("back")}</button>
      <span class="here">${esc(here.name)}</span>
      ${here.kind === "album" ? `<button class="text" data-play="album" data-source="${esc(b.source.id)}" data-id="${esc(here.id)}">Play album</button>` : ""}
      ${here.kind === "artist" ? `<button class="text" data-play="artist" data-source="${esc(b.source.id)}" data-id="${esc(here.id)}">Play all</button>` : ""}
    </div>` : "";
    const items = this._items;
    if (items.artists) {
      if (items.artists.length === 0) {
        return `<p class="empty">The library has no tracks yet.</p>`;
      }
      return crumbs + `<div class="tiles">${items.artists.map((a) => {
        const cover = this._cover(b.source.id, a.cover);
        return `<button class="tile" data-open="artist" data-id="${esc(a.id)}" data-name="${esc(a.name)}">
          ${cover ? `<img class="art" src="${cover}" alt="">` : `<div class="art">${icon("music")}</div>`}
          <span class="label">${esc(a.name)}</span><span class="sub">${a.albums} album${a.albums === 1 ? "" : "s"}</span></button>`;
      }).join("")}</div>`;
    }
    if (items.albums) {
      return crumbs + `<div class="tiles">${items.albums.map((a) => {
        const cover = this._cover(b.source.id, a.cover);
        return `<button class="tile" data-open="album" data-id="${esc(a.id)}" data-name="${esc(a.name)}">
          ${cover ? `<img class="art" src="${cover}" alt="">` : `<div class="art">${icon("music")}</div>`}
          <span class="label">${esc(a.name)}</span><span class="sub">${esc(a.year || "")}</span></button>`;
      }).join("")}</div>`;
    }
    return crumbs + this._tracksHTML(b.source.id, items.tracks || []);
  }

  _tracksHTML(source, tracks, withAlbum) {
    if (tracks.length === 0) {
      return `<p class="empty">No tracks.</p>`;
    }
    return `<ul class="list">${tracks.map((t) => `
      <li class="${t.playable ? "" : "off"}" ${t.playable ? `data-play="track" data-source="${esc(source)}" data-id="${esc(t.id)}"` : `title="Sonos speakers do not play this kind of file"`}>
        <span class="no">${withAlbum ? "" : esc(t.number || "")}</span>
        <span class="label">${esc(t.name)}${withAlbum ? ` <span class="len">· ${esc(t.artist)} · ${esc(t.album)}</span>` : ""}</span>
        <span class="len">${t.duration ? clock(t.duration) : ""}</span>
      </li>`).join("")}</ul>`;
  }

  _searchHTML() {
    const r = this._results;
    if (!r) {
      return `<p class="empty">Searching…</p>`;
    }
    if (r.error) {
      return `<p class="problem">${esc(r.error)}</p>`;
    }
    let html = "";
    if (r.stations.length > 0) {
      html += `<h2>Stations</h2><div class="tiles">${r.stations.map((s) => {
        const logo = s.logo ? this._image(`logo?source=${encodeURIComponent(s.source)}&id=${encodeURIComponent(s.id)}&v=${s.modified}`) : null;
        return `<button class="tile" data-play="station" data-source="${esc(s.source)}" data-id="${esc(s.id)}">
          ${logo ? `<img class="art" src="${logo}" alt="">` : `<div class="art">${icon("radio")}</div>`}
          <span class="label">${esc(s.name)}</span></button>`;
      }).join("")}</div>`;
    }
    if (r.artists.length > 0) {
      html += `<h2>Artists</h2><ul class="list">${r.artists.map((h) =>
        `<li data-play="artist" data-source="${esc(h.source)}" data-id="${esc(h.item.id)}"><span class="label">${esc(h.item.name)}</span>
         <span class="len">${h.item.albums} album${h.item.albums === 1 ? "" : "s"}</span></li>`).join("")}</ul>`;
    }
    if (r.albums.length > 0) {
      html += `<h2>Albums</h2><ul class="list">${r.albums.map((h) =>
        `<li data-play="album" data-source="${esc(h.source)}" data-id="${esc(h.item.id)}"><span class="label">${esc(h.item.name)}</span>
         <span class="len">${esc(h.item.artist)}</span></li>`).join("")}</ul>`;
    }
    if (r.tracks.length > 0) {
      html += `<h2>Tracks</h2>` + r.tracks.map((h) => this._tracksHTML(h.source, [h.item], true)).join("");
    }
    return html || `<p class="empty">Nothing found.</p>`;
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
    let op;
    if (b.source.type === "radio") {
      op = `stations?source=${source}`;
    } else if (!here) {
      op = `artists?source=${source}`;
    } else if (here.kind === "artist") {
      op = `albums?source=${source}&artist=${encodeURIComponent(here.id)}`;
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

  // place names where the card browses, which an answer is kept for.
  _place() {
    const b = this._browse;
    return b ? b.source.id + "/" + b.path.map((p) => p.id).join("/") : "";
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
      this._toast = this._allRooms().length > 0 ? "Pick a speaker to play on." : "go-fs has found no speaker to play on.";
      this._render();
      return;
    }
    const lead = rooms.find((r) => r.group.coordinator === r.uuid &&
      rooms.some((o) => o !== r && o.group.id === r.group.id)) || rooms[0];
    const order = [lead, ...rooms.filter((r) => r !== lead)].map((r) => r.room);
    const body = { rooms: order, source };
    body[kind] = id;
    this._act("play", body, "Playing on " + order.join(", ") + ".");
  }

  // --- what the card does ------------------------------------------------

  _wire() {
    const root = this.shadowRoot;
    root.querySelectorAll("[data-tab]").forEach((tab) => tab.addEventListener("click", () => {
      this._openTab(tab.dataset.tab);
    }));
    root.querySelector("[data-do='refresh']").addEventListener("click", () => {
      this._toast = "Searching for speakers…";
      this._render();
      this._act("refresh", {}, "");
    });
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
          this._setAll(g, this._loudest(g) + (op === "volume-up" ? 5 : -5));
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
    this._hass = hass;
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
      </style>
      <div class="gofs-editor">
        <label>Address of go-fs<input name="url" placeholder="https://files.example.com"></label>
        <label>Token that sets allowHomeAssistant<input name="token" type="password" autocomplete="off" placeholder="gofs_…"></label>
        <label>Title<input name="title" placeholder="go-fs"></label>
        <label>Opens on<select name="view"></select></label>
        <label>Default speaker<input name="default_speaker" placeholder="Küche">
          <small>Played on while nothing plays. * stands for any characters, ? for one.</small></label>
        <label>Ignore speakers<input name="ignore_speakers" placeholder="Bad, Sub*">
          <small>Rooms the card leaves out, apart by commas. * and ? as above.</small></label>
        <label class="check"><input name="search" type="checkbox"> Show a search box on the tab of a repository</label>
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
        this._config = config;
        this.dispatchEvent(new CustomEvent("config-changed", { detail: { config }, bubbles: true, composed: true }));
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
    const views = [{ id: "speakers", title: "Speakers" }, ...(this._sources || [])];
    if (!views.some((v) => v.id === want)) {
      views.push({ id: want, title: want === "browse" ? "The first repository" : want });
    }
    select.innerHTML = views.map((v) => `<option value="${esc(v.id)}">${esc(v.title)}</option>`).join("");
    select.value = want;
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
