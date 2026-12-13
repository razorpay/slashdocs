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
const katex = `<link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/katex@0.16.22/dist/katex.min.css">` +
	`<script defer src="https://cdn.jsdelivr.net/npm/katex@0.16.22/dist/katex.min.js" onload="document.querySelectorAll('.math').forEach(function(e){katex.render(e.textContent,e,{displayMode:e.classList.contains('display'),throwOnError:false})})"></script>`

// mermaid draws the diagrams of a page in the colors of the page, and again
// when the reader's theme changes. It loads only on a page that has a
// diagram. It also gives each diagram a maximize button: a reader opens one
// diagram at a time, fit and centered in an overlay, with a two-finger
// scroll to pan and a trackpad pinch to zoom (up to 4x the diagram's true
// size). Every way to close it (Esc, a click on the backdrop, the button
// again, or opening another diagram) goes through one closeOverlay, so the
// page scroll lock is never left on by accident.
const mermaid = `<script type="module">
import mermaid from "https://cdn.jsdelivr.net/npm/mermaid@11.6.0/dist/mermaid.esm.min.mjs";
const nodes = [...document.querySelectorAll("pre.mermaid")];
nodes.forEach((n) => (n.dataset.source = n.textContent));

const EXPAND_ICON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M8 3H5a2 2 0 0 0-2 2v3"/><path d="M21 8V5a2 2 0 0 0-2-2h-3"/><path d="M3 16v3a2 2 0 0 0 2 2h3"/><path d="M16 21h3a2 2 0 0 0 2-2v-3"/></svg>';
const CLOSE_ICON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>';
let overlay, opener;

// restoreFocus is true only for a keyboard close (Esc): a mouse close
// (backdrop click, the X) must not call button.focus(), because a
// focus() that did not come from a click directly on that button makes
// the browser apply :focus-visible, which looks identical to the
// hover-reveal state — the button would look stuck "on" after closing.
function closeOverlay(restoreFocus) {
  if (!overlay) return;
  overlay.remove();
  overlay = undefined;
  document.documentElement.style.overflow = "";
  if (restoreFocus) opener?.focus();
  opener = undefined;
}

function openOverlay(svg, button) {
  closeOverlay(false);
  opener = button;
  const clone = svg.cloneNode(true);
  clone.removeAttribute("style");
  const box = svg.viewBox && svg.viewBox.baseVal;
  const nativeW = (box && box.width) || clone.getBBox?.().width || 800;
  const nativeH = (box && box.height) || clone.getBBox?.().height || 400;
  clone.setAttribute("width", String(nativeW));
  clone.setAttribute("height", String(nativeH));

  overlay = document.createElement("div");
  overlay.className = "mermaid-overlay";
  // Plain light DOM, same as the rest of the page: tap-to-comment needs
  // to see this text the same way it sees any other text on the page.
  // A comment's stored anchor is a quote of the text plus its
  // surrounding words, not a position — so once this clone is gone (the
  // overlay closes), re-anchoring searches the page's current text and
  // finds the same words on the real, permanent diagram underneath.
  const style = document.createElement("style");
  style.textContent =
    ".mermaid-overlay-backdrop{width:100%;height:100%;display:flex;align-items:center;justify-content:center;}" +
    ".mermaid-overlay-panel{position:relative;width:min(94vw,1400px);height:min(88vh,900px);overflow:hidden;" +
    "border-radius:10px;border:1px solid var(--line,#e6e8eb);box-shadow:var(--shadow,0 10px 40px rgba(0,0,0,.25));" +
    "background:radial-gradient(color-mix(in srgb, var(--ink,#14161a) 11%, transparent) 1px, transparent 1.2px) 0 0/18px 18px, var(--bg,#fff);" +
    "touch-action:none;}" +
    ".mermaid-overlay-stage{position:absolute;top:50%;left:50%;}" +
    ".mermaid-overlay-close{position:absolute;top:.75rem;right:.75rem;width:2.25rem;height:2.25rem;" +
    "display:flex;align-items:center;justify-content:center;padding:0;border:1px solid var(--line,#e6e8eb);" +
    "border-radius:6px;background:var(--bg,#fff);color:var(--muted,#59646e);cursor:pointer;z-index:1;}" +
    ".mermaid-overlay-close:hover{border-color:var(--accent,#1364f1);color:var(--accent,#1364f1);}" +
    ".mermaid-overlay-close svg{width:1.1rem;height:1.1rem;}";
  overlay.appendChild(style);

  const stage = document.createElement("div");
  stage.className = "mermaid-overlay-stage";
  stage.appendChild(clone);

  const panel = document.createElement("div");
  panel.className = "mermaid-overlay-panel";
  const close = document.createElement("button");
  close.type = "button";
  close.className = "mermaid-overlay-close";
  close.setAttribute("aria-label", "Close");
  close.innerHTML = CLOSE_ICON;
  close.addEventListener("click", () => closeOverlay(false));
  panel.appendChild(close);
  panel.appendChild(stage);

  // The diagram opens centered and fully fit inside the panel. From
  // there, a two-finger scroll pans it and a trackpad pinch zooms it, up
  // to 4x its true pixel size.
  //
  // This has to be driven entirely by script, never handed back to the
  // browser's own scroll or page zoom, because browsers disagree on how
  // a pinch is reported. Chrome and Firefox turn it into an ordinary
  // wheel event with ctrlKey set to true (a decades-old convention, not
  // a real Ctrl press); a handler that only reacts when ctrlKey is true
  // and otherwise lets native scroll take over can have the browser
  // reclaim the gesture mid-pinch, once it drifts into what looks like a
  // two-finger drag. Safari never sends ctrlKey for a real pinch at all;
  // it fires gesturestart/gesturechange/gestureend with a .scale ratio
  // instead (handled below). Chrome and Firefox never fire those events,
  // so both paths coexist without conflict.
  let scale = 1, fit = 1, panX = 0, panY = 0, gestureStartScale = 1;
  let panelW = 0, panelH = 0;
  const maxScale = () => Math.max(fit, 4);
  const clampScale = (s) => Math.min(maxScale(), Math.max(fit, s));
  const clampPan = () => {
    const slackX = Math.max(0, (nativeW * scale - panelW) / 2);
    const slackY = Math.max(0, (nativeH * scale - panelH) / 2);
    panX = Math.max(-slackX, Math.min(slackX, panX));
    panY = Math.max(-slackY, Math.min(slackY, panY));
  };
  const apply = () => {
    clampPan();
    stage.style.transform =
      "translate(-50%, -50%) translate(" + panX + "px, " + panY + "px) scale(" + scale + ")";
  };
  panel.addEventListener(
    "wheel",
    (e) => {
      e.preventDefault();
      if (e.ctrlKey) {
        scale = clampScale(scale * (e.deltaY < 0 ? 1.08 : 1 / 1.08));
      } else {
        panX -= e.deltaX;
        panY -= e.deltaY;
      }
      apply();
    },
    { passive: false },
  );
  // Safari-only (WebKit) pinch gesture; harmless elsewhere, since other
  // browsers never dispatch these event types.
  panel.addEventListener("gesturestart", (e) => { e.preventDefault(); gestureStartScale = scale; });
  panel.addEventListener("gesturechange", (e) => {
    e.preventDefault();
    scale = clampScale(gestureStartScale * e.scale);
    apply();
  });
  panel.addEventListener("gestureend", (e) => e.preventDefault());

  const backdrop = document.createElement("div");
  backdrop.className = "mermaid-overlay-backdrop";
  backdrop.appendChild(panel);
  backdrop.addEventListener("click", (e) => { if (e.target === backdrop) closeOverlay(false); });
  overlay.appendChild(backdrop);

  overlay.addEventListener("keydown", (e) => {
    if (e.key === "Escape") { e.stopPropagation(); closeOverlay(true); }
  });

  document.body.appendChild(overlay);
  document.documentElement.style.overflow = "hidden";
  // Fit the diagram to the panel once its real size is known, then
  // center it: fitting can only shrink, never enlarge past native size.
  const avail = panel.getBoundingClientRect();
  panelW = avail.width;
  panelH = avail.height;
  fit = Math.min(1, (avail.width - 48) / nativeW, (avail.height - 48) / nativeH);
  if (fit <= 0) fit = 1;
  scale = fit;
  apply();
  close.focus();
}

function addZoomButton(n, svg) {
  const btn = document.createElement("button");
  btn.type = "button";
  btn.className = "mermaid-zoom-btn";
  btn.setAttribute("aria-label", "Maximize diagram");
  btn.innerHTML = EXPAND_ICON;
  btn.addEventListener("click", (e) => { e.stopPropagation(); openOverlay(svg, btn); });
  n.appendChild(btn);
}

let drawn;
async function draw() {
  const theme = document.documentElement.getAttribute("data-slashdocs-theme") === "dark" ? "dark" : "light";
  if (theme === drawn) return;
  drawn = theme;
  // A diagram redraws in the new theme's colors; an overlay open from
  // before would otherwise keep showing the old theme's frozen clone.
  closeOverlay(false);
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
  // A redraw replaces every child of n, including any button from the
  // last draw, so the button is always rebuilt here, never just once.
  nodes.forEach((n) => { const svg = n.querySelector("svg"); if (svg) addZoomButton(n, svg); });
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
