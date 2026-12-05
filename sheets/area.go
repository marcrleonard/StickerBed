// Package sheets holds sticker sheets: their size, the auto-arrange
// layout, where registration marks go around them, and saved sheets.
package sheets

import (
	"fmt"
	"math"
	"strconv"
)

// A sheet is whatever size its owner chooses, up to MaxSheet. Fitting it
// on a machine's paper, with that machine's registration marks, is done
// when it is printed, not while it is designed.

// MaxSheet is the largest sheet, either way up: Cricut's print-then-cut
// limit (6.75 × 9.25 in), which also fits inside Silhouette's registration
// marks on Letter and A4. TestMaxSheetFitsCutters checks that.
var MaxSheet = Area{W: 171.45, H: 234.95}

// MinSheetMM is the shortest a sheet's side can be.
const MinSheetMM = 50.0

// SizePreset is a common sticker sheet size, portrait way up. Label is
// what the builder offers. A paper size (A6) has a Short name, which names
// it either way up; the others are named by their inches.
type SizePreset struct {
	Key   string
	Label string
	Short string
	W, H  float64
}

// SizePresets are offered in the builder, smallest first, each paper size
// beside its nearest inch size. A new sheet is the last, the largest. The
// common sizes come from what sticker sheets sell in.
var SizePresets = []SizePreset{
	{"3x4", "3 × 4 in", "", 76.2, 101.6},
	{"4x6", "4 × 6 in", "", 101.6, 152.4},
	{"a6", "A6 (105 × 148 mm)", "A6", 105, 148},
	{"5x7", "5 × 7 in", "", 127, 177.8},
	{"a5", "A5 (148 × 210 mm)", "A5", 148, 210},
	{"half-letter", "5.5 × 8.5 in", "", 139.7, 215.9},
	{"largest", "6.75 × 9.25 in", "", 171.45, 234.95},
}

// DefaultSize is the size of a new sheet.
var DefaultSize = Area{W: SizePresets[len(SizePresets)-1].W, H: SizePresets[len(SizePresets)-1].H}

// ValidSize reports whether a sheet can be w × h mm: no side shorter than
// MinSheetMM, and inside MaxSheet either way up.
func ValidSize(w, h float64) bool {
	short, long := math.Min(w, h), math.Max(w, h)
	return short >= MinSheetMM-eps && short <= MaxSheet.W+eps && long <= MaxSheet.H+eps
}

// SizeLabel names a w × h mm sheet: a paper size ("A6"), a preset's
// inches ("4 × 6 in", or "6 × 4 in" sideways), or millimeters.
func SizeLabel(w, h float64) string {
	for _, p := range SizePresets {
		if p.Short != "" && (sameMM(w, p.W) && sameMM(h, p.H) || sameMM(w, p.H) && sameMM(h, p.W)) {
			return p.Short
		}
		if sameMM(w, p.W) && sameMM(h, p.H) {
			return p.Label
		}
		if sameMM(w, p.H) && sameMM(h, p.W) {
			return fmt.Sprintf("%s × %s in", inchText(p.H), inchText(p.W))
		}
	}
	return fmt.Sprintf("%s × %s mm", mmText(w), mmText(h))
}

func sameMM(a, b float64) bool { return math.Abs(a-b) < 0.01 }

func inchText(mm float64) string {
	return strconv.FormatFloat(math.Round(mm/25.4*1000)/1000, 'f', -1, 64)
}

func mmText(mm float64) string {
	return strconv.FormatFloat(math.Round(mm*100)/100, 'f', -1, 64)
}

// Cutter is a brand of cutting machine. The brand decides which
// instructions a download shows; the file is the same.
type Cutter struct {
	Brand string // "cricut" or "silhouette"
	Short string // "Cricut"
	Name  string
	// InsetMM is how far from the page's top-left corner the image goes,
	// for apps where the user positions it (Silhouette).
	InsetMM float64
	// Papers are the brand's own print-then-cut areas, in mm.
	Papers []PaperArea
	Source string // where the numbers come from
}

// PaperArea is the area a brand can print and cut on one paper size,
// portrait way up, and the paper's own size.
type PaperArea struct {
	Paper            string
	UsableW, UsableH float64
	PaperW, PaperH   float64
}

// The registration marks the cutting page prints are Silhouette's kind: a
// square at the top left and corner brackets with 20 mm arms at the top
// right and bottom left. The square's corner is MarkInsetMM from the
// paper's top-left corner, and the marks are as far apart as Silhouette's
// area on that paper. Nothing may be cut within a MarkCornerMM square at
// each of the three marks.
const (
	MarkInsetMM  = 15.0
	MarkCornerMM = 22.0
)

// Cutters are shown in this order: Silhouette first, since it can cut
// straight from the site.
var Cutters = []Cutter{
	{
		Brand: "silhouette", Short: "Silhouette", Name: "Silhouette Cameo or Portrait", InsetMM: 15.875,
		Papers: []PaperArea{{"Letter", 184.15, 247.65, 215.9, 279.4}, {"A4", 178.25, 265.25, 210, 297}},
		Source: "Silhouette Studio default registration marks (0.625 in inset, 20 mm marks); needs checking on a real machine",
	},
	{
		Brand: "cricut", Short: "Cricut", Name: "Cricut Maker, Explore, Venture or Joy Xtra",
		Papers: []PaperArea{{"Letter", 171.45, 234.95, 215.9, 279.4}, {"A4", 171.45, 234.95, 210, 297}},
		Source: "Cricut: Print Then Cut images up to 6.75 × 9.25 in",
	},
}
