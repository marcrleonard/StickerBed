package cutsettings

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/marcrleonard/stickerbed/database"
	"github.com/marcrleonard/stickerbed/users"
)

func TestClean(t *testing.T) {
	good := Setting{Material: "Matte vinyl", Cut: CutKiss, Force: 8, Speed: 5, Depth: 2, Passes: 1}
	tests := []struct {
		name    string
		change  func(*Setting)
		wantErr string
	}{
		{"good", func(*Setting) {}, ""},
		{"through", func(s *Setting) { s.Cut = CutThrough }, ""},
		{"limits low", func(s *Setting) { s.Force, s.Speed, s.Depth, s.Passes = 1, 1, 0, 1 }, ""},
		{"limits high", func(s *Setting) { s.Force, s.Speed, s.Depth, s.Passes = 33, 30, 10, 3 }, ""},
		{"no name", func(s *Setting) { s.Material = "  \t " }, "name"},
		{"long name", func(s *Setting) { s.Material = strings.Repeat("é", MaxMaterialLen+1) }, "under"},
		{"longest name", func(s *Setting) { s.Material = strings.Repeat("é", MaxMaterialLen) }, ""},
		{"unknown cut", func(s *Setting) { s.Cut = "deep" }, "kiss"},
		{"force 0", func(s *Setting) { s.Force = 0 }, "force"},
		{"force 34", func(s *Setting) { s.Force = 34 }, "force"},
		{"speed 31", func(s *Setting) { s.Speed = 31 }, "speed"},
		{"depth -1", func(s *Setting) { s.Depth = -1 }, "depth"},
		{"depth 11", func(s *Setting) { s.Depth = 11 }, "depth"},
		{"passes 0", func(s *Setting) { s.Passes = 0 }, "passes"},
		{"passes 4", func(s *Setting) { s.Passes = 4 }, "passes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := good
			tt.change(&s)
			err := s.Clean()
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("unexpected error %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("error = %v, want one mentioning %q", err, tt.wantErr)
			}
		})
	}
}

func TestCleanTidiesName(t *testing.T) {
	s := Setting{Material: "  Matte \n  vinyl ", Cut: CutKiss, Force: 8, Speed: 5, Depth: 2, Passes: 1}
	if err := s.Clean(); err != nil || s.Material != "Matte vinyl" {
		t.Errorf("material = %q, %v", s.Material, err)
	}
}

func TestStore(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	m, err := database.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Up(ctx); err != nil {
		t.Fatal(err)
	}
	us := users.NewStore(pool)
	suffix := fmt.Sprint(time.Now().UnixNano() % 1e9)
	owner, _ := us.DevSignIn(ctx, "cuts_owner_"+suffix)
	other, _ := us.DevSignIn(ctx, "cuts_other_"+suffix)
	defer pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, []int64{owner.ID, other.ID})

	st := NewStore(pool)
	kiss, err := st.Save(ctx, owner.ID, Setting{Material: " Matte vinyl", Cut: CutKiss, Force: 8, Speed: 5, Depth: 2, Passes: 1})
	if err != nil || kiss.ID == 0 || kiss.Material != "Matte vinyl" {
		t.Fatalf("save = %+v, %v", kiss, err)
	}
	if _, err := st.Save(ctx, owner.ID, Setting{Material: "Matte vinyl", Cut: CutKiss, Force: 0, Speed: 5, Depth: 2, Passes: 1}); err == nil {
		t.Error("a bad setting was saved")
	}
	// The same material in other letters replaces the kiss cut.
	again, err := st.Save(ctx, owner.ID, Setting{Material: "MATTE vinyl", Cut: CutKiss, Force: 10, Speed: 4, Depth: 3, Passes: 1})
	if err != nil || again.ID != kiss.ID || again.Force != 10 || again.Material != "MATTE vinyl" {
		t.Errorf("save again = %+v, %v", again, err)
	}
	if _, err := st.Save(ctx, owner.ID, Setting{Material: "Matte vinyl", Cut: CutThrough, Force: 20, Speed: 3, Depth: 6, Passes: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Save(ctx, other.ID, Setting{Material: "Glossy", Cut: CutKiss, Force: 6, Speed: 5, Depth: 1, Passes: 1}); err != nil {
		t.Fatal(err)
	}

	list, err := st.List(ctx, owner.ID)
	if err != nil || len(list) != 2 || list[0].Cut != CutKiss || list[1].Cut != CutThrough || list[1].Passes != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list[0].Material != "Matte vinyl" || list[1].Material != "Matte vinyl" {
		t.Errorf("both cuts should take the latest name: %q, %q", list[0].Material, list[1].Material)
	}

	if err := st.Delete(ctx, other.ID, kiss.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete by someone else: %v", err)
	}
	if err := st.Delete(ctx, owner.ID, kiss.ID); err != nil {
		t.Error(err)
	}
	if err := st.Delete(ctx, owner.ID, kiss.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}
	list, _ = st.List(ctx, owner.ID)
	if len(list) != 1 {
		t.Errorf("after delete: %+v", list)
	}

	// The cap counts settings, but replacing one is still allowed.
	for i := len(list); i < MaxSettings; i++ {
		if _, err := st.Save(ctx, owner.ID, Setting{Material: fmt.Sprint("Paper ", i), Cut: CutKiss, Force: 8, Speed: 5, Depth: 2, Passes: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Save(ctx, owner.ID, Setting{Material: "One too many", Cut: CutKiss, Force: 8, Speed: 5, Depth: 2, Passes: 1}); !errors.Is(err, ErrTooMany) {
		t.Errorf("past the cap: %v", err)
	}
	if _, err := st.Save(ctx, owner.ID, Setting{Material: "paper 5", Cut: CutKiss, Force: 9, Speed: 5, Depth: 2, Passes: 1}); err != nil {
		t.Errorf("replacing at the cap: %v", err)
	}
}
