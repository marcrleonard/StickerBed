package web

import (
	"strings"
	"testing"

	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/sheets"
)

func TestLibraryLink(t *testing.T) {
	tests := []struct {
		link libraryLink
		want string
	}{
		{libraryLink{Page: 1}, "/designs"},
		{libraryLink{Page: 2}, "/designs?page=2"},
		{libraryLink{Query: "space cat", Page: 1}, "/designs?q=space+cat"},
		{libraryLink{Category: "plants", Page: 3}, "/designs?category=plants&page=3"},
		{libraryLink{Query: "a&b", Category: "food"}, "/designs?category=food&q=a%26b"},
	}
	for _, tt := range tests {
		if got := tt.link.URL(); got != tt.want {
			t.Errorf("%+v.URL() = %q, want %q", tt.link, got, tt.want)
		}
	}
	// Changing the category keeps the search and goes back to page one.
	l := libraryLink{Query: "cat", Category: "food", Page: 4}
	if got, want := l.WithCategory(""), "/designs?q=cat"; got != want {
		t.Errorf("WithCategory = %q, want %q", got, want)
	}
}

func TestSentence(t *testing.T) {
	tests := []struct{ in, want string }{
		{"upload a PNG or SVG file", "Upload a PNG or SVG file."},
		{"already done.", "Already done."},
		{"", ""},
	}
	for _, tt := range tests {
		if got := Sentence(tt.in); got != tt.want {
			t.Errorf("Sentence(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestCompactCount(t *testing.T) {
	tests := []struct {
		n    int
		want string
	}{
		{0, "0"}, {950, "950"}, {1000, "1k"}, {1284, "1.3k"}, {9400, "9.4k"},
		{12_345, "12k"}, {999_999, "999k"}, {1_200_000, "1.2M"}, {3_000_000, "3M"},
	}
	for _, tt := range tests {
		if got := compactCount(tt.n); got != tt.want {
			t.Errorf("compactCount(%d) = %q, want %q", tt.n, got, tt.want)
		}
	}
}

func TestWithCommas(t *testing.T) {
	tests := []struct {
		n    int
		want string
	}{
		{0, "0"}, {999, "999"}, {1284, "1,284"}, {1_000_000, "1,000,000"}, {-4321, "-4,321"},
	}
	for _, tt := range tests {
		if got := withCommas(tt.n); got != tt.want {
			t.Errorf("withCommas(%d) = %q, want %q", tt.n, got, tt.want)
		}
	}
}

func TestTileItemFor(t *testing.T) {
	x, y := 50.0, 40.0
	byID := map[int64]designs.Design{
		1: {ID: 1, Visibility: designs.VisibilityPublic, Status: designs.StatusReady, WidthPx: 200, HeightPx: 100, ThumbnailKey: "designs/1/thumb.png", ArtRadius: 0.5},
		2: {ID: 2, OwnerID: 10, Visibility: designs.VisibilityPrivate, Status: designs.StatusReady, WidthPx: 100, HeightPx: 100, ThumbnailKey: "k"},
	}
	design := func(edit func(*sheets.Item)) sheets.Item {
		it := sheets.Item{Type: sheets.ItemDesign, DesignID: 1, WidthMM: 40, XMM: &x, YMM: &y}
		if edit != nil {
			edit(&it)
		}
		return it
	}
	// A plain 40 mm wide design that is twice as wide as tall, centered at 50, 40.
	got, filter, ok := tileItemFor(design(func(it *sheets.Item) { it.RotationDeg = 15 }), byID, 0, 2)
	if !ok || got.X != 30 || got.Y != 30 || got.W != 40 || got.H != 20 || got.Rotate != "rotate(15 50 40)" || got.Href == "" || filter != nil || got.Backing != nil {
		t.Errorf("plain design tile = %+v, filter %v, %v", got, filter, ok)
	}

	// Following the artwork: the look comes from a filter that grows the
	// artwork's shape by the cut offset (2 mm from the sheet).
	_, filter, _ = tileItemFor(design(func(it *sheets.Item) { it.BackgroundColor = "#ffc83d" }), byID, 0, 2)
	if filter == nil || !filter.Backed || filter.Outer != 2 || filter.Fill != "#ffc83d" || filter.Band != "" || filter.HasInner {
		t.Errorf("background only: filter = %+v", filter)
	}
	_, filter, _ = tileItemFor(design(func(it *sheets.Item) { it.OutlineMM, it.OutlineColor = 0.5, "#16233a" }), byID, 0, 2)
	if filter == nil || filter.Band != "#16233a" || !filter.HasInner || filter.Inner != 1.5 || filter.Fill != "#ffffff" {
		t.Errorf("thin outline: filter = %+v", filter)
	}
	_, filter, _ = tileItemFor(design(func(it *sheets.Item) { it.OutlineMM, it.OutlineColor = 3, "#16233a" }), byID, 0, 2)
	if filter == nil || filter.Band != "#16233a" || filter.HasInner || filter.Fill != "" {
		t.Errorf("outline that reaches the artwork: filter = %+v", filter)
	}
	_, filter, _ = tileItemFor(design(func(it *sheets.Item) { it.WashColor = "#ff0000" }), byID, 0, 2)
	if filter == nil || filter.Backed || !strings.HasPrefix(filter.Wash, "0.0000 0.0000 0.0000 0 1.0000 0.2126 0.7152 0.0722 0 0.0000") {
		t.Errorf("color wash: filter = %+v", filter)
	}

	// A preset shape is drawn exactly, as paths behind the artwork: the
	// circle's outline at radius 0.5 × 40 + 2, then the background 1 mm in.
	got, filter, _ = tileItemFor(design(func(it *sheets.Item) {
		it.CutShape, it.BackgroundColor, it.OutlineMM, it.OutlineColor = "circle", "#ffc83d", 1, "#16233a"
	}), byID, 0, 2)
	if filter != nil || len(got.Backing) != 2 || got.Backing[0].Fill != "#16233a" || got.Backing[1].Fill != "#ffc83d" ||
		!strings.HasPrefix(got.Backing[0].D, "M42 10A22 22 ") || !strings.HasPrefix(got.Backing[1].D, "M41 10A21 21 ") {
		t.Errorf("circle with outline and background: backing = %+v, filter %v", got.Backing, filter)
	}

	text, _, ok := tileItemFor(sheets.Item{Type: sheets.ItemText, Color: "teal", WidthMM: 60, Aspect: 0.5, XMM: &x, YMM: &y, BackgroundColor: "#ffc83d"}, byID, 0, 2)
	if !ok || text.H != 30 || text.RX != 15 || text.Fill != sheets.ColorByKey("teal").Fill || text.Rotate != "" ||
		len(text.Backing) != 1 || text.Backing[0].Fill != "#ffc83d" || !strings.HasPrefix(text.Backing[0].D, "M15 -2H45A17 17 ") {
		t.Errorf("text tile = %+v, %v", text, ok)
	}
	for name, it := range map[string]sheets.Item{
		"no position":            {Type: sheets.ItemDesign, DesignID: 1, WidthMM: 40},
		"someone else's private": {Type: sheets.ItemDesign, DesignID: 2, WidthMM: 40, XMM: &x, YMM: &y},
		"deleted design":         {Type: sheets.ItemDesign, DesignID: 99, WidthMM: 40, XMM: &x, YMM: &y},
	} {
		if _, _, ok := tileItemFor(it, byID, 0, 2); ok {
			t.Errorf("%s: drawn, want left out", name)
		}
	}
}

func TestWashMatrix(t *testing.T) {
	if got := washMatrix(""); got != "" {
		t.Errorf("no wash = %q", got)
	}
	if got := washMatrix("#zzzzzz"); got != "" {
		t.Errorf("bad color = %q", got)
	}
	// White leaves the picture as a grayscale; the offsets are all 1.
	if got, want := washMatrix("#ffffff"), "0.0000 0.0000 0.0000 0 1.0000 0.0000 0.0000 0.0000 0 1.0000 0.0000 0.0000 0.0000 0 1.0000 0 0 0 1 0"; got != want {
		t.Errorf("white wash = %q", got)
	}
}
