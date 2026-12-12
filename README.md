# Stickerbed

Make stickers with cut lines, lay them out on sheets, and print and cut them on a Silhouette (or get files ready for Cricut Design Space). Stickerbed runs on your own computer as a Mac app or in your browser, with everything kept on that computer.

This is the open-source core of Stickerbed, licensed under the GNU Affero General Public License, version 3 (see `LICENSE`). The website at stickerbed.com is built on it.

![A sticker sheet in the builder: twelve stickers, each with a dashed cut line around it](docs/screenshots/builder.png)

| | |
|---|---|
| ![The sticker library, with category filters](docs/screenshots/stickers.png) | ![A sticker's page, showing its cut line with an offset slider](docs/screenshots/sticker.png) |
| Your stickers, each with a cut line made automatically. | Every sticker's cut line, at any offset, following the artwork or a preset shape. |
| ![The print and cut page: the sheet on Letter paper with registration marks, on the cutting mat](docs/screenshots/print-and-cut.png) | ![The sheet builder in dark mode](docs/screenshots/builder-dark.png) |
| Print with registration marks, then cut on a Silhouette straight from the app. | Light and dark, following your system. |

## Which cutters it works with

**Silhouette machines are supported natively.** Stickerbed prints the sheet with Silhouette's registration marks, then drives the cutter itself over USB: no Silhouette Studio and no file juggling. It speaks the cutter's own command language (GPGL), from the Mac app or from Chrome (WebUSB).

**Cricut machines get everything ready; you cut in Design Space.** Cricut machines only accept encrypted commands from Cricut's own software, so no other app can drive one. Stickerbed exports a 300 DPI PNG sized to Cricut's Print Then Cut limit, with each sticker filled out to its cut line, and tells you the width to type in.

| Machine | Print with marks | Cut from Stickerbed | Files for the machine's own software | Status |
|---|:-:|:-:|:-:|---|
| Silhouette Cameo 4 Pro | ✅ | ✅ | ✅ PNG, SVG | Tested |
| Silhouette Cameo 4, Cameo 4 Plus | ✅ | ✅ | ✅ PNG, SVG | Should work (same commands), untested |
| Silhouette Cameo 5, Cameo 5 Plus | ✅ | ✅ | ✅ PNG, SVG | Should work (same commands), untested |
| Silhouette Cameo Pro MK-II | ✅ | ✅ | ✅ PNG, SVG | Should work (same commands), untested |
| Silhouette Portrait 3, Portrait 4 | ✅ | ✅ | ✅ PNG, SVG | Should work (same commands), untested |
| Silhouette Cameo 3 and older | ✅ | ❌ | ✅ PNG, SVG | Not yet: different setup commands; use Silhouette Studio |
| Cricut Maker, Explore Air 2 and 3, Joy Xtra | ✅ by Design Space | ❌ | ✅ PNG | Files only: Cricut lets no other software cut |
| G-code plotters, drag-knife cutters and lasers (GRBL or Marlin, through LightBurn, Inkscape and the like) | ⚠️ your own | ❌ | ✅ SVG, cut lines on their own layer | Untested: the SVG should import; lining the cut up with the print is up to your setup |
| Other vinyl cutters with software that imports SVG | ⚠️ your own | ❌ | ✅ SVG | Untested |

"Should work" models take the same commands as the tested Cameo 4 Pro: the app lets them cut and says they're untested. Any other machine is refused rather than sent commands it might misread. If you cut on one of the untested machines, an issue saying how it went is very welcome.

## Getting it

Stickerbed runs on your own computer: one person, no account, nothing in the cloud. Download it from the [latest release](https://github.com/marcrleonard/StickerBed/releases/latest):

- **Mac with Apple silicon** (M1 or newer, macOS 14 or newer): [Stickerbed-macos-arm64.zip](https://github.com/marcrleonard/StickerBed/releases/latest/download/Stickerbed-macos-arm64.zip). Unzip it and drag Stickerbed to Applications. It has everything it needs inside, including its own database. Apple hasn't notarized it yet, so the first time you open it macOS says it can't check it: open **System Settings → Privacy & Security**, scroll down and click **Open Anyway**. You only do this once.
- **Linux:** [x86-64](https://github.com/marcrleonard/StickerBed/releases/latest/download/stickerbed-linux-amd64.tar.gz) or [ARM](https://github.com/marcrleonard/StickerBed/releases/latest/download/stickerbed-linux-arm64.tar.gz). Unpack it and run `./stickerbed` as yourself, not root. It opens Stickerbed in your web browser; use Chrome or Edge to cut on a Silhouette. Background removal is only in the Mac app.

**Updates:** once a day the app asks GitHub whether a newer version is out, and if so says so in the sidebar; **Check for Updates…** in the Stickerbed menu asks right away. In the Mac app, **Update** downloads the new version, checks it's signed by Stickerbed's release key, puts it in place of the old one and restarts; nothing is installed until you say so. Your stickers and sheets live outside the app and stay as they are. For the app to replace itself it has to be able to write to the folder it's in (Applications is fine for an admin account) and be opened from there, not straight from Downloads. Elsewhere, **Download** opens the release page. The check sends GitHub nothing but the app's version. To turn it off, start the app with `STICKERBED_NO_UPDATE_CHECK=1`.

**To build it yourself** you need Go 1.26 or newer ([go.dev/dl](https://go.dev/dl/)) and, on a Mac, Xcode's command line tools (`xcode-select --install`):

```bash
git clone https://github.com/marcrleonard/StickerBed
cd StickerBed
make mac-app      # dist/Stickerbed.app, on a Mac with Apple silicon
make desktop      # anywhere else: runs it in your browser
```

## Using it

A sidebar on the left has (search, Stickers, Sheets, Test sheets, Add sticker, New sheet, then Settings, the theme and Quit), and shrinks to icons in a narrow window. Stickerbed loads nothing from the internet. Drop a picture anywhere in the window, or paste one with ⌘V, to make a sticker of it; ⌘F or / jumps to search.

The Mac app's menu bar has Settings… (⌘,), New Sheet (⌘N), Add Sticker… (⌘U), Stickers, Sheets and Test Sheets (⌘1 to ⌘3), Find (⌘F), zoom, full screen, and Open in Browser, Show Data Folder and Show Print PDFs. ⌘Q or closing the window quits. In the browser, quit with **Quit Stickerbed** at the bottom of the sidebar.

To cut, open a sheet, choose **Print and cut…**, then **Lay out and cut**. The page walks you through printing with registration marks, loading the mat and cutting. New paper? Cut a **test sheet** first (in the sidebar) to find the force and depth that cut cleanly, and save them as a material.

### Your stickers and backups

Everything is kept in one folder: `~/Library/Application Support/Stickerbed` on a Mac, `~/.local/share/Stickerbed` on Linux. To back up or move your stickers, quit the app and copy the whole folder. **Show Data Folder** in the Mac app's menu opens it.

## For developers

Everything below is about how Stickerbed is built.

### Running from source

The program is one Go binary, `cmd/stickerbed`, which runs the same site three ways:

- **`make desktop`** runs `stickerbed desktop`: the site in your default browser (macOS or Linux, not as root). Plain Go, no C compiler. Opening it again while it runs just opens the browser on it. Cutting works through WebUSB in Chrome; background removal is left out.
- **`make app`** runs `stickerbed app` in its own window, from source, with the window's USB link to the cutter (a Mac). The quick loop while working on the app. Background removal is left out.
- **`make mac-app`** builds `dist/Stickerbed.app`, the app people use, with everything bundled.

`stickerbed app`'s window is Wails v3 on the system's web view (WKWebView), with a Dock icon and a menu bar. Either way the app starts its own Postgres, keeps uploads and exports in its data folder, and serves the site on `localhost` only.

To try the cutting pages without a cutter, start the app with `STICKERBED_FAKE_CUTTER=1`: a pretend Cameo 4 Pro answers like a real one and cuts nothing.

### Building

Building needs Go and, for the `usb` and `onnx` tags, a C compiler (on a Mac, Xcode's command line tools). No Homebrew, no pkg-config, no ImageMagick. What makes that work:

- **Image work is Go**, in process: PNG and JPEG through the standard library, resizing through `golang.org/x/image`, WebP thumbnails through `gen2brain/webp` (libwebp translated to Go) and iPhone HEIC photos through `gen2brain/h265` (a pure-Go HEVC decoder). SVGs are drawn by resvg compiled to WebAssembly (`svgrender`).
- **libusb is built from its source** (`cutterusb/internal/libusb`, libusb 1.0.29, LGPL-2.1) by cgo with the `usb` build tag, on macOS and Linux. It needs a C compiler and nothing installed.
- **Postgres** is downloaded the first time the app runs (or bundled into the Mac app).
- **ONNX Runtime**, for background removal, is the one prebuilt library. `make mac-app` downloads Microsoft's (from its NuGet package, about 180 MB, once, into `~/Library/Caches/stickerbed-build`) and checks it against the SHA-256 in `deploy/macos/build-app.sh`, as it does the Postgres it bundles. Builds without the `onnx` tag (`make desktop`, `make app`) leave background removal out.

`make mac-app` builds with the tags `wails usb onnx` and makes an app that needs nothing installed:

| What | Where in the app |
|---|---|
| The program | `Contents/MacOS/Stickerbed` |
| ONNX Runtime | `Contents/Frameworks` (the program's rpath points there) |
| Postgres, the icon (drawn by `stickerbed svg-png`), licenses | `Contents/Resources` |

The script ends by running `Stickerbed tools-check` inside the finished app (a PNG, a WebP thumbnail, a JPEG, a HEIC photo, background removal, an SVG with text, a sheet with a picture and text, and a print PDF) with a bare environment and `DYLD_PRINT_LIBRARIES=1`, and fails if a check fails or the app loads any library from outside itself and macOS. `stickerbed tools-check` works outside the app too.

The app is signed ad hoc, not with a Developer ID, and isn't notarized, so a downloaded copy opens only after **Open Anyway** in System Settings → Privacy & Security. A Developer ID ($99 a year) and notarization would remove that step (not set up).

### Making a release

On a Mac with Apple silicon, from a clean checkout of the new tag (`git describe --tags` prints it):

```bash
make mac-app
mkdir -p dist/release && cd dist/release
ditto -c -k --sequesterRsrc --keepParent ../Stickerbed.app Stickerbed-macos-arm64.zip
(cd ../.. && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(git describe --tags)" -o dist/release/stickerbed ./cmd/stickerbed) && tar -czf stickerbed-linux-amd64.tar.gz stickerbed
(cd ../.. && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(git describe --tags)" -o dist/release/stickerbed ./cmd/stickerbed) && tar -czf stickerbed-linux-arm64.tar.gz stickerbed
rm stickerbed && shasum -a 256 *.zip *.tar.gz > SHA256SUMS
(cd ../.. && go run ./cmd/releasesign sign dist/release/SHA256SUMS)
gh release create vX.Y.Z Stickerbed-macos-arm64.zip stickerbed-linux-*.tar.gz SHA256SUMS SHA256SUMS.sig
```

Add the release to `CHANGELOG.md` first. Keep the file names: the README and the website link to `releases/latest/download/<name>`. The tag must be `vX.Y.Z`: the builds carry it as their version (`-X main.version`, which `build-app.sh` sets from `git describe`), and copies already out there compare it with theirs to say an update is out (package `update`). A build without a version (`go run`, `make desktop`) never checks. `STICKERBED_UPDATE_URL` points the check at another address, for trying the notice against a test server that answers like GitHub's `releases/latest`.

**The release key.** The Mac app installs an update only if `SHA256SUMS.sig` is the release key's signature of `SHA256SUMS`, the zip matches its line there, and the app inside says it's the tagged version (`update/install.go`). The private key is in `~/.config/stickerbed/release.key` on the maintainer's Mac (made once with `go run ./cmd/releasesign keygen`; its public half is in `update/key.go`). Keep a copy somewhere safe: without it, copies already out there can't update themselves, only be replaced by hand. A release without the `.sig` still shows the notice, but **Update** says it can't install it.

Build tags: `wails` adds `stickerbed app` (without it the command says how to get it), `usb` adds the USB link to the cutter (without it the app's window can't cut; Chrome still can, through WebUSB), `onnx` adds background removal.

### What the window does differently

The window is Safari's engine, which can't do three things the site relies on in Chrome. The app does them instead:

| | In a browser | In the app's window |
|---|---|---|
| Cutting on a Silhouette | WebUSB, straight from the page | The page sends the same bytes to the app (`POST /desktop/cutter/open`, `write`, `read`, `close`), which passes them to the cutter over libusb (`cutterusb`). The app opens the first Silhouette it finds; there's no device picker. |
| Printing | The browser's print dialog, with the page's paper size and no margins | The page is turned into a PDF at exactly the paper's size (`POST /desktop/print`, drawn at 600 DPI by `svgrender`) and opened in Preview; print it at 100% (Actual Size). The PDFs are kept in `prints/` (the newest 20). |
| Downloads | The browser saves them | A download the window navigates to opens the Save dialog; the page stays put. |

The window also shows nothing for `confirm()` and `alert()`, so the pages never use them: questions (such as "Delete this sticker?") and messages appear in the page's own dialog (`sbAsk` and `sbTell` in `app.js`), in browsers too.

`silhouette.js` picks the route: WebUSB when the page has it, otherwise the app's. So `stickerbed desktop` in Chrome uses WebUSB, and in Safari or Firefox it uses the app's USB when that build has it.

### Where things live

| What | Where |
|---|---|
| Everything (`STICKERBED_DATA` overrides it) | `~/Library/Application Support/Stickerbed` on a Mac, `~/.local/share/Stickerbed` on Linux |
| Stickers, thumbnails and exports | `files/`, laid out as "Storage layout" says |
| The database | `postgres/data`, Postgres 17, with its log in `postgres/postgres.log` and a generated password in `postgres/password` |
| Print PDFs | `prints/` |
| The app's log | `stickerbed.log` |
| The account's handle | `handle`, chosen once from your computer's user name |

The app listens on port 47827 when it's free (another one otherwise) and remembers it, so an open tab keeps working after a restart. `stickerbed desktop --no-browser` prints the address instead of opening it. It's one person's library: there is no home page (it opens on your stickers), no sign-in and nothing that only makes sense with many people; those are the website's, which builds on this code (see "Extending"). Because every browser that reaches the app is signed in, it refuses requests for any host name but `localhost`, `127.0.0.1` and `[::1]` on its port (a guard against DNS rebinding), and refuses cross-site posts, so another site can't drive the cutter either.

### Developing

You need Go 1.26 or newer (older `go` commands download it themselves). `make desktop` is the quickest loop: templates, CSS and scripts under `web/` show up on refresh; restart for Go changes.

#### Tests

```bash
go test ./...
```

Tests that need something that isn't there skip themselves. The database tests need a Postgres to use (they migrate it and clean up what they make):

```bash
TEST_DATABASE_URL="postgres://user:password@localhost:5432/stickerbed_test?sslmode=disable" go test ./...
```

Background removal tests need the `onnx` build tag and ONNX Runtime; the rest of the image tests need nothing installed and draw their own test pictures (`internal/testpics`). Stored files go in a folder under the system's temporary directory.

#### Database queries (sqlc)

SQL lives in `database/queries/*.sql`, one file per area. [sqlc](https://sqlc.dev) reads those and the migrations and generates typed Go in `database/dbq`, which is committed. The domain stores (`users`, `designs`, `sheets`, `jobs`, `export`) wrap the generated code, so the rest of the app never sees it.

After adding or changing a query or a migration, regenerate:

```bash
make sqlc
```

To check that the generated code is current and every query matches the schema (worth running in CI):

```bash
make sqlc-check
```

Both run sqlc from its Docker image (pinned in the Makefile), so nothing needs installing. One query is hand-written on purpose: design browsing, whose filters and sort change per request. It's in the designs package with a comment saying why.

#### Migrations

The schema lives in `database/migrations` and is embedded in the binary, as [goose](https://github.com/pressly/goose) SQL files with `-- +goose Up` and `-- +goose Down` sections.

Production data is kept, so **never edit a migration that has been deployed**. Make each schema change a new numbered file after the last one, such as `00003_add_something.sql`, with a `-- +goose Down` section that undoes it, then run `make sqlc`. `00001_schema.sql` is the schema as it stood when the site stopped being wiped on schema changes (October 21, 2026). Migrations run before the new code starts, so while a deploy is rolling out the old code runs against the new schema: add things (tables, nullable columns, wider checks) in one deploy and remove what the old code still uses in a later one.

The desktop app applies them when it starts. `stickerbed migrate up|down|status` runs them against `DATABASE_URL`:

```bash
DATABASE_URL=postgres://… go run ./cmd/stickerbed migrate status
```

Anything built on the core shares this schema; its own tables go in its own migrations, with goose's version table under another name, so the two histories never collide.

### Layout

```
cmd/stickerbed/        the program: `app` (its window, build tag "wails"), `desktop` (in the browser), `tools-check`, `tools-env`, `svg-png`, `migrate`
app/                   puts the core together and runs it: database, files, services, web server, background jobs
web/                   routes, middleware, templates and static files, and the extension API (extension.go)
desktop/               the desktop app: data folder, single-copy lock, built-in Postgres, opening the browser
cutterusb/             the desktop app's USB link to a Silhouette (libusb built from source, build tag "usb"), and a pretend cutter
auth/                  sessions
config/                settings, from the environment or the desktop app's own
database/              Postgres pool, embedded migrations, SQL queries and sqlc-generated code (dbq)
users/                 accounts
designs/               upload checks, SVG sanitizing, the processing job, listing and search
cutline/               cut-line geometry: masks, offsets, tracing, smoothing
sheets/                the sheet area, placing and auto-arrange, saved sheets
export/                sheet export: print PNG, layered SVG and cut lines
cutsettings/           saved materials (force, speed, depth) from test sheets
shares/                pictures waiting to be uploaded (dropped, pasted or shared in)
jobs/                  Postgres-backed background job queue
processing/            image work in Go: decode, resize, WebP thumbnails, HEIC photos, SVG drawing (through svgrender), background removal
svgrender/             pure-Go SVG drawing: resvg built to WebAssembly (resvg-wasm/, build.sh) run with wazero, fonts embedded
bgremove/              the U²-Netp model and its ONNX Runtime bindings (cgo, build tag "onnx")
internal/testpics/     small pictures drawn in Go for the tests
storage/               stored files (a folder, or anything implementing storage.Files)
deploy/macos/          builds Stickerbed.app (`make mac-app`)
```

### Extending

The core is one person's library. `web.Extension` (in `web/extension.go`) lets other code add to it without the core knowing: routes (replacing one of the core's by registering the same pattern), templates laid over the core's (the core's pages leave named `{{block}}`s to fill), static files, template functions, middleware that can change who a request acts as (`auth.WithUserID`), page data, titles and search-engine metadata for any page (`Page`), the sheet builder's sticker tabs (`PickerTabs`), Content-Security-Policy sources and cross-site posts. `app.Run` takes extensions with `Options.Extensions`, given the running core's services (`app.App`), and `designs.Service.OnDownload` hears of every download. The core sends people who aren't signed in to `/signin`, which an extension that signs people in serves. `web/extension_test.go` shows each part.

### Sheets

- Start a sheet with **New sheet** on the Sheets page, or with **Add to sheet** on any sticker. Sheets save automatically.
- **A sheet is the size you choose**: **Size**, in the panel the **Sheet** button on the tool rail opens (the right-hand panel is only for the selected sticker), offers 3 × 4 in, 4 × 6 in, A6, 5 × 7 in, A5, 5.5 × 8.5 in and 6.75 × 9.25 in (the largest, and what a new sheet starts at), or any width and height from 50 mm a side up to 171.45 × 234.95 mm, either way up; **Turn** swaps them. The largest is Cricut's Print Then Cut limit, which also fits inside Silhouette's marks on Letter and A4. Stickers can go anywhere on the sheet, corners included: fitting the sheet and its registration marks on the paper happens when it's printed (see "Cutting on a Silhouette from the browser"). The size is kept in the sheet's layout JSON; sheets saved before sizes existed are the largest. The presets and limits are in `sheets/area.go`.
- **Drag stickers** to place them (mouse or touch), or nudge the selected one with the arrow keys (Shift for 10 mm). New stickers go in the first free spot; **Arrange** on the tool rail opens a panel in three parts: move the selected sticker to an edge or the middle of the sheet; **Arrange all**, which re-packs every sticker at its size with 2 mm between cut lines, each row lined up left, center or right; and **Fill the sheet**, which first resizes them all by one amount, as large as still fits, then packs them centered. Changing a sheet with stickers on it to a new size first asks what to do with them: **Fit the layout** (keeps the arrangement, shrunk or grown and centered; offsets and the 2 mm gaps stay the same), **Fill the sheet**, **Keep their sizes and arrange**, **Leave them as they are**, or Cancel. A typed size is used with **Use this size** or Enter. Anything without room is listed below the sheet.
- Stickers whose cut lines are too close together or go past the edge (for example after making the sheet smaller) are outlined in red. **The grey space around the sheet is a pasteboard:** a sticker dragged wholly off the sheet is parked there, faded, counted in the status line, and left out of downloads and cutting; Arrange and Fill bring parked stickers back. The export leaves out anything past the edge or parked.
- Click a sticker to resize, rotate or remove it, or give it its **own cut line offset**; otherwise it uses the sheet's. **Add text** makes a text sticker with a choice of font and color.
- **Enlarged pictures are flagged.** A PNG or JPEG (HEIC photos become JPEGs) prints at full quality up to its pixel width at the export's 300 DPI: an 800 px picture up to 67.7 mm. The selected sticker's panel says how big that is and what share of it the sticker is; past 100% the note turns yellow ("may look soft", with the ppi it prints at) and past 200% red ("will look blurry"), the sticker gets a small "!" on its corner, and the status line counts them. It's a warning, not a problem: the sheet still downloads. SVGs and text are sharp at any size and never flagged. The print-and-cut page does the same per sheet, multiplying by the sheet's scale, from the `raster` list each export writes to `cuts.json`.
- **Undo and redo** (the buttons, or Ctrl/⌘+Z and Ctrl/⌘+Shift+Z) step back and forward through changes to the stickers, the cut line offset and the sheet's size, for as long as the page stays open. **Duplicate** (the button, or Ctrl/⌘+D) copies the selected sticker with all its settings into the first free spot.
- **Add a new sticker** in the builder uses the same form as the Add a sticker page; once processed, the sticker joins your library and lands on the sheet.
- **Settings** saves a default cut line offset for new sheets.
- The Silhouette print areas the marks have to fit inside come from Silhouette Studio's default registration marks and still need checking on a real machine.

### Printing and cutting a sheet

**Print and cut…** prepares two files. It is in the builder. The dialog asks which cutter you have only to show the right steps; the files are the same. It opens on **Silhouette** unless the browser remembers Cricut (the choice is kept in `localStorage`).

- **Silhouette:** the main path is **Lay out and cut**, which opens the cutting page (below), and a strip offers a test sheet for new paper. The downloads and three short Silhouette Studio steps are under **Use Silhouette Studio instead**.
- **Cricut:** one **Download PNG** and three numbered steps, with the width to type in and a **Copy** button for it. The SVG isn't offered there, since Design Space can't use it. A line offers the Silhouette tab to people who have one too.

- **A PNG** (300 DPI, the size of the sheet area). Each sticker is filled white out to its cut line on a transparent background, so the cutter's own software cuts along the transparency. It works in Cricut Design Space and the free Silhouette Studio. The file name includes the exact size.
- **An SVG** with the artwork and the cut lines on separate layers, for Silhouette Studio Designer Edition, Inkscape and other editors. Cricut Design Space can't import images inside SVGs, so use the PNG there.

Cricut Design Space:
1. Upload → Upload Image → pick the PNG. Don't remove anything; choose Apply & Continue, then **Flat Graphic**.
2. Select the image and set its width to the size in the file name (6.75 in for Letter and A4). Design Space doesn't always read the size saved in the file.
3. Make It. Design Space adds its own sensor marks.

Silhouette Studio:
1. Page Setup: Letter or A4, Registration Marks on with the default settings.
2. Open the PNG; cut lines are traced automatically (or use Trace → Trace Outer Edge).
3. Set its size to the size in the file name and its position to 0.625 in from the left and top, inside the marks. Print, then cut.

Neither export adds registration marks: both apps print their own.

### Cut lines

- Each design gets a cut line at every offset from 0 to 5 mm (0.5 mm steps) when it's processed. The design page shows it with **Show cut line** and an offset slider (default 2 mm).
- Artwork with a transparent background is traced: holes are filled so only the outside edge is cut, specks under 1 mm² are ignored, and the outline is grown by the offset and smoothed. Pieces far apart get separate cut lines until the offset joins them.
- Images without transparency are cut as a rounded rectangle around the image.
- The code is in `cutline` (pure Go: distance transform, edge tracing, simplification, smoothing).

#### Cutting on a Silhouette from the browser

Every sheet has a print-and-cut page at `/sheets/{id}/cut`, reached from **Lay out and cut** in the Silhouette tab of the Print and cut dialog. It needs no Silhouette Studio: it shows the page as it will print, with registration marks and each sheet's cut lines, beside five short steps (Lay out the page, Print, Load, Connect, Settings) and a Cut button. The cut lines change color as they are sent to the cutter.

- **Laying out the page:** choose Letter or A4, portrait or landscape. The page starts with the sheet it was opened for, placed where it fits. **Add** puts another copy, or any of your other sheets that have stickers, on the same page; the **↻** menu rotates a sheet 0°, 90°, 180° or 270° clockwise; **Remove** takes it off. Drag a sheet to move it, or select it in the list and use the arrow keys (Shift for 10 mm). **Arrange automatically** places them all again, trying them as they lie, all sideways, all upright and biggest first, and keeps the way that fits the most in the least room: two 4 × 6 in sheets fit on Letter either way up. Each sheet's **%** box scales it, 25% to 150%, on its own; **Scale to fit** sets every sheet to the largest size, up to 100%, at which they all fit (two 5 × 7 in sheets on Letter: 88%), and a red note says the stickers will come out smaller than designed. Sheets that can't be cut where they are turn red with the reason (past the marks, a cut line in a mark's corner, or within 2 mm of another sheet), and Print and Cut wait until none are. Up to 12 sheets.
- **Show the mat** (on when the page opens) draws the page on the chosen mat, as the cutter sees it.
- **The layout is remembered in this browser**, per sheet the page was opened for, along with the paper, the way up and the settings.
- **Each sheet is exported** when it joins the page (a fresh export, so it's cut as saved).

- **Where it works:** Chrome or Edge on a computer (it uses WebUSB, which Safari, Firefox and phones don't have). On a Mac nothing needs installing. On Windows the cutter's USB driver will probably need replacing with a generic one first; that hasn't been tried.
- **Which machines:** tested on a Cameo 4 Pro only. The Cameo 4, Cameo 4 Plus, Cameo 5, Cameo 5 Plus, Cameo Pro MK-II and Portrait 3 and 4 take the same commands and are allowed, with a note that they're untested. Other models are refused. Cricut machines can't be driven this way at all: they only accept encrypted commands.
- **How it lines up:** the marks (a square and two brackets, Silhouette's kind) sit at a fixed place on the paper, as in Silhouette Studio: the square's corner 15 mm in from the paper's top-left corner, and the marks as far apart as Silhouette's area on that paper (184.15 × 247.65 mm on Letter, 178.25 × 265.25 mm on A4, turned for landscape). The cutter measures from the square. No cut line may enter the 22 mm square at each mark, shaded on the page; the check uses the exact cut lines, so a round sticker can sit near a corner.
- **A sheet with stickers in its corners** has to sit 22 mm in from the marks on one side. A 6.75 × 9.25 in sheet like that fits on A4 but not Letter; 5.5 × 8.5 in and smaller always fit.
- **Force, speed, blade depth and passes** start from guesses for sticker paper and are set on the page, along with a small offset ("Fine-tune position") to correct a cut that is always off the same way. Passes cuts each line that many times before moving on. Settings are remembered in the browser. The Preset list offers the person's saved materials first, then the starting guesses. A note under it says **Tested** for a saved material, **Untested** for a starting guess (with a link to test sheets), or that the numbers were changed by hand. People with no saved materials get an offer of a test sheet at the top of the steps until they choose **Not now** (remembered in the browser).
- **Test sheets** are under Test sheets in the sidebar (`/test-sheet`), also linked from the Print and cut dialog, the cutting page, Sheets and Settings. It lists the saved materials, saying which cut of each is still untested, how a test works, and kiss cut versus through cut. **New test sheet** opens the test itself.
- **The test sheet** (`/cut/test`) finds the right numbers for a sticker paper. It prints a grid of squares with registration marks, forces across and depths down, and one such grid per number of passes, side by side (by default force 4 to 12 in steps of 2, depth 1 to 4, 1 and 2 passes: 40 squares in about 190 × 115 mm). Squares are 10 mm, labeled with their numbers, and shrink as far as 5 mm when a bigger range needs it: force 4 to 20 by depth 1 to 5 at 1 and 2 passes (90 squares) comes out at 5.5 mm. It cuts each square at its own settings. It uses the top or bottom half of the page or the whole page (up to 120 squares), so one sheet holds two tests. Each depth is a separate job, because the AutoBlade sets its depth at the start of a job; inside a job the force changes between squares. The person peels the squares, clicks the one that worked, and saves it as a material's kiss cut or through cut. Saved materials are kept in the database (`cut_settings`), up to 100.
- **The code:** `static/js/silhouette.js` speaks the cutter's language (GPGL, following the [inkscape-silhouette](https://github.com/fablabnbg/inkscape-silhouette) project); the pages' own scripts are `cut.js` and `testcut.js`; the server supplies the sheets that can go on the page, the papers and marks, the person's saved materials and, through the export endpoints, each sheet's picture and `cuts.json`. `/labs/cutter` (development only) is a test page for the connection, with a full log.

### Uploads

- The title starts as the file's name without its extension, until something else is typed.
- PNG, JPEG or HEIC (up to 20 MB, 8000 px per side) or SVG (up to 5 MB). HEIC photos are converted to JPEG. The type is checked from the file's content, not its name.
- Transparency is optional and decides the cut: images with a transparent background get a cut that follows the artwork; images without one (including every JPEG) are cut as a rounded rectangle.
- JPEGs are turned upright and stripped of metadata such as GPS location before anyone can download them.
- SVGs are sanitized before storage: scripts, event handlers, external references, `foreignObject` and animation are removed.
- After upload, a background job makes a 600 px thumbnail. Designs appear in browse and search once it finishes, usually within a second or two.
- Owners can delete a design from its page.
- Uploaded files are served from `/media/...` with a locked-down Content-Security-Policy and a visibility check on every request.

### Storage layout

Stored files are kept in a folder (the desktop app's `files/`, or `STORAGE_DIR`); anything implementing `storage.Files` can stand in, such as the website's bucket. Nothing is served from the store directly: the app reads each file and sends it, which is how private designs stay private.

```
designs/<design id>/
    original.<png|jpg|svg>       the upload, as stored (see below)
    thumb-<token>.png            thumbnail for cards and the design page
    silhouette-<token>.png       artwork mask, used to recompute cut lines at other sizes
                                 (not made for images without transparency)
    cutlines-<token>.json        the cut line at every offset, in mm at default size
    print-<token>.png            SVG designs only: a 2400 px PNG, made on the first PNG download

shares/<random id>              a picture dropped or pasted in, waiting to be uploaded (kept a day)

sheets/<sheet id>/exports/<export id>/
    sheet.png                    the print file
    sheet.svg                    artwork and cut lines on separate layers
    cuts.json                    the cut lines as points, for cutting from the browser
```

- **The original is stored after cleanup, not raw.** SVGs are sanitized; JPEGs are turned upright and stripped of metadata; HEIC is converted to JPEG; an upload with "Remove the background" is stored as the cut-out PNG (made with the uploader's edited mask if they used "Edit the cut-out"); "Crop to artwork" trims it.
- **`<token>` is random** and new on every processing run, so a cached URL never shows a different file.
- **The database is the index.** A design row holds its keys (`original_file_key`, `thumbnail_key`, `silhouette_key`, `cutlines_key`, `print_png_key`); an export row holds `png_key` and `svg_key` (`cuts.json` has no column; it sits beside the PNG). The app never lists the store.
- **`sheets/` stays empty until someone downloads a sheet.** Sheets themselves (stickers, sizes, positions, colors) are rows in the database, and the drawings on the browse page are made from those rows and the design thumbnails.
- **Not in the store:** the background-removal model, built into the binary.

What gets deleted, and when:

- Deleting a design deletes its files.
- A sheet keeps only its newest export; older ones are deleted when a new one is ready. Deleting a sheet deletes its export files.
- A processing attempt that fails deletes the files it wrote, since the retry writes new ones.
- A shared picture is deleted once it's uploaded, or after a day by an hourly job (`shares.expire`).

