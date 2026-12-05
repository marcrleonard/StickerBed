// Talks to a Silhouette cutter over USB from the browser (WebUSB), so a
// sheet can be cut without Silhouette Studio. The commands are GPGL, the
// plotter language Silhouette machines speak, as worked out by the
// inkscape-silhouette project (silhouette/Graphtec.py); this follows what
// that project sends to the Cameo 4 family. Used by the cutting page, the
// test cut page and the development test page at /labs/cutter.
window.Silhouette = (() => {
  "use strict";

  const VENDOR_GRAPHTEC = 0x0b4d;
  // The models that share the Cameo 4's commands. Only the ones marked
  // tested have been tried on a real machine.
  const MODELS = {
    0x1137: { name: "Silhouette Cameo 4", holders: 2 },
    0x1138: { name: "Silhouette Cameo 4 Plus", holders: 2 },
    0x1139: { name: "Silhouette Cameo 4 Pro", holders: 2, tested: true },
    0x1140: { name: "Silhouette Cameo 5", holders: 2 },
    0x1141: { name: "Silhouette Cameo 5 Plus", holders: 2 },
    0x1146: { name: "Silhouette Cameo Pro MK-II", holders: 2 },
    0x113a: { name: "Silhouette Portrait 3", holders: 1 },
    0x113f: { name: "Silhouette Portrait 4", holders: 1 },
  };
  // Cutting mats, by the code the TG command takes, with the size in inches.
  const MATS = [
    { code: "1", label: "12 × 12 in mat", inches: [12, 12] },
    { code: "9", label: "24 × 24 in mat (Cameo Pro)", inches: [24, 24] },
    { code: "8", label: "15 × 15 in mat (Cameo Plus)", inches: [15, 15] },
    { code: "3", label: "8 × 12 in mat (Portrait)", inches: [12, 8] },
  ];
  // The registration marks this module prints and looks for: Silhouette's
  // own kind. A black square at the top left, and a corner bracket at the
  // top right and bottom left, w × h mm apart. After the cutter finds
  // them, the square's top-left corner is its zero.
  const MARKS = { square: 5, arm: 20, line: 0.5 };

  const ETX = 0x03, ESC = 0x1b, EOT = 0x04, ENQ = 0x05, NAK = 0x15;
  const STATUS = { "0": "ready", "1": "moving", "2": "no media loaded" };
  const TOOLS = { 0: "empty", 1: "ratchet blade", 2: "AutoBlade", 3: "deep-cut blade", 4: "kraft blade", 5: "rotary blade", 7: "pen", 255: "not recognized" };
  const TOOL_AUTOBLADE = 2;
  const UNITS_PER_MM = 20; // the cutter counts in twentieths of a millimeter
  const BLADE_DIAMETER_MM = 0.9;
  const BATCH_BYTES = 1000; // Silhouette Studio's own packet size

  const wait = (ms) => new Promise((r) => setTimeout(r, ms));
  const su = (mm) => Math.round(mm * UNITS_PER_MM);
  const inchSU = (inch) => Math.round(inch * 508);
  const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, Math.round(Number(v) || lo)));
  // The cutter's coordinates put y (down the page) first, then x.
  const moveTo = (x, y) => `M${su(y)},${su(x)}`;
  const cutTo = (x, y) => `D${su(y)},${su(x)}`;

  // Shows bytes as text, with control bytes as <1b> and so on.
  function show(bytes) {
    let out = "";
    for (const b of bytes) out += b >= 0x20 && b < 0x7f ? String.fromCharCode(b) : `<${b.toString(16).padStart(2, "0")}>`;
    return out;
  }

  // ---- Reaching the cutter ----
  //
  // A link moves bytes to and from the cutter: write(bytes), and read(ms),
  // which resolves to the bytes or to null when nothing came in time. In a
  // browser with WebUSB the page talks to the cutter itself. The desktop
  // app's window has no WebUSB, so the page sends the same bytes to the
  // app, which passes them on over USB (cutterusb in Go).

  const desktop = document.querySelector('meta[name="sb-desktop"]');
  const appCutter = !!(desktop && desktop.dataset.cutter === "usb");
  const supported = () => !!navigator.usb || appCutter;

  // Pages pass a function to onDisconnect; it gets the device that went
  // away, to compare with the one they're using.
  const disconnected = [];
  const onDisconnect = (fn) => disconnected.push(fn);
  const gone = (device) => disconnected.forEach((fn) => fn(device));
  if (navigator.usb) navigator.usb.addEventListener("disconnect", (e) => gone(e.device));

  // webUSBLink asks the user to pick a cutter and opens it.
  async function webUSBLink(log) {
    const device = await navigator.usb.requestDevice({ filters: [{ vendorId: VENDOR_GRAPHTEC }] });
    const id = "0x" + device.productId.toString(16).padStart(4, "0");
    log(`chosen: ${device.productName || "unnamed device"} (product ${id})`);
    await device.open();
    if (!device.configuration) await device.selectConfiguration(1);
    // Use the interface with a bulk endpoint each way.
    let found = null;
    for (const iface of device.configuration.interfaces) {
      const alt = iface.alternate;
      const eps = alt.endpoints.map((e) => `${e.direction} ${e.type} #${e.endpointNumber}`).join(", ");
      log(`interface ${iface.interfaceNumber}: class ${alt.interfaceClass}, endpoints: ${eps || "none"}`);
      const out = alt.endpoints.find((e) => e.direction === "out" && e.type === "bulk");
      const inn = alt.endpoints.find((e) => e.direction === "in" && e.type === "bulk");
      if (!found && out && inn) found = { number: iface.interfaceNumber, out: out.endpointNumber, in: inn.endpointNumber };
    }
    if (!found) throw new Error("this device has no interface this page knows how to talk to");
    await device.claimInterface(found.number);
    log(`claimed interface ${found.number}, out #${found.out}, in #${found.in}`);

    let pendingRead = null; // a read still waiting from an earlier timeout
    return {
      device,
      productId: device.productId,
      productName: device.productName,
      async write(bytes) {
        const res = await device.transferOut(found.out, bytes);
        if (res.status !== "ok" || res.bytesWritten !== bytes.length) {
          throw new Error(`the cutter took ${res.bytesWritten} of ${bytes.length} bytes (${res.status})`);
        }
      },
      // WebUSB reads can't be canceled, so one that times out is kept and
      // picked up by the next call.
      async read(ms) {
        if (!pendingRead) pendingRead = device.transferIn(found.in, 64);
        const res = await Promise.race([pendingRead, wait(ms).then(() => null)]);
        if (res === null) return null;
        pendingRead = null;
        if (res.status !== "ok") throw new Error("reading from the cutter failed: " + res.status);
        return new Uint8Array(res.data.buffer, res.data.byteOffset, res.data.byteLength);
      },
    };
  }

  // appLink opens the first cutter the desktop app finds on its USB.
  async function appLink(log) {
    const post = (path, body) => fetch("/desktop/cutter/" + path, {
      method: "POST", body, headers: body ? { "Content-Type": "application/octet-stream" } : {},
    });
    const device = { app: true }; // stands for the cutter in onDisconnect
    const failed = async (res) => {
      const body = await res.json().catch(() => ({}));
      if (body.disconnected) gone(device);
      throw new Error(body.error || "the cutter didn't answer");
    };
    const res = await post("open");
    if (!res.ok) await failed(res);
    const info = await res.json();
    log(`chosen: ${info.productName || "unnamed device"} (product 0x${info.productId.toString(16).padStart(4, "0")}), through the app`);
    for (const line of info.log || []) log(line);
    return {
      device,
      productId: info.productId,
      productName: info.productName,
      async write(bytes) {
        const r = await post("write", bytes);
        if (!r.ok) await failed(r);
      },
      async read(ms) {
        const r = await fetch(`/desktop/cutter/read?max=64&timeout=${Math.round(ms)}`, { method: "POST" });
        if (r.status === 204) return null;
        if (!r.ok) await failed(r);
        const bytes = new Uint8Array(await r.arrayBuffer());
        return bytes.length ? bytes : null;
      },
    };
  }

  // connect opens a cutter: the one the user picks, with WebUSB, or the
  // first the desktop app finds. log, if given, is called with a line for
  // everything sent and received.
  async function connect(log) {
    log = log || (() => {});
    const link = navigator.usb ? await webUSBLink(log) : await appLink(log);
    const model = MODELS[link.productId];
    let stopping = false;

    async function write(bytes) {
      log("→ " + show(bytes));
      await link.write(bytes);
    }

    // read waits up to ms for an answer and returns its bytes, or null.
    async function read(ms) {
      const bytes = await link.read(ms);
      if (bytes) log("← " + show(bytes));
      return bytes;
    }

    // Throws away anything the cutter sent that nobody asked for.
    async function drain() {
      while (await read(20)) { /* logged by read */ }
    }

    // command sends one or more GPGL commands, each ended with ETX.
    const command = (...cmds) => write(new TextEncoder().encode(cmds.map((c) => c + "\x03").join("")));
    const escape = (code) => write(new Uint8Array([ESC, code]));

    // answerText turns "    0\x03" into "0".
    function answerText(bytes) {
      if (!bytes || !bytes.length) return null;
      const end = bytes[bytes.length - 1] === ETX ? bytes.length - 1 : bytes.length;
      return new TextDecoder().decode(bytes.subarray(0, end)).trim();
    }

    async function ask(cmd, ms) {
      await drain();
      await command(cmd);
      return answerText(await read(ms));
    }

    async function status() {
      await drain();
      await escape(ENQ);
      const a = answerText(await read(5000));
      return a === null ? "no answer" : STATUS[a] || `unknown (${a})`;
    }

    // tools returns what is in each holder, as numbers (see TOOLS).
    async function tools() {
      await drain();
      await escape(NAK);
      const a = answerText(await read(1000));
      return a ? a.split(",").map((n) => parseInt(n, 10)) : null;
    }

    async function waitUntilReady(seconds) {
      for (let i = 0; i < seconds * 4; i++) {
        const s = await status();
        if (s === "ready") return;
        if (s === "no media loaded") throw new Error("the cutter says nothing is loaded. Load the mat and press the cutter's load button, then try again.");
        await wait(250);
      }
      throw new Error("the cutter didn't become ready in time");
    }

    // prepare starts a job: says hello, sets the mat and the tool.
    async function prepare(job) {
      const force = clamp(job.force, 1, 33), speed = clamp(job.speed, 1, 30), depth = clamp(job.depth, 0, 10);
      log(`settings: mat code ${job.mat}, ${job.pen ? "pen" : "blade"}, force ${force}, speed ${speed}, depth ${depth}`);
      await waitUntilReady(10);
      await escape(EOT);
      await ask("FG", 10000);
      // Two values Silhouette Studio reads at the start of a job; logged only.
      await ask("TB71", 1000);
      await ask("FA", 1000);

      // The mat, portrait orientation, and the area the tool may enter.
      await command("TG" + job.mat);
      await command("FN0", "TB50,0");
      const mat = MATS.find((m) => m.code === job.mat);
      if (mat) {
        await command("\\0,0", `Z${inchSU(mat.inches[0])},${inchSU(mat.inches[1])}`);
      } else {
        await command("\\0,0", `Z${su(job.noMat.length)},${su(job.noMat.width)}`);
      }

      // Tool settings, in the order and with the repeats the Cameo 4 gets
      // from Silhouette Studio. The ",1" is tool holder 1.
      const held = await tools();
      if (!model || model.holders > 1) await command("J1");
      await command(`FX${force},1`);
      await command("TJ0");
      await command(`!${speed},1`);
      await command("FC0,1,1");
      await command("FE0,1");
      await command(...(job.pen ? ["FF0,0,1", "FF0,0,1"] : ["FF1,0,1", "FF1,1,1"]));
      await command(`FX${force},1`);
      await command("TJ3");
      await command(job.pen ? "FC0,1,1" : `FC${su(BLADE_DIAMETER_MM)},1,1`);
      if (!job.pen && held && held[0] === TOOL_AUTOBLADE) {
        await command(`TF${depth},1`);
        await waitUntilReady(60); // the blade taps itself to the depth
      }
    }

    // findMarks has the cutter look for the printed registration marks,
    // starting 10 mm before where they should be. marks is {x, y, w, h}
    // in mm: where the square mark's corner is on the paper, and how far
    // apart the marks are.
    async function findMarks(marks) {
      log(`looking for marks ${marks.w} × ${marks.h} mm apart, ${marks.x} mm in and ${marks.y} mm down`);
      await command("TB50,0");
      await command("TB99");
      await command("TB52,2"); // Cameo-style marks
      await command(`TB51,${su(MARKS.arm)}`);
      await command(`TB53,${su(MARKS.line)}`);
      await command("TB55,1");
      await drain();
      await command(`TB123,${su(marks.h)},${su(marks.w)},${su(Math.max(marks.y - 10, 0))},${su(Math.max(marks.x - 10, 0))}`);
      const found = answerText(await read(60000));
      if (found !== "0") {
        const err = new Error("The cutter couldn't find the registration marks, so nothing was cut. Check that the printed page is on the mat's top-left corner with the black square at the top left, and that the marks printed clearly.");
        err.marksNotFound = true;
        log(`marks not found (answer: ${found === null ? "none" : found})`);
        throw err;
      }
      log("marks found");
      await waitUntilReady(60);
    }

    // sendPaths cuts paths in batches the cutter can hold, waiting for it
    // between them. A batch ends between paths where it can, so the blade
    // doesn't stop partway round a shape. A path is a list of [x, y] in mm,
    // or {points, force} to cut it at its own force; force is the one the
    // job started with.
    async function sendPaths(paths, force, onProgress) {
      let batch = [], size = 0, done = 0;
      const flush = async () => {
        if (!batch.length) return;
        await command(...batch);
        await waitUntilReady(300);
        batch = [];
        size = 0;
      };
      for (const path of paths) {
        if (stopping) break;
        const points = Array.isArray(path) ? path : path.points;
        if (!Array.isArray(path) && path.force && clamp(path.force, 1, 33) !== force) {
          await flush();
          force = clamp(path.force, 1, 33);
          log(`force ${force}`);
          await command(`FX${force},1`);
        }
        const cmds = points.map(([x, y], i) => (i === 0 ? moveTo(x, y) : cutTo(x, y)));
        const bytes = cmds.reduce((n, c) => n + c.length + 1, 0);
        if (size + bytes > BATCH_BYTES) await flush();
        for (const c of cmds) {
          // A path too long for one batch is split where it must be.
          if (size + c.length + 1 > BATCH_BYTES) await flush();
          batch.push(c);
          size += c.length + 1;
        }
        done++;
        if (onProgress) onProgress(done, paths.length);
      }
      await flush();
      return done;
    }

    // cut runs a whole job and returns how many paths were cut.
    //   mat: a code from MATS, or "0" for no mat with noMat: {length, width} in mm
    //   pen: draw instead of cutting
    //   force 1-33, speed 1-30, depth 0-10 (AutoBlade only)
    //   marks: {x, y, w, h} to find printed marks first; without it,
    //     positions are measured from the mat's corner
    //   paths: lists of [x, y] in mm, from the marks (or the mat's corner),
    //     or {points, force} for a path cut at a force of its own
    //   nudge: {x, y} mm added to every point, to correct a steady offset
    async function cut(job) {
      stopping = false;
      await prepare(job);
      if (job.marks) await findMarks(job.marks);
      const n = job.nudge || { x: 0, y: 0 };
      const shift = (pts) => pts.map(([x, y]) => [x + (n.x || 0), y + (n.y || 0)]);
      const paths = job.paths.map((p) => (Array.isArray(p) ? shift(p) : { ...p, points: shift(p.points) }));
      const done = await sendPaths(paths, clamp(job.force, 1, 33), job.onProgress);
      // Back to the start, the way a Cameo 4 job ends.
      await command("L0", "\\0,0", "M0,0", "J0", "FN0", "TB50,0");
      await waitUntilReady(60);
      log(stopping ? `stopped after ${done} of ${paths.length}` : "done");
      return done;
    }

    return {
      device: link.device,
      productId: link.productId,
      name: model ? model.name : link.productName || "Unknown Silhouette",
      known: !!model,
      tested: !!(model && model.tested),
      hello: async () => { await escape(EOT); return ask("FG", 10000); },
      status,
      tools,
      cut,
      // stop ends the job after the batch being cut; it can't interrupt one.
      stop: () => { stopping = true; },
    };
  }

  // marksSVG draws the registration marks into an SVG whose units are mm.
  function marksSVG(svg, marks) {
    const NS = "http://www.w3.org/2000/svg";
    const el = (name, attrs) => {
      const n = document.createElementNS(NS, name);
      for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v);
      svg.appendChild(n);
      return n;
    };
    el("rect", { x: marks.x, y: marks.y, width: MARKS.square, height: MARKS.square, fill: "#000" });
    const bracket = (x, y, dx, dy) => el("path", {
      d: `M${x + dx * MARKS.arm} ${y}L${x} ${y}L${x} ${y + dy * MARKS.arm}`,
      fill: "none", stroke: "#000", "stroke-width": MARKS.line, "stroke-linejoin": "miter",
    });
    bracket(marks.x + marks.w, marks.y, -1, 1);
    bracket(marks.x, marks.y + marks.h, 1, -1);
  }

  const toolName = (n) => TOOLS[n] || `unknown (${n})`;

  // ---- Printing ----

  // printPage prints an SVG page drawn in millimeters, viewBox 0 0 w h,
  // sized to the paper by the holder's class. Browsers print it with the
  // page's print styles. The desktop app's window can't print with the
  // exact paper size and margins the registration marks need, so there
  // the app turns the page into a PDF at its exact size and opens it in
  // Preview. name names the PDF.
  async function printPage(holder, svg, className, name) {
    holder.className = className;
    holder.replaceChildren(svg);
    if (!desktop || desktop.content !== "window") {
      window.print();
      return { printed: true };
    }
    const copy = svg.cloneNode(true);
    const box = svg.viewBox.baseVal;
    copy.setAttribute("xmlns", "http://www.w3.org/2000/svg");
    copy.setAttribute("width", box.width + "mm");
    copy.setAttribute("height", box.height + "mm");
    // The PDF maker reads only pictures written into the page.
    for (const img of copy.querySelectorAll("image")) {
      const href = img.getAttribute("href");
      if (href && !href.startsWith("data:")) img.setAttribute("href", await dataURL(href));
    }
    const res = await fetch("/desktop/print?name=" + encodeURIComponent(name || ""), {
      method: "POST", headers: { "Content-Type": "image/svg+xml" }, body: new XMLSerializer().serializeToString(copy),
    });
    const body = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(body.error || "the page couldn't be printed");
    return { pdf: body.path };
  }

  // dataURL reads a picture into a data: URL. A blob: URL (a picture the
  // page already loaded) is drawn through a canvas, because the site's
  // Content-Security-Policy lets images load from blob: but not fetch.
  async function dataURL(url) {
    if (url.startsWith("blob:")) {
      const img = new Image();
      await new Promise((done, failed) => {
        img.onload = done;
        img.onerror = () => failed(new Error("a picture on the page couldn't be read"));
        img.src = url;
      });
      const canvas = document.createElement("canvas");
      canvas.width = img.naturalWidth;
      canvas.height = img.naturalHeight;
      canvas.getContext("2d").drawImage(img, 0, 0);
      return canvas.toDataURL("image/png");
    }
    const blob = await (await fetch(url)).blob();
    return new Promise((done, failed) => {
      const r = new FileReader();
      r.onload = () => done(r.result);
      r.onerror = () => failed(new Error("a picture on the page couldn't be read"));
      r.readAsDataURL(blob);
    });
  }

  return { supported, connect, onDisconnect, printPage, marksSVG, toolName, MATS, MARKS, TOOL_AUTOBLADE };
})();
