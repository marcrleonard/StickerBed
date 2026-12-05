package web

import (
	"html/template"

	"github.com/marcrleonard/stickerbed/designs"
)

// PageMeta is what a page tells search engines and link previews about
// itself. The core's pages are one person's own and set none of it; an
// extension that puts pages on the web fills it in (Extension.Page). The
// zero value keeps a page out of search results.
type PageMeta struct {
	// Description summarizes the page in search results and previews.
	Description string
	// Index lets search engines list the page.
	Index bool
	// Canonical is the page's one address for search engines, absolute.
	Canonical string
	// Type is the Open Graph type: "website" when empty, or "profile".
	Type string
	// Image is the picture link previews show, nil for the site's icon.
	Image *MetaImage
	// Preload is a picture the page shows first, for the browser to
	// fetch before it has read the whole page.
	Preload string
	// JSONLD is structured data about the page (schema.org) as JSON.
	JSONLD template.JS
}

// MetaImage is a link preview picture.
type MetaImage struct {
	URL           string // absolute
	Width, Height int
	Alt           string
}

// FormatLabel names a design's file format: PNG, JPEG or SVG.
func FormatLabel(f string) string {
	switch f {
	case designs.FormatSVG:
		return "SVG"
	case designs.FormatJPEG:
		return "JPEG"
	}
	return "PNG"
}
