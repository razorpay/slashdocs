import { beforeAll, beforeEach, expect, test, vi } from "vitest";
// The editor takes only trusted input. See text-editing.test.ts.
// @ts-expect-error jsdom has no types for its wrappers.
import { implForWrapper } from "jsdom/lib/generated/idl/utils.js";

import { parseSource, tagSource } from "../src/lib/source-edits.ts";
import { describeAnchor } from "../bridge/anchoring/index.ts";

// The bridge runs once, in a window that holds the frame of the document.
// Here that window is its own parent, so the test sees what the bridge
// posts to the app, and posts as the app does. The timers do not run: the
// bridge sets up the frame on one, and that is not a part of these tests.
let frame: HTMLIFrameElement;
let posted: { type: string; [key: string]: unknown }[] = [];
const fromApp = (data: object) =>
  window.dispatchEvent(new MessageEvent("message", { data, source: window }));

beforeAll(async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "requestAnimationFrame"] });
  document.body.innerHTML = '<iframe id="slashdocs-doc"></iframe>';
  frame = document.querySelector("iframe")!;
  await import("../bridge/bridge.ts");
});
beforeEach(() => {
  posted = [];
  vi.spyOn(window, "postMessage").mockImplementation((data) => void posted.push(data));
});

test("a user operation sends its draft in the same task, with no timer", async () => {
  const source = "<!doctype html>\n<html><body>\n<p>Hello world</p>\n</body></html>\n";
  const tagged = tagSource(await parseSource(source));
  const d = frame.contentDocument!;
  const view = frame.contentWindow as Window & typeof globalThis;
  d.replaceChild(
    d.importNode(
      new DOMParser().parseFromString(tagged, "text/html").documentElement,
      true,
    ),
    d.documentElement,
  );
  Object.defineProperty(frame, "srcdoc", { value: tagged });
  fromApp({ type: "slashdocs:text-editing", on: true });

  // Enter in the middle of the paragraph.
  d.getSelection()!.collapse(d.querySelector("p")!.firstChild, 5);
  const event = new view.InputEvent("beforeinput", {
    inputType: "insertParagraph",
    bubbles: true,
    cancelable: true,
  });
  Object.defineProperty(event, "getTargetRanges", { value: () => [] });
  const impl = implForWrapper(event);
  impl.isTrusted = true;
  implForWrapper(d.body)._dispatch(impl);
  expect(d.querySelectorAll("p")).toHaveLength(2);

  // The draft is not in the operation, and it is before the next task: no
  // timer runs in this test.
  expect(posted).toEqual([]);
  await Promise.resolve();
  expect(posted[0]).toMatchObject({ type: "slashdocs:text-draft", edits: 1 });
  expect(posted[0].regions).toHaveLength(1);
});

test("a patch paints the highlights again only when it took one off", () => {
  const d = frame.contentDocument!;
  // jsdom has no layout: new text has no lines.
  const view = frame.contentWindow as Window & typeof globalThis;
  Object.assign(view.Range.prototype, { getClientRects: () => [] });
  const first = Number(d.querySelector("p")!.getAttribute("data-slashdocs-source"));
  const patch = (html: string) => {
    posted = [];
    fromApp({
      type: "slashdocs:text-patch",
      requestId: "r",
      edits: 1,
      patches: [{ in: first, after: null, before: null, html }],
    });
    expect(posted.at(-1)).toMatchObject({ type: "slashdocs:text-patched", ok: true });
    return posted.map(({ type }) => type);
  };
  // The comment is on the second paragraph, and the patch is in the first.
  // The paint waits for the take of the operation before.
  fromApp({ type: "slashdocs:paint", comments: [{ id: "c1", quote: "world" }] });
  expect(d.querySelector("mark.slashdocs-mark")).toBeNull();
  fromApp({ type: "slashdocs:text-collect", requestId: "t" });
  const mark = d.querySelector("mark.slashdocs-mark");
  expect(mark).toHaveTextContent("world");
  expect(patch("Hello there")).toEqual(["slashdocs:text-patched"]);
  expect(d.querySelector("mark.slashdocs-mark")).toBe(mark);

  fromApp({ type: "slashdocs:paint", comments: [{ id: "c2", quote: "Hello" }] });
  expect(patch("Hello, all")).toContain("slashdocs:paint-result");
  expect(d.querySelector("mark.slashdocs-mark")).toHaveTextContent("Hello");
});

test("a patch of a script string changes each place where a script shows it, or does not fit", () => {
  const d = frame.contentDocument!;
  Object.assign(frame.contentWindow!, { matchMedia: () => ({ matches: true }) });
  const made = d.createElement("b");
  made.textContent = "Ready";
  d.body.append(made);
  // The same text in the source is not the string.
  const own = d.querySelector("p")!;
  own.textContent = "Ready";
  const patch = (places: number) => {
    posted = [];
    fromApp({
      type: "slashdocs:text-patch",
      requestId: "r",
      edits: 1,
      patches: [{ script: 0, html: "", from: made.textContent, to: "Set", places }],
      flash: true,
    });
    return posted.at(-1);
  };
  expect(patch(1)).toMatchObject({ type: "slashdocs:text-patched", ok: true });
  expect([made.textContent, own.textContent]).toEqual(["Set", "Ready"]);
  // The app counted another number of places: the frame loads again.
  expect(patch(2)).toMatchObject({ type: "slashdocs:text-patched", ok: false });
});

// A document whose text is split over two ARIA tabs, as documents often put
// it, with the second tab closed unless a click opens it.
async function tabbedDocument(id = "c1") {
  const source = `<!doctype html>
<html><body>
<div role="tablist">
  <button role="tab" id="tab-one" aria-controls="panel-one" aria-selected="true">One</button>
  <button role="tab" id="tab-two" aria-controls="panel-two" aria-selected="false">Two</button>
</div>
<section role="tabpanel" id="panel-one" aria-labelledby="tab-one"><p>Shown words</p></section>
<section role="tabpanel" id="panel-two" aria-labelledby="tab-two" hidden><p id="hidden">Hidden words</p></section>
</body></html>`;
  const tagged = tagSource(await parseSource(source));
  const d = frame.contentDocument!;
  d.replaceChild(
    d.importNode(
      new DOMParser().parseFromString(tagged, "text/html").documentElement,
      true,
    ),
    d.documentElement,
  );
  const state = { shown: 0 };
  d.querySelectorAll<HTMLElement>('[role="tab"]').forEach((tab) =>
    tab.addEventListener("click", () => {
      state.shown += 1;
      const open = d.getElementById(tab.getAttribute("aria-controls")!);
      d.querySelectorAll('[role="tabpanel"]').forEach((panel) =>
        panel.toggleAttribute("hidden", panel !== open),
      );
    }),
  );
  const node = d.getElementById("hidden")!.firstChild as Text;
  const range = d.createRange();
  range.setStart(node, 0);
  range.setEnd(node, node.data.length);
  fromApp({
    type: "slashdocs:paint",
    comments: [{ id, anchor: describeAnchor(d.body, range) }],
  });
  const mark = d.querySelector(`mark.slashdocs-mark[data-cid="${id}"]`);
  expect(mark).not.toBeNull();
  return { d, state, mark: mark! };
}

test("a thread whose text is in a tab that is not shown opens that tab", async () => {
  const { d, state } = await tabbedDocument();
  posted = [];
  fromApp({ type: "slashdocs:watch", id: "c1" });
  expect(state.shown).toBe(1);
  expect(d.getElementById("panel-two")!.hasAttribute("hidden")).toBe(false);
  expect(d.getElementById("panel-one")!.hasAttribute("hidden")).toBe(true);
  // The app must not take the bridge's own click as the reader's, which
  // would close the thread that it opens.
  expect(posted.filter((m) => m.type === "slashdocs:document-click")).toEqual([]);
});

test("a thread whose text shows changes no tab", async () => {
  const { state, mark } = await tabbedDocument("c2");
  // jsdom has no layout: say that this mark shows.
  mark.getBoundingClientRect = () => new DOMRect(0, 0, 40, 16);
  fromApp({ type: "slashdocs:watch", id: "c2" });
  expect(state.shown).toBe(0);
});

test("reveals a hidden tab or collapsed details when watch arrives before paint", async () => {
  const source = `<!doctype html>
<html><body>
<div role="tablist">
  <button role="tab" id="tab-a" aria-controls="panel-a" aria-selected="true">A</button>
  <button role="tab" id="tab-b" aria-controls="panel-b" aria-selected="false">B</button>
</div>
<section role="tabpanel" id="panel-a" aria-labelledby="tab-a"><p>Visible</p></section>
<section role="tabpanel" id="panel-b" aria-labelledby="tab-b" hidden><p id="in-tab">Tab text</p></section>
<details id="det"><summary>More</summary><p id="in-details">Details text</p></details>
</body></html>`;
  const tagged = tagSource(await parseSource(source));
  const d = frame.contentDocument!;
  d.replaceChild(
    d.importNode(
      new DOMParser().parseFromString(tagged, "text/html").documentElement,
      true,
    ),
    d.documentElement,
  );
  d.querySelectorAll<HTMLElement>('[role="tab"]').forEach((tab) =>
    tab.addEventListener("click", () => {
      const open = d.getElementById(tab.getAttribute("aria-controls")!);
      d.querySelectorAll('[role="tabpanel"]').forEach((panel) =>
        panel.toggleAttribute("hidden", panel !== open),
      );
    }),
  );
  const tabAnchor = (() => {
    const node = d.getElementById("in-tab")!.firstChild as Text;
    const r = d.createRange();
    r.setStart(node, 0);
    r.setEnd(node, node.data.length);
    return describeAnchor(d.body, r);
  })();
  const detailsAnchor = (() => {
    const node = d.getElementById("in-details")!.firstChild as Text;
    const r = d.createRange();
    r.setStart(node, 0);
    r.setEnd(node, node.data.length);
    return describeAnchor(d.body, r);
  })();

  // Deep-link order: watch arrives before paint.
  fromApp({ type: "slashdocs:watch", id: "c-tab" });
  expect(d.getElementById("panel-b")!.hasAttribute("hidden")).toBe(true);
  fromApp({
    type: "slashdocs:paint",
    comments: [
      { id: "c-tab", anchor: tabAnchor },
      { id: "c-det", anchor: detailsAnchor },
    ],
    active: "c-tab",
  });
  expect(d.getElementById("panel-b")!.hasAttribute("hidden")).toBe(false);

  // Jumping to the collapsed <details> comment opens <details> even when the
  // browser reports a non-zero box for content-visibility:hidden content, and
  // pulsing it again after collapsing re-opens it.
  const detMark = d.querySelector('mark.slashdocs-mark[data-cid="c-det"]')!;
  detMark.getBoundingClientRect = () => new DOMRect(0, 0, 40, 16);
  detMark.scrollIntoView = vi.fn();
  fromApp({ type: "slashdocs:watch", id: "c-det" });
  const det = d.getElementById("det") as HTMLDetailsElement;
  expect(det.open).toBe(true);
  det.open = false;
  fromApp({ type: "slashdocs:pulse", id: "c-det" });
  expect(det.open).toBe(true);
  expect(detMark.scrollIntoView).toHaveBeenCalledTimes(2);
});

// A heading inside a tab that is not shown opens that tab, as a thread in
// that tab does, before it scrolls to the heading.
test("a heading link opens a tab that hides its heading", async () => {
  const source = `<!doctype html>
<html><body>
<div role="tablist">
  <button role="tab" id="tab-one" aria-controls="panel-one" aria-selected="true">One</button>
  <button role="tab" id="tab-two" aria-controls="panel-two" aria-selected="false">Two</button>
</div>
<section role="tabpanel" id="panel-one" aria-labelledby="tab-one"><p>Shown words</p></section>
<section role="tabpanel" id="panel-two" aria-labelledby="tab-two" hidden><h2 id="in-tab">Hidden heading</h2></section>
</body></html>`;
  const tagged = tagSource(await parseSource(source));
  const d = frame.contentDocument!;
  d.replaceChild(
    d.importNode(
      new DOMParser().parseFromString(tagged, "text/html").documentElement,
      true,
    ),
    d.documentElement,
  );
  d.querySelectorAll<HTMLElement>('[role="tab"]').forEach((tab) =>
    tab.addEventListener("click", () => {
      const open = d.getElementById(tab.getAttribute("aria-controls")!);
      d.querySelectorAll('[role="tabpanel"]').forEach((panel) =>
        panel.toggleAttribute("hidden", panel !== open),
      );
    }),
  );
  const panel = d.getElementById("panel-two")!;
  const heading = d.getElementById("in-tab")!;
  heading.getClientRects = () =>
    panel.hasAttribute("hidden")
      ? []
      : ([new DOMRect(0, 0, 40, 16)] as unknown as DOMRectList);
  heading.scrollIntoView = vi.fn();
  heading.animate = vi.fn() as unknown as Element["animate"];
  fromApp({ type: "slashdocs:navigate-heading", id: "in-tab" });
  expect(panel.hasAttribute("hidden")).toBe(false);
  expect(d.getElementById("panel-one")!.hasAttribute("hidden")).toBe(true);
  expect(heading.scrollIntoView).toHaveBeenCalledWith({
    block: "start",
    behavior: "instant",
  });
});

test("a heading link from before a section was renumbered finds the heading", async () => {
  const source = `<!doctype html>
<html><body>
<h2 id="10-shared-skills">10. Shared skills</h2>
<h2 id="11-next-steps-proposals">11. Next steps: proposals</h2>
</body></html>`;
  const tagged = tagSource(await parseSource(source));
  const d = frame.contentDocument!;
  d.replaceChild(
    d.importNode(
      new DOMParser().parseFromString(tagged, "text/html").documentElement,
      true,
    ),
    d.documentElement,
  );
  const heading = d.getElementById("11-next-steps-proposals")!;
  heading.getClientRects = () => [new DOMRect(0, 0, 40, 16)] as unknown as DOMRectList;
  heading.scrollIntoView = vi.fn();
  heading.animate = vi.fn() as unknown as Element["animate"];
  fromApp({ type: "slashdocs:navigate-heading", id: "10-next-steps-proposals" });
  expect(heading.scrollIntoView).toHaveBeenCalledTimes(1);
});

test("a heading link whose old number could name two headings goes nowhere", async () => {
  const source = `<!doctype html>
<html><body>
<h2 id="11-next-steps">11. Next steps</h2>
<h2 id="12-next-steps">12. Next steps</h2>
</body></html>`;
  const tagged = tagSource(await parseSource(source));
  const d = frame.contentDocument!;
  d.replaceChild(
    d.importNode(
      new DOMParser().parseFromString(tagged, "text/html").documentElement,
      true,
    ),
    d.documentElement,
  );
  const first = d.getElementById("11-next-steps")!;
  const second = d.getElementById("12-next-steps")!;
  for (const heading of [first, second]) {
    heading.getClientRects = () =>
      [new DOMRect(0, 0, 40, 16)] as unknown as DOMRectList;
    heading.scrollIntoView = vi.fn();
    heading.animate = vi.fn() as unknown as Element["animate"];
  }
  fromApp({ type: "slashdocs:navigate-heading", id: "10-next-steps" });
  expect(first.scrollIntoView).not.toHaveBeenCalled();
  expect(second.scrollIntoView).not.toHaveBeenCalled();
});
