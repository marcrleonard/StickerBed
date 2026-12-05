// The test cut page (/cut/test): prints a grid of small squares with
// registration marks and cuts each with a different force and depth, so a
// person can find what kiss-cuts or cuts through their sticker paper, and
// save it as a preset for the cutting page. Each number of passes in the
// range gets its own grid, side by side. silhouette.js does the talking.
(() => {
  "use strict";

  const dataEl = document.getElementById("testcut-data");
  if (!dataEl) return;
  const S = window.Silhouette;
  const $ = (id) => document.getElementById(id);
  const NS = "http://www.w3.org/2000/svg";

  // The marks' corner is this far from the paper's corner, as on the
  // cutting page, and every position below is measured from it.
  const INSET_MM = 15;
  const PAPERS = { letter: { w: 215.9, h: 279.4 }, a4: { w: 210, h: 297 } };
  // The grid is forces across and depths down, so each row is one job.
  // Squares are 10 mm, 15 mm apart, when the test fits. A bigger range
  // gets smaller squares, down to 5 mm, with the gaps, the printed edge
  // past the cut and the corners in proportion: size gives those.
  const CELL = 10, MIN_CELL = 5, CELL_STEP = 0.5;
  const size = (cell) => ({ cell, pitch: cell * 1.5, bleed: cell / 10, radius: cell / 5 });
  // Squares this big say their force, depth and passes inside. Smaller
  // ones are too small to read; the row and column labels still say.
  const LABEL_CELL = 8;
  // Each mark needs a 22 mm square clear at its corner: the square mark at
  // the top left and the brackets at the top right and bottom left. The
  // depth labels sit left of the first grid, below the top-left square.
  // The force labels sit above each grid, just below the band the two top
  // squares take up, so the last grid can run almost to the right mark.
  // Only the grids' headings ("2 passes") print in that band, and the
  // marks are far enough apart that the headings end short of the
  // top-right square. The last row's depth label, centered on the row,
  // ends 2 mm below its middle (the font's descent included) and has to
  // clear the bottom-left mark's square.
  const CLEAR = 22;
  const TOP = CLEAR + 5;      // from the marks' corner to the first row, with room for the force labels
  const RIGHT = 3;            // from the last square to the right mark
  const HEADING = 18;         // room for a heading, at most "3 passes"
  const MAX_CELLS = 120;
  // Which part of the paper the test uses. A half leaves the other half for
  // a second test, so one sheet tests two papers' worth of settings or two
  // ranges. The marks stay this far from the line across the middle.
  const AREAS = { top: "Top half", bottom: "Bottom half", whole: "Whole page" };
  const HALF_GAP = 8;
  const DEFAULTS = { "force-from": 4, "force-to": 12, "force-step": 2, "depth-from": 1, "depth-to": 4, "passes-from": 1, "passes-to": 2, speed: 5, paper: "letter", area: "top", mat: "1" };
  const FIELDS = Object.keys(DEFAULTS);

  let settings = JSON.parse(dataEl.textContent).settings || [];
  let grid = null;       // {forces, depths, grids: [{passes, x}], cell, pitch, bleed, radius, marks, problem}
  let cutter = null;
  let busy = false, cutting = false, stopped = false;
  let picked = null;     // {force, depth, passes} chosen in the results

  // ---- Status, log, steps ----

  function status(text, bad) {
    $("cut-status").textContent = text;
    $("cut-status").classList.toggle("bad", !!bad);
  }

  function log(line) {
    const el = $("cut-log");
    el.textContent += `${new Date().toISOString().slice(11, 23)}  ${line}\n`;
    el.scrollTop = el.scrollHeight;
  }

  const done = (step, yes) => $("step-" + step).classList.toggle("done", yes);

  function buttons() {
    const ok = grid && !grid.problem;
    $("cut-print").disabled = busy || !ok;
    $("cut-connect").disabled = busy || !S.supported();
    $("cut-start").disabled = busy || !ok || !cutter;
    $("cut-start").hidden = cutting;
    $("cut-stop").hidden = !cutting;
    $("tc-save").disabled = !picked;
    for (const id of FIELDS) $("tc-" + id).disabled = busy;
  }

  async function run(fn) {
    if (busy) return;
    busy = true;
    buttons();
    try {
      await fn();
    } catch (e) {
      const msg = (e && e.message) || String(e);
      log("failed: " + msg);
      if (e && e.name === "NotFoundError") status(summary());
      else status(e && e.marksNotFound ? msg : "That didn't work: " + msg, true);
    } finally {
      busy = false;
      cutting = false;
      $("cut-progress").hidden = true;
      buttons();
    }
  }

  // ---- The grid ----

  const num = (id) => Math.round(Number($("tc-" + id).value));
  const last = (list) => list[list.length - 1];
  const paper = () => PAPERS[$("tc-paper").value] || PAPERS.letter;

  function steps(from, to, step) {
    const out = [];
    for (let v = from; v <= to && out.length <= MAX_CELLS; v += step) out.push(v);
    return out;
  }

  // layout works out the grids from the fields, or says what's wrong.
  // There is one grid per number of passes, side by side.
  function layout() {
    const f0 = num("force-from"), f1 = num("force-to"), fs = num("force-step");
    const d0 = num("depth-from"), d1 = num("depth-to");
    const p0 = num("passes-from"), p1 = num("passes-to");
    const g = { forces: [], depths: [], grids: [], problem: "" };
    if (!(f0 >= 1 && f1 <= 33 && f0 <= f1 && fs >= 1)) g.problem = "Force goes from 1 to 33, lowest first.";
    else if (!(d0 >= 0 && d1 <= 10 && d0 <= d1)) g.problem = "Depth goes from 0 to 10, lowest first.";
    else if (!(p0 >= 1 && p1 <= 3 && p0 <= p1)) g.problem = "Passes go from 1 to 3, lowest first.";
    else if (!(num("speed") >= 1 && num("speed") <= 30)) g.problem = "Speed goes from 1 to 30.";
    if (g.problem) return g;
    g.forces = steps(f0, f1, fs);
    g.depths = steps(d0, d1, 1);
    const passes = steps(p0, p1, 1);
    const count = g.forces.length * g.depths.length * passes.length;
    if (count > MAX_CELLS) {
      g.problem = `That's ${count} squares, and a test has at most ${MAX_CELLS}. Use a bigger force step, fewer depths or fewer passes.`;
      return g;
    }
    // The biggest squares that fit, from 10 mm down.
    const r = region();
    let wide, tall;
    for (let cell = CELL; cell >= MIN_CELL; cell -= CELL_STEP) {
      Object.assign(g, place(g.forces.length, g.depths.length, passes, cell));
      g.marks.y += r.top;
      wide = INSET_MM * 2 + g.marks.w > paper().w;
      tall = g.marks.y + g.marks.h > r.bottom;
      if (!wide && !tall) return g;
    }
    g.problem = wide
      ? `That's more squares than fit across the page. Use a bigger force step${passes.length > 1 ? " or fewer passes" : ""}.`
      : `That's more depths than fit on the ${r.name}. Use fewer depths${r.name === "page" ? "" : " or the whole page"}.`;
    return g;
  }

  // place lays out n forces by m depths, one grid per number of passes,
  // with squares cell mm across, and puts the marks around them.
  function place(n, m, passes, cell) {
    const s = size(cell);
    const across = n * s.pitch - (s.pitch - cell);
    const grids = passes.map((p, i) => ({ passes: p, x: CLEAR + s.bleed + i * (across + cell) }));
    const end = last(grids);
    const w = Math.max(end.x + across + RIGHT, end.x - s.bleed + HEADING + CLEAR);
    const h = TOP + (m - 1) * s.pitch + cell / 2 + 2 + CLEAR;
    return { ...s, grids, marks: { x: INSET_MM, y: INSET_MM, w, h } };
  }

  // region is the part of the paper the test may use, top to bottom in mm.
  function region() {
    const h = paper().h;
    switch ($("tc-area").value) {
      case "bottom": return { top: h / 2, bottom: h - INSET_MM, name: "bottom half" };
      case "whole": return { top: 0, bottom: h - INSET_MM, name: "page" };
      default: return { top: 0, bottom: h / 2 - HALF_GAP, name: "top half" };
    }
  }

  // The top-left corner of a square, as cut, from the marks' corner: the
  // square in a grid for the row's depth and the column's force.
  const cellAt = (one, row, col) => [one.x + col * grid.pitch, TOP + row * grid.pitch];

  // A rounded square from (x, y), clockwise from the middle of its top
  // edge back to there, with the corners as short straight steps.
  function square(x, y, size, r) {
    const pts = [[x + size / 2, y]];
    const corner = (cx, cy, start) => {
      for (let i = 0; i <= 6; i++) {
        const a = start + (i * Math.PI) / 12;
        pts.push([cx + r * Math.cos(a), cy + r * Math.sin(a)]);
      }
    };
    corner(x + size - r, y + r, -Math.PI / 2);
    corner(x + size - r, y + size - r, 0);
    corner(x + r, y + size - r, Math.PI / 2);
    corner(x + r, y + r, Math.PI);
    pts.push([x + size / 2, y]);
    return pts;
  }

  const label = (force, depth) => `F${force} D${depth}`;
  const passesText = (n) => (n === 1 ? "1 pass" : `${n} passes`);
  // key names one square across all the grids.
  const key = (force, depth, passes) => `${label(force, depth)} P${passes}`;

  // ---- Drawing ----

  const el = (parent, name, attrs, text) => {
    const n = document.createElementNS(NS, name);
    for (const [k, v] of Object.entries(attrs || {})) n.setAttribute(k, v);
    if (text !== undefined) n.textContent = text;
    parent.appendChild(n);
    return n;
  };

  // drawPage draws what prints: the marks, the labels and the squares.
  // A square big enough says its force, depth and passes, so it can be
  // told apart once peeled.
  function drawPage(svg) {
    const p = paper();
    svg.setAttribute("viewBox", `0 0 ${p.w} ${p.h}`);
    svg.replaceChildren();
    if (!grid || grid.problem) return;
    const m = grid.marks;
    S.marksSVG(svg, m);
    const g = el(svg, "g", { transform: `translate(${m.x} ${m.y})`, "font-family": "sans-serif", fill: "#222" });
    const { cell, bleed, radius } = grid;
    grid.depths.forEach((d, row) => {
      const [x, y] = cellAt(grid.grids[0], row, 0);
      el(g, "text", { x: x - bleed - 1.5, y: y + cell / 2 + 1, "font-size": 3, "text-anchor": "end" }, `D${d}`);
    });
    for (const one of grid.grids) {
      el(g, "text", { x: one.x - bleed, y: CLEAR - 3, "font-size": 3.5, "font-weight": 600 }, passesText(one.passes));
      grid.forces.forEach((f, col) => {
        const [x] = cellAt(one, 0, col);
        el(g, "text", { x: x + cell / 2, y: TOP - bleed - 1, "font-size": 3, "text-anchor": "middle" }, `F${f}`);
      });
      grid.depths.forEach((d, row) => grid.forces.forEach((f, col) => {
        const [x, y] = cellAt(one, row, col);
        el(g, "rect", { x: x - bleed, y: y - bleed, width: cell + 2 * bleed, height: cell + 2 * bleed, rx: radius + bleed, fill: "#d9dde3" });
        if (cell < LABEL_CELL) return;
        el(g, "text", { x: x + cell / 2, y: y + 0.46 * cell, "font-size": 0.2 * cell, "text-anchor": "middle" }, label(f, d));
        el(g, "text", { x: x + cell / 2, y: y + 0.7 * cell, "font-size": 0.16 * cell, "text-anchor": "middle" }, passesText(one.passes));
      }));
    }
  }

  // The preview is the printed page with the cut lines over it. They turn
  // solid as they are sent to the cutter.
  function drawPreview() {
    const svg = $("cut-preview"), p = paper();
    drawPage(svg);
    const sheet = el(svg, "rect", { x: 0, y: 0, width: p.w, height: p.h, class: "cut-paper" });
    svg.insertBefore(sheet, svg.firstChild);
    if ($("tc-area").value !== "whole") {
      el(svg, "line", { x1: 0, y1: p.h / 2, x2: p.w, y2: p.h / 2, class: "tc-half" });
    }
    if (!grid || grid.problem) return;
    const g = el(svg, "g", { transform: `translate(${grid.marks.x} ${grid.marks.y})` });
    for (const one of grid.grids) {
      grid.depths.forEach((d, row) => grid.forces.forEach((f, col) => {
        const [x, y] = cellAt(one, row, col);
        el(g, "path", { d: "M" + square(x, y, grid.cell, grid.radius).map(([a, b]) => `${a} ${b}`).join("L"), class: "cut-line", "data-cell": key(f, d, one.passes) });
      }));
    }
  }

  function markSent(cells) {
    for (const line of document.querySelectorAll("#cut-preview .cut-line")) {
      line.classList.toggle("sent", cells.has(line.dataset.cell));
    }
  }

  // "1 pass", "1 and 2 passes" or "1, 2 and 3 passes".
  function passesList(grids) {
    const n = grids.map((one) => one.passes);
    return n.length === 1 ? passesText(n[0]) : `${n.slice(0, -1).join(", ")} and ${last(n)} passes`;
  }

  const summary = () => grid && !grid.problem
    ? `${grid.forces.length * grid.depths.length * grid.grids.length} squares of ${grid.cell} mm: force ${grid.forces[0]} to ${last(grid.forces)}, depth ${grid.depths[0]} to ${last(grid.depths)}, ${passesList(grid.grids)}`
    : "";

  // refresh redraws everything after a field changes.
  function refresh() {
    grid = layout();
    $("tc-grid-hint").textContent = grid.problem || summary() + ".";
    $("tc-grid-hint").classList.toggle("bad", !!grid.problem);
    status(grid.problem || "Each square is cut with a different force and depth.", !!grid.problem);
    done("print", false);
    drawPreview();
    drawCells();
    buttons();
  }

  async function print() {
    const holder = $("print-sheet");
    const svg = document.createElementNS(NS, "svg");
    drawPage(svg);
    const printed = await S.printPage(holder, svg, "print-sheet " + $("tc-paper").value, "Test sheet");
    if (printed.pdf) status("The page opened in Preview. Print it from there at 100% (Actual Size).");
    done("print", true);
  }

  // ---- The cutter ----

  function showCutter(held) {
    $("cut-device").classList.toggle("on", !!cutter);
    $("cut-device-name").textContent = cutter ? cutter.name + (cutter.tested ? "" : " (untested model)") : "No cutter connected";
    $("cut-tool").textContent = cutter && held ? S.toolName(held[0]) : "";
    $("tc-blade-hint").hidden = !(cutter && held && held[0] !== S.TOOL_AUTOBLADE);
    done("connect", !!cutter);
  }

  async function connect() {
    const c = await S.connect(log);
    if (!c.known) throw new Error(`${c.name} isn't supported yet. This works with Cameo 4, Cameo 5 and Portrait 3 or 4 machines.`);
    await c.hello();
    cutter = c;
    showCutter(await c.tools());
    status(summary());
  }

  // The cutting page's position correction, if one was set there: it's
  // the machine's, so it applies here too.
  function nudge() {
    try {
      const s = JSON.parse(localStorage.getItem("silhouette-cut") || "{}");
      return { x: Number(s["nudge-x"]) || 0, y: Number(s["nudge-y"]) || 0 };
    } catch (e) {
      return { x: 0, y: 0 };
    }
  }

  // cut runs one job per depth (a row across every grid), since the
  // AutoBlade sets its depth at the start of a job. Within a row each
  // square has its own force, and is cut its grid's number of times
  // before the next, as the cutting page does with passes.
  async function cut() {
    const held = await cutter.tools();
    if (held && (held[0] === 0 || held[0] === 255)) {
      throw new Error("the cutter doesn't see a blade in the left holder. Push it all the way down and close the lock.");
    }
    showCutter(held);
    const g = grid, total = g.forces.length * g.depths.length * g.grids.length;
    const sent = new Set();
    cutting = true;
    stopped = false;
    buttons();
    markSent(sent);
    $("cut-progress").hidden = false;
    $("cut-bar").style.width = "0";
    for (const [row, depth] of g.depths.entries()) {
      // paths go to the cutter; cuts says which square each one is, and
      // whether it is that square's last pass.
      const paths = [], cuts = [];
      for (const one of g.grids) {
        g.forces.forEach((force, col) => {
          const [x, y] = cellAt(one, row, col);
          for (let i = 1; i <= one.passes; i++) {
            paths.push({ points: square(x, y, g.cell, g.radius), force });
            cuts.push({ force, passes: one.passes, cell: key(force, depth, one.passes), last: i === one.passes });
          }
        });
      }
      const prefix = g.depths.length > 1 ? `Depth ${depth} (${row + 1} of ${g.depths.length}): ` : "";
      status(prefix + "finding the registration marks…");
      log(`row ${row + 1}: depth ${depth}`);
      const n = await cutter.cut({
        mat: $("tc-mat").value,
        force: g.forces[0], speed: num("speed"), depth,
        marks: g.marks,
        paths,
        nudge: nudge(),
        onProgress: (k) => {
          const c = cuts[k - 1];
          if (c.last) sent.add(c.cell);
          markSent(sent);
          status(prefix + `cutting force ${c.force}, ${passesText(c.passes)}…`);
          $("cut-bar").style.width = `${(100 * (row + k / paths.length)) / g.depths.length}%`;
        },
      });
      if (n < paths.length || stopped) {
        status(`Stopped after ${sent.size} of ${total} squares.`);
        return;
      }
    }
    status("Done. Unload the mat, peel the squares, and save what worked.");
  }

  // ---- Results and saved settings ----

  function drawCells() {
    const box = $("tc-cells");
    box.replaceChildren();
    if (!grid || grid.problem) return;
    const span = (className, text) => {
      const s = document.createElement("span");
      s.className = className;
      s.textContent = text;
      box.appendChild(s);
    };
    // Laid out like the printed grids, one under the other: forces
    // across, depths down.
    box.style.setProperty("--cols", grid.forces.length);
    for (const { passes } of grid.grids) {
      span("tc-pass", passesText(passes));
      span("", "");
      for (const f of grid.forces) span("tc-head", `F${f}`);
      for (const d of grid.depths) {
        span("tc-head", `D${d}`);
        for (const f of grid.forces) {
          const b = document.createElement("button");
          b.type = "button";
          b.className = "tc-cell";
          b.setAttribute("aria-label", `Force ${f}, depth ${d}, ${passesText(passes)}`);
          b.setAttribute("aria-pressed", String(!!picked && picked.force === f && picked.depth === d && picked.passes === passes));
          b.addEventListener("click", () => {
            picked = { force: f, depth: d, passes };
            for (const other of box.querySelectorAll(".tc-cell")) other.setAttribute("aria-pressed", String(other === b));
            $("tc-save-msg").textContent = `Force ${f}, depth ${d}, speed ${num("speed")}, ${passesText(passes)}.`;
            buttons();
          });
          box.appendChild(b);
        }
      }
    }
    // A pick that is no longer on the grids doesn't count.
    if (picked && !(grid.forces.includes(picked.force) && grid.depths.includes(picked.depth) && grid.grids.some((one) => one.passes === picked.passes))) {
      picked = null;
      $("tc-save-msg").textContent = "";
    }
  }

  const describe = (s) => `force ${s.force}, depth ${s.depth}, speed ${s.speed}${s.passes > 1 ? `, ${s.passes} passes` : ""}`;

  function drawSaved() {
    const list = $("tc-saved");
    list.replaceChildren();
    $("tc-none").hidden = settings.length > 0;
    const names = $("tc-materials");
    names.replaceChildren();
    const seen = new Set();
    for (const s of settings) {
      if (!seen.has(s.material.toLowerCase())) {
        seen.add(s.material.toLowerCase());
        names.appendChild(new Option(s.material));
      }
      const li = document.createElement("li");
      const text = document.createElement("span");
      const name = document.createElement("strong");
      name.textContent = s.material;
      text.append(name, ` · ${s.cut === "kiss" ? "kiss cut" : "through cut"}: ${describe(s)}`);
      const del = document.createElement("button");
      del.type = "button";
      del.className = "btn sec tc-delete";
      del.textContent = "Delete";
      del.setAttribute("aria-label", `Delete ${s.material}, ${s.cut === "kiss" ? "kiss cut" : "through cut"}`);
      del.addEventListener("click", () => remove(s));
      li.append(text, del);
      list.appendChild(li);
    }
  }

  async function send(url, method, body) {
    const res = await fetch(url, {
      method,
      headers: { Accept: "application/json", "Content-Type": "application/json" },
      body: body ? JSON.stringify(body) : undefined,
    });
    const out = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(out.error || "The server said no.");
    return out;
  }

  async function save() {
    const msg = $("tc-save-msg");
    const cut = document.querySelector('input[name="tc-cut"]:checked').value;
    try {
      const out = await send("/cut/settings", "POST", {
        material: $("tc-material").value, cut,
        force: picked.force, depth: picked.depth, speed: num("speed"), passes: picked.passes,
      });
      settings = out.settings;
      drawSaved();
      const s = settings.find((x) => x.id === out.saved);
      msg.textContent = s ? `Saved: ${s.material}, ${cut === "kiss" ? "kiss cut" : "through cut"}.` : "Saved.";
      msg.classList.remove("bad");
    } catch (e) {
      msg.textContent = e.message;
      msg.classList.add("bad");
    }
  }

  async function remove(s) {
    try {
      const out = await send(`/cut/settings/${s.id}`, "DELETE");
      settings = out.settings;
      drawSaved();
    } catch (e) {
      $("tc-save-msg").textContent = e.message;
      $("tc-save-msg").classList.add("bad");
    }
  }

  // ---- Remembered fields ----

  function remembered() {
    try { return JSON.parse(localStorage.getItem("silhouette-test") || "{}"); } catch (e) { return {}; }
  }

  function remember() {
    const s = {};
    for (const id of FIELDS) s[id] = $("tc-" + id).value;
    try { localStorage.setItem("silhouette-test", JSON.stringify(s)); } catch (e) { /* not remembered */ }
  }

  function setUp() {
    for (const m of S.MATS) $("tc-mat").add(new Option(m.label, m.code));
    for (const [key, name] of Object.entries(AREAS)) $("tc-area").add(new Option(name, key));
    const s = remembered();
    for (const id of FIELDS) $("tc-" + id).value = s[id] !== undefined && s[id] !== "" ? s[id] : DEFAULTS[id];
    if (!(s.paper in PAPERS)) $("tc-paper").value = DEFAULTS.paper;
    if (!(s.area in AREAS)) $("tc-area").value = DEFAULTS.area;
    if (!S.MATS.some((m) => m.code === $("tc-mat").value)) $("tc-mat").value = DEFAULTS.mat;
    for (const id of FIELDS) {
      $("tc-" + id).addEventListener("change", () => { remember(); refresh(); });
    }
  }

  // ---- Wiring ----

  setUp();
  refresh();
  drawSaved();
  $("cut-print").addEventListener("click", () => run(print));
  $("cut-connect").addEventListener("click", () => run(connect));
  $("cut-start").addEventListener("click", () => run(cut));
  $("cut-stop").addEventListener("click", () => {
    stopped = true;
    if (cutter) cutter.stop();
    status("Stopping once the cutter finishes what it has…");
  });
  $("tc-save").addEventListener("click", save);
  $("cut-copy").addEventListener("click", async () => {
    try { await navigator.clipboard.writeText($("cut-log").textContent); } catch (e) { /* select it by hand */ }
  });
  if (S.supported()) {
    S.onDisconnect((device) => {
      if (!cutter || device !== cutter.device) return;
      cutter = null;
      showCutter(null);
      status("The cutter was unplugged or switched off.", true);
      buttons();
    });
  } else {
    $("cut-unsupported").hidden = false;
  }
  buttons();
})();
