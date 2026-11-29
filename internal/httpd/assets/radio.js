// The Radio page is drawn here from the state the server put into the page:
// the radio repositories the account may read, each with its stations. Every
// change is posted as JSON and answered with the state after it, which is
// drawn at once. A logo is read in the browser and posted along, in base64.
(function () {
  "use strict";

  // The menu in the corner of the header closes on a click beside it and on
  // Escape, as on the other pages.
  (function () {
    var nav = document.querySelector("details.nav");
    if (!nav) {
      return;
    }
    document.addEventListener("click", function (event) {
      if (nav.open && !nav.contains(event.target)) {
        nav.open = false;
      }
    }, true);
    nav.addEventListener("keydown", function (event) {
      if (event.key === "Escape" && nav.open) {
        event.preventDefault();
        nav.open = false;
        nav.querySelector("summary").focus();
      }
    });
  })();

  // The headings of the tables stick below the header, which needs its
  // height.
  (function () {
    var header = document.querySelector("body > header");
    if (!header || !window.ResizeObserver) {
      return;
    }
    new ResizeObserver(function () {
      document.documentElement.style.setProperty("--header-height", header.getBoundingClientRect().height + "px");
    }).observe(header);
  })();

  var sources = document.getElementById("sources");
  var banner = document.getElementById("banner");
  var bannerText = banner.querySelector(".text");
  var bannerTimer = null;
  var state = JSON.parse(document.getElementById("state").textContent);

  function say(message, good) {
    window.clearTimeout(bannerTimer);
    bannerText.textContent = message;
    banner.classList.toggle("good", good === true);
    banner.hidden = false;
    if (good === true) {
      bannerTimer = window.setTimeout(clear, 15000);
    }
  }

  function clear() {
    window.clearTimeout(bannerTimer);
    banner.hidden = true;
  }

  banner.querySelector(".close").addEventListener("click", clear);

  function reason(status, text) {
    if (status === 401) {
      return "Your session has ended — reload the page to log in again.";
    }
    if (status === 403) {
      return text || "You are not allowed to do that here.";
    }
    return text || ("The server answered " + status + ".");
  }

  function url(action, params) {
    var query = "?go-fs=" + action;
    Object.keys(params || {}).forEach(function (key) {
      query += "&" + key + "=" + encodeURIComponent(params[key]);
    });
    return "/" + query;
  }

  // request posts a change and draws the state it answers with.
  function request(action, payload) {
    return fetch(url(action), {
      method: "POST",
      headers: { Accept: "application/json", "Content-Type": "application/json" },
      credentials: "same-origin",
      body: JSON.stringify(payload)
    }).then(function (res) {
      if (res.ok) {
        return res.json().then(function (next) {
          state = next;
          render();
          return next;
        });
      }
      return res.text().then(function (text) {
        throw new Error(reason(res.status, text.trim()));
      });
    });
  }

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) {
      node.className = className;
    }
    if (text !== undefined) {
      node.textContent = text;
    }
    return node;
  }

  function icon(name) {
    var svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("class", "ic");
    var use = document.createElementNS("http://www.w3.org/2000/svg", "use");
    use.setAttribute("href", "#" + name);
    svg.appendChild(use);
    return svg;
  }

  function iconButton(name, label, handler) {
    var button = el("button", "plain");
    button.type = "button";
    button.title = label;
    button.setAttribute("aria-label", label);
    button.appendChild(icon(name));
    button.addEventListener("click", handler);
    return button;
  }

  function logoURL(source, station) {
    return url("radio-logo", { source: source.name, id: station.id, v: station.modified });
  }

  // --- drawing ------------------------------------------------------------

  function render() {
    sources.textContent = "";
    if (state.sources.length === 0) {
      sources.appendChild(el("p", "empty", "There is no radio repository you may read."));
      return;
    }
    state.sources.forEach(function (source) {
      sources.appendChild(section(source));
    });
    applyFilter();
  }

  function section(source) {
    var box = el("section", "source");
    var head = el("h2");
    head.append(el("span", "", source.title), el("span", "where", source.folder));
    if (source.homeAssistant) {
      var ha = el("span", "ha", "Home Assistant");
      ha.title = "Home Assistant plays these stations on Sonos speakers";
      head.appendChild(ha);
    }
    if (source.add) {
      var add = el("button", "plain");
      add.type = "button";
      add.append(icon("i-plus"), el("span", "label", "Add station"));
      add.addEventListener("click", function () { edit(source, null); });
      head.appendChild(add);
    }
    box.appendChild(head);
    if (source.error) {
      box.appendChild(el("p", "problem", source.error));
    }

    var table = el("table");
    var thead = el("thead");
    var tr = el("tr");
    [["", "c-logo"], ["Name", ""], ["Stream", "c-url"], ["Kind", "c-kind"], ["", "c-acts"]].forEach(function (col) {
      var th = el("th", col[1]);
      th.appendChild(el("span", "head", col[0]));
      tr.appendChild(th);
    });
    thead.appendChild(tr);
    table.appendChild(thead);
    var tbody = el("tbody");
    source.stations.forEach(function (station) {
      tbody.appendChild(row(source, station));
    });
    table.appendChild(tbody);
    box.appendChild(table);
    if (source.stations.length === 0) {
      box.appendChild(el("p", "empty", source.add ? "There are no stations yet. Add one with Add station." : "There are no stations yet."));
    }
    if (source.skipped.length > 0) {
      var skipped = el("p", "skipped");
      skipped.textContent = "Not stations: " + source.skipped.map(function (s) {
        return s.file + " (" + s.reason + ")";
      }).join("; ");
      box.appendChild(skipped);
    }
    return box;
  }

  function row(source, station) {
    var tr = el("tr");
    tr.dataset.name = (station.name + " " + station.url).toLowerCase();
    var logo = el("td", "c-logo");
    if (station.logo) {
      var img = el("img", "logo");
      img.alt = "";
      img.loading = "lazy";
      img.src = logoURL(source, station);
      logo.appendChild(img);
    } else {
      var none = el("span", "logo none");
      none.appendChild(icon("i-radio"));
      logo.appendChild(none);
    }
    tr.appendChild(logo);
    var name = el("td");
    name.appendChild(el("span", "name", station.name));
    tr.appendChild(name);
    var link = el("td", "c-url", station.url);
    tr.appendChild(link);
    tr.appendChild(el("td", "c-kind", station.kind));
    var acts = el("td", "c-acts");
    var copy = iconButton("i-copy", "Copy the address of the stream", function () {
      if (navigator.clipboard) {
        navigator.clipboard.writeText(station.url).then(function () { say("Copied the address of " + station.name + ".", true); });
      }
    });
    acts.appendChild(copy);
    if (source.edit) {
      acts.appendChild(iconButton("i-pencil", "Edit " + station.name, function () { edit(source, station); }));
    }
    if (source.remove) {
      var remove = iconButton("i-trash", "Remove " + station.name, function () { removeStation(source, station); });
      remove.classList.add("remove");
      acts.appendChild(remove);
    }
    tr.appendChild(acts);
    return tr;
  }

  // --- filtering ----------------------------------------------------------

  var filter = document.getElementById("filter");

  function applyFilter() {
    var needle = filter.value.trim().toLowerCase();
    sources.querySelectorAll("tbody tr").forEach(function (tr) {
      tr.hidden = needle !== "" && tr.dataset.name.indexOf(needle) < 0;
    });
  }

  filter.addEventListener("input", applyFilter);

  // --- the dialogs --------------------------------------------------------

  var dialog = document.getElementById("station");
  var form = dialog.querySelector("form");
  var heading = dialog.querySelector("h2");
  var progress = dialog.querySelector(".progress");
  var preview = dialog.querySelector(".preview img");
  var drop = form.elements.drop;
  var dropRow = form.querySelector("[data-for='drop']");
  var editing = null;
  var logoData = "";

  function tell(text) {
    progress.textContent = text;
    progress.hidden = text === "";
  }

  function edit(source, station) {
    editing = { source: source, station: station };
    logoData = "";
    heading.textContent = station ? "Edit " + station.name : "Add a station to " + source.title;
    form.elements.name.value = station ? station.name : "";
    form.elements.url.value = station ? station.url : "";
    form.elements.logo.value = "";
    drop.checked = false;
    dropRow.hidden = !(station && station.logo);
    preview.hidden = !(station && station.logo);
    if (station && station.logo) {
      preview.src = logoURL(source, station);
    } else {
      preview.removeAttribute("src");
    }
    tell("");
    dialog.showModal();
    form.elements.name.focus();
  }

  form.elements.logo.addEventListener("change", function () {
    var file = form.elements.logo.files[0];
    logoData = "";
    if (!file) {
      return;
    }
    if (file.size > 2 * 1024 * 1024) {
      tell("The logo is larger than 2 MiB.");
      form.elements.logo.value = "";
      return;
    }
    var reader = new FileReader();
    reader.addEventListener("load", function () {
      var result = String(reader.result);
      preview.src = result;
      preview.hidden = false;
      logoData = result.slice(result.indexOf(",") + 1);
      drop.checked = false;
      tell("");
    });
    reader.readAsDataURL(file);
  });

  drop.addEventListener("change", function () {
    preview.hidden = drop.checked || !preview.getAttribute("src");
  });

  form.addEventListener("submit", function (event) {
    var pressed = event.submitter ? event.submitter.value : "";
    if (pressed === "cancel" || !editing) {
      return;
    }
    event.preventDefault();
    tell("Saving…");
    var asked = {
      source: editing.source.name,
      id: editing.station ? editing.station.id : "",
      name: form.elements.name.value,
      url: form.elements.url.value,
      logo: logoData,
      dropLogo: drop.checked && logoData === ""
    };
    request("radio-save", asked).then(function () {
      dialog.close();
      say((asked.id ? "Saved " : "Added ") + asked.name.trim() + ".", true);
    }, function (err) {
      tell(err.message);
    });
  });

  var confirmDialog = document.getElementById("confirm");
  var confirmForm = confirmDialog.querySelector("form");
  var pending = null;

  function removeStation(source, station) {
    pending = { source: source, station: station };
    confirmDialog.querySelector(".text").textContent = station.name + " and its logo are removed from " + source.folder + ".";
    confirmDialog.showModal();
  }

  confirmForm.addEventListener("submit", function (event) {
    var pressed = event.submitter ? event.submitter.value : "";
    if (pressed !== "agree" || !pending) {
      pending = null;
      return;
    }
    var gone = pending;
    pending = null;
    request("radio-delete", { source: gone.source.name, id: gone.station.id }).then(function () {
      say("Removed " + gone.station.name + ".", true);
    }, function (err) {
      say(err.message);
    });
  });

  render();
})();
