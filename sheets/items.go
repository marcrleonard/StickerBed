package sheets

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/marcrleonard/stickerbed/cutline"
)

// Item types.
const (
	ItemDesign = "design"
	ItemText   = "text"
)

// Limits on a sheet's contents.
const (
	MaxItems      = 100
	MinItemMM     = 5.0
	MaxItemMM     = 300.0
	MaxTextLen    = 60
	MaxNameLen    = 80
	DefaultTextMM = 70.0
)

// Layout is what a sheet stores in its layout column.
type Layout struct {
	Items []Item `json:"items"`
	// WidthMM and HeightMM are the sheet's size. Sheets saved before sheets
	// had a size have neither, and are DefaultSize.
	WidthMM  float64 `json:"width_mm,omitempty"`
	HeightMM float64 `json:"height_mm,omitempty"`
}

// Item is one sticker on a sheet. XMM and YMM are the center of its
// artwork within the usable area, set by dragging or by a layout; they are
// nil until the item has been placed.
type Item struct {
	Type        string  `json:"type"`
	DesignID    int64   `json:"design_id,omitempty"`
	Text        string  `json:"text,omitempty"`
	Font        string  `json:"font,omitempty"`
	Color       string  `json:"color,omitempty"`
	WidthMM     float64 `json:"width_mm"`
	RotationDeg float64 `json:"rotation_deg"`
	// Aspect is height ÷ width for text stickers, measured by the browser
	// for the chosen font. Design stickers take it from the design.
	Aspect float64 `json:"aspect,omitempty"`
	// CutOffsetMM is this sticker's own cut line offset; nil uses the
	// sheet's.
	CutOffsetMM *float64 `json:"cut_offset_mm,omitempty"`
	// CutShape is a preset cut shape for a design sticker ("circle",
	// "square" or "rectangle") used in place of the cut line that
	// follows its artwork. Empty means follow the artwork.
	CutShape string `json:"cut_shape,omitempty"`
	// OutlineMM and OutlineColor add a colored band running inward from
	// the cut line. OutlineMM 0 means no outline.
	OutlineMM    float64 `json:"outline_mm,omitempty"`
	OutlineColor string  `json:"outline_color,omitempty"`
	// WashColor prints a design sticker in one color: dark parts of the
	// artwork take the color and light parts stay light. Empty means the
	// artwork's own colors.
	WashColor string `json:"wash_color,omitempty"`
	// BackgroundColor fills the sticker out to its cut line, behind the
	// artwork, instead of leaving it white. Empty means white.
	BackgroundColor string   `json:"background_color,omitempty"`
	XMM             *float64 `json:"x_mm,omitempty"`
	YMM             *float64 `json:"y_mm,omitempty"`
}

// Font is a built-in text sticker font (SPEC: web-safe fonts only). CSS is
// what the browser uses; the export renders with the metric-compatible
// Liberation fonts, so text measures the same.
type Font struct {
	Key, Name, CSS string
	Family         string // the font the export renders with
}

var Fonts = []Font{
	{"sans", "Sans serif", `"Liberation Sans", Arial, Helvetica, sans-serif`, "Liberation Sans"},
	{"serif", "Serif", `"Liberation Serif", "Times New Roman", Times, serif`, "Liberation Serif"},
	{"mono", "Monospace", `"Liberation Mono", "Courier New", Courier, monospace`, "Liberation Mono"},
}

// FontByKey returns a font, or the first one for unknown keys.
func FontByKey(k string) Font {
	for _, f := range Fonts {
		if f.Key == k {
			return f
		}
	}
	return Fonts[0]
}

// ColorByKey returns a color, or the first one for unknown keys.
func ColorByKey(k string) Color {
	for _, c := range Colors {
		if c.Key == k {
			return c
		}
	}
	return Colors[0]
}

// Color is a text sticker color: the sticker is filled with Fill and the
// text drawn in Ink.
type Color struct {
	Key, Name, Fill, Ink string
}

var Colors = []Color{
	{"coral", "Coral", "#FF5A4F", "#FFFFFF"},
	{"sun", "Sun", "#FFC83D", "#16233A"},
	{"teal", "Teal", "#12A594", "#FFFFFF"},
	{"violet", "Violet", "#7A5CFA", "#FFFFFF"},
	{"sky", "Sky", "#4DB6FF", "#16233A"},
	{"ink", "Ink", "#16233A", "#FFFFFF"},
	{"white", "White", "#FFFFFF", "#16233A"},
}

func fontOK(k string) bool  { return FontByKey(k).Key == k }
func colorOK(k string) bool { return ColorByKey(k).Key == k }

// ErrInvalid wraps problems with submitted sheet contents.
var ErrInvalid = errors.New("invalid sheet")

// CleanItems checks submitted items and normalizes them: rotation to
// -180..180, widths clamped to the allowed range, text trimmed.
func CleanItems(items []Item) ([]Item, error) {
	if len(items) > MaxItems {
		return nil, fmt.Errorf("%w: a sheet can hold up to %d items", ErrInvalid, MaxItems)
	}
	out := make([]Item, 0, len(items))
	for i, it := range items {
		if math.IsNaN(it.WidthMM) || math.IsNaN(it.RotationDeg) || math.IsInf(it.WidthMM, 0) || math.IsInf(it.RotationDeg, 0) {
			return nil, fmt.Errorf("%w: item %d has an invalid number", ErrInvalid, i)
		}
		it.WidthMM = math.Round(math.Min(math.Max(it.WidthMM, MinItemMM), MaxItemMM)*10) / 10
		it.RotationDeg = normalizeAngle(it.RotationDeg)
		it.XMM, it.YMM = cleanPosition(it.XMM, it.YMM)
		if it.CutOffsetMM != nil && !ValidOffset(*it.CutOffsetMM) {
			it.CutOffsetMM = nil
		}
		it.OutlineColor = strings.ToLower(it.OutlineColor)
		if !validOutline(it.OutlineMM, it.OutlineColor) {
			it.OutlineMM, it.OutlineColor = 0, ""
		}
		// Text stickers are always cut as their pill.
		if it.Type != ItemDesign || !cutline.ValidPreset(it.CutShape) {
			it.CutShape = ""
		}
		// Text stickers already have their own colors.
		it.WashColor = strings.ToLower(it.WashColor)
		if it.Type != ItemDesign || !hexColor.MatchString(it.WashColor) {
			it.WashColor = ""
		}
		it.BackgroundColor = strings.ToLower(it.BackgroundColor)
		if !hexColor.MatchString(it.BackgroundColor) {
			it.BackgroundColor = ""
		}
		switch it.Type {
		case ItemDesign:
			if it.DesignID <= 0 {
				return nil, fmt.Errorf("%w: item %d has no design", ErrInvalid, i)
			}
			it.Text, it.Font, it.Color, it.Aspect = "", "", "", 0
		case ItemText:
			it.DesignID = 0
			it.Text = strings.Join(strings.Fields(it.Text), " ")
			if it.Text == "" || utf8.RuneCountInString(it.Text) > MaxTextLen {
				return nil, fmt.Errorf("%w: text stickers need 1 to %d characters", ErrInvalid, MaxTextLen)
			}
			if !fontOK(it.Font) {
				it.Font = Fonts[0].Key
			}
			if !colorOK(it.Color) {
				it.Color = Colors[0].Key
			}
			if math.IsNaN(it.Aspect) || it.Aspect <= 0 {
				it.Aspect = 0.3
			}
			it.Aspect = math.Min(math.Max(it.Aspect, 0.05), 3)
		default:
			return nil, fmt.Errorf("%w: item %d has unknown type %q", ErrInvalid, i, it.Type)
		}
		out = append(out, it)
	}
	return out, nil
}

// maxPositionMM bounds stored positions. Stickers can't be dragged off the
// sheet, so anything far outside even the largest page is bad input.
const maxPositionMM = 1000.0

// cleanPosition keeps a position only if both coordinates are present and
// sensible, rounded to 0.1 mm.
func cleanPosition(x, y *float64) (*float64, *float64) {
	if x == nil || y == nil {
		return nil, nil
	}
	for _, v := range []float64{*x, *y} {
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > maxPositionMM {
			return nil, nil
		}
	}
	rx, ry := round1(*x), round1(*y)
	return &rx, &ry
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// normalizeAngle maps any angle to (-180, 180].
func normalizeAngle(a float64) float64 {
	a = math.Mod(a, 360)
	if a <= -180 {
		a += 360
	} else if a > 180 {
		a -= 360
	}
	return math.Round(a*10) / 10
}

// OffsetFor returns the cut line offset an item uses: its own, or the
// sheet's.
func (it Item) OffsetFor(sheetOffsetMM float64) float64 {
	if it.CutOffsetMM != nil {
		return *it.CutOffsetMM
	}
	return sheetOffsetMM
}

// MaxOutlineMM is the widest outline a sticker can have.
const MaxOutlineMM = 5.0

var hexColor = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// validOutline reports whether an outline width is one of the 0.5 mm steps
// up to MaxOutlineMM and its color is a lowercase #rrggbb.
func validOutline(mm float64, color string) bool {
	return mm > 0 && mm <= MaxOutlineMM && math.Mod(mm*2, 1) == 0 && hexColor.MatchString(color)
}

// OutlineWidth returns how wide the item's outline is drawn at the given cut
// offset; 0 means none. With a cut line that follows the artwork, the
// outline fills the border between the two, so it is never wider than the
// offset. A preset cut shape has room of its own inside it, so there the
// outline is a band of its full width, whatever the offset.
func (it Item) OutlineWidth(offsetMM float64) float64 {
	if it.OutlineMM <= 0 || it.OutlineColor == "" {
		return 0
	}
	if it.CutShape != "" {
		return it.OutlineMM
	}
	return math.Min(it.OutlineMM, offsetMM)
}

// ValidOffset reports whether an offset is one of the allowed steps.
func ValidOffset(mm float64) bool {
	return mm >= 0 && mm <= 5 && math.Mod(mm*2, 1) == 0
}

// DesignIDs lists the designs the items put on a sheet, in order, with
// repeats.
func DesignIDs(items []Item) []int64 {
	var ids []int64
	for _, it := range items {
		if it.Type == ItemDesign {
			ids = append(ids, it.DesignID)
		}
	}
	return ids
}
