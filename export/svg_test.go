package export

import (
	"encoding/xml"
	"strings"
	"testing"

	"github.com/marcrleonard/stickerbed/sheets"
)

func TestNum(t *testing.T) {
	tests := []struct {
		in   float64
		want string
	}{{0, "0"}, {-0.0001, "0"}, {1.5, "1.5"}, {171.45, "171.45"}, {2.123456, "2.123"}, {-20, "-20"}}
	for _, tt := range tests {
		if got := num(tt.in); got != tt.want {
			t.Errorf("num(%v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestPillPath(t *testing.T) {
	tests := []struct {
		w, h, off float64
		want      string
	}{
		{80, 20, 0, "M10 0H70A10 10 0 0 1 70 20H10A10 10 0 0 1 10 0Z"},
		{80, 20, 2, "M10 -2H70A12 12 0 0 1 70 22H10A12 12 0 0 1 10 -2Z"},
	}
	for _, tt := range tests {
		if got := pillPath(tt.w, tt.h, tt.off); got != tt.want {
			t.Errorf("pillPath(%v, %v, %v) = %q, want %q", tt.w, tt.h, tt.off, got, tt.want)
		}
	}
}

var testPieces = []piece{
	{CX: 22, CY: 22, W: 40, H: 40, RotationDeg: 0, Cut: "M0 0L40 0L40 40Z", Image: []byte("png"), ImageType: "image/png"},
	{CX: 70, CY: 30, W: 30, H: 10, RotationDeg: -90, Cut: "M1 1Z", Image: []byte("jpg"), ImageType: "image/jpeg"},
}

func TestPrintSVG(t *testing.T) {
	out := string(printSVG(171.45, 234.95, testPieces))
	for _, want := range []string{
		`width="171.45mm" height="234.95mm" viewBox="0 0 171.45 234.95"`,
		`<g transform="translate(22 22) rotate(0)"><g transform="translate(-20 -20)"><path d="M0 0L40 0L40 40Z" fill="#ffffff"/><image`,
		`rotate(-90)"><g transform="translate(-15 -5)">`,
		`href="data:image/png;base64,cG5n"`,
		`href="data:image/jpeg;base64,anBn"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("print SVG missing %q", want)
		}
	}
	if strings.Contains(out, "registration") || strings.Contains(out, "stroke") {
		t.Error("print SVG should only fill cut shapes; the cutters' apps add their own marks")
	}
	wellFormed(t, out)
}

func TestLayeredSVG(t *testing.T) {
	out := string(layeredSVG(100, 100, testPieces))
	print := strings.Index(out, `inkscape:label="Print"`)
	cut := strings.Index(out, `inkscape:label="Cut"`)
	if print < 0 || cut < print {
		t.Fatal("want a Print layer followed by a Cut layer")
	}
	if strings.Count(out[print:cut], "<image") != 2 || strings.Count(out[print:cut], "<path") != 0 {
		t.Error("the Print layer should hold only the images")
	}
	if strings.Count(out[cut:], "<path") != 2 || !strings.Contains(out[cut:], `stroke="#ff0000"`) {
		t.Error("the Cut layer should hold one stroked path per sticker")
	}
	wellFormed(t, out)
}

func TestTextSVG(t *testing.T) {
	out := string(textSVG(`Tom & "Jerry" <3`, "Liberation Sans", "#FF5A4F", "#FFFFFF", 85, 17))
	for _, want := range []string{`font-family="Liberation Sans"`, `font-size="10"`, `fill="#FF5A4F"`, `Tom &amp; &#34;Jerry&#34; &lt;3`} {
		if !strings.Contains(out, want) {
			t.Errorf("text SVG missing %q:\n%s", want, out)
		}
	}
	wellFormed(t, out)
}

func wellFormed(t *testing.T, doc string) {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(doc))
	for {
		_, err := d.Token()
		if err != nil {
			if err.Error() != "EOF" {
				t.Fatalf("not well-formed XML: %v", err)
			}
			return
		}
	}
}

func TestPathPoints(t *testing.T) {
	got := pathPoints("M1 2L3 -4.5ZM10 0H20V5A2 2 0 0 1 22 7Z")
	want := [][2]float64{{1, 2}, {3, -4.5}, {10, 0}, {20, 0}, {20, 5}, {22, 7}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("point %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestInsideArea(t *testing.T) {
	m := sheets.Area{W: 100, H: 100}
	square := "M0 0L10 0L10 10L0 10Z" // a 10 × 10 cut around a 10 × 10 sticker
	tests := []struct {
		name   string
		cx, cy float64
		rot    float64
		want   bool
	}{
		{"middle", 50, 50, 0, true},
		{"along the top edge", 50, 5, 0, true},
		{"in the top-left corner", 5, 5, 0, true},
		{"past the right edge", 98, 50, 0, false},
		{"rotated 45 degrees near the edge pokes out", 4, 50, 45, false},
		{"rotated 45 degrees with room", 10, 50, 45, true},
	}
	for _, tt := range tests {
		p := piece{CX: tt.cx, CY: tt.cy, W: 10, H: 10, RotationDeg: tt.rot, Cut: square}
		if got := insideArea(m, p); got != tt.want {
			t.Errorf("%s: insideArea = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestOutlinedPiece(t *testing.T) {
	p := piece{CX: 22, CY: 22, W: 40, H: 40, Cut: "M0 0Z", OutlineColor: "#16233a", OutlineInner: "M1 1Z", Bleed: "M-1 -1Z", Image: []byte("png"), ImageType: "image/png"}
	print := string(printSVG(100, 100, []piece{p}))
	if want := `<path d="M0 0Z" fill="#16233a"/><path d="M1 1Z" fill="#ffffff"/><image`; !strings.Contains(print, want) {
		t.Errorf("print SVG missing %q: the PNG's outline must stop at the cut line", want)
	}
	layered := string(layeredSVG(100, 100, []piece{p}))
	if want := `<path d="M-1 -1Z" fill="#16233a"/><path d="M1 1Z" fill="#ffffff"/><image`; !strings.Contains(layered, want) {
		t.Errorf("layered SVG missing %q: its outline should bleed past the cut line", want)
	}
	wellFormed(t, print)
	wellFormed(t, layered)
}

func TestBackgroundPiece(t *testing.T) {
	base := piece{CX: 22, CY: 22, W: 40, H: 40, Cut: "M0 0Z", Bleed: "M-1 -1Z", Image: []byte("png"), ImageType: "image/png"}
	tests := []struct {
		name          string
		edit          func(*piece)
		print, layers string
	}{
		{"background only", func(p *piece) { p.Background = "#ffc83d" },
			`<path d="M0 0Z" fill="#ffc83d"/><image`, `<path d="M-1 -1Z" fill="#ffc83d"/><image`},
		{"background inside an outline", func(p *piece) { p.Background, p.OutlineColor, p.OutlineInner = "#ffc83d", "#16233a", "M1 1Z" },
			`<path d="M0 0Z" fill="#16233a"/><path d="M1 1Z" fill="#ffc83d"/><image`, `<path d="M-1 -1Z" fill="#16233a"/><path d="M1 1Z" fill="#ffc83d"/><image`},
		{"outline that reaches the artwork hides the background", func(p *piece) { p.Background, p.OutlineColor = "#ffc83d", "#16233a" },
			`<path d="M0 0Z" fill="#16233a"/><image`, `<path d="M-1 -1Z" fill="#16233a"/><image`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := base
			tt.edit(&p)
			if out := string(printSVG(100, 100, []piece{p})); !strings.Contains(out, tt.print) {
				t.Errorf("print SVG missing %q", tt.print)
			}
			if out := string(layeredSVG(100, 100, []piece{p})); !strings.Contains(out, tt.layers) {
				t.Errorf("layered SVG missing %q", tt.layers)
			}
		})
	}
	// A plain piece has a white backing in the PNG and none in the layers.
	plain := base
	plain.Bleed = ""
	if out := string(layeredSVG(100, 100, []piece{plain})); strings.Contains(out, `<path d="M0 0Z" fill=`) {
		t.Error("layered SVG drew a backing for a plain piece")
	}
}

func TestAddCut(t *testing.T) {
	cutAt := func(o float64) (string, error) { return "off " + num(o), nil }
	two := 2.0
	tests := []struct {
		name              string
		item              sheets.Item
		cut, inner, bleed string
		color             string
	}{
		{"no outline", sheets.Item{}, "off 1", "", "", ""},
		{"own offset", sheets.Item{CutOffsetMM: &two}, "off 2", "", "", ""},
		{"outline inside the border", sheets.Item{OutlineMM: 0.5, OutlineColor: "#ff0000"}, "off 1", "off 0.5", "off 1.5", "#ff0000"},
		{"outline fills the border", sheets.Item{OutlineMM: 3, OutlineColor: "#ff0000"}, "off 1", "", "off 1.5", "#ff0000"},
		{"outline on a preset shape keeps its width", sheets.Item{OutlineMM: 3, OutlineColor: "#ff0000", CutShape: "circle"}, "off 1", "off -2", "off 1.5", "#ff0000"},
		{"background color needs the bleed too", sheets.Item{BackgroundColor: "#ffc83d"}, "off 1", "", "off 1.5", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var p piece
			if err := addCut(&p, tt.item, 1, cutAt); err != nil {
				t.Fatal(err)
			}
			if p.Cut != tt.cut || p.OutlineInner != tt.inner || p.Bleed != tt.bleed || p.OutlineColor != tt.color {
				t.Errorf("got cut %q inner %q bleed %q color %q, want %q %q %q %q",
					p.Cut, p.OutlineInner, p.Bleed, p.OutlineColor, tt.cut, tt.inner, tt.bleed, tt.color)
			}
		})
	}
}
