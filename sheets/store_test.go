package sheets

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marcrleonard/stickerbed/database"
	"github.com/marcrleonard/stickerbed/users"
)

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
	owner, _ := us.DevSignIn(ctx, "sheet_owner_"+suffix)
	other, _ := us.DevSignIn(ctx, "sheet_other_"+suffix)
	defer pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, []int64{owner.ID, other.ID})

	st := NewStore(pool)
	id, err := st.Create(ctx, owner.ID, "Untitled sheet", 2)
	if err != nil {
		t.Fatal(err)
	}
	sh, err := st.Get(ctx, id)
	if err != nil || sh.Visibility != VisibilityPrivate || len(sh.Layout.Items) != 0 || sh.CutOffsetMM != 2 {
		t.Fatalf("new sheet = %+v, %v", sh, err)
	}
	if sh.VisibleTo(other.ID) || sh.VisibleTo(0) || !sh.VisibleTo(owner.ID) {
		t.Error("a new sheet should be private to its owner")
	}

	upd := Update{Name: "Garden", Visibility: VisibilityPublic, CutOffsetMM: 1.5,
		Items: []Item{{Type: ItemText, Text: "hi", Font: "sans", Color: "sky", WidthMM: 30, Aspect: 0.4}}}
	if err := st.Save(ctx, id, other.ID, upd); !errors.Is(err, ErrNotFound) {
		t.Errorf("save by other user: err = %v", err)
	}
	if err := st.Save(ctx, id, owner.ID, upd); err != nil {
		t.Fatal(err)
	}
	sh, _ = st.Get(ctx, id)
	if sh.Name != "Garden" || sh.CutOffsetMM != 1.5 || len(sh.Layout.Items) != 1 || sh.Layout.Items[0].Text != "hi" {
		t.Errorf("after save = %+v", sh)
	}

	// Concurrent adds all land.
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := st.AppendItem(ctx, id, owner.ID, Item{Type: ItemDesign, DesignID: int64(i + 1), WidthMM: 40}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	sh, _ = st.Get(ctx, id)
	if len(sh.Layout.Items) != 11 {
		t.Errorf("after 10 concurrent adds: %d items, want 11", len(sh.Layout.Items))
	}
	if err := st.AppendItem(ctx, id, other.ID, Item{Type: ItemDesign, DesignID: 1, WidthMM: 40}); !errors.Is(err, ErrNotFound) {
		t.Errorf("add by other user: err = %v", err)
	}

	pub, _ := st.ListByOwner(ctx, owner.ID, false)
	all, _ := st.ListByOwner(ctx, owner.ID, true)
	if len(pub) != 1 || len(all) != 1 {
		t.Errorf("public %d, all %d", len(pub), len(all))
	}
	if err := st.Delete(ctx, id, other.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete by other: %v", err)
	}
	if err := st.Delete(ctx, id, owner.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Get(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
}

func TestCopyName(t *testing.T) {
	if got := CopyName("Halloween sheet"); got != "Copy of Halloween sheet" {
		t.Errorf("CopyName = %q", got)
	}
	long := strings.Repeat("n", MaxNameLen)
	if got := CopyName(long); len([]rune(got)) != MaxNameLen || !strings.HasPrefix(got, "Copy of nnn") {
		t.Errorf("CopyName of a long name is %d characters: %q", len([]rune(got)), got)
	}
}

func TestListPublicAndCopy(t *testing.T) {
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
	us := users.NewStore(pool)
	suffix := fmt.Sprint(time.Now().UnixNano() % 1e9)
	owner, _ := us.DevSignIn(ctx, "pub_owner_"+suffix)
	other, _ := us.DevSignIn(ctx, "pub_other_"+suffix)
	defer pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, []int64{owner.ID, other.ID})

	st := NewStore(pool)
	text := func(n int) []Item {
		items := make([]Item, n)
		for i := range items {
			items[i] = Item{Type: ItemText, Text: "hi", Font: "sans", Color: "teal", WidthMM: 30, Aspect: 0.3}
		}
		return items
	}
	make1 := func(name, visibility string, items []Item) int64 {
		id, err := st.Create(ctx, owner.ID, name, 2)
		if err != nil {
			t.Fatal(err)
		}
		err = st.Save(ctx, id, owner.ID, Update{Name: name, Visibility: visibility, CutOffsetMM: 2, Items: items})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	tag := "zq" + suffix // unlikely to be in any other sheet's name
	small := make1(tag+" small 100%", VisibilityPublic, text(1))
	big := make1(tag+" big", VisibilityPublic, text(3))
	make1(tag+" secret", VisibilityPrivate, text(2))
	make1(tag+" empty", VisibilityPublic, nil)

	ids := func(o PublicOptions) []int64 {
		o.Limit = 10
		list, err := st.ListPublic(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, sh := range list {
			out = append(out, sh.ID)
		}
		return out
	}
	// Private and empty sheets are left out; the newest comes first.
	if got := ids(PublicOptions{Query: tag}); !slices.Equal(got, []int64{big, small}) {
		t.Errorf("newest first = %v, want [%d %d]", got, big, small)
	}
	if got := ids(PublicOptions{Query: tag + " SMALL"}); !slices.Equal(got, []int64{small}) {
		t.Errorf("search ignoring case = %v, want [%d]", got, small)
	}
	// "%" in a search is a literal percent sign, not a wildcard.
	if got := ids(PublicOptions{Query: tag + " small 100%"}); !slices.Equal(got, []int64{small}) {
		t.Errorf("search with %% = %v, want [%d]", got, small)
	}
	if got := ids(PublicOptions{Query: tag + "%big"}); len(got) != 0 {
		t.Errorf("%% matched as a wildcard: %v", got)
	}
	if list, _ := st.ListPublic(ctx, PublicOptions{Query: tag, BySize: true, Limit: 1}); len(list) != 1 || list[0].ID != big {
		t.Errorf("most stickers first, one row = %v", list)
	}

	src, _ := st.Get(ctx, big)
	copyID, err := st.Copy(ctx, src, other.ID, src.Layout.Items[:2])
	if err != nil {
		t.Fatal(err)
	}
	c, err := st.Get(ctx, copyID)
	if err != nil {
		t.Fatal(err)
	}
	if c.OwnerID != other.ID || c.Visibility != VisibilityPrivate || c.Name != "Copy of "+src.Name || len(c.Layout.Items) != 2 || c.CutOffsetMM != src.CutOffsetMM {
		t.Errorf("copy = owner %d, %s, %q, %d items", c.OwnerID, c.Visibility, c.Name, len(c.Layout.Items))
	}
	if after, _ := st.Get(ctx, big); len(after.Layout.Items) != 3 || after.OwnerID != owner.ID {
		t.Error("copying changed the original")
	}
}
