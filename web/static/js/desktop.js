// The desktop app's window-wide conveniences: drop a picture anywhere, or
// paste one, to start a sticker with it; ⌘F (or /) to search. Loaded only
// in the desktop app. Dropped and pasted pictures go through the same
// route as pictures shared from a phone (POST /share), which keeps the
// picture and opens the upload form with it.
(() => {
  "use strict";
  const IMAGE = /^image\/(png|jpeg|heic|heif|svg\+xml)$/;
  const EXT = /\.(png|jpe?g|heic|heif|svg)$/i;
  const isPicture = (f) => f && (IMAGE.test(f.type) || EXT.test(f.name || ""));
  // The builder and the print page have their own uploads and drags.
  const busyPage = () => !!document.querySelector(".builder, .cutpage");
  const typing = (el) => !!(el && el.closest && el.closest("input, textarea, select, [contenteditable]"));

  async function startSticker(file) {
    const veil = document.getElementById("drop-veil");
    if (veil) {
      veil.querySelector("p").textContent = "Opening " + (file.name || "the picture") + "…";
      veil.hidden = false;
    }
    const form = new FormData();
    form.append("file", file, file.name || "Pasted picture.png");
    try {
      const res = await fetch("/share", { method: "POST", body: form });
      location.href = res.url || "/upload";
    } catch (e) {
      if (veil) veil.hidden = true;
      window.sbTell("The picture couldn't be opened: " + e.message);
    }
  }

  // ---- Drop ----
  let depth = 0; // dragenter and dragleave fire for every child
  const carriesFiles = (e) => e.dataTransfer && Array.from(e.dataTransfer.types || []).includes("Files");
  const showVeil = (on) => {
    const veil = document.getElementById("drop-veil");
    if (veil) veil.hidden = !on;
  };
  // The upload form's own drop area takes drops itself.
  const ownDropArea = (e) => !!(e.target.closest && e.target.closest(".upload-file"));

  document.addEventListener("dragenter", (e) => {
    if (!carriesFiles(e) || busyPage() || ownDropArea(e)) return;
    depth++;
    showVeil(true);
  });
  document.addEventListener("dragleave", (e) => {
    if (!carriesFiles(e) || busyPage()) return;
    depth = Math.max(0, depth - 1);
    if (!depth) showVeil(false);
  });
  document.addEventListener("dragover", (e) => {
    if (!carriesFiles(e) || busyPage() || ownDropArea(e)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "copy";
  });
  document.addEventListener("drop", (e) => {
    if (!carriesFiles(e) || busyPage() || ownDropArea(e)) return;
    e.preventDefault();
    depth = 0;
    const file = Array.from(e.dataTransfer.files).find(isPicture);
    if (!file) {
      showVeil(false);
      window.sbTell("Stickerbed takes PNG, JPEG, HEIC and SVG pictures.");
      return;
    }
    startSticker(file);
  });

  // ---- Paste ----
  document.addEventListener("paste", (e) => {
    if (busyPage() || typing(document.activeElement) || !e.clipboardData) return;
    const file = Array.from(e.clipboardData.files || []).find(isPicture);
    if (!file) return;
    e.preventDefault();
    startSticker(file);
  });

  // ---- Search ----
  document.addEventListener("keydown", (e) => {
    const search = document.getElementById("app-search");
    if (!search) return;
    const find = (e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "f";
    const slash = e.key === "/" && !e.metaKey && !e.ctrlKey && !typing(document.activeElement);
    if (!find && !slash) return;
    e.preventDefault();
    search.focus();
    search.select();
  });

  // ---- A newer release ----
  // The app asks GitHub at most once a day; the sidebar asks the app on
  // every page and shows the notice until "Not now" for that version.
  const notice = document.getElementById("app-update");
  if (notice) {
    const later = (v) => { try { return localStorage.getItem("sb-update-later") === v; } catch (e) { return false; } };
    fetch("/desktop/update").then((r) => (r.status === 200 ? r.json() : null)).then((rel) => {
      if (!rel || later(rel.version)) return;
      notice.querySelector("b").textContent = rel.version;
      notice.hidden = false;
      // The Mac app installs it itself; elsewhere Download opens the page.
      const install = notice.querySelector(".app-update-install");
      if (rel.install) {
        install.hidden = false;
        notice.querySelector("form").hidden = true;
        install.addEventListener("click", async () => {
          install.disabled = true;
          install.textContent = "Updating…";
          notice.querySelector("p").textContent = "Downloading Stickerbed " + rel.version + "… It restarts by itself when it's done.";
          try {
            const res = await fetch("/desktop/update/install", { method: "POST" });
            if (res.status === 202) {
              notice.querySelector("p").textContent = "Restarting…";
              return;
            }
            throw new Error(await res.text());
          } catch (e) {
            install.disabled = false;
            install.textContent = "Update";
            notice.querySelector("p").innerHTML = "";
            notice.querySelector("p").append("Stickerbed ", Object.assign(document.createElement("b"), { textContent: rel.version }), " is out.");
            notice.querySelector("form").hidden = false;
            window.sbTell("Stickerbed couldn't update: " + e.message.trim() + " You can download it instead.");
          }
        });
      }
      notice.querySelector(".app-update-later").addEventListener("click", () => {
        try { localStorage.setItem("sb-update-later", rel.version); } catch (e) { /* private window */ }
        notice.hidden = true;
      });
    }).catch(() => {});
  }
})();
