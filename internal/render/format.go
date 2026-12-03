package render

import (
	"bytes"
	"path"
	"slices"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// Format is the language of the source of a document. A source keeps its
// own language: agents push and pull it as it is, and slashdocs shows it as
// the HTML page that Page makes. A format is one of the constants below, or
// the name of a programming language, such as "go" or "yaml", for code.
type Format string

const (
	HTML     Format = "html"
	Markdown Format = "markdown"
	MDX      Format = "mdx"
	Text     Format = "text"
	CSV      Format = "csv"
	TSV      Format = "tsv"
	Notebook Format = "notebook"
)

// extensions are the file extensions of each format other than code. The
// first one is the extension of a download.
var extensions = map[Format][]string{
	HTML:     {"html", "htm"},
	Markdown: {"md", "markdown", "mdown", "mkd"},
	MDX:      {"mdx"},
	Text:     {"txt", "text", "log"},
	CSV:      {"csv"},
	TSV:      {"tsv"},
	Notebook: {"ipynb"},
}

// ParseFormat returns the format that name names: a format, an extension
// of one, such as "md", or a programming language or its extension, such
// as "python" or "py". ok is false when slashdocs cannot show name.
func ParseFormat(name string) (f Format, ok bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for f, exts := range extensions {
		if name == string(f) || slices.Contains(exts, name) {
			return f, true
		}
	}
	if lexer := lexers.Get(name); lexer != nil {
		return code(lexer), true
	}
	return "", false
}

// FormatOfFile returns the format of a file by its name. A file of no
// known format is HTML, as every document was before formats: ok is false
// then.
func FormatOfFile(name string) (f Format, ok bool) {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	for f, exts := range extensions {
		if slices.Contains(exts, ext) {
			return f, true
		}
	}
	if lexer := lexers.Match(path.Base(name)); lexer != nil {
		return code(lexer), true
	}
	return HTML, false
}

// Code says whether the format is a programming language.
func (f Format) Code() bool {
	_, ours := extensions[f]
	return !ours
}

// Kind returns the format of the page that the format makes. Text and all
// code make the same page, a listing, so they are of one kind.
func (f Format) Kind() Format {
	if f.Code() {
		return Text
	}
	return f
}

// Ext returns the file extension of a source in the format.
func (f Format) Ext() string {
	if exts, ok := extensions[f]; ok {
		return exts[0]
	}
	if lexer := f.lexer(); lexer != nil {
		for _, glob := range lexer.Config().Filenames {
			if ext, ok := strings.CutPrefix(glob, "*."); ok && !strings.ContainsAny(ext, "*?[") {
				return ext
			}
		}
	}
	return "txt"
}

// Page returns the HTML page that shows source. An HTML source is its own
// page.
func (f Format) Page(source []byte) []byte {
	if f == HTML || f == "" {
		return source
	}
	source = clean(source)
	switch f {
	case Markdown:
		return page("prose", markdown(source, true))
	case MDX:
		return page("prose", markdown(mdx(source), true))
	case CSV:
		return sheet(source, ',')
	case TSV:
		return sheet(source, '\t')
	case Notebook:
		return notebook(source)
	default:
		return listing(f.lexer(), source)
	}
}

// lexer returns the lexer of code, or nil for text.
func (f Format) lexer() chroma.Lexer {
	if !f.Code() {
		return nil
	}
	return lexers.Get(string(f))
}

// code returns the format of code that lexer reads.
func code(lexer chroma.Lexer) Format {
	return Format(strings.ToLower(lexer.Config().Name))
}

// clean takes the byte order mark and the \r of \r\n off a source from
// Windows, which front matter and fences do not expect.
func clean(source []byte) []byte {
	return bytes.ReplaceAll(bytes.TrimPrefix(source, []byte("\xef\xbb\xbf")), []byte("\r\n"), []byte("\n"))
}

// Title returns the title that a Markdown or MDX source gives itself: the
// title of its front matter, or else its first heading. It returns "" for
// another format, or a source with neither.
func (f Format) Title(source []byte) string {
	if f != Markdown && f != MDX {
		return ""
	}
	body, title, _ := frontMatter(clean(source))
	if title != "" {
		return title
	}
	if f == MDX {
		body = mdx(body)
	}
	var first string
	_ = ast.Walk(md.Parser().Parse(text.NewReader(body)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if h, ok := n.(*ast.Heading); ok && entering && h.Level == 1 {
			first = strings.TrimSpace(plainText(h, body))
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return first
}
