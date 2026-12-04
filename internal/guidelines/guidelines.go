// Package guidelines holds the slashdocs document authoring guidelines shared by
// the CLI (slashdocs guidelines) and the server-side MCP tool
// (get_authoring_guidelines). Content is intentionally plain text so agents
// can read it directly before writing a slashdocs document; both surfaces offer
// the same sections with progressive disclosure from an index.
package guidelines

import "strings"

// Page is one addressable guidelines section.
type Page struct {
	Path    []string
	Summary string
	Body    string
	Aliases [][]string
}

var Pages = []Page{
	{
		Path:    []string{"core"},
		Summary: "The single-file HTML contract and default authoring posture.",
		Body: `slashdocs guidelines: core

A document is ONE HTML file.
  - Anything reasonable that fits in a single .html file is fine, including
    inline code and external stylesheets, fonts, scripts, Mermaid/CDN assets,
    iframes, workers, media, data: URLs, and blob: URLs.
  - Prefer semantic, selectable HTML for prose and data. Review comments anchor
    more reliably when text is real text instead of pixels.
  - Keep the first screen useful. slashdocs opens the rendered document directly,
    so avoid marketing-style wrappers around documents that are meant to be read
    or reviewed.
  - Do not hide important content behind hover-only interactions. Readers and
    reviewers should be able to scan, select, copy, and comment on the artifact.

A document can also be Markdown, or another format that slashdocs shows as a
styled page. See:
  slashdocs guidelines core formats

Useful next pages:
  slashdocs guidelines core assets
  slashdocs guidelines core formats
  slashdocs guidelines rendering theme
  slashdocs guidelines review
`,
	},
	{
		Path:    []string{"core", "formats"},
		Summary: "Markdown, MDX, notebooks, tables and code as documents.",
		Aliases: [][]string{{"formats"}, {"markdown"}},
		Body: `slashdocs guidelines: core formats

A document keeps its source in one format for good. The file extension gives
the format at create, and --format overrides it (the MCP tool takes format):
  html      .html .htm    your own page, with full control of the design
  markdown  .md           GitHub Flavored Markdown
  mdx       .mdx          Markdown with components
  text      .txt .log     plain text with numbered lines
  csv, tsv  .csv .tsv     a table; the first row is the header
  notebook  .ipynb        a Jupyter notebook with its outputs
  code      .py .go ...   highlighted code with numbered lines, for any
                          language that has a common file extension

slashdocs shows each format other than HTML as a styled page that follows the
reader's theme. You pull and push the source as it is, and edit_document finds
and replaces text in it. Readers comment on the page. Editors change the
source through an agent: only HTML documents can be edited in the browser.

HTML is the default, because people can edit an HTML document in the
browser. Choose another format when the file itself matters: a README or
docs that also live in a repository, a checklist that an agent keeps, a
notebook, a data file or source code.

Markdown supports:
  - Tables, task lists, strikethrough, footnotes, definition lists, and
    autolinks.
  - Shared task lists: readers check and uncheck the tasks of - [ ] and
    - [x] items, and all readers see the change at once. The check is in the
    document KV, not in the source, so a check makes no version. [x] is the
    state of a task that no reader changed. A check follows its task through
    your edits, as a comment follows its text: fix, add to or move a task,
    or add tasks around it, and it stays checked. A task that you write
    again in other words, or whose numbers change, such as v1 to v2, starts
    with the state of the source.
  - Highlighted code: put the language after the fence, as in ` + "```go" + `.
  - Diagrams: a ` + "```mermaid" + ` fence.
  - Math: $inline$, $$display$$ (it can span lines), or a ` + "```math" + ` fence.
  - Alerts: a block quote that starts with [!NOTE], [!TIP], [!IMPORTANT],
    [!WARNING] or [!CAUTION] on its own line.
  - Front matter: title becomes the heading when the text starts with no
    "# " heading, and description the lead paragraph under it.
  - HTML, as in an HTML document, for what Markdown cannot say.

MDX: imports, exports and {/* comments */} show nothing. A component on lines
of its own holds Markdown. <Note>, <Tip>, <Info>, <Warning>, <Caution>,
<Danger> and <Callout type="..."> are alerts. <Tabs>/<Tab title>, <Steps>/<Step
title> and <Cards>/<Card title> have their own styles. Other components show
their content. Expressions such as {props.name} show as text.

MDX controls keep their values in the document KV, and all readers see a
change at once. Write each control on a line of its own:
  <Choice name="status" options="Todo, Doing, Done" value="Todo" />
      buttons of which the reader presses one
  <Field label="Owner" placeholder="Who drives this?" />
      a line of text
  <Date label="Launch date" />
      a date
  <Counter label="Open bugs" value="3" />
      a number, with buttons for less and more
  <Poll label="Launch day" options="Mon, Tue, Wed" />
      each reader votes for one option, and each option shows its votes
  <Rating label="How clear is this plan?" />
      each reader gives one to five stars, and the mean shows
name gives the key of the value, and label shows beside the control. When
one of the two is not set, the other gives it. value is the value until a
reader changes it. Controls of the same name share one value. Editors set
choices, fields, dates, counters and tasks. Commenters vote in polls and
rate, and a second press takes the vote back. The name of who set a value
shows beside it, and the names of the voters show on each option of a
poll: votes are not secret.

CSV and TSV: a click on a header sorts the rows, for that reader only.
`,
	},
	{
		Path:    []string{"core", "assets"},
		Summary: "How images, fonts, CDNs, and embedded media should be handled.",
		Aliases: [][]string{{"assets"}},
		Body: `slashdocs guidelines: core assets

slashdocs stores your HTML, not a directory of supporting files.
  - slashdocs does NOT host assets for you. There is no image/file hosting.
  - Embed important images as base64 data URLs:
      data:image/png;base64,...
  - External HTTPS URLs are allowed when you control them or they are stable
    enough for the document's purpose.
  - CDNs, external stylesheets, fonts, scripts, iframes, workers, media,
    data: URLs, and blob: URLs are allowed.
  - If the document must remain useful offline or years later, inline the
    critical CSS, JS, and images.
  - Keep large generated assets intentional. A single HTML file can become hard
    to review if it carries many megabytes of media.
`,
	},
	{
		Path:    []string{"core", "publishing"},
		Summary: "Create and update documents from the CLI.",
		Aliases: [][]string{{"publishing"}, {"publish"}},
		Body: `slashdocs guidelines: core publishing

Publish a new document:
  slashdocs docs create report.html --title 'Report'

Push an update to an existing document:
  slashdocs docs pull <doc_id> --out report.html
  (edit report.html)
  slashdocs docs push <doc_id> report.html --summary 'Address comments'

  Pull to a file with the extension of the format of the document, such as
  report.md for a Markdown document. The server refuses a push of a file of
  another format, though code may change its language.

Change existing text without uploading the file again:
  slashdocs docs edit <doc_id> --old 'TTL of 10 minutes' --new 'TTL of 5 minutes'

Each --old must occur exactly once in the current HTML; add surrounding text to
make it unique, or pass --all to replace every occurrence. Repeat --old/--new
for several edits, or pass --edits edits.json. If one edit does not match,
nothing is saved. Prefer edit for small changes: the rest of the document stays
byte-for-byte the same and comments elsewhere stay anchored.

Write one change per line in --summary; the version history shows each line
as a list item.

A pull with --out records which state of the document the file holds, and the
push sends it. A push of a file with no recorded state is refused, so pull with
--out before you edit, and push that file. When other people changed other
text after your pull, the server merges your push with their edits, and the
CLI writes the merged version into the file. When they changed the same text,
the push is refused and their text stays: pull again, and make your change
again.

Give a document an expiry, only when the user asks for one:
  slashdocs docs create notes.html --title 'Scratch' --ttl 7d
  slashdocs docs update <doc_id> --ttl 3mo
  slashdocs docs update <doc_id> --ttl never

The server keeps a document until its owner deletes it. With --ttl, the
server deletes the document after that period, with its history and comments,
and nobody can undo that. A period is a whole number and a unit: min, h, d, w
or mo (30 days). The command prints the date and how long that is from now:
make sure that it is the period that the user asked for, and tell the user
the date. Ask the user to confirm before you set or shorten the expiry of a
document that already exists. A push or an edit does not move the expiry.

Publishing model:
  - Creating a document stores the uploaded HTML as version 1.
  - Pushing HTML, or editing its text, creates a new immutable version.
  - People with the editor role edit the document live in the slashdocs UI,
    several at once: words, paragraphs, lists, bold, italic and links. Each
    edit reaches the document as they type, and changes only the HTML of the
    element they edit. One sitting of edits is one version. The UI shows
    versions as the document's history, where people preview and restore
    them.
  - Runtime KV changes from uploaded HTML do not create versions; see:
      slashdocs guidelines interactivity kv

Before publishing, run the relevant guideline pages for the kind of document you
are authoring. For example:
  slashdocs guidelines rendering theme
  slashdocs guidelines review
`,
	},
	{
		Path:    []string{"rendering"},
		Summary: "How slashdocs renders uploaded HTML inside the reader.",
		Body: `slashdocs guidelines: rendering

slashdocs renders uploaded HTML inside the document reader.
  - The document should be complete on its own and not depend on parent-page DOM.
  - Assume the document may be resized often as sidebars, comments, and browser
    windows change.
  - Use responsive layout constraints instead of viewport-only tricks.
  - Keep text selectable. Commenting and review workflows work best on real text.
  - Links should be explicit and safe for a reader to open in a new tab.
  - If your document has scripts, make initialization idempotent; the render
    frame may reload as versions or theme settings change.
  - Put text that people may fix in the HTML. Editors can change text that a
    script shows only when it is exactly one string literal in an inline
    script, or one string value in a <script type="application/json"> block.
    Text that code builds, such as "Total: " + n, is read only in the browser:
    editors ask an agent to change it.

Useful next pages:
  slashdocs guidelines rendering theme
  slashdocs guidelines rendering layout
  slashdocs guidelines interactivity
`,
	},
	{
		Path:    []string{"rendering", "theme"},
		Summary: "Follow the reader's light/dark theme.",
		Aliases: [][]string{{"theme"}, {"themes"}},
		Body: `slashdocs guidelines: rendering theme

Theme: follow the reader's slashdocs theme.
  The viewer chooses light or dark in the slashdocs UI. The render bridge sets
  this attribute on <html> inside your document and keeps it in sync:

    <html data-slashdocs-theme="light">
    <html data-slashdocs-theme="dark">

  Opt in by defining your palette against the attribute and driving the page
  from variables:

    :root[data-slashdocs-theme="dark"] {
      --bg: #0b0d12; --ink: #e7ecf3;
    }
    :root { --bg: #fff; --ink: #111; }
    body { background: var(--bg); color: var(--ink); }
    html { color-scheme: light; }
    :root[data-slashdocs-theme="dark"] { color-scheme: dark; }

  Notes:
  - "system" is resolved to a concrete light/dark before it reaches you.
  - The attribute is set before your own scripts run, so read it at startup for
    anything JS has to draw (charts, diagrams):
      const theme = document.documentElement.getAttribute('data-slashdocs-theme');
  - The value updates live when the reader toggles; CSS reacts automatically.
  - For JS, listen for the event on your own window. It fires once after the
    page loads and again each time the reader toggles:
      window.addEventListener('slashdocs:theme', e => {
        // e.detail.theme is "light" or "dark"
      });
  - Never call location.reload() on a theme change. Re-render the part that
    depends on the theme instead; a reload fights the render bridge and can
    leave the reader flickering.
  - Do NOT ship your own theme toggle. The slashdocs UI is the single control.
  - A document that never references data-slashdocs-theme keeps its hard-coded
    look, so theming is strictly opt-in.
`,
	},
	{
		Path:    []string{"rendering", "layout"},
		Summary: "Responsive, printable, review-friendly layout guidance.",
		Aliases: [][]string{{"layout"}},
		Body: `slashdocs guidelines: rendering layout

Layout for reading and review:
  - Use real headings, paragraphs, tables, lists, and figures where they fit.
  - Keep line lengths comfortable and leave enough space for comment highlights.
  - Prefer responsive grids and wrapping tables to fixed-width canvases for
    operational reports, specs, and trackers.
  - If you include a print stylesheet, keep it additive and avoid hiding content
    that reviewers need in the browser.
  - Avoid UI text overlapping content at narrow widths. Test mobile-sized and
    split-pane-sized viewports, not only a full desktop window.
  - For dashboards or trackers, make controls compact and predictable. The first
    screen should be the working surface, not a landing page.
`,
	},
	{
		Path:    []string{"interactivity"},
		Summary: "Scripts, controls, links, and stateful document behavior.",
		Body: `slashdocs guidelines: interactivity

Interactive documents are allowed.
  - Inline scripts, external scripts, iframes, workers, blob: URLs, and
    client-side rendering are allowed inside the single HTML file.
  - Prefer progressive enhancement: the core information should remain readable
    if a script is slow or a CDN is unavailable.
  - Use ordinary form controls for document-local tools: selects for option
    sets, checkboxes/toggles for binary state, inputs/sliders for numbers, and
    buttons for clear commands.
  - For links, make the target obvious in the visible text.
  - For persisted document-local state such as tracker rows and dropdown
    selections, use the slashdocs KV primitive:
      slashdocs guidelines interactivity kv
  - For document sign-off, use the native approval workflow instead of
    hand-rolled KV approval state:
      slashdocs guidelines review approvals
  - For documents that render files from GitHub at read time, use the GitHub
    bridge rather than embedding credentials or fetching private URLs directly:
      slashdocs guidelines interactivity github
  - For live-state printing and generated file downloads:
      slashdocs guidelines interactivity exports
`,
	},
	{
		Path:    []string{"interactivity", "exports"},
		Summary: "Print live document state and download generated files safely.",
		Aliases: [][]string{{"print"}, {"downloads"}},
		Body: `slashdocs guidelines: interactivity exports

Print and download buttons:
  - Call window.print() or window.slashdocs.print() directly from a click handler.
    Export as PDF in the document toolbar uses the same live-document snapshot.
  - Call window.slashdocs.download({ filename: "report.txt", blob: new Blob([text],
    { type: "text/plain" }) }) from a click handler. It returns a Promise.
    Prepare large or asynchronous exports before the user clicks Download.
  - Downloads accept file bytes, not a remote URL or filesystem path, and are
    limited to 20 MB. Names are normalized. Requests need browser user activation
    and are limited to one document-initiated export per five seconds.
  - Native download links remain sandboxed. Use the download API for generated
    files. No file is automatically opened or executed by slashdocs.

Print preparation is optional:
  - Existing synchronous beforeprint listeners can reveal collapsed sections.
  - For asynchronous preparation, register:
      window.addEventListener("slashdocs:beforeprint", event => {
        event.detail.waitUntil(revealSectionsForPrint());
      });
  - Register before printing, and call waitUntil synchronously in the listener.
    The platform waits up to 1.5 seconds, then snapshots the current DOM even if
    preparation rejects, hangs, or has no listener.
  - Use afterprint or slashdocs:afterprint to restore temporary document changes.
  - The preview preserves live form values, open details, and readable canvases.
    Password/file inputs are excluded. The snapshot has scripts disabled;
    embedded frames, inaccessible cross-origin canvases, and unmounted content
    cannot be captured. Render that content into the DOM during preparation.
  - Use @media print for pagination and print-only styling. Users can retry with
    the Print / Save as PDF button in the preview if their browser blocks auto-print.
`,
	},
	{
		Path:    []string{"interactivity", "kv"},
		Summary: "Persist tracker fields, dropdowns, and other document-local state.",
		Aliases: [][]string{{"kv"}, {"state"}, {"store"}, {"storage"}},
		Body: `slashdocs guidelines: interactivity kv

Uploaded HTML can use a document-scoped KV store through window.slashdocs.kv.
This is for runtime state such as tracker fields, dropdown choices,
checkboxes, and lightweight workflow metadata. (For document sign-off, prefer
the native approval workflow: slashdocs guidelines review approvals.)

API:
  const value = await window.slashdocs.kv.get("tracker:owner");
  const all = await window.slashdocs.kv.all();

  await window.slashdocs.kv.set("tracker:owner", {
    status: "done",
    by: "pm@example.com"
  });

  await window.slashdocs.kv.delete("tracker:owner");

  await window.slashdocs.kv.patch({
    "tracker:owner": { status: "done" },
    "tracker:old-row": null
  });

  await window.slashdocs.kv.undo();
  await window.slashdocs.kv.redo();

Events:
  function renderFromKV(event) {
    // event.source is "initial" for hydrate and "local" for local writes.
    // event.revision is the document KV revision.
    // event.items exists on hydrate/all-key snapshots.
    // event.changes exists on writes and lists changed keys.
    // event.operation is "set", "delete", "patch", "undo", or "redo".
  }

  window.slashdocs.on("kvchange", renderFromKV);
  window.slashdocs.off("kvchange", renderFromKV);

  window.addEventListener("kvchange", e => {
    // e.detail is the same event payload.
  });

Semantics:
  - KV is scoped to one document. One document's keys are not visible to another.
  - KV is document-level state, not version-level state.
  - KV writes persist immediately. There is no Save button for KV updates.
  - KV writes do not create document versions.
  - Template/HTML updates still go through the ordinary publish/version flow.
  - Viewers can read KV values. Editors can write KV values. Commenters can
    write the keys of their own (see below).
  - Values must be JSON-serializable.
  - null is a delete sentinel. set(key, null) deletes key, and passing null or
    undefined in patch deletes that key.
  - Keys must be non-empty, at most 128 bytes, and use only letters, numbers,
    dot, underscore, colon, or dash.
  - Values can be up to 64 KiB. A patch can change up to 256 keys and the
    request body can be up to 256 KiB.
  - slashdocs keeps an in-session undo/redo stack for local KV writes made through
    window.slashdocs.kv. Ctrl/Cmd+Z undoes the last local KV write; Ctrl/Cmd+Y and
    Ctrl/Cmd+Shift+Z redo it. Undo/redo apply ordinary KV patches, persist
    immediately, and emit kvchange events with operation "undo" or "redo".
  - Undo/redo is scoped to the current document iframe session. It does not
    create versions and should not be used as an audit log.
  - Treat kvchange as a render/update signal and read the payload or call
    get/all for the state you need. Do not rely on remote realtime fanout unless
    a future slashdocs guideline explicitly promises it.

Who changed a key, and who reads:
  const meta = await window.slashdocs.kv.meta();
  // { "tracker:owner": { updated_at: "...", updated_by: { id, name } } }

  const me = await window.slashdocs.me();
  // { id, name, picture_url, role } or null for a reader who is not signed
  // in. role is "viewer", "commenter", "editor" or "owner".

  - The hydrate event also carries meta and reader, and each change carries
    updated_by. A document sees no email of any person.
  - A key that starts with by:, an id and a colon belongs to that person,
    such as "by:" + me.id + ":vote.launch". Only they write it, whatever
    their role, and commenters write such keys too. Use these keys for
    votes, ratings and other values that each reader gives once. Editors
    write all other keys. All readers read all keys, with the name of who
    wrote each, so a vote is not secret.

Small dropdown example:
  <select id="status">
    <option value="pending">Pending</option>
    <option value="approved">Approved</option>
    <option value="blocked">Blocked</option>
  </select>

  <script>
    const key = "tracker:status";
    const select = document.querySelector("#status");

    window.slashdocs.kv.get(key).then(value => {
      if (value) select.value = value;
    });

    select.addEventListener("change", () => {
      window.slashdocs.kv.set(key, select.value);
    });

    window.slashdocs.on("kvchange", event => {
      if (event.items && event.items[key]) {
        select.value = event.items[key];
        return;
      }
      if ((event.changes || []).some(change => change.key === key)) {
        window.slashdocs.kv.get(key).then(value => {
          if (value) select.value = value;
        });
      }
    });
  </script>
`,
	},
	{
		Path:    []string{"interactivity", "github"},
		Summary: "Render GitHub repository files as reviewable document content.",
		Aliases: [][]string{{"github"}, {"github-backed"}, {"git-source"}},
		Body: `slashdocs guidelines: interactivity github

Uploaded HTML can read a GitHub repository file through
window.slashdocs.github.getRawContent. Use this for specifications, generated
references, package metadata, source definitions, and other content that should
remain in GitHub while being rendered and reviewed in slashdocs.

API:
  const file = await window.slashdocs.github.getRawContent({
    owner: "razorpay",
    repo: "example",
    path: "api/openapi.json",
    ref: "main"
  });

  // file contains owner, repo, path, ref, and content.
  // The document chooses how to parse and render file.content.

Ref behavior:
  - ref may be a branch, tag, or commit SHA.
  - Prefer a stable commit ref unless the document intentionally needs to follow
    a floating branch or tag. Floating refs can change without a new slashdocs
    version, so existing comments may need to be re-anchored.
  - Show the repository, path, and ref in the rendered document so reviewers know
    exactly what source they are reading.

Access and security:
  - Every reader loads the file using their own connected GitHub account and can
    only read repositories that GitHub permits that account to access.
  - Private organisation repositories may also require organisation approval of
    the configured GitHub integration.
  - slashdocs keeps the GitHub token outside uploaded HTML. Never put a token in the
    document or fetch a private raw.githubusercontent.com URL directly.
  - Treat repository content as untrusted input. Parse known formats and build DOM
    with textContent. Do not eval source code or assign arbitrary repository
    content to innerHTML.
  - Files are limited to 50 MiB.

Connection fallback:
  If loading fails because the reader may not have connected GitHub, offer a
  visible button that calls window.slashdocs.github.connect(). The trusted slashdocs
  shell starts the connection flow and returns to the same document. Also show a
  useful error because an incorrect path, ref, or repository permission can fail
  in the same place.

Reviewability:
  - Convert the source into semantic, selectable headings, paragraphs, lists,
    tables, and code blocks. Content added after the fetch remains commentable.
  - Do not render important review text only into canvas, images, or inaccessible
    widgets.
  - Keep stable DOM structure and headings when possible so comments can be
    re-anchored across slashdocs versions.

Small JSON renderer example:
  <p id="source">Loading GitHub source…</p>
  <dl id="metadata"></dl>

  <script>
    const source = document.querySelector("#source");
    const metadata = document.querySelector("#metadata");

    async function renderGitHubFile() {
      try {
        const file = await window.slashdocs.github.getRawContent({
          owner: "razorpay",
          repo: "example",
          path: "package.json",
          ref: "0123456789abcdef0123456789abcdef01234567"
        });
        const manifest = JSON.parse(file.content);
        source.textContent =
          file.owner + "/" + file.repo + ":" + file.path + "@" + file.ref;

        for (const [label, value] of [
          ["Package", manifest.name || "Unnamed"],
          ["Version", manifest.version || "Not specified"]
        ]) {
          const term = document.createElement("dt");
          const description = document.createElement("dd");
          term.textContent = label;
          description.textContent = value;
          metadata.append(term, description);
        }
      } catch (error) {
        source.textContent = String(error && error.message || error);
        const connect = document.createElement("button");
        connect.type = "button";
        connect.textContent = "Connect GitHub";
        connect.addEventListener("click", () => {
          window.slashdocs.github.connect();
        });
        source.after(connect);
      }
    }

    renderGitHubFile();
  </script>
`,
	},
	{
		Path:    []string{"review"},
		Summary: "Make documents easy to comment on, revise, and approve.",
		Aliases: [][]string{{"comments"}, {"accessibility"}, {"a11y"}},
		Body: `slashdocs guidelines: review

Write documents for review, not just display.
  - Use real text for important claims, numbers, headings, and decisions.
  - Keep tables and lists selectable whenever possible.
  - Give charts and screenshots nearby captions or summaries so comments can
    refer to them precisely.
  - Preserve stable headings between versions so reviewers can keep orientation.
  - Use accessible labels for controls in interactive documents.
  - Keep approval or tracker controls close to the content they affect.
  - Use KV for live document-local workflow state. Use versioned HTML updates for
    changes to the document template or source content.
  - For formal sign-off, use the native approval workflow:
      slashdocs guidelines review approvals

Right after you publish for review, wait for the feedback:
  slashdocs docs wait <doc_id>

It returns the threads with new messages when the reviewer stops writing for 2
minutes, and an approval or a rejection at once. Change the document or answer
in each thread, reply in each thread with what you did, push, and wait again.
Each wait gives only feedback that is new to you. Stop when the document is
approved, or when the person tells you to stop.
`,
	},
	{
		Path:    []string{"review", "approvals"},
		Summary: "Request and track document sign-off with the native approval workflow.",
		Aliases: [][]string{{"approvals"}, {"approval"}, {"approve"}},
		Body: `slashdocs guidelines: review approvals

slashdocs has a first-class approval workflow. Prefer it over hand-rolled KV
approval state: it is version-aware, server-enforced, and shows up in the
reader UI and document listings.

Model:
  - The document owner assigns approvers. Approvers need viewer access first.
    Anyone with access can be an approver, also a person who edited the
    document. An approver who loses read access stops being an approver.
  - Approvers approve or reject what the document says now. A decision vouches
    for the content (its sha256), not for a version number.
  - The document is "approved" only when every assigned approver approved.
  - A new version with changed content resets every decision: the approvers
    review it again. A version with the same content as an approved one, such
    as a restore, shows that approval.
  - Approvers can revoke their decision at any time.
  - With chat notifications on (Slack or Google Chat), an approver hears when
    they are asked, and the owner hears each approval or rejection.
  - While other people type in the document, a decision is refused: decide
    when they are done.
  - A rejection needs either open comments of yours on the document (they say
    what to change) or a reason; a note is optional when approving. Approving
    with open comments in the UI asks you to confirm.

Commands:
  slashdocs docs approvers add <doc_id> --to reviewer@org.example
  slashdocs docs approvers list <doc_id>
  slashdocs docs approvers remove <doc_id> <approver_id>
  slashdocs docs approvals list <doc_id> [--version <version_id>]
  slashdocs docs approve <doc_id> [--version <version_id>] [--note "..."]
  slashdocs docs reject <doc_id> [--note "what needs to change"]
  slashdocs docs revoke-approval <doc_id> [--version <version_id>]

The document response includes approval_status and approval_summary once
approvers are assigned; use --json for machine-readable output.

Over MCP, the owner's side is available (the rules above apply unchanged):
  request_document_approval  ask a person or bot to approve (share first)
  list_document_approvers    who was asked, with the approval-request IDs
  list_document_approvals    what each decided on a version, and the status
  remove_document_approver   take a request back
Approving, rejecting and revoking are not available over MCP: an approval is the
approver's own decision, made through the UI, the CLI or the API.
`,
	},
}

// Find returns the page whose path or alias matches the normalized path.
func Find(path []string) (Page, bool) {
	for _, p := range Pages {
		if samePath(path, p.Path) {
			return p, true
		}
		for _, alias := range p.Aliases {
			if samePath(path, NormalizePath(alias)) {
				return p, true
			}
		}
	}
	return Page{}, false
}

// NormalizePath lowercases, splits, and canonicalizes user-supplied section
// path segments so lookups tolerate spacing and underscore variants.
func NormalizePath(parts []string) []string {
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		for _, token := range strings.Fields(strings.ToLower(part)) {
			token = strings.ReplaceAll(token, "_", "-")
			if token != "" {
				out = append(out, token)
			}
		}
	}
	return out
}

func samePath(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
