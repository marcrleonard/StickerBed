#!/bin/sh
# Builds Stickerbed.app, the desktop app, into dist/. Run it on a Mac from
# the repository root: `make mac-app`. See README, "Running from source".
#
# Building it needs only Go and Xcode's command line tools
# (xcode-select --install). Everything else is in the repository (libusb
# is built from its source, image work is Go) or downloaded once and
# checked against its SHA-256: ONNX Runtime (Microsoft's prebuilt library,
# from NuGet) and Postgres. The finished app needs nothing installed.
#
# The script ends by running the app's own image check with a bare
# environment, and fails if anything in the app loads a library from
# outside itself and macOS.
#
# The app is signed ad hoc, which is enough to run it on the Mac that built
# it; giving it to other people needs a Developer ID signature and
# notarization (not set up yet).
set -eu

[ "$(uname -s)" = Darwin ] || { echo "build-app.sh builds the Mac app; run it on a Mac." >&2; exit 1; }
need() { command -v "$1" >/dev/null || { echo "$1 not found: $2" >&2; exit 1; }; }
need go "install Go from https://go.dev/dl"
need clang "xcode-select --install"
need codesign "xcode-select --install"
# ONNX Runtime 1.32's library needs macOS 14.
MACOS_MIN=14.0
export MACOSX_DEPLOYMENT_TARGET="$MACOS_MIN"

PG_VERSION=$(sed -n 's/^const PostgresVersion = "\(.*\)"$/\1/p' desktop/postgres.go)
# The SHA-256 of the Postgres download below. Update it with
# desktop.PostgresVersion (Maven Central has each file's SHA-1 beside it,
# to check a new one against).
[ "$PG_VERSION" = 17.12.0 ] || { echo "Postgres is now $PG_VERSION: update PG_SHA256 in $0." >&2; exit 1; }
PG_SHA256=31fcf0b329fa909e050c1bc615bdb0fd6180add1043c2612f5acd5a086449c0b
VERSION=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
case "$(uname -m)" in
  arm64) PG_ARCH=arm64v8 ;;
  x86_64) echo "Intel Macs aren't supported: ONNX Runtime's prebuilt library is for Apple silicon only." >&2; exit 1 ;;
  *) echo "unsupported Mac: $(uname -m)" >&2; exit 1 ;;
esac
CACHE="${XDG_CACHE_HOME:-$HOME/Library/Caches}/stickerbed-build"
mkdir -p "$CACHE"

# fetch downloads a URL to a file once, checking its SHA-256.
fetch() {
  [ -f "$2" ] && return 0
  curl -fsSL -o "$2.part" "$1"
  got=$(shasum -a 256 "$2.part" | cut -d' ' -f1)
  if [ "$got" != "$3" ]; then
    rm -f "$2.part"
    echo "$1 has SHA-256 $got, not $3. Not using it." >&2
    exit 1
  fi
  mv "$2.part" "$2"
}

# ---- ONNX Runtime for background removal: Microsoft's prebuilt library
# and headers from its NuGet package (the same files as its GitHub
# releases), downloaded once. It needs only macOS's own frameworks. The
# library names itself @rpath/libonnxruntime.1.dylib, so it's kept under
# that name; the app finds it in Contents/Frameworks.
ORT_VERSION=1.32.0
ORT_SHA256=a9150bc2992cbbb6722070da9910e1ffa989a8bfc67bdd5bb8e745ca755641db
ORT="$CACHE/onnxruntime-$ORT_VERSION"
if [ ! -f "$ORT/lib/libonnxruntime.1.dylib" ]; then
  echo "Downloading ONNX Runtime $ORT_VERSION (about 180 MB, once)…"
  NUPKG="$CACHE/onnxruntime-$ORT_VERSION.nupkg"
  fetch "https://api.nuget.org/v3-flatcontainer/microsoft.ml.onnxruntime/$ORT_VERSION/microsoft.ml.onnxruntime.$ORT_VERSION.nupkg" "$NUPKG" "$ORT_SHA256"
  rm -rf "$ORT" && mkdir -p "$ORT/lib" "$ORT/include"
  unzip -q -o -j "$NUPKG" runtimes/osx-arm64/native/libonnxruntime.dylib -d "$ORT/lib"
  mv "$ORT/lib/libonnxruntime.dylib" "$ORT/lib/libonnxruntime.1.dylib"
  ln -s libonnxruntime.1.dylib "$ORT/lib/libonnxruntime.dylib"
  unzip -q -o -j "$NUPKG" 'build/native/include/*' -d "$ORT/include"
  unzip -q -o -j "$NUPKG" LICENSE ThirdPartyNotices.txt -d "$ORT"
  rm -f "$NUPKG"
fi

APP="$(pwd)/dist/Stickerbed.app"
C="$APP/Contents"
rm -rf "$APP"
mkdir -p "$C/MacOS" "$C/Frameworks" "$C/Resources/postgres"

# ---- The program: the app window (wails), USB (usb, libusb built from
# its source) and background removal (onnx). All three need cgo.
TAGS="wails usb onnx"
CGO_ENABLED=1 CGO_CFLAGS="-I$ORT/include -mmacosx-version-min=$MACOS_MIN" CGO_LDFLAGS="-L$ORT/lib" \
  go build -tags "$TAGS" -trimpath \
  -ldflags="-s -w -X main.version=$VERSION -extldflags '-Wl,-rpath,@executable_path/../Frameworks -mmacosx-version-min=$MACOS_MIN'" \
  -o "$C/MacOS/Stickerbed" ./cmd/stickerbed
cp "$ORT/lib/libonnxruntime.1.dylib" "$C/Frameworks/"

# ---- Sign the program and the library. Microsoft's signature on the
# library carries a secure timestamp that codesign won't replace in place,
# so it goes first. sign signs ad hoc, quietly unless it fails.
sign() {
  out=$(codesign --force --timestamp=none --sign - "$@" 2>&1) || { echo "$out" >&2; return 1; }
}
codesign --remove-signature "$C/Frameworks/libonnxruntime.1.dylib" 2>/dev/null || true
sign "$C/Frameworks/libonnxruntime.1.dylib" "$C/MacOS/Stickerbed"

# ---- Postgres, so the first start needs no download. The app unpacks it
# into its data folder.
JAR="embedded-postgres-binaries-darwin-$PG_ARCH-$PG_VERSION.jar"
fetch "https://repo1.maven.org/maven2/io/zonky/test/postgres/embedded-postgres-binaries-darwin-$PG_ARCH/$PG_VERSION/$JAR" "$CACHE/$JAR" "$PG_SHA256"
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
cp cutterusb/internal/libusb/COPYING "$C/Resources/licenses/libusb-COPYING.txt"

sed -e "s/@VERSION@/$VERSION/g" -e "s/@MACOS_MIN@/$MACOS_MIN/g" deploy/macos/Info.plist > "$C/Info.plist"

# ---- Sign the whole app, now that it has its Info.plist and icon.
sign "$APP"
codesign --verify "$APP"

# ---- Check the finished app with a bare environment, the dynamic loader
# asked to name every library it loads: anything not from the app itself
# or macOS fails the build, even if it worked.
echo "Checking the app's image work…"
LOG=$(mktemp)
if ! env -i HOME="$HOME" PATH=/usr/bin:/bin DYLD_PRINT_LIBRARIES=1 "$C/MacOS/Stickerbed" tools-check 2>"$LOG"; then
  grep -v '^dyld' "$LOG" >&2 || true
  echo "The image check failed (above). The app was left in $APP for a look." >&2
  exit 1
fi
if grep '^dyld' "$LOG" | grep -v -E "dyld\[[0-9]+\]: <[^>]*> (/System/|/usr/lib/|$C/)" >&2; then
  echo "The app loads libraries from outside itself and macOS (above)." >&2
  exit 1
fi
rm -f "$LOG"

echo "Built $APP ($VERSION, $(du -sh "$APP" | cut -f1)). Open it, or drag it to Applications."
