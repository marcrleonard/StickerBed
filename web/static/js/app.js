// sbAsk asks a question in a dialog and resolves to true if the person
// says yes; sbTell shows a message. The page's own dialogs stand in for
// confirm() and alert(), which do nothing in the desktop app's window (its
// web view has no panels for them).
window.sbAsk = (message, { yes = "OK", no = "Cancel", danger = false } = {}) =>
  new Promise((resolve) => {
    const dialog = document.createElement("dialog");
    dialog.className = "export-dialog ask-dialog";
    const text = document.createElement("p");
    text.textContent = message;
    const actions = document.createElement("div");
    actions.className = "dialog-actions";
    const button = (label, cls, value) => {
      const b = document.createElement("button");
      b.type = "button";
      b.className = cls;
      b.textContent = label;
      b.addEventListener("click", () => dialog.close(value));
      actions.append(b);
      return b;
    };
    if (no) button(no, "btn sec", "no");
    const ok = button(yes, danger ? "btn sec danger" : "btn pri", "yes");
    dialog.append(text, actions);
    // Escape closes it with no answer.
    dialog.addEventListener("close", () => {
      dialog.remove();
      resolve(dialog.returnValue === "yes");
    });
    document.body.append(dialog);
    dialog.showModal();
    // The safe answer has the focus: Cancel if there is one.
    if (!no) ok.focus();
  });
window.sbTell = (message) => window.sbAsk(message, { no: "" });

// Alpine components. The site uses Alpine's CSP build, so components are
// registered here and templates only reference their names and properties.
document.addEventListener("alpine:init", () => {
  // Reloads the page once a design finishes processing.
  Alpine.data("statusPoll", () => ({
    init() {
      const url = this.$el.dataset.url;
      let tries = 0;
      const check = async () => {
        tries++;
        try {
          const res = await fetch(url, { headers: { Accept: "application/json" } });
          const body = await res.json();
          if (body.status !== "processing") return location.reload();
        } catch (e) {}
        if (tries < 90) setTimeout(check, 2000);
      };
      setTimeout(check, 1500);
    },
  }));

  // rememberedRemove is the last choice made with "Remove the background"
  // in this browser: true, false, or null if there's none.
  function rememberedRemove() {
    try {
      const v = localStorage.getItem("removeBackground");
      return v === null ? null : v === "1";
    } catch (e) { return null; }
  }

  // Helpers for the cut-out editor. A mask is a canvas the size of the
  // server's preview, black where the picture is kept and transparent
  // where it is removed; only its alpha matters.
  function canvasOf(w, h) {
    const c = document.createElement("canvas");
    c.width = w;
    c.height = h;
    return c;
  }
  function copyOf(mask) {
    const c = canvasOf(mask.width, mask.height);
    c.getContext("2d").drawImage(mask, 0, 0);
    return c;
  }
  // cutOut draws the picture through the mask, at the mask's size.
  function cutOut(picture, mask) {
    const c = canvasOf(mask.width, mask.height);
    const ctx = c.getContext("2d");
    ctx.drawImage(picture, 0, 0, c.width, c.height);
    ctx.globalCompositeOperation = "destination-in";
    ctx.drawImage(mask, 0, 0);
    return c;
  }
  // subjectBox follows the server's crop of a cut-out
  // (processing.subjectBox): everything at least 10% kept, plus a margin
  // of 3% of the subject's longer side. Null if nothing is kept.
  function subjectBox(mask) {
    const w = mask.width, h = mask.height;
    const alpha = mask.getContext("2d", { willReadFrequently: true }).getImageData(0, 0, w, h).data;
    let x0 = w, y0 = h, x1 = -1, y1 = -1;
    for (let y = 0; y < h; y++) {
      for (let x = 0; x < w; x++) {
        if (alpha[(y * w + x) * 4 + 3] < 26) continue;
        if (x < x0) x0 = x;
        if (x > x1) x1 = x;
        if (y < y0) y0 = y;
        if (y > y1) y1 = y;
      }
    }
    if (x1 < 0) return null;
    x1++;
    y1++;
    const pad = 0.03 * Math.max(x1 - x0, y1 - y0);
    return {
      x: Math.max(0, Math.floor(x0 - pad)), y: Math.max(0, Math.floor(y0 - pad)),
      x1: Math.min(w, Math.ceil(x1 + pad)), y1: Math.min(h, Math.ceil(y1 + pad)),
    };
  }
  // paint draws one brush stroke into a mask: Keep adds to it, Erase
  // takes away. A stroke is its points in mask pixels and its width.
  function paint(mask, stroke, from) {
    const ctx = mask.getContext("2d");
    ctx.globalCompositeOperation = stroke.keep ? "source-over" : "destination-out";
    ctx.fillStyle = ctx.strokeStyle = "#000";
    ctx.lineWidth = stroke.size;
    ctx.lineCap = ctx.lineJoin = "round";
    const pts = stroke.points.slice(Math.max(0, from - 1));
    if (pts.length === 1) {
      ctx.beginPath();
      ctx.arc(pts[0][0], pts[0][1], stroke.size / 2, 0, 2 * Math.PI);
      ctx.fill();
      return;
    }
    ctx.beginPath();
    ctx.moveTo(pts[0][0], pts[0][1]);
    for (const p of pts.slice(1)) ctx.lineTo(p[0], p[1]);
    ctx.stroke();
  }
  function decoded(src) {
    const img = new Image();
    img.src = src;
    return img.decode().then(() => img);
  }
  function blobOf(canvas) {
    return new Promise((done) => canvas.toBlob(done, "image/png"));
  }

  // File picker with drag and drop and a local preview. The preview uses a
  // blob URL in an <img>, so an SVG can't run script.
  //
  // With "Remove the background", the server sends the subject's mask
  // and the cut-out is drawn here, so cropping needs no second request
  // and the cut-out can be corrected with a brush. An edited mask goes
  // with the upload, in the hidden "mask" file field.
  Alpine.data("dropzone", () => {
    // Canvases and pictures stay out of Alpine's reactive state.
    const pic = {
      source: null, // the decoded picture the cut-out is drawn from
      base: null, // the model's mask
      mask: null, // the mask in use: the model's or the edited one
      work: null, // the mask being edited in the dialog
      strokes: [], // the dialog's edits, for undo; {reset: true} is Start over
      undone: [],
      stroke: null, // the stroke being drawn
      frame: 0,
    };
    return {
      over: false,
      preview: "",
      label: "Drop a PNG, JPEG, HEIC or SVG here, or click to choose a file",
      file: null,
      original: "", // the file's own preview, or the server's copy of a HEIC photo
      cut: "", // the cut-out preview
      cropped: "", // the file cropped to its artwork, worked out in the browser
      isSVG: false,
      warning: "", // something about the file worth knowing before uploading
      converting: null, // the server is making a copy the browser can show
      removing: false, // "Remove the background" is checked
      working: false, // the server is finding the subject
      hasMask: false,
      edited: false, // the cut-out was changed with the brush
      keep: true, // the brush keeps (true) or erases
      edits: 0, // strokes that can be undone, and redone
      redos: 0,
      note: "Cropping trims empty space around the artwork. Removing the background is for photos and other PNG, JPEG or HEIC pictures: the subject is cut out and the cut line follows it.",
      request: 0,
      autoTitle: "", // the title filled in from the file's name, if it's still that
      // "Remove the background" starts unchecked and then remembers the last
      // choice made with the box, in this browser, from one upload to the next.
      init() {
        const saved = rememberedRemove();
        if (saved !== null) this.$refs.remove.checked = saved;
        this.removing = this.$refs.remove.checked;
        const shared = this.$el.dataset;
        if (shared.sharedUrl) this.loadShared(shared.sharedUrl, shared.sharedName);
      },
      // loadShared puts a picture shared from a phone into the file field,
      // as if it had been chosen there, so the rest of the form works the same.
      async loadShared(url, name) {
        this.label = "Loading the shared picture…";
        try {
          const res = await fetch(url);
          if (!res.ok) throw new Error("status " + res.status);
          const blob = await res.blob();
          if (this.file) return; // a file was chosen in the meantime
          const files = new DataTransfer();
          files.items.add(new File([blob], name, { type: blob.type }));
          this.$refs.input.files = files.files;
          this.show(this.$refs.input.files[0]);
        } catch (err) {
          if (!this.file) this.label = "The shared picture couldn't be loaded. Share it again, or click to choose a file.";
        }
      },
      get dropClass() { return (this.over ? "over " : "") + (this.file ? "has-file" : ""); },
      get empty() { return !this.file; },
      get hasFile() { return !!this.file; },
      get canEdit() { return this.removing && this.hasMask && !this.working; },
      get keepPressed() { return this.keep ? "true" : "false"; },
      get erasePressed() { return this.keep ? "false" : "true"; },
      get noUndo() { return this.edits === 0; },
      get noRedo() { return this.redos === 0; },
      get noStartOver() { return this.edits === 0 && !this.edited; },
      dragOver() { this.over = true; },
      dragLeave() { this.over = false; },
      dropFile(e) {
        this.over = false;
        if (!e.dataTransfer.files.length) return;
        this.$refs.input.files = e.dataTransfer.files;
        this.show(e.dataTransfer.files[0]);
      },
      picked() {
        const f = this.$refs.input.files[0];
        if (f) this.show(f);
      },
      show(file) {
        this.clearPreviews();
        this.file = file;
        this.original = URL.createObjectURL(file);
        this.preview = this.original;
        this.label = file.name;
        this.fillTitle(file.name);
        this.findCrop();
        this.isSVG = file.type === "image/svg+xml" || /\.svg$/i.test(file.name);
        if (this.isSVG) {
          this.$refs.remove.checked = false;
          this.removing = false;
          this.note = "Cropping trims empty space around the artwork. Background removal isn't needed for SVG files: they already have a transparent background.";
          this.checkText(file);
        } else {
          this.note = this.defaultNote();
          // An SVG unchecks the box without it being a choice; a picture
          // picked after one gets the remembered choice back.
          const saved = rememberedRemove();
          if (saved !== null) this.$refs.remove.checked = saved;
          this.removing = this.$refs.remove.checked;
          if (this.removing) this.removeBackground();
        }
      },
      // fillTitle puts the file's name, without its extension, in an empty
      // title, or in one it filled in itself for an earlier file.
      fillTitle(name) {
        const title = this.$el.closest("form")?.elements.namedItem("title");
        if (!title || (title.value !== "" && title.value !== this.autoTitle)) return;
        const base = name.replace(/\.[^.]*$/, "").trim();
        this.autoTitle = [...base].slice(0, title.maxLength > 0 ? title.maxLength : 80).join("");
        title.value = this.autoTitle;
      },
      // Most browsers can't draw HEIC photos, so their own preview fails.
      // The server can read them, so it sends back a copy the browser can show.
      async previewFailed() {
        // An empty drop zone also reports a failed picture; there's no file
        // to preview then.
        if (!this.file || this.preview !== this.original || this.converting) return;
        const file = this.file;
        this.preview = "";
        this.label = "Making a preview…";
        const url = await this.convert();
        if (file !== this.file) return;
        this.label = url ? file.name : file.name + " (no preview here, but it can still be added)";
        // Leave a cut-out preview in place if one arrived in the meantime.
        if (url && !this.cut) this.preview = url;
      },
      // convert asks the server, once per file, for a copy of it the
      // browser can draw. It resolves to the copy's URL, or "" if there is none.
      convert() {
        if (this.converting) return this.converting;
        const file = this.file;
        this.converting = (async () => {
          const body = new FormData();
          body.append("file", file);
          let url = "";
          try {
            const res = await fetch("/upload/preview", { method: "POST", body, headers: { Accept: "application/json" } });
            if (res.ok) url = URL.createObjectURL(await res.blob());
          } catch (err) { /* no copy */ }
          if (file !== this.file) {
            if (url) URL.revokeObjectURL(url);
            return "";
          }
          if (url) {
            URL.revokeObjectURL(this.original);
            this.original = url;
          }
          return url;
        })();
        return this.converting;
      },
      // picture is the file decoded, for drawing the cut-out: the
      // browser's own, or the server's copy of a HEIC photo.
      async picture() {
        try { return await decoded(this.original); } catch (err) { /* try the server's copy */ }
        const url = await this.convert();
        if (!url) throw new Error("no picture to draw");
        return decoded(url);
      },
      toggleRemove() {
        this.removing = this.$refs.remove.checked;
        try { localStorage.setItem("removeBackground", this.removing ? "1" : "0"); } catch (e) { /* not remembered */ }
        if (!this.file || this.isSVG) return;
        if (this.removing) {
          this.removeBackground();
        } else {
          this.request++;
          this.working = false;
          this.forgetMask();
          this.preview = this.plain();
          this.note = this.defaultNote();
        }
      },
      // The preview above is drawn by this browser, with this computer's
      // fonts. The server has neither the fonts nor support for text on a
      // path, so live text can change or vanish once uploaded. Outlined
      // text is ordinary shapes and is safe.
      async checkText(file) {
        let svg = "";
        try { svg = await file.text(); } catch (err) { return; }
        if (file !== this.file || !/<(text|tspan|textPath|flowRoot)[\s>]/i.test(svg)) return;
        this.warning = "This SVG has live text, which can change or disappear once it's added, because Stickerbed doesn't have your fonts. " +
          "Convert the text to outlines and save again: in Inkscape, Path → Object to Path; in Illustrator, Type → Create Outlines.";
      },
      toggleCrop() {
        if (!this.file) return;
        // A cut-out still on its way is cropped when it arrives.
        if (this.removing) {
          if (pic.mask) this.showCut();
        } else {
          this.preview = this.plain();
        }
      },
      // plain is the preview without background removal: cropped to the
      // artwork if that box is checked and there is something to crop.
      plain() {
        return this.$refs.crop.checked && this.cropped ? this.cropped : this.original;
      },
      // findCrop works out, in the browser, what "Crop to the artwork" will
      // do to this file, so checking the box shows it straight away. It
      // follows the server's rule (designs.cropBox): everything at least 10%
      // opaque, plus a margin of 1% of the longer side, and no crop if under
      // 2% would come off both the width and the height. The server does the
      // real crop on the full-size file after upload.
      async findCrop() {
        const file = this.file;
        try {
          const img = await decoded(this.original);
          const longest = Math.max(img.naturalWidth, img.naturalHeight);
          if (!longest) return;
          // Small enough to scan quickly; SVGs are drawn up to this size.
          const scale = this.isSVG ? 1000 / longest : Math.min(1, 1000 / longest);
          const w = Math.max(1, Math.round(img.naturalWidth * scale)), h = Math.max(1, Math.round(img.naturalHeight * scale));
          const canvas = canvasOf(w, h);
          const ctx = canvas.getContext("2d", { willReadFrequently: true });
          ctx.drawImage(img, 0, 0, w, h);
          const alpha = ctx.getImageData(0, 0, w, h).data;
          let x0 = w, y0 = h, x1 = -1, y1 = -1;
          for (let y = 0; y < h; y++) {
            for (let x = 0; x < w; x++) {
              if (alpha[(y * w + x) * 4 + 3] < 26) continue;
              if (x < x0) x0 = x;
              if (x > x1) x1 = x;
              if (y < y0) y0 = y;
              if (y > y1) y1 = y;
            }
          }
          if (x1 < 0) return;
          const margin = Math.max(2, Math.ceil(0.01 * Math.max(x1 + 1 - x0, y1 + 1 - y0)));
          x0 = Math.max(0, x0 - margin);
          y0 = Math.max(0, y0 - margin);
          x1 = Math.min(w, x1 + 1 + margin);
          y1 = Math.min(h, y1 + 1 + margin);
          if (x1 - x0 > 0.98 * w && y1 - y0 > 0.98 * h) return;
          const out = canvasOf(x1 - x0, y1 - y0);
          out.getContext("2d").drawImage(canvas, x0, y0, out.width, out.height, 0, 0, out.width, out.height);
          const blob = await blobOf(out);
          if (!blob || file !== this.file) return;
          this.cropped = URL.createObjectURL(blob);
          if (this.preview === this.original) this.preview = this.plain();
        } catch (err) {
          // No crop preview (for example a file the browser can't draw); the
          // upload still crops on the server.
        }
      },
      // sized tells the stylesheet the picture's proportions, so its frame
      // (the dashed edge of the canvas) and the busy overlay fit it exactly.
      sized(e) {
        const img = e.target;
        if (img.naturalWidth && img.naturalHeight) img.parentElement.style.setProperty("--ratio", img.naturalWidth / img.naturalHeight);
      },
      // removeBackground asks the server for the subject's mask and shows
      // the cut-out. The picture itself is only stored when the form is
      // submitted.
      async removeBackground() {
        const mine = ++this.request;
        this.forgetMask();
        this.working = true;
        this.note = "Removing the background…";
        const body = new FormData();
        body.append("file", this.file);
        body.append("remove_background", "1");
        let message = "Couldn't reach the server. Check your connection and try again.";
        try {
          const res = await fetch("/upload/preview", { method: "POST", body, headers: { Accept: "application/json" } });
          if (mine !== this.request) return;
          if (res.ok) {
            const [mask, source] = await Promise.all([res.blob().then((b) => decoded(URL.createObjectURL(b))), this.picture()]);
            if (mine !== this.request) return;
            URL.revokeObjectURL(mask.src);
            pic.base = canvasOf(mask.naturalWidth, mask.naturalHeight);
            pic.base.getContext("2d").drawImage(mask, 0, 0);
            pic.mask = pic.base;
            pic.source = source;
            this.hasMask = true;
            await this.showCut();
            if (mine !== this.request) return;
            this.working = false;
            this.label = this.file.name;
            this.note = "Background removed. Check the edges; to bring back or remove parts, edit the cut-out.";
            return;
          }
          message = (await res.json().catch(() => ({}))).error || "The background couldn't be removed from this picture.";
        } catch (err) { /* keep the connection message */ }
        if (mine !== this.request) return;
        this.working = false;
        this.forgetMask();
        this.$refs.remove.checked = false;
        this.removing = false;
        this.preview = this.plain();
        this.note = message;
      },
      // showCut draws the cut-out through the mask in use, cropped if
      // that box is checked, and shows it.
      async showCut() {
        let out = cutOut(pic.source, pic.mask);
        const box = this.$refs.crop.checked && subjectBox(pic.mask);
        if (box) {
          const c = canvasOf(box.x1 - box.x, box.y1 - box.y);
          c.getContext("2d").drawImage(out, -box.x, -box.y);
          out = c;
        }
        const mask = pic.mask;
        const blob = await blobOf(out);
        if (!blob || mask !== pic.mask) return;
        if (this.cut) URL.revokeObjectURL(this.cut);
        this.cut = URL.createObjectURL(blob);
        this.preview = this.cut;
      },
      // forgetMask drops the cut-out's mask and any edits to it.
      forgetMask() {
        pic.base = pic.mask = pic.source = null;
        this.hasMask = false;
        this.edited = false;
        this.$refs.mask.value = "";
        if (this.$refs.editor.open) this.$refs.editor.close();
      },
      defaultNote() { return "Cropping trims empty space around the artwork. Removing the background is for photos and other PNG, JPEG or HEIC pictures: the subject is cut out and the cut line follows it."; },
      clearPreviews() {
        this.request++;
        this.working = false;
        this.forgetMask();
        if (this.original) URL.revokeObjectURL(this.original);
        if (this.cut) URL.revokeObjectURL(this.cut);
        if (this.cropped) URL.revokeObjectURL(this.cropped);
        this.original = this.cut = this.cropped = this.preview = "";
        this.converting = null;
        this.warning = "";
      },
      // reset empties the drop zone, for forms that are reused (the sheet
      // builder's upload dialog).
      reset() {
        this.clearPreviews();
        this.file = null;
        this.isSVG = false;
        const saved = rememberedRemove();
        if (saved !== null) this.$refs.remove.checked = saved;
        this.removing = this.$refs.remove.checked;
        this.label = "Drop a PNG, JPEG, HEIC or SVG here, or click to choose a file";
        this.note = this.defaultNote();
      },

      // The cut-out editor. The view shows the picture with the removed
      // parts tinted red (or just the cut-out, on the checkerboard), and
      // the brush paints a copy of the mask, which replaces the one in
      // use only with "Use this cut-out".
      openEditor() {
        if (!pic.mask) return;
        pic.work = copyOf(pic.mask);
        pic.strokes = [];
        pic.undone = [];
        this.edits = this.redos = 0;
        const view = this.$refs.view;
        view.width = pic.work.width;
        view.height = pic.work.height;
        this.$refs.editor.showModal();
        this.redraw();
      },
      redraw() {
        cancelAnimationFrame(pic.frame);
        pic.frame = requestAnimationFrame(() => {
          if (!pic.work) return;
          const view = this.$refs.view, ctx = view.getContext("2d");
          ctx.clearRect(0, 0, view.width, view.height);
          if (!this.$refs.tint.checked) {
            ctx.drawImage(cutOut(pic.source, pic.work), 0, 0);
            return;
          }
          ctx.drawImage(pic.source, 0, 0, view.width, view.height);
          const tint = canvasOf(view.width, view.height), t = tint.getContext("2d");
          t.fillStyle = "rgba(226, 46, 70, .5)";
          t.fillRect(0, 0, tint.width, tint.height);
          t.globalCompositeOperation = "destination-out";
          t.drawImage(pic.work, 0, 0);
          ctx.drawImage(tint, 0, 0);
        });
      },
      useKeep() { this.keep = true; },
      useErase() { this.keep = false; },
      setBrush() { this.moveCursor(null); },
      // at turns a pointer position into mask pixels, with the scale.
      at(e) {
        const r = this.$refs.view.getBoundingClientRect();
        const scale = pic.work.width / r.width;
        return { x: (e.clientX - r.left) * scale, y: (e.clientY - r.top) * scale, scale };
      },
      strokeStart(e) {
        if (!pic.work || (e.pointerType === "mouse" && e.button !== 0)) return;
        e.preventDefault();
        this.$refs.view.setPointerCapture(e.pointerId);
        const p = this.at(e);
        pic.stroke = { keep: this.keep, size: Number(this.$refs.brush.value) * p.scale, points: [[p.x, p.y]] };
        paint(pic.work, pic.stroke, 0);
        this.redraw();
      },
      strokeMove(e) {
        this.moveCursor(e);
        if (!pic.stroke) return;
        const p = this.at(e);
        pic.stroke.points.push([p.x, p.y]);
        paint(pic.work, pic.stroke, pic.stroke.points.length - 1);
        this.redraw();
      },
      strokeEnd() {
        if (!pic.stroke) return;
        pic.strokes.push(pic.stroke);
        pic.stroke = null;
        pic.undone = [];
        this.edits = pic.strokes.length;
        this.redos = 0;
      },
      // The round brush outline follows the pointer over the picture.
      moveCursor(e) {
        const cur = this.$refs.cursor;
        const size = Number(this.$refs.brush.value);
        cur.style.width = cur.style.height = size + "px";
        if (!e) return;
        const r = cur.parentElement.getBoundingClientRect();
        cur.style.left = e.clientX - r.left + "px";
        cur.style.top = e.clientY - r.top + "px";
        cur.hidden = e.pointerType === "touch";
      },
      hideCursor() { this.$refs.cursor.hidden = true; },
      // replay rebuilds the edited mask from where the dialog opened.
      replay() {
        pic.work = copyOf(pic.mask);
        for (const s of pic.strokes) {
          if (s.reset) pic.work = copyOf(pic.base);
          else paint(pic.work, s, 0);
        }
        this.edits = pic.strokes.length;
        this.redos = pic.undone.length;
        this.redraw();
      },
      undo() {
        if (!pic.strokes.length) return;
        pic.undone.push(pic.strokes.pop());
        this.replay();
      },
      redo() {
        if (!pic.undone.length) return;
        pic.strokes.push(pic.undone.pop());
        this.replay();
      },
      // startOver goes back to the model's cut-out, as a step that can be undone.
      startOver() {
        pic.strokes.push({ reset: true });
        pic.undone = [];
        this.replay();
      },
      editorKey(e) {
        const mod = e.ctrlKey || e.metaKey;
        if (mod && e.key.toLowerCase() === "z") {
          e.preventDefault();
          if (e.shiftKey) this.redo();
          else this.undo();
        } else if (mod && e.key.toLowerCase() === "y") {
          e.preventDefault();
          this.redo();
        } else if (e.key === "[" || e.key === "]") {
          const b = this.$refs.brush;
          b.value = Number(b.value) + (e.key === "]" ? 6 : -6);
          this.moveCursor(null);
        }
      },
      cancelEdit() {
        pic.work = pic.stroke = null;
        if (this.$refs.editor.open) this.$refs.editor.close();
      },
      // applyEdit uses the edited mask for the preview and the upload.
      async applyEdit() {
        const work = pic.work;
        if (!work) return;
        this.$refs.editor.close();
        pic.work = null;
        if (!pic.strokes.length) return;
        pic.mask = work;
        const atModel = pic.strokes.at(-1).reset;
        this.edited = !atModel;
        if (atModel) {
          pic.mask = pic.base;
          this.$refs.mask.value = "";
        } else {
          const blob = await blobOf(work);
          if (work !== pic.mask) return;
          const files = new DataTransfer();
          files.items.add(new File([blob], "mask.png", { type: "image/png" }));
          this.$refs.mask.files = files.files;
        }
        this.note = this.edited ? "Using your edited cut-out." : "Background removed. Check the edges; to bring back or remove parts, edit the cut-out.";
        await this.showCut();
      },
    };
  });

  // Cut line preview on the design page. The cut lines for every offset
  // load once, the first time the preview is switched on.
  // Preset cut shapes around a w × h mm canvas whose top-left corner is at
  // ox, oy: the same shapes cutline.PresetPath makes for the export. radius
  // is how far the artwork reaches from the canvas center, as a share of
  // its width. Shared with the sheet builder.
  window.CutShapes = {
    // A negative offset shrinks the shape inside the canvas (the inner edge
    // of a wide outline); a shape shrunk to nothing gives "".
    path(shape, w, h, radius, off, ox = 0, oy = 0) {
      const cx = ox + w / 2, cy = oy + h / 2;
      if (shape === "circle") {
        const r = radius * w + off;
        if (r <= 0) return "";
        return `M${cx + r} ${cy}A${r} ${r} 0 1 1 ${cx - r} ${cy}A${r} ${r} 0 1 1 ${cx + r} ${cy}Z`;
      }
      const [W, H] = this.box(shape, w, h, radius, off);
      if (W <= 0 || H <= 0) return "";
      const x = cx - W / 2, y = cy - H / 2;
      const r = Math.max(0, Math.min(3 + off, Math.min(W, H) / 2)); // cutline.CornerRadiusMM
      return `M${x + r} ${y}H${x + W - r}A${r} ${r} 0 0 1 ${x + W} ${y + r}V${y + H - r}A${r} ${r} 0 0 1 ${x + W - r} ${y + H}` +
        `H${x + r}A${r} ${r} 0 0 1 ${x} ${y + H - r}V${y + r}A${r} ${r} 0 0 1 ${x + r} ${y}Z`;
    },
    // The size of the box that holds the shape.
    box(shape, w, h, radius, off) {
      if (shape === "circle") return [2 * (radius * w + off), 2 * (radius * w + off)];
      if (shape === "square") return [Math.max(w, h) + 2 * off, Math.max(w, h) + 2 * off];
      return [w + 2 * off, h + 2 * off];
    },
  };

  // The cut line over a design's preview. It is shown from the start.
  Alpine.data("cutPreview", () => ({
    show: true,
    offset: 2,
    lines: null,
    saveNote: "",
    saveTimer: 0,
    touched: false, // the slider has been moved on this visit
    shape: "", // a preset cut shape, or "" to follow the artwork
    shapeTouched: false,
    init() {
      this.offset = Number(this.$root.dataset.offset) || 0;
      this.shape = this.$root.dataset.shape || "";
      this.$watch("shape", () => {
        this.shapeTouched = true;
        if (this.$root.dataset.saveShape) this.saveShape();
      });
      this.$watch("show", (on) => { if (on && !this.lines) this.load(); });
      this.$watch("offset", () => { this.touched = true; });
      this.load();
      // The owner's choice is saved as the slider settles. For everyone
      // else the slider only changes the preview.
      if (this.$root.dataset.save) {
        this.saveNote = "This cut line is saved with the sticker.";
        this.$watch("offset", () => {
          clearTimeout(this.saveTimer);
          this.saveNote = "Saving this offset…";
          this.saveTimer = setTimeout(() => this.save(), 400);
        });
      }
    },
    async save() {
      const body = new URLSearchParams({ offset_mm: String(this.offset) });
      try {
        const res = await fetch(this.$root.dataset.save, { method: "POST", body, headers: { Accept: "application/json" } });
        this.saveNote = res.ok ? "Saved. Stickers added to a sheet start with this offset." : "Couldn't save this offset. Try again.";
      } catch (e) {
        this.saveNote = "Couldn't save the offset. Check your connection.";
      }
    },
    async saveShape() {
      this.saveNote = "Saving this shape…";
      const body = new URLSearchParams({ shape: this.shape || "follow" });
      try {
        const res = await fetch(this.$root.dataset.saveShape, { method: "POST", body, headers: { Accept: "application/json" } });
        this.saveNote = res.ok ? "Saved. Stickers added to a sheet start with this shape." : "Couldn't save this shape. Try again.";
      } catch (e) {
        this.saveNote = "Couldn't save the shape. Check your connection.";
      }
    },
    async load() {
      try {
        const res = await fetch(this.$root.dataset.src, { headers: { Accept: "application/json" } });
        if (res.ok) this.lines = (await res.json()).lines;
      } catch (e) {
        // The preview stays without a cut line; switching it on again retries.
      }
    },
    get line() {
      if (!this.lines) return null;
      return this.lines.find((l) => Math.abs(l.offset_mm - this.offset) < 1e-6) || null;
    },
    get hidden() { return !this.show; },
    // The offset "Add to sheet" sends: the one being previewed if the slider
    // was moved, otherwise nothing, so the design's own offset is used.
    get chosenOffset() { return this.touched ? String(this.offset) : ""; },
    // Likewise the shape: "follow" says the visitor chose to follow the
    // artwork where the maker's default is a preset.
    get chosenShape() { return this.shapeTouched ? (this.shape || "follow") : ""; },
    get canvas() {
      const d = this.$root.dataset;
      return [Number(d.w), Number(d.h), Number(d.radius)];
    },
    get path() {
      if (this.shape) return window.CutShapes.path(this.shape, ...this.canvas, Number(this.offset));
      return this.line ? this.line.path : "";
    },
    get offsetLabel() { return Number(this.offset).toFixed(1) + " mm"; },
    get sizeLabel() {
      const mm = (v) => String(Math.round(v * 10) / 10);
      if (this.shape) {
        const [w, h] = window.CutShapes.box(this.shape, ...this.canvas, Number(this.offset));
        return "Sticker with cut line: " + mm(w) + " × " + mm(h) + " mm";
      }
      const l = this.line;
      if (!l) return "Loading cut line…";
      return "Sticker with cut line: " + mm(l.bounds[2]) + " × " + mm(l.bounds[3]) + " mm";
    },
  }));

  // Asks before submitting a form that can't be undone. The answer button
  // says what the form's own button says.
  Alpine.data("confirmSubmit", () => ({
    check(e) {
      e.preventDefault();
      const form = this.$el;
      const button = form.querySelector("button[type=submit], button:not([type])");
      const yes = (button && button.textContent.trim()) || "OK";
      window.sbAsk(form.dataset.message, { yes, danger: true }).then((ok) => {
        if (ok) form.submit();
      });
    },
  }));

  const themes = ["system", "light", "dark"];

  Alpine.data("theme", () => ({
    mode: document.documentElement.dataset.theme || "system",
    get label() { return "Theme: " + this.mode; },
    cycle() {
      this.mode = themes[(themes.indexOf(this.mode) + 1) % themes.length];
      const root = document.documentElement;
      try {
        if (this.mode === "system") {
          delete root.dataset.theme;
          localStorage.removeItem("theme");
        } else {
          root.dataset.theme = this.mode;
          localStorage.setItem("theme", this.mode);
        }
      } catch (e) {}
    },
  }));
});
