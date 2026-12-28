package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/razorpay/slashdocs/api/internal/auth"
	"github.com/razorpay/slashdocs/api/internal/repo"
)

type highlightBody struct {
	ID                 string      `json:"id"`
	DocumentID         string      `json:"document_id"`
	CreatedOnVersionID string      `json:"created_on_version_id"`
	Color              string      `json:"color"`
	Anchor             repo.Anchor `json:"anchor"`
	CurrentPlacement   struct {
		VersionID string `json:"version_id"`
		Status    string `json:"status"`
	} `json:"current_placement"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

func highlightsPath(docID string, more ...string) string {
	return "/v1/documents/" + docID + "/highlights" + strings.Join(more, "")
}

func highlightHeaders(p auth.Principal) map[string]string {
	return map[string]string{"Content-Type": "application/json", "X-Test-Principal": principalHeader(p)}
}

func listHighlights(t *testing.T, e *testEnv, docID string, p auth.Principal) []highlightBody {
	t.Helper()
	rr := do(t, e.h, http.MethodGet, highlightsPath(docID), "", highlightHeaders(p))
	assertStatus(t, rr, http.StatusOK)
	var out struct {
		Items []highlightBody `json:"items"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Items == nil {
		t.Fatalf("items = null, want a list: %s", rr.Body.String())
	}
	return out.Items
}

func createBody(versionID, color, quote string, extra string) string {
	return fmt.Sprintf(`{"version_id":%q,"color":%q,"anchor":{"quote":%q,"prefix":"","suffix":"","dom_path":"body","start_offset":0,"end_offset":%d}%s}`,
		versionID, color, quote, len(quote), extra)
}

func createHighlight(t *testing.T, e *testEnv, docID, versionID, color, quote, extra string, p auth.Principal) highlightBody {
	t.Helper()
	rr := do(t, e.h, http.MethodPost, highlightsPath(docID), createBody(versionID, color, quote, extra), highlightHeaders(p))
	assertStatus(t, rr, http.StatusCreated)
	var out highlightBody
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Create, list, recolor and delete work, with the shapes and the status
// codes of the contract.
func TestHighlightsCreateListRecolorDelete(t *testing.T) {
	e := newTestEnv(t)
	// A viewer can highlight.
	h := createHighlight(t, e, e.doc.ID, e.ver.ID, "amber", "fixture", "", fixtureViewer)
	if !strings.HasPrefix(h.ID, "hlt_") || h.DocumentID != e.doc.ID || h.CreatedOnVersionID != e.ver.ID || h.Color != "amber" ||
		h.Anchor.Quote != "fixture" || h.CreatedAt == "" || h.UpdatedAt == "" ||
		h.CurrentPlacement.Status != "attached" || h.CurrentPlacement.VersionID != e.ver.ID {
		t.Fatalf("created = %+v", h)
	}
	got := listHighlights(t, e, e.doc.ID, fixtureViewer)
	if len(got) != 1 || got[0].ID != h.ID || got[0].Color != "amber" || got[0].CurrentPlacement.Status != "attached" {
		t.Fatalf("list = %+v", got)
	}

	rr := do(t, e.h, http.MethodPatch, highlightsPath(e.doc.ID, "/", h.ID), `{"color":"red"}`, highlightHeaders(fixtureViewer))
	assertStatus(t, rr, http.StatusOK)
	var recolored highlightBody
	if err := json.Unmarshal(rr.Body.Bytes(), &recolored); err != nil {
		t.Fatal(err)
	}
	if recolored.ID != h.ID || recolored.Color != "red" || recolored.CreatedAt != h.CreatedAt {
		t.Fatalf("recolored = %+v", recolored)
	}
	for _, body := range []string{`{"color":"blue"}`, `{"color":""}`, `{}`, `nope`} {
		assertStatus(t, do(t, e.h, http.MethodPatch, highlightsPath(e.doc.ID, "/", h.ID), body, highlightHeaders(fixtureViewer)), http.StatusBadRequest)
	}

	rr = do(t, e.h, http.MethodDelete, highlightsPath(e.doc.ID, "/", h.ID), "", highlightHeaders(fixtureViewer))
	assertStatus(t, rr, http.StatusNoContent)
	if got := listHighlights(t, e, e.doc.ID, fixtureViewer); len(got) != 0 {
		t.Fatalf("list after delete = %+v", got)
	}
	assertStatus(t, do(t, e.h, http.MethodDelete, highlightsPath(e.doc.ID, "/", h.ID), "", highlightHeaders(fixtureViewer)), http.StatusNotFound)
	assertStatus(t, do(t, e.h, http.MethodPatch, highlightsPath(e.doc.ID, "/hlt_nope"), `{"color":"red"}`, highlightHeaders(fixtureViewer)), http.StatusNotFound)
}

// Two readers of one document never see, recolor, delete or trim the
// highlights of each other, and the owner of the document is a reader like
// the rest. A highlight of another reader answers as an id that is not there.
func TestHighlightsArePrivate(t *testing.T) {
	e := newTestEnv(t)
	ownerHl := createHighlight(t, e, e.doc.ID, e.ver.ID, "green", "fixture", "", fixtureOwner)
	viewerHl := createHighlight(t, e, e.doc.ID, e.ver.ID, "red", "fixture", "", fixtureViewer)

	if got := listHighlights(t, e, e.doc.ID, fixtureOwner); len(got) != 1 || got[0].ID != ownerHl.ID {
		t.Fatalf("owner's list = %+v", got)
	}
	if got := listHighlights(t, e, e.doc.ID, fixtureViewer); len(got) != 1 || got[0].ID != viewerHl.ID {
		t.Fatalf("viewer's list = %+v", got)
	}
	for _, tc := range []struct {
		name         string
		by           auth.Principal
		target, mine highlightBody
	}{{"viewer reaches for the owner's", fixtureViewer, ownerHl, viewerHl}, {"owner reaches for the viewer's", fixtureOwner, viewerHl, ownerHl}} {
		t.Run(tc.name, func(t *testing.T) {
			path := highlightsPath(e.doc.ID, "/", tc.target.ID)
			assertStatus(t, do(t, e.h, http.MethodPatch, path, `{"color":"amber"}`, highlightHeaders(tc.by)), http.StatusNotFound)
			assertStatus(t, do(t, e.h, http.MethodDelete, path, "", highlightHeaders(tc.by)), http.StatusNotFound)
			// A trim of the other's highlight is skipped, and a trim with
			// no anchors would delete it.
			for _, trim := range []string{`[]`, `[{"quote":"x"}]`} {
				extra := fmt.Sprintf(`,"trims":[{"id":%q,"anchors":%s}]`, tc.target.ID, trim)
				createHighlight(t, e, e.doc.ID, e.ver.ID, "amber", "fixture", extra, tc.by)
			}
		})
	}
	// Each still has its own, unchanged, and the new ones.
	for _, tc := range []struct {
		p    auth.Principal
		want highlightBody
	}{{fixtureOwner, ownerHl}, {fixtureViewer, viewerHl}} {
		var found *highlightBody
		for _, h := range listHighlights(t, e, e.doc.ID, tc.p) {
			if h.ID == tc.want.ID {
				found = &h
			}
		}
		if found == nil || found.Color != tc.want.Color || found.Anchor.Quote != "fixture" || found.UpdatedAt != tc.want.UpdatedAt {
			t.Fatalf("%s's highlight = %+v, want %+v", tc.p.ID, found, tc.want)
		}
	}
	// A highlight of another document answers 404 too.
	otherID, _ := e.createDocument("other", "<html><body>other</body></html>", fixtureOwner)
	assertStatus(t, do(t, e.h, http.MethodDelete, highlightsPath(otherID, "/", ownerHl.ID), "", highlightHeaders(fixtureOwner)), http.StatusNotFound)
	assertStatus(t, do(t, e.h, http.MethodPatch, highlightsPath(otherID, "/", ownerHl.ID), `{"color":"red"}`, highlightHeaders(fixtureOwner)), http.StatusNotFound)
}

// An anonymous caller gets 401 on all four routes, also on a public
// document, and a caller with no access is refused as on the comments.
func TestHighlightsNeedASignedInReader(t *testing.T) {
	e := newTestEnv(t)
	h := createHighlight(t, e, e.doc.ID, e.ver.ID, "green", "fixture", "", fixtureViewer)
	check := func(label string) {
		t.Helper()
		for _, r := range []struct{ method, path, body string }{
			{http.MethodGet, highlightsPath(e.doc.ID), ""},
			{http.MethodPost, highlightsPath(e.doc.ID), createBody(e.ver.ID, "green", "fixture", "")},
			{http.MethodPatch, highlightsPath(e.doc.ID, "/", h.ID), `{"color":"red"}`},
			{http.MethodDelete, highlightsPath(e.doc.ID, "/", h.ID), ""},
		} {
			rr := do(t, e.h, r.method, r.path, r.body, map[string]string{"Content-Type": "application/json"})
			if rr.Code != http.StatusUnauthorized {
				t.Fatalf("%s: anonymous %s %s = %d, want 401", label, r.method, r.path, rr.Code)
			}
		}
	}
	check("private document")
	e.shareWithAnyone("viewer")
	check("public document")

	// A reader with no role on the document is refused as on the comments.
	e2 := newTestEnv(t)
	want := do(t, e2.h, http.MethodGet, "/v1/documents/"+e2.doc.ID+"/comments", "", highlightHeaders(fixtureStranger)).Code
	if want != http.StatusForbidden {
		t.Fatalf("comments for a stranger = %d, want 403", want)
	}
	for _, r := range []struct{ method, path, body string }{
		{http.MethodGet, highlightsPath(e2.doc.ID), ""},
		{http.MethodPost, highlightsPath(e2.doc.ID), createBody(e2.ver.ID, "green", "fixture", "")},
		{http.MethodPatch, highlightsPath(e2.doc.ID, "/hlt_x"), `{"color":"red"}`},
		{http.MethodDelete, highlightsPath(e2.doc.ID, "/hlt_x"), ""},
	} {
		assertStatus(t, do(t, e2.h, r.method, r.path, r.body, highlightHeaders(fixtureStranger)), want)
	}
	assertStatus(t, do(t, e2.h, http.MethodGet, highlightsPath("doc_missing"), "", highlightHeaders(fixtureStranger)), http.StatusNotFound)
}

// Losing access hides the highlights, regaining it shows them, and deleting
// the document deletes the rows.
func TestHighlightsFollowAccessAndDocumentLifecycle(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	grant, err := e.store.CreateGrant(ctx, "document", e.doc.ID, fixtureUser, repo.RoleViewer, fixtureOwner)
	if err != nil {
		t.Fatal(err)
	}
	h := createHighlight(t, e, e.doc.ID, e.ver.ID, "green", "fixture", "", fixtureUser)
	if err := e.store.DeleteGrant(ctx, e.doc.ID, grant.ID, fixtureOwner); err != nil {
		t.Fatal(err)
	}
	for _, rr := range []int{
		do(t, e.h, http.MethodGet, highlightsPath(e.doc.ID), "", highlightHeaders(fixtureUser)).Code,
		do(t, e.h, http.MethodPatch, highlightsPath(e.doc.ID, "/", h.ID), `{"color":"red"}`, highlightHeaders(fixtureUser)).Code,
		do(t, e.h, http.MethodDelete, highlightsPath(e.doc.ID, "/", h.ID), "", highlightHeaders(fixtureUser)).Code,
	} {
		if rr != http.StatusForbidden {
			t.Fatalf("after the grant went, status = %d, want 403", rr)
		}
	}
	if _, err := e.store.CreateGrant(ctx, "document", e.doc.ID, fixtureUser, repo.RoleViewer, fixtureOwner); err != nil {
		t.Fatal(err)
	}
	if got := listHighlights(t, e, e.doc.ID, fixtureUser); len(got) != 1 || got[0].ID != h.ID || got[0].Color != "green" {
		t.Fatalf("after access came back = %+v, want the highlight", got)
	}

	assertStatus(t, do(t, e.h, http.MethodDelete, "/v1/documents/"+e.doc.ID, "", highlightHeaders(fixtureOwner)), http.StatusNoContent)
	var n int
	if err := e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM highlights WHERE document_id = $1`, e.doc.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("highlights after the document went = %d, %v; want 0", n, err)
	}
}

// A trim of zero, one and two anchors deletes, shrinks and splits, and the
// pieces keep their color and creation time. A trim of an id that is not
// there is skipped.
func TestHighlightTrimsDeleteShrinkAndSplit(t *testing.T) {
	e := newTestEnv(t)
	del := createHighlight(t, e, e.doc.ID, e.ver.ID, "green", "alpha", "", fixtureViewer)
	shrink := createHighlight(t, e, e.doc.ID, e.ver.ID, "amber", "beta gamma", "", fixtureViewer)
	split := createHighlight(t, e, e.doc.ID, e.ver.ID, "red", "one two three", "", fixtureViewer)
	extra := fmt.Sprintf(`,"trims":[{"id":%q,"anchors":[]},{"id":%q,"anchors":[{"quote":"gamma","start_offset":5,"end_offset":10}]},{"id":%q,"anchors":[{"quote":"one"},{"quote":"three"}]},{"id":"hlt_gone","anchors":[]}]`,
		del.ID, shrink.ID, split.ID)
	created := createHighlight(t, e, e.doc.ID, e.ver.ID, "green", "new", extra, fixtureViewer)

	byQuote := map[string]highlightBody{}
	for _, h := range listHighlights(t, e, e.doc.ID, fixtureViewer) {
		byQuote[h.Anchor.Quote] = h
	}
	if len(byQuote) != 4 || byQuote["new"].ID != created.ID {
		t.Fatalf("quotes = %v, want gamma, one, three, new and none for alpha", byQuote)
	}
	if h := byQuote["gamma"]; h.ID != shrink.ID || h.Color != "amber" || h.CreatedAt != shrink.CreatedAt {
		t.Fatalf("shrunk = %+v", h)
	}
	first, second := byQuote["one"], byQuote["three"]
	if first.ID != split.ID || second.ID == split.ID || second.ID == "" || second.ID == first.ID {
		t.Fatalf("split ids = %s and %s, want %s and a new one", first.ID, second.ID, split.ID)
	}
	for _, h := range []highlightBody{first, second} {
		if h.Color != "red" || h.CreatedAt != split.CreatedAt {
			t.Fatalf("piece = %+v, want red from %s", h, split.CreatedAt)
		}
	}
}

// A create that fails leaves the older highlights as they were.
func TestFailedHighlightCreateChangesNothing(t *testing.T) {
	e := newTestEnv(t)
	older := createHighlight(t, e, e.doc.ID, e.ver.ID, "green", "fixture", "", fixtureViewer)
	extra := fmt.Sprintf(`,"trims":[{"id":%q,"anchors":[]}]`, older.ID)
	// The version is not one of the document: the trim must not be applied.
	otherID, otherVersion := e.createDocument("other", "<html><body>other</body></html>", fixtureOwner)
	_ = otherID
	rr := do(t, e.h, http.MethodPost, highlightsPath(e.doc.ID), createBody(otherVersion, "red", "fixture", extra), highlightHeaders(fixtureViewer))
	assertStatus(t, rr, http.StatusNotFound)
	rr = do(t, e.h, http.MethodPost, highlightsPath(e.doc.ID), createBody("ver_nope", "red", "fixture", extra), highlightHeaders(fixtureViewer))
	assertStatus(t, rr, http.StatusNotFound)
	// A request that is not valid is refused before anything is read.
	rr = do(t, e.h, http.MethodPost, highlightsPath(e.doc.ID), createBody(e.ver.ID, "blue", "fixture", extra), highlightHeaders(fixtureViewer))
	assertStatus(t, rr, http.StatusBadRequest)
	got := listHighlights(t, e, e.doc.ID, fixtureViewer)
	if len(got) != 1 || got[0].ID != older.ID || got[0].Color != "green" || got[0].Anchor.Quote != "fixture" {
		t.Fatalf("highlights = %+v, want the older one as it was", got)
	}
}

// Each limit answers 400.
func TestHighlightLimits(t *testing.T) {
	e := newTestEnv(t)
	post := func(body string) int {
		return do(t, e.h, http.MethodPost, highlightsPath(e.doc.ID), body, highlightHeaders(fixtureViewer)).Code
	}
	trims := func(n, anchors int) string {
		items := make([]string, n)
		for i := range items {
			as := make([]string, anchors)
			for j := range as {
				as[j] = `{"quote":"x"}`
			}
			items[i] = fmt.Sprintf(`{"id":"hlt_%d","anchors":[%s]}`, i, strings.Join(as, ","))
		}
		return `,"trims":[` + strings.Join(items, ",") + `]`
	}
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"quote at the limit", createBody(e.ver.ID, "green", strings.Repeat("é", 20000), ""), http.StatusCreated},
		{"quote over the limit", createBody(e.ver.ID, "green", strings.Repeat("a", 20001), ""), http.StatusBadRequest},
		{"empty quote", createBody(e.ver.ID, "green", "", ""), http.StatusBadRequest},
		{"point anchor", fmt.Sprintf(`{"version_id":%q,"color":"green","anchor":{"quote":"x","point":{"target":"t","x":0,"y":0}}}`, e.ver.ID), http.StatusBadRequest},
		{"unknown color", createBody(e.ver.ID, "blue", "x", ""), http.StatusBadRequest},
		{"no color", createBody(e.ver.ID, "", "x", ""), http.StatusBadRequest},
		{"no version", createBody("", "green", "x", ""), http.StatusBadRequest},
		{"not json", `nope`, http.StatusBadRequest},
		{"100 trims", createBody(e.ver.ID, "green", "x", trims(100, 1)), http.StatusCreated},
		{"101 trims", createBody(e.ver.ID, "green", "x", trims(101, 1)), http.StatusBadRequest},
		{"2 anchors in a trim", createBody(e.ver.ID, "green", "x", trims(1, 2)), http.StatusCreated},
		{"3 anchors in a trim", createBody(e.ver.ID, "green", "x", trims(1, 3)), http.StatusBadRequest},
		{"trim anchor with no quote", createBody(e.ver.ID, "green", "x", `,"trims":[{"id":"hlt_1","anchors":[{"quote":""}]}]`), http.StatusBadRequest},
		{"trim with no id", createBody(e.ver.ID, "green", "x", `,"trims":[{"anchors":[]}]`), http.StatusBadRequest},
		{"trim id twice", createBody(e.ver.ID, "green", "x", `,"trims":[{"id":"hlt_1","anchors":[]},{"id":"hlt_1","anchors":[]}]`), http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := post(tc.body); got != tc.want {
				t.Fatalf("status = %d, want %d", got, tc.want)
			}
		})
	}

	// 1000 highlights of a reader in a document is the most.
	ctx := context.Background()
	other := newTestEnv(t)
	for i := range repo.MaxHighlights {
		if _, err := other.store.CreateHighlight(ctx, other.doc.ID, other.ver.ID, "green", repo.Anchor{Quote: "q" + strconv.Itoa(i)}, 0, nil, fixtureViewer); err != nil {
			t.Fatal(err)
		}
	}
	rr := do(t, other.h, http.MethodPost, highlightsPath(other.doc.ID), createBody(other.ver.ID, "green", "over", ""), highlightHeaders(fixtureViewer))
	assertStatus(t, rr, http.StatusBadRequest)
	// Another reader of the document has room.
	createHighlight(t, other, other.doc.ID, other.ver.ID, "green", "mine", "", fixtureOwner)
}

// The write routes have a budget of their own for each principal.
func TestHighlightWritesHaveABudget(t *testing.T) {
	e := newTestEnv(t)
	// A request that fails counts too.
	for i := range 300 {
		if got := do(t, e.h, http.MethodPost, highlightsPath(e.doc.ID), `{}`, highlightHeaders(fixtureViewer)).Code; got != http.StatusBadRequest {
			t.Fatalf("request %d: status = %d, want 400", i, got)
		}
	}
	if got := do(t, e.h, http.MethodPost, highlightsPath(e.doc.ID), `{}`, highlightHeaders(fixtureViewer)).Code; got != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", got)
	}
	if got := do(t, e.h, http.MethodPost, highlightsPath(e.doc.ID), `{}`, highlightHeaders(fixtureOwner)).Code; got != http.StatusBadRequest {
		t.Fatalf("another principal: status = %d, want 400", got)
	}
	// The reads have no budget of this kind.
	assertStatus(t, do(t, e.h, http.MethodGet, highlightsPath(e.doc.ID), "", highlightHeaders(fixtureViewer)), http.StatusOK)
}

// A highlight follows an edit before it and inside it, of any reader's, and
// when its text is deleted it keeps its quote and reports the placement of a
// comment on the same text.
func TestHighlightFollowsItsText(t *testing.T) {
	e := newTestEnv(t)
	html := "<html><body><p>Eleven kilo lima mike november.</p></body></html>"
	rr := push(t, e, e.doc.ID, e.ver.ID, html, fixtureOwner)
	assertStatus(t, rr, http.StatusCreated)
	var pushed struct {
		ID  string `json:"id"`
		Seq int64  `json:"seq"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &pushed); err != nil {
		t.Fatal(err)
	}
	body := func(color string) string {
		return fmt.Sprintf(`{"version_id":%q,"seq":%d,"color":%q,"anchor":{"quote":"kilo lima mike","prefix":"Eleven ","suffix":" november.","dom_path":"body","start_offset":7,"end_offset":21}}`, pushed.ID, pushed.Seq, color)
	}
	var ids []string
	for _, p := range []auth.Principal{fixtureViewer, fixtureOwner} {
		rr := do(t, e.h, http.MethodPost, highlightsPath(e.doc.ID), body("green"), highlightHeaders(p))
		assertStatus(t, rr, http.StatusCreated)
		ids = append(ids, jsonField(t, rr.Body.Bytes(), "id"))
	}
	// A comment on the same text, for the placement.
	crr := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments", fmt.Sprintf(`{"version_id":%q,"seq":%d,"body":"note","anchor":{"quote":"kilo lima mike","prefix":"Eleven ","suffix":" november.","dom_path":"body","start_offset":7,"end_offset":21}}`, pushed.ID, pushed.Seq), highlightHeaders(fixtureCommenter))
	assertStatus(t, crr, http.StatusCreated)
	commentID := jsonField(t, crr.Body.Bytes(), "id")

	// Text put in before the highlight moves it.
	typed := typeOp(t, e, e.doc.ID, fixtureEditor, pushed.Seq, "op_before", replaceAt(html, "Eleven", "Zero Eleven", 0))
	for _, p := range []auth.Principal{fixtureViewer, fixtureOwner} {
		got := listHighlights(t, e, e.doc.ID, p)
		if len(got) != 1 || got[0].Anchor.Quote != "kilo lima mike" || got[0].Anchor.StartOffset != 12 || got[0].CurrentPlacement.Status != "attached" {
			t.Fatalf("%s: after an edit before = %+v, want the quote at offset 12", p.ID, got)
		}
	}

	// Text typed inside it grows it.
	html = strings.Replace(html, "Eleven", "Zero Eleven", 1)
	typed = typeOp(t, e, e.doc.ID, fixtureEditor, typed.Seq, "op_inside", replaceAt(html, "lima", "liXXma", 0))
	got := listHighlights(t, e, e.doc.ID, fixtureViewer)
	if len(got) != 1 || got[0].Anchor.Quote != "kilo liXXma mike" || got[0].CurrentPlacement.Status != "attached" {
		t.Fatalf("after typing inside = %+v, want kilo liXXma mike", got)
	}

	// All of its text goes: the highlight keeps its quote, and reports what a
	// comment on the same text reports.
	html = strings.Replace(html, "lima", "liXXma", 1)
	typeOp(t, e, e.doc.ID, fixtureEditor, typed.Seq, "op_gone", replaceAt(html, "kilo liXXma mike ", "", 0))
	got = listHighlights(t, e, e.doc.ID, fixtureViewer)
	comment := findComment(t, listComments(t, e, ""), commentID)
	placement, _ := comment["current_placement"].(map[string]any)
	if len(got) != 1 || got[0].Anchor.Quote != "kilo liXXma mike" || got[0].CurrentPlacement.Status != placement["status"] || placement["status"] == "attached" {
		t.Fatalf("after the text went = %+v, comment placement %v; want the quote kept and the comment's status, not attached", got, placement["status"])
	}
	// The owner's own highlight moved the same way.
	if got := listHighlights(t, e, e.doc.ID, fixtureOwner); len(got) != 1 || got[0].ID != ids[1] || got[0].Anchor.Quote != "kilo liXXma mike" {
		t.Fatalf("owner's highlight = %+v", got)
	}
}

// Creating, recoloring, deleting and following a highlight adds no document
// event: the event stream goes to every reader.
func TestHighlightsAddNoDocumentEvent(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	const source = "<html><body>alpha beta gamma</body></html>"
	// A document with no comment, so that no follow has a thread to announce.
	docID, versionID := e.createDocument("events", source, fixtureOwner)
	revision := func() int64 {
		t.Helper()
		n, err := e.store.CurrentDocumentKVRevision(ctx, docID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	first := createHighlight(t, e, docID, versionID, "green", "beta", "", fixtureOwner)
	// The edit is an event of its own: count from after it.
	typeOp(t, e, docID, fixtureOwner, 1, "op_events", replaceAt(source, "alpha", "ALPHA ONE", 0))
	before := revision()

	assertStatus(t, do(t, e.h, http.MethodPatch, highlightsPath(docID, "/", first.ID), `{"color":"red"}`, highlightHeaders(fixtureOwner)), http.StatusOK)
	second := createHighlight(t, e, docID, versionID, "amber", "gamma", fmt.Sprintf(`,"seq":1,"trims":[{"id":%q,"anchors":[{"quote":"b"}]}]`, first.ID), fixtureOwner)
	// A list follows the highlights to the live document.
	if got := listHighlights(t, e, docID, fixtureOwner); len(got) != 2 {
		t.Fatalf("highlights = %+v, want 2", got)
	}
	assertStatus(t, do(t, e.h, http.MethodDelete, highlightsPath(docID, "/", second.ID), "", highlightHeaders(fixtureOwner)), http.StatusNoContent)
	if got := revision(); got != before {
		t.Fatalf("revision = %d after the highlight writes and the follow, want %d (no event)", got, before)
	}
}
