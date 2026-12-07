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

  function logoURL(source, station) {
    return url("radio-logo", { source: source.name, id: station.id, v: station.modified });
  }

  // --- drawing ------------------------------------------------------------

  var here = document.getElementById("here");
  var labels = document.getElementById("labels");
  var addButton = document.getElementById("add-station");

  // badges are the labels a radio repository carries: the folder it is kept
  // in, and whether Home Assistant plays it.
  function badges(source) {
    var list = [el("span", "badge", source.folder)];
    list[0].title = "The folder the stations are kept in";
    if (source.homeAssistant) {
      var ha = el("span", "badge ha", "Home Assistant");
      ha.title = "Home Assistant plays these stations on Sonos speakers";
      list.push(ha);
    }
    return list;
  }

  function addable() {
    return state.sources.filter(function (source) { return source.add; });
  }

  // render draws the stations. With one radio repository, which is the usual
  // case, its name and labels are in the header beside the page's; with
  // several, each table is headed by its own.
  function render() {
    closeMenu(false);
    sources.textContent = "";
    labels.textContent = "";
    var single = state.sources.length === 1;
    here.textContent = single ? state.sources[0].title : "Radio";
    if (single) {
      badges(state.sources[0]).forEach(function (badge) { labels.appendChild(badge); });
    }
    addButton.hidden = addable().length === 0;
    if (state.sources.length === 0) {
      sources.appendChild(el("p", "empty", "There is no radio repository you may read."));
      return;
    }
    state.sources.forEach(function (source) {
      sources.appendChild(section(source, !single));
    });
    applyFilter();
  }

  function section(source, headed) {
    var box = el("section", "source");
    if (headed) {
      var head = el("h2");
      head.appendChild(el("span", "", source.title));
      badges(source).forEach(function (badge) { head.appendChild(badge); });
      box.appendChild(head);
    }
    if (source.error) {
      box.appendChild(el("p", "problem", source.error));
    }

    var table = el("table");
    var thead = el("thead");
    var tr = el("tr");
    [["Name", ""], ["Stream", "c-url"], ["Kind", "c-kind"], ["", "c-acts"]].forEach(function (col) {
      var th = el("th", col[1]);
      if (col[0]) {
        th.appendChild(el("span", "head", col[0]));
      } else {
        th.setAttribute("aria-label", "Actions");
      }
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

  // row is a station as a file is a row of the listing: its logo where the
  // file's icon is, and its actions behind one button.
  function row(source, station) {
    var tr = el("tr");
    tr.dataset.name = (station.name + " " + station.url).toLowerCase();
    tr.dataset.source = source.name;
    tr.dataset.id = station.id;
    var name = el("td");
    var label = el("span", "name");
    if (station.logo) {
      var img = el("img", "logo");
      img.alt = "";
      img.loading = "lazy";
      img.src = logoURL(source, station);
      label.appendChild(img);
    } else {
      label.appendChild(icon("i-radio"));
    }
    label.appendChild(el("span", "label", station.name));
    label.title = station.name;
    name.appendChild(label);
    tr.appendChild(name);
    var link = el("td", "meta c-url", station.url);
    link.title = station.url;
    tr.appendChild(link);
    tr.appendChild(el("td", "meta c-kind", station.kind));
    var acts = el("td", "c-acts");
    var more = el("button");
    more.type = "button";
    more.dataset.do = "menu";
    more.title = "Options";
    more.setAttribute("aria-haspopup", "menu");
    more.setAttribute("aria-expanded", "false");
    more.setAttribute("aria-label", "Options for " + station.name);
    more.appendChild(icon("i-more"));
    acts.appendChild(more);
    tr.appendChild(acts);
    return tr;
  }

  // stationOf is the repository and the station a row stands for.
  function stationOf(tr) {
    var source = null;
    state.sources.forEach(function (s) {
      if (s.name === tr.dataset.source) {
        source = s;
      }
    });
    if (!source) {
      return null;
    }
    var station = null;
    source.stations.forEach(function (s) {
      if (s.id === tr.dataset.id) {
        station = s;
      }
    });
    return station ? { source: source, station: station } : null;
  }

  // --- the row menu -------------------------------------------------------

  var menu = document.getElementById("menu");
  var opener = null;

  function items() {
    return Array.prototype.slice.call(menu.querySelectorAll("button:not([hidden])"));
  }

  function openMenu(button) {
    var found = stationOf(button.closest("tr"));
    if (!found) {
      return;
    }
    menu.querySelector("[data-do='edit']").hidden = !found.source.edit;
    menu.querySelector("[data-do='remove']").hidden = !found.source.remove;
    opener = button;
    button.setAttribute("aria-expanded", "true");
    menu.hidden = false;
    var box = button.getBoundingClientRect();
    var left = box.right + window.scrollX - menu.offsetWidth;
    menu.style.left = Math.max(window.scrollX + 8, left) + "px";
    var top = box.bottom + window.scrollY + 4;
    if (box.bottom + menu.offsetHeight + 8 > window.innerHeight) {
      top = box.top + window.scrollY - menu.offsetHeight - 4;
    }
    menu.style.top = top + "px";
    items()[0].focus();
  }

  function closeMenu(refocus) {
    if (!opener) {
      return;
    }
    menu.hidden = true;
    opener.setAttribute("aria-expanded", "false");
    if (refocus) {
      opener.focus();
    }
    opener = null;
  }

  sources.addEventListener("click", function (event) {
    var button = event.target.closest("button[data-do='menu']");
    if (!button) {
      return;
    }
    event.stopPropagation();
    if (opener === button) {
      closeMenu(true);
      return;
    }
    closeMenu(false);
    openMenu(button);
  });

  document.addEventListener("click", function (event) {
    if (opener && !menu.contains(event.target)) {
      closeMenu(false);
    }
  });

  window.addEventListener("resize", function () {
    closeMenu(false);
  });

  menu.addEventListener("keydown", function (event) {
    var list = items();
    var at = list.indexOf(document.activeElement);
    switch (event.key) {
      case "Escape":
        event.preventDefault();
        closeMenu(true);
        break;
      case "Tab":
        closeMenu(false);
        break;
      case "ArrowDown":
        event.preventDefault();
        list[(at + 1) % list.length].focus();
        break;
      case "ArrowUp":
        event.preventDefault();
        list[(at - 1 + list.length) % list.length].focus();
        break;
      case "Home":
        event.preventDefault();
        list[0].focus();
        break;
      case "End":
        event.preventDefault();
        list[list.length - 1].focus();
        break;
    }
  });

  menu.addEventListener("click", function (event) {
    var item = event.target.closest("button[data-do]");
    if (!item || !opener) {
      return;
    }
    var found = stationOf(opener.closest("tr"));
    closeMenu(false);
    if (!found) {
      return;
    }
    switch (item.dataset.do) {
      case "copy": copyAddress(found.station); break;
      case "edit": edit(found.source, found.station); break;
      case "remove": removeStation(found.source, found.station); break;
    }
  });

  function copyAddress(station) {
    if (!navigator.clipboard) {
      say("This browser does not let the page copy here: " + station.url);
      return;
    }
    navigator.clipboard.writeText(station.url).then(function () {
      say("Copied the address of " + station.name + ".", true);
    }, function () {
      say("The address could not be copied: " + station.url);
    });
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

  var sourcePick = form.elements.source;
  var sourceRows = form.querySelectorAll("[data-for='source']");

  // edit opens the dialog on a station, or on a new one in source. Without a
  // source the station is added to one of several the dialog asks for.
  function edit(source, station) {
    editing = { source: source, station: station };
    logoData = "";
    var asking = !source;
    sourceRows.forEach(function (node) { node.hidden = !asking; });
    if (asking) {
      sourcePick.textContent = "";
      addable().forEach(function (s) {
        var option = el("option", "", s.title + " (" + s.folder + ")");
        option.value = s.name;
        sourcePick.appendChild(option);
      });
    }
    heading.textContent = station ? "Edit " + station.name : asking ? "Add a station" : "Add a station to " + source.title;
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

  addButton.addEventListener("click", function () {
    var list = addable();
    if (list.length > 0) {
      edit(list.length === 1 ? list[0] : null, null);
    }
  });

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
      source: editing.source ? editing.source.name : sourcePick.value,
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
