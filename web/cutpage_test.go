package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/marcrleonard/stickerbed/cutsettings"
)

func TestGroupMaterials(t *testing.T) {
	kiss := func(name string) cutsettings.Setting { return cutsettings.Setting{Material: name, Cut: "kiss"} }
	through := func(name string) cutsettings.Setting { return cutsettings.Setting{Material: name, Cut: "through"} }
	tests := []struct {
		name string
		in   []cutsettings.Setting
		want string // name:kiss/through per material, as saved
	}{
		{"none", nil, ""},
		{"kiss only", []cutsettings.Setting{kiss("Matte")}, "Matte:k-"},
		{"through only", []cutsettings.Setting{through("Vinyl")}, "Vinyl:-t"},
		{"both", []cutsettings.Setting{kiss("Matte"), through("Matte")}, "Matte:kt"},
		{"case doesn't split a material", []cutsettings.Setting{kiss("Matte paper"), through("matte Paper")}, "Matte paper:kt"},
		{"order kept", []cutsettings.Setting{kiss("Glossy"), kiss("Matte"), through("Matte"), through("Vinyl")}, "Glossy:k- Matte:kt Vinyl:-t"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, m := range groupMaterials(tt.in) {
				k, th := "-", "-"
				if m.Kiss != nil {
					k = "k"
				}
				if m.Through != nil {
					th = "t"
				}
				got = append(got, m.Name+":"+k+th)
			}
			if s := strings.Join(got, " "); s != tt.want {
				t.Errorf("got %q, want %q", s, tt.want)
			}
		})
	}
}

// The test sheet page explains itself to anyone and lists a signed-in
// person's materials.
func TestTestSheetPage(t *testing.T) {
	site := newTestSite(t, nil)

	_, c := site.signIn(t, "tsheet")
	rec := site.do(http.MethodGet, "/test-sheet", "", c)
	if rec.Code != http.StatusOK {
		t.Fatalf("no materials: status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "None saved yet.") {
		t.Error("signed in, no materials: no empty message")
	}

	rec = site.do(http.MethodPost, "/cut/settings", `{"material":"Matte sticker paper","cut":"kiss","force":8,"speed":5,"depth":2,"passes":1}`, c)
	if rec.Code != http.StatusOK {
		t.Fatalf("saving a material: status %d: %s", rec.Code, rec.Body)
	}
	rec = site.do(http.MethodGet, "/test-sheet", "", c)
	body := rec.Body.String()
	for _, want := range []string{"Matte sticker paper", "force 8 · speed 5 · depth 2 · 1 pass", "Not tested"} {
		if !strings.Contains(body, want) {
			t.Errorf("signed in with a material: page lacks %q", want)
		}
	}
}
