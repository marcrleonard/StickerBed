//! resvg, built to WebAssembly for Stickerbed's pure-Go SVG rendering
//! (internal/svgrender runs it with wazero). No files, no system fonts and
//! no network: the SVG comes in as bytes, fonts are handed over by the Go
//! side with `add_font`, and pictures inside the SVG must be data: URLs.
//!
//! Every call that returns data returns a pointer to a result block the
//! caller frees with `dealloc`:
//!
//!   status u32 (0 ok, 1 error) | width f32 | height f32 | len u32 | data
//!
//! where width and height are the SVG's own size in CSS pixels (96 per
//! inch) and data is a PNG, or an error message.

use std::cell::RefCell;
use std::sync::Arc;

use resvg::tiny_skia;
use resvg::usvg;

thread_local! {
    static FONTS: RefCell<usvg::fontdb::Database> = RefCell::new(usvg::fontdb::Database::new());
}

/// Gives the module `len` bytes of its memory to write into.
#[no_mangle]
pub extern "C" fn alloc(len: usize) -> *mut u8 {
    let mut v = Vec::<u8>::with_capacity(len);
    let p = v.as_mut_ptr();
    std::mem::forget(v);
    p
}

/// Frees memory from `alloc` or a result block.
///
/// # Safety
/// `ptr` and `len` must be exactly what `alloc` returned and was asked for,
/// or a result block and its full length (16 + data length).
#[no_mangle]
pub unsafe extern "C" fn dealloc(ptr: *mut u8, len: usize) {
    drop(Vec::from_raw_parts(ptr, 0, len));
}

/// Adds a font file (TTF or OTF) to the fonts text can use.
///
/// # Safety
/// `ptr` and `len` must describe bytes the caller wrote with `alloc`; this
/// takes ownership of them.
#[no_mangle]
pub unsafe extern "C" fn add_font(ptr: *mut u8, len: usize) {
    let data = Vec::from_raw_parts(ptr, len, len);
    FONTS.with(|f| f.borrow_mut().load_font_data(data));
}

/// Sets the fonts the generic families (sans-serif, serif, monospace) and
/// text without a known family use.
///
/// # Safety
/// Each pointer and length must describe UTF-8 bytes written with `alloc`;
/// this frees them.
#[no_mangle]
pub unsafe extern "C" fn set_families(
    sans: *mut u8, sans_len: usize,
    serif: *mut u8, serif_len: usize,
    mono: *mut u8, mono_len: usize,
) {
    let take = |p: *mut u8, n: usize| String::from_utf8_lossy(&Vec::from_raw_parts(p, n, n)).into_owned();
    let (sans, serif, mono) = (take(sans, sans_len), take(serif, serif_len), take(mono, mono_len));
    FONTS.with(|f| {
        let mut f = f.borrow_mut();
        f.set_sans_serif_family(sans.clone());
        f.set_serif_family(serif);
        f.set_monospace_family(mono);
        f.set_cursive_family(sans.clone());
        f.set_fantasy_family(sans);
    });
}

/// Renders an SVG to a PNG on a transparent background.
///
/// With `exact` 0 the picture keeps the SVG's proportions and fits within
/// `width` × `height` pixels; with 1 it is stretched to exactly that size.
/// A `width` of 0 asks only for the SVG's size, with no PNG. With `raw` 1
/// the data is the pixels themselves, premultiplied RGBA row by row, in
/// place of a PNG (much faster for large pages the caller encodes itself).
///
/// # Safety
/// `ptr` and `len` must describe bytes written with `alloc`; this frees
/// them.
#[no_mangle]
pub unsafe extern "C" fn render(ptr: *mut u8, len: usize, width: u32, height: u32, exact: u32, raw: u32) -> *mut u8 {
    let svg = Vec::from_raw_parts(ptr, len, len);
    match render_png(&svg, width, height, exact == 1, raw == 1) {
        Ok((w, h, png)) => result(0, w, h, &png),
        Err(msg) => result(1, 0.0, 0.0, msg.as_bytes()),
    }
}

fn render_png(svg: &[u8], width: u32, height: u32, exact: bool, raw: bool) -> Result<(f32, f32, Vec<u8>), String> {
    let fontdb = FONTS.with(|f| f.borrow().clone());
    let sans = fontdb.family_name(&usvg::fontdb::Family::SansSerif).to_string();
    let opt = usvg::Options {
        font_family: sans,
        fontdb: Arc::new(fontdb),
        ..usvg::Options::default()
    };
    let tree = usvg::Tree::from_data(svg, &opt).map_err(|e| e.to_string())?;
    let size = tree.size();
    let (sw, sh) = (size.width(), size.height());
    if width == 0 {
        return Ok((sw, sh, Vec::new()));
    }
    let (pw, ph, sx, sy) = if exact {
        (width, height, width as f32 / sw, height as f32 / sh)
    } else {
        let s = (width as f32 / sw).min(height as f32 / sh);
        let pw = ((sw * s).round() as u32).max(1);
        let ph = ((sh * s).round() as u32).max(1);
        (pw, ph, pw as f32 / sw, ph as f32 / sh)
    };
    let mut pixmap = tiny_skia::Pixmap::new(pw, ph).ok_or_else(|| format!("can't make a {pw}×{ph} picture"))?;
    resvg::render(&tree, tiny_skia::Transform::from_scale(sx, sy), &mut pixmap.as_mut());
    if raw {
        let mut data = Vec::with_capacity(8 + pixmap.data().len());
        data.extend_from_slice(&pw.to_le_bytes());
        data.extend_from_slice(&ph.to_le_bytes());
        data.extend_from_slice(pixmap.data());
        return Ok((sw, sh, data));
    }
    let png = pixmap.encode_png().map_err(|e| e.to_string())?;
    Ok((sw, sh, png))
}

fn result(status: u32, w: f32, h: f32, data: &[u8]) -> *mut u8 {
    let mut out = Vec::with_capacity(16 + data.len());
    out.extend_from_slice(&status.to_le_bytes());
    out.extend_from_slice(&w.to_le_bytes());
    out.extend_from_slice(&h.to_le_bytes());
    out.extend_from_slice(&(data.len() as u32).to_le_bytes());
    out.extend_from_slice(data);
    let p = out.as_mut_ptr();
    std::mem::forget(out);
    p
}
