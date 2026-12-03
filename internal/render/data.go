package render

import (
	"bytes"
	"cmp"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/alecthomas/chroma/v2/lexers"
)

// number is a cell that reads as a number, such as -1,204.50, $12 or 7%.
var number = regexp.MustCompile(`^[-+]?[$€£¥₹]?\d[\d,]*(\.\d+)?%?$`)

// sheet returns the page of a table of values that comma separates. The
// first row is the header. A column of numbers aligns them on the right,
// and each of its cells has a bar as long as its share of the largest
// number of the column, in --bar. A click on a header sorts the rows. A
// source that is not such a table shows as text.
func sheet(source []byte, comma rune) []byte {
	r := csv.NewReader(bytes.NewReader(source))
	r.Comma, r.FieldsPerRecord, r.LazyQuotes = comma, -1, true
	rows, err := r.ReadAll()
	if err != nil || len(rows) == 0 {
		return listing(nil, source)
	}
	largest := columns(rows)
	attrs := func(col int, value string, header bool) string {
		switch {
		case col >= len(largest) || largest[col] < 0:
			return ""
		case header || largest[col] == 0:
			return ` class="num"`
		}
		v, class := valueOf(value), "num"
		if v < 0 {
			class = "num neg"
		}
		return fmt.Sprintf(` class="%s" style="--bar:%.1f%%"`, class, math.Abs(v)/largest[col]*100)
	}
	var b bytes.Buffer
	b.WriteString("<table data-sortable><thead><tr>")
	for col, name := range rows[0] {
		b.WriteString("<th" + attrs(col, name, true) + ">" + template.HTMLEscapeString(name) + "</th>")
	}
	b.WriteString("</tr></thead><tbody>")
	for _, row := range rows[1:] {
		b.WriteString("<tr>")
		for col, value := range row {
			b.WriteString("<td" + attrs(col, value, false) + ">" + template.HTMLEscapeString(value) + "</td>")
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</tbody></table>")
	return page("sheet", b.Bytes())
}

// identifier is the header of a column of numbers that name things, such as
// "Order ID", "year" or "userId": the header is the word or ends with it.
// Such numbers have no size to show as a bar.
var identifier = regexp.MustCompile(`(^|[\s_.-])(?i:id|no|year|zip|zipcode|postcode|pin|pincode|code|phone)$|[a-z]Id$`)

// columns returns the largest size of a number in each column of the rows
// after the header, or -1 for a column that holds other values too. A column
// of identifiers gets 0: its numbers align, with no bars.
func columns(rows [][]string) []float64 {
	largest := make([]float64, len(rows[0]))
	for col := range largest {
		if len(rows) == 1 {
			largest[col] = -1
		}
		for _, row := range rows[1:] {
			switch {
			case largest[col] < 0 || col >= len(row) || row[col] == "":
			case !number.MatchString(strings.TrimSpace(row[col])):
				largest[col] = -1
			default:
				largest[col] = max(largest[col], math.Abs(valueOf(row[col])))
			}
		}
		if largest[col] > 0 && identifier.MatchString(rows[0][col]) {
			largest[col] = 0
		}
	}
	return largest
}

// valueOf returns the number in a cell, such as -1204.5 for -1,204.50, or
// 0 for a cell that is no number.
func valueOf(cell string) float64 {
	v, _ := strconv.ParseFloat(strings.Map(func(r rune) rune {
		if strings.ContainsRune("$€£¥₹,%+ ", r) {
			return -1
		}
		return r
	}, cell), 64)
	return v
}

// lines is a text of a notebook, which is one string or a list of lines.
type lines string

func (l *lines) UnmarshalJSON(b []byte) error {
	var list []string
	if json.Unmarshal(b, &list) == nil {
		*l = lines(strings.Join(list, ""))
		return nil
	}
	return json.Unmarshal(b, (*string)(l))
}

type cellOutput struct {
	Type      string                     `json:"output_type"`
	Text      lines                      `json:"text"`
	Data      map[string]json.RawMessage `json:"data"`
	Traceback []string                   `json:"traceback"`
}

// jupyter is the part of a Jupyter notebook that a page shows.
type jupyter struct {
	Cells []struct {
		Type    string       `json:"cell_type"`
		Source  lines        `json:"source"`
		Count   *int         `json:"execution_count"`
		Outputs []cellOutput `json:"outputs"`
	} `json:"cells"`
	Metadata struct {
		Language struct {
			Name string `json:"name"`
		} `json:"language_info"`
		Kernel struct {
			Language string `json:"language"`
		} `json:"kernelspec"`
	} `json:"metadata"`
}

// ansi is a terminal escape code, which tracebacks hold for their colors.
var ansi = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

// notebook returns the page of a Jupyter notebook: its Markdown, its code,
// highlighted, and the outputs of the code. A source that is not a
// notebook shows as JSON.
func notebook(source []byte) []byte {
	var nb jupyter
	if json.Unmarshal(source, &nb) != nil {
		return listing(lexers.Get("json"), source)
	}
	lexer := lexers.Get(cmp.Or(nb.Metadata.Language.Name, nb.Metadata.Kernel.Language, "python"))
	var b bytes.Buffer
	for _, cell := range nb.Cells {
		switch cell.Type {
		case "markdown":
			b.Write(markdown([]byte(cell.Source), false))
		case "code":
			if cell.Count != nil {
				fmt.Fprintf(&b, `<pre class="cell" data-n="%d"><code>`, *cell.Count)
			} else {
				b.WriteString(`<pre class="cell"><code>`)
			}
			highlight(&b, lexer, strings.TrimRight(string(cell.Source), "\n"))
			b.WriteString("</code></pre>")
			for _, out := range cell.Outputs {
				writeOutput(&b, out)
			}
		}
	}
	return page("prose notebook", b.Bytes())
}

// outputTypes are the types of output that a page shows, the richest first.
var outputTypes = []string{"text/html", "image/svg+xml", "image/png", "image/jpeg", "text/markdown", "text/plain"}

// writeOutput writes the output of a cell in its richest type.
func writeOutput(b *bytes.Buffer, out cellOutput) {
	text := func(class, s string) {
		b.WriteString(`<pre class="` + class + `">` + template.HTMLEscapeString(strings.TrimRight(ansi.ReplaceAllString(s, ""), "\n")) + "</pre>")
	}
	switch out.Type {
	case "stream":
		text("output", string(out.Text))
		return
	case "error":
		text("output error", strings.Join(out.Traceback, "\n"))
		return
	}
	for _, kind := range outputTypes {
		raw, ok := out.Data[kind]
		var value lines
		if !ok || json.Unmarshal(raw, &value) != nil {
			continue
		}
		switch kind {
		case "text/html", "image/svg+xml":
			b.WriteString(`<div class="output">` + string(value) + "</div>")
		case "image/png", "image/jpeg":
			b.WriteString(`<div class="output"><img alt="" src="data:` + kind + ";base64," + template.HTMLEscapeString(strings.TrimSpace(string(value))) + `"></div>`)
		case "text/markdown":
			b.WriteString(`<div class="output">`)
			b.Write(markdown([]byte(value), false))
			b.WriteString("</div>")
		default:
			text("output", string(value))
		}
		return
	}
}
