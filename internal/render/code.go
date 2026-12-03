package render

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"strconv"

	"github.com/alecthomas/chroma/v2"
)

// listing returns the page of a source file: its lines, numbered, and
// highlighted by lexer. A lexer of nil shows plain text.
func listing(lexer chroma.Lexer, source []byte) []byte {
	lines := bytes.Count(bytes.TrimSuffix(source, []byte("\n")), []byte("\n")) + 1
	var b bytes.Buffer
	fmt.Fprintf(&b, `<pre class="listing" style="--digits:%d"><code>`, len(strconv.Itoa(lines)))
	highlight(&b, lexer, string(source))
	b.WriteString("</code></pre>")
	return page("source", b.Bytes())
}

// highlight writes code as HTML: a span of class line for each line, and in
// it a span for each token, whose class names the kind of the token as
// Pygments names it, such as k for a keyword. A lexer of nil writes text.
func highlight(w io.Writer, lexer chroma.Lexer, code string) {
	tokens := []chroma.Token{{Type: chroma.Text, Value: code}}
	if lexer != nil {
		if it, err := lexer.Tokenise(nil, code); err == nil {
			tokens = it.Tokens()
		}
	}
	for _, line := range chroma.SplitTokensIntoLines(tokens) {
		_, _ = io.WriteString(w, `<span class="line">`)
		for _, t := range line {
			if t.Value == "" {
				continue
			}
			class := tokenClass(t.Type)
			if class != "" {
				_, _ = io.WriteString(w, `<span class="`+class+`">`)
			}
			template.HTMLEscape(w, []byte(t.Value))
			if class != "" {
				_, _ = io.WriteString(w, "</span>")
			}
		}
		_, _ = io.WriteString(w, "</span>")
	}
}

// tokenClass returns the class of a kind of token, or of its category, or
// "" for text and space, which have no style.
func tokenClass(t chroma.TokenType) string {
	if t == chroma.TextWhitespace {
		return ""
	}
	for _, kind := range []chroma.TokenType{t, t.SubCategory(), t.Category()} {
		if class := chroma.StandardTypes[kind]; class != "" {
			return class
		}
	}
	return ""
}
