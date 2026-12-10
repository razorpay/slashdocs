package render

import (
	"bytes"
	_ "embed"
)

// pageCSS is the look of every page that Page makes. It follows the
// reader's theme.
//
//go:embed page.css
var pageCSS string

// fonts are the faces of the page: TASA Orbiter for headings, as in the
// app, Inter for text, JetBrains Mono for code, and Instrument Serif for
// quotes. A browser downloads only the faces that a page uses, and shows
// the fallbacks until they come.
const fonts = `<link rel="preconnect" href="https://fonts.googleapis.com"><link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>` +
	`<link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=Inter:ital,opsz,wght@0,14..32,400..700;1,14..32,400..700&family=Instrument+Serif:ital@0;1&family=JetBrains+Mono:wght@400..600&family=TASA+Orbiter:wght@500..800&display=swap">`

// katex draws the math of a page, and loads only on a page that has math.
// The integrity hashes pin the exact files of this KaTeX version, so a
// changed file on the CDN does not run in the page: the math then stays as
// text. Change the version and the hashes together.
//
//nolint:misspell // The base64 integrity hash contains the letters "teh".
const katex = `<link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/katex@0.16.22/dist/katex.min.css" integrity="sha384-5TcZemv2l/9On385z///+d7MSYlvIEw9FuZTIdZ14vJLqWphw7e7ZPuOiCHJcFCP" crossorigin="anonymous">` +
	`<script defer src="https://cdn.jsdelivr.net/npm/katex@0.16.22/dist/katex.min.js" integrity="sha384-cMkvdD8LoxVzGF/RPUKAcvmm49FQ0oxwDF3BGKtDXcEc+T1b2N+teh/OJfpU0jr6" crossorigin="anonymous" onload="document.querySelectorAll('.math').forEach(function(e){katex.render(e.textContent,e,{displayMode:e.classList.contains('display'),throwOnError:false})})"></script>`

// mermaid draws the diagrams of a page in the colors of the page, and again
// when the reader's theme changes. It loads only on a page that has a
// diagram.
const mermaid = `<script type="module">
import mermaid from "https://cdn.jsdelivr.net/npm/mermaid@11.6.0/dist/mermaid.esm.min.mjs";
const nodes = [...document.querySelectorAll("pre.mermaid")];
nodes.forEach((n) => (n.dataset.source = n.textContent));
let drawn;
async function draw() {
  const theme = document.documentElement.getAttribute("data-slashdocs-theme") === "dark" ? "dark" : "light";
  if (theme === drawn) return;
  drawn = theme;
  const css = getComputedStyle(document.documentElement);
  const v = (name) => css.getPropertyValue(name).trim();
  mermaid.initialize({
    startOnLoad: false,
    theme: "base",
    fontFamily: v("--sans"),
    flowchart: { curve: "basis", padding: 18 },
    themeVariables: {
      darkMode: theme === "dark",
      fontSize: "15px",
      background: v("--bg"),
      primaryColor: v("--diagram"),
      primaryBorderColor: v("--diagram-line"),
      primaryTextColor: v("--ink"),
      secondaryColor: v("--diagram-alt"),
      tertiaryColor: v("--wash"),
      lineColor: v("--faint"),
      textColor: v("--ink"),
      clusterBkg: v("--wash"),
      clusterBorder: v("--line"),
      noteBkgColor: v("--diagram-note"),
      noteBorderColor: v("--diagram-line"),
      edgeLabelBackground: v("--bg"),
    },
  });
  nodes.forEach((n) => { n.removeAttribute("data-processed"); n.textContent = n.dataset.source; });
  await mermaid.run({ nodes });
}
draw();
addEventListener("slashdocs:theme", draw);
</script>`

// spy marks the link of the contents to the section that the reader reads.
const spy = `<script>
(() => {
  const links = [...document.querySelectorAll(".contents a")];
  const heads = links.map((a) => document.getElementById(decodeURIComponent(a.hash.slice(1))));
  const mark = () => {
    let at = 0;
    heads.forEach((h, i) => { if (h && h.getBoundingClientRect().top < innerHeight * 0.25) at = i; });
    links.forEach((a, i) => (i === at ? a.setAttribute("aria-current", "true") : a.removeAttribute("aria-current")));
  };
  addEventListener("scroll", mark, { passive: true });
  mark();
})();
</script>`

// links scrolls to the target of a link in the page. Without it, a click
// before the bridge starts loads the frame at the URL of the link.
const links = `<script>
addEventListener("click", (e) => {
  const a = e.target.closest && e.target.closest('a[href^="#"]');
  const to = a && document.getElementById(decodeURIComponent(a.hash.slice(1)));
  if (to) { e.preventDefault(); to.scrollIntoView({ block: "start" }); }
});
</script>`

// sort sorts the rows of a sheet by a column when the reader clicks its
// header, and the other way at the next click. The order is the reader's
// own: it changes no state that others share.
const sort = `<script>
addEventListener("click", (e) => {
  const th = e.target.closest("table[data-sortable] th");
  if (!th) return;
  const body = th.closest("table").tBodies[0];
  const dir = th.getAttribute("aria-sort") === "ascending" ? -1 : 1;
  th.parentElement.querySelectorAll("th").forEach((h) => h.removeAttribute("aria-sort"));
  th.setAttribute("aria-sort", dir > 0 ? "ascending" : "descending");
  const value = (row) => {
    const cell = row.cells[th.cellIndex];
    return cell?.classList.contains("num") ? parseFloat(cell.textContent.replace(/[^\d.-]/g, "")) || 0 : cell?.textContent ?? "";
  };
  const order = (a, b) => (typeof a === "number" ? a - b : a.localeCompare(b, undefined, { numeric: true }));
  body.append(...[...body.rows].sort((a, b) => dir * order(value(a), value(b))));
});
</script>`

// scripts are the scripts of a page, each with the marker in the body of a
// page that needs it.
var scripts = []struct {
	marker []byte
	script string
}{
	{[]byte(`class="math`), katex},
	{[]byte(`class="mermaid"`), mermaid},
	{[]byte(`class="contents"`), spy},
	{[]byte(`href="#`), links},
	{[]byte(`data-kv`), "<script>" + controls + "</script>"},
	{[]byte(`data-sortable`), sort},
}

// page returns the HTML page of body, in a main element of class kind:
// prose, source or sheet.
func page(kind string, body []byte) []byte {
	var b bytes.Buffer
	b.Grow(len(pageCSS) + len(body) + 4096)
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">`)
	b.WriteString(fonts)
	b.WriteString("<style>")
	b.WriteString(pageCSS)
	b.WriteString(`</style></head><body><main class="page ` + kind + `">`)
	b.Write(body)
	b.WriteString("</main>")
	for _, s := range scripts {
		if bytes.Contains(body, s.marker) {
			b.WriteString(s.script)
		}
	}
	b.WriteString("</body></html>")
	return b.Bytes()
}
