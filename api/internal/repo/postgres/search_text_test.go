package postgres_test

import (
	"context"
	"strings"
	"testing"

	"github.com/razorpay/slashdocs/api/internal/auth"
	"github.com/razorpay/slashdocs/api/internal/blob"
	"github.com/razorpay/slashdocs/api/internal/repo"
	pgrepo "github.com/razorpay/slashdocs/api/internal/repo/postgres"
	"github.com/razorpay/slashdocs/api/internal/testdb"
	"github.com/razorpay/slashdocs/internal/render"
)

func TestPostgresSearchDocumentText(t *testing.T) {
	ctx := context.Background()
	blobs := blob.NewMemory()
	store, err := pgrepo.ConnectWithBlob(ctx, testdb.New(t), blobs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	owner := auth.Principal{Type: auth.PrincipalUser, ID: "usr_text_owner", Email: "text-owner@test.com"}
	create := func(title, body string) repo.Document {
		t.Helper()
		doc, _, err := store.CreateDocument(ctx, owner, title, "", render.HTML, []byte("<html><body>"+body+"<script>secret</script></body></html>"))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	incident := create("Q3 incident review", "<p>The error budget for checkout was exceeded twice.</p>")
	budget := create("Budget plan", "<p>Planning notes.</p>")
	search := func(terms, excluded []string) []repo.Document {
		t.Helper()
		results, _, err := store.SearchDocuments(ctx, owner, repo.DocumentSearch{Terms: terms, ExcludedTerms: excluded}, false, repo.Page{Limit: 25})
		if err != nil {
			t.Fatal(err)
		}
		return results
	}
	ids := func(results []repo.Document) string {
		var out []string
		for _, r := range results {
			out = append(out, r.ID)
		}
		return strings.Join(out, ",")
	}

	for _, tc := range []struct {
		name     string
		terms    []string
		excluded []string
		want     []repo.Document
	}{
		{name: "a title word ranks first", terms: []string{"budget"}, want: []repo.Document{budget, incident}},
		{name: "stems and prefixes", terms: []string{"exceed", "check"}, want: []repo.Document{incident}},
		{name: "title and text words together", terms: []string{"incident", "twice"}, want: []repo.Document{incident}},
		{name: "phrase", terms: []string{"error budget"}, want: []repo.Document{incident}},
		{name: "phrase in the wrong order", terms: []string{"budget error"}},
		{name: "exclusion", terms: []string{"budget"}, excluded: []string{"checkout"}, want: []repo.Document{budget}},
		// Without ranked words, the latest update comes first.
		{name: "stop words only", terms: []string{"the"}, want: []repo.Document{budget, incident}},
		{name: "scripts are not text", terms: []string{"secret"}},
	} {
		results := search(tc.terms, tc.excluded)
		if got, want := ids(results), ids(tc.want); got != want {
			t.Errorf("%s: results = %s, want %s", tc.name, got, want)
		}
	}

	results := search([]string{"budget"}, nil)
	if got := results[1].Snippet; !strings.Contains(got, "\x02budget\x03") {
		t.Errorf("snippet = %q, want the match marked", got)
	}
	if got := results[0].Snippet; got != "" {
		t.Errorf("title-only match snippet = %q, want empty", got)
	}

	// Versions from before content search have no text until they are indexed.
	if _, err := store.Pool().Exec(ctx, `UPDATE versions SET search_text = NULL`); err != nil {
		t.Fatal(err)
	}
	// A missing blob is indexed as empty text.
	if err := blobs.Delete(ctx, "docs/"+budget.ID+"/"+budget.CurrentVersionID+".html"); err != nil {
		t.Fatal(err)
	}
	if got := ids(search([]string{"twice"}, nil)); got != "" {
		t.Fatalf("unindexed search = %s, want no results", got)
	}
	indexed, err := store.IndexVersions(ctx)
	if err != nil || indexed != 2 {
		t.Fatalf("IndexVersions() = %d, %v, want 2 versions", indexed, err)
	}
	if got, want := ids(search([]string{"twice"}, nil)), incident.ID; got != want {
		t.Fatalf("indexed search = %s, want %s", got, want)
	}
	if indexed, err := store.IndexVersions(ctx); err != nil || indexed != 0 {
		t.Fatalf("second IndexVersions() = %d, %v, want nothing to do", indexed, err)
	}

	// Documents from before search_vector have none until they are indexed.
	if _, err := store.Pool().Exec(ctx, `UPDATE documents SET search_vector = NULL`); err != nil {
		t.Fatal(err)
	}
	if got := ids(search([]string{"twice"}, nil)); got != "" {
		t.Fatalf("unindexed document search = %s, want no results", got)
	}
	if indexed, err := store.IndexDocuments(ctx); err != nil || indexed != 2 {
		t.Fatalf("IndexDocuments() = %d, %v, want 2 documents", indexed, err)
	}
	if got, want := ids(search([]string{"incident", "twice"}, nil)), incident.ID; got != want {
		t.Fatalf("indexed document search = %s, want %s", got, want)
	}

	// A new title and a new version replace the old words.
	forecast := "Forecast"
	if _, err := store.ChangeDocument(ctx, budget.ID, repo.DocumentChange{Title: &forecast}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.SaveVersion(ctx, incident.ID, incident.CurrentVersionID, nil, owner, repo.Upload([]byte("<p>Rollback notes.</p>"), "")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ term, want string }{
		{"forecast", budget.ID}, {"plan", ""}, {"rollback", incident.ID}, {"twice", ""},
	} {
		if got := ids(search([]string{tc.term}, nil)); got != tc.want {
			t.Errorf("search %q after changes = %s, want %s", tc.term, got, tc.want)
		}
	}
}

func TestPostgresSearchRanksTitlesThenLatest(t *testing.T) {
	ctx := context.Background()
	store, err := pgrepo.ConnectWithBlob(ctx, testdb.New(t), blob.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	owner := auth.Principal{Type: auth.PrincipalUser, ID: "usr_rank_owner", Email: "rank-owner@test.com"}
	create := func(title, body string) repo.Document {
		t.Helper()
		doc, _, err := store.CreateDocument(ctx, owner, title, "", render.HTML, []byte("<html><body>"+body+"</body></html>"))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	// Oldest first. The text of "often" has the word more often than any
	// other document, which does not rank it higher: among documents that
	// match in the text only, the latest comes first.
	inTitle := create("Rollout plan", "<p>Notes.</p>")
	often := create("Weekly report", "<p>rollout rollout rollout rollout rollout</p>")
	latest := create("Status", "<p>One rollout.</p>")
	partialTitle := create("Rollout checklist", "<p>Steps.</p>")

	results, _, err := store.SearchDocuments(ctx, owner, repo.DocumentSearch{Terms: []string{"rollout"}}, false, repo.Page{Limit: 25})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range results {
		got = append(got, r.ID)
	}
	want := []string{partialTitle.ID, inTitle.ID, latest.ID, often.ID}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("results = %v, want title matches first (latest first), then text matches (latest first): %v", got, want)
	}

	// With several words, a title that has more of them ranks higher than a
	// title that has one, and both rank above text-only matches.
	results, _, err = store.SearchDocuments(ctx, owner, repo.DocumentSearch{Terms: []string{"rollout", "plan"}}, false, repo.Page{Limit: 25})
	if err != nil {
		t.Fatal(err)
	}
	got = got[:0]
	for _, r := range results {
		got = append(got, r.ID)
	}
	if want := []string{inTitle.ID}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("results = %v, want %v", got, want)
	}

	// A title term finds the start of a title word, and no match in the text.
	for _, tc := range []struct {
		search repo.DocumentSearch
		want   []string
	}{
		{repo.DocumentSearch{TitleTerms: []string{"roll"}}, []string{partialTitle.ID, inTitle.ID}},
		{repo.DocumentSearch{TitleTerms: []string{"rollout plan"}}, []string{inTitle.ID}},
		{repo.DocumentSearch{TitleTerms: []string{"plan rollout"}}, nil},
		{repo.DocumentSearch{Terms: []string{"steps"}, TitleTerms: []string{"rollout"}}, []string{partialTitle.ID}},
	} {
		results, _, err = store.SearchDocuments(ctx, owner, tc.search, false, repo.Page{Limit: 25})
		if err != nil {
			t.Fatal(err)
		}
		got = got[:0]
		for _, r := range results {
			got = append(got, r.ID)
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("title search %+v = %v, want %v", tc.search, got, tc.want)
		}
	}
	// A title term does not take the snippet of the text words away.
	if len(results) != 1 || !strings.Contains(results[0].Snippet, "\x02Steps") {
		t.Errorf("snippet = %+v, want Steps marked", results)
	}
}

func TestPostgresSearchPages(t *testing.T) {
	ctx := context.Background()
	store, err := pgrepo.ConnectWithBlob(ctx, testdb.New(t), blob.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	owner := auth.Principal{Type: auth.PrincipalUser, ID: "usr_page_owner", Email: "page-owner@test.com"}
	// The same title gives the documents the same rank.
	for _, text := range []string{"error budget", "budget error", "error budget", "the error budget"} {
		if _, _, err := store.CreateDocument(ctx, owner, "Same title", "", render.HTML, []byte("<p>"+text+"</p>")); err != nil {
			t.Fatal(err)
		}
	}
	search := func(terms []string, page repo.Page) ([]string, bool) {
		t.Helper()
		results, more, err := store.SearchDocuments(ctx, owner, repo.DocumentSearch{Terms: terms}, false, page)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range results {
			ids = append(ids, r.ID)
		}
		return ids, more
	}
	// Pages of one document, read until has_more is false, give the documents
	// of one large page in the same order. A phrase is examined after the
	// sort, and a stop word takes the query arm without words.
	for _, terms := range [][]string{{"error budget"}, {"the"}} {
		all, more := search(terms, repo.Page{Limit: 25})
		if more || len(all) < 3 {
			t.Fatalf("%q: %v, has_more %v, want at least 3 documents on one page", terms, all, more)
		}
		var paged []string
		for offset, more := int32(0), true; more && int(offset) <= len(all); offset++ {
			var ids []string
			ids, more = search(terms, repo.Page{Limit: 1, Offset: offset})
			paged = append(paged, ids...)
		}
		if strings.Join(paged, ",") != strings.Join(all, ",") {
			t.Errorf("%q: pages = %v, want %v", terms, paged, all)
		}
	}
}
