// The print-and-cut page (/sheets/{id}/cut): lays out one or more sheets
// on a page inside registration marks, prints it, and runs a Silhouette
// cutter over USB, without Silhouette Studio. silhouette.js does the
// talking; this is the page around it.
(() => {
  "use strict";

  const dataEl = document.getElementById("cut-data");
  if (!dataEl) return;
  const data = JSON.parse(dataEl.textContent);
  const S = window.Silhouette;
  const $ = (id) => document.getElementById(id);
  const NS = "http://www.w3.org/2000/svg";

  // The marks sit at a fixed place on the paper, like Silhouette Studio's:
  // the square's corner INSET from the paper's top-left corner, the marks
  // as far apart as Silhouette's area on that paper. Everything below is
  // in mm from the square's corner, which is the cutter's zero once it has
  // found the marks. Sheets go anywhere inside the marks, as long as no
  // cut line enters the CORNER square at a mark.
  const INSET = data.inset_mm;
  const CORNER = data.corner_mm;
  const GAP = 2; // between sheets, so their cut lines never meet
  const MAX_SHEETS = 12;
  // Starting points, not tested values: they need trying on real paper.
  const GUESSES = [
    { key: "kiss", label: "Stickers only, backing left whole", force: 6, speed: 5, depth: 1, passes: 1 },
    { key: "through", label: "All the way through", force: 14, speed: 5, depth: 3, passes: 1 },
  ];
  // What the person found with the test cut page, saved on their account.
  const SAVED = (data.settings || []).map((s) => ({
    key: "saved-" + s.id,
    label: `${s.material}, ${s.cut === "kiss" ? "kiss cut" : "through cut"}`,
    force: s.force, speed: s.speed, depth: s.depth, passes: s.passes,
  }));
  const PRESETS = [...SAVED, ...GUESSES];
  const FIELDS = ["paper", "orientation", "mat", "material", "force", "speed", "depth", "passes", "nudge-x", "nudge-y"];

  // Every sheet that can go on the page, by ID: the person's own, and the
  // one the page is for (which may be someone else's public sheet).
  const sheets = new Map(data.sheets.map((s) => [s.id, s]));
  sheets.set(data.sheet.id, data.sheet);
  // Each sheet's export once asked for: {state: "loading"|"ready"|"failed",
  // picture, paths, stickers, message}.
  const prepared = new Map();

  // The layout: which sheets are on the page, where, and which way up. x
  // and y are the top-left corner of the sheet as it lies on the page.
  let items = [];
  let selected = -1;
  let cutter = null;
  let busy = false, cutting = false;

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

  // ready reports whether every sheet on the page is prepared and placed
  // where it can be cut.
  const allPrepared = () => items.length > 0 && items.every((it) => (prepared.get(it.sheet) || {}).state === "ready");
  const ready = () => allPrepared() && problems().size === 0;

  function buttons() {
    $("cut-print").disabled = busy || !ready();
    $("cut-connect").disabled = busy || !S.supported();
    $("cut-start").disabled = busy || !ready() || !cutter;
    $("cut-start").hidden = cutting;
    $("cut-stop").hidden = !cutting;
    $("lay-add").disabled = cutting || items.length >= MAX_SHEETS;
    $("lay-fit").disabled = cutting || !allPrepared();
    $("lay-arrange").disabled = cutting || !items.length;
  }

  // run does one thing at a time and reports any failure.
  async function run(fn) {
    if (busy) return;
    busy = true;
    buttons();
    try {
      await fn();
    } catch (e) {
      const msg = (e && e.message) || String(e);
      log("failed: " + msg);
      // Closing the browser's device prompt isn't a failure.
      if (e && e.name === "NotFoundError") showSummary();
      else status(e && e.marksNotFound ? msg : "That didn't work: " + msg, true);
    } finally {
      busy = false;
      cutting = false;
      buttons();
    }
  }

  // ---- The page ----

  const landscape = () => $("cut-orientation").value === "landscape";
  // page is the paper and the marks on it, the way up it prints.
  function page() {
    const p = data.papers[$("cut-paper").value] || data.papers.letter;
    return landscape()
      ? { label: p.label, w: p.h, h: p.w, mw: p.marks_h, mh: p.marks_w }
      : { label: p.label, w: p.w, h: p.h, mw: p.marks_w, mh: p.marks_h };
  }
  const marks = () => ({ x: INSET, y: INSET, w: page().mw, h: page().mh });

  // A sheet lies on the page rotated clockwise by 0, 90, 180 or 270
  // degrees. sideways reports whether its width and height swap.
  const ROTATIONS = [0, 90, 180, 270];
  const sideways = (rotation) => rotation === 90 || rotation === 270;

  // Each sheet on the page has its own scale: how large it prints, 1 being
  // the size it was designed at.
  const MIN_SCALE = 0.25, MAX_SCALE = 1.5;
  const scaleOf = (it) => it.scale || 1;

  // dims is a sheet's size as printed: its own, times its scale.
  function dims(it) {
    const s = sheets.get(it.sheet), k = scaleOf(it);
    return { w: s.w * k, h: s.h * k };
  }

  // enlargedOn lists a sheet's PNG and JPEG stickers that print larger
  // than their pixels allow, at its scale: those enlarged on the sheet,
  // and any that a scale above 100% pushes past it. Each has its title and
  // how many times its original size it prints (1.01 allows for rounding).
  function enlargedOn(it) {
    const pr = prepared.get(it.sheet);
    if (!pr || pr.state !== "ready") return [];
    return pr.raster.map((r) => ({ title: r.title, k: r.enlarged * scaleOf(it) })).filter((r) => r.k > 1.01);
  }

  // size is how much room a sheet takes on the page, the way it lies.
  function size(it) {
    const s = dims(it);
    return sideways(it.rotation) ? { w: s.h, h: s.w } : { w: s.w, h: s.h };
  }

  // place maps a point on a sheet, in the sheet's own mm, to the page,
  // from the square mark.
  function place(it, [px, py]) {
    const s = dims(it);
    px *= scaleOf(it);
    py *= scaleOf(it);
    switch (it.rotation) {
      case 90: return [it.x + s.h - py, it.y + px];
      case 180: return [it.x + s.w - px, it.y + s.h - py];
      case 270: return [it.x + py, it.y + s.w - px];
    }
    return [it.x + px, it.y + py];
  }


  const round = (v) => Math.round(v * 2) / 2;
  const mm = (v) => (Math.round(v * 100) / 100).toString();

  // ---- Checking the layout ----

  // cornerSquares are where nothing may be cut: one at each mark.
  function cornerSquares() {
    const { mw, mh } = page();
    return [[0, 0], [mw - CORNER, 0], [0, mh - CORNER]].map(([x, y]) => ({ x, y, w: CORNER, h: CORNER }));
  }

  const inside = (px, py, r) => px > r.x && px < r.x + r.w && py > r.y && py < r.y + r.h;
  const apart = (a, b, gap) => a.x >= b.x + b.w + gap || b.x >= a.x + a.w + gap || a.y >= b.y + b.h + gap || b.y >= a.y + a.h + gap;
  const rectOf = (it) => ({ x: it.x, y: it.y, ...size(it) });

  // pointsOf is every cut line point of a sheet lying either way up, from
  // its top-left corner on the page, with more added along long straight
  // parts so none crosses a corner unseen. Kept, as arranging asks often.
  const pointCache = new Map();
  function pointsOf(id, rotation, scale) {
    const key = `${id}:${rotation}:${scale}`, p = prepared.get(id);
    if (!p || p.state !== "ready") return [];
    if (pointCache.has(key)) return pointCache.get(key);
    const at = { sheet: id, x: 0, y: 0, rotation, scale };
    const out = [];
    for (const path of p.paths) {
      for (let i = 0; i < path.length; i++) {
        out.push(place(at, path[i]));
        if (i === 0) continue;
        const [x0, y0] = path[i - 1], [x1, y1] = path[i];
        const n = Math.floor(Math.hypot(x1 - x0, y1 - y0));
        for (let k = 1; k <= n; k++) out.push(place(at, [x0 + ((x1 - x0) * k) / (n + 1), y0 + ((y1 - y0) * k) / (n + 1)]));
      }
    }
    pointCache.set(key, out);
    return out;
  }

  // trouble says what is wrong with a sheet where it is now, if anything,
  // given the other sheets placed: "off" (past the marks), "corner" (a cut
  // line in a mark's corner) or "overlap" (too near another sheet).
  function trouble(it, others) {
    const r = rectOf(it), { mw, mh } = page(), slack = 0.01;
    if (r.x < -slack || r.y < -slack || r.x + r.w > mw + slack || r.y + r.h > mh + slack) return "off";
    if (others.some((o) => !apart(r, rectOf(o), GAP - slack))) return "overlap";
    const squares = cornerSquares().filter((q) => !apart(r, q, 0));
    if (squares.length && pointsOf(it.sheet, it.rotation, scaleOf(it)).some(([x, y]) => squares.some((q) => inside(x + it.x, y + it.y, q)))) return "corner";
    return "";
  }

  // problems finds every sheet that can't be cut where it is: index -> why.
  // Two sheets too close count against the later one, which is the one
  // just added or the one Arrange automatically found no room for.
  function problems() {
    const out = new Map();
    items.forEach((it, i) => {
      const why = trouble(it, items.slice(0, i));
      if (why) out.set(i, why);
    });
    return out;
  }

  // spotFor finds the first place a sheet fits among the ones placed,
  // trying it as it lies and a quarter turn on (sideways first if prefer
  // is true, upright first if false): top to bottom, then left to right,
  // at the marks' edges, just past their corners, and beside or below
  // each placed sheet. It returns {x, y, rotation} or null.
  function spotFor(it, placed, prefer) {
    const { mw, mh } = page();
    const r = it.rotation, alt = (r + 90) % 360;
    const ways = prefer === undefined || prefer === sideways(r) ? [r, alt] : [alt, r];
    for (const rotation of ways) {
      const t = { ...it, rotation };
      const { w, h } = size(t);
      const xs = new Set([0, CORNER, mw - w, mw - CORNER - w]);
      const ys = new Set([0, CORNER, mh - h, mh - CORNER - h]);
      for (const o of placed) {
        const r = rectOf(o);
        xs.add(r.x + r.w + GAP);
        ys.add(r.y + r.h + GAP);
        xs.add(r.x - GAP - w);
        ys.add(r.y);
      }
      const sortedX = [...xs].filter((v) => v >= 0).sort((a, b) => a - b);
      const sortedY = [...ys].filter((v) => v >= 0).sort((a, b) => a - b);
      for (const y of sortedY) {
        for (const x of sortedX) {
          const c = { ...t, x, y };
          if (!trouble(c, placed)) return { x, y, rotation };
        }
      }
    }
    return null;
  }

  // arrange places every sheet again. Placing one at a time can box
  // itself in (two 4 × 6 in sheets fit on Letter only if both lie
  // sideways), so it tries a few ways (as they are, all sideways, all
  // upright, the biggest first) and keeps the one that places the most sheets in the
  // least room. A sheet with no room stays where it was, shown in red.
  function arrange() {
    const best = bestArrangement();
    for (const [i, spot] of best.spots) Object.assign(items[i], spot);
    changed();
  }

  // bestArrangement works out arrange's placing without applying it:
  // {spots: index -> {x, y, rotation}, score: [sheets left out, room used]}.
  function bestArrangement() {
    const area = (it) => { const z = size(it); return z.w * z.h; };
    const orders = [items.map((_, i) => i), items.map((_, i) => i).sort((a, b) => area(items[b]) - area(items[a]))];
    let best = null;
    for (const order of orders) {
      for (const prefer of [undefined, true, false]) {
        const spots = new Map(), placed = [];
        for (const i of order) {
          const spot = spotFor(items[i], placed, prefer);
          if (spot) {
            spots.set(i, spot);
            placed.push({ ...items[i], ...spot });
          }
        }
        const r = placed.reduce((m, it) => { const z = rectOf(it); return { w: Math.max(m.w, z.x + z.w), h: Math.max(m.h, z.y + z.h) }; }, { w: 0, h: 0 });
        const score = [items.length - spots.size, r.w * r.h];
        if (!best || score[0] < best.score[0] || (score[0] === best.score[0] && score[1] < best.score[1] - 0.01)) best = { spots, score };
      }
    }
    return best;
  }

  // fitScale sets every sheet to the same scale: the largest, up to 100%,
  // at which arranging puts them all on the page, and arranges them at it.
  // Bigger isn't always worse (a size can fit sideways when a smaller one
  // doesn't), so it steps down 5% at a time to the first that fits, then
  // tries each percent up to where it came from.
  function fitScale() {
    const was = items.map(scaleOf);
    const fits = (k) => {
      for (const it of items) it.scale = k;
      const best = bestArrangement();
      return best.score[0] === 0 ? best : null;
    };
    let found = null, at = 0;
    for (let k = 100; k >= MIN_SCALE * 100 && !found; k -= 5) {
      found = fits(k / 100);
      at = k;
    }
    if (!found) {
      items.forEach((it, i) => { it.scale = was[i]; });
      status("Even at 25% the sheets don't all fit on this page. Try the other paper, or take one off.", true);
      return;
    }
    for (let k = Math.min(100, at + 4); k > at; k--) {
      const better = fits(k / 100);
      if (better) { found = better; at = k; break; }
    }
    for (const it of items) it.scale = at / 100;
    for (const [i, spot] of found.spots) Object.assign(items[i], spot);
    selected = -1;
    changed();
  }

  // scaleSheet changes one sheet's scale, about its center, keeping it on
  // the page where it can. If that leaves sheets that can't be cut where
  // they are, they're arranged again (when that places them all).
  function scaleSheet(i, percent) {
    const it = items[i];
    const k = Math.min(MAX_SCALE, Math.max(MIN_SCALE, Math.round(percent) / 100));
    // Unchanged (or not a number): leave the list alone, since rebuilding
    // it while its input loses focus fires change again.
    if (!Number.isFinite(k) || Math.abs(k - scaleOf(it)) < 0.0001) return false;
    const before = problems().size, old = size(it);
    it.scale = k;
    const now = size(it), { mw, mh } = page();
    it.x = round(Math.max(0, Math.min(it.x + (old.w - now.w) / 2, mw - now.w)));
    it.y = round(Math.max(0, Math.min(it.y + (old.h - now.h) / 2, mh - now.h)));
    if (problems().size > before) {
      const best = bestArrangement();
      if (best.score[0] === 0) for (const [j, spot] of best.spots) Object.assign(items[j], spot);
    }
    selected = i;
    changed();
    return true;
  }

  // showScale says what scaling does to the stickers, when any sheet isn't
  // at 100%.
  function showScale() {
    const hint = $("lay-scale-hint");
    const off = items.map(scaleOf).filter((k) => Math.abs(k - 1) > 0.0001);
    hint.classList.toggle("bad", off.length > 0);
    if (!off.length) {
      hint.textContent = "Fit sets every sheet to the largest size, up to 100%, at which they all fit.";
      return;
    }
    const k = off[0];
    hint.textContent = `A sheet not at 100% prints its stickers smaller or larger than designed: at ${Math.round(k * 100)}%, a 40 mm sticker comes out ${mm(40 * k)} mm.` +
      (off.some((x) => x > 1) ? " Above 100% the print gets softer." : "");
  }

  // ---- Drawing ----

  const el = (parent, name, attrs, text) => {
    const n = document.createElementNS(NS, name);
    for (const [k, v] of Object.entries(attrs || {})) n.setAttribute(k, v);
    if (text !== undefined) n.textContent = text;
    parent.appendChild(n);
    return n;
  };

  // sheetTransform puts a sheet's own drawing (its picture, its cut lines)
  // where it lies on the page, inside a group already at the marks.
  function sheetTransform(it) {
    const s = dims(it), k = `scale(${scaleOf(it)})`;
    const at = (x, y) => `translate(${+x.toFixed(3)} ${+y.toFixed(3)})`;
    switch (it.rotation) {
      case 90: return `${at(it.x + s.h, it.y)} rotate(90) ${k}`;
      case 180: return `${at(it.x + s.w, it.y + s.h)} rotate(180) ${k}`;
      case 270: return `${at(it.x, it.y + s.w)} rotate(270) ${k}`;
    }
    return `${at(it.x, it.y)} ${k}`;
  }

  // drawPage draws what prints into svg: the marks and every sheet's
  // picture. With preview, it adds the paper, the marks' clear corners,
  // each sheet's edge and its cut lines.
  function drawPage(svg, preview) {
    const p = page(), m = marks();
    if (preview) {
      el(svg, "rect", { x: 0, y: 0, width: p.w, height: p.h, class: "cut-paper" });
    }
    const g = el(svg, "g", { transform: `translate(${m.x} ${m.y})` });
    if (preview) {
      for (const q of cornerSquares()) el(g, "rect", { x: q.x, y: q.y, width: q.w, height: q.h, class: "cut-corner" });
    }
    const found = preview ? problems() : new Map();
    let line = 0;
    items.forEach((it, i) => {
      const s = sheets.get(it.sheet), pr = prepared.get(it.sheet) || {};
      const sg = el(g, "g", { transform: sheetTransform(it), "data-i": i, class: "lay-sheet" + (i === selected ? " selected" : "") + (found.has(i) ? " problem" : "") });
      if (pr.state === "ready") {
        el(sg, "image", { href: pr.picture, x: 0, y: 0, width: s.w, height: s.h, preserveAspectRatio: "none" });
      }
      if (!preview) return;
      el(sg, "rect", { x: 0, y: 0, width: s.w, height: s.h, class: "cut-sheet-edge" });
      if (pr.state !== "ready") {
        el(sg, "text", { x: s.w / 2, y: s.h / 2, class: "lay-wait", "text-anchor": "middle" }, pr.state === "failed" ? "Couldn't prepare" : "Preparing…");
        return;
      }
      for (const pts of pr.paths) {
        el(sg, "path", { d: "M" + pts.map(([x, y]) => `${x} ${y}`).join("L"), class: "cut-line", "data-line": line++ });
      }
    });
    S.marksSVG(svg, m);
  }

  // The preview is the page, or the mat with the page on its top-left
  // corner, as the cutter sees it.
  function drawPreview() {
    const svg = $("cut-preview"), p = page();
    svg.replaceChildren();
    if ($("cut-view-mat").checked) {
      const mat = S.MATS.find((x) => x.code === $("cut-mat").value) || S.MATS[0];
      // The cutter's mat sizes are given length first: down, then across.
      const mw = mat.inches[1] * 25.4, mh = mat.inches[0] * 25.4;
      svg.setAttribute("viewBox", `-6 -6 ${mw + 12} ${mh + 12}`);
      el(svg, "rect", { x: -6, y: -6, width: mw + 12, height: mh + 12, rx: 4, class: "cut-mat" });
      for (let x = 25.4; x < mw; x += 25.4) el(svg, "line", { x1: x, y1: 0, x2: x, y2: mh, class: "cut-mat-grid" });
      for (let y = 25.4; y < mh; y += 25.4) el(svg, "line", { x1: 0, y1: y, x2: mw, y2: y, class: "cut-mat-grid" });
      el(svg, "rect", { x: 0, y: 0, width: mw, height: mh, class: "cut-mat-edge" });
    } else {
      svg.setAttribute("viewBox", `0 0 ${p.w} ${p.h}`);
    }
    drawPage(svg, true);
  }

  function markSent(upTo) {
    for (const line of document.querySelectorAll("#cut-preview .cut-line")) {
      line.classList.toggle("sent", Number(line.dataset.line) < upTo);
    }
  }

  // ---- The list of sheets ----

  function drawList() {
    const list = $("lay-list");
    list.replaceChildren();
    const found = problems();
    items.forEach((it, i) => {
      const s = sheets.get(it.sheet), pr = prepared.get(it.sheet) || {};
      const li = document.createElement("li");
      li.className = "lay-row" + (i === selected ? " selected" : "") + (found.has(i) ? " problem" : "");
      const name = document.createElement("button");
      name.type = "button";
      name.className = "lay-name";
      name.textContent = s.name;
      name.title = "Select it, then move it with the arrow keys";
      name.addEventListener("click", () => select(i));
      const info = document.createElement("span");
      info.className = "hint";
      const sz = size(it);
      info.textContent = pr.state === "failed" ? pr.message : `${mm(sz.w)} × ${mm(sz.h)} mm` + (found.has(i) ? ` · ${REASONS[found.get(i)]}` : "");
      // Scale: this sheet's size as printed, in percent of its own.
      const scaleBox = document.createElement("label");
      scaleBox.className = "lay-scale";
      const pct = document.createElement("input");
      pct.type = "number";
      pct.min = MIN_SCALE * 100;
      pct.max = MAX_SCALE * 100;
      pct.step = 1;
      pct.value = Math.round(scaleOf(it) * 100);
      pct.setAttribute("aria-label", `Scale of ${s.name}, percent`);
      pct.addEventListener("change", () => {
        if (!scaleSheet(i, Number(pct.value))) pct.value = Math.round(scaleOf(it) * 100);
      });
      scaleBox.append(pct, "%");
      // Rotate: how far clockwise the sheet is turned on the page.
      const turn = document.createElement("select");
      turn.className = "lay-rotate";
      turn.setAttribute("aria-label", `Rotate ${s.name}`);
      turn.title = "Rotate";
      for (const r of ROTATIONS) turn.add(new Option(`↻ ${r}°`, r));
      turn.value = it.rotation;
      turn.addEventListener("change", () => rotateSheet(i, Number(turn.value)));
      const remove = document.createElement("button");
      remove.type = "button";
      remove.className = "btn sec";
      remove.textContent = "Remove";
      remove.setAttribute("aria-label", `Remove ${s.name} from the page`);
      remove.addEventListener("click", () => removeSheet(i));
      const text = document.createElement("div");
      text.className = "lay-text";
      text.append(name, info);
      // Enlarged pictures print, only softer, so this isn't a problem.
      const big = enlargedOn(it);
      if (big.length) {
        const most = Math.max(...big.map((r) => r.k));
        const note = document.createElement("span");
        note.className = "hint lay-enlarged" + (most > 2 ? " blurry" : "");
        const pct = Math.round(most * 100) + "%", look = most > 2 ? "will look blurry." : "may look soft.";
        note.textContent = big.length === 1
          ? `1 picture enlarged to ${pct} of its original: it ${look}`
          : `${big.length} pictures enlarged past their originals, up to ${pct}: they ${look}`;
        note.title = big.map((r) => `${r.title}: ${Math.round(r.k * 100)}%`).join("\n");
        text.append(note);
      }
      const tools = document.createElement("div");
      tools.className = "lay-tools";
      tools.append(turn, scaleBox, remove);
      li.append(text, tools);
      list.appendChild(li);
    });
  }

  const REASONS = { off: "past the marks", corner: "a cut line in a mark's corner", overlap: "too close to another sheet" };

  function showSummary() {
    if (!items.length) {
      status("Add a sheet to the page.", true);
      return;
    }
    const failed = items.map((it) => prepared.get(it.sheet)).find((p) => p && p.state === "failed");
    if (failed) {
      status(failed.message, true);
      return;
    }
    if (!allPrepared()) {
      status("Preparing the sheets…");
      return;
    }
    const found = problems();
    if (found.size) {
      const counts = {};
      for (const why of found.values()) counts[why] = (counts[why] || 0) + 1;
      status("Move the sheets in red: " + Object.entries(counts).map(([why, n]) => `${n} ${REASONS[why]}`).join(" · "), true);
      return;
    }
    const stickers = items.reduce((n, it) => n + prepared.get(it.sheet).stickers, 0);
    const lines = items.reduce((n, it) => n + prepared.get(it.sheet).paths.length, 0);
    const big = items.reduce((n, it) => n + enlargedOn(it).length, 0);
    status(`${items.length} ${items.length === 1 ? "sheet" : "sheets"} · ${stickers} ${stickers === 1 ? "sticker" : "stickers"} · ${lines} cut lines` +
      (big ? ` · ${big} enlarged past ${big === 1 ? "its" : "their"} original` : ""));
  }

  // changed redraws everything, remembers the layout, and means the page
  // has to be printed again.
  function changed() {
    done("print", false);
    redraw();
    remember();
  }

  function redraw() {
    showScale();
    drawPreview();
    drawList();
    showSummary();
    buttons();
  }

  function select(i) {
    selected = i;
    redraw();
  }

  function rotateSheet(i, rotation) {
    const it = items[i];
    const before = size(it);
    it.rotation = rotation;
    // Rotate about its center, then keep it on the page if that's possible.
    const after = size(it);
    it.x = round(it.x + (before.w - after.w) / 2);
    it.y = round(it.y + (before.h - after.h) / 2);
    const { mw, mh } = page();
    it.x = Math.max(0, Math.min(it.x, mw - after.w));
    it.y = Math.max(0, Math.min(it.y, mh - after.h));
    selected = i;
    changed();
  }

  function removeSheet(i) {
    items.splice(i, 1);
    selected = -1;
    changed();
  }

  // addSheet prepares a sheet and puts it on the page in the first free
  // spot. With none free, the whole page is arranged again, which may turn
  // the others to make room; if there still isn't any, it shows in red.
  async function addSheet(id) {
    const it = { sheet: id, x: 0, y: 0, rotation: 0, scale: 1 };
    items.push(it);
    selected = items.length - 1;
    redraw();
    await prepareSheet(id);
    const spot = spotFor(it, items.filter((o) => o !== it));
    if (spot) {
      Object.assign(it, spot);
      changed();
    } else {
      arrange();
    }
  }

  function setUpAdding() {
    const pick = $("lay-sheet");
    pick.add(new Option(`${data.sheet.name} (this sheet)`, data.sheet.id));
    for (const s of data.sheets) if (s.id !== data.sheet.id) pick.add(new Option(s.name, s.id));
    $("lay-add").addEventListener("click", () => addSheet(Number(pick.value)));
    $("lay-arrange").addEventListener("click", arrange);
    $("lay-fit").addEventListener("click", fitScale);
  }

  // ---- Moving sheets ----

  function pagePoint(e) {
    const svg = $("cut-preview");
    const pt = new DOMPoint(e.clientX, e.clientY).matrixTransform(svg.getScreenCTM().inverse());
    return [pt.x - INSET, pt.y - INSET];
  }

  function setUpDragging() {
    const svg = $("cut-preview");
    let drag = null;
    svg.addEventListener("pointerdown", (e) => {
      const g = e.target.closest(".lay-sheet");
      if (!g || cutting) return;
      const i = Number(g.dataset.i), it = items[i];
      const [x, y] = pagePoint(e);
      drag = { i, dx: x - it.x, dy: y - it.y, g, moved: false };
      selected = i;
      svg.setPointerCapture(e.pointerId);
      e.preventDefault();
    });
    svg.addEventListener("pointermove", (e) => {
      if (!drag) return;
      const it = items[drag.i], [x, y] = pagePoint(e);
      it.x = round(x - drag.dx);
      it.y = round(y - drag.dy);
      drag.moved = true;
      drag.g.setAttribute("transform", sheetTransform(it));
    });
    const end = () => {
      if (!drag) return;
      const moved = drag.moved;
      drag = null;
      if (moved) changed(); else redraw();
    };
    svg.addEventListener("pointerup", end);
    svg.addEventListener("pointercancel", end);
    // Arrow keys move the selected sheet 1 mm, or 10 mm with Shift.
    document.addEventListener("keydown", (e) => {
      const step = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[e.key];
      if (!step || selected < 0 || cutting || e.target.closest("input, select, textarea")) return;
      const n = e.shiftKey ? 10 : 1;
      items[selected].x += step[0] * n;
      items[selected].y += step[1] * n;
      e.preventDefault();
      changed();
    });
  }

  // ---- Printing ----

  async function print() {
    const holder = $("print-sheet");
    const svg = document.createElementNS(NS, "svg");
    const p = page();
    svg.setAttribute("viewBox", `0 0 ${p.w} ${p.h}`);
    drawPage(svg, false);
    const printed = await S.printPage(holder, svg, `print-sheet ${$("cut-paper").value}${landscape() ? " landscape" : ""}`, data.sheet.name);
    if (printed.pdf) status("The page opened in Preview. Print it from there at 100% (Actual Size).");
    done("print", true);
  }

  // ---- Getting each sheet ----

  const wait = (ms) => new Promise((r) => setTimeout(r, ms));
  const json = async (url, opts) => {
    const res = await fetch(url, { headers: { Accept: "application/json" }, ...opts });
    const body = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(body.error || "the server said no");
    return body;
  };

  // prepareSheet asks for an export of a sheet, so it is cut as saved, and
  // loads its picture and cut lines. Each sheet is prepared once. The
  // server hands back the person's last export when the sheet hasn't
  // changed since, such as the one the builder just made.
  function prepareSheet(id) {
    if (prepared.has(id)) return prepared.get(id).done;
    const entry = { state: "loading" };
    prepared.set(id, entry);
    entry.done = (async () => {
      try {
        const s = sheets.get(id);
        const started = await json(s.exports, { method: "POST" });
        for (let i = 0; i < 120; i++) {
          await wait(700);
          const e = await json(started.url);
          if (e.status === "failed") throw new Error(e.message);
          if (e.status !== "ready") continue;
          const file = await json(e.cut);
          // Load the picture fully, so printing never catches it half there.
          const blob = await (await fetch(e.png)).blob();
          const picture = URL.createObjectURL(blob);
          await new Promise((loaded, failed) => {
            const probe = new Image();
            probe.onload = loaded;
            probe.onerror = () => failed(new Error("the sheet's picture couldn't be loaded"));
            probe.src = picture;
          });
          Object.assign(entry, { state: "ready", picture, paths: file.paths, stickers: e.stickers, raster: file.raster || [] });
          return;
        }
        throw new Error("it's taking too long to prepare. Reload the page to try again.");
      } catch (e) {
        Object.assign(entry, { state: "failed", message: `${sheets.get(id).name}: ${e.message}` });
        log(`preparing sheet ${id} failed: ${e.message}`);
      } finally {
        redraw();
      }
    })();
    return entry.done;
  }

  // ---- The cutter ----

  function showCutter() {
    $("cut-device").classList.toggle("on", !!cutter);
    $("cut-device-name").textContent = cutter ? cutter.name + (cutter.tested ? "" : " (untested model)") : "No cutter connected";
    done("connect", !!cutter);
    if (!cutter) $("cut-tool").textContent = "";
  }

  async function connect() {
    const c = await S.connect(log);
    if (!c.known) throw new Error(`${c.name} isn't supported yet. This works with Cameo 4, Cameo 5 and Portrait 3 or 4 machines.`);
    await c.hello();
    const held = await c.tools();
    cutter = c;
    showCutter();
    $("cut-tool").textContent = held ? S.toolName(held[0]) : "";
    showSummary();
  }

  async function cut() {
    const held = await cutter.tools();
    if (held && (held[0] === 0 || held[0] === 255)) {
      throw new Error("the cutter doesn't see a blade in the left holder. Push it all the way down and close the lock.");
    }
    const passes = Math.max(1, Math.min(3, Math.round(Number($("cut-passes").value) || 1)));
    // Every sheet's cut lines in page order, measured from the square
    // mark; each is cut passes times before moving to the next.
    const lines = items.flatMap((it) => prepared.get(it.sheet).paths.map((path) => path.map((pt) => place(it, pt))));
    const job = lines.flatMap((p) => Array(passes).fill(p));
    cutting = true;
    selected = -1;
    redraw();
    markSent(0);
    $("cut-progress").hidden = false;
    $("cut-bar").style.width = "0";
    status("Finding the registration marks…");
    const sent = await cutter.cut({
      mat: $("cut-mat").value,
      force: $("cut-force").value, speed: $("cut-speed").value, depth: $("cut-depth").value,
      marks: marks(),
      paths: job,
      nudge: { x: Number($("cut-nudge-x").value) || 0, y: Number($("cut-nudge-y").value) || 0 },
      onProgress: (n) => {
        const finished = Math.floor(n / passes);
        status(`Cutting ${Math.min(finished + 1, lines.length)} of ${lines.length}…`);
        markSent(finished);
        $("cut-bar").style.width = `${(100 * n) / job.length}%`;
      },
    });
    $("cut-progress").hidden = true;
    status(sent < job.length ? `Stopped after ${Math.floor(sent / passes)} of ${lines.length}.` : "Done. Unload the mat.");
  }

  // ---- Remembering ----

  // The settings are remembered in this browser for every sheet; the
  // layout for this sheet's page only.
  const layoutKey = "print-layout-" + data.sheet.id;

  function load(key) {
    try { return JSON.parse(localStorage.getItem(key) || "null"); } catch (e) { return null; }
  }

  function store(key, value) {
    try { localStorage.setItem(key, JSON.stringify(value)); } catch (e) { /* not remembered */ }
  }

  function saveSettings() {
    const s = {};
    for (const id of FIELDS) s[id] = $("cut-" + id).value;
    store("silhouette-cut", s);
  }

  function remember() {
    store(layoutKey, items.map(({ sheet, x, y, rotation, scale }) => ({ sheet, x, y, rotation, scale: scale || 1 })));
  }

  // remembered returns the layout last used for this page, keeping only
  // sheets that can still go on it.
  function remembered() {
    const saved = load(layoutKey);
    if (!Array.isArray(saved)) return null;
    const ok = saved.filter((it) => sheets.has(it.sheet) && Number.isFinite(it.x) && Number.isFinite(it.y)).slice(0, MAX_SHEETS);
    // Layouts saved before rotation had "turned": a quarter turn.
    const rotation = (it) => (ROTATIONS.includes(it.rotation) ? it.rotation : it.turned ? 90 : 0);
    const scaled = (it) => (it.scale >= MIN_SCALE && it.scale <= MAX_SCALE ? it.scale : 1);
    return ok.length ? ok.map((it) => ({ sheet: it.sheet, x: it.x, y: it.y, rotation: rotation(it), scale: scaled(it) })) : null;
  }

  // showPresetNote says whether the numbers have been tried on this
  // person's paper: a saved material came from their test sheet, a
  // starting guess hasn't, and hand-changed numbers are neither.
  function showPresetNote() {
    const m = PRESETS.find((x) => x.key === $("cut-material").value);
    const same = !!m && ["force", "speed", "depth", "passes"].every((id) => Number($("cut-" + id).value) === m[id]);
    const tested = same && m.key.startsWith("saved-");
    $("cut-tested").hidden = !tested;
    $("cut-untested").hidden = !same || tested;
    $("cut-changed").hidden = same;
  }

  // People with no saved materials are offered a test sheet until they
  // hide the offer.
  function setUpTestNudge() {
    if (SAVED.length || load("test-nudge-hidden")) return;
    $("test-nudge").hidden = false;
    $("test-nudge-hide").addEventListener("click", () => {
      $("test-nudge").hidden = true;
      store("test-nudge-hidden", true);
    });
  }

  function setUpSettings() {
    const s = load("silhouette-cut") || {};
    // Letter first, the paper most people here have.
    for (const key of ["letter", "a4"]) if (data.papers[key]) $("cut-paper").add(new Option(data.papers[key].label, key));
    for (const m of S.MATS) $("cut-mat").add(new Option(m.label, m.code));
    const group = (label, list) => {
      if (!list.length) return;
      const g = document.createElement("optgroup");
      g.label = label;
      for (const m of list) g.appendChild(new Option(m.label, m.key));
      $("cut-material").appendChild(g);
    };
    group("Your materials", SAVED);
    group("Starting guesses", GUESSES);
    const usePreset = () => {
      const m = PRESETS.find((x) => x.key === $("cut-material").value) || GUESSES[0];
      for (const id of ["force", "speed", "depth", "passes"]) $("cut-" + id).value = m[id];
      showPresetNote();
    };
    if (s.paper in data.papers) $("cut-paper").value = s.paper;
    if (s.orientation === "landscape") $("cut-orientation").value = "landscape";
    if (S.MATS.some((m) => m.code === s.mat)) $("cut-mat").value = s.mat;
    // Without a remembered choice, start on a kiss cut: the person's own if
    // they have one.
    const kiss = (data.settings || []).find((x) => x.cut === "kiss");
    $("cut-material").value = PRESETS.some((m) => m.key === s.material) ? s.material : kiss ? "saved-" + kiss.id : "kiss";
    usePreset();
    // Hand-tuned numbers are remembered, except over a saved material,
    // whose numbers on the account may have changed since.
    if (!$("cut-material").value.startsWith("saved-")) {
      for (const id of ["force", "speed", "depth", "passes"]) if (s[id]) $("cut-" + id).value = s[id];
    }
    $("cut-nudge-x").value = s["nudge-x"] || 0;
    $("cut-nudge-y").value = s["nudge-y"] || 0;
    showPresetNote();
    $("cut-material").addEventListener("change", usePreset);
    for (const id of ["force", "speed", "depth", "passes"]) $("cut-" + id).addEventListener("input", showPresetNote);
    for (const id of FIELDS) $("cut-" + id).addEventListener("change", saveSettings);
    // A different page keeps the sheets where they are; any that no longer
    // fit turn red, and Arrange automatically finds them room.
    for (const id of ["cut-paper", "cut-orientation"]) $(id).addEventListener("change", changed);
    $("cut-mat").addEventListener("change", drawPreview);
    $("cut-view-mat").addEventListener("change", drawPreview);
  }

  // ---- Wiring ----

  setUpSettings();
  setUpTestNudge();
  setUpAdding();
  setUpDragging();
  $("cut-print").addEventListener("click", () => run(print));
  $("cut-connect").addEventListener("click", () => run(connect));
  $("cut-start").addEventListener("click", () => run(cut));
  $("cut-stop").addEventListener("click", () => {
    if (cutter) cutter.stop();
    status("Stopping once the cutter finishes what it has…");
  });
  $("cut-copy").addEventListener("click", async () => {
    try { await navigator.clipboard.writeText($("cut-log").textContent); } catch (e) { /* select it by hand */ }
  });
  if (S.supported()) {
    S.onDisconnect((device) => {
      if (!cutter || device !== cutter.device) return;
      cutter = null;
      showCutter();
      status("The cutter was unplugged or switched off.", true);
      buttons();
    });
  } else {
    $("cut-unsupported").hidden = false;
  }

  // Start from the layout last used here, or this sheet alone, placed once
  // it is prepared.
  const before = remembered();
  items = before || [{ sheet: data.sheet.id, x: 0, y: 0, rotation: 0, scale: 1 }];
  redraw();
  Promise.all([...new Set(items.map((it) => it.sheet))].map(prepareSheet)).then(() => {
    if (!before) arrange();
    else redraw();
  });
})();
