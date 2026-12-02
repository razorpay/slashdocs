package server

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/razorpay/slashdocs/api/internal/repo"
)

// renderedDocumentText mirrors the frontend render bridge's renderedTextOf:
// body textContent with each <br> replaced by a single space and non-rendered
// elements (<script>, <style>, <noscript>) replaced by unmatchable NUL bytes of
// the same UTF-16 length so character offsets stay aligned.
type renderedDocumentText struct {
	text              string
	brPositionsInText []int
}

func extractRenderedText(rawHTML []byte) renderedDocumentText {
	if len(rawHTML) == 0 {
		return renderedDocumentText{}
	}
	doc, err := html.Parse(bytes.NewReader(rawHTML))
	if err != nil {
		return renderedDocumentText{text: string(rawHTML)}
	}
	root := findBodyNode(doc)
	if root == nil {
		root = doc
	}
	var sb strings.Builder
	var brPositions []int
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			sb.WriteString(n.Data)
		case html.ElementNode:
			tag := strings.ToLower(n.Data)
			if tag == "br" {
				brPositions = append(brPositions, sb.Len())
				sb.WriteByte(' ')
				return
			}
			if tag == "script" || tag == "style" || tag == "noscript" {
				sb.WriteString(strings.Repeat("\x00", utf16TextLength(n)))
				return
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		default:
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
	}
	walk(root)
	return renderedDocumentText{
		text:              sb.String(),
		brPositionsInText: brPositions,
	}
}

func findBodyNode(n *html.Node) *html.Node {
	if n.Type == html.ElementNode && strings.ToLower(n.Data) == "body" {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := findBodyNode(c); found != nil {
			return found
		}
	}
	return nil
}

func utf16TextLength(n *html.Node) int {
	if n.Type == html.TextNode {
		return utf16Len(n.Data)
	}
	total := 0
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		total += utf16TextLength(c)
	}
	return total
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func (r renderedDocumentText) rawUTF16Offset(bytePos int) int {
	if bytePos > len(r.text) {
		bytePos = len(r.text)
	}
	renderedUTF16 := utf16Len(r.text[:bytePos])
	brCount := 0
	for _, brPos := range r.brPositionsInText {
		if brPos < bytePos {
			brCount++
		} else {
			break
		}
	}
	return renderedUTF16 - brCount
}

func findQuoteOccurrences(haystack, quote string) []int {
	if quote == "" || len(haystack) < len(quote) {
		return nil
	}
	var positions []int
	offset := 0
	for {
		idx := strings.Index(haystack[offset:], quote)
		if idx < 0 {
			break
		}
		pos := offset + idx
		positions = append(positions, pos)
		_, width := utf8.DecodeRuneInString(haystack[pos:])
		if width <= 0 {
			width = 1
		}
		offset = pos + width
	}
	return positions
}

func filterOccurrencesByContext(haystack, quote, prefix, suffix string, positions []int) []int {
	if prefix == "" && suffix == "" {
		return positions
	}
	var matched []int
	for _, pos := range positions {
		if prefix != "" && !strings.HasSuffix(haystack[:pos], prefix) {
			continue
		}
		if suffix != "" && !strings.HasPrefix(haystack[pos+len(quote):], suffix) {
			continue
		}
		matched = append(matched, pos)
	}
	return matched
}

func filterOccurrencesByOffsets(r renderedDocumentText, quote string, startOffset, endOffset int, positions []int) []int {
	if startOffset < 0 || endOffset <= startOffset {
		return nil
	}
	var matched []int
	for _, pos := range positions {
		if r.rawUTF16Offset(pos) == startOffset && r.rawUTF16Offset(pos+len(quote)) == endOffset {
			matched = append(matched, pos)
		}
	}
	return matched
}

// validateAnchorForCreate verifies that anchor.Quote occurs in rendered and,
// when it occurs more than once, that prefix/suffix or offsets disambiguate it
// to a single location. Returns an error code, message, and optional details
// when validation fails.
func validateAnchorForCreate(rendered renderedDocumentText, anchor repo.Anchor) (code, message string, details any) {
	occurrences := findQuoteOccurrences(rendered.text, anchor.Quote)
	if len(occurrences) == 0 {
		return "anchor_not_found", "quoted text was not found in the document version", nil
	}
	if len(occurrences) == 1 {
		return "", "", nil
	}

	candidates := occurrences
	if anchor.Prefix != "" || anchor.Suffix != "" {
		candidates = filterOccurrencesByContext(rendered.text, anchor.Quote, anchor.Prefix, anchor.Suffix, candidates)
		if len(candidates) == 0 {
			return "anchor_not_found", "quoted text with the given prefix/suffix was not found in the document version", nil
		}
		if len(candidates) == 1 {
			return "", "", nil
		}
	}

	if byOffset := filterOccurrencesByOffsets(rendered, anchor.Quote, anchor.StartOffset, anchor.EndOffset, candidates); len(byOffset) == 1 {
		return "", "", nil
	}

	return "anchor_ambiguous", "quoted text appears multiple times in the document version; provide prefix, suffix, or offsets to disambiguate", map[string]any{
		"occurrences": len(candidates),
	}
}
