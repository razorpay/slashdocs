package render

import (
	"cmp"
	_ "embed"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
)

// controls keeps the value of each control of a page in the document KV, so
// that all readers share it, and shows who set it. Only editors change a
// value that all readers share, and commenters give their own votes.
//
//   - data-kv holds the key of a field, a choice or a counter.
//   - data-kv-each holds the end of the keys of a poll or a rating, which
//     keep a value for each reader under by:, their id, a colon and the end.
//   - data-kv-follow marks the box of a task. The source gives it no key,
//     because an edit of the source changes its text and its place. Its
//     state is a record with a key of its own, which holds the text and the
//     place of the task. The box takes the record of the same text, or else
//     of the most like text, nearest to its place: as a comment follows its
//     text, a check follows its task through edits.
//
// A control that the KV has no value for shows the value of the source.
// Each task list shows how many of its tasks are done.
//
//go:embed controls.js
var controls string

var (
	mdxAttr    = regexp.MustCompile(`([\w-]+)=(?:"([^"]*)"|'([^']*)')`)
	notKeyChar = regexp.MustCompile(`[^a-z0-9._-]+`)
)

// control returns the HTML of an MDX control, or "" when name is no control
// or the control has no name. Write each control on a line of its own:
//
//	<Choice name="status" options="Todo, Doing, Done" value="Todo" />
//	<Field label="Owner" placeholder="Who drives this?" />
//	<Date label="Launch date" />
//	<Counter label="Open bugs" value="3" />
//	<Poll label="Launch day" options="Mon, Tue, Wed" />
//	<Rating label="How clear is this plan?" />
//
// name gives the key and label shows beside the control. When one of the
// two is not set, the other gives it. value is the value until a reader
// changes it. Controls of the same name share their value.
func control(name, attrs string) string {
	a := map[string]string{}
	for _, m := range mdxAttr.FindAllStringSubmatch(attrs, -1) {
		a[m[1]] = m[2] + m[3]
	}
	label := html.EscapeString(cmp.Or(a["label"], a["name"]))
	key := strings.Trim(notKeyChar.ReplaceAllString(strings.ToLower(cmp.Or(a["name"], a["label"])), "-"), "-")
	if key == "" || len(key) > 80 {
		return ""
	}
	group := func(class, data string) string {
		return fmt.Sprintf(`<div class="%s" %s role="group" aria-label="%s"><span>%s</span>`, class, data, label, label)
	}
	switch name {
	case "field", "date":
		kind := "text"
		if name == "date" {
			kind = "date"
		}
		return fmt.Sprintf(`<div class="field"><label><span>%s</span><input type="%s" data-kv="field:%s" value="%s" placeholder="%s"></label></div>`,
			label, kind, key, html.EscapeString(a["value"]), html.EscapeString(a["placeholder"]))
	case "choice":
		return group("choice", `data-kv="field:`+key+`"`) + options(a["options"], a["value"]) + "</div>"
	case "counter":
		return group("counter", `data-kv="field:`+key+`"`) + `<button type="button" value="-1" aria-label="Less"></button>` +
			"<output>" + strconv.Itoa(atoi(a["value"])) + `</output><button type="button" value="1" aria-label="More"></button></div>`
	case "poll", "vote":
		return group("poll", `data-kv-each="poll.`+key+`"`) + options(a["options"], "") + "</div>"
	case "rating":
		var stars strings.Builder
		for n := 1; n <= 5; n++ {
			fmt.Fprintf(&stars, `<button type="button" value="%d" aria-label="%d of 5"></button>`, n, n)
		}
		return group("rating", `data-kv-each="rating.`+key+`"`) + stars.String() + "</div>"
	}
	return ""
}

// options returns a button for each option of a list that commas divide,
// pressed when it is value.
func options(list, value string) string {
	var b strings.Builder
	for _, option := range strings.Split(list, ",") {
		if option = strings.TrimSpace(option); option != "" {
			fmt.Fprintf(&b, `<button type="button" value="%s" aria-pressed="%t">%s</button>`,
				html.EscapeString(option), option == value, html.EscapeString(option))
		}
	}
	return b.String()
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}
