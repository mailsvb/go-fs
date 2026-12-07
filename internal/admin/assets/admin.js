// The page is generated from the schema the server sends, which it in turn
// generates from the configuration struct. Nothing here knows the name of a
// single setting, so a key added to the configuration file shows up with no
// change to this file.
//
// The endpoints are asked for relative to the page, as values of the file
// server's go-fs marker, so the interface works under whatever folder it was
// opened in and reserves no name in the served one.

let schema = null;
let values = null;
// what each stored certificate or key actually is, keyed "ftps.cert", since
// base64 on its own tells the reader nothing
let summaries = {};
// placeholders are what the empty box of a key says, by its path in the file
let placeholders = {};
// the tab that is open, kept across a reload so that Apply does not send the
// reader back to the first one
let selected = 0;
// the subtab open in each section that has a row of them, by section key,
// kept across a reload the same way
const selectedSub = {};
// the records that are unfolded, remembered by the record object itself: the
// list is redrawn on every add and remove, and the objects survive that, while
// a fresh read of the file replaces them all and so folds everything up again
const openRecords = new WeakSet();
// the bearer tokens created on this page, keyed by their record. A token is
// shown only here and only until the file is read again: the record, and so
// the file, holds nothing but its hash
const newTokens = new WeakMap();
// what the key material in a record of a list is, by the record object: the
// server keys it by the record's place in the list, which a Remove changes, so
// it is read from there once, when the record is first drawn
const recordSummaries = new WeakMap();
// newRecoveryKeys are the recovery keys of the vaults made for servers since
// the page was read, by record, shown until it is read again.
const newRecoveryKeys = new WeakMap();
// the name each remote server has in the file, keyed by its record: the name
// can be changed on the page before Apply, and the dialog that edits the
// server has to tell the server which entry of the file it was
const storedServers = new WeakMap();
// the protocols a remote server may be reached with
let protocols = [];
// the kinds a package repository may be, and what the server says of each
// stored repository, by name: the key it signs with and how it is doing
let repositoryTypes = [];
let repositoryViews = {};
// the name each repository has in the file, keyed by its record, for the
// same reason as storedServers
const storedRepositories = new WeakMap();
// the protocols a sync may use, and what the server says of each stored
// sync, by name: how its runs went
let syncProtocols = [];
let syncViews = {};
// the name each sync has in the file, keyed by its record, for the same
// reason as storedServers
const storedSyncs = new WeakMap();
// what the update endpoint says about the running binary, or null where it
// does not answer this session: switched off, or not an admin. It is the one
// tab the schema does not describe, since it edits no key of the file
let update = null;
// what the update endpoint says about the latest release: null until it has
// been asked, then { checking: true }, { info } or { error }. It is asked once
// per page, in the background, since the answer comes from GitHub
let release = null;

const banner = document.getElementById("banner");
// beside the banner rather than in it, so that no other message hides it
const releaseNotice = document.getElementById("release-notice");
const tabs = document.getElementById("tabs");
const panels = document.getElementById("panels");
const footer = document.getElementById("footer");
const status = document.getElementById("status");
const applyButton = document.getElementById("apply");

function say(text, good) {
  banner.textContent = text;
  banner.classList.toggle("good", good === true);
  banner.hidden = text === "";
}

async function load() {
  const answer = await fetch("?go-fs=admin-config", { headers: { Accept: "application/json" } });
  if (!answer.ok) {
    say("The configuration could not be read: " + (await answer.text()));
    return;
  }
  const state = await answer.json();
  schema = state.schema;
  values = state.values;
  summaries = state.summaries || {};
  placeholders = state.placeholders || {};
  protocols = state.protocols || [];
  repositoryTypes = state.repositoryTypes || [];
  repositoryViews = state.repositories || {};
  syncProtocols = state.syncProtocols || [];
  syncViews = state.syncs || {};
  schema.sections.forEach((section) => {
    if (section.direct && section.tables[0].create === "server") {
      (values[section.key] || []).forEach((record) => storedServers.set(record, record.name));
    }
    if (section.direct && section.tables[0].create === "repository") {
      (values[section.key] || []).forEach((record) => storedRepositories.set(record, record.name));
    }
    if (section.direct && section.tables[0].create === "sync") {
      (values[section.key] || []).forEach((record) => storedSyncs.set(record, record.name));
    }
  });

  document.getElementById("path").textContent = state.path;
  if (!state.writable) {
    say("This file cannot be written, so Apply will fail: " + state.writeError);
  } else if (!state.reload) {
    say("general.reloadConfig is off, so a change is written to the file but only "
      + "takes effect when go-fs is restarted.", true);
  } else {
    say("");
  }
  applyButton.disabled = !state.writable;
  update = await updateInfo();

  render();
  footer.hidden = false;
  if (Object.values(syncViews).some((view) => view.status && view.status.running)) {
    watchSyncs();
  }
  if (update && release === null) {
    checkRelease(false);
  }
}

// checkRelease asks the update endpoint about the latest release and shows
// the answer on the update tab, and above the tabs when it is newer.
async function checkRelease(refresh) {
  release = { checking: true };
  showRelease();
  try {
    const answer = await fetch("?go-fs=update&release=latest" + (refresh ? "&refresh=1" : ""),
      { headers: { Accept: "application/json" } });
    const text = await answer.text();
    if (!answer.ok) {
      throw new Error(text.trim() || answer.statusText);
    }
    release = { info: JSON.parse(text) };
  } catch (error) {
    release = { error: error.message };
  }
  showRelease();
}

// updateInfo asks the update endpoint what is running. Anything but an answer
// means there is no update tab to show.
async function updateInfo() {
  try {
    const answer = await fetch("?go-fs=update", { headers: { Accept: "application/json" } });
    return answer.ok ? await answer.json() : null;
  } catch (error) {
    return null;
  }
}

function render() {
  tabs.replaceChildren();
  panels.replaceChildren();
  schema.sections.forEach((section, index) => {
    tabs.append(tab(section, index));
    panels.append(panel(section, index));
  });
  if (update) {
    const index = schema.sections.length;
    const button = tab({ label: "UPDATE" }, index);
    button.id = "update-tab";
    tabs.append(button);
    panels.append(updatePanel(index));
    showRelease();
  }
  select(Math.min(selected, tabs.children.length - 1));
}

function tab(section, index) {
  return tabButton(section.label, () => select(index));
}

function tabButton(label, open) {
  const button = document.createElement("button");
  button.type = "button";
  button.textContent = label;
  button.setAttribute("role", "tab");
  button.addEventListener("click", open);
  return button;
}

function select(index) {
  selected = index;
  Array.from(tabs.children).forEach((button, i) =>
    button.setAttribute("aria-selected", String(i === index)));
  Array.from(panels.children).forEach((section, i) => (section.hidden = i !== index));
  reveal(tabs.children[index]);
  const shown = panels.children[index];
  if (shown) {
    shown.querySelectorAll('.subtabs > [aria-selected="true"]').forEach(reveal);
  }
}

// reveal scrolls a row of tabs sideways until the tab is in it. On a phone a
// row is one line that scrolls rather than wraps, and the tab picked, or the
// one the page opened on, may be beyond its edge. Only the row moves, never
// the page.
function reveal(button) {
  const row = button && button.parentElement;
  if (!row || row.scrollWidth <= row.clientWidth) {
    return;
  }
  const box = row.getBoundingClientRect();
  const tab = button.getBoundingClientRect();
  const margin = 24;
  if (tab.left < box.left + margin) {
    row.scrollLeft -= box.left + margin - tab.left;
  } else if (tab.right > box.right - margin) {
    row.scrollLeft += tab.right - (box.right - margin);
  }
}

function panel(section, index) {
  const element = document.createElement("section");
  element.hidden = index !== selected;
  if (!section.subsections || section.subsections.length === 0) {
    element.append(...sectionBody(section, values[section.key], section.key));
    return element;
  }

  // a section with tables nested in it, [general.ssh] and the like, gets a
  // row of tabs of its own: main for the keys of the section itself, then
  // one per nested table, each with its own description, and one per list
  // that repeats in it, [[general.cleanup]] and the like. A section with no
  // keys of its own, [http], whose keys are all in its tables, has no such
  // first tab; its description stands above the row instead.
  const own = Object.assign({}, section, { tables: [] });
  const hasOwn = section.fields.length > 0;
  const parts = (hasOwn ? [{ key: "main", body: sectionBody(own, values[section.key], section.key) }] : [])
    .concat(section.subsections.map((sub) => ({
      key: sub.key,
      body: sectionBody(sub, values[section.key][sub.key], section.key + "." + sub.key),
    })))
    .concat((section.tables || []).map((table) => ({
      key: table.key,
      body: [tableBlock(values[section.key], table.key, table, section.key + "." + table.key)],
    })));
  const row = document.createElement("nav");
  row.className = "subtabs";
  row.setAttribute("role", "tablist");
  row.setAttribute("aria-label", section.label);
  const bodies = parts.map((part) => {
    const body = document.createElement("div");
    body.append(...part.body);
    return body;
  });
  const show = (i) => {
    selectedSub[section.key] = parts[i].key;
    Array.from(row.children).forEach((button, j) =>
      button.setAttribute("aria-selected", String(j === i)));
    bodies.forEach((body, j) => (body.hidden = j !== i));
    reveal(row.children[i]);
  };
  parts.forEach((part, i) => row.append(tabButton(part.key, () => show(i))));
  if (!hasOwn && section.help) {
    element.append(paragraph(section.help, "section-help"));
  }
  element.append(row, ...bodies);
  show(Math.max(0, parts.findIndex((part) => part.key === selectedSub[section.key])));
  return element;
}

// sectionBody is what one table of the file is shown as: its description,
// its keys, and the lists that repeat in it. path is its name in the file,
// "ftp" or "general.ssh", which the lists and the key material are found by.
function sectionBody(section, holder, path) {
  const parts = [];
  if (section.help) {
    parts.push(paragraph(section.help, "section-help"));
  }
  if (section.direct) {
    // the section is the list itself, [[users]] at the top of the file
    parts.push(tableBlock(values, section.key, section.tables[0], ""));
    return parts;
  }
  parts.push(fieldGrid(section.fields, holder, path));
  (section.tables || []).forEach((table) => {
    parts.push(tableBlock(holder, table.key, table, path + "." + table.key));
  });
  return parts;
}

// updatePanel is the tab that installs a new go-fs binary: the latest release,
// which the server downloads itself, or an update file uploaded here. Either
// way the server checks its signature, its platform and that it runs, and
// answers before it restarts into it.
function updatePanel(index) {
  const element = document.createElement("section");
  element.hidden = index !== selected;
  element.className = "update";
  const latest = document.createElement("div");
  latest.id = "release";
  latest.className = "release";
  if (update.managedBy) {
    // a package or an image owns the executable, and only its newer version
    // replaces it
    element.append(
      paragraph("Running go-fs " + update.version + " for " + update.os + "/" + update.arch
        + " from " + update.executable + ", " + managedOrigin() + ".",
        "update-current"),
      latest,
      paragraph(managedHelp(), "section-help"));
    return element;
  }
  element.append(
    paragraph("Running go-fs " + update.version + " for " + update.os + "/" + update.arch
      + " from " + update.executable + ".", "update-current"),
    latest,
    paragraph("Or upload the go-fs_<version>_" + update.os + "_" + update.arch + ".update file "
      + "of a release yourself, for a server that cannot reach GitHub. Either way the file is "
      + "accepted only when it is signed with a key built into the running binary ("
      + (update.keys.length ? update.keys.join(", ") : "this build has none")
      + ") and is built for this platform. go-fs then replaces its executable, keeping the "
      + "previous one beside it as .old, and restarts. You stay logged in, unless "
      + "http.httpSessionTokenSecret could not be stored in the configuration file.",
      "section-help"));

  const input = document.createElement("input");
  input.type = "file";
  input.accept = ".update";
  const button = document.createElement("button");
  button.type = "button";
  button.className = "plain";
  button.textContent = "Upload and restart";
  button.disabled = true;
  input.addEventListener("change", () => (button.disabled = input.files.length === 0));
  button.addEventListener("click", async () => {
    const file = input.files[0];
    if (!file) return;
    say("Uploading " + file.name + "...", true);
    await install(() => fetch("?go-fs=update", {
      method: "PUT",
      headers: { "Content-Type": "application/octet-stream" },
      body: file,
    }));
  });

  const row = document.createElement("div");
  row.className = "update-upload update-file";
  row.append(input, button);
  element.append(row);
  return element;
}

// managedOrigin says what put the executable of a managed go-fs in place.
function managedOrigin() {
  if (update.managedBy === "docker") return "from the container image";
  return "installed by the " + update.managedBy + " package";
}

// managedHelp says how a go-fs that a package installed is updated: by the
// package of the newer release, which keeps the configuration as it is. A
// container is updated by the image of the newer release, and keeps the
// configuration in its volume.
function managedHelp() {
  if (update.managedBy === "docker") {
    return "Updates come as a new container image: docker pull ghcr.io/mailsvb/go-fs:latest, "
      + "then recreate the container; the configuration in the /var/lib/go-fs volume is kept.";
  }
  return "Updates come as a new " + update.managedBy + " package from the go-fs repository: "
    + "zypper update go-fs or dnf upgrade go-fs, which restarts the service; the configuration "
    + "file is kept.";
}

// showRelease draws what is known about the latest release: a mark on the
// update tab when it is newer, and on the tab itself what it is and the
// button that installs it.
function showRelease() {
  const button = document.getElementById("update-tab");
  const holder = document.getElementById("release");
  if (!button || !holder) return;
  const info = release && release.info;
  button.textContent = "UPDATE";
  button.classList.toggle("has-update", Boolean(info && info.newer));
  releaseNotice.hidden = !(info && info.newer);
  if (info && info.newer) {
    button.append(span(info.version, "badge"));
    const open = document.createElement("button");
    open.type = "button";
    open.className = "link";
    open.textContent = "Open the UPDATE tab";
    open.addEventListener("click", () => select(schema.sections.length));
    releaseNotice.replaceChildren("go-fs " + info.version + " is available, this server runs "
      + info.current + ". ", open);
  }

  const again = plainButton("Check again", () => checkRelease(true));
  if (!release || release.checking) {
    holder.replaceChildren(paragraph("Checking GitHub for the latest release...", "release-status"));
    return;
  }
  if (release.error) {
    holder.replaceChildren(
      paragraph("The latest release could not be looked up: " + release.error, "release-status"),
      again);
    return;
  }

  const notes = document.createElement("a");
  notes.href = info.url;
  notes.target = "_blank";
  notes.rel = "noopener noreferrer";
  notes.textContent = "release notes";
  const published = info.published ? new Date(info.published) : null;
  const when = published && !isNaN(published) ? ", published " + published.toLocaleDateString() : "";

  if (!info.newer) {
    const text = info.version === info.current
      ? "This is the latest release, go-fs " + info.version + when + " ("
      : "The latest release is go-fs " + info.version + when + ", which is not newer (";
    const status = paragraph(text, "release-status");
    status.append(notes, ").");
    holder.replaceChildren(status, again);
    return;
  }

  const status = paragraph("go-fs " + info.version + " is available" + when + " (", "release-status release-new");
  status.append(notes, ").");
  if (update.managedBy) {
    status.append(update.managedBy === "docker"
      ? " Pull its container image, it cannot be installed from here."
      : " Install it with its " + update.managedBy + " package, it cannot be installed from here.");
    holder.replaceChildren(status, again);
    return;
  }
  if (!info.asset) {
    status.append(" It has no update file for " + update.os + "/" + update.arch
      + ", so it cannot be installed from here.");
    holder.replaceChildren(status, again);
    return;
  }
  const install = document.createElement("button");
  install.type = "button";
  install.className = "primary";
  install.textContent = "Update to " + info.version + " and restart";
  install.addEventListener("click", () => installRelease(info));
  const row = document.createElement("div");
  row.className = "update-upload";
  row.append(install, again);
  holder.replaceChildren(status, row);
}

// installRelease has go-fs download and install the latest release.
async function installRelease(info) {
  if (!confirm("Download go-fs " + info.version + " from GitHub, install it and restart go-fs?")) {
    return;
  }
  say("Downloading and checking go-fs " + info.version + "...", true);
  await install(() => fetch("?go-fs=update&release=latest", { method: "POST" }));
}

// install sends an update with send and waits for the restart it leads to.
// Every control on the update tab is off meanwhile, and on again when the
// update was not accepted.
async function install(send) {
  const controls = Array.from(panels.querySelectorAll(".update button, .update input"));
  controls.forEach((control) => (control.disabled = true));
  try {
    const answer = await send();
    const text = await answer.text();
    if (!answer.ok) {
      throw new Error(text.trim() || answer.statusText);
    }
    const result = JSON.parse(text);
    say("go-fs " + result.version + " was accepted, restarting...", true);
    await awaitRestart(result.previous);
  } catch (error) {
    say("The update was not accepted: " + error.message);
    controls.forEach((control) => (control.disabled = false));
    // the upload button stays off until a file is chosen
    const input = panels.querySelector(".update-file input");
    const upload = panels.querySelector(".update-file button");
    if (input && upload) upload.disabled = input.files.length === 0;
  }
}

// awaitRestart waits for go-fs to come back and then reloads the page. It is
// back once it answers as another version, or answers at all after it was
// seen to be down, which also covers an upload of the same version. A 401 is
// the session that did not survive the restart; the reload leads to the login.
async function awaitRestart(previous) {
  let wentDown = false;
  for (let attempt = 0; attempt < 60; attempt++) {
    await new Promise((resolve) => setTimeout(resolve, 1000));
    try {
      const answer = await fetch("?go-fs=update", { headers: { Accept: "application/json" } });
      if (answer.status === 401) break;
      if (answer.ok) {
        const info = await answer.json();
        if (info.version !== previous || wentDown) break;
      }
    } catch (error) {
      wentDown = true;
    }
  }
  location.reload();
}

// fieldGrid lays out the plain keys of a section or of one record: one row
// per key, holding its name, its input, a help icon and the cell the help
// floats from. Every row has all four cells, so that a key with nothing to say
// keeps the rows below it aligned.
function fieldGrid(fields, holder, section) {
  const grid = document.createElement("div");
  grid.className = "fields";
  fields.forEach((field) => {
    const label = document.createElement("label");
    label.textContent = field.label;
    const input = field.upload
      ? materialEditor(field, holder, section)
      : editor(field, holder, section ? section + "." + field.key : "");
    label.htmlFor = input.id;
    // the value's cell, which a phone widens while it is being typed in
    input.element.classList.add("value");
    grid.append(label, input.element, ...helpCells(field));
  });
  return grid;
}

// helpCells is the icon that opens a key's description and the cell to its
// right that it opens into. The description floats above the rows below it
// rather than making its own row taller, so only one is open at a time, and a
// click beside it or Escape closes it. The text lives in the cell only while
// it is open, so what is not shown is not read out either.
function helpCells(field) {
  const text = document.createElement("div");
  text.className = "help-text";
  if (!field.help) {
    return [span("", "help-toggle none"), text];
  }
  const toggle = document.createElement("button");
  toggle.type = "button";
  toggle.className = "help-toggle";
  toggle.setAttribute("aria-label", "help for " + field.label);
  toggle.append(span("?", "ring"));
  const pop = document.createElement("div");
  pop.className = "help-pop";
  pop.id = "help-" + ++sequence;
  pop.textContent = field.help;
  toggle.setAttribute("aria-controls", pop.id);
  const help = {
    toggle,
    pop,
    show(open) {
      if (open && openHelp && openHelp !== help) {
        openHelp.show(false);
      }
      toggle.setAttribute("aria-expanded", String(open));
      text.replaceChildren(...(open ? [pop] : []));
      if (open) {
        openHelp = help;
      } else if (openHelp === help) {
        openHelp = null;
      }
    },
  };
  toggle.addEventListener("click", () =>
    help.show(toggle.getAttribute("aria-expanded") !== "true"));
  help.show(false);
  return [toggle, text];
}

// openHelp is the description that is open, if one is: its toggle, the box
// it floats in, and show, which opens or closes it.
let openHelp = null;
document.addEventListener("click", (event) => {
  if (openHelp && !openHelp.toggle.contains(event.target) &&
      !openHelp.pop.contains(event.target)) {
    openHelp.show(false);
  }
}, true);
document.addEventListener("keydown", (event) => {
  if (event.key === "Escape" && openHelp) {
    const toggle = openHelp.toggle;
    openHelp.show(false);
    toggle.focus();
  }
});

// A table that repeats in the file, [[users]] and the like, is shown as a list
// with one record per entry, each of which can be removed, and an Add button
// that appends an empty one. The records live in holder[key]; heading is what
// the list is titled with, empty for a list that is a tab of its own.
//
// Each record folds up to one line, and starts folded: a long account list
// reads as a list of names, and one of them opens to be edited.
function tableBlock(holder, key, table, heading) {
  const block = document.createElement("div");
  block.className = "table";

  if (heading) {
    const title = document.createElement("h3");
    title.textContent = heading;
    block.append(title);
  }
  if (table.help) {
    block.append(paragraph(table.help, "help"));
  }

  const list = document.createElement("div");
  block.append(list);

  const draw = () => {
    list.replaceChildren();
    const records = holder[key] || [];
    if (records.length === 0) {
      list.append(paragraph("No entries.", "empty"));
    }
    records.forEach((record, i) => {
      if (!recordSummaries.has(record)) {
        const own = {};
        table.fields.forEach((field) => {
          if (field.upload) own[field.key] = summaries[heading + "." + i + "." + field.key] || "";
        });
        recordSummaries.set(record, own);
      }
      const card = document.createElement("details");
      card.className = "record";
      card.open = openRecords.has(record);
      card.addEventListener("toggle", () => {
        if (card.open) openRecords.add(record);
        else openRecords.delete(record);
      });

      const summary = document.createElement("summary");
      summary.append(span(table.key + " " + (i + 1), "ordinal"));
      const title = span(describe(table, record), "title");
      summary.append(title);

      if (table.create === "server") {
        // the login of a server is changed in the dialog, which logs in
        // with it before storing it
        const edit = document.createElement("button");
        edit.type = "button";
        edit.className = "plain edit";
        edit.textContent = "Edit…";
        edit.addEventListener("click", (event) => {
          event.preventDefault();
          event.stopPropagation();
          serverDialog.open(table, record, () => draw());
        });
        summary.append(edit);
      }
      if (table.create === "repository") {
        // the kind, the folder and the key are changed in the dialog
        const edit = document.createElement("button");
        edit.type = "button";
        edit.className = "plain edit";
        edit.textContent = "Edit…";
        edit.addEventListener("click", (event) => {
          event.preventDefault();
          event.stopPropagation();
          repositoryDialog.open(record, () => draw());
        });
        summary.append(edit);
      }
      if (table.create === "sync") {
        // where a sync goes and when it runs is changed in the dialog
        const edit = document.createElement("button");
        edit.type = "button";
        edit.className = "plain edit";
        edit.textContent = "Edit…";
        edit.addEventListener("click", (event) => {
          event.preventDefault();
          event.stopPropagation();
          syncDialog.open(record, () => draw());
        });
        summary.append(edit);
        if (storedSyncs.has(record)) {
          summary.append(runNowButton(storedSyncs.get(record)));
        }
      }

      const remove = document.createElement("button");
      remove.type = "button";
      remove.className = "plain remove";
      remove.textContent = "Remove";
      remove.addEventListener("click", (event) => {
        // a button inside the summary would otherwise fold it too
        event.preventDefault();
        event.stopPropagation();
        records.splice(i, 1);
        draw();
      });
      summary.append(remove);
      card.append(summary);

      if (newTokens.has(record)) {
        card.append(tokenNotice(newTokens.get(record), "Copy this token now: it is shown only until the page "
          + "is read again, and it is accepted once Apply has written it. Send it as "
          + "\"Authorization: Bearer <token>\"."));
      }
      if (newRecoveryKeys.has(record)) {
        card.append(tokenNotice(newRecoveryKeys.get(record), "Store this recovery key of the new vault somewhere "
          + "safe now: it is shown only until the page is read again, and it opens the vault whatever its "
          + "password. go-fs keeps it nowhere."));
      }
      if (table.create === "repository" && storedRepositories.has(record)) {
        card.append(repositoryView(record, repositoryViews[storedRepositories.get(record)]));
      }
      if (table.create === "sync" && storedSyncs.has(record)) {
        card.append(syncView(storedSyncs.get(record)));
      }
      card.append(fieldGrid(table.fields, record, ""));
      // the line the record folds up to follows what is typed into it
      const refresh = () => (title.textContent = describe(table, record));
      card.addEventListener("input", refresh);
      card.addEventListener("change", refresh);
      list.append(card);
    });
  };

  const append = (record) => {
    if (!holder[key]) {
      holder[key] = [];
    }
    holder[key].push(record);
    // a new record is there to be filled in, so it starts open
    openRecords.add(record);
    draw();
  };

  draw();
  if (table.create === "token") {
    block.append(tokenCreator(table, (record) => {
      append(record);
      list.lastElementChild.scrollIntoView({ block: "nearest" });
    }));
    return block;
  }

  if (table.create === "server") {
    block.append(plainButton("Add server…", () =>
      serverDialog.open(table, null, (record) => {
        append(record);
        list.lastElementChild.scrollIntoView({ block: "nearest" });
      })));
    return block;
  }

  if (table.create === "repository") {
    block.append(plainButton("Add repository…", () =>
      repositoryDialog.open(null, (record) => {
        append(record);
        list.lastElementChild.scrollIntoView({ block: "nearest" });
      })));
    return block;
  }

  if (table.create === "sync") {
    block.append(plainButton("Add sync…", () =>
      syncDialog.open(null, (record) => {
        append(record);
        list.lastElementChild.scrollIntoView({ block: "nearest" });
      })));
    return block;
  }

  const add = document.createElement("button");
  add.type = "button";
  add.className = "plain";
  add.textContent = "Add " + table.key;
  add.addEventListener("click", () => {
    append(blank(table.fields));
    const first = list.lastElementChild.querySelector("input, textarea");
    if (first) first.focus();
  });
  block.append(add);
  return block;
}

// tokenCreator is the Add button of a list whose records the server makes: a
// bearer token is random, and the file keeps only its hash, so a new one is
// asked for with a name and a lifetime rather than typed in. done is handed
// the new record.
function tokenCreator(table, done) {
  const form = document.createElement("div");
  form.className = "create";

  const name = document.createElement("input");
  name.type = "text";
  name.id = "field-" + ++sequence;
  name.spellcheck = false;
  name.placeholder = "what uses it, e.g. backup-job";
  const nameLabel = document.createElement("label");
  nameLabel.textContent = "name";
  nameLabel.htmlFor = name.id;

  const days = document.createElement("input");
  days.type = "number";
  days.id = "field-" + ++sequence;
  days.min = "0";
  days.step = "1";
  days.value = "0";
  const daysLabel = document.createElement("label");
  daysLabel.textContent = "lifetime in days (0 = never expires)";
  daysLabel.htmlFor = days.id;

  const problem = paragraph("", "problem");
  problem.hidden = true;
  const report = (text) => {
    problem.textContent = text;
    problem.hidden = text === "";
  };

  const create = plainButton("Create " + table.key.replace(/s$/, ""), async () => {
    report("");
    const label = name.value.trim();
    if (label === "") {
      report("A token needs a name.");
      name.focus();
      return;
    }
    const lifetime = Number(days.value || "0");
    if (!Number.isInteger(lifetime) || lifetime < 0) {
      report("The lifetime is a whole number of days, 0 for a token that never expires.");
      days.focus();
      return;
    }
    try {
      const result = await post("?go-fs=admin-generate",
        { kind: "token", name: label, days: lifetime });
      const record = blank(table.fields);
      record.name = label;
      record.hash = result.hash;
      record.expires = result.expires;
      newTokens.set(record, result.value);
      name.value = "";
      days.value = "0";
      done(record);
    } catch (error) {
      report(String(error.message || error));
    }
  });

  const row = document.createElement("div");
  row.className = "inputs";
  row.append(nameLabel, name, daysLabel, days, create);
  form.append(row, problem);
  return form;
}

// serverDialog adds and edits a remote server. It asks the server for the key
// the host shows, the admin accepts it, and the server logs in with the login
// and that key before it writes the entry into the file, at once and with
// nothing else of the page. The record on the page is then what the file
// holds. A protocol reached by an address and a token, Artifactory, asks for
// those in place of the host and the login, and shows no key.
const serverDialog = (() => {
  const dialog = document.getElementById("server-dialog");
  const form = dialog.querySelector("form");
  const title = dialog.querySelector("#server-title");
  const keyBox = dialog.querySelector(".hostkey");
  const note = keyBox.querySelector(".note");
  const keyHost = keyBox.querySelector(".host");
  const keyType = keyBox.querySelector(".fingerprint .type");
  const keyPrint = keyBox.querySelector(".fingerprint code");
  const progress = dialog.querySelector(".progress");
  const connect = form.querySelector("button[value='connect']");
  const save = form.querySelector("button[value='save']");
  const field = (name) => form.elements[name];

  // record is the server edited, null for a new one; done is told the
  // record once it is stored; key is the fingerprint the host showed
  let record = null;
  let done = null;
  let key = "";
  let step = "connect";
  // asked counts the questions put to the server, so that the answer to one
  // that was overtaken is dropped
  let asked = 0;

  const protocol = () => protocols.find((p) => p.id === field("type").value) || null;

  // shape is how the protocol chosen is logged in to: a host and a login, an
  // address and a token, or a container registry
  const shape = () => {
    const chosen = protocol();
    if (chosen && chosen.registry) return "registry";
    if (chosen && chosen.token) return "token";
    return "host";
  };

  // materials are the certificates and the key of a registry, base64 of
  // their PEM as the file holds them; a key left "" keeps the one stored
  const materials = { clientCert: "", clientKey: "", caCert: "" };
  let storedKey = false;
  const materialBoxes = Array.from(form.querySelectorAll("[data-material]"));

  function describeMaterials() {
    materialBoxes.forEach((box) => {
      const name = box.dataset.material;
      const summary = box.querySelector(".summary");
      if (box.dataset.summary) {
        summary.textContent = box.dataset.summary;
      } else if (name === "clientKey") {
        summary.textContent = storedKey && materials.clientCert
          ? "stored; kept unless another is uploaded" : "none";
      } else {
        summary.textContent = materials[name] ? "stored" : "none";
      }
      summary.classList.toggle("none", summary.textContent === "none");
      const clear = box.querySelector("button[value='clear']");
      clear.hidden = name === "clientKey";
    });
  }

  materialBoxes.forEach((box) => {
    const name = box.dataset.material;
    const picker = box.querySelector("input[type='file']");
    box.querySelector("button[value='upload']").addEventListener("click", () => picker.click());
    box.querySelector("button[value='clear']").addEventListener("click", () => {
      materials[name] = "";
      delete box.dataset.summary;
      if (name === "clientCert") {
        // the key goes with its certificate
        materials.clientKey = "";
        storedKey = false;
        delete form.querySelector("[data-material='clientKey']").dataset.summary;
      }
      describeMaterials();
      forget();
    });
    picker.addEventListener("change", async () => {
      const file = picker.files[0];
      picker.value = "";
      if (!file) return;
      try {
        const result = await post("?go-fs=admin-upload", {
          kind: box.dataset.kind,
          filename: file.name,
          content: await base64Of(file),
        });
        materials[name] = result.value;
        box.dataset.summary = result.summary || "uploaded";
        describeMaterials();
        forget();
      } catch (error) {
        tell(String(error.message || error), true);
      }
    });
  });

  function tell(text, bad) {
    progress.textContent = text;
    progress.classList.toggle("bad", bad === true);
    progress.hidden = text === "";
  }

  function show(next) {
    step = next;
    keyBox.hidden = next !== "hostkey";
    connect.hidden = next !== "connect";
    save.hidden = next !== "hostkey";
  }

  // a field of the login the protocol does not use is hidden, and disabled
  // so that the form does not ask for it; a button is hidden by the step
  // alone, and is ready once it is shown
  function working(on) {
    Array.from(form.elements).forEach((element) => {
      if (element.value === "cancel") return;
      // a file picker is hidden behind its button, which is what is shown
      element.disabled = on || (element.tagName !== "BUTTON" && element.type !== "file" && element.hidden);
    });
  }

  // fields shows the fields of the login the protocol chosen asks for, and
  // those of the vault but for a registry
  function fields() {
    const now = shape();
    const auth = field("auth").value;
    form.querySelectorAll("[data-login]").forEach((element) => {
      let shown = element.dataset.login.split(" ").includes(now);
      // a registry asks for what its way of logging in takes
      if (shown && now === "registry" && element.dataset.auth) {
        shown = element.dataset.auth.split(" ").includes(auth);
      }
      element.hidden = !shown;
      if (element.tagName === "INPUT" || element.tagName === "SELECT") element.disabled = element.hidden;
    });
    // a registry may log in by a token with no username
    field("username").required = !(now === "registry" && auth !== "basic");
    field("username").placeholder = now === "registry" && auth === "bearer"
      ? "optional: where the token is exchanged with it" : "";
    form.querySelectorAll("[data-vault]").forEach((element) => {
      element.hidden = now === "registry";
      if (element.tagName !== "LABEL") element.disabled = element.hidden;
    });
  }

  // what the dialog knows of the host is forgotten once the login changes
  function forget() {
    asked++;
    key = "";
    tell("");
    show("connect");
  }

  function login() {
    return {
      name: field("name").value.trim(),
      type: field("type").value,
      host: field("host").value.trim(),
      port: Number(field("port").value) || 0,
      username: field("username").value.trim(),
      password: field("password").value,
      url: field("url").value.trim(),
      token: field("token").value.trim(),
      auth: shape() === "registry" ? field("auth").value : "",
      clientCert: shape() === "registry" ? materials.clientCert : "",
      clientKey: shape() === "registry" ? materials.clientKey : "",
      caCert: shape() === "registry" ? materials.caCert : "",
      skipVerify: shape() === "registry" && !field("verify").checked,
      vaultPath: shape() !== "registry" ? field("vaultPath").value.trim() : "",
      vaultPassword: shape() !== "registry" ? field("vaultPassword").value : "",
      createVault: shape() !== "registry" && field("createVault").checked,
    };
  }

  // a host the key of which is accepted as stored is the one the record has
  function sameHost() {
    const now = login();
    const port = (p) => Number(p) || (protocol() ? protocol().defaultPort : 0);
    return record !== null && now.type === record.type && now.host === record.host &&
      port(now.port) === port(record.port);
  }

  async function connectHost() {
    const ticket = ++asked;
    working(true);
    tell("Connecting…");
    try {
      if (protocol() && !protocol().hostKey) {
        // a host that shows no key is logged in to at once
        await store(ticket);
        return;
      }
      const view = await post("?go-fs=admin-server-hostkey", { server: login() });
      if (ticket !== asked) return;
      working(false);
      tell("");
      key = view.fingerprint;
      const before = sameHost() ? record.hostKeyFingerprint : "";
      if (before && before === key) {
        note.textContent = "This is the key the server is stored with.";
        note.classList.remove("bad");
      } else if (before) {
        note.textContent = "This is not the key the server is stored with. That happens when the host "
          + "was set up anew, and when someone stands between it and go-fs. Do not accept it unless you "
          + "know why it changed.";
        note.classList.add("bad");
      } else {
        note.textContent = "";
      }
      note.hidden = note.textContent === "";
      keyHost.textContent = view.host;
      keyType.textContent = view.keyType;
      keyPrint.textContent = view.fingerprint;
      show("hostkey");
      save.focus();
    } catch (error) {
      if (ticket !== asked) return;
      working(false);
      tell(String(error.message || error), true);
      show("connect");
    }
  }

  async function store(ticket) {
    working(true);
    tell("Logging in…");
    try {
      const result = await post("?go-fs=admin-server-save", {
        was: record ? storedServers.get(record) || "" : "",
        server: login(),
        hostKey: key,
      });
      if (ticket !== asked) return;
      working(false);
      const stored = record || {};
      Object.assign(stored, result.record);
      storedServers.set(stored, stored.name);
      if (result.recoveryKey) {
        newRecoveryKeys.set(stored, result.recoveryKey);
        openRecords.add(stored);
      }
      dialog.close();
      say("The server " + stored.name + " was logged in to and written to " + result.path
        + (result.reload ? ", and is offered from the next reload of the file on." : "; it is offered once go-fs is restarted."), true);
      done(stored);
    } catch (error) {
      if (ticket !== asked) return;
      working(false);
      tell(String(error.message || error), true);
      show(key ? "hostkey" : "connect");
    }
  }

  form.addEventListener("input", (event) => {
    // the name is not the login: the key that was shown still holds
    if (event.target !== field("name") && (step !== "connect" || key)) {
      forget();
    }
  });

  field("type").addEventListener("change", () => {
    const chosen = protocol();
    if (chosen && chosen.defaultPort) field("port").value = String(chosen.defaultPort);
    field("url").placeholder = shape() === "registry"
      ? "https://acme.jfrog.io, or …/artifactory/api/docker/<repository>" : "https://acme.jfrog.io";
    fields();
  });

  field("auth").addEventListener("change", fields);

  // Enter presses whichever button acts first in the form, so what is done
  // is decided by the step rather than by the button.
  form.addEventListener("submit", (event) => {
    const pressed = event.submitter ? event.submitter.value : "";
    if (pressed === "cancel") {
      return;
    }
    event.preventDefault();
    if (step === "connect") {
      connectHost();
    } else {
      store(++asked);
    }
  });

  dialog.addEventListener("close", () => {
    asked++;
    working(false);
  });

  function open(table, edited, then) {
    record = edited;
    done = then;
    title.textContent = edited ? "Edit server " + edited.name : "Add server";
    const select = field("type");
    select.replaceChildren(...protocols.map((p) => {
      const option = document.createElement("option");
      option.value = p.id;
      option.textContent = p.label;
      return option;
    }));
    const from = edited || {};
    select.value = from.type || (protocols[0] ? protocols[0].id : "");
    field("name").value = from.name || "";
    field("host").value = from.host || "";
    field("port").value = String(from.port || (protocol() ? protocol().defaultPort : ""));
    field("username").value = from.username || "";
    field("password").value = "";
    field("url").value = from.url || "";
    field("token").value = "";
    field("auth").value = from.auth || "none";
    field("verify").checked = !from.skipVerify;
    materials.clientCert = from.clientCert || "";
    materials.caCert = from.caCert || "";
    materials.clientKey = "";
    storedKey = Boolean(from.clientKey);
    materialBoxes.forEach((box) => delete box.dataset.summary);
    describeMaterials();
    field("url").placeholder = shape() === "registry"
      ? "https://acme.jfrog.io, or …/artifactory/api/docker/<repository>" : "https://acme.jfrog.io";
    field("vaultPath").value = from.vaultPath || "";
    field("vaultPassword").value = "";
    field("createVault").checked = false;
    // an edit keeps the password and the token stored unless another is
    // typed in
    field("password").placeholder = edited ? "unchanged unless typed in" : "";
    field("token").placeholder = edited ? "unchanged unless typed in" : "sent as Authorization: Bearer";
    field("vaultPassword").placeholder = edited && from.vaultPath ? "unchanged unless typed in" : "";
    fields();
    forget();
    working(false);
    dialog.showModal();
    const first = shape() === "host" ? "host" : "url";
    field(edited ? first : "name").focus();
  }

  return { open };
})();

// repositoryView is what a stored repository's record shows besides its
// keys: the key it signs with, how it did the last time it looked at its
// folder, and how a client adds it.
function repositoryView(record, view) {
  const box = document.createElement("div");
  box.className = "token-notice repository-view";
  view = view || {};
  if (view.key) {
    box.append(paragraph("Signs with " + view.key + ".", ""));
  }
  const status = view.status;
  if (!status) {
    box.append(paragraph("Not running yet: it starts once go-fs has read the file again.", ""));
  } else {
    const count = (n, one, many) => n === 1 ? "1 " + one : n + " " + many;
    let text;
    if (record.type === "jellyfin" || record.type === "subsonic") {
      text = status.built
        ? count(status.packages, "track", "tracks") + " on " + count(status.albums || 0, "album", "albums")
          + ", library built " + when(status.built) + "."
        : "The library is not built yet.";
    } else if (record.type === "radio") {
      text = status.checked
        ? count(status.stations || 0, "radio station", "radio stations") + ", kept on the Radio page."
        : "The folder has not been looked at yet.";
    } else {
      text = status.built
        ? count(status.packages, "package", "packages") + ", metadata written " + when(status.built) + "."
        : "No metadata written yet.";
    }
    if (status.checked) text += " Folder last looked at " + when(status.checked) + ".";
    box.append(paragraph(text, ""));
    if (status.error) {
      box.append(paragraph(status.error, "bad"));
    }
    const skipped = Object.entries(status.skipped || {});
    if (skipped.length > 0) {
      box.append(paragraph("Left out:", ""));
      const list = document.createElement("ul");
      skipped.forEach(([file, reason]) => {
        const item = document.createElement("li");
        item.textContent = file + ": " + reason;
        list.append(item);
      });
      box.append(list);
    }
  }
  box.append(...clientCommands(record, view));
  return box;
}

// fdroidLinks is how the F-Droid app adds the repository: the address with
// the fingerprint of the key, which the app checks the index against, as a
// link that opens the app on the phone it is followed on, and to copy.
function fdroidLinks(record, view) {
  const out = [];
  const fingerprint = view.status && view.status.fingerprint;
  if (!record.url || !fingerprint) return out;
  const address = record.url + "?fingerprint=" + fingerprint;
  const pre = document.createElement("pre");
  pre.textContent = address;
  out.push(paragraph("In the F-Droid app, under Settings › Repositories, add:", ""), pre);
  const link = document.createElement("a");
  link.href = address.replace(/^http(s?):\/\//, "fdroidrepo$1://");
  link.textContent = "Open in the F-Droid app";
  const line = paragraph("On the phone itself: ", "");
  line.append(link);
  out.push(line);
  return out;
}

// clientCommands is how a client adds the repository. zypper and dnf add it
// from the .repo file the repository writes when it knows its address, or
// from the address the page is served at otherwise; the F-Droid app from its
// address and the fingerprint of its key.
function clientCommands(record, view) {
  if (record.type === "fdroid") return fdroidLinks(record, view);
  if (record.type === "jellyfin") return jellyfinServer(record);
  if (record.type === "subsonic") return subsonicServer(record);
  const out = [];
  if (record.type !== "rpm") return out;
  const pre = (text) => {
    const element = document.createElement("pre");
    element.textContent = text;
    return element;
  };
  if (record.url) {
    const repo = record.url + "/" + record.name + ".repo";
    out.push(paragraph("zypper (openSUSE, SLES):", ""), pre("sudo zypper addrepo " + repo));
    out.push(paragraph("dnf (Fedora, RHEL, Rocky Linux):", ""),
      pre("sudo dnf config-manager addrepo --from-repofile=" + repo));
    return out;
  }
  const base = location.origin + record.folder;
  out.push(paragraph("Without an address no .repo file is written; this is the address of this page:", ""));
  out.push(paragraph("zypper (openSUSE, SLES):", ""),
    pre("sudo zypper addrepo --gpgcheck-strict " + base + " " + record.name));
  out.push(paragraph("dnf (Fedora, RHEL, Rocky Linux):", ""),
    pre("sudo dnf config-manager addrepo --id=" + record.name + " --set=baseurl=" + base
      + " --set=gpgcheck=1 --set=repo_gpgcheck=1 --set=gpgkey=" + base + "/repodata/repomd.xml.key"));
  return out;
}

// jellyfinServer is what a Jellyfin client is given: the address of the
// server, at whose root the library is, and an account of go-fs.
function jellyfinServer(record) {
  const pre = document.createElement("pre");
  pre.textContent = record.url || location.origin;
  return [paragraph("In a Jellyfin client, such as Finamp, Symfonium or Feishin, add this server and log in with "
    + "an account that sets http and may read the folder:", ""), pre];
}

// subsonicServer is what an OpenSubsonic client is given: the address of the
// server, below whose root, at /rest, the library is, and an account of go-fs,
// or a bearer token as its API key.
function subsonicServer(record) {
  const pre = document.createElement("pre");
  pre.textContent = record.url || location.origin;
  return [paragraph("In an OpenSubsonic client, such as Symfonium, Feishin, Tempo, DSub or Amperfy, add this server "
    + "and log in with an account that sets http and may read the folder. A client that takes an API key can use "
    + "a bearer token of [[tokens]] instead, which reads what its paths allow:", ""), pre];
}

function when(timestamp) {
  const date = new Date(timestamp);
  return isNaN(date) ? timestamp : date.toLocaleString();
}

// repositoryDialog adds and edits a package repository. The key is made by
// the server or uploaded to it, and the repository is written into the file
// at once, with nothing else of the page, once the file it makes is one go-fs
// starts with.
const repositoryDialog = (() => {
  const dialog = document.getElementById("repository-dialog");
  const form = dialog.querySelector("form");
  const title = dialog.querySelector("#repository-title");
  const progress = dialog.querySelector(".progress");
  const keySummary = dialog.querySelector(".key .summary");
  const picker = dialog.querySelector(".key input[type='file']");
  const generate = dialog.querySelector(".key button[value='generate']");
  const upload = dialog.querySelector(".key button[value='upload']");
  const save = form.querySelector("button[value='save']");
  const field = (name) => form.elements[name];

  let record = null;
  let done = null;
  // key is a new key the dialog made or was handed, "" to keep the one
  // stored
  let key = "";
  let busy = false;

  function tell(text, bad) {
    progress.textContent = text;
    progress.classList.toggle("bad", bad === true);
    progress.hidden = text === "";
  }

  function working(on) {
    busy = on;
    Array.from(form.elements).forEach((element) => {
      if (element.value !== "cancel") element.disabled = on;
    });
  }

  // keyKind is the kind of key the chosen type signs with: an F-Droid
  // repository signs with a certificate and its key, an rpm one with OpenPGP
  const keyKind = () => field("type").value === "fdroid" ? "jarkey" : "pgpkey";

  function showKey(text) {
    keySummary.textContent = text || (keyKind() === "jarkey"
      ? "none yet: generate one, or upload a certificate and its RSA private key, PEM"
      : "none yet: generate one, or upload an armored private key");
    keySummary.classList.toggle("none", !text);
  }

  // showType shows the fields of the chosen type, and the stored key while
  // the type is the stored one
  function showType() {
    const type = field("type").value;
    form.querySelectorAll("[data-type]").forEach((element) => {
      element.hidden = !element.dataset.type.split(" ").includes(type);
    });
    form.querySelectorAll("[data-not-type]").forEach((element) => {
      element.hidden = element.dataset.notType.split(" ").includes(type);
    });
    field("url").placeholder = {
      fdroid: "https://files.example.com/android/repo, ending in /repo; required",
      jellyfin: "https://files.example.com, what clients are given; this page's when empty",
      subsonic: "https://files.example.com, what clients are given; this page's when empty",
    }[type] || "https://files.example.com/rpm/go-fs, for the .repo file";
    field("title").placeholder = type === "jellyfin" || type === "subsonic"
      ? "the name clients show of the library; the name when empty"
      : type === "radio"
        ? "the name the Radio page and Home Assistant show; the name when empty"
        : "the name the F-Droid app shows; the name when empty";
    field("url").required = type === "fdroid";
    if (key !== "") return;
    const view = record ? repositoryViews[storedRepositories.get(record)] : null;
    showKey(view && view.key && record.type === type
      ? view.key + " (kept unless another is generated or uploaded)" : "");
  }

  field("type").addEventListener("change", () => {
    // a key made for the other type does not sign for this one
    key = "";
    showType();
  });

  generate.addEventListener("click", async () => {
    working(true);
    tell("Generating a key, which takes a few seconds…");
    try {
      const result = await post("?go-fs=admin-generate",
        { kind: keyKind(), name: field("name").value.trim() || "go-fs" });
      key = result.value;
      showKey(result.summary);
      tell("");
    } catch (error) {
      tell(String(error.message || error), true);
    }
    working(false);
  });

  upload.addEventListener("click", () => picker.click());
  picker.addEventListener("change", async () => {
    const file = picker.files[0];
    picker.value = "";
    if (!file) return;
    working(true);
    tell("");
    try {
      const result = await post("?go-fs=admin-upload",
        { kind: keyKind(), filename: file.name, content: await base64Of(file) });
      key = result.value;
      showKey(result.summary);
    } catch (error) {
      tell(String(error.message || error), true);
    }
    working(false);
  });

  form.addEventListener("submit", async (event) => {
    const pressed = event.submitter ? event.submitter.value : "";
    if (pressed === "cancel") {
      return;
    }
    event.preventDefault();
    if (busy) return;
    working(true);
    tell("Saving…");
    const type = field("type").value;
    const music = type === "jellyfin" || type === "subsonic";
    const media = music || type === "radio";
    try {
      const result = await post("?go-fs=admin-repository-save", {
        was: record ? storedRepositories.get(record) || "" : "",
        repository: {
          name: field("name").value.trim(),
          type: field("type").value,
          folder: field("folder").value.trim(),
          signingKey: media ? "" : key,
          keep: media ? 0 : Number(field("keep").value) || 0,
          pollInterval: Number(field("pollInterval").value) || 0,
          url: field("url").value.trim(),
          title: type === "fdroid" || media ? field("title").value.trim() : "",
          description: type === "fdroid" ? field("description").value.trim() : "",
          icon: type === "fdroid" ? field("icon").value.trim() : "",
          homeAssistant: media && field("homeAssistant").checked,
        },
      });
      working(false);
      const stored = record || {};
      Object.assign(stored, result.record);
      storedRepositories.set(stored, stored.name);
      repositoryViews[stored.name] = result.view;
      openRecords.add(stored);
      dialog.close();
      say("The repository " + stored.name + " was written to " + result.path
        + (result.reload ? ", and starts at the next reload of the file." : "; it starts once go-fs is restarted."), true);
      done(stored);
    } catch (error) {
      working(false);
      tell(String(error.message || error), true);
    }
  });

  dialog.addEventListener("close", () => working(false));

  function open(edited, then) {
    record = edited;
    done = then;
    key = "";
    title.textContent = edited ? "Edit repository " + edited.name : "Add repository";
    const select = field("type");
    select.replaceChildren(...repositoryTypes.map((t) => {
      const option = document.createElement("option");
      option.value = t.id;
      option.textContent = t.label;
      return option;
    }));
    const from = edited || {};
    select.value = from.type || (repositoryTypes[0] ? repositoryTypes[0].id : "");
    field("name").value = from.name || "";
    field("folder").value = from.folder || "";
    field("keep").value = String(edited ? from.keep || 0 : 5);
    field("pollInterval").value = String(from.pollInterval || 60);
    field("url").value = from.url || "";
    field("title").value = from.title || "";
    field("description").value = from.description || "";
    field("icon").value = from.icon || "";
    field("homeAssistant").checked = !!from.homeAssistant;
    showType();
    tell("");
    working(false);
    dialog.showModal();
    field(edited ? "folder" : "name").focus();
  }

  return { open };
})();

// syncView shows how the runs of a stored sync go. It is filled in from
// syncViews, and again by showSyncs whenever they are read anew.
function syncView(name) {
  const box = document.createElement("div");
  box.className = "token-notice repository-view sync-view";
  box.dataset.sync = name;
  fillSyncView(box, syncViews[name]);
  return box;
}

function fillSyncView(box, view) {
  box.replaceChildren();
  const status = view && view.status;
  if (!status) {
    box.append(paragraph("Not running: it is disabled, or it starts once go-fs has read the file again.", ""));
    return;
  }
  if (status.running) {
    box.append(paragraph("Running since " + when(status.started) + "…", ""));
  } else if (status.finished && status.error && !status.uploaded && !status.downloaded && !status.deleted) {
    box.append(paragraph("Last run " + when(status.finished) + " failed.", ""));
  } else if (status.finished) {
    const counts = [
      count(status.uploaded, "file") + " uploaded",
      count(status.downloaded, "file") + " downloaded",
      count(status.deleted, "file or folder", "files or folders") + " removed",
      bytes(status.bytes) + " copied",
    ];
    let text = "Last run " + when(status.finished) + ": " + counts.join(", ") + ".";
    if (status.conflicts) {
      text += " " + count(status.conflicts, "file") + " changed on both sides; the newer was kept.";
    }
    box.append(paragraph(text, ""));
  } else {
    box.append(paragraph("Not run yet.", ""));
  }
  if (status.next && !status.running) {
    box.append(paragraph("Next run " + when(status.next) + ".", ""));
  }
  if (status.error) {
    box.append(paragraph(status.error, "bad"));
  }
  const failures = Object.entries(status.failures || {});
  if (failures.length > 0) {
    box.append(paragraph(count(status.failed, "path") + " could not be synced"
      + (status.failed > failures.length ? ", the first of them:" : ":"), "bad"));
    const list = document.createElement("ul");
    failures.forEach(([path, reason]) => {
      const item = document.createElement("li");
      item.textContent = path + ": " + reason;
      list.append(item);
    });
    box.append(list);
  }
}

function count(n, one, many) {
  return n === 1 ? "1 " + one : n + " " + (many || one + "s");
}

function bytes(n) {
  const units = ["bytes", "KiB", "MiB", "GiB", "TiB"];
  let value = n || 0;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  return (unit === 0 ? String(value) : value.toFixed(1)) + " " + units[unit];
}

// runNowButton runs a stored sync now, rather than at its next time.
function runNowButton(name) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "plain run";
  button.textContent = "Run now";
  button.addEventListener("click", async (event) => {
    event.preventDefault();
    event.stopPropagation();
    button.disabled = true;
    try {
      await post("?go-fs=admin-sync-run", { name });
      say("The sync " + name + " runs now.", true);
      watchSyncs(name);
    } catch (error) {
      say(String(error.message || error));
    }
    button.disabled = false;
  });
  return button;
}

// watchSyncs reads how the syncs are doing every few seconds, while one is
// running, and while the one asked to run has not started yet, and shows it.
// Only the statuses are read anew: what is typed into the page stays.
let watching = false;
async function watchSyncs(asked) {
  if (watching) return;
  watching = true;
  const since = Date.now();
  try {
    for (let tries = 0; tries < 900; tries++) {
      await new Promise((resolve) => setTimeout(resolve, 2000));
      const answer = await fetch("?go-fs=admin-config", { headers: { Accept: "application/json" } });
      if (!answer.ok) return;
      syncViews = (await answer.json()).syncs || {};
      document.querySelectorAll(".sync-view").forEach((box) => fillSyncView(box, syncViews[box.dataset.sync]));
      const views = Object.values(syncViews);
      const running = views.some((view) => view.status && view.status.running);
      const waiting = asked && Date.now() - since < 10000 && !(syncViews[asked] && syncViews[asked].status
        && (syncViews[asked].status.running || Date.parse(syncViews[asked].status.finished) >= since - 1000));
      if (!running && !waiting) return;
    }
  } finally {
    watching = false;
  }
}

// folderPicker browses the folders of one side of a sync, a stored server or
// the served folder, and keeps the one that is open as the chosen one. ask
// is handed a path and answers the folder there.
function folderPicker(box, ask) {
  const crumbs = box.querySelector(".crumbs");
  const list = box.querySelector(".folders");
  const note = box.querySelector(".note");
  // value is the folder as it is stored: the one the picker was opened at
  // until another is chosen, so that a folder kept as the file names it is
  // not rewritten in the form the server answers it in
  let value = "";
  let start = "";
  let ticket = 0;

  const tell = (text, bad) => {
    note.textContent = text;
    note.classList.toggle("bad", bad === true);
  };

  const item = (text, path) => {
    const entry = document.createElement("li");
    const button = document.createElement("button");
    button.type = "button";
    button.className = "plain";
    button.textContent = text;
    button.addEventListener("click", () => go(path, true));
    entry.append(button);
    return entry;
  };

  async function go(path, chosen) {
    const mine = ++ticket;
    tell("Reading…");
    try {
      const folder = await ask(path);
      if (mine !== ticket) return;
      if (chosen) value = folder.path;
      crumbs.textContent = folder.path;
      list.replaceChildren();
      if (folder.parent) list.append(item("‹ up", folder.parent));
      folder.folders.forEach((name) =>
        list.append(item(name + "/", (folder.path === "/" ? "" : folder.path) + "/" + name)));
      tell(folder.truncated ? "Only the first folders are listed."
        : folder.folders.length === 0 ? "No folders in it." : "");
    } catch (error) {
      if (mine !== ticket) return;
      crumbs.textContent = path;
      list.replaceChildren();
      if (path !== start) list.append(item("‹ back to the start", start));
      tell(String(error.message || error), true);
    }
  }

  return {
    open(at, from) {
      value = at;
      start = from;
      list.replaceChildren();
      crumbs.textContent = "";
      go(at, false);
    },
    // reset forgets the folder, and an answer still on its way
    reset() {
      value = "";
      ticket++;
      list.replaceChildren();
      crumbs.textContent = "";
      tell("");
    },
    value: () => value,
  };
}

// syncDialog adds and edits a sync, one step at a time: the protocol, the
// stored server, the folders on both sides and the direction, and when it
// runs. The server logs in and looks the remote folder up before it writes
// the sync into the file, at once and with nothing else of the page.
const syncDialog = (() => {
  const dialog = document.getElementById("sync-dialog");
  const form = dialog.querySelector("form");
  const title = dialog.querySelector("#sync-title");
  const progress = dialog.querySelector(".progress");
  const steps = ["protocol", "server", "folders", "schedule"];
  const next = form.querySelector("button[value='next']");
  const back = form.querySelector("button[value='back']");
  const save = form.querySelector("button[value='save']");
  const noServer = dialog.querySelector("section[data-step='server'] .none");
  const deleteHint = dialog.querySelector(".delete-hint");
  const field = (name) => form.elements[name];
  const remotePicker = folderPicker(dialog.querySelector(".picker[data-side='remote']"),
    (path) => post("?go-fs=admin-sync-browse", { remote: true, server: field("server").value, path }));
  const localPicker = folderPicker(dialog.querySelector(".picker[data-side='local']"),
    (path) => post("?go-fs=admin-sync-browse", { remote: false, path }));

  let record = null;
  let done = null;
  let step = 0;
  let busy = false;
  // browsed is the server the folders were opened for, so that going back
  // and on again does not throw away a folder that was chosen
  let browsed = null;

  function tell(text, bad) {
    progress.textContent = text;
    progress.classList.toggle("bad", bad === true);
    progress.hidden = text === "";
  }

  function working(on) {
    busy = on;
    Array.from(form.elements).forEach((element) => {
      if (element.value !== "cancel") element.disabled = on;
    });
    if (!on) showWhen();
  }

  function show(at) {
    step = at;
    dialog.querySelectorAll("section[data-step]").forEach((section) => {
      section.hidden = section.dataset.step !== steps[at];
    });
    dialog.querySelectorAll(".steps li").forEach((item, i) => {
      item.classList.toggle("current", i === at);
      item.classList.toggle("done", i < at);
    });
    back.hidden = at === 0;
    next.hidden = at === steps.length - 1;
    save.hidden = at !== steps.length - 1;
    next.disabled = steps[at] === "server" && field("server").options.length === 0;
    tell("");
  }

  // valid checks the fields of the step that is open, which is all the
  // browser can be asked to: those of the other steps are not shown
  function valid() {
    const section = dialog.querySelector("section[data-step='" + steps[step] + "']");
    const fields = Array.from(section.querySelectorAll("input, select")).filter((element) => !element.disabled);
    return fields.every((element) => element.reportValidity());
  }

  // servers are the stored servers the protocol reaches, by the name the
  // file has for them: a server stored by its own dialog a moment ago is
  // offered at once, and one renamed on the page but not applied yet is
  // offered by the name it has in the file
  function servers() {
    const protocol = syncProtocols.find((p) => p.id === field("protocol").value);
    const section = schema.sections.find((s) => s.direct && s.tables[0].create === "server");
    if (!protocol || !section) return [];
    return (values[section.key] || [])
      .filter((server) => storedServers.has(server) && protocol.serverTypes.includes(server.type))
      .map((server) => storedServers.get(server));
  }

  function showServers() {
    const names = servers();
    const select = field("server");
    const was = select.value || (record ? record.server : "");
    select.replaceChildren(...names.map((name) => {
      const option = document.createElement("option");
      option.value = name;
      option.textContent = name;
      return option;
    }));
    const match = names.find((name) => name.toLowerCase() === (was || "").toLowerCase());
    if (match) select.value = match;
    noServer.hidden = names.length > 0;
  }

  function showDelete() {
    const direction = form.querySelector("input[name='direction']:checked");
    deleteHint.textContent = {
      push: "With delete, what the remote folder has and the local one does not is removed from it.",
      pull: "With delete, what the local folder has and the remote one does not is removed from it, "
        + "into the trash where there is one.",
      both: "With delete, a file removed on one side since the last run is removed on the other, locally "
        + "into the trash where there is one. Without it, the file is copied back.",
    }[direction ? direction.value : ""] || "";
  }

  // showWhen shows the fields of the kind of schedule chosen; the others are
  // switched off, so that they are neither checked nor sent
  function showWhen() {
    const chosen = form.querySelector("input[name='when']:checked");
    form.querySelectorAll("[data-when]").forEach((element) => {
      const on = chosen && element.dataset.when === chosen.value;
      element.hidden = !on;
      element.querySelectorAll("input, select").forEach((input) => (input.disabled = !on || busy));
      if (element.matches("input, select")) element.disabled = !on || busy;
    });
  }

  field("protocol").addEventListener("change", showServers);
  form.querySelectorAll("input[name='direction']").forEach((radio) => radio.addEventListener("change", showDelete));
  form.querySelectorAll("input[name='when']").forEach((radio) => radio.addEventListener("change", showWhen));

  next.addEventListener("click", () => {
    if (busy || !valid()) return;
    if (steps[step] === "server") {
      const server = field("server").value;
      if (browsed !== server) {
        browsed = server;
        const same = record && record.server.toLowerCase() === server.toLowerCase();
        remotePicker.open(same ? record.remoteFolder : "", "");
        if (localPicker.value() === "") localPicker.open(record ? record.localFolder : "/", "/");
      }
    }
    if (steps[step] === "folders" && !form.querySelector("input[name='direction']:checked")) {
      tell("Choose which way the files go.", true);
      return;
    }
    show(step + 1);
  });
  back.addEventListener("click", () => {
    if (!busy) show(step - 1);
  });

  // every is kept as a duration go-fs reads, in minutes or in hours
  function readEvery(every) {
    const match = /^(?:(\d+)h)?(?:(\d+)m)?(?:0s)?$/.exec(every || "");
    const minutes = match ? Number(match[1] || 0) * 60 + Number(match[2] || 0) : 0;
    if (minutes > 0 && minutes % 60 === 0) return { value: minutes / 60, unit: "h" };
    return { value: minutes || 60, unit: "m" };
  }

  form.addEventListener("submit", async (event) => {
    const pressed = event.submitter ? event.submitter.value : "";
    if (pressed === "cancel") {
      return;
    }
    event.preventDefault();
    // Enter in a field of an earlier step goes on to the next one
    if (step < steps.length - 1) {
      next.click();
      return;
    }
    if (busy || !valid()) return;
    const at = form.querySelector("input[name='when']:checked").value === "at";
    const days = Array.from(form.querySelectorAll("input[name='days']:checked")).map((box) => box.value);
    if (at && days.length === 0) {
      tell("Choose the days the sync runs on.", true);
      return;
    }
    working(true);
    tell("Logging in to the server and looking the folder up…");
    try {
      const result = await post("?go-fs=admin-sync-save", {
        was: record ? storedSyncs.get(record) || "" : "",
        sync: {
          name: field("name").value.trim(),
          enabled: field("enabled").checked,
          protocol: field("protocol").value,
          server: field("server").value,
          remoteFolder: remotePicker.value(),
          localFolder: localPicker.value(),
          direction: form.querySelector("input[name='direction']:checked").value,
          delete: field("delete").checked,
          every: at ? "" : field("every").value + field("unit").value,
          at: at ? field("at").value : "",
          days: at ? days : [],
        },
      });
      working(false);
      const stored = record || {};
      Object.assign(stored, result.record);
      storedSyncs.set(stored, stored.name);
      syncViews[stored.name] = result.view;
      openRecords.add(stored);
      dialog.close();
      say("The sync " + stored.name + " was written to " + result.path
        + (result.reload ? ", and runs from the next reload of the file." : "; it runs once go-fs is restarted."),
        true);
      done(stored);
    } catch (error) {
      working(false);
      tell(String(error.message || error), true);
    }
  });

  dialog.addEventListener("close", () => working(false));

  function open(edited, then) {
    record = edited;
    done = then;
    browsed = null;
    remotePicker.reset();
    localPicker.reset();
    title.textContent = edited ? "Edit sync " + edited.name : "Add sync";
    const from = edited || {};
    const select = field("protocol");
    select.replaceChildren(...syncProtocols.map((p) => {
      const option = document.createElement("option");
      option.value = p.id;
      option.textContent = p.label;
      return option;
    }));
    select.value = from.protocol || (syncProtocols[0] ? syncProtocols[0].id : "");
    field("server").replaceChildren();
    showServers();
    field("name").value = from.name || "";
    form.querySelectorAll("input[name='direction']").forEach((radio) => {
      radio.checked = radio.value === (from.direction || "push");
    });
    field("delete").checked = from.delete === true;
    const every = readEvery(from.every);
    form.querySelectorAll("input[name='when']").forEach((radio) => {
      radio.checked = radio.value === (from.at ? "at" : "every");
    });
    field("every").value = String(every.value);
    field("unit").value = every.unit;
    field("at").value = from.at || "02:00";
    form.querySelectorAll("input[name='days']").forEach((box) => {
      box.checked = edited ? (from.days || []).includes(box.value) : true;
    });
    field("enabled").checked = edited ? from.enabled === true : true;
    showDelete();
    working(false);
    show(0);
    dialog.showModal();
    field("name").focus();
  }

  return { open };
})();

// tokenNotice shows a secret that was just created, a token or the recovery
// key of a vault, the one time it is shown, with what text says of it.
function tokenNotice(token, text) {
  const notice = document.createElement("div");
  notice.className = "token-notice";
  notice.append(paragraph(text, ""));
  const row = document.createElement("div");
  row.className = "secret";
  const value = document.createElement("input");
  value.type = "text";
  value.readOnly = true;
  value.value = token;
  value.addEventListener("focus", () => value.select());
  const copy = document.createElement("button");
  copy.type = "button";
  copy.textContent = "copy";
  copy.addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(token);
      copy.textContent = "copied";
    } catch {
      value.select();
    }
  });
  row.append(value, copy);
  notice.append(row);
  return notice;
}

// describe is the line a folded record is named by: the fields the schema
// marks for it, which are its first text and its switches. A switch reads as
// its name when it is on and as nothing when it is off.
function describe(table, record) {
  const parts = [];
  const on = [];
  table.fields.forEach((field) => {
    if (!field.summary) return;
    if (field.kind === "bool") {
      if (record[field.key]) on.push(field.label);
    } else if (record[field.key]) {
      parts.push(record[field.key]);
    }
  });
  if (on.length > 0) parts.push(on.join(", "));
  return parts.join(" \u00b7 ");
}

function span(text, className) {
  const element = document.createElement("span");
  element.className = className;
  element.textContent = text;
  return element;
}

// blank is a new record with every key at what an unset key means in the
// file: its zero value, or the default of a switch that is on unless it is
// turned off.
function blank(fields) {
  const record = {};
  fields.forEach((field) => {
    if (field.kind === "bool") record[field.key] = field.default === true;
    else if (field.kind === "int") record[field.key] = 0;
    else if (field.kind === "lines") record[field.key] = [];
    else record[field.key] = "";
  });
  return record;
}

let sequence = 0;

// editor builds the input for one key and wires it straight into the value it
// edits, so that Apply posts what is on the screen with nothing to collect.
// path is the key in the file, "general.tools.ytDlp", by which its
// placeholder is found.
function editor(field, holder, path) {
  const id = "field-" + ++sequence;
  const set = (value) => (holder[field.key] = value);

  if (field.kind === "bool") {
    const input = document.createElement("input");
    input.type = "checkbox";
    input.id = id;
    input.checked = holder[field.key] === true;
    input.addEventListener("change", () => set(input.checked));
    return { element: input, id };
  }

  if (field.choices && field.choices.length > 0) {
    const input = document.createElement("select");
    input.id = id;
    const current = holder[field.key] ?? "";
    // a value the file has that is none of the choices stays what it is
    // until another is picked, and the server says what is wrong with it
    const options = field.choices.includes(current) || current === "" ? field.choices : [current, ...field.choices];
    options.forEach((choice) => {
      const option = document.createElement("option");
      option.value = choice;
      option.textContent = choice;
      input.append(option);
    });
    input.value = current === "" ? field.choices[0] : current;
    if (current === "") set(input.value);
    input.addEventListener("change", () => set(input.value));
    input.disabled = field.readOnly === true;
    return { element: input, id };
  }

  if (field.kind === "lines") {
    const input = document.createElement("textarea");
    input.id = id;
    input.spellcheck = false;
    input.placeholder = "one entry per line";
    input.value = (holder[field.key] || []).join("\n");
    input.addEventListener("input", () =>
      set(input.value.split("\n").map((line) => line.trim()).filter((line) => line !== "")));
    if (field.readOnly) {
      input.readOnly = true;
      input.classList.add("readonly");
    }
    return { element: input, id };
  }

  const input = document.createElement("input");
  input.id = id;
  input.spellcheck = false;

  if (field.kind === "int") {
    input.type = "number";
    input.step = "1";
    input.value = String(holder[field.key] ?? 0);
    // kept as text: an empty box is not a number, and the server reads "" as 0
    input.addEventListener("input", () => set(input.value));
    if (field.readOnly) {
      input.readOnly = true;
      input.className = "readonly";
    }
    return { element: input, id };
  }

  input.type = field.kind === "secret" ? "password" : "text";
  input.value = holder[field.key] ?? "";
  if (placeholders[path]) {
    input.placeholder = placeholders[path];
  }
  input.addEventListener("input", () => set(input.value));
  if (field.readOnly) {
    // made by the server and sent back as it came
    input.readOnly = true;
    input.className = "readonly";
    return { element: input, id };
  }
  if (field.kind !== "secret") {
    return { element: input, id };
  }

  const wrapper = document.createElement("div");
  wrapper.className = "secret";
  const reveal = document.createElement("button");
  reveal.type = "button";
  reveal.textContent = "show";
  reveal.addEventListener("click", () => {
    const hidden = input.type === "password";
    input.type = hidden ? "text" : "password";
    reveal.textContent = hidden ? "hide" : "show";
  });
  wrapper.append(input, reveal);
  return { element: wrapper, id };
}

// A certificate or a key is not typed in: it is the content of a file, held in
// the configuration as base64. So the box comes with an Upload button that
// posts the file for the server to validate, and a Generate button that makes
// a real one instead of the throwaway the server makes at every start when the
// key is empty. Both only put a value on the page; Apply writes it.
function materialEditor(field, holder, section) {
  const id = "field-" + ++sequence;
  const path = section ? section + "." + field.key : field.key;

  const wrapper = document.createElement("div");
  wrapper.className = "material";

  const input = document.createElement("textarea");
  input.id = id;
  input.className = "blob";
  // PEM is pasted as it is, a block of lines per certificate
  input.rows = field.upload === "imagesigntrust" ? 8 : 3;
  input.spellcheck = false;
  input.placeholder = field.placeholder || "empty: generated at every start";
  input.value = holder[field.key] ?? "";

  const own = recordSummaries.get(holder);
  const summaryOf = (key, fallback) => (own ? own[key] || "" : summaries[fallback] || "");
  const setSummary = (key, fallback, text) => {
    if (own) own[key] = text;
    else summaries[fallback] = text;
  };
  const summary = paragraph(summaryOf(field.key, path), "summary");
  const problem = paragraph("", "problem");
  const report = (text) => {
    problem.textContent = text;
    problem.hidden = text === "";
  };
  report("");

  // a value typed or pasted in is not the one the server described
  input.addEventListener("input", () => {
    holder[field.key] = input.value.trim();
    summary.textContent = "";
    report("");
  });

  const buttons = document.createElement("div");
  buttons.className = "buttons";

  const picker = document.createElement("input");
  picker.type = "file";
  picker.hidden = true;
  picker.accept = accepts(field.upload);
  picker.addEventListener("change", async () => {
    const file = picker.files[0];
    picker.value = "";
    if (!file) return;
    report("");
    try {
      const result = await post("?go-fs=admin-upload", {
        kind: field.upload,
        filename: file.name,
        content: await base64Of(file),
      });
      holder[field.key] = result.value;
      setSummary(field.key, path, result.summary);
      render();
    } catch (error) {
      report(String(error.message || error));
    }
  });

  // a signing key is random bytes rather than something that arrives as a
  // file, so it is generated or pasted, never uploaded
  if (field.upload !== "sessionsecret") {
    buttons.append(picker, plainButton("Upload\u2026", () => picker.click()));
  }

  // only a certificate and a host key can be generated: a private key on its
  // own would not match any certificate. Some material must come from
  // elsewhere, which the schema says with noGenerate.
  if (field.upload !== "tlskey" && !field.noGenerate) {
    buttons.append(plainButton("Generate", async () => {
      report("");
      try {
        const result = await post("?go-fs=admin-generate", { kind: field.upload });
        holder[field.key] = result.value;
        setSummary(field.key, path, result.summary);
        if (field.pair) {
          holder[field.pair] = result.pairValue;
          setSummary(field.pair, section + "." + field.pair, result.pairSummary);
        }
        render();
      } catch (error) {
        report(String(error.message || error));
      }
    }));
  }

  buttons.append(plainButton("Clear", () => {
    holder[field.key] = "";
    setSummary(field.key, path, "");
    render();
  }));

  // a private key is not shown until it is asked for, the way the one line
  // secrets are masked
  if (field.kind === "secret" && input.value !== "") {
    input.hidden = true;
    buttons.append(plainButton("show", (event) => {
      input.hidden = !input.hidden;
      event.target.textContent = input.hidden ? "show" : "hide";
    }));
  }

  wrapper.append(input, buttons, summary, problem);
  return { element: wrapper, id };
}

function plainButton(text, onClick) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "plain";
  button.textContent = text;
  button.addEventListener("click", onClick);
  return button;
}

// accepts is a hint for the file dialog only. What a file may be is decided by
// the server, which parses it.
function accepts(kind) {
  if (kind === "certificate" || kind === "cacertificate") return ".pem,.crt,.cer,.cert";
  if (kind === "imagesigntrust") return ".pem,.crt,.cer,.cert,.pub";
  if (kind === "crl") return ".pem,.crl";
  if (kind === "sessionsecret") return ".txt,.key";
  return ".pem,.key,.p8";
}

// base64Of reads a file the way it is posted. A data URL is the one reader
// result that is already base64, so the prefix is all there is to strip.
function base64Of(file) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(new Error("the file could not be read"));
    reader.onload = () => resolve(String(reader.result).split(",")[1] || "");
    reader.readAsDataURL(file);
  });
}

async function post(url, body) {
  const answer = await fetch(url, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  const text = await answer.text();
  if (!answer.ok) {
    throw new Error(text.trim());
  }
  return JSON.parse(text);
}

function paragraph(text, className) {
  const element = document.createElement("p");
  element.className = className;
  element.textContent = text;
  return element;
}

applyButton.addEventListener("click", async () => {
  applyButton.disabled = true;
  status.textContent = "writing...";
  try {
    const answer = await fetch("?go-fs=admin-config", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(values),
    });
    const text = await answer.text();
    if (!answer.ok) {
      say(text.trim());
      status.textContent = "not written";
      return;
    }
    const result = JSON.parse(text);
    const note = "Written to " + result.path + ". The previous file is " + result.backup
      + (result.reload
        ? ". go-fs applies it within the next few seconds."
        : ". general.reloadConfig is off, so it applies at the next restart.");
    status.textContent = "written";
    // reading the file back is what the page then shows, so the message about
    // the write is set after it rather than being cleared by it
    await load();
    say(note, true);
  } catch (error) {
    say(String(error));
    status.textContent = "not written";
  } finally {
    applyButton.disabled = false;
  }
});

// The menu in the corner of the header is a details element and opens and
// closes on its own; what is added is closing it on a click beside it and on
// Escape, as a menu is expected to.
const nav = document.querySelector("details.nav");
if (nav) {
  document.addEventListener("click", (event) => {
    if (nav.open && !nav.contains(event.target)) {
      nav.open = false;
    }
  }, true);
  nav.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && nav.open) {
      event.preventDefault();
      nav.open = false;
      nav.querySelector("summary").focus();
    }
  });
}

load();
