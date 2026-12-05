package designs

import (
	"encoding/xml"
	"errors"
	"strings"
	"testing"
)

func TestSanitizeSVG(t *testing.T) {
	const open = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">`
	tests := []struct {
		name       string
		in         string
		mustHave   []string
		mustNotHas []string
	}{
		{
			name:     "plain shapes survive",
			in:       open + `<g fill="red"><circle cx="5" cy="5" r="4"/></g></svg>`,
			mustHave: []string{`<circle cx="5" cy="5" r="4"></circle>`, `fill="red"`, `viewBox="0 0 10 10"`},
		},
		{
			name:       "script removed with its contents",
			in:         open + `<script>alert(1)</script><rect width="1"/></svg>`,
			mustHave:   []string{`<rect width="1">`},
			mustNotHas: []string{"script", "alert"},
		},
		{
			name:       "nested children of dropped element are dropped",
			in:         open + `<foreignObject><g><div xmlns="http://www.w3.org/1999/xhtml">hi</div></g></foreignObject><rect/></svg>`,
			mustHave:   []string{"<rect>"},
			mustNotHas: []string{"foreignObject", "hi", "<g>"},
		},
		{
			name:       "event handlers removed in any case",
			in:         `<svg xmlns="http://www.w3.org/2000/svg" onload="x()"><rect onClick="y()" ONMOUSEOVER="z()"/></svg>`,
			mustNotHas: []string{"x()", "y()", "z()"},
		},
		{
			name:       "external href removed, fragment kept",
			in:         open + `<use href="https://evil.example/a.svg#x"/><use xlink:href="#shape"/></svg>`,
			mustHave:   []string{`xlink:href="#shape"`},
			mustNotHas: []string{"evil.example"},
		},
		{
			name:       "javascript href removed even with whitespace",
			in:         open + `<image href=" java&#x09;script:alert(1)"/></svg>`,
			mustNotHas: []string{"script"},
		},
		{
			name:     "embedded png kept on image",
			in:       open + `<image href="data:image/png;base64,iVBORw0KGgo=" width="1" height="1"/></svg>`,
			mustHave: []string{`href="data:image/png;base64,iVBORw0KGgo="`},
		},
		{
			name:       "data html removed",
			in:         open + `<image href="data:text/html;base64,PHNjcmlwdD4="/></svg>`,
			mustNotHas: []string{"data:text"},
		},
		{
			name:       "external url in paint removed, fragment kept",
			in:         open + `<rect fill="url(http://evil.example/p)"/><rect fill="url(#grad)"/></svg>`,
			mustHave:   []string{`fill="url(#grad)"`},
			mustNotHas: []string{"evil.example"},
		},
		{
			name:       "style element with import emptied",
			in:         open + `<style>@import url(http://evil.example/x.css); .a{fill:red}</style></svg>`,
			mustHave:   []string{"<style></style>"},
			mustNotHas: []string{"evil.example", "fill:red"},
		},
		{
			name:     "safe style element and CDATA kept",
			in:       open + `<style><![CDATA[.a{fill:#f00} .b>.c{stroke:url(#g)}]]></style></svg>`,
			mustHave: []string{"<style>.a{fill:#f00} .b&gt;.c{stroke:url(#g)}</style>"},
		},
		{
			name:       "style attribute with escapes removed",
			in:         open + `<rect style="fill:\75 rl(http://evil.example)"/><rect style="fill:red"/></svg>`,
			mustHave:   []string{`style="fill:red"`},
			mustNotHas: []string{"evil.example"},
		},
		{
			name:       "editor namespaces stripped",
			in:         `<svg xmlns="http://www.w3.org/2000/svg" xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape" xmlns:sodipodi="http://sodipodi.sourceforge.net/DTD/sodipodi-0.dtd"><sodipodi:namedview/><g inkscape:label="Layer 1"><path d="M0 0"/></g></svg>`,
			mustHave:   []string{`<path d="M0 0">`},
			mustNotHas: []string{"inkscape", "sodipodi"},
		},
		{
			name:       "animation removed",
			in:         open + `<a href="#x"><rect/></a><set attributeName="href" to="javascript:alert(1)"/><animate attributeName="x"/></svg>`,
			mustNotHas: []string{"<a", "set", "animate", "alert"},
		},
		{
			name:       "comments and processing instructions removed",
			in:         `<?xml version="1.0"?><?xml-stylesheet href="http://evil.example/x.css"?><!-- hi -->` + open + `<rect/></svg>`,
			mustNotHas: []string{"evil.example", "hi", "<?"},
		},
		{
			name:       "whitespace kept literally, nothing after the root",
			in:         "<svg xmlns=\"http://www.w3.org/2000/svg\">\n  <text>a &amp; b</text>\n</svg>\n\n",
			mustHave:   []string{">\n  <text>a &amp; b</text>\n</svg>"},
			mustNotHas: []string{"&#xA;"},
		},
		{
			name:     "missing namespace is added",
			in:       `<svg viewBox="0 0 1 1"><rect/></svg>`,
			mustHave: []string{`xmlns="http://www.w3.org/2000/svg"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := SanitizeSVG([]byte(tt.in))
			if err != nil {
				t.Fatal(err)
			}
			s := string(out)
			for _, want := range tt.mustHave {
				if !strings.Contains(s, want) {
					t.Errorf("output missing %q:\n%s", want, s)
				}
			}
			for _, bad := range tt.mustNotHas {
				if strings.Contains(s, bad) {
					t.Errorf("output still contains %q:\n%s", bad, s)
				}
			}
			// The output must be exactly one well-formed svg element and
			// sanitize to itself.
			if !strings.HasPrefix(s, "<svg ") || !strings.HasSuffix(s, "</svg>") {
				t.Errorf("output has content outside the root element:\n%q", s)
			}
			if err := xml.Unmarshal(out, new(struct{})); err != nil {
				t.Errorf("output is not well-formed: %v\n%s", err, s)
			}
			again, err := SanitizeSVG(out)
			if err != nil || string(again) != s {
				t.Errorf("sanitizing twice changed the output or failed (%v)", err)
			}
		})
	}
}

func TestSanitizeSVGRejects(t *testing.T) {
	tests := []struct{ name, in string }{
		{"not xml", "hello"},
		{"html root", `<html><body>hi</body></html>`},
		{"entity declarations", `<!DOCTYPE svg [<!ENTITY a "aaaa">]><svg xmlns="http://www.w3.org/2000/svg"><text>&a;</text></svg>`},
		{"unclosed", `<svg xmlns="http://www.w3.org/2000/svg"><g>`},
		{"empty", ``},
		{"mismatched tags", `<svg xmlns="http://www.w3.org/2000/svg"><g></rect></svg>`},
		{"two roots", `<svg xmlns="http://www.w3.org/2000/svg"></svg><svg></svg>`},
		{"latin-1 encoding", `<?xml version="1.0" encoding="ISO-8859-1"?><svg/>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := SanitizeSVG([]byte(tt.in)); !errors.Is(err, ErrInvalidSVG) {
				t.Errorf("err = %v, want ErrInvalidSVG", err)
			}
		})
	}
}
