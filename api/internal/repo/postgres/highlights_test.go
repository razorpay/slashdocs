package postgres_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"

	"github.com/razorpay/slashdocs/api/internal/auth"
	"github.com/razorpay/slashdocs/api/internal/repo"
	pgrepo "github.com/razorpay/slashdocs/api/internal/repo/postgres"
	"github.com/razorpay/slashdocs/internal/render"
)

type highlightFixture struct {
	ctx        context.Context
	store      *pgrepo.Store
	doc        repo.Document
	ver        repo.Version
	owner, bob auth.Principal
}

func newHighlightFixture(t *testing.T) highlightFixture {
	t.Helper()
	ctx := context.Background()
	store := newStore(t)
	owner := auth.Principal{Type: auth.PrincipalUser, ID: "usr_hl_owner", Email: "hl-owner@example.com", Name: "Owner"}
	bob := auth.Principal{Type: auth.PrincipalUser, ID: "usr_hl_bob", Email: "hl-bob@example.com", Name: "Bob"}
	for _, p := range []auth.Principal{owner, bob} {
		if _, err := store.UpsertGoogleUser(ctx, p.ID, p.Email, p.Name, "sub-"+p.ID, ""); err != nil {
			t.Fatal(err)
		}
	}
	doc, ver, err := store.CreateDocument(ctx, owner, "Highlights", "", render.HTML, []byte("<html><body>alpha beta gamma</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	return highlightFixture{ctx, store, doc, ver, owner, bob}
}

func (f highlightFixture) create(t *testing.T, owner auth.Principal, color, quote string, trims ...repo.HighlightTrim) repo.Highlight {
	t.Helper()
	h, err := f.store.CreateHighlight(f.ctx, f.doc.ID, f.ver.ID, color, repo.Anchor{Quote: quote}, 0, trims, owner)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (f highlightFixture) list(t *testing.T, owner auth.Principal) []repo.Highlight {
	t.Helper()
	items, err := f.store.ListHighlights(f.ctx, f.doc.ID, owner)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

// A trim with no anchor deletes, one anchor shrinks, and two split. The
// pieces keep the color and the creation time, and the first keeps the id.
func TestPostgresHighlightTrims(t *testing.T) {
	f := newHighlightFixture(t)
	del := f.create(t, f.owner, "green", "alpha")
	shrink := f.create(t, f.owner, "amber", "beta gamma")
	split := f.create(t, f.owner, "red", "one two three")
	f.create(t, f.owner, "green", "new", repo.HighlightTrim{ID: del.ID},
		repo.HighlightTrim{ID: shrink.ID, Anchors: []repo.Anchor{{Quote: "gamma"}}},
		repo.HighlightTrim{ID: split.ID, Anchors: []repo.Anchor{{Quote: "one"}, {Quote: "three"}}},
		repo.HighlightTrim{ID: "hlt_gone", Anchors: nil})
	got := map[string]repo.Highlight{}
	for _, h := range f.list(t, f.owner) {
		got[h.Anchor.Quote] = h
	}
	if len(got) != 4 {
		t.Fatalf("highlights = %d, want 4 (shrunk, two pieces and the new one)", len(got))
	}
	if _, ok := got["alpha"]; ok {
		t.Error("a trim with no anchor left the highlight")
	}
	if h := got["gamma"]; h.ID != shrink.ID || h.Color != "amber" || h.CreatedAt != shrink.CreatedAt {
		t.Errorf("shrunk = %+v, want id %s, amber, created at %s", h, shrink.ID, shrink.CreatedAt)
	}
	first, second := got["one"], got["three"]
	if first.ID != split.ID || second.ID == split.ID || second.ID == "" {
		t.Errorf("split ids = %s, %s; want the first to keep %s and the second a new one", first.ID, second.ID, split.ID)
	}
	for _, h := range []repo.Highlight{first, second} {
		if h.Color != "red" || h.CreatedAt != split.CreatedAt || h.VersionID != split.VersionID {
			t.Errorf("piece %+v, want red, created at %s, on %s", h, split.CreatedAt, split.VersionID)
		}
	}
}

// Nobody gets, trims, recolors or deletes the highlight of another reader,
// and every attempt changes nothing.
func TestPostgresHighlightsBelongToTheirOwner(t *testing.T) {
	f := newHighlightFixture(t)
	mine := f.create(t, f.owner, "green", "alpha")
	if got := f.list(t, f.bob); len(got) != 0 {
		t.Fatalf("bob lists %d highlights of the owner", len(got))
	}
	if _, err := f.store.UpdateHighlightColor(f.ctx, f.doc.ID, mine.ID, "red", f.bob); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("recolor by bob = %v, want ErrNotFound", err)
	}
	if err := f.store.DeleteHighlight(f.ctx, f.doc.ID, mine.ID, f.bob); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("delete by bob = %v, want ErrNotFound", err)
	}
	// A wrong document is the same as a wrong owner.
	if err := f.store.DeleteHighlight(f.ctx, "doc_other", mine.ID, f.owner); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("delete in another document = %v, want ErrNotFound", err)
	}
	f.create(t, f.bob, "amber", "beta", repo.HighlightTrim{ID: mine.ID}, repo.HighlightTrim{ID: mine.ID, Anchors: []repo.Anchor{{Quote: "x"}}})
	got := f.list(t, f.owner)
	if len(got) != 1 || got[0] != mine {
		t.Fatalf("owner's highlights = %+v, want %+v", got, mine)
	}
}

// A create that fails leaves each older highlight as it was.
func TestPostgresFailedHighlightCreateChangesNothing(t *testing.T) {
	f := newHighlightFixture(t)
	older := f.create(t, f.owner, "green", "alpha beta")
	_, err := f.store.CreateHighlight(f.ctx, f.doc.ID, "ver_missing", "red", repo.Anchor{Quote: "beta"}, 0,
		[]repo.HighlightTrim{{ID: older.ID, Anchors: []repo.Anchor{{Quote: "alpha"}}}}, f.owner)
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("create on a version that is not there = %v, want ErrNotFound", err)
	}
	if got := f.list(t, f.owner); len(got) != 1 || got[0] != older {
		t.Fatalf("highlights after a failed create = %+v, want %+v", got, older)
	}
}

// The limit holds at the insert: a reader at the limit gets no more, a trim
// that deletes makes room, and a trim that splits does not.
func TestPostgresHighlightLimit(t *testing.T) {
	f := newHighlightFixture(t)
	var last repo.Highlight
	for i := range repo.MaxHighlights {
		last = f.create(t, f.owner, "green", "q"+strconv.Itoa(i))
	}
	if _, err := f.store.CreateHighlight(f.ctx, f.doc.ID, f.ver.ID, "red", repo.Anchor{Quote: "over"}, 0, nil, f.owner); !errors.Is(err, repo.ErrTooManyHighlights) {
		t.Fatalf("create over the limit = %v, want ErrTooManyHighlights", err)
	}
	if _, err := f.store.CreateHighlight(f.ctx, f.doc.ID, f.ver.ID, "red", repo.Anchor{Quote: "over"}, 0,
		[]repo.HighlightTrim{{ID: last.ID, Anchors: []repo.Anchor{{Quote: "a"}, {Quote: "b"}}}}, f.owner); !errors.Is(err, repo.ErrTooManyHighlights) {
		t.Fatalf("create over the limit by a split = %v, want ErrTooManyHighlights", err)
	}
	if got := f.list(t, f.owner); len(got) != repo.MaxHighlights {
		t.Fatalf("highlights after the refusals = %d, want %d", len(got), repo.MaxHighlights)
	}
	f.create(t, f.owner, "red", "over", repo.HighlightTrim{ID: last.ID})
	// The limit is for each reader.
	f.create(t, f.bob, "red", "bob")
}

// Creates at one time cannot pass the limit.
func TestPostgresConcurrentHighlightCreatesKeepTheLimit(t *testing.T) {
	f := newHighlightFixture(t)
	for i := range repo.MaxHighlights - 3 {
		f.create(t, f.owner, "green", "q"+strconv.Itoa(i))
	}
	var wg sync.WaitGroup
	results := make(chan error, 10)
	for i := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.store.CreateHighlight(f.ctx, f.doc.ID, f.ver.ID, "red", repo.Anchor{Quote: "c" + strconv.Itoa(i)}, 0, nil, f.owner)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	made := 0
	for err := range results {
		switch {
		case err == nil:
			made++
		case !errors.Is(err, repo.ErrTooManyHighlights):
			t.Fatalf("concurrent create: %v", err)
		}
	}
	if made != 3 || len(f.list(t, f.owner)) != repo.MaxHighlights {
		t.Fatalf("made %d of 10 concurrent creates and have %d highlights, want 3 and %d", made, len(f.list(t, f.owner)), repo.MaxHighlights)
	}
}

// The follow gives the anchors of the highlights of every reader, and a move
// applies only while the highlight is still on the seq that it started from.
// Deleting the document deletes the highlights.
func TestPostgresHighlightFollowAndDocumentDelete(t *testing.T) {
	f := newHighlightFixture(t)
	// A new document is at seq 1, so a highlight at seq 0 is behind it.
	f.create(t, f.owner, "green", "alpha")
	f.create(t, f.bob, "red", "beta")
	behind, err := f.store.HighlightAnchorsBehind(f.ctx, f.doc.ID)
	if err != nil || len(behind) != 2 {
		t.Fatalf("anchors behind = %v, %v; want both readers' highlights", behind, err)
	}
	moves := make([]repo.FollowedHighlight, len(behind))
	for i, b := range behind {
		b.Anchor.Quote += "!"
		moves[i] = b
	}
	if err := f.store.MoveHighlightAnchors(f.ctx, moves, 1); err != nil {
		t.Fatal(err)
	}
	// A second move from the old seq changes nothing.
	for i := range moves {
		moves[i].Anchor.Quote = "stale"
	}
	if err := f.store.MoveHighlightAnchors(f.ctx, moves, 1); err != nil {
		t.Fatal(err)
	}
	if got := f.list(t, f.owner); len(got) != 1 || got[0].Anchor.Quote != "alpha!" || got[0].Seq != 1 || got[0].Color != "green" {
		t.Fatalf("owner's highlights = %+v", got)
	}
	if got := f.list(t, f.bob); len(got) != 1 || got[0].Anchor.Quote != "beta!" || got[0].Seq != 1 {
		t.Fatalf("bob's highlights = %+v", got)
	}
	if behind, err := f.store.HighlightAnchorsBehind(f.ctx, f.doc.ID); err != nil || len(behind) != 0 {
		t.Fatalf("anchors behind after the move = %v, %v; want none", behind, err)
	}
	if err := f.store.DeleteDocument(f.ctx, f.doc.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := f.store.Pool().QueryRow(f.ctx, `SELECT count(*) FROM highlights`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("highlights after the document went = %d, %v; want 0", n, err)
	}
}
