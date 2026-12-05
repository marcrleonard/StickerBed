package designs

import (
	"image"
	"strings"
	"testing"
)

func TestCropSVG(t *testing.T) {
	// Every file is drawn 200×100 and cropped to the box (50,20)-(150,70):
	// the middle half of the width and half of the height.
	box := image.Rect(50, 20, 150, 70)
	tests := []struct {
		name string
		in   string
		want string // the new root tag, or "" when the file can't be cropped
	}{
		{"viewBox only", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 400 200"><circle r="5"/></svg>`,
			`<svg xmlns="http://www.w3.org/2000/svg" viewBox="100 40 200 100">`},
		{"viewBox with an origin", `<svg viewBox="-10 -10 20 10"><circle r="5"/></svg>`,
			`<svg viewBox="-5 -8 10 5">`},
		{"physical size is scaled with the canvas", `<svg width="210mm" height="105mm" viewBox="0 0 2000 1000"><circle r="5"/></svg>`,
			`<svg viewBox="500 200 1000 500" width="105mm" height="52.5mm">`},
		{"pixel size without a viewBox", `<svg width="800" height="400px"><circle r="5"/></svg>`,
			`<svg viewBox="200 80 400 200" width="400" height="200px">`},
		{"percent size is dropped", `<svg width="100%" height="100%" viewBox="0 0 200 100"><circle r="5"/></svg>`,
			`<svg viewBox="50 20 100 50">`},
		{"other attributes and prefixes are kept", `<svg xmlns:xlink="http://www.w3.org/1999/xlink" id="a&amp;b" viewBox="0 0 200 100"><circle r="5"/></svg>`,
			`<svg xmlns:xlink="http://www.w3.org/1999/xlink" id="a&amp;b" viewBox="50 20 100 50">`},
		{"millimeters without a viewBox", `<svg width="200mm" height="100mm"><circle r="5"/></svg>`, ""},
		{"no size at all", `<svg><circle r="5"/></svg>`, ""},
		{"viewBox with other proportions", `<svg viewBox="0 0 100 100"><circle r="5"/></svg>`, ""},
		{"broken viewBox", `<svg viewBox="0 0 wide 100"><circle r="5"/></svg>`, ""},
		{"empty root", `<svg viewBox="0 0 200 100"/>`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := CropSVG([]byte(tt.in), 200, 100, box)
			if tt.want == "" {
				if ok {
					t.Fatalf("cropped to %s, want it left alone", got)
				}
				return
			}
			if !ok {
				t.Fatal("not cropped")
			}
			if !strings.HasPrefix(string(got), tt.want) || !strings.HasSuffix(string(got), `<circle r="5"/></svg>`) {
				t.Errorf("got  %s\nwant %s…", got, tt.want)
			}
		})
	}
}

func TestCropSVGKeepsProlog(t *testing.T) {
	in := "<?xml version=\"1.0\"?>\n<!-- made by hand -->\n<svg viewBox=\"0 0 200 100\"><g/></svg>\n"
	got, ok := CropSVG([]byte(in), 200, 100, image.Rect(0, 0, 100, 100))
	want := "<?xml version=\"1.0\"?>\n<!-- made by hand -->\n<svg viewBox=\"0 0 100 100\"><g/></svg>\n"
	if !ok || string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
