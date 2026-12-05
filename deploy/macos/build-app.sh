#!/bin/sh
# Builds Stickerbed.app, the desktop app, into dist/. Run it on a Mac from
# the repository root: `make mac-app`. See README, "Desktop app".
#
# The finished app needs nothing else installed: it carries Postgres,
# ImageMagick (copied from Homebrew with every library and plugin it
# loads), libusb and ONNX Runtime (Microsoft's prebuilt library, from
# NuGet). SVGs are drawn by the program itself (svgrender).
# Building it needs Go, Xcode's command line tools (xcode-select
# --install) and:
#
#   brew install pkg-config libusb imagemagick
#
# The script ends by running the app's own image-tool check with Homebrew
# out of reach, and fails if anything in the app still loads from it.
#
# The app is signed ad hoc, which is enough to run it on the Mac that built
# it; giving it to other people needs a Developer ID signature and
# notarization (not set up yet).
set -eu

[ "$(uname -s)" = Darwin ] || { echo "build-app.sh builds the Mac app; run it on a Mac." >&2; exit 1; }
need() { command -v "$1" >/dev/null || { echo "$1 not found: $2" >&2; exit 1; }; }
need brew "install Homebrew from https://brew.sh"
need pkg-config "brew install pkg-config"
need otool "xcode-select --install"
need python3 "xcode-select --install"
# Everything from Homebrew up front, before the slow parts.
missing=""
for f in pkg-config libusb imagemagick; do
  brew list --versions "$f" >/dev/null 2>&1 || missing="$missing $f"
done
[ -z "$missing" ] || { echo "Not installed yet:$missing. Run: brew install$missing" >&2; exit 1; }
# The bundled Homebrew libraries are built for this Mac's macOS, so the app
# needs it too; building for it also quiets the linker's version warnings.
MACOS_MIN=$(sw_vers -productVersion | cut -d. -f1).0
export MACOSX_DEPLOYMENT_TARGET="$MACOS_MIN"

PG_VERSION=$(sed -n 's/^const PostgresVersion = "\(.*\)"$/\1/p' desktop/postgres.go)
VERSION=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
case "$(uname -m)" in
  arm64) PG_ARCH=arm64v8 ;;
  x86_64) echo "Intel Macs aren't supported: ONNX Runtime's prebuilt library is for Apple silicon only." >&2; exit 1 ;;
  *) echo "unsupported Mac: $(uname -m)" >&2; exit 1 ;;
esac
CACHE="${XDG_CACHE_HOME:-$HOME/Library/Caches}/stickerbed-build"
mkdir -p "$CACHE"

# ---- ONNX Runtime for background removal: Microsoft's prebuilt library
# and headers from its NuGet package (the same files as its GitHub
# releases), downloaded once. It needs only macOS's own frameworks. The
# library names itself @rpath/libonnxruntime.1.dylib, so it's kept under
# that name, and the program gets an rpath to it for the bundler to follow.
ORT_VERSION=1.32.0
ORT="$CACHE/onnxruntime-$ORT_VERSION"
if [ ! -f "$ORT/lib/libonnxruntime.1.dylib" ]; then
  echo "Downloading ONNX Runtime $ORT_VERSION (about 180 MB, once)…"
  NUPKG="$CACHE/onnxruntime-$ORT_VERSION.nupkg"
  curl -fsSL -o "$NUPKG.part" "https://api.nuget.org/v3-flatcontainer/microsoft.ml.onnxruntime/$ORT_VERSION/microsoft.ml.onnxruntime.$ORT_VERSION.nupkg"
  mv "$NUPKG.part" "$NUPKG"
  rm -rf "$ORT" && mkdir -p "$ORT/lib" "$ORT/include"
  unzip -q -o -j "$NUPKG" runtimes/osx-arm64/native/libonnxruntime.dylib -d "$ORT/lib"
  mv "$ORT/lib/libonnxruntime.dylib" "$ORT/lib/libonnxruntime.1.dylib"
  ln -s libonnxruntime.1.dylib "$ORT/lib/libonnxruntime.dylib"
  unzip -q -o -j "$NUPKG" 'build/native/include/*' -d "$ORT/include"
  unzip -q -o -j "$NUPKG" LICENSE ThirdPartyNotices.txt -d "$ORT"
  rm -f "$NUPKG"
fi
cat > "$ORT/libonnxruntime.pc" <<PC
prefix=$ORT
Name: libonnxruntime
Description: ONNX Runtime $ORT_VERSION (Microsoft's prebuilt, from NuGet)
Version: $ORT_VERSION
Cflags: -I\${prefix}/include
Libs: -L\${prefix}/lib -lonnxruntime -Wl,-rpath,\${prefix}/lib
PC
export PKG_CONFIG_PATH="$ORT${PKG_CONFIG_PATH:+:$PKG_CONFIG_PATH}"

APP="$(pwd)/dist/Stickerbed.app"
C="$APP/Contents"
rm -rf "$APP"
mkdir -p "$C/MacOS" "$C/Helpers" "$C/Frameworks" "$C/PlugIns" "$C/Resources/postgres"

# ---- The program: the app window (wails), USB (usb) and background
# removal (onnx). All three need cgo. The extra header room lets
# install_name_tool point it at bundled libraries.
pkg-config --exists libusb-1.0 || { echo "libusb not found: brew install libusb" >&2; exit 1; }
TAGS="wails usb onnx"
CGO_ENABLED=1 go build -tags "$TAGS" -trimpath \
  -ldflags="-s -w -extldflags '-Wl,-headerpad_max_install_names -mmacosx-version-min=$MACOS_MIN'" \
  -o "$C/MacOS/Stickerbed" ./cmd/stickerbed

# ---- ImageMagick, from Homebrew.
MAGICK=$(python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$(brew --prefix imagemagick)/bin/magick")
cp "$MAGICK" "$C/Helpers/magick"
chmod 755 "$C/Helpers/magick"
# Plugins and settings live where ImageMagick says: its format modules
# (when built with modules) and its XML settings, and libheif's decoder
# plugins.
magick_conf() { "$MAGICK" -list configure | awk -v k="$1" '$1 == k { $1 = ""; sub(/^ +/, ""); print; exit }'; }
CODERS=$(magick_conf CODER_PATH); FILTERS=$(magick_conf FILTER_PATH); CONFIG=$(magick_conf CONFIGURE_PATH)
# ImageMagick finds a module through its .la file, which names the .so
# beside it, so both go together. Not in PlugIns: macOS takes everything
# there for code to sign, and a .la is text. In Resources they're sealed
# with the app; each .so is still signed on its own below.
IMMOD="$C/Resources/ImageMagick"
if [ -n "$CODERS" ] && [ -d "$CODERS" ]; then
  mkdir -p "$IMMOD/coders"
  cp "$CODERS"/*.so "$CODERS"/*.la "$IMMOD/coders/"
  if [ -n "$FILTERS" ] && [ -d "$FILTERS" ]; then
    mkdir -p "$IMMOD/filters"
    cp "$FILTERS"/*.so "$FILTERS"/*.la "$IMMOD/filters/" 2>/dev/null || true
  fi
fi
# Each .la says the module was installed in Homebrew's folder, and the
# loader tries that folder first, so with Homebrew present it would load
# Homebrew's module (and a second ImageMagick with it). Marked as not
# installed, it uses the .so beside the .la.
for la in $(find "$IMMOD" -name '*.la'); do
  sed -i '' -e "s/^installed=yes/installed=no/" "$la"
done
mkdir -p "$C/Resources/ImageMagick/config"
for dir in $(echo "$CONFIG" | tr ':' ' '); do
  [ -d "$dir" ] && cp "$dir"/*.xml "$C/Resources/ImageMagick/config/" 2>/dev/null || true
done
HEIF_PLUGINS=$(brew --prefix libheif 2>/dev/null)/lib/libheif/plugins
if [ -d "$HEIF_PLUGINS" ]; then
  mkdir -p "$C/PlugIns/libheif"
  cp "$HEIF_PLUGINS"/*.so "$C/PlugIns/libheif/" 2>/dev/null || true
fi
# ---- Every library the program, the tools and the plugins load, copied
# into Frameworks and pointed at.
set -- "$C/MacOS/Stickerbed=$C/MacOS/Stickerbed" "$MAGICK=$C/Helpers/magick"
for plugin in $(find "$C/PlugIns" "$IMMOD" -type f \( -name '*.so' -o -name '*.dylib' \)); do
  case "$plugin" in
    "$IMMOD/coders/"*) origin="$CODERS/${plugin#"$IMMOD/coders/"}" ;;
    "$IMMOD/filters/"*) origin="$FILTERS/${plugin#"$IMMOD/filters/"}" ;;
    "$C/PlugIns/libheif/"*) origin="$HEIF_PLUGINS/${plugin#"$C/PlugIns/libheif/"}" ;;
    *) origin="$plugin" ;;
  esac
  set -- "$@" "$origin=$plugin"
done
python3 -I deploy/macos/bundle_dylibs.py "$APP" "$@"

# ---- Sign everything the bundler changed. Rewriting a library path breaks
# a file's signature, and macOS kills a program whose signature doesn't
# match (Killed: 9), so this comes before anything in the app is run.
# Libraries and plugins first, then the programs that load them.
# sign signs ad hoc, quietly unless it fails.
sign() {
  out=$(codesign --force --timestamp=none --sign - "$@" 2>&1) || { echo "$out" >&2; return 1; }
}
# Each copied library's old signature goes first: some (ONNX Runtime's,
# signed by Microsoft) carry a secure timestamp that codesign won't
# replace in place.
for f in $(find "$C/Frameworks" "$C/PlugIns" "$IMMOD" -type f \( -name '*.dylib' -o -name '*.so' \)); do
  codesign --remove-signature "$f" 2>/dev/null || true
  sign "$f"
done
sign "$C/Helpers/magick" "$C/MacOS/Stickerbed"

# ---- Postgres, so the first start needs no download. The app unpacks it
# into its data folder.
JAR="embedded-postgres-binaries-darwin-$PG_ARCH-$PG_VERSION.jar"
if [ ! -f "$CACHE/$JAR" ]; then
  curl -fsSL -o "$CACHE/$JAR.part" "https://repo1.maven.org/maven2/io/zonky/test/postgres/embedded-postgres-binaries-darwin-$PG_ARCH/$PG_VERSION/$JAR"
  mv "$CACHE/$JAR.part" "$CACHE/$JAR"
fi
unzip -p "$CACHE/$JAR" '*.txz' > "$C/Resources/postgres/embedded-postgres-binaries-darwin-$PG_ARCH-$PG_VERSION.txz"

# ---- The icon, drawn from the site's favicon by the program itself.
if command -v iconutil >/dev/null; then
  ICONSET=$(mktemp -d)/Stickerbed.iconset
  mkdir -p "$ICONSET"
  for size in 16 32 128 256 512; do
    "$C/MacOS/Stickerbed" svg-png web/static/img/favicon.svg $size "$ICONSET/icon_${size}x${size}.png"
    "$C/MacOS/Stickerbed" svg-png web/static/img/favicon.svg $((size * 2)) "$ICONSET/icon_${size}x${size}@2x.png"
  done
  iconutil -c icns -o "$C/Resources/Stickerbed.icns" "$ICONSET"
  rm -rf "$(dirname "$ICONSET")"
fi

# Licenses of what the app carries.
mkdir -p "$C/Resources/licenses"
cp "$ORT/LICENSE" "$C/Resources/licenses/onnxruntime-LICENSE.txt"
cp "$ORT/ThirdPartyNotices.txt" "$C/Resources/licenses/onnxruntime-ThirdPartyNotices.txt"
cp svgrender/fonts/LICENSE-*.txt "$C/Resources/licenses/"

sed -e "s/@VERSION@/$VERSION/g" -e "s/@MACOS_MIN@/$MACOS_MIN/g" deploy/macos/Info.plist > "$C/Info.plist"

# ---- Sign the whole app, now that it has its Info.plist and icon.
sign "$APP"
codesign --verify "$APP"

# ---- Check the finished app with Homebrew out of reach: a bare PATH, and
# the dynamic loader asked to name every library it loads, so one still
# coming from Homebrew shows up even if it worked.
echo "Checking the app's image tools without Homebrew…"
LOG=$(mktemp)
if ! env -i HOME="$HOME" PATH=/usr/bin:/bin DYLD_PRINT_LIBRARIES=1 "$C/MacOS/Stickerbed" tools-check 2>"$LOG"; then
  grep -v '^dyld' "$LOG" >&2 || true
  echo "The image tool check failed (above). The app was left in $APP for a look." >&2
  exit 1
fi
if grep -E '^dyld.*(/opt/homebrew|/usr/local)' "$LOG" >&2; then
  echo "The app still loads libraries from Homebrew (above)." >&2
  exit 1
fi
rm -f "$LOG"

echo "Built $APP ($VERSION, $(du -sh "$APP" | cut -f1)). Open it, or drag it to Applications."
