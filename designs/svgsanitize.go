package designs

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strings"
)

const (
	svgNS   = "http://www.w3.org/2000/svg"
	xlinkNS = "http://www.w3.org/1999/xlink"
)

// allowedSVGElements are the static drawing elements we keep. Anything else
// is dropped with its children: script, foreignObject, a, animation
// elements (which can rewrite attributes), feImage, editor metadata, and
// elements from other namespaces.
var allowedSVGElements = map[string]bool{
	"svg": true, "g": true, "defs": true, "symbol": true, "use": true, "title": true, "desc": true,
	"path": true, "rect": true, "circle": true, "ellipse": true, "line": true, "polyline": true, "polygon": true,
	"text": true, "tspan": true, "textPath": true,
	"linearGradient": true, "radialGradient": true, "stop": true, "pattern": true,
	"clipPath": true, "mask": true, "marker": true, "image": true, "style": true,
	"filter": true, "feBlend": true, "feColorMatrix": true, "feComponentTransfer": true, "feComposite": true,
	"feConvolveMatrix": true, "feDiffuseLighting": true, "feDisplacementMap": true, "feDistantLight": true,
	"feDropShadow": true, "feFlood": true, "feFuncA": true, "feFuncB": true, "feFuncG": true, "feFuncR": true,
	"feGaussianBlur": true, "feMerge": true, "feMergeNode": true, "feMorphology": true, "feOffset": true,
	"fePointLight": true, "feSpecularLighting": true, "feSpotLight": true, "feTile": true, "feTurbulence": true,
}

var (
	// url(...) references inside attribute values and CSS.
	cssURL = regexp.MustCompile(`(?i)url\(\s*['"]?\s*([^'")\s]*)`)
	// Embedded raster images are common in exported SVGs and are safe.
	safeDataImage = regexp.MustCompile(`^data:image/(png|jpeg|gif|webp);base64,[A-Za-z0-9+/=\s]*$`)
)

var (
	// Text keeps its whitespace as-is so the output stays readable.
	textEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	attrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;",
		"\n", "&#xA;", "\r", "&#xD;", "\t", "&#x9;")
)

// ErrInvalidSVG is returned for files that are not well-formed SVG. The
// message is safe to show to the uploader.
var ErrInvalidSVG = errors.New("this file is not a valid SVG")

// SanitizeSVG returns a copy of the SVG with everything that could run
// script, load external resources, or confuse a parser removed. The result
// is still only ever served as a download or rasterized, never inlined.
func SanitizeSVG(data []byte) ([]byte, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	// Non-UTF-8 files fail here instead of being guessed at.
	d.CharsetReader = nil

	var out bytes.Buffer
	// RawToken does not check nesting, so track open elements ourselves.
	var open []xml.Name
	skipDepth := 0 // >0 while inside a dropped element
	sawRoot := false
	inStyle := false
	var styleText strings.Builder

	for {
		tok, err := d.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, ErrInvalidSVG
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if sawRoot && len(open) == 0 {
				return nil, ErrInvalidSVG // a second root element
			}
			open = append(open, t.Name)
			if skipDepth > 0 {
				skipDepth++
				continue
			}
			if !sawRoot {
				if t.Name.Local != "svg" || (t.Name.Space != "" && t.Name.Space != "svg") {
					return nil, ErrInvalidSVG
				}
				sawRoot = true
				writeStart(&out, t, true)
				continue
			}
			if !keepElement(t.Name) {
				skipDepth = 1
				continue
			}
			writeStart(&out, t, false)
			if t.Name.Local == "style" {
				inStyle = true
				styleText.Reset()
			}
		case xml.EndElement:
			if len(open) == 0 || open[len(open)-1] != t.Name {
				return nil, ErrInvalidSVG
			}
			open = open[:len(open)-1]
			if skipDepth > 0 {
				skipDepth--
				continue
			}
			if inStyle && t.Name.Local == "style" {
				if css := styleText.String(); safeCSS(css) {
					out.WriteString(textEscaper.Replace(css))
				}
				inStyle = false
			}
			out.WriteString("</" + qualified(t.Name) + ">")
		case xml.CharData:
			switch {
			case skipDepth > 0:
			case inStyle:
				styleText.Write(t)
			case len(open) > 0:
				// Text outside the root element is dropped: XML allows only
				// whitespace there, and escaped whitespace is not whitespace.
				out.WriteString(textEscaper.Replace(string(t)))
			}
		case xml.Directive:
			// DOCTYPE can declare entities. Refuse it rather than strip it,
			// since nothing legitimate in a sticker needs one.
			if bytes.HasPrefix(bytes.TrimSpace(t), []byte("DOCTYPE")) {
				return nil, ErrInvalidSVG
			}
		case xml.Comment, xml.ProcInst:
			// dropped
		}
	}
	if !sawRoot || len(open) != 0 {
		return nil, ErrInvalidSVG
	}
	return out.Bytes(), nil
}

func keepElement(n xml.Name) bool {
	return (n.Space == "" || n.Space == "svg") && allowedSVGElements[n.Local]
}

func qualified(n xml.Name) string {
	if n.Space == "" {
		return n.Local
	}
	return n.Space + ":" + n.Local
}

// writeStart writes a start tag with only safe attributes. The root also
// gets the SVG and XLink namespace declarations, replacing any others.
func writeStart(out *bytes.Buffer, t xml.StartElement, root bool) {
	out.WriteString("<" + qualified(t.Name))
	if root {
		out.WriteString(` xmlns="` + svgNS + `" xmlns:xlink="` + xlinkNS + `"`)
	}
	for _, a := range t.Attr {
		if !keepAttr(t.Name.Local, a) {
			continue
		}
		out.WriteString(" " + qualified(a.Name) + `="` + attrEscaper.Replace(a.Value) + `"`)
	}
	out.WriteString(">")
}

func keepAttr(element string, a xml.Attr) bool {
	name := strings.ToLower(a.Name.Local)
	switch a.Name.Space {
	case "":
	case "xlink":
		if name != "href" && name != "title" {
			return false
		}
	case "xml":
		if name != "space" && name != "lang" {
			return false
		}
	default:
		return false // xmlns:*, inkscape:*, sodipodi:* and so on
	}
	if name == "xmlns" || strings.HasPrefix(name, "on") {
		return false
	}
	v := strings.TrimSpace(a.Value)
	if containsJavascriptURL(v) {
		return false
	}
	switch name {
	case "href":
		if strings.HasPrefix(v, "#") {
			return true
		}
		return element == "image" && safeDataImage.MatchString(v)
	case "style":
		return safeCSS(v)
	}
	return onlyFragmentURLs(v)
}

// safeCSS reports whether CSS text can only refer to things inside the
// document. Backslashes are refused because CSS escapes can disguise
// keywords.
func safeCSS(css string) bool {
	lower := strings.ToLower(css)
	for _, bad := range []string{"@import", "expression(", "javascript:", "-moz-binding", "behavior:", `\`} {
		if strings.Contains(lower, bad) {
			return false
		}
	}
	return onlyFragmentURLs(css)
}

func onlyFragmentURLs(s string) bool {
	for _, m := range cssURL.FindAllStringSubmatch(s, -1) {
		if !strings.HasPrefix(m[1], "#") {
			return false
		}
	}
	return true
}

func containsJavascriptURL(v string) bool {
	compact := strings.Map(func(r rune) rune {
		if r <= ' ' {
			return -1
		}
		return r
	}, strings.ToLower(v))
	return strings.Contains(compact, "javascript:") || strings.Contains(compact, "vbscript:")
}
