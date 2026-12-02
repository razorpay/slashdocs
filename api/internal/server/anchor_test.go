package server

import (
	"testing"

	"github.com/razorpay/slashdocs/api/internal/repo"
)

func TestExtractRenderedText(t *testing.T) {
	raw := []byte(`<html><head><style>body{color:red}</style></head><body><h1>Anchors</h1><p>Hello <b>world</b><br>Next line</p><script>const secret = "hidden";</script></body></html>`)
	rendered := extractRenderedText(raw)

	if want := "AnchorsHello world Next line"; rendered.text[:len(want)] != want {
		t.Fatalf("unexpected rendered text prefix: got %q, want prefix %q", rendered.text, want)
	}
	if len(findQuoteOccurrences(rendered.text, "hidden")) != 0 {
		t.Fatalf("expected script text to be unmatchable, got %q", rendered.text)
	}
	if len(findQuoteOccurrences(rendered.text, "color:red")) != 0 {
		t.Fatalf("expected style text to be unmatchable, got %q", rendered.text)
	}
	if len(findQuoteOccurrences(rendered.text, "Hello world")) != 1 {
		t.Fatalf("expected inline tags to be transparent for quote matching")
	}
}

func TestExtractRenderedTextOffsetsWithBrAndEmoji(t *testing.T) {
	raw := []byte(`<html><body>😀<br>TBD<br>TBD</body></html>`)
	rendered := extractRenderedText(raw)
	// Raw textContent in JS: "😀" (2 UTF-16 units) + "TBD" (3) + "TBD" (3) = 8 units.
	// Rendered text: "😀 TBD TBD".
	positions := findQuoteOccurrences(rendered.text, "TBD")
	if len(positions) != 2 {
		t.Fatalf("expected 2 occurrences, got %d", len(positions))
	}
	// First "TBD" is at raw UTF-16 offset [2, 5).
	if gotStart, gotEnd := rendered.rawUTF16Offset(positions[0]), rendered.rawUTF16Offset(positions[0]+len("TBD")); gotStart != 2 || gotEnd != 5 {
		t.Fatalf("first occurrence raw offsets = [%d, %d), want [2, 5)", gotStart, gotEnd)
	}
	// Second "TBD" is at raw UTF-16 offset [5, 8).
	if gotStart, gotEnd := rendered.rawUTF16Offset(positions[1]), rendered.rawUTF16Offset(positions[1]+len("TBD")); gotStart != 5 || gotEnd != 8 {
		t.Fatalf("second occurrence raw offsets = [%d, %d), want [5, 8)", gotStart, gotEnd)
	}
}

func TestValidateAnchorForCreate(t *testing.T) {
	rendered := extractRenderedText([]byte(`<h1>Anchors</h1><p>Plan A: TBD</p><p>Plan B: TBD</p><p>Plan C: done</p>`))

	t.Run("missing quote", func(t *testing.T) {
		code, _, _ := validateAnchorForCreate(rendered, repo.Anchor{Quote: "this text is not in the document"})
		if code != "anchor_not_found" {
			t.Fatalf("got code %q, want anchor_not_found", code)
		}
	})

	t.Run("unique quote", func(t *testing.T) {
		code, _, _ := validateAnchorForCreate(rendered, repo.Anchor{Quote: "Plan C: done"})
		if code != "" {
			t.Fatalf("got unexpected error code %q", code)
		}
	})

	t.Run("ambiguous quote without context", func(t *testing.T) {
		code, _, details := validateAnchorForCreate(rendered, repo.Anchor{Quote: "TBD"})
		if code != "anchor_ambiguous" {
			t.Fatalf("got code %q, want anchor_ambiguous", code)
		}
		detailMap, ok := details.(map[string]any)
		if !ok || detailMap["occurrences"] != 2 {
			t.Fatalf("unexpected details: %#v", details)
		}
	})

	t.Run("ambiguous quote disambiguated by prefix", func(t *testing.T) {
		code, _, _ := validateAnchorForCreate(rendered, repo.Anchor{Quote: "TBD", Prefix: "Plan B: "})
		if code != "" {
			t.Fatalf("got unexpected error code %q", code)
		}
	})

	t.Run("ambiguous quote with non-matching prefix", func(t *testing.T) {
		code, _, _ := validateAnchorForCreate(rendered, repo.Anchor{Quote: "TBD", Prefix: "Plan Z: "})
		if code != "anchor_not_found" {
			t.Fatalf("got code %q, want anchor_not_found", code)
		}
	})

	t.Run("ambiguous quote disambiguated by offsets", func(t *testing.T) {
		positions := findQuoteOccurrences(rendered.text, "TBD")
		start := rendered.rawUTF16Offset(positions[1])
		end := rendered.rawUTF16Offset(positions[1] + len("TBD"))
		code, _, _ := validateAnchorForCreate(rendered, repo.Anchor{Quote: "TBD", StartOffset: start, EndOffset: end})
		if code != "" {
			t.Fatalf("got unexpected error code %q", code)
		}
	})
}

func TestCommentPlacement(t *testing.T) {
	rendered := extractRenderedText([]byte(`<p>Plan A: TBD</p><p>Plan B: TBD</p><p>Plan C: done</p>`))

	t.Run("missing quote on same version is orphaned", func(t *testing.T) {
		cm := repo.Comment{SelectedText: "missing", Anchor: repo.Anchor{Quote: "missing"}}
		status, conf, matched := commentPlacement(cm, rendered, true)
		if status != placementOrphaned || conf != 0 || matched != "" {
			t.Fatalf("got (%q, %v, %q), want (orphaned, 0, \"\")", status, conf, matched)
		}
	})

	t.Run("unique quote is attached with confidence 1", func(t *testing.T) {
		cm := repo.Comment{SelectedText: "Plan C: done", Anchor: repo.Anchor{Quote: "Plan C: done"}}
		status, conf, matched := commentPlacement(cm, rendered, true)
		if status != placementAttached || conf != 1.0 || matched != "Plan C: done" {
			t.Fatalf("got (%q, %v, %q), want (attached, 1, \"Plan C: done\")", status, conf, matched)
		}
	})

	t.Run("repeated quote with context is attached with confidence 1", func(t *testing.T) {
		cm := repo.Comment{SelectedText: "TBD", Anchor: repo.Anchor{Quote: "TBD", Prefix: "Plan A: "}}
		status, conf, matched := commentPlacement(cm, rendered, true)
		if status != placementAttached || conf != 1.0 || matched != "TBD" {
			t.Fatalf("got (%q, %v, %q), want (attached, 1, \"TBD\")", status, conf, matched)
		}
	})

	t.Run("repeated quote without context has reduced confidence", func(t *testing.T) {
		cm := repo.Comment{SelectedText: "TBD", Anchor: repo.Anchor{Quote: "TBD"}}
		status, conf, matched := commentPlacement(cm, rendered, true)
		if status != placementAttached || conf != 0.5 || matched != "TBD" {
			t.Fatalf("got (%q, %v, %q), want (attached, 0.5, \"TBD\")", status, conf, matched)
		}
	})

	t.Run("empty placement HTML preserves attached", func(t *testing.T) {
		cm := repo.Comment{SelectedText: "missing", Anchor: repo.Anchor{Quote: "missing"}}
		status, conf, matched := commentPlacement(cm, renderedDocumentText{}, false)
		if status != placementAttached || conf != 1.0 || matched != "missing" {
			t.Fatalf("got (%q, %v, %q), want (attached, 1, \"missing\")", status, conf, matched)
		}
	})
}
