// Sheet builder. Plain JavaScript (SPEC 3).
//
// The browser owns where stickers are: dragging, resizing and rotating
// happen here instantly and are saved in the background. The server only
// places stickers that have no position yet (just added) and, on request,
// re-packs the whole sheet ("Arrange automatically").
(() => {
  "use strict";

  const dataEl = document.getElementById("builder-data");
  if (!dataEl) return;
  const data = JSON.parse(dataEl.textContent);
  const sheet = data.sheet;
  const readOnly = data.readonly;
  const SVG = "http://www.w3.org/2000/svg";
  const GAP_MM = 2; // the same gap the server keeps between cut lines
  const $ = (id) => document.getElementById(id);

  let selected = -1;
  let showCuts = true;
  // Design items the server says the owner can no longer use.
  let missing = new Set();
  data.placements.forEach((p, i) => { if (p.missing) missing.add(i); });
  const cutLines = {}; // design id -> array of stored lines, or "loading"
  // Stickers just added, waiting for the server to give them a spot.
  let pending = new WeakSet();

  // Text stickers are pills: text 100 units high with this padding. The
  // browser measures the text so the server knows the pill's proportions.
  const TEXT = { size: 100, padX: 60, padY: 35 };
  const measure = document.createElement("canvas").getContext("2d");

  // The sheet's size, which stickers must stay inside.
  const sheetArea = () => ({ w: sheet.width_mm, h: sheet.height_mm });
  const inches = (v) => (Math.round((v / 25.4) * 1000) / 1000).toString();
  // Sheet sizes keep two decimals: 171.45 × 234.95 mm.
  const mm2 = (v) => (Math.round(v * 100) / 100).toString();
  // sizeLabel names a size the way the server does: a paper size ("A6"),
  // a preset's inches ("4 × 6 in", "6 × 4 in" sideways) or millimeters.
  function sizeLabel(w, h) {
    const same = (a, b) => Math.abs(a - b) < 0.01;
    for (const p of data.sizes) {
      if ((same(w, p.w) && same(h, p.h)) || (same(w, p.h) && same(h, p.w))) return p.short || `${inches(w)} × ${inches(h)} in`;
    }
    return `${mm2(w)} × ${mm2(h)} mm`;
  }
  const designOf = (it) => data.designs[String(it.design_id)];
  const fontOf = (key) => data.fonts.find((f) => f.key === key) || data.fonts[0];
  const colorOf = (key) => data.colors.find((c) => c.key === key) || data.colors[0];
  const mm = (v) => (Math.round(v * 10) / 10).toString();
  const hasPos = (it) => typeof it.x_mm === "number" && typeof it.y_mm === "number";
  const offsetOf = (it) => (typeof it.cut_offset_mm === "number" ? it.cut_offset_mm : sheet.cut_offset_mm);
  // The outline fills the border between the artwork and the cut line, so
  // it's never wider than the offset (sheets.Item.OutlineWidth).
  // A preset cut shape has room of its own, so there the outline keeps its
  // full width.
  const outlineOf = (it) => {
    if (!(it.outline_mm > 0) || !it.outline_color) return 0;
    return it.cut_shape ? it.outline_mm : Math.min(it.outline_mm, offsetOf(it));
  };
  const DEFAULT_OUTLINE = { mm: 1, color: "#16233a" };
  const DEFAULT_WASH = "#ff5a4f";

  function textAspect(it) {
    measure.font = "bold " + TEXT.size + "px " + fontOf(it.font).css;
    const w = measure.measureText(it.text || " ").width + 2 * TEXT.padX;
    return (TEXT.size + 2 * TEXT.padY) / w;
  }

  // size returns the artwork's width and height in mm, or null for a
  // design that isn't available.
  function size(it) {
    if (it.type === "text") return { w: it.width_mm, h: it.width_mm * (it.aspect || 0.3) };
    const d = designOf(it);
    return d ? { w: it.width_mm, h: it.width_mm * d.aspect } : null;
  }

  // A PNG or JPEG prints at full quality up to its design's
  // sharp_width_mm: its pixels at the export's resolution. enlarged is how
  // many times wider than that a sticker is (above 1, its pixels are
  // stretched), or 0 for SVGs and text, which are sharp at any size.
  const ENLARGED = 1.01, BLURRY = 2; // 1.01 allows for rounded sizes
  function enlarged(it) {
    const d = it.type === "design" ? designOf(it) : null;
    return d && d.sharp_width_mm ? it.width_mm / d.sharp_width_mm : 0;
  }

  function el(name, attrs, parent) {
    const node = document.createElementNS(SVG, name);
    for (const [k, v] of Object.entries(attrs || {})) node.setAttribute(k, v);
    if (parent) parent.appendChild(node);
    return node;
  }

  function loadCutLines(id) {
    if (cutLines[id]) return;
    const d = data.designs[String(id)];
    if (!d) return;
    cutLines[id] = "loading";
    fetch(d.cutlines, { headers: { Accept: "application/json" } })
      .then((r) => (r.ok ? r.json() : null))
      .then((set) => { cutLines[id] = set ? set.lines : []; render(); })
      .catch(() => { cutLines[id] = []; });
  }

  function pillPath(w, h, off) {
    const x = -w / 2 - off, y = -h / 2 - off, W = w + 2 * off, H = h + 2 * off;
    const r = Math.min(H / 2, W / 2);
    return `M${x + r} ${y}H${x + W - r}A${r} ${r} 0 0 1 ${x + W - r} ${y + H}H${x + r}A${r} ${r} 0 0 1 ${x + r} ${y}Z`;
  }

  // cutOf returns an item's cut line as SVG path data, with the transform
  // that centers it on the artwork. Stored design lines are at the design's
  // default size, so it picks the stored offset that matches once scaled:
  // close enough to preview and to check overlaps; the export is exact.
  function cutOf(it, w, h, off = offsetOf(it)) {
    if (it.type === "text") return { d: pillPath(w, h, off), transform: "", scale: 1, shift: [0, 0] };
    const d = designOf(it);
    if (!d) return null;
    // Preset shapes are drawn from the sticker's size, exactly, with the
    // artwork's center at 0, 0.
    if (it.cut_shape) {
      return { d: window.CutShapes.path(it.cut_shape, w, h, d.art_radius, off, -w / 2, -h / 2), transform: "", scale: 1, shift: [0, 0] };
    }
    loadCutLines(it.design_id);
    const lines = cutLines[it.design_id];
    if (!Array.isArray(lines) || !lines.length) return null;
    const scale = w / d.width_mm;
    const step = data.limits.offset_step_mm;
    const want = Math.min(Math.max(Math.round(off / scale / step) * step, 0), data.limits.max_offset_mm);
    const line = lines.find((l) => Math.abs(l.offset_mm - want) < 1e-6);
    if (!line) return null;
    return { d: line.path, transform: `translate(${-w / 2} ${-h / 2}) scale(${scale})`, scale, shift: [-w / 2, -h / 2] };
  }

  // ---- Cut line outlines, for checking overlaps and edges ----

  // Points along each cut line, sampled about a millimeter apart by the
  // browser's own SVG geometry, so curves and arcs need no special code.
  const sampler = (() => {
    const s = document.createElementNS(SVG, "svg");
    s.setAttribute("aria-hidden", "true");
    s.style.position = "absolute";
    s.style.width = "0";
    s.style.height = "0";
    s.style.overflow = "hidden";
    document.body.appendChild(s);
    return el("path", {}, s);
  })();
  const outlineCache = new Map();

  // localOutline returns sampled rings of the item's cut line, centered on
  // the artwork and not yet rotated.
  function localOutline(it, w, h) {
    const cut = cutOf(it, w, h);
    if (!cut) return null;
    const key = `${cut.d}|${cut.scale}|${cut.shift}`;
    if (outlineCache.has(key)) return outlineCache.get(key);
    const rings = [];
    for (const sub of cut.d.split("M").filter(Boolean)) {
      sampler.setAttribute("d", "M" + sub);
      const len = sampler.getTotalLength();
      const n = Math.max(8, Math.ceil(len * cut.scale));
      const ring = [];
      for (let k = 0; k < n; k++) {
        const p = sampler.getPointAtLength((k / n) * len);
        ring.push([p.x * cut.scale + cut.shift[0], p.y * cut.scale + cut.shift[1]]);
      }
      rings.push(ring);
    }
    if (outlineCache.size > 500) outlineCache.clear();
    outlineCache.set(key, rings);
    return rings;
  }

  // outline returns the item's cut line on the sheet and its bounding box,
  // or null if it can't be drawn yet.
  function outline(it) {
    const s = size(it);
    if (!s || !hasPos(it)) return null;
    const local = localOutline(it, s.w, s.h);
    if (!local) return null;
    const a = (it.rotation_deg * Math.PI) / 180;
    const cos = Math.cos(a), sin = Math.sin(a);
    const box = { x0: Infinity, y0: Infinity, x1: -Infinity, y1: -Infinity };
    const rings = local.map((ring) => ring.map(([x, y]) => {
      const px = it.x_mm + x * cos - y * sin, py = it.y_mm + x * sin + y * cos;
      box.x0 = Math.min(box.x0, px); box.y0 = Math.min(box.y0, py);
      box.x1 = Math.max(box.x1, px); box.y1 = Math.max(box.y1, py);
      return [px, py];
    }));
    return { rings, box };
  }

  function inside(pt, ring) {
    let c = false;
    for (let i = 0, j = ring.length - 1; i < ring.length; j = i++) {
      const [xi, yi] = ring[i], [xj, yj] = ring[j];
      if ((yi > pt[1]) !== (yj > pt[1]) && pt[0] < ((xj - xi) * (pt[1] - yi)) / (yj - yi) + xi) c = !c;
    }
    return c;
  }

  // tooClose reports whether two cut lines are less than the gap apart, or
  // one sits inside the other.
  function tooClose(a, b) {
    if (a.box.x0 > b.box.x1 + GAP_MM || b.box.x0 > a.box.x1 + GAP_MM ||
        a.box.y0 > b.box.y1 + GAP_MM || b.box.y0 > a.box.y1 + GAP_MM) return false;
    const g2 = GAP_MM * GAP_MM * 0.8; // points are about 1 mm apart; allow for that
    for (const ra of a.rings) for (const p of ra) for (const rb of b.rings) for (const q of rb) {
      const dx = p[0] - q[0], dy = p[1] - q[1];
      if (dx * dx + dy * dy < g2) return true;
    }
    return a.rings.some((ra) => b.rings.some((rb) => inside(ra[0], rb) || inside(rb[0], ra)));
  }

  // isParked reports whether a sticker sits wholly off the sheet, on the
  // pasteboard: it's kept on the sheet's list but not printed or cut.
  function isParked(it) {
    const o = outline(it), m = sheetArea();
    return !!o && (o.box.x1 <= 0 || o.box.y1 <= 0 || o.box.x0 >= m.w || o.box.y0 >= m.h);
  }

  // problems finds stickers that are too close together or go past the
  // edge, and those parked off the sheet. Returns index -> reason.
  function problems() {
    const m = sheetArea();
    const out = new Map();
    const shapes = sheet.items.map((it, i) => (missing.has(i) ? null : outline(it)));
    shapes.forEach((s, i) => {
      if (!s) return;
      const b = s.box, slack = 0.3;
      if (b.x1 <= 0 || b.y1 <= 0 || b.x0 >= m.w || b.y0 >= m.h) {
        out.set(i, "parked"); // wholly off the sheet: kept, but not printed
        shapes[i] = null; // and not too close to anything
      } else if (b.x0 < -slack || b.y0 < -slack || b.x1 > m.w + slack || b.y1 > m.h + slack) {
        out.set(i, "outside");
      }
    });
    for (let i = 0; i < shapes.length; i++) {
      for (let j = i + 1; j < shapes.length; j++) {
        if (shapes[i] && shapes[j] && tooClose(shapes[i], shapes[j])) {
          if (!out.has(i)) out.set(i, "overlap");
          if (!out.has(j)) out.set(j, "overlap");
        }
      }
    }
    return out;
  }

  // ---- Drawing ----

  const svg = $("sheet-svg");
  const groups = new Map(); // item index -> its <g>, moved directly while dragging

  function itemTransform(it) {
    return `translate(${it.x_mm} ${it.y_mm}) rotate(${it.rotation_deg})`;
  }

  // Rulers along the top and left edges: a tick every 10 mm and a number
  // every 50.
  function drawRulers(m) {
    const g = el("g", { class: "ruler", "aria-hidden": "true" }, svg);
    for (let x = 0; x <= m.w; x += 10) {
      el("line", { x1: x, y1: x % 50 ? -2.5 : -4, x2: x, y2: -1 }, g);
      if (x % 50 === 0) el("text", { x, y: -5, "text-anchor": x ? "middle" : "start" }, g).textContent = x;
    }
    for (let y = 0; y <= m.h; y += 10) {
      el("line", { x1: y % 50 ? -2.5 : -4, y1: y, x2: -1, y2: y }, g);
      if (y % 50 === 0 && y) el("text", { x: -5, y: y + 1, "text-anchor": "end" }, g).textContent = y;
    }
  }

  // board is the part of the drawing in view, in sheet mm: for the owner,
  // the whole stage around the sheet (the pasteboard, where stickers can
  // be parked), with the sheet as large as it was without one.
  let board = { x: 0, y: 0, w: 0, h: 0 };

  function render() {
    const m = sheetArea();
    const pad = 4, rule = 9; // room around the sheet, and for the rulers
    const fw = m.w + rule + pad, fh = m.h + rule + pad; // the sheet and its rulers
    const holder = $("stage-sheet");
    if (readOnly || !holder) {
      board = { x: -rule, y: -rule, w: fw, h: fh };
      if (holder) holder.style.setProperty("--sheet-ratio", fw / fh);
    } else {
      // The sheet fits the stage with room to spare, at most 640 px wide;
      // the rest of the stage is pasteboard at the same scale.
      const W = Math.max(holder.clientWidth, 1), H = Math.max(holder.clientHeight, 1);
      const k = Math.min(Math.min(640, W - 24) / fw, (H - 24) / fh); // px per mm
      const bw = W / k, bh = H / k;
      board = { x: -rule - (bw - fw) / 2, y: -rule - (bh - fh) / 2, w: bw, h: bh };
    }
    svg.setAttribute("viewBox", `${board.x} ${board.y} ${board.w} ${board.h}`);
    svg.replaceChildren();
    drawRulers(m);
    const defs = el("defs", {}, svg);
    const washes = new Set();
    groups.clear();
    el("rect", { x: 0, y: 0, width: m.w, height: m.h, class: "sheet-area" }, svg);

    sheet.items.forEach((it, i) => {
      const s = size(it);
      if (!s || !hasPos(it) || missing.has(i)) return;
      // Visitors see the sheet as it prints, without what's parked.
      if (readOnly && isParked(it)) return;
      const g = el("g", { transform: itemTransform(it), class: "sheet-item", "data-index": i }, svg);
      groups.set(i, g);
      const { w, h } = s;
      drawOutline(it, w, h, g);
      if (it.type === "text") {
        const col = colorOf(it.color);
        el("path", { d: pillPath(w, h, 0), fill: col.fill }, g);
        const fs = h / ((TEXT.size + 2 * TEXT.padY) / TEXT.size);
        const t = el("text", {
          x: 0, y: fs * 0.35, "text-anchor": "middle", "font-size": fs, "font-weight": "bold",
          "font-family": fontOf(it.font).css, fill: col.ink,
          textLength: Math.max(w - 2 * TEXT.padX * (fs / TEXT.size), 1), lengthAdjust: "spacingAndGlyphs",
        }, g);
        t.textContent = it.text;
      } else {
        const d = designOf(it);
        if (d) {
          const image = el("image", { href: d.thumb, x: -w / 2, y: -h / 2, width: w, height: h, preserveAspectRatio: "none" }, g);
          if (it.wash_color) {
            if (!washes.has(it.wash_color)) {
              washes.add(it.wash_color);
              washFilter(it.wash_color, defs);
            }
            image.setAttribute("filter", `url(#wash-${it.wash_color.slice(1)})`);
          }
        } else {
          el("rect", { x: -w / 2, y: -h / 2, width: w, height: h, class: "item-hidden" }, g);
        }
      }
      const cut = cutOf(it, w, h);
      if (cut && showCuts) el("path", { d: cut.d, transform: cut.transform, class: "sheet-cut" }, g);
      el("rect", { x: -w / 2 - 1, y: -h / 2 - 1, width: w + 2, height: h + 2, class: "sheet-selection" }, g);
      if (!readOnly && enlarged(it) > ENLARGED) drawEnlargedFlag(it, w, h, g);
    });

    markProblems();
    if (!readOnly) {
      renderTray();
      renderPanel();
    }
  }

  // washFilter defines the color wash for one color: black becomes the
  // color, white stays white, and the rest is tinted by its brightness.
  // The export does the same with ImageMagick (processing.Wash), using the
  // same brightness weights.
  function washFilter(hex, defs) {
    const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255);
    const row = (c) => `${(1 - c) * 0.2126} ${(1 - c) * 0.7152} ${(1 - c) * 0.0722} 0 ${c}`;
    const f = el("filter", { id: "wash-" + hex.slice(1), "color-interpolation-filters": "sRGB", x: 0, y: 0, width: 1, height: 1 }, defs);
    el("feColorMatrix", { type: "matrix", values: `${row(r)} ${row(g)} ${row(b)} 0 0 0 1 0` }, f);
  }

  // drawOutline draws what sits under the artwork: the background color,
  // and the outline as a band between the cut line and its inner edge.
  function drawOutline(it, w, h, g) {
    const width = outlineOf(it);
    const bg = it.background_color;
    if (!width && !bg) return;
    const off = offsetOf(it);
    const outer = cutOf(it, w, h, off);
    if (!outer) return;
    // The sticker's backing: the background color out to the cut line,
    // or, with an outline, the outline color with the background inside it.
    el("path", { d: outer.d, transform: outer.transform, fill: width ? it.outline_color : bg }, g);
    // Following the artwork, the outline can't go inside it. A preset
    // shape can shrink into its canvas.
    if (!width || (off - width <= 0 && !it.cut_shape)) return;
    const inner = cutOf(it, w, h, off - width);
    if (inner && inner.d) el("path", { d: inner.d, transform: inner.transform, fill: bg || "#fff" }, g);
  }

  // drawEnlargedFlag puts a small "!" on the top-right corner of a sticker
  // enlarged past its pixels, upright whichever way the sticker turns.
  function drawEnlargedFlag(it, w, h, g) {
    const k = enlarged(it);
    const f = el("g", { class: "enlarged-flag" + (k > BLURRY ? " blurry" : ""), transform: `translate(${w / 2} ${-h / 2}) rotate(${-it.rotation_deg})` }, g);
    el("title", {}, f).textContent = `Enlarged to ${Math.round(k * 100)}% of its original`;
    el("circle", { r: 2.6 }, f);
    el("text", { y: 1.2, "text-anchor": "middle", "font-size": 3.6 }, f).textContent = "!";
  }

  // markProblems outlines problem stickers and updates the status line. It
  // is cheap enough to run on every drag movement.
  function markProblems() {
    const found = problems();
    for (const [i, g] of groups) {
      g.classList.toggle("selected", i === selected);
      g.classList.toggle("problem", found.has(i) && found.get(i) !== "parked");
      g.classList.toggle("parked", found.get(i) === "parked");
    }
    renderStatus(found);
    showPlaceButtons();
  }

  function renderStatus(found) {
    const s = $("fit-status");
    if (!s) return;
    const m = sheetArea();
    const plural = (n, one, many) => (n === 1 ? one : many);
    const count = (why) => [...found.values()].filter((r) => r === why).length;
    const offSheet = sheet.items.filter((it, i) => !missing.has(i) && !hasPos(it) && !pending.has(it)).length;
    const overlap = count("overlap"), outside = count("outside"), parked = count("parked");
    const msgs = [];
    // Kept short so the whole warning fits on one line above the sheet.
    if (overlap) msgs.push(`${overlap} too close ${plural(overlap, "to another", "together")}`);
    if (outside) msgs.push(`${outside} past the edge`);
    if (offSheet) msgs.push(`${offSheet} too big for the sheet`);
    s.classList.toggle("bad", msgs.length > 0);
    // Parked stickers aren't a problem, just worth saying.
    // Nor are stickers enlarged past their pixels: they print, but softer.
    const big = readOnly ? 0 : sheet.items.filter((it, i) => hasPos(it) && !missing.has(i) && found.get(i) !== "parked" && enlarged(it) > ENLARGED).length;
    const aside = (parked && !readOnly ? ` · ${parked} parked off the sheet` : "") +
      (big ? ` · ${big} enlarged past ${plural(big, "its", "their")} original` : "");
    if (!sheet.items.length) {
      s.textContent = readOnly ? "This sheet is empty." : "Add a sticker to get started.";
    } else if (msgs.length) {
      s.textContent = (readOnly ? "Stickers with problems: " : "Fix the ones in red: ") + msgs.join(" · ") + aside;
    } else {
      const n = sheet.items.length - missing.size - parked;
      s.textContent = `${n} ${plural(n, "sticker", "stickers")} · ${sizeLabel(m.w, m.h)} sheet` + aside;
    }
    s.title = s.textContent; // the full text, if it is ever cut short
  }

  function renderTray() {
    const tray = $("tray"), list = $("tray-items");
    list.replaceChildren();
    sheet.items.forEach((it, i) => {
      if ((hasPos(it) || pending.has(it)) && !missing.has(i)) return;
      const b = document.createElement("button");
      b.type = "button";
      b.className = "tray-item" + (i === selected ? " selected" : "");
      const name = it.type === "text" ? `“${it.text}”` : (designOf(it) ? designOf(it).title : "Design");
      b.textContent = missing.has(i) ? `${name}: no longer available` : `${name}: too big for the sheet, so make it smaller`;
      b.addEventListener("click", () => select(i));
      list.appendChild(b);
    });
    tray.hidden = !list.children.length;
  }

  // ---- Selected item panel ----

  function renderPanel() {
    const it = sheet.items[selected];
    $("no-selection").hidden = !!it;
    $("item-panel").hidden = !it;
    // The heading names the sticker; its size shows beside the Size slider.
    const d = it && it.type === "design" ? designOf(it) : null;
    $("item-name").textContent = !it ? "" : it.type === "text" ? "Text" : d ? d.title : "";
    if (!it) return;
    const isText = it.type === "text";
    $("text-field").hidden = !isText;
    $("font-field").hidden = !isText;
    $("color-field").hidden = !isText;
    if (isText && document.activeElement !== $("item-text")) $("item-text").value = it.text;
    if (isText) $("item-font").value = it.font;
    document.querySelectorAll("#item-colors button").forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.color === it.color)));
    const m = sheetArea();
    $("item-size").max = Math.ceil(Math.max(m.w, m.h));
    $("item-size").value = it.width_mm;
    // The slider sets the width; the height follows, so both are shown.
    const dims = size(it);
    $("item-size-value").textContent = dims ? `${mm(dims.w)} × ${mm(dims.h)} mm` : `${mm(it.width_mm)} mm wide`;
    renderResolution(it);
    $("item-rotation").value = it.rotation_deg;
    $("item-rotation-value").textContent = Math.round(it.rotation_deg) + "°";
    const own = typeof it.cut_offset_mm === "number";
    $("item-offset-own").checked = own;
    $("item-offset").disabled = !own;
    $("item-offset").value = offsetOf(it);
    $("item-offset-value").textContent = Number(offsetOf(it)).toFixed(1) + " mm";
    $("shape-field").hidden = isText;
    $("item-shape").value = it.cut_shape || "";
    renderOutlinePanel(it);
    renderWashPanel(it, isText);
    renderBackgroundPanel(it);
  }

  // renderResolution compares a PNG or JPEG sticker's size on the sheet
  // with the largest it prints at full quality.
  function renderResolution(it) {
    const p = $("item-resolution"), d = it.type === "design" ? designOf(it) : null;
    p.hidden = !d || !d.sharp_width_mm;
    if (p.hidden) return;
    const k = enlarged(it), pct = Math.round(k * 100);
    const orig = `${mm(d.sharp_width_mm)} × ${mm(d.sharp_width_mm * d.aspect)} mm (${d.width_px} × ${d.height_px} px)`;
    p.classList.toggle("warn", k > ENLARGED && k <= BLURRY);
    p.classList.toggle("bad", k > BLURRY);
    if (k <= ENLARGED) {
      p.textContent = `Original: full quality up to ${orig}. This is ${pct}% of that.`;
    } else {
      p.textContent = `Enlarged to ${pct}% of its original, ${orig}: it prints at ${Math.round(data.limits.print_dpi / k)} ppi and ` +
        (k > BLURRY ? "will look blurry. Make it smaller or upload a larger file." : "may look soft.");
    }
  }

  function renderBackgroundPanel(it) {
    const on = !!it.background_color;
    $("item-bg-on").checked = on;
    $("bg-fields").hidden = !on;
    if (!on) return;
    const buttons = [...document.querySelectorAll("#bg-colors button")];
    buttons.forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.hex === it.background_color)));
    $("bg-custom").setAttribute("aria-pressed", String(!buttons.some((b) => b.dataset.hex === it.background_color)));
    if (document.activeElement !== $("bg-custom")) $("bg-custom").value = it.background_color;
    $("bg-hint").textContent = offsetOf(it) === 0
      ? "Fills behind the artwork. At a 0 mm cut line offset there's no border, so it only shows through gaps in the artwork."
      : "Fills the sticker behind the artwork, out to the cut line, instead of white.";
  }

  function renderWashPanel(it, isText) {
    $("wash-field").hidden = isText;
    const on = !!it.wash_color;
    $("item-wash-on").checked = on;
    $("wash-fields").hidden = !on;
    if (!on) return;
    const buttons = [...document.querySelectorAll("#wash-colors button")];
    buttons.forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.hex === it.wash_color)));
    $("wash-custom").setAttribute("aria-pressed", String(!buttons.some((b) => b.dataset.hex === it.wash_color)));
    if (document.activeElement !== $("wash-custom")) $("wash-custom").value = it.wash_color;
  }

  function renderOutlinePanel(it) {
    const on = it.outline_mm > 0 && !!it.outline_color;
    $("item-outline-on").checked = on;
    $("outline-fields").hidden = !on;
    if (!on) return;
    document.querySelectorAll("#outline-colors button").forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.hex === it.outline_color)));
    const custom = ![...document.querySelectorAll("#outline-colors button")].some((b) => b.dataset.hex === it.outline_color);
    $("outline-custom").setAttribute("aria-pressed", String(custom));
    if (document.activeElement !== $("outline-custom")) $("outline-custom").value = it.outline_color;
    $("outline-width").value = it.outline_mm;
    $("outline-width-value").textContent = Number(it.outline_mm).toFixed(1) + " mm";
    const off = offsetOf(it), drawn = outlineOf(it);
    if (it.cut_shape) {
      $("outline-hint").textContent = "The outline runs inward from the cut shape. Your cutter's app extends it slightly past the cut when printing.";
    } else if (off === 0) {
      $("outline-hint").textContent = "There's no border to color at a 0 mm cut line offset. Raise the offset to show the outline.";
    } else if (drawn < it.outline_mm) {
      $("outline-hint").textContent = `Drawn ${drawn.toFixed(1)} mm wide, the same as the cut line offset. It fills the whole border.`;
    } else {
      $("outline-hint").textContent = "The outline runs inward from the cut line. Your cutter's app extends it slightly past the cut when printing.";
    }
  }

  function select(i) {
    selected = i;
    render();
  }

  // placeSelected moves the selected sticker so its cut line touches an
  // edge of the sheet, or sits in its middle, across or down.
  function placeSelected(where) {
    const it = sheet.items[selected], o = it && outline(it);
    if (!o) return;
    const m = sheetArea(), b = o.box;
    const dx = { left: -b.x0, center: m.w / 2 - (b.x0 + b.x1) / 2, right: m.w - b.x1 }[where];
    const dy = { top: -b.y0, middle: m.h / 2 - (b.y0 + b.y1) / 2, bottom: m.h - b.y1 }[where];
    // Round inward, so the cut line never ends up a hair past the edge.
    if (dx !== undefined) it.x_mm = where === "left" ? Math.ceil((it.x_mm + dx) * 10) / 10 : where === "right" ? Math.floor((it.x_mm + dx) * 10) / 10 : Math.round((it.x_mm + dx) * 10) / 10;
    if (dy !== undefined) it.y_mm = where === "top" ? Math.ceil((it.y_mm + dy) * 10) / 10 : where === "bottom" ? Math.floor((it.y_mm + dy) * 10) / 10 : Math.round((it.y_mm + dy) * 10) / 10;
    changed();
  }

  // arrangeAll packs every sticker again, each row lined up as align says,
  // first resizing them all to fill the sheet if fill is set. The server
  // does it on the next save.
  function arrangeAll(align, fill) {
    arrangeNext = true;
    arrangeAlign = align;
    arrangeFill = fill;
    closeFlyout();
    clearTimeout(saveTimer);
    $("save-status").textContent = fill ? "Filling the sheet…" : "Arranging…";
    save();
  }

  function showPlaceButtons() {
    const can = !readOnly && selected >= 0 && !!sheet.items[selected] && !!outline(sheet.items[selected]);
    for (const b of document.querySelectorAll("#arrange-flyout [data-place]")) b.disabled = !can;
    const hint = document.getElementById("place-hint");
    if (hint) hint.textContent = can ? "Moves it to that edge or the middle of the sheet, its cut line just touching the edge." : "Click a sticker on the sheet first.";
  }

  // ---- Saving ----

  let saveTimer = 0;
  let saveSeq = 0;
  let changeVersion = 0;
  let arrangeNext = false;
  let arrangeAlign = "left"; // how Arrange lines each row up
  let arrangeFill = false; // whether Arrange first scales the stickers to fill the sheet
  let closeFlyout = () => false; // closes Sheet or Arrange's panel; true if one was open

  // changed is called after every edit: it notes the edit for undo, redraws
  // and saves.
  function changed() {
    record();
    touch();
  }

  // fitLayout makes the layout from before a size change (was: the old
  // size, sheet offset and stickers) fit the new sheet, centered on it,
  // smaller or bigger. Each sticker's cell (its cut
  // line plus half the gap around it) is scaled by the same amount, so the
  // layout keeps its shape. The cut line offset and the gap between
  // stickers stay the same in millimeters, so the artwork inside each cell
  // takes up the difference: that keeps every sticker inside the sheet and
  // 2 mm from its neighbors, where scaling everything alike would not.
  function fitLayout(was) {
    const m = sheetArea(), lim = data.limits, G = GAP_MM;
    const s = Math.min((m.w + G) / (was.w + G), (m.h + G) / (was.h + G));
    const ox = (m.w + G - s * (was.w + G)) / 2, oy = (m.h + G - s * (was.h + G)) / 2;
    const r1 = (v) => Math.round(v * 10) / 10;
    sheet.items = was.items.map((it) => {
      const o = outline(it);
      if (!o) return { ...it };
      const off = typeof it.cut_offset_mm === "number" ? it.cut_offset_mm : was.offset;
      const b = o.box, bw = b.x1 - b.x0, bh = b.y1 - b.y0;
      // The artwork's share of the box, scaled so the box plus the gap
      // shrinks (or grows) by s.
      const fit = (len) => (len - 2 * off > 0.5 ? (s * (len + G) - G - 2 * off) / (len - 2 * off) : s);
      const f = Math.max(0.05, Math.min(fit(bw), fit(bh)));
      const cx = (b.x0 + b.x1) / 2, cy = (b.y0 + b.y1) / 2;
      const ncx = s * (cx + G / 2) - G / 2 + ox, ncy = s * (cy + G / 2) - G / 2 + oy;
      return {
        ...it,
        width_mm: r1(Math.max(lim.min_item_mm, Math.min(lim.max_item_mm, it.width_mm * f))),
        x_mm: r1(ncx + (it.x_mm - cx) * f),
        y_mm: r1(ncy + (it.y_mm - cy) * f),
      };
    });
    selected = -1;
    changed();
  }


  function touch() {
    changeVersion++;
    render();
    $("save-status").textContent = "Saving…";
    clearTimeout(saveTimer);
    saveTimer = setTimeout(save, 300);
  }

  // ---- Undo ----

  // Undo keeps snapshots of what's on the sheet (the stickers, the cut line
  // offset and the sheet's size; not its name or who can see it),
  // for as long as the page is open. steps[at] is the sheet as it is now.
  const snapshot = () => JSON.stringify({ items: sheet.items, cut_offset_mm: sheet.cut_offset_mm, width_mm: sheet.width_mm, height_mm: sheet.height_mm });
  const steps = [snapshot()];
  const HISTORY_MAX = 100;
  let at = 0;
  let recordedAt = 0;
  let syncSheetControls = () => {}; // set once the sheet's controls exist

  // record adds the sheet as it is now to the steps. Edits that come in
  // a burst (dragging a slider, typing) count as one step. settle is for
  // changes the server made to the current step, such as giving a new
  // sticker its spot: they belong to that step, not a new one.
  function record(settle) {
    const now = snapshot();
    if (now === steps[at]) return;
    const burst = at > 0 && at === steps.length - 1 && Date.now() - recordedAt < 500;
    if (settle || burst) {
      steps[at] = now;
    } else {
      steps.length = at + 1; // a new edit drops anything that was undone
      steps.push(now);
      if (steps.length > HISTORY_MAX) steps.shift();
      at = steps.length - 1;
    }
    if (!settle) recordedAt = Date.now();
    showUndo();
  }

  function showUndo() {
    $("undo").disabled = at === 0;
    $("redo").disabled = at === steps.length - 1;
  }

  function restore(step) {
    if (step < 0 || step >= steps.length) return;
    at = step;
    recordedAt = 0;
    const was = JSON.parse(steps[at]);
    sheet.items = was.items;
    sheet.cut_offset_mm = was.cut_offset_mm;
    sheet.width_mm = was.width_mm;
    sheet.height_mm = was.height_mm;
    // The server says again which designs can't be used when this saves.
    missing = new Set();
    pending = new WeakSet();
    selected = -1;
    syncSheetControls();
    showUndo();
    touch();
  }

  const undo = () => restore(at - 1);
  const redo = () => restore(at + 1);

  async function save() {
    const seq = ++saveSeq;
    const sentVersion = changeVersion;
    const arrange = arrangeNext, fill = arrange && arrangeFill;
    arrangeNext = false;
    arrangeFill = false;
    const body = {
      name: sheet.name, visibility: sheet.visibility, width_mm: sheet.width_mm, height_mm: sheet.height_mm,
      cut_offset_mm: sheet.cut_offset_mm, items: sheet.items, arrange, align: arrangeAlign, fill,
    };
    try {
      const res = await fetch(`/sheets/${sheet.id}`, {
        method: "PUT",
        headers: { "Content-Type": "application/json", Accept: "application/json" },
        body: JSON.stringify(body),
      });
      const out = await res.json().catch(() => ({}));
      if (seq !== saveSeq) return false; // a newer save is on its way
      if (!res.ok) {
        $("save-status").textContent = "Not saved: " + (out.error || "something went wrong. Try again.");
        return false;
      }
      // Take the positions the server chose: for new stickers, or for all
      // of them after Arrange automatically. Skip it if the sheet changed
      // while the request was out, since indexes may have shifted; the next
      // save brings fresh ones.
      if (sentVersion === changeVersion) {
        pending = new WeakSet();
        missing = new Set();
        out.placements.forEach((p, i) => {
          const it = sheet.items[i];
          if (!it) return;
          if (p.missing) missing.add(i);
          if (p.placed && (arrange || !hasPos(it))) {
            it.x_mm = Math.round(p.cx * 10) / 10;
            it.y_mm = Math.round(p.cy * 10) / 10;
          }
          // Filling the sheet resized them too.
          if (fill && !p.missing && p.w > 0) it.width_mm = Math.round(p.w * 10) / 10;
        });
        // Arrange automatically is a step of its own; a new sticker's spot
        // completes the step that added it.
        record(!arrange);
        render();
      }
      $("save-status").textContent = "Saved";
      return true;
    } catch (e) {
      if (seq === saveSeq) $("save-status").textContent = "Not saved: check your connection.";
      return false;
    }
  }

  // ---- Export ----

  const wait = (ms) => new Promise((r) => setTimeout(r, ms));

  async function startExport() {
    const dialog = $("export-dialog");
    const status = $("export-status");
    const button = $("export-start");
    $("export-ready").hidden = true;
    $("export-summary").textContent = sheet.name;
    dialog.showModal();
    button.disabled = true;
    try {
      // Export what's on screen: save any pending change first. A visitor
      // downloads someone else's sheet as it is.
      if (!readOnly) {
        status.textContent = "Saving the sheet…";
        clearTimeout(saveTimer);
        if (!(await save())) {
          status.textContent = "The sheet couldn't be saved, so it can't be downloaded yet. " + $("save-status").textContent;
          return;
        }
      }
      status.textContent = "Preparing your sheet. This takes a few seconds…";
      const res = await fetch(`/sheets/${sheet.id}/exports`, { method: "POST", headers: { Accept: "application/json" } });
      const started = await res.json().catch(() => ({}));
      if (!res.ok) {
        status.textContent = started.error || "The sheet couldn't be prepared. Try again.";
        return;
      }
      for (let i = 0; i < 120; i++) {
        await wait(1500);
        const r = await fetch(started.url, { headers: { Accept: "application/json" } });
        const e = await r.json().catch(() => ({}));
        if (!r.ok) {
          status.textContent = e.error || "The sheet couldn't be prepared. Try again.";
          return;
        }
        if (e.status === "ready") return showExport(e);
        if (e.status === "failed") {
          status.textContent = e.message;
          return;
        }
      }
      status.textContent = "This is taking longer than expected. Close this and try again.";
    } catch (err) {
      status.textContent = "Couldn't reach the server. Check your connection and try again.";
    } finally {
      button.disabled = false;
    }
  }

  function showExport(e) {
    const left = sheet.items.length - e.stickers;
    $("export-status").textContent = left > 0 ? `${left} ${left === 1 ? "item was" : "items were"} left out: off the sheet, past its edge, or private.` : "";
    // The sizes to type into the cutter's app.
    const m = sheetArea();
    const fill = { width_in: `${inches(m.w)} in`, size_in: `${inches(m.w)} × ${inches(m.h)} in`, size_mm: `${mm2(m.w)} × ${mm2(m.h)} mm` };
    for (const node of document.querySelectorAll("#export-dialog [data-fill]")) node.textContent = fill[node.dataset.fill] || "";
    $("export-summary").textContent = `${sheet.name} · ${e.stickers} ${e.stickers === 1 ? "sticker" : "stickers"} · ${fill.size_in}`;
    for (const a of document.querySelectorAll("#export-dialog [data-export]")) a.href = e[a.dataset.export];
    for (const b of document.querySelectorAll("#export-dialog [data-copy]")) b.dataset.value = fill[b.dataset.copy] || "";
    showBrand(savedBrand());
    $("export-ready").hidden = false;
  }

  // The file is the same for every cutter; the brand only picks which
  // instructions show. Silhouette comes first: it can cut from this site.
  // The choice is remembered in this browser.
  function savedBrand() {
    try { return localStorage.getItem("cutter") || "silhouette"; } catch (e) { return "silhouette"; }
  }

  function pickBrand(brand) {
    try { localStorage.setItem("cutter", brand); } catch (e) { /* not remembered */ }
    showBrand(brand);
  }

  function showBrand(brand) {
    const tabs = [...document.querySelectorAll("#export-brands [role=tab]")];
    if (!tabs.some((t) => t.dataset.brand === brand)) brand = tabs[0].dataset.brand;
    for (const t of tabs) t.setAttribute("aria-selected", String(t.dataset.brand === brand));
    for (const steps of document.querySelectorAll(".export-steps")) steps.hidden = steps.dataset.brand !== brand;
  }

  function setUpExport() {
    const start = $("export-start");
    if (!start) return; // a look at a sheet that can't be printed from here
    start.addEventListener("click", startExport);
    for (const t of document.querySelectorAll("#export-brands [role=tab], #export-dialog [data-show-brand]")) {
      t.addEventListener("click", () => pickBrand(t.dataset.brand || t.dataset.showBrand));
    }
    // Copies a size to paste into the cutter's app, and says so briefly.
    for (const b of document.querySelectorAll("#export-dialog [data-copy]")) {
      b.addEventListener("click", async () => {
        try {
          await navigator.clipboard.writeText(b.dataset.value || "");
          b.textContent = "Copied";
        } catch (e) {
          // Without clipboard access, select the size to copy by hand.
          window.getSelection().selectAllChildren(b.previousElementSibling);
          b.textContent = "Couldn't copy";
        }
        setTimeout(() => { b.textContent = "Copy"; }, 1500);
      });
    }
  }

  // ---- Editing ----

  function addItem(item) {
    if (sheet.items.length >= data.limits.max_items) {
      $("save-status").textContent = `A sheet can hold up to ${data.limits.max_items} items.`;
      return false;
    }
    // The server finds it a spot. Save straight away rather than after the
    // usual pause, so it appears on the sheet as soon as possible.
    sheet.items.push(item);
    pending.add(item);
    selected = sheet.items.length - 1;
    record();
    changeVersion++;
    render();
    $("save-status").textContent = "Finding a spot…";
    clearTimeout(saveTimer);
    save();
    return true;
  }

  // duplicateSelected adds a copy of the selected sticker, with all its
  // settings, in the first free spot.
  function duplicateSelected() {
    const it = sheet.items[selected];
    if (!it || missing.has(selected)) return;
    const copy = JSON.parse(JSON.stringify(it));
    delete copy.x_mm;
    delete copy.y_mm;
    addItem(copy);
  }

  function removeSelected() {
    if (!sheet.items[selected]) return;
    const gone = selected;
    sheet.items.splice(gone, 1);
    missing = new Set([...missing].filter((i) => i !== gone).map((i) => (i > gone ? i - 1 : i)));
    selected = -1;
    changed();
  }

  // editSelected applies a change to the selected sticker. Its center stays
  // put, so resizing and rotating are instant and never move the others.
  function editSelected(fn) {
    const it = sheet.items[selected];
    if (!it) return;
    fn(it);
    changed();
  }

  // ---- Dragging ----

  let drag = null;

  function svgPoint(e) {
    const p = svg.createSVGPoint();
    p.x = e.clientX;
    p.y = e.clientY;
    return p.matrixTransform(svg.getScreenCTM().inverse());
  }

  // clampToBoard keeps the whole sticker in view, so one dragged off the
  // sheet onto the pasteboard can't end up past the stage's edge.
  function clampToBoard(it) {
    const o = outline(it);
    if (!o) return;
    const b = board, edge = 2;
    const left = it.x_mm - o.box.x0, right = o.box.x1 - it.x_mm;
    const top = it.y_mm - o.box.y0, bottom = o.box.y1 - it.y_mm;
    it.x_mm = Math.round(Math.min(Math.max(it.x_mm, b.x + edge + left), b.x + b.w - edge - right) * 10) / 10;
    it.y_mm = Math.round(Math.min(Math.max(it.y_mm, b.y + edge + top), b.y + b.h - edge - bottom) * 10) / 10;
  }

  function onPointerDown(e) {
    const g = e.target.closest(".sheet-item");
    if (!g) {
      if (selected !== -1) select(-1);
      return;
    }
    if (e.button > 0) return;
    const i = Number(g.dataset.index);
    const it = sheet.items[i];
    const p = svgPoint(e);
    drag = { i, dx: p.x - it.x_mm, dy: p.y - it.y_mm, startX: it.x_mm, startY: it.y_mm, moved: false, pointer: e.pointerId };
    svg.setPointerCapture(e.pointerId);
    if (selected !== i) {
      selected = i;
      renderPanel();
      renderTray();
      markProblems();
    }
    e.preventDefault();
  }

  function onPointerMove(e) {
    if (!drag || e.pointerId !== drag.pointer) return;
    const it = sheet.items[drag.i];
    const p = svgPoint(e);
    it.x_mm = Math.round((p.x - drag.dx) * 10) / 10;
    it.y_mm = Math.round((p.y - drag.dy) * 10) / 10;
    clampToBoard(it);
    if (Math.abs(it.x_mm - drag.startX) + Math.abs(it.y_mm - drag.startY) > 0.3) drag.moved = true;
    const g = groups.get(drag.i);
    if (g) g.setAttribute("transform", itemTransform(it));
    markProblems();
  }

  function onPointerUp(e) {
    if (!drag || e.pointerId !== drag.pointer) return;
    const moved = drag.moved;
    drag = null;
    if (svg.hasPointerCapture(e.pointerId)) svg.releasePointerCapture(e.pointerId);
    if (moved) changed();
  }

  function nudge(dx, dy) {
    const it = sheet.items[selected];
    if (!it || !hasPos(it)) return;
    it.x_mm = Math.round((it.x_mm + dx) * 10) / 10;
    it.y_mm = Math.round((it.y_mm + dy) * 10) / 10;
    clampToBoard(it);
    changed();
  }

  // ---- Wiring ----

  // The picker dialog lists stickers in tabs; clicking one adds it to the
  // sheet. It stays open so several can be added in a row. A tab's stickers
  // are either in the page (data.tabs[].designs, filtered here) or found by
  // the server: a tab with a search URL asks it, once per search, and keeps
  // the latest results in its found list.
  const tabs = new Map((data.tabs || []).map((t) => [t.key, t]));
  // It opens on the person's own stickers.
  const picker = { tab: tabs.has("mine") ? "mine" : (data.tabs && data.tabs[0] ? data.tabs[0].key : ""), query: "", added: 0, asked: null, seq: 0 };

  // findOnServer fetches the searching tab's stickers matching the search,
  // and shows them if they're still what's asked for.
  async function findOnServer(tab) {
    const q = picker.query.trim();
    if (picker.asked === q) return;
    picker.asked = q;
    const seq = ++picker.seq;
    try {
      const res = await fetch(tab.search + "?q=" + encodeURIComponent(q), { headers: { Accept: "application/json" } });
      const out = await res.json();
      if (!res.ok) throw new Error(out.error);
      if (seq !== picker.seq) return;
      for (const d of out.designs) data.designs[String(d.id)] = d;
      tab.found = out.designs.map((d) => d.id);
    } catch (e) {
      if (seq !== picker.seq) return;
      picker.asked = null; // try again next time
      $("picker-status").textContent = "Couldn't search for stickers. Check your connection and try again.";
    }
    if (picker.tab === tab.key) renderPicker();
  }

  function renderPicker() {
    document.querySelectorAll("#picker-dialog [role=tab]").forEach((t) => t.setAttribute("aria-selected", String(t.dataset.tab === picker.tab)));
    const grid = $("picker-grid");
    grid.setAttribute("aria-labeledby", "picker-tab-" + picker.tab);
    grid.replaceChildren();
    const tab = tabs.get(picker.tab) || { designs: [], empty: "" };
    const q = picker.query.trim().toLowerCase();
    const searching = !!tab.search;
    if (searching && picker.asked !== picker.query.trim()) {
      clearTimeout(picker.timer);
      picker.timer = setTimeout(() => findOnServer(tab), tab.found ? 250 : 0);
    }
    const ids = searching ? tab.found || [] : tab.designs || [];
    const all = ids.map((id) => data.designs[String(id)]).filter(Boolean);
    // The server already searched, by tag as well as title.
    for (const d of all.filter((d) => searching || !q || d.title.toLowerCase().includes(q))) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "picker-card";
      b.setAttribute("aria-label", "Add " + d.title + " to the sheet");
      const img = document.createElement("img");
      img.src = d.thumb;
      img.alt = "";
      img.loading = "lazy";
      const name = document.createElement("span");
      name.textContent = d.title;
      b.append(img, name);
      b.addEventListener("click", () => { if (pick(d)) poof(b, "Sticker added!"); });
      grid.appendChild(b);
    }
    if (!grid.children.length) {
      const p = document.createElement("p");
      p.className = "hint";
      p.textContent = searching && !tab.found ? "Loading…"
        : q && (all.length || searching) ? `No stickers match “${picker.query.trim()}”.` : tab.empty;
      grid.appendChild(p);
    }
  }

  // designItem is a new sticker for a design, starting with the cut line
  // offset its maker saved, if any.
  function designItem(d) {
    const it = { type: "design", design_id: d.id, width_mm: d.width_mm, rotation_deg: 0 };
    if (typeof d.cut_offset_mm === "number") it.cut_offset_mm = d.cut_offset_mm;
    if (d.cut_shape) it.cut_shape = d.cut_shape;
    return it;
  }

  function pick(d) {
    const status = $("picker-status");
    if (!addItem(designItem(d))) {
      status.textContent = `A sheet can hold up to ${data.limits.max_items} items.`;
      return false;
    }
    picker.added++;
    status.textContent = `Added “${d.title}”. ${picker.added} added so far.`;
    return true;
  }

  // poof shows a short-lived flag over an element, inside the element's
  // dialog so it sits above the backdrop. It's decoration: the status line
  // carries the same news for screen readers.
  function poof(over, text) {
    const host = over.closest("dialog") || document.body;
    const flag = document.createElement("span");
    flag.className = "poof";
    flag.setAttribute("aria-hidden", "true");
    flag.textContent = "✦ " + text;
    const o = over.getBoundingClientRect(), h = host.getBoundingClientRect();
    flag.style.left = o.left - h.left + host.scrollLeft + o.width / 2 + "px";
    flag.style.top = o.top - h.top + host.scrollTop + o.height / 3 + "px";
    flag.addEventListener("animationend", () => flag.remove());
    host.appendChild(flag);
  }

  function setUpPicker() {
    const dialog = $("picker-dialog");
    $("add-sticker").addEventListener("click", () => {
      picker.query = "";
      picker.added = 0;
      $("picker-search").value = "";
      $("picker-status").textContent = "Click a sticker to add it to the sheet.";
      renderPicker();
      dialog.showModal();
    });
    document.querySelectorAll("#picker-dialog [role=tab]").forEach((t) => t.addEventListener("click", () => {
      picker.tab = t.dataset.tab;
      renderPicker();
    }));
    $("picker-search").addEventListener("input", (e) => { picker.query = e.target.value; renderPicker(); });
    $("picker-done").addEventListener("click", () => dialog.close());
  }

  function setUpEditing() {
    setUpPicker();

    $("add-text").addEventListener("click", () => {
      const it = { type: "text", text: "your text", font: data.fonts[0].key, color: data.colors[0].key, width_mm: data.limits.default_text_mm, rotation_deg: 0 };
      it.aspect = textAspect(it);
      addItem(it);
    });

    svg.addEventListener("pointerdown", onPointerDown);
    svg.addEventListener("pointermove", onPointerMove);
    svg.addEventListener("pointerup", onPointerUp);
    svg.addEventListener("pointercancel", onPointerUp);

    const name = $("sheet-name");
    name.value = sheet.name;
    name.addEventListener("input", () => {
      sheet.name = name.value;
      if (name.value.trim()) changed();
    });
    // Who can see the sheet, where the page asks.
    const vis = $("sheet-visibility");
    if (vis) {
      vis.value = sheet.visibility;
      vis.addEventListener("change", () => { sheet.visibility = vis.value; changed(); });
    }

    // Size: a preset, kept the way up the sheet is now, or any size typed
    // in. Stickers that no longer fit turn red, as they do when dragged
    // past the edge.
    const size = $("sheet-size"), sw = $("sheet-w"), sh = $("sheet-h");
    for (const p of data.sizes) size.add(new Option(p.label, p.key));
    size.add(new Option("Custom", "custom"));
    const lim = data.limits;
    for (const input of [sw, sh]) { input.min = lim.min_sheet_mm; input.max = lim.max_sheet_h; input.step = 0.01; }
    const presetFor = (w, h) => data.sizes.find((p) => (Math.abs(w - p.w) < 0.01 && Math.abs(h - p.h) < 0.01) || (Math.abs(w - p.h) < 0.01 && Math.abs(h - p.w) < 0.01));
    const validSize = (w, h) => Math.min(w, h) >= lim.min_sheet_mm && Math.min(w, h) <= lim.max_sheet_w + 0.001 && Math.max(w, h) <= lim.max_sheet_h + 0.001;
    const showSize = () => {
      const p = presetFor(sheet.width_mm, sheet.height_mm);
      size.value = p ? p.key : "custom";
      sw.value = mm2(sheet.width_mm);
      sh.value = mm2(sheet.height_mm);
      // The button names the way up it turns the sheet to.
      const turn = $("sheet-turn"), square = Math.abs(sheet.width_mm - sheet.height_mm) < 0.01;
      turn.textContent = square ? "Square sheet" : sheet.width_mm > sheet.height_mm ? "Make portrait" : "Make landscape";
      turn.disabled = square;
      $("sheet-apply").hidden = true;
      $("sheet-size-hint").textContent = `Up to ${mm2(lim.max_sheet_w)} × ${mm2(lim.max_sheet_h)} mm, either way up.`;
      $("sheet-size-hint").classList.remove("bad");
    };
    // applySize sets the sheet's size, without touching the stickers.
    const applySize = (w, h) => {
      sheet.width_mm = Math.round(w * 100) / 100;
      sheet.height_mm = Math.round(h * 100) / 100;
      showSize();
      render();
      changed();
    };
    // requestSize changes the size. With stickers on the sheet it asks
    // first what should happen to them; Cancel keeps the old size.
    const dialog = $("resize-dialog");
    let pendingSize = null;
    const requestSize = (w, h) => {
      if (Math.abs(w - sheet.width_mm) < 0.005 && Math.abs(h - sheet.height_mm) < 0.005) return showSize();
      if (!sheet.items.length) return applySize(w, h);
      pendingSize = { w, h };
      $("resize-title").textContent = `Change the sheet to ${sizeLabel(w, h)}?`;
      closeFlyout();
      dialog.showModal();
    };
    for (const b of dialog.querySelectorAll("[data-resize]")) {
      b.addEventListener("click", () => {
        const what = b.dataset.resize, size = pendingSize;
        pendingSize = null;
        dialog.close();
        if (!size) return;
        const was = { w: sheet.width_mm, h: sheet.height_mm, offset: sheet.cut_offset_mm, items: JSON.parse(JSON.stringify(sheet.items)) };
        applySize(size.w, size.h);
        if (what === "fit") fitLayout(was);
        else if (what === "fill") arrangeAll("center", true);
        else if (what === "arrange") arrangeAll(arrangeAlign, false);
      });
    }
    // Closing the dialog any other way (Cancel, Escape) keeps the old size.
    dialog.addEventListener("close", () => { pendingSize = null; showSize(); });
    $("resize-cancel").addEventListener("click", () => dialog.close());
    showSize();
    size.addEventListener("change", () => {
      const p = data.sizes.find((x) => x.key === size.value);
      if (!p) return; // Custom: type the size in
      const sideways = sheet.width_mm > sheet.height_mm;
      requestSize(sideways ? p.h : p.w, sideways ? p.w : p.h);
    });
    // A typed size is used with Use this size or Enter, not on every
    // keystroke, so one new size asks once.
    const typedDiffers = () => Math.abs(Number(sw.value) - sheet.width_mm) > 0.005 || Math.abs(Number(sh.value) - sheet.height_mm) > 0.005;
    const typed = () => {
      const w = Number(sw.value), h = Number(sh.value);
      if (!validSize(w, h)) {
        $("sheet-size-hint").textContent = `Sheets can be from ${mm2(lim.min_sheet_mm)} mm a side up to ${mm2(lim.max_sheet_w)} × ${mm2(lim.max_sheet_h)} mm, either way up.`;
        $("sheet-size-hint").classList.add("bad");
        return;
      }
      requestSize(w, h);
    };
    for (const input of [sw, sh]) {
      input.addEventListener("input", () => { $("sheet-apply").hidden = !typedDiffers(); });
      input.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); typed(); } });
    }
    $("sheet-apply").addEventListener("click", typed);
    $("sheet-turn").addEventListener("click", () => requestSize(sheet.height_mm, sheet.width_mm));

    const off = $("sheet-offset");
    off.max = data.limits.max_offset_mm;
    off.step = data.limits.offset_step_mm;
    off.value = sheet.cut_offset_mm;
    const showOffset = () => { $("sheet-offset-value").textContent = Number(sheet.cut_offset_mm).toFixed(1) + " mm"; };
    showOffset();
    off.addEventListener("input", () => { sheet.cut_offset_mm = Number(off.value); showOffset(); changed(); });
    syncSheetControls = () => { showSize(); off.value = sheet.cut_offset_mm; showOffset(); };

    $("show-cuts").addEventListener("change", (e) => { showCuts = e.target.checked; render(); });
    for (const b of document.querySelectorAll("#arrange-flyout [data-align]")) {
      b.addEventListener("click", () => arrangeAll(b.dataset.align, false));
    }
    $("fill-sheet").addEventListener("click", () => arrangeAll("center", true));
    for (const b of document.querySelectorAll("#arrange-flyout [data-place]")) {
      b.addEventListener("click", () => placeSelected(b.dataset.place));
    }
    showPlaceButtons();
    setUpFlyouts();
    // The pasteboard is the stage's size, so redraw when the stage changes.
    if (window.ResizeObserver && $("stage-sheet")) {
      let last = "";
      new ResizeObserver(() => {
        const h = $("stage-sheet"), now = `${h.clientWidth}x${h.clientHeight}`;
        if (now !== last) { last = now; render(); }
      }).observe($("stage-sheet"));
    }

    $("item-size").min = Math.max(data.limits.min_item_mm, 10);
    $("item-size").addEventListener("input", (e) => editSelected((it) => { it.width_mm = Number(e.target.value); }));
    $("item-rotation").addEventListener("input", (e) => editSelected((it) => { it.rotation_deg = Number(e.target.value); }));
    const itemOff = $("item-offset");
    itemOff.max = data.limits.max_offset_mm;
    itemOff.step = data.limits.offset_step_mm;
    itemOff.addEventListener("input", () => editSelected((it) => { it.cut_offset_mm = Number(itemOff.value); }));
    $("item-offset-own").addEventListener("change", (e) => editSelected((it) => {
      if (e.target.checked) it.cut_offset_mm = sheet.cut_offset_mm;
      else delete it.cut_offset_mm;
    }));
    $("item-text").maxLength = data.limits.max_text_len;
    $("item-text").addEventListener("input", (e) => {
      const it = sheet.items[selected];
      if (!it || it.type !== "text") return;
      it.text = e.target.value;
      if (!it.text.trim()) {
        $("save-status").textContent = "Text stickers need some text.";
        return;
      }
      it.aspect = textAspect(it);
      changed();
    });
    const font = $("item-font");
    for (const f of data.fonts) font.add(new Option(f.name, f.key));
    font.addEventListener("change", () => editSelected((it) => { it.font = font.value; it.aspect = textAspect(it); }));
    const colors = $("item-colors");
    for (const c of data.colors) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "swatch";
      b.dataset.color = c.key;
      b.title = c.name;
      b.setAttribute("aria-label", c.name);
      b.style.setProperty("--swatch", c.fill);
      b.addEventListener("click", () => editSelected((it) => { it.color = c.key; }));
      colors.appendChild(b);
    }
    $("item-shape").addEventListener("change", (e) => editSelected((it) => {
      if (e.target.value) it.cut_shape = e.target.value;
      else delete it.cut_shape;
    }));
    setUpOutline();
    setUpWash();
    setUpBackground();
    $("remove-item").addEventListener("click", removeSelected);
    $("duplicate-item").addEventListener("click", duplicateSelected);
    $("undo").addEventListener("click", undo);
    $("redo").addEventListener("click", redo);
    showUndo();
    document.addEventListener("keydown", (e) => {
      const el = e.target.closest ? e.target : document.body;
      if (el.closest("dialog")) return;
      // Escape closes Sheet or Arrange's panel first, even from inside it.
      if (e.key === "Escape" && closeFlyout()) return;
      // Undo, redo and duplicate work unless the keys are needed for
      // typing: text fields keep their own undo.
      const typing = el.closest("textarea, input:not([type=range]):not([type=checkbox]):not([type=color])");
      const key = e.key.toLowerCase();
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !typing && (key === "z" || key === "y" || key === "d")) {
        e.preventDefault();
        if (key === "d") duplicateSelected();
        else if (key === "y" || e.shiftKey) redo();
        else undo();
        return;
      }
      if (el.closest("input, textarea, select")) return;
      const step = e.shiftKey ? 10 : 1;
      const moves = { ArrowLeft: [-step, 0], ArrowRight: [step, 0], ArrowUp: [0, -step], ArrowDown: [0, step] };
      if (moves[e.key] && selected >= 0) {
        e.preventDefault();
        nudge(...moves[e.key]);
      } else if ((e.key === "Delete" || e.key === "Backspace") && selected >= 0) {
        e.preventDefault();
        removeSelected();
      } else if (e.key === "Escape" && selected >= 0) {
        select(-1);
      }
    });
  }

  // Sheet and Arrange each open a panel beside the rail, one at a time,
  // lined up with the button (under the rail on narrow screens, where it
  // runs across the top). A click outside or Escape closes it.
  function setUpFlyouts() {
    const narrow = window.matchMedia("(max-width: 820px)");
    let open = null; // [button, panel]
    closeFlyout = () => {
      if (!open) return false;
      open[1].hidden = true;
      open[0].setAttribute("aria-expanded", "false");
      open = null;
      return true;
    };
    const show = (button, panel) => {
      closeFlyout();
      panel.hidden = false;
      button.setAttribute("aria-expanded", "true");
      open = [button, panel];
      place();
    };
    // place lines the open panel up with its button, but moves it up as
    // far as needed to keep all of it in view; only a window too short for
    // the whole panel makes it scroll.
    const place = () => {
      if (!open) return;
      const [button, panel] = open, app = panel.offsetParent;
      if (narrow.matches) {
        panel.style.maxHeight = "";
        panel.style.top = $("tool-rail").offsetHeight + 4 + "px";
        return;
      }
      // The part of the builder that's on screen.
      const box = app.getBoundingClientRect();
      const room = Math.min(box.bottom, window.innerHeight) - Math.max(box.top, 0) - 16;
      panel.style.maxHeight = Math.max(160, room) + "px";
      const height = panel.offsetHeight;
      const ceiling = Math.max(0, -box.top) + 8;
      const floor = Math.min(app.clientHeight, window.innerHeight - box.top) - height - 8;
      panel.style.top = Math.max(ceiling, Math.min(button.offsetTop, floor)) + "px";
    };
    for (const [b, p] of [["sheet-tool", "sheet-flyout"], ["arrange", "arrange-flyout"]]) {
      const button = $(b), panel = $(p);
      button.addEventListener("click", () => (open && open[0] === button ? closeFlyout() : show(button, panel)));
    }
    document.addEventListener("pointerdown", (e) => {
      if (open && !open[1].contains(e.target) && !open[0].contains(e.target)) closeFlyout();
    });
    window.addEventListener("resize", place);
  }

  function setUpOutline() {
    let last = { ...DEFAULT_OUTLINE };
    $("item-outline-on").addEventListener("change", (e) => editSelected((it) => {
      if (e.target.checked) {
        it.outline_mm = last.mm;
        it.outline_color = last.color;
      } else {
        delete it.outline_mm;
        delete it.outline_color;
      }
    }));
    const setColor = (hex) => editSelected((it) => { it.outline_color = hex.toLowerCase(); last.color = it.outline_color; });
    const swatches = $("outline-colors");
    for (const c of data.colors) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "swatch";
      b.dataset.hex = c.fill.toLowerCase();
      b.title = c.name;
      b.setAttribute("aria-label", c.name);
      b.style.setProperty("--swatch", c.fill);
      b.addEventListener("click", () => setColor(c.fill));
      swatches.insertBefore(b, $("outline-custom"));
    }
    $("outline-custom").addEventListener("input", (e) => setColor(e.target.value));
    const width = $("outline-width");
    width.max = data.limits.max_outline_mm;
    width.step = data.limits.offset_step_mm;
    width.addEventListener("input", () => editSelected((it) => { it.outline_mm = Number(width.value); last.mm = it.outline_mm; }));
  }

  function setUpWash() {
    let last = DEFAULT_WASH;
    $("item-wash-on").addEventListener("change", (e) => editSelected((it) => {
      if (e.target.checked) it.wash_color = last;
      else delete it.wash_color;
    }));
    const setColor = (hex) => editSelected((it) => { it.wash_color = hex.toLowerCase(); last = it.wash_color; });
    for (const c of data.colors) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "swatch";
      b.dataset.hex = c.fill.toLowerCase();
      b.title = c.name;
      b.setAttribute("aria-label", c.name);
      b.style.setProperty("--swatch", c.fill);
      b.addEventListener("click", () => setColor(c.fill));
      $("wash-colors").insertBefore(b, $("wash-custom"));
    }
    $("wash-custom").addEventListener("input", (e) => setColor(e.target.value));
  }

  function setUpBackground() {
    let last = "#ffc83d";
    $("item-bg-on").addEventListener("change", (e) => editSelected((it) => {
      if (e.target.checked) it.background_color = last;
      else delete it.background_color;
    }));
    const setColor = (hex) => editSelected((it) => { it.background_color = hex.toLowerCase(); last = it.background_color; });
    for (const c of data.colors) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "swatch";
      b.dataset.hex = c.fill.toLowerCase();
      b.title = c.name;
      b.setAttribute("aria-label", c.name);
      b.style.setProperty("--swatch", c.fill);
      b.addEventListener("click", () => setColor(c.fill));
      $("bg-colors").insertBefore(b, $("bg-custom"));
    }
    $("bg-custom").addEventListener("input", (e) => setColor(e.target.value));
  }

  // ---- Uploading from the builder ----

  // The dialog posts the same form as the upload page. Once the design is
  // processed it joins "Your designs" and is placed on the sheet.
  function setUpUpload() {
    const dialog = $("upload-dialog");
    const form = $("upload-form");
    const status = $("upload-status");
    const submit = $("upload-submit");
    const errors = () => form.querySelectorAll("[data-error-for]");

    function clearErrors() {
      for (const e of errors()) { e.textContent = ""; e.hidden = true; }
    }
    function showErrors(byField) {
      for (const e of errors()) {
        const msg = byField[e.dataset.errorFor];
        if (msg) { e.textContent = msg; e.hidden = false; }
      }
    }
    // resetForm empties the form, including the drop zone's preview, which
    // Alpine keeps in its own state.
    function resetForm() {
      form.reset();
      clearErrors();
      status.textContent = "";
      const zone = form.querySelector("[x-data=dropzone]");
      if (zone && window.Alpine) {
        window.Alpine.$data(zone).reset();
      }
    }

    $("upload-open").addEventListener("click", () => {
      $("picker-dialog").close();
      resetForm();
      dialog.showModal();
    });
    $("upload-cancel").addEventListener("click", () => dialog.close());

    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      clearErrors();
      submit.disabled = true;
      status.textContent = "Uploading…";
      try {
        const res = await fetch("/upload", { method: "POST", body: new FormData(form), headers: { Accept: "application/json" } });
        const out = await res.json().catch(() => ({}));
        if (!res.ok) {
          showErrors(out.errors || {});
          status.textContent = out.error || "Fix the problems above, then try again.";
          return;
        }
        status.textContent = "Preparing your sticker. This takes a few seconds…";
        const design = await waitUntilReady(out.status_url, status);
        if (!design) return;
        data.designs[String(design.id)] = design;
        const mine = tabs.get("mine");
        if (mine) mine.designs = [design.id, ...(mine.designs || [])];
        dialog.close();
        addItem(designItem(design));
      } catch (err) {
        status.textContent = "Couldn't reach the server. Check your connection and try again.";
      } finally {
        submit.disabled = false;
      }
    });
  }

  // waitUntilReady polls a design's status until it's processed. It returns
  // the design, or null after showing why it failed.
  async function waitUntilReady(url, status) {
    for (let i = 0; i < 90; i++) {
      await wait(1000);
      const r = await fetch(url, { headers: { Accept: "application/json" } });
      const s = await r.json().catch(() => ({}));
      if (s.status === "ready" && s.design) return s.design;
      if (s.status === "failed") {
        status.textContent = s.message || "This sticker couldn't be processed.";
        return null;
      }
    }
    status.textContent = "This is taking longer than expected. It will appear in Yours when it's ready.";
    return null;
  }

  // Older text items may lack a measured aspect.
  for (const it of sheet.items) {
    if (it.type === "text" && !it.aspect) it.aspect = textAspect(it);
  }
  if (!readOnly) {
    setUpEditing();
    setUpUpload();
  }
  setUpExport();
  render();
})();
