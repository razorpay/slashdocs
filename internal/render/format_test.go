package render

import (
	"strings"
	"testing"
)

func TestParseFormat(t *testing.T) {
	for name, want := range map[string]Format{
		"html": HTML, "HTM": HTML, "markdown": Markdown, "md": Markdown, "mdx": MDX,
		"txt": Text, "csv": CSV, "tsv": TSV, "ipynb": Notebook, "notebook": Notebook,
		"python": "python", "py": "python", "go": "go", "yml": "yaml",
	} {
		if got, ok := ParseFormat(name); !ok || got != want {
			t.Errorf("ParseFormat(%q) = %q, %v, want %q", name, got, ok, want)
		}
	}
	if f, ok := ParseFormat("no-such-format"); ok {
		t.Errorf("ParseFormat(no-such-format) = %q, want none", f)
	}
}

func TestFormatOfFile(t *testing.T) {
	for name, want := range map[string]Format{
		"report.html": HTML, "notes.MD": Markdown, "guide.mdx": MDX, "run.log": Text,
		"data.csv": CSV, "churn.ipynb": Notebook, "main.go": "go", "src/app.py": "python",
	} {
		if got, ok := FormatOfFile(name); !ok || got != want {
			t.Errorf("FormatOfFile(%q) = %q, %v, want %q", name, got, ok, want)
		}
	}
	// Names that are no known format are HTML, as every document was.
	for _, name := range []string{"stdin", "report.unknown", "document"} {
		if got, ok := FormatOfFile(name); ok || got != HTML {
			t.Errorf("FormatOfFile(%q) = %q, %v, want html and unknown", name, got, ok)
		}
	}
}

func TestExt(t *testing.T) {
	for f, want := range map[Format]string{HTML: "html", Markdown: "md", Notebook: "ipynb", "python": "py", "go": "go", "yaml": "yaml"} {
		if got := f.Ext(); got != want {
			t.Errorf("%q.Ext() = %q, want %q", f, got, want)
		}
	}
}

func TestHTMLIsItsOwnPage(t *testing.T) {
	source := []byte("<p>as it is</p>")
	if got := HTML.Page(source); &got[0] != &source[0] {
		t.Fatal("an HTML page is not its source")
	}
}

// contains fails t for each part that the body of page does not hold, and
// for each part of absent that it holds.
func contains(t *testing.T, page []byte, parts []string, absent ...string) {
	t.Helper()
	page = page[strings.Index(string(page), "<body>"):]
	for _, part := range parts {
		if !strings.Contains(string(page), part) {
			t.Errorf("page lacks %q", part)
		}
	}
	for _, part := range absent {
		if strings.Contains(string(page), part) {
			t.Errorf("page holds %q", part)
		}
	}
	if t.Failed() {
		t.Logf("body: %s", page)
	}
}

func TestMarkdown(t *testing.T) {
	page := Markdown.Page([]byte("---\ntitle: \"Latency review\"\ndescription: Why p99 rose.\n---\n" +
		"## Summary\n\nCost $5 and $10.\n\nSo $a_1 * b_2$.\n\n" +
		"$$\nx^2\n$$\n\n" +
		"> [!WARNING]\n> Do *not* roll back.\n\n" +
		"| a | b |\n|---|--:|\n| x | 1 |\n\n" +
		"- [x] done\n\n" +
		"```go\nfunc f() {}\n```\n\n" +
		"```mermaid\ngraph LR; A-->B\n```\n\n" +
		"Text.[^1]\n\n[^1]: A note.\n"))
	contains(t, page, []string{
		"<h1>Latency review</h1>", `<p class="lead">Why p99 rose.</p>`, `<h2 id="summary">Summary</h2>`,
		"<p>Cost $5 and $10.</p>", `<p>So <span class="math">a_1 * b_2</span>.</p>`,
		`<span class="math display">` + "\nx^2\n</span>",
		`<blockquote class="callout" data-kind="warning"><p>Do <em>not</em> roll back.</p>`,
		`<th style="text-align:right">b</th>`, `type="checkbox"`,
		`<pre data-lang="Go"><code class="language-go"><span class="line"><span class="kd">func</span> <span class="nf">f</span>`,
		`<pre class="mermaid">graph LR; A--&gt;B` + "\n</pre>", `class="footnotes"`,
		"katex.min.js", "mermaid.esm.min.mjs",
	}, "[!WARNING]", "title:")
}

func TestMarkdownFrontMatter(t *testing.T) {
	for _, c := range []struct{ name, source, want, absent string }{
		{"folded", "---\ntitle: Plan\ndescription: >\n  A long\n  lead.\n---\nBody\n", `<h1>Plan</h1><p class="lead">A long lead.</p><p>Body</p>`, "&gt;"},
		{"literal", "---\ndescription: |-\n  A lead.\ntags:\n  - a\n---\nBody\n", `<p class="lead">A lead.</p><p>Body</p>`, "|-"},
		{"quotes in the title", "---\ntitle: Guide to \"slashdocs\"\n---\nBody\n", "<h1>Guide to &#34;slashdocs&#34;</h1>", "title:"},
		{"comment", "---\ntitle: Plan # draft\n---\nBody\n", "<h1>Plan</h1>", "draft"},
		{"number and date", "---\ntitle: 2026\ndescription: 2026-01-02\n---\nBody\n", `<h1>2026</h1><p class="lead">2026-01-02</p>`, "title:"},
		{"not valid YAML", "---\ntitle: Launch: phase 2\n---\nBody\n", "<h1>Launch: phase 2</h1><p>Body</p>", "title:"},
		{"not valid YAML before a folded field", "---\ntitle: Launch: phase 2\ndescription: >-\n  A long\n  lead.\n---\nBody\n", `<h1>Launch: phase 2</h1><p class="lead">A long lead.</p><p>Body</p>`, "&gt;"},
		{"other keys after a field that is not valid", "---\ntitle: Launch: phase 2\ndescription: A lead.\nauthor.name: Jane\n---\nBody\n", `<h1>Launch: phase 2</h1><p class="lead">A lead.</p><p>Body</p>`, "Jane"},
		{"dotted key", "---\ntitle: Plan\nauthor.name: Jane\n---\nBody\n", "<h1>Plan</h1><p>Body</p>", "Jane"},
		{"quoted key", "---\n\"title\": Plan\n---\nBody\n", "<h1>Plan</h1><p>Body</p>", "title"},
		{"flow map", "---\n{title: Plan, tags: [a]}\n---\nBody\n", "<h1>Plan</h1><p>Body</p>", "tags"},
		{"list title", "---\ntitle: [a, b]\n---\nBody\n", "<p>Body</p>", "<h1>"},
		{"empty", "---\n\n---\nBody\n", "<p>Body</p>", "<hr>"},
		{"heading between rules", "---\n\n# Plan\n\n---\n\nMore.\n", ">Plan</h1>", `class="lead">`},
		{"text between rules", "---\n\nIntro.\n\n---\n\nMore.\n", "<p>Intro.</p>", `class="lead">`},
	} {
		t.Run(c.name, func(t *testing.T) {
			contains(t, Markdown.Page([]byte(c.source)), []string{c.want}, c.absent)
		})
	}
}

// A text of three sections has contents, whose links hold no text that a
// comment can quote.
func TestMarkdownContents(t *testing.T) {
	page := Markdown.Page([]byte("# T\n\n## One `a`\n\n### Sub\n\n## Two\n\n## Three\n"))
	contains(t, page, []string{
		`<main class="page prose"><nav class="contents" aria-label="Contents"><a href="#one-a" class="h2" data-title="One a" aria-label="One a"></a><a href="#sub" class="h3"`,
		`<h1 id="t">T</h1>`, "aria-current",
	})
	contains(t, Markdown.Page([]byte("## One\n\n## Two\n")), nil, `class="contents"`)
}

func TestMarkdownLoadsNoScriptsItDoesNotNeed(t *testing.T) {
	contains(t, Markdown.Page([]byte("# Plain\n\nNo $ math here.")), []string{`<h1 id="plain">Plain</h1>`}, "<script", "katex")
}

func TestMDX(t *testing.T) {
	page := MDX.Page([]byte("import { Callout } from 'x'\nexport const meta = {\n  a: 1,\n}\n\n{/* hidden */}\n" +
		"<Callout type=\"danger\">\n  Keep **this**.\n</Callout>\n\n" +
		"<Tabs>\n<Tab title=\"One\">\nFirst\n</Tab>\n</Tabs>\n\n" +
		"<Tip>Use `--json`.</Tip>\n\n" +
		"```jsx\n<Callout>\n```\n"))
	contains(t, page, []string{
		`<div class="callout" data-kind="caution" type="danger">` + "\n<p>Keep <strong>this</strong>.</p>\n</div>",
		`<div data-mdx="tabs">`, `<div data-mdx="tab" title="One">` + "\n<p>First</p>",
		`<div class="callout" data-kind="tip">` + "\n<p>Use <code>--json</code>.</p>",
		`<code class="language-jsx"><span class="line"><span class="p">&lt;</span>`,
	}, "import", "export", "a: 1", "hidden")
}

func TestMarkdownTasks(t *testing.T) {
	// A box has no key in the page: its state follows its text (see controls).
	contains(t, Markdown.Page([]byte("- [x] Ship **it**\n- [ ] Write notes\n")), []string{
		`<li><input type="checkbox" data-kv-follow="task" checked> Ship <strong>it</strong></li>`,
		`<input type="checkbox" data-kv-follow="task"> Write notes`, "const follow = ",
	}, `disabled=""`)
}

func TestMDXControls(t *testing.T) {
	page := MDX.Page([]byte("<Choice name=\"Launch status\" options=\"Todo, Done\" value=\"Todo\" />\n\n" +
		"<Field label='Owner' placeholder=\"Who & why?\" />\n\n<Date name=\"day\" />\n\n<Counter label=\"Bugs\" value=\"3\" />\n\n" +
		"<Poll label=\"Day\" options=\"Mon, Tue\" />\n\n<Rating name=\"clarity\" label=\"Clear?\" />\n\n<Choice options=\"A\" />\n"))
	contains(t, page, []string{
		`<div class="choice" data-kv="field:launch-status" role="group" aria-label="Launch status"><span>Launch status</span>` +
			`<button type="button" value="Todo" aria-pressed="true">Todo</button><button type="button" value="Done" aria-pressed="false">Done</button></div>`,
		`<div class="field"><label><span>Owner</span><input type="text" data-kv="field:owner" value="" placeholder="Who &amp; why?"></label></div>`,
		`<input type="date" data-kv="field:day"`,
		`<div class="counter" data-kv="field:bugs" role="group" aria-label="Bugs"><span>Bugs</span><button type="button" value="-1" aria-label="Less"></button><output>3</output>`,
		// A poll and a rating keep a value for each reader.
		`<div class="poll" data-kv-each="poll.day" role="group" aria-label="Day"><span>Day</span><button type="button" value="Mon" aria-pressed="false">Mon</button>`,
		`<div class="rating" data-kv-each="rating.clarity" role="group" aria-label="Clear?"><span>Clear?</span><button type="button" value="1" aria-label="1 of 5"></button>`,
		// A control without a name is no control.
		`<div data-mdx="choice" options="A"></div>`,
	})
}

func TestAFileOfTheExtensionOfAFormatMakesItsKindOfPage(t *testing.T) {
	for _, name := range []string{"html", "markdown", "mdx", "csv", "tsv", "ipynb", "txt", "go", "sql", "matlab", "nginx", "r"} {
		f, ok := ParseFormat(name)
		if !ok {
			t.Fatalf("ParseFormat(%q) failed", name)
		}
		if got, _ := FormatOfFile("x." + f.Ext()); got.Kind() != f.Kind() {
			t.Errorf("x.%s is %q, of kind %q, want the kind %q of %q", f.Ext(), got, got.Kind(), f.Kind(), f)
		}
	}
}

func TestTitle(t *testing.T) {
	for _, c := range []struct {
		format       Format
		source, want string
	}{
		{Markdown, "---\r\ntitle: \"Q3 plan\"\r\n---\r\n# Other\r\n", "Q3 plan"},
		{Markdown, "```sh\n# not this\n```\n\n# Launch **plan**\n", "Launch plan"},
		{MDX, "import X from 'x'\n\n# Guide\n", "Guide"},
		{Markdown, "No heading.\n", ""},
		{HTML, "<title>Page</title>", ""},
	} {
		if got := c.format.Title([]byte(c.source)); got != c.want {
			t.Errorf("%s.Title(%q) = %q, want %q", c.format, c.source, got, c.want)
		}
	}
}

func TestSheet(t *testing.T) {
	page := CSV.Page([]byte("\xef\xbb\xbfregion,orders,note\nNorth,\"1,204\",<b>\nSouth,-3%,ok\n"))
	contains(t, page, []string{
		`<table data-sortable><thead><tr><th>region</th><th class="num">orders</th><th>note</th></tr></thead>`, `aria-sort`,
		`<td class="num" style="--bar:100.0%">1,204</td><td>&lt;b&gt;</td>`, `<td class="num neg" style="--bar:0.2%">-3%</td>`,
	}, "\xef\xbb\xbf", "checkbox", "data-kv")
}

func TestSheetHasNoBarsForIdentifiers(t *testing.T) {
	page := CSV.Page([]byte("Order ID,year,userId,Account balance,amount\n10234,2024,7,50,30\n10235,2025,8,100,120\n"))
	contains(t, page, []string{`<td class="num">10234</td><td class="num">2024</td><td class="num">7</td>` +
		`<td class="num" style="--bar:50.0%">50</td><td class="num" style="--bar:25.0%">30</td>`})
}

func TestListing(t *testing.T) {
	page := Format("python").Page([]byte("def f():\n    return 1\n"))
	contains(t, page, []string{`<pre class="listing" style="--digits:1">`, `<span class="line"><span class="k">def</span> <span class="nf">f</span>`})
	contains(t, Text.Page([]byte("a < b")), []string{`<span class="line">a &lt; b</span>`})
}

func TestNotebook(t *testing.T) {
	page := Notebook.Page([]byte(`{"cells":[
		{"cell_type":"markdown","source":["# Churn\n","by plan"]},
		{"cell_type":"code","source":"df.head()","outputs":[
			{"output_type":"stream","text":"loaded\n"},
			{"output_type":"execute_result","data":{"text/plain":"df","text/html":["<table><tr><td>x</td></tr></table>"],"application/json":{"a":1}}},
			{"output_type":"display_data","data":{"image/png":"iVBO"}},
			{"output_type":"error","traceback":["\u001b[0;31mZeroDivisionError\u001b[0m: division by zero"]}]}],
		"metadata":{"language_info":{"name":"python"}}}`))
	contains(t, page, []string{
		`<h1 id="churn">Churn</h1>`, `<pre class="cell"><code><span class="line"><span class="n">df</span>`,
		`<pre class="output">loaded</pre>`, `<div class="output"><table><tr><td>x</td></tr></table></div>`,
		`<img alt="" src="data:image/png;base64,iVBO">`, `<pre class="output error">ZeroDivisionError: division by zero</pre>`,
	}, `<pre class="output">df</pre>`, "\x1b")
	contains(t, Notebook.Page([]byte("{not json")), []string{`<pre class="listing"`})
}
