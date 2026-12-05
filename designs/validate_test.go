package designs

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"reflect"
	"strings"
	"testing"
)

// encodePNG makes a real PNG of the given color model.
func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCheckFile(t *testing.T) {
	transparent := encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 10, 10)))
	gray := encodePNG(t, image.NewGray(image.Rect(0, 0, 10, 10)))
	huge := encodePNG(t, image.NewNRGBA(image.Rect(0, 0, MaxDimension+1, 1)))
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 12, 8)), nil); err != nil {
		t.Fatal(err)
	}
	var tallJPG bytes.Buffer
	if err := jpeg.Encode(&tallJPG, image.NewGray(image.Rect(0, 0, 1, MaxDimension+1)), nil); err != nil {
		t.Fatal(err)
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>x</script><rect/></svg>`)
	tests := []struct {
		name       string
		data       []byte
		wantFormat string
		wantErr    error
	}{
		{"transparent png", transparent, FormatPNG, nil},
		{"png without alpha is fine", gray, FormatPNG, nil},
		{"png too wide", huge, "", ErrTooManyPixels},
		{"png too big", append(append([]byte{}, transparent...), make([]byte, MaxRasterBytes)...), "", ErrTooLarge},
		{"truncated png", transparent[:20], "", ErrBadImage},
		{"jpeg", jpg.Bytes(), FormatJPEG, nil},
		{"jpeg too tall", tallJPG.Bytes(), "", ErrTooManyPixels},
		{"truncated jpeg", jpg.Bytes()[:10], "", ErrBadImage},
		{"svg", svg, FormatSVG, nil},
		{"svg with BOM and whitespace", append([]byte("\xef\xbb\xbf\n "), svg...), FormatSVG, nil},
		{"broken svg", []byte("<svg"), "", ErrInvalidSVG},
		{"gif", []byte("GIF89a......"), "", ErrUnsupportedType},
		{"html pretending to be svg", []byte("<html><script>x</script></html>"), "", ErrInvalidSVG},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			format, stored, err := CheckFile(tt.data)
			if !errors.Is(err, tt.wantErr) || format != tt.wantFormat {
				t.Fatalf("got %q, %v; want %q, %v", format, err, tt.wantFormat, tt.wantErr)
			}
			if format == FormatSVG && bytes.Contains(stored, []byte("script")) {
				t.Error("stored SVG was not sanitized")
			}
		})
	}
}

func TestNormalizeTag(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Cats", "cats"},
		{" Space  Cat! ", "space-cat"},
		{"--retro--wave--", "retro-wave"},
		{"snake_case", "snake-case"},
		{"café", "caf"},
		{"日本", ""},
		{strings.Repeat("ab", 20), strings.Repeat("ab", 15)},
		{strings.Repeat("a", 29) + " b", strings.Repeat("a", 29)},
	}
	for _, tt := range tests {
		if got := NormalizeTag(tt.in); got != tt.want {
			t.Errorf("NormalizeTag(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestParseTags(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"cats, Dogs ,cats", []string{"cats", "dogs"}},
		{"#kawaii #planner", []string{"kawaii", "planner"}},
		{"one\ntwo, , ", []string{"one", "two"}},
		{"", nil},
	}
	for _, tt := range tests {
		if got := ParseTags(tt.in); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("ParseTags(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestParseDetails(t *testing.T) {
	valid := func(s string) bool { return s == "animals" || s == "space" || s == "food" || s == "retro" }
	tests := []struct {
		name       string
		title      string
		desc       string
		visibility string
		cats       []string
		tags       string
		wantErrs   []string
	}{
		{"ok", "  Moon   cat ", "", "public", []string{"space", "animals", "space"}, "moon, cat", nil},
		{"missing title", "  ", "", "private", nil, "", []string{"title"}},
		{"long title", strings.Repeat("é", MaxTitleLen+1), "", "public", nil, "", []string{"title"}},
		{"long description", "x", strings.Repeat("a", MaxDescLen+1), "public", nil, "", []string{"description"}},
		{"bad visibility", "x", "", "friends", nil, "", []string{"visibility"}},
		{"unknown category", "x", "", "public", []string{"nope"}, "", []string{"categories"}},
		{"too many categories", "x", "", "public", []string{"animals", "space", "food", "retro"}, "", []string{"categories"}},
		{"too many tags", "x", "", "public", nil, "a,b,c,d,e,f,g,h,i,j,k", []string{"tags"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, errs := ParseDetails(tt.title, tt.desc, tt.visibility, tt.cats, tt.tags, valid)
			for _, f := range tt.wantErrs {
				if errs[f] == "" {
					t.Errorf("want error on %s, got %v", f, errs)
				}
			}
			if len(tt.wantErrs) == 0 {
				if errs != nil {
					t.Fatalf("unexpected errors %v", errs)
				}
				if d.Title != "Moon cat" || !reflect.DeepEqual(d.Categories, []string{"space", "animals"}) || !reflect.DeepEqual(d.Tags, []string{"moon", "cat"}) {
					t.Errorf("got %+v", d)
				}
			}
		})
	}
}
