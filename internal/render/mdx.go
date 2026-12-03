package render

import (
	"bytes"
	"cmp"
	"regexp"
	"strings"
)

var (
	mdxComment = regexp.MustCompile(`(?s)\{/\*.*?\*/\}`)
	// mdxStatement starts an import or an export, which can span lines.
	mdxStatement = regexp.MustCompile(`^(import|export)\s`)
	// mdxTag is a line that holds one tag of a component and nothing else:
	// <Name attrs>, </Name> or <Name attrs />.
	mdxTag = regexp.MustCompile(`^\s*<(/?)([A-Z][\w.]*)((?:\s[^<>]*?)?)\s*(/?)>\s*$`)
	// mdxBlock is a line that holds one component and its text.
	mdxBlock   = regexp.MustCompile(`^\s*<([A-Z][\w.]*)((?:\s[^<>]*?)?)>(.*)</([A-Z][\w.]*)>\s*$`)
	mdxType    = regexp.MustCompile(`\btype=["']([\w-]+)["']`)
	codeFence  = regexp.MustCompile("^\\s*(```|~~~)")
	calloutsOf = map[string]string{
		"note": "note", "info": "note", "tip": "tip", "success": "tip", "check": "tip",
		"important": "important", "warning": "warning", "caution": "caution",
		"danger": "caution", "error": "caution",
	}
)

// mdx turns MDX into Markdown. It drops imports, exports and comments, which
// show nothing. A component on lines of its own becomes a div between blank
// lines, so that the Markdown in it is Markdown, and the page styles it by
// its name in data-mdx. A callout component, such as <Note> or
// <Callout type="warning">, is a callout as a GitHub alert is. A component
// inside a line stays an element, which shows its text. A control, such as
// <Choice />, keeps a value that all readers share (see control).
func mdx(source []byte) []byte {
	source = mdxComment.ReplaceAll(source, nil)
	var out bytes.Buffer
	fenced, open := false, 0
	for _, line := range bytes.SplitAfter(source, []byte("\n")) {
		switch {
		case codeFence.Match(line):
			fenced = !fenced
			out.Write(line)
		case fenced:
			out.Write(line)
		case open > 0 || mdxStatement.Match(line):
			open += bytes.Count(line, []byte("{")) - bytes.Count(line, []byte("}"))
		default:
			if m := mdxTag.FindSubmatch(line); m != nil {
				out.WriteString("\n" + component(string(m[1]) == "/", string(m[2]), string(m[3]), len(m[4]) > 0) + "\n\n")
			} else if m := mdxBlock.FindSubmatch(line); m != nil && bytes.Equal(m[1], m[4]) {
				out.WriteString("\n" + component(false, string(m[1]), string(m[2]), false) + "\n\n" + string(m[3]) + "\n\n</div>\n\n")
			} else {
				out.Write(line)
			}
		}
	}
	return out.Bytes()
}

// component returns the HTML tag for the tag of a component.
func component(closing bool, name, attrs string, empty bool) string {
	if closing {
		return "</div>"
	}
	name = strings.ToLower(name)
	if c := control(name, attrs); empty && c != "" {
		return c
	}
	kind, callout := calloutsOf[name]
	if name == "callout" || name == "admonition" || name == "aside" {
		kind, callout = "note", true
	}
	if m := mdxType.FindStringSubmatch(attrs); m != nil && callout {
		kind = cmp.Or(calloutsOf[strings.ToLower(m[1])], kind)
	}
	tag := `<div data-mdx="` + name + `"` + attrs + ">"
	if callout {
		tag = `<div class="callout" data-kind="` + kind + `"` + attrs + ">"
	}
	if empty {
		tag += "</div>"
	}
	return tag
}
