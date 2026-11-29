// The go-fs card for Home Assistant dashboards. go-fs serves it itself, at
// /.go-fs/ha/gofs-card.js, and Home Assistant loads it as a dashboard
// resource of the type JavaScript module. It calls the API of go-fs below
// /.go-fs/ha/api/ with a bearer token that sets allowHomeAssistant:
//
//   type: custom:gofs-card
//   url: https://files.example.com     # where go-fs is, as the browser reaches it
//   token: gofs_...                    # a token that sets allowHomeAssistant
//   title: Music                       # optional
//   view: speakers                     # optional, speakers or browse
//
// Speakers shows every group of Sonos speakers go-fs found, with what it
// plays, and controls it: play and pause, the previous and the next file of
// a queue go-fs plays, stop, the volume and the mute of the group and of
// each room, and grouping the rooms. Browse shows the radio, jellyfin and
// subsonic repositories that set homeAssistant: a station, a track, an album
// or an artist chosen plays on the group chosen at the top.
//
// The token is part of the configuration of the dashboard, so whoever may
// edit the dashboard sees it. Give the card a token of its own that sets
// allowHomeAssistant and nothing else.

const CARD_VERSION = "1";

const esc = (value) =>
  String(value ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);

const clock = (seconds) => {
  seconds = Math.max(0, Math.floor(seconds || 0));
  const h = Math.floor(seconds / 3600);
  const m = Math.floor(seconds / 60) % 60;
  const s = String(seconds % 60).padStart(2, "0");
  return h > 0 ? `${h}:${String(m).padStart(2, "0")}:${s}` : `${m}:${s}`;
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
  search: "M15.5 14h-.79l-.28-.27A6.47 6.47 0 0 0 16 9.5 6.5 6.5 0 1 0 9.5 16c1.61 0 3.09-.59 4.23-1.57l.27.28v.79l5 4.99L20.49 19l-4.99-5zm-6 0C7.01 14 5 11.99 5 9.5S7.01 5 9.5 5 14 7.01 14 9.5 11.99 14 9.5 14z",
};

const icon = (name) => `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${ICONS[name]}"/></svg>`;

const STYLE = `
:host { display: block; }
ha-card { overflow: hidden; }
.head { display: flex; align-items: center; gap: 8px; padding: 12px 16px 0; }
.head h1 { flex: 1; margin: 0; font-size: 1.2em; font-weight: 500; color: var(--primary-text-color); }
.tabs { display: flex; gap: 4px; padding: 8px 16px 0; border-bottom: 1px solid var(--divider-color); }
.tabs button { background: none; border: none; border-bottom: 2px solid transparent; padding: 8px 12px; cursor: pointer;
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
.group { border: 1px solid var(--divider-color); border-radius: 12px; padding: 12px; margin-bottom: 12px; }
.group .top { display: flex; align-items: center; gap: 12px; }
.art { flex: none; width: 56px; height: 56px; border-radius: 8px; object-fit: cover; display: flex; align-items: center;
  justify-content: center; background: var(--secondary-background-color); color: var(--secondary-text-color); }
.art svg { width: 28px; height: 28px; fill: currentColor; }
.what { flex: 1; min-width: 0; }
.what .name { font-weight: 500; color: var(--primary-text-color); }
.what .title, .what .sub { color: var(--secondary-text-color); font-size: 0.9em; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.controls { display: flex; align-items: center; justify-content: center; gap: 4px; margin-top: 8px; }
.progress { height: 4px; border-radius: 2px; background: var(--divider-color); margin: 8px 0 0; overflow: hidden; }
.progress div { height: 100%; background: var(--primary-color); }
.times { display: flex; justify-content: space-between; color: var(--secondary-text-color); font-size: 0.75em; }
.volume { display: flex; align-items: center; gap: 4px; }
.volume input { flex: 1; accent-color: var(--primary-color); }
.volume .n { width: 2.5em; text-align: right; color: var(--secondary-text-color); font-size: 0.85em; }
details.rooms { margin-top: 8px; }
details.rooms summary { cursor: pointer; color: var(--secondary-text-color); font-size: 0.9em; }
.room { display: flex; align-items: center; gap: 4px; margin-top: 4px; }
.room .label { width: 8em; flex: none; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; color: var(--primary-text-color); font-size: 0.9em; }
.room .volume { flex: 1; }
.grouping { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-top: 8px; }
select { font: inherit; padding: 4px 8px; border-radius: 6px; border: 1px solid var(--divider-color);
  background: var(--card-background-color); color: var(--primary-text-color); }
.target { display: flex; align-items: center; gap: 8px; margin-bottom: 12px; color: var(--secondary-text-color); }
.target select { flex: 1; }
.sources { display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 12px; }
.sources button.on { border-color: var(--primary-color); color: var(--primary-color); }
.searchbar { display: flex; align-items: center; gap: 4px; margin-bottom: 12px; }
.searchbar input { flex: 1; font: inherit; padding: 6px 10px; border-radius: 6px; border: 1px solid var(--divider-color);
  background: var(--card-background-color); color: var(--primary-text-color); }
.crumbs { display: flex; align-items: center; gap: 4px; margin-bottom: 8px; color: var(--secondary-text-color); }
.crumbs .here { color: var(--primary-text-color); font-weight: 500; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.tiles { display: grid; grid-template-columns: repeat(auto-fill, minmax(96px, 1fr)); gap: 10px; }
.tile { display: flex; flex-direction: column; gap: 4px; border: none; background: none; padding: 0; cursor: pointer; text-align: left;
  color: var(--primary-text-color); font: inherit; }
.tile .art { width: 100%; height: auto; aspect-ratio: 1; }
.tile .art svg { width: 40%; height: 40%; }
.tile .label { font-size: 0.85em; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.tile .sub { font-size: 0.75em; color: var(--secondary-text-color); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.tile:hover .art { outline: 2px solid var(--primary-color); }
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
    this._view = "speakers";
    this._groups = [];
    this._sources = [];
    this._problem = "";
    this._toast = "";
    this._images = new Map();
    this._browse = null; // { source, path: [{kind, id, name}] }
    this._items = null;
    this._query = "";
    this._busy = false; // a slider is held
    this._target = "";
  }

  setConfig(config) {
    if (!config || !config.url) {
      throw new Error("Set url: where go-fs is, such as https://files.example.com");
    }
    if (!config.token) {
      throw new Error("Set token: a bearer token of go-fs that sets allowHomeAssistant");
    }
    const changed = !this._config || this._config.url !== config.url || this._config.token !== config.token;
    this._config = config;
    this._base = String(config.url).replace(/\/+$/, "");
    this._view = config.view === "browse" ? "browse" : this._view;
    try {
      this._target = window.localStorage.getItem(this._key("target")) || "";
    } catch (e) {
      this._target = "";
    }
    if (changed) {
      this._images.forEach((url) => URL.revokeObjectURL(url));
      this._images.clear();
      this._sources = [];
      this._browse = null;
      this._items = null;
      if (this.isConnected) {
        this._start();
      }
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

  _key(name) {
    return "gofs-card:" + (this._base || "") + ":" + name;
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
    }, () => {});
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
    if (!this._browse && this._sources.length > 0) {
      this._browse = { source: this._sources[0], path: [] };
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
      if (this._problem.startsWith("go-fs")) {
        this._problem = "";
      }
    } catch (e) {
      this._problem = e.message;
    }
    // Browse shows the groups only in its list of where to play, so it is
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

  // signature is what Browse shows of the groups.
  _signature() {
    return this._groups.map((g) => g.id + "\u0000" + g.name).join("\u0001");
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

  // --- what is drawn -----------------------------------------------------

  _render() {
    if (!this._config) {
      return;
    }
    const title = this._config.title || "go-fs";
    this.shadowRoot.innerHTML = `
      <style>${STYLE}</style>
      <ha-card>
        <div class="head"><h1>${esc(title)}</h1>
          <button class="icon" data-do="refresh" title="Search for speakers again">${icon("refresh")}</button></div>
        <div class="tabs">
          <button data-tab="speakers" class="${this._view === "speakers" ? "on" : ""}">Speakers</button>
          <button data-tab="browse" class="${this._view === "browse" ? "on" : ""}">Browse</button>
        </div>
        <div class="body">
          ${this._problem ? `<p class="problem">${esc(this._problem)}</p>` : ""}
          ${this._view === "speakers" ? this._speakersHTML() : this._browseHTML()}
          <div class="toast">${esc(this._toast)}</div>
        </div>
      </ha-card>`;
    this._wire();
  }

  _speakersHTML() {
    if (!this._sonos) {
      return "";
    }
    if (this._groups.length === 0) {
      return `<p class="empty">go-fs has found no Sonos speaker yet.</p>`;
    }
    return this._groups.map((g) => this._groupHTML(g)).join("");
  }

  _groupHTML(g) {
    const st = g.state || {};
    const session = g.session && (g.session.state === "playing" || g.session.state === "paused") ? g.session : null;
    const playing = st.transport === "PLAYING" || st.transport === "TRANSITIONING";
    const title = st.title || (session ? session.title || session.name : "");
    const sub = g.station ? (st.stream || "Radio") : session ? `${session.index + 1} of ${session.files}` : "";
    const progress = st.duration > 0 ? Math.min(100, (100 * st.position) / st.duration) : 0;
    const others = this._groups.filter((o) => o.id !== g.id).flatMap((o) => o.members);
    return `
      <div class="group" data-group="${esc(g.id)}">
        <div class="top">
          <div class="art">${icon(g.station ? "radio" : "speaker")}</div>
          <div class="what">
            <div class="name">${esc(g.name)}</div>
            <div class="title">${esc(title || (st.transport === "STOPPED" ? "Stopped" : ""))}</div>
            ${sub ? `<div class="sub">${esc(sub)}</div>` : ""}
          </div>
        </div>
        ${g.error ? `<p class="problem">${esc(g.error)}</p>` : ""}
        ${st.duration > 0 ? `<div class="progress"><div style="width:${progress}%"></div></div>
          <div class="times"><span>${clock(st.position)}</span><span>${clock(st.duration)}</span></div>` : ""}
        <div class="controls">
          <button class="icon" data-do="previous" title="Previous" ${session && session.index > 0 ? "" : "disabled"}>${icon("previous")}</button>
          <button class="icon big" data-do="${playing ? "pause" : "resume"}" title="${playing ? "Pause" : "Play"}">${icon(playing ? "pause" : "play")}</button>
          <button class="icon" data-do="next" title="Next" ${session && session.index < session.files - 1 ? "" : "disabled"}>${icon("next")}</button>
          <button class="icon" data-do="stop" title="Stop">${icon("stop")}</button>
        </div>
        <div class="volume">
          <button class="icon" data-do="mute" data-muted="${st.muted ? "0" : "1"}" title="${st.muted ? "Unmute" : "Mute"}">${icon(st.muted ? "mute" : "volume")}</button>
          <input type="range" min="0" max="100" value="${st.volume || 0}" data-do="volume" aria-label="Volume of ${esc(g.name)}">
          <span class="n">${st.volume || 0}</span>
        </div>
        <details class="rooms" ${this._open && this._open.has(g.id) ? "open" : ""}>
          <summary>${g.members.length > 1 ? `${g.members.length} rooms` : "Room"}</summary>
          ${g.members.map((m) => `
            <div class="room" data-speaker="${esc(m.uuid)}">
              <span class="label" title="${esc(m.model || "")}">${esc(m.room)}</span>
              <div class="volume">
                <button class="icon" data-do="speaker-mute" data-muted="${m.muted ? "0" : "1"}" title="${m.muted ? "Unmute" : "Mute"} ${esc(m.room)}">${icon(m.muted ? "mute" : "volume")}</button>
                <input type="range" min="0" max="100" value="${m.volume || 0}" data-do="speaker-volume" aria-label="Volume of ${esc(m.room)}">
                <span class="n">${m.volume || 0}</span>
              </div>
              ${g.members.length > 1 ? `<button class="icon" data-do="leave" title="Let ${esc(m.room)} play on its own">${icon("leave")}</button>` : ""}
            </div>`).join("")}
          <div class="grouping">
            ${others.length > 0 ? `<select data-do="join" aria-label="Add a room to ${esc(g.name)}">
              <option value="">Add a room…</option>
              ${others.map((m) => `<option value="${esc(m.uuid)}">${esc(m.room)}</option>`).join("")}
            </select>` : ""}
            ${g.members.length > 1 ? `<button class="text" data-do="ungroup">Ungroup</button>` : ""}
          </div>
        </details>
      </div>`;
  }

  _targetHTML() {
    if (!this._sonos) {
      return "";
    }
    if (!this._groups.some((g) => g.id === this._target) && this._groups.length > 0) {
      this._target = this._groups[0].id;
    }
    return `<div class="target">Play on
      <select data-do="target" aria-label="Play on">
        ${this._groups.map((g) => `<option value="${esc(g.id)}" ${g.id === this._target ? "selected" : ""}>${esc(g.name)}</option>`).join("")}
      </select></div>`;
  }

  _browseHTML() {
    if (this._sources.length === 0) {
      return `<p class="empty">No repository of go-fs sets homeAssistant.</p>`;
    }
    const b = this._browse;
    const sources = `<div class="sources">${this._sources.map((s) =>
      `<button class="text ${b && b.source.id === s.id && !this._query ? "on" : ""}" data-source="${esc(s.id)}">${esc(s.title)}</button>`).join("")}</div>`;
    const search = `<div class="searchbar"><input type="search" placeholder="Search" value="${esc(this._query)}" data-do="search" aria-label="Search">
      </div>`;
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
    return this._targetHTML() + sources + search + content;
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

  // place names where Browse is, which an answer is kept for.
  _place() {
    const b = this._browse;
    return b ? b.source.id + "/" + b.path.map((p) => p.id).join("/") : "";
  }

  _open_(kind, id, name) {
    this._browse.path.push({ kind, id, name });
    this._items = null;
    this._render();
  }

  async _search(query) {
    this._query = query;
    this._results = null;
    window.clearTimeout(this._searchTimer);
    if (!query) {
      this._render();
      return;
    }
    this._searchTimer = window.setTimeout(async () => {
      try {
        this._results = await this._call("search?q=" + encodeURIComponent(query));
      } catch (e) {
        this._results = { error: e.message };
      }
      if (this._query === query) {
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

  _play(kind, source, id) {
    if (!this._target) {
      this._toast = "go-fs has found no speaker to play on.";
      this._render();
      return;
    }
    const body = { group: this._target, source };
    body[kind] = id;
    const group = this._groups.find((g) => g.id === this._target);
    this._act("play", body, "Playing on " + (group ? group.name : "the speakers") + ".");
  }

  // --- what the card does ------------------------------------------------

  _wire() {
    const root = this.shadowRoot;
    root.querySelectorAll("[data-tab]").forEach((tab) => tab.addEventListener("click", () => {
      this._view = tab.dataset.tab;
      this._toast = "";
      this._render();
    }));
    root.querySelector("[data-do='refresh']").addEventListener("click", () => {
      this._toast = "Searching for speakers…";
      this._render();
      this._act("refresh", {}, "");
    });
    root.querySelectorAll("details.rooms").forEach((details) => details.addEventListener("toggle", () => {
      this._open = this._open || new Set();
      const id = details.closest("[data-group]").dataset.group;
      if (details.open) {
        this._open.add(id);
      } else {
        this._open.delete(id);
      }
    }));

    root.querySelectorAll("[data-group]").forEach((box) => {
      const group = box.dataset.group;
      box.querySelectorAll("button[data-do]").forEach((button) => button.addEventListener("click", () => {
        const op = button.dataset.do;
        const speaker = button.closest("[data-speaker]");
        if (op === "mute" || op === "speaker-mute") {
          const body = { muted: button.dataset.muted === "1" };
          if (speaker) {
            body.speaker = speaker.dataset.speaker;
          } else {
            body.group = group;
          }
          this._act(op, body);
        } else if (op === "leave") {
          this._act("leave", { speaker: speaker.dataset.speaker });
        } else {
          this._act(op, { group });
        }
      }));
      box.querySelectorAll("input[type='range']").forEach((slider) => {
        const hold = () => { this._busy = true; };
        slider.addEventListener("pointerdown", hold);
        slider.addEventListener("blur", () => { this._busy = false; });
        slider.addEventListener("input", () => {
          hold();
          slider.nextElementSibling.textContent = slider.value;
        });
        slider.addEventListener("change", () => {
          this._busy = false;
          const speaker = slider.closest("[data-speaker]");
          const volume = Number(slider.value);
          if (slider.dataset.do === "speaker-volume") {
            this._act("speaker-volume", { speaker: speaker.dataset.speaker, volume });
          } else {
            this._act("volume", { group, volume });
          }
        });
      });
      const join = box.querySelector("select[data-do='join']");
      if (join) {
        // an open list is not drawn away under the pointer
        join.addEventListener("focus", () => { this._busy = true; });
        join.addEventListener("blur", () => { this._busy = false; });
        join.addEventListener("change", () => {
          this._busy = false;
          if (join.value) {
            this._act("join", { group, speaker: join.value });
          }
        });
      }
    });

    const target = root.querySelector("select[data-do='target']");
    if (target) {
      target.addEventListener("change", () => {
        this._target = target.value;
        try {
          window.localStorage.setItem(this._key("target"), this._target);
        } catch (e) {
          // a browser that keeps nothing chooses again next time
        }
      });
    }
    root.querySelectorAll("[data-source]:not([data-play])").forEach((button) => button.addEventListener("click", () => {
      const source = this._sources.find((s) => s.id === button.dataset.source);
      this._browse = { source, path: [] };
      this._items = null;
      this._query = "";
      this._render();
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
// card needs.
class GofsCardEditor extends HTMLElement {
  setConfig(config) {
    this._config = { ...config };
    if (!this._drawn) {
      this._draw();
    }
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
        .gofs-editor input, .gofs-editor select { font: inherit; padding: 8px; border-radius: 6px;
          border: 1px solid var(--divider-color); background: var(--card-background-color); color: var(--primary-text-color); }
      </style>
      <div class="gofs-editor">
        <label>Address of go-fs<input name="url" placeholder="https://files.example.com"></label>
        <label>Token that sets allowHomeAssistant<input name="token" type="password" autocomplete="off" placeholder="gofs_…"></label>
        <label>Title<input name="title" placeholder="go-fs"></label>
        <label>Opens on<select name="view"><option value="speakers">Speakers</option><option value="browse">Browse</option></select></label>
      </div>`;
    this.querySelectorAll("input, select").forEach((field) => {
      field.value = this._config[field.name] || (field.name === "view" ? "speakers" : "");
      field.addEventListener("change", () => {
        const config = { ...this._config };
        if (field.value) {
          config[field.name] = field.value;
        } else {
          delete config[field.name];
        }
        this._config = config;
        this.dispatchEvent(new CustomEvent("config-changed", { detail: { config }, bubbles: true, composed: true }));
      });
    });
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
