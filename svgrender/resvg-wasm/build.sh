#!/bin/sh
# Rebuilds svgrender/resvg.wasm from this crate. Needs Rust with
# the wasm32-unknown-unknown target (rustup target add wasm32-unknown-unknown).
# Commit the new resvg.wasm and Cargo.lock together.
set -eu
cd "$(dirname "$0")"
cargo build --release --locked --target wasm32-unknown-unknown
cp target/wasm32-unknown-unknown/release/stickerbed_resvg.wasm ../resvg.wasm
ls -l ../resvg.wasm
