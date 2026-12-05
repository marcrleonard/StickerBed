// The cutter test page (/labs/cutter, development only): connect to a
// Silhouette cutter, cut a test square, and run a print-then-cut test.
// The talking is done by silhouette.js; this is the page around it, with
// a log of everything sent and received.
(() => {
  "use strict";

  const $ = (id) => document.getElementById(id);
  if (!$("lab-connect")) return;
  const S = window.Silhouette;

  let cutter = null;
  let busy = false;

  const logEl = $("lab-log");
  function log(line) {
    const t = new Date().toISOString().slice(11, 23);
    logEl.textContent += `${t}  ${line}\n`;
    logEl.scrollTop = logEl.scrollHeight;
  }

  async function connect() {
    cutter = await S.connect(log);
    $("fact-device").textContent = `${cutter.name} (0x${cutter.productId.toString(16).padStart(4, "0")})`;
    $("fact-firmware").textContent = (await cutter.hello()) || "no answer";
    await showStatus();
    $("lab-facts").hidden = false;
    $("lab-status").disabled = false;
    if (!cutter.known) log("note: this page's cut commands were written for the Cameo 4 family; this is a different model");
  }

  async function showStatus() {
    $("fact-status").textContent = await cutter.status();
    const t = await cutter.tools();
    $("fact-tools").textContent = t ? t.map((n, i) => `holder ${i + 1}: ${S.toolName(n)}`).join(", ") : "no answer";
  }

  // The settings both tests share. No mat uses the Cameo 4 Pro's limits:
  // 600 mm wide, 3 m long.
  const settings = () => ({
    mat: $("lab-mat").value,
    noMat: { length: 3000, width: 600 },
    pen: $("lab-tool").value === "pen",
    force: $("lab-force").value,
    speed: $("lab-speed").value,
    depth: $("lab-depth").value,
  });
  const number = (id, lo, hi) => Math.max(lo, Math.min(hi, Math.round(Number($(id).value) || lo)));

  async function cutSquare() {
    const size = number("lab-size", 5, 100), inset = number("lab-inset", 5, 150);
    log(`cutting a ${size} mm square ${inset} mm in`);
    const a = inset, b = inset + size;
    await cutter.cut({ ...settings(), paths: [[[a, a], [b, a], [b, b], [a, b], [a, a]]] });
  }

  // ---- Print, then cut ----

  // The test page, in mm from the paper's top-left corner.
  const PAGE = { w: 215.9, h: 279.4 };
  const MARKS = { x: 15, y: 15, w: 185, h: 245 };
  const circle = (cx, cy, r) => {
    const pts = [];
    for (let i = 0; i <= 90; i++) {
      const a = (i / 90) * 2 * Math.PI;
      pts.push([cx + r * Math.cos(a), cy + r * Math.sin(a)]);
    }
    return pts;
  };
  const box = (x, y, w, h) => [[x, y], [x + w, y], [x + w, y + h], [x, y + h], [x, y]];
  // What gets printed, and cut along its edge.
  const SHAPES = [
    { fill: "#FFC83D", path: circle(108, 115, 25) },
    { fill: "#12A594", path: box(68, 175, 80, 45) },
  ];

  function drawPrintSheet() {
    const NS = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS(NS, "svg");
    svg.setAttribute("viewBox", `0 0 ${PAGE.w} ${PAGE.h}`);
    const el = (name, attrs) => {
      const n = document.createElementNS(NS, name);
      for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v);
      svg.appendChild(n);
      return n;
    };
    S.marksSVG(svg, MARKS);
    for (const s of SHAPES) {
      el("path", { d: "M" + s.path.map(([x, y]) => `${x.toFixed(2)} ${y.toFixed(2)}`).join("L") + "Z", fill: s.fill, stroke: "#16233A", "stroke-width": 0.3 });
    }
    // A line to check the print wasn't scaled.
    el("path", { d: "M58 60H158M58 57V63M158 57V63", fill: "none", stroke: "#000", "stroke-width": 0.3 });
    const text = (x, y, s) => { el("text", { x, y, "font-size": 3.5, "font-family": "sans-serif", fill: "#000" }).textContent = s; };
    text(58, 55, "This line should measure exactly 100 mm.");
    text(58, 240, "Stickerbed cutter test. The cut should follow the edge of each shape.");
    $("print-sheet").replaceChildren(svg);
  }

  async function cutPrinted() {
    // After the marks are found, the cutter measures from the square mark.
    const paths = SHAPES.map((s) => s.path.map(([x, y]) => [x - MARKS.x, y - MARKS.y]));
    await cutter.cut({ ...settings(), marks: MARKS, paths });
  }

  // ---- Wiring ----

  function updateButtons() {
    $("lab-cut").disabled = busy || !cutter || !$("lab-ready").checked;
    $("lab-print-cut").disabled = busy || !cutter || !$("lab-print-ready").checked;
  }

  // run does one thing at a time and puts any failure in the log.
  async function run(what, fn) {
    if (busy) return;
    busy = true;
    updateButtons();
    try {
      await fn();
    } catch (e) {
      log(`${what} failed: ${e.message || e}`);
    } finally {
      busy = false;
      updateButtons();
    }
  }

  drawPrintSheet();
  $("lab-print").addEventListener("click", () => window.print());

  if (!S.supported()) {
    $("lab-unsupported").hidden = false;
    $("lab-connect").disabled = true;
    return;
  }
  $("lab-connect").addEventListener("click", () => run("connecting", connect));
  $("lab-status").addEventListener("click", () => run("asking for status", showStatus));
  $("lab-ready").addEventListener("change", updateButtons);
  $("lab-cut").addEventListener("click", () => run("the cut", async () => {
    await cutSquare();
    $("lab-ready").checked = false;
  }));
  $("lab-print-ready").addEventListener("change", updateButtons);
  $("lab-print-cut").addEventListener("click", () => run("print and cut", async () => {
    await cutPrinted();
    $("lab-print-ready").checked = false;
  }));
  $("lab-copy").addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(logEl.textContent);
      log("log copied");
    } catch (e) {
      log("couldn't copy; select the text and copy it by hand");
    }
  });
  S.onDisconnect((device) => {
    if (!cutter || device !== cutter.device) return;
    cutter = null;
    log("the cutter was unplugged or switched off");
    $("lab-status").disabled = true;
    updateButtons();
  });
})();
