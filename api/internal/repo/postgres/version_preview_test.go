package postgres_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/razorpay/slashdocs/api/internal/auth"
	"github.com/razorpay/slashdocs/api/internal/repo"
	"github.com/razorpay/slashdocs/internal/render"
)

func TestPostgresVersionPreview(t *testing.T) {
	ctx := context.Background()
	store := newStore(t)
	owner := auth.Principal{Type: auth.PrincipalUser, ID: "usr_preview_owner", Email: "preview-owner@test.com"}
	html := "<html><head><title>Plan</title><style>p{}</style></head><body><h1>Plan</h1><p>Ship it.</p>" +
		strings.Repeat("<p>word</p>", 1000) + "</body></html>"
	_, version, err := store.CreateDocument(ctx, owner, "Plan", "", render.HTML, []byte(html))
	if err != nil {
		t.Fatal(err)
	}

	got, err := store.VersionPreview(ctx, version.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.Text, "Plan Plan Ship it. word") {
		t.Errorf("text starts %q", got.Text[:min(len(got.Text), 60)])
	}
	if n := utf8.RuneCountInString(got.Text); n != 2000 {
		t.Errorf("text has %d characters, want 2000", n)
	}
	if got.CreatedAt.IsZero() {
		t.Error("CreatedAt is zero")
	}

	if _, err := store.VersionPreview(ctx, "ver_missing"); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("missing version: err = %v, want ErrNotFound", err)
	}
}

// The text of a source in another format is the text of its page, with no
// Markdown marks, and so is the text of the next version. Tags separate
// words, as in HTML.
func TestPostgresVersionPreviewOfMarkdown(t *testing.T) {
	ctx := context.Background()
	store := newStore(t)
	owner := auth.Principal{Type: auth.PrincipalUser, ID: "usr_preview_md", Email: "preview-md@test.com"}
	doc, first, err := store.CreateDocument(ctx, owner, "Plan", "", render.Markdown, []byte("# Plan\n\nShip **it**.\n"))
	if err != nil {
		t.Fatal(err)
	}
	next, _, err := store.SaveVersion(ctx, doc.ID, "", nil, owner, repo.Upload([]byte("# Plan\n\nShip *it* `now`.\n"), "Now"))
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{first.ID: "Plan Ship it .", next.ID: "Plan Ship it now ."} {
		if got, err := store.VersionPreview(ctx, id); err != nil || got.Text != want {
			t.Errorf("text of %s = %q, %v, want %q", id, got.Text, err, want)
		}
	}
}
