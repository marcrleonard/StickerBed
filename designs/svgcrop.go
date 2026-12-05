package designs

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"image"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var svgLength = regexp.MustCompile(`^\s*([0-9]*\.?[0-9]+)\s*([a-zA-Z]*)\s*$`)

// CropSVG narrows a sanitized SVG's canvas to box, which is in the pixels
// of a w×h drawing of the whole file. Only the root element's viewBox,
// width and height change, so the artwork stays a vector and keeps its
// physical size: a 100 mm wide file cropped to half its width becomes
// 50 mm wide.
//
// It reports false, leaving the file alone, when the canvas can't be
// mapped to the drawing with one scale: no viewBox and no plain pixel
// size, or a viewBox whose proportions differ from the drawing's.
func CropSVG(svg []byte, w, h int, box image.Rectangle) ([]byte, bool) {
	start, end, attrs, ok := rootTag(svg)
	if !ok || w <= 0 || h <= 0 || box.Empty() {
		return nil, false
	}
	get := func(name string) (string, bool) {
		for _, a := range attrs {
			if a.Name.Space == "" && a.Name.Local == name {
				return a.Value, true
			}
		}
		return "", false
	}
	widthNum, widthUnit, hasW := length(get("width"))
	heightNum, heightUnit, hasH := length(get("height"))

	// The canvas in the file's own units: its viewBox, or its pixel size.
	var vx, vy, vw, vh float64
	if vb, has := get("viewBox"); has {
		f := strings.FieldsFunc(vb, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' })
		if len(f) != 4 {
			return nil, false
		}
		var n [4]float64
		for i, s := range f {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return nil, false
			}
			n[i] = v
		}
		vx, vy, vw, vh = n[0], n[1], n[2], n[3]
	} else {
		pixels := func(u string) bool { return u == "" || u == "px" }
		if !hasW || !hasH || !pixels(widthUnit) || !pixels(heightUnit) {
			return nil, false
		}
		vw, vh = widthNum, heightNum
	}
	if vw <= 0 || vh <= 0 || math.Abs(vw/vh-float64(w)/float64(h)) > 0.01*float64(w)/float64(h) {
		return nil, false
	}
	scale := vw / float64(w) // file units per drawn pixel
	fracW, fracH := float64(box.Dx())/float64(w), float64(box.Dy())/float64(h)

	var tag bytes.Buffer
	tag.WriteString("<svg")
	for _, a := range attrs {
		if a.Name.Space == "" && (a.Name.Local == "viewBox" || a.Name.Local == "width" || a.Name.Local == "height") {
			continue
		}
		name := a.Name.Local
		if a.Name.Space != "" {
			name = a.Name.Space + ":" + name
		}
		tag.WriteString(" " + name + `="`)
		_ = xml.EscapeText(&tag, []byte(a.Value))
		tag.WriteString(`"`)
	}
	fmt.Fprintf(&tag, ` viewBox="%s %s %s %s"`, num(vx+float64(box.Min.X)*scale), num(vy+float64(box.Min.Y)*scale),
		num(float64(box.Dx())*scale), num(float64(box.Dy())*scale))
	// A size is kept, scaled down with the canvas, only if both sides had
	// one in real units. Percentages mean "fill the page" and are dropped.
	if hasW && hasH && widthUnit != "%" && heightUnit != "%" {
		fmt.Fprintf(&tag, ` width="%s%s" height="%s%s"`, num(widthNum*fracW), widthUnit, num(heightNum*fracH), heightUnit)
	}
	tag.WriteString(">")

	out := make([]byte, 0, len(svg)+64)
	out = append(out, svg[:start]...)
	out = append(out, tag.Bytes()...)
	return append(out, svg[end:]...), true
}

// rootTag finds the root element's start tag: its byte range and its
// attributes as written (namespace prefixes are kept in Name.Space).
func rootTag(svg []byte) (start, end int, attrs []xml.Attr, ok bool) {
	d := xml.NewDecoder(bytes.NewReader(svg))
	for {
		before := int(d.InputOffset())
		tok, err := d.RawToken()
		if err != nil {
			return 0, 0, nil, false
		}
		if el, isStart := tok.(xml.StartElement); isStart {
			end = int(d.InputOffset())
			// An empty root (<svg/>) has nothing to crop.
			if el.Name.Local != "svg" || bytes.HasSuffix(svg[before:end], []byte("/>")) {
				return 0, 0, nil, false
			}
			// The token may start with whitespace the decoder skipped.
			start = before + bytes.IndexByte(svg[before:end], '<')
			return start, end, el.Attr, true
		}
	}
}

// length splits an SVG length such as "210mm" into its number and unit.
func length(s string, present bool) (float64, string, bool) {
	if !present {
		return 0, "", false
	}
	m := svgLength.FindStringSubmatch(s)
	if m == nil {
		return 0, "", false
	}
	v, err := strconv.ParseFloat(m[1], 64)
	return v, m[2], err == nil && v > 0
}

// num formats a coordinate with up to four decimals.
func num(v float64) string {
	return strconv.FormatFloat(math.Round(v*1e4)/1e4, 'f', -1, 64)
}
