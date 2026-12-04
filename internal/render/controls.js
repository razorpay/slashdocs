(() => {
  // The bridge puts its own kv in place of the first one when it starts, so
  // a write reads the current one.
  const kv = () => window.slashdocs?.kv;
  const all = (selector) => [...document.querySelectorAll(selector)];
  // The values and the metadata of the document KV, and the reader. The
  // reader is undefined until the app tells, and null when not signed in.
  let items = {};
  let meta = {};
  let reader;

  // A shared control holds one value, under the key in data-kv.
  const read = (el) =>
    el.matches("input") ? el.value
    : el.matches(".counter") ? Number(el.querySelector("output").value)
    : el.querySelector('[aria-pressed="true"]')?.value ?? null;
  const source = new Map(all("[data-kv]").map((el) => [el, read(el)]));
  const show = (el, value) => {
    if (el.matches("input")) { if (el !== document.activeElement) el.value = value ?? ""; }
    else if (el.matches(".counter")) el.querySelector("output").value = value ?? 0;
    else el.querySelectorAll("button").forEach((b) => b.setAttribute("aria-pressed", b.value === value));
  };

  // A control for each reader holds the value of each reader, under the key
  // by:, their id, a colon and the end in data-kv-each.
  const own = (end) => reader && "by:" + reader.id + ":" + end;
  const values = (end) =>
    Object.keys(items)
      .filter((key) => key.startsWith("by:") && key.endsWith(":" + end))
      .map((key) => ({ key, value: items[key], name: meta[key]?.updated_by?.name || "" }));
  const drawEach = (el) => {
    const votes = values(el.dataset.kvEach);
    const mine = items[own(el.dataset.kvEach)];
    if (el.matches(".rating")) {
      const sum = votes.reduce((s, v) => s + Number(v.value), 0);
      const shown = mine ?? Math.round(sum / votes.length);
      el.querySelectorAll("button").forEach((b) => {
        b.toggleAttribute("data-on", Number(b.value) <= shown);
        b.setAttribute("aria-pressed", Number(b.value) === mine);
      });
      el.toggleAttribute("data-mine", mine !== undefined);
      el.dataset.summary = votes.length
        ? (sum / votes.length).toFixed(1) + " from " + votes.length + (votes.length === 1 ? " rating" : " ratings")
        : "No ratings yet";
      return;
    }
    el.querySelectorAll("button").forEach((b) => {
      const these = votes.filter((v) => v.value === b.value);
      b.dataset.count = these.length;
      b.title = these.map((v) => v.name).filter(Boolean).join(", ");
      b.style.setProperty("--share", votes.length ? these.length / votes.length : 0);
      b.setAttribute("aria-pressed", b.value === mine);
    });
  };

  // A task box follows its text: it has a record { done, text, at } under
  // a key of its own, with the text and the place of the task in the source.
  const textOf = (box) =>
    [...box.parentElement.childNodes]
      .filter((n) => !/^(UL|OL)$/.test(n.nodeName))
      .map((n) => n.textContent)
      .join(" ")
      .toLowerCase()
      .replace(/\s+/g, " ")
      .trim();
  const grams = (text) => new Set([...text].slice(1).map((c, i) => text[i] + c));
  const numbers = (text) => (text.match(/\d+/g) || []).join(" ");
  const boxes = all("[data-kv-follow]").map((el, i) => {
    const text = textOf(el);
    return { el, text, grams: grams(text), numbers: numbers(text), at: i, source: el.checked };
  });
  // like tells how alike two texts are, from 0 to 1, by the pairs of
  // letters that they share. It is the mean of two measures: the share of
  // all pairs, which a changed letter keeps high, and the share of the
  // pairs of the shorter text, which added words keep high.
  const like = (a, b) => {
    if (!a.size || !b.size) return 0;
    let both = 0;
    for (const g of a) both += b.has(g);
    return ((2 * both) / (a.size + b.size) + both / Math.min(a.size, b.size)) / 2;
  };
  // follow gives each box the key of its record: the record of the same
  // text, or else of the most like text with the same numbers, so that
  // "Ship v1" does not take the check of "Ship v2". The nearest place breaks
  // a tie. All readers get the same answer, as they have the same records.
  const records = new Map();
  const follow = () => {
    const pairs = [];
    for (const [key, record] of Object.entries(items)) {
      if (!key.startsWith("task:") || typeof record?.text !== "string") continue;
      const [g, n] = [grams(record.text), numbers(record.text)];
      for (const box of boxes) {
        const score = box.text === record.text ? 2 : box.numbers === n ? like(box.grams, g) : 0;
        if (score >= 0.7) pairs.push({ score, near: Math.abs(box.at - record.at), box, key });
      }
    }
    pairs.sort((a, b) => b.score - a.score || a.near - b.near || a.box.at - b.box.at || (a.key < b.key ? -1 : 1));
    records.clear();
    const taken = new Set();
    for (const { box, key } of pairs) {
      if (records.has(box) || taken.has(key)) continue;
      records.set(box, key);
      taken.add(key);
    }
  };
  const newKey = () => "task:" + (crypto.randomUUID?.() ?? Math.random().toString(36).slice(2));

  const rank = { viewer: 1, commenter: 2, editor: 3, owner: 4 };
  const may = (need) => reader === undefined || (rank[reader?.role] || 0) >= need;
  const inputs = (el) => (el.matches("input") ? [el] : [...el.querySelectorAll("button, input")]);

  // The lists of two tasks or more, which show how many are done. The page
  // does not change, so the controls are found once.
  const taskLists = all("ul, ol")
    .map((list) => [list, [...list.querySelectorAll(":scope > li > input[data-kv-follow], :scope > li > p:first-child > input[data-kv-follow]")]])
    .filter(([, tasks]) => tasks.length >= 2);
  const eaches = all("[data-kv-each]");
  const progress = () => taskLists.forEach(([list, tasks]) => {
    const done = tasks.filter((b) => b.checked).length;
    list.dataset.progress = done + " of " + tasks.length + " done";
    list.style.setProperty("--done", done / tasks.length);
    list.toggleAttribute("data-complete", done === tasks.length);
  });

  // The name of who set a value shows beside it, but not for a box that is
  // not checked or a field that is empty.
  const mark = (at, key, set) => {
    const by = set ? meta[key]?.updated_by?.name : "";
    if (by) at.dataset.by = by;
    else delete at.dataset.by;
  };

  function render() {
    const editor = may(rank.editor);
    const voter = may(rank.commenter) && !!reader;
    for (const [el, initial] of source) {
      const key = el.dataset.kv;
      const set = key in items;
      show(el, set ? items[key] : initial);
      mark(el.closest(".field") || el, key, set && items[key] !== "");
      inputs(el).forEach((i) => (i.disabled = !editor));
    }
    follow();
    for (const box of boxes) {
      const key = records.get(box);
      box.el.checked = key ? !!items[key].done : box.source;
      mark(box.el.parentElement, key, key && items[key].done);
      box.el.disabled = !editor;
    }
    for (const el of eaches) {
      drawEach(el);
      inputs(el).forEach((i) => (i.disabled = !voter));
    }
    progress();
  }

  // save writes a value at once, and puts it back when the write fails.
  function save(key, value) {
    const before = [items[key], meta[key]];
    if (value === null) delete items[key];
    else [items[key], meta[key]] = [value, { updated_by: reader || undefined }];
    render();
    const write = kv()?.set(key, value) ?? Promise.resolve();
    write.catch(() => {
      if (before[0] === undefined) delete items[key];
      else [items[key], meta[key]] = before;
      render();
    });
  }

  addEventListener("change", (e) => {
    const box = boxes.find((b) => b.el === e.target);
    if (box) save(records.get(box) || newKey(), { done: box.el.checked, text: box.text, at: box.at });
    else if (e.target.matches("[data-kv]")) save(e.target.dataset.kv, read(e.target));
  });
  addEventListener("click", (e) => {
    const b = e.target.closest("[data-kv] button, [data-kv-each] button");
    if (!b || b.disabled) return;
    const shared = b.closest("[data-kv]");
    if (shared?.matches(".counter")) save(shared.dataset.kv, read(shared) + Number(b.value));
    else if (shared) b.getAttribute("aria-pressed") !== "true" && save(shared.dataset.kv, b.value);
    else {
      // A second press of the vote of the reader takes the vote back.
      const key = own(b.closest("[data-kv-each]").dataset.kvEach);
      const value = b.closest(".rating") ? Number(b.value) : b.value;
      save(key, items[key] === value ? null : value);
    }
  });
  window.slashdocs?.on("kvchange", (e) => {
    if (e.items) [items, meta] = [{ ...e.items }, { ...e.meta }];
    if (e.reader !== undefined) reader = e.reader;
    for (const c of e.changes || []) {
      if (c.deleted) delete items[c.key];
      else [items[c.key], meta[c.key]] = [c.value, { updated_at: c.updated_at, updated_by: c.updated_by || e.updated_by }];
    }
    render();
  });
  render();
})();
