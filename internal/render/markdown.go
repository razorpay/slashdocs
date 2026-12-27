package render

import (
	"bytes"
	"fmt"
	"html/template"
	"regexp"
	"strings"

	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	"go.yaml.in/yaml/v3"
)

// md reads GitHub Flavored Markdown with footnotes, definition lists, math
// and alerts. HTML in a source stays HTML, as in an HTML document. Each task
// of a task list keeps its state in the document KV (see controls).
var md = goldmark.New(
	goldmark.WithExtensions(extension.GFM, extension.Footnote, extension.DefinitionList),
	goldmark.WithParserOptions(
		parser.WithAutoHeadingID(),
		parser.WithInlineParsers(util.Prioritized(mathParser{}, 500)),
		parser.WithASTTransformers(util.Prioritized(alerts{}, 500)),
	),
	goldmark.WithRendererOptions(
		gmhtml.WithUnsafe(),
		renderer.WithNodeRenderers(util.Prioritized(blocks{}, 100)),
	),
)

// markdown returns the HTML of a Markdown source. The title of its front
// matter is its heading when the text starts with none, and the
// description is the lead under it. With contents, a text of three
// sections or more starts with its contents (see contents), which the page
// shows beside the text.
func markdown(source []byte, withContents bool) []byte {
	body, title, lead := frontMatter(source)
	doc := md.Parser().Parse(text.NewReader(body))
	var b bytes.Buffer
	if withContents {
		contents(&b, doc, body)
	}
	if title != "" && !bytes.HasPrefix(bytes.TrimSpace(body), []byte("# ")) {
		b.WriteString("<h1>" + template.HTMLEscapeString(title) + "</h1>")
	}
	if lead != "" {
		b.WriteString(`<p class="lead">` + template.HTMLEscapeString(lead) + "</p>")
	}
	// The renderer writes to a buffer, which cannot fail.
	_ = md.Renderer().Render(&b, body, doc)
	return b.Bytes()
}

// contents writes a nav of links to the h2 and h3 headings of doc when it
// has three h2 headings or more. A link shows its heading in CSS, from
// data-title, so that the nav has no text that a comment can quote.
func contents(b *bytes.Buffer, doc ast.Node, source []byte) {
	var links strings.Builder
	sections := 0
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		h, ok := n.(*ast.Heading)
		if !entering || !ok {
			return ast.WalkContinue, nil
		}
		id, _ := h.AttributeString("id")
		if raw, ok := id.([]byte); ok && (h.Level == 2 || h.Level == 3) {
			if h.Level == 2 {
				sections++
			}
			title := template.HTMLEscapeString(plainText(h, source))
			fmt.Fprintf(&links, `<a href="#%s" class="h%d" data-title="%s" aria-label="%s"></a>`, template.HTMLEscapeString(string(raw)), h.Level, title, title)
		}
		return ast.WalkSkipChildren, nil
	})
	if sections >= 3 {
		b.WriteString(`<nav class="contents" aria-label="Contents">` + links.String() + "</nav>")
	}
}

// plainText returns the text of n without its marks.
func plainText(n ast.Node, source []byte) string {
	var s strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		switch t := c.(type) {
		case *ast.Text:
			if entering {
				s.Write(t.Value(source))
			}
		case *ast.String:
			if entering {
				s.Write(t.Value)
			}
		}
		return ast.WalkContinue, nil
	})
	return s.String()
}

// frontMatterField matches the start of a field, and frontMatterLine the start
// of a line that is not a part of the field before it.
var (
	frontMatterField = regexp.MustCompile(`(?m)^[\w-]+:(?:[ \t]|$)`)
	frontMatterLine  = regexp.MustCompile(`(?m)^\S`)
)

// frontMatter splits the YAML front matter off a source, and returns its
// title and description. A source that starts with a rule, and has text with
// no fields before the next one, has no front matter.
func frontMatter(source []byte) (body []byte, title, description string) {
	rest, ok := bytes.CutPrefix(source, []byte("---\n"))
	if !ok {
		return source, "", ""
	}
	raw, body, ok := bytes.Cut(rest, []byte("\n---"))
	if !ok {
		return source, "", ""
	}
	var fields map[string]yaml.Node
	if err := yaml.Unmarshal(raw, &fields); err == nil && len(fields) > 0 {
		return body, scalar(fields["title"]), scalar(fields["description"])
	}
	if len(bytes.TrimSpace(raw)) > 0 && !frontMatterField.Match(raw) {
		return source, "", ""
	}
	return body, looseField(raw, "title"), looseField(raw, "description")
}

// looseField returns the text of a field of front matter that is not valid
// YAML as a whole. It reads the field alone. When the field itself is not
// valid, as a title with a colon in it, its text is the rest of its line.
func looseField(raw []byte, name string) string {
	key := []byte(name + ":")
	for _, at := range frontMatterLine.FindAllIndex(raw, -1) {
		field := raw[at[0]:]
		if !bytes.HasPrefix(field, key) {
			continue
		}
		if end := bytes.IndexByte(field, '\n'); end >= 0 {
			if next := frontMatterLine.FindIndex(field[end+1:]); next != nil {
				field = field[:end+1+next[0]]
			}
		}
		var value map[string]yaml.Node
		if err := yaml.Unmarshal(field, &value); err == nil {
			return scalar(value[name])
		}
		line, _, _ := bytes.Cut(field[len(key):], []byte("\n"))
		return strings.Trim(strings.TrimSpace(string(line)), `"'`)
	}
	return ""
}

// scalar returns the text of a YAML value on one line, or "" for a list or a
// map.
func scalar(n yaml.Node) string {
	if n.Kind != yaml.ScalarNode {
		return ""
	}
	return strings.Join(strings.Fields(n.Value), " ")
}

// blocks writes fenced code: Mermaid as a diagram, math as a formula, and
// other code highlighted. It also writes the boxes of tasks and math.
type blocks struct{}

func (blocks) RegisterFuncs(r renderer.NodeRendererFuncRegisterer) {
	r.Register(ast.KindFencedCodeBlock, func(w util.BufWriter, source []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		fence, ok := n.(*ast.FencedCodeBlock)
		if !entering || !ok {
			return ast.WalkContinue, nil
		}
		lang := strings.ToLower(string(fence.Language(source)))
		code := string(fence.Lines().Value(source))
		switch lang {
		case "mermaid":
			_, _ = w.WriteString(`<pre class="mermaid">` + template.HTMLEscapeString(code) + "</pre>")
		case "math", "latex", "tex", "katex":
			_, _ = w.WriteString(`<div class="math display">` + template.HTMLEscapeString(code) + "</div>")
		default:
			// The page labels the block with the name of its language.
			lexer, label, class := lexers.Get(lang), "", ""
			if lexer != nil {
				label = ` data-lang="` + template.HTMLEscapeString(lexer.Config().Name) + `"`
			}
			if lang != "" {
				class = ` class="language-` + template.HTMLEscapeString(lang) + `"`
			}
			_, _ = w.WriteString("<pre" + label + "><code" + class + ">")
			highlight(w, lexer, code)
			_, _ = w.WriteString("</code></pre>")
		}
		return ast.WalkSkipChildren, nil
	})
	r.Register(east.KindTaskCheckBox, taskBox)
	r.Register(kindMath, func(w util.BufWriter, source []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		class := "math"
		if m, ok := n.(*mathNode); ok && m.display {
			class = "math display"
		}
		_, _ = w.WriteString(`<span class="` + class + `">`)
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			if t, ok := c.(*ast.Text); ok {
				template.HTMLEscape(w, t.Value(source))
			}
		}
		_, _ = w.WriteString("</span>")
		return ast.WalkSkipChildren, nil
	})
}

// taskBox writes the box of a task as a box that the reader can check. Its
// state follows the task through edits of the source (see controls).
func taskBox(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	box, ok := n.(*east.TaskCheckBox)
	if !entering || !ok {
		return ast.WalkContinue, nil
	}
	checked := ""
	if box.IsChecked {
		checked = " checked"
	}
	_, _ = w.WriteString(`<input type="checkbox" data-kv-follow="task"` + checked + "> ")
	return ast.WalkContinue, nil
}

// mathNode is TeX between dollar signs: $inline$, or $$display$$.
type mathNode struct {
	ast.BaseInline
	display bool
}

var kindMath = ast.NewNodeKind("Math")

func (n *mathNode) Kind() ast.NodeKind { return kindMath }

func (n *mathNode) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }

// mathParser reads math as GitHub does. $$ math can span lines. $ math is
// on one line, starts with no space, and ends with no space before it and
// no digit after it, so that "$5 and $10" stays text.
type mathParser struct{}

func (mathParser) Trigger() []byte { return []byte{'$'} }

func (mathParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	line, _ := block.PeekLine()
	display := bytes.HasPrefix(line, []byte("$$"))
	delim := line[:1]
	if display {
		delim = line[:2]
	}
	if !display && (len(line) < 2 || line[1] == ' ' || line[1] == '$') {
		return nil
	}
	l, pos := block.Position()
	block.Advance(len(delim))
	node := &mathNode{display: display}
	for {
		line, segment := block.PeekLine()
		if line == nil {
			block.SetPosition(l, pos)
			return nil
		}
		if i := closing(line, delim); i >= 0 {
			node.AppendChild(node, ast.NewRawTextSegment(segment.WithStop(segment.Start+i)))
			block.Advance(i + len(delim))
			return node
		}
		if !display {
			block.SetPosition(l, pos)
			return nil
		}
		node.AppendChild(node, ast.NewRawTextSegment(segment))
		block.AdvanceLine()
	}
}

// closing returns the place of the delimiter that ends math in line, or -1.
func closing(line, delim []byte) int {
	for i := 0; i+len(delim) <= len(line); i++ {
		switch {
		case line[i] == '\\':
			i++
		case bytes.HasPrefix(line[i:], delim):
			after := i + len(delim)
			if len(delim) == 2 || (i > 0 && line[i-1] != ' ' && (after == len(line) || line[after] < '0' || line[after] > '9')) {
				return i
			}
		}
	}
	return -1
}

// alertMarker is the first line of a GitHub alert: > [!NOTE].
var alertMarker = regexp.MustCompile(`^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*$`)

// alerts makes each block quote that starts with an alert marker a callout.
type alerts struct{}

func (alerts) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	source := reader.Source()
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		quote, ok := n.(*ast.Blockquote)
		if !entering || !ok {
			return ast.WalkContinue, nil
		}
		p, ok := quote.FirstChild().(*ast.Paragraph)
		if !ok || p.Lines().Len() == 0 {
			return ast.WalkContinue, nil
		}
		first := p.Lines().At(0)
		m := alertMarker.FindSubmatch(first.Value(source))
		if m == nil {
			return ast.WalkContinue, nil
		}
		for c := p.FirstChild(); c != nil; {
			t, ok := c.(*ast.Text)
			if !ok || t.Segment.Start >= first.Stop {
				break
			}
			next := c.NextSibling()
			p.RemoveChild(p, c)
			c = next
		}
		if p.ChildCount() == 0 {
			quote.RemoveChild(quote, p)
		}
		quote.SetAttributeString("class", "callout")
		quote.SetAttributeString("data-kind", strings.ToLower(string(m[1])))
		return ast.WalkSkipChildren, nil
	})
}
