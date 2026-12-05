package export

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
)

// piece is one sticker ready to draw, in millimeters within the print area.
type piece struct {
	CX, CY      float64 // center of the artwork
	W, H        float64 // artwork size before rotation
	RotationDeg float64
	// Cut is SVG path data for the cut line, with the artwork's top-left
	// corner at 0, 0.
	Cut string
	// Background fills the piece behind the artwork; empty means white.
	// An outlined piece is filled with OutlineColor out to its cut line,
	// with the background from OutlineInner inward. OutlineInner is empty
	// when the outline reaches the artwork. Bleed is the cut line pushed
	// out by BleedMM, set when color reaches the cut line; the layered SVG
	// fills out to it.
	Background   string
	OutlineColor string
	OutlineInner string
	Bleed        string
	Image        []byte
	ImageType    string // image/png or image/jpeg
	// For a PNG or JPEG design: its title, and how many times larger than
	// its pixels allow it prints (designs.Design.Enlargement). Zero for
	// SVG designs and text.
	Title    string
	Enlarged float64
}

// BleedMM is how far an outline or background color extends past the cut
// line in the layered SVG, so a slightly misaligned cut doesn't leave a white edge. The
// PNG can't carry a bleed (its edge is the cut line); Cricut Design Space
// and Silhouette Studio add their own when printing.
const BleedMM = 0.5

// printSVG is the document rendered to the PNG: each sticker is a white
// shape filled out to its cut line with the artwork on top, on a
// transparent page. Cricut Design Space and Silhouette Studio both cut
// along the edge of the non-transparent area, which is the cut line.
func printSVG(wMM, hMM float64, pieces []piece) []byte {
	var b bytes.Buffer
	openSVG(&b, wMM, hMM, false)
	for _, p := range pieces {
		openPiece(&b, p)
		writeBacking(&b, p, p.Cut, "#ffffff")
		writeImage(&b, p)
		b.WriteString("</g></g>\n")
	}
	b.WriteString("</svg>\n")
	return b.Bytes()
}

// layeredSVG has the artwork and the cut lines on separate named layers,
// for editors that import SVG with images (Silhouette Studio Designer
// Edition, Inkscape). Cut lines are hairline red strokes.
func layeredSVG(wMM, hMM float64, pieces []piece) []byte {
	var b bytes.Buffer
	openSVG(&b, wMM, hMM, true)
	b.WriteString(`<g id="print" inkscape:groupmode="layer" inkscape:label="Print">` + "\n")
	for _, p := range pieces {
		openPiece(&b, p)
		// White paper needs no backing here, only color does.
		if p.Bleed != "" {
			writeBacking(&b, p, p.Bleed, "")
		}
		writeImage(&b, p)
		b.WriteString("</g></g>\n")
	}
	b.WriteString("</g>\n")
	b.WriteString(`<g id="cut" inkscape:groupmode="layer" inkscape:label="Cut" fill="none" stroke="#ff0000" stroke-width="0.1">` + "\n")
	for _, p := range pieces {
		openPiece(&b, p)
		fmt.Fprintf(&b, `<path d="%s"/>`, p.Cut)
		b.WriteString("</g></g>\n")
	}
	b.WriteString("</g>\n</svg>\n")
	return b.Bytes()
}

func openSVG(b *bytes.Buffer, wMM, hMM float64, layers bool) {
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg"`)
	if layers {
		b.WriteString(` xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape"`)
	}
	w, h := num(wMM), num(hMM)
	fmt.Fprintf(b, ` width="%smm" height="%smm" viewBox="0 0 %s %s">`+"\n", w, h, w, h)
}

// openPiece starts two groups: one placing and rotating the sticker about
// its center, one moving the origin to the artwork's top-left corner.
func openPiece(b *bytes.Buffer, p piece) {
	fmt.Fprintf(b, `<g transform="translate(%s %s) rotate(%s)"><g transform="translate(%s %s)">`,
		num(p.CX), num(p.CY), num(p.RotationDeg), num(-p.W/2), num(-p.H/2))
}

// writeBacking draws what sits behind the artwork, out to outer: the
// background color (or paper, the color to use when the piece has none;
// empty draws nothing), with the outline as a band around it.
func writeBacking(b *bytes.Buffer, p piece, outer, paper string) {
	fill := p.Background
	if fill == "" {
		fill = paper
	}
	if p.OutlineColor == "" {
		if fill != "" {
			fmt.Fprintf(b, `<path d="%s" fill="%s"/>`, outer, fill)
		}
		return
	}
	fmt.Fprintf(b, `<path d="%s" fill="%s"/>`, outer, p.OutlineColor)
	if p.OutlineInner != "" {
		if fill == "" {
			fill = "#ffffff"
		}
		fmt.Fprintf(b, `<path d="%s" fill="%s"/>`, p.OutlineInner, fill)
	}
}

func writeImage(b *bytes.Buffer, p piece) {
	fmt.Fprintf(b, `<image x="0" y="0" width="%s" height="%s" preserveAspectRatio="none" href="data:%s;base64,`,
		num(p.W), num(p.H), p.ImageType)
	enc := base64.NewEncoder(base64.StdEncoding, b)
	_, _ = enc.Write(p.Image)
	_ = enc.Close()
	b.WriteString(`"/>`)
}

// textSVG draws a text sticker: a pill of the fill color with the text
// centered on it. Its proportions match the builder's (text one unit high,
// 0.35 of that above and below, 0.6 either side).
func textSVG(text, family, fill, ink string, wMM, hMM float64) []byte {
	fs := hMM / 1.7
	var esc bytes.Buffer
	_ = xml.EscapeText(&esc, []byte(text))
	var b bytes.Buffer
	openSVG(&b, wMM, hMM, false)
	fmt.Fprintf(&b, `<path d="%s" fill="%s"/>`, pillPath(wMM, hMM, 0), fill)
	fmt.Fprintf(&b, `<text x="%s" y="%s" text-anchor="middle" font-family="%s" font-weight="bold" font-size="%s" fill="%s">%s</text>`,
		num(wMM/2), num(hMM/2+0.35*fs), family, num(fs), ink, esc.String())
	b.WriteString("</svg>\n")
	return b.Bytes()
}

// pillPath is a rounded rectangle with fully round ends around a w × h
// pill, offset mm outside it, with the pill's top-left corner at 0, 0.
func pillPath(w, h, offset float64) string {
	x, y := -offset, -offset
	W, H := w+2*offset, h+2*offset
	r := math.Min(W, H) / 2
	return fmt.Sprintf("M%s %sH%sA%s %s 0 0 1 %s %sH%sA%s %s 0 0 1 %s %sZ",
		num(x+r), num(y), num(x+W-r), num(r), num(r), num(x+W-r), num(y+H),
		num(x+r), num(r), num(r), num(x+r), num(y))
}

// num formats a millimeter value with at most three decimals.
func num(v float64) string {
	v = math.Round(v*1000) / 1000
	if v == 0 {
		v = 0 // avoid "-0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}
