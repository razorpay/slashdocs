# Highlights: shared context for every worker and reviewer

Read this file first, then your own brief. Also read [`GLOSSARY.md`](../../../GLOSSARY.md) and [ADR 0001](../../adr/0001-draw-private-highlights-in-the-document.md). Use the glossary's words in code, UI and commits.

## Goal

A signed-in reader selects text in a document and highlights it in green, amber or red. The highlights are private, persist across sessions, and are listed in a tab beside the comments.

## Steps

The steps run in order. A step starts only after the reviewer of the step before it answers `PASS`.

| Step | Worker                                         | Reviewer                         | Result                                     |
| ---- | ---------------------------------------------- | -------------------------------- | ------------------------------------------ |
| 1    | [Storage and API](1-api-worker.md)             | [Review](1-api-reviewer.md)      | The table and HTTP API                     |
| 2    | [In the document](2-document-worker.md)        | [Review](2-document-reviewer.md) | Create, see, recolor and delete highlights |
| 3    | [Highlights tab](3-panel-worker.md)            | [Review](3-panel-reviewer.md)    | The list, color filter and jump            |
| 4    | [Browser tests and docs](4-e2e-docs-worker.md) | [Review](4-e2e-docs-reviewer.md) | End-to-end proof and user docs             |

## Settled product decisions

The user made these decisions. Do not reopen them. If one cannot be built as written, stop and report why.

1. **Private.** slashdocs never shows or sends a highlight to another reader, whatever their role, including the document's owner.
2. **Not a comment.** No replies, resolve, reactions, unread marks or notifications.
3. **Who.** Any signed-in reader with at least the viewer role. A signed-out reader is asked to sign in.
4. **Colors.** Exactly three. The wire values are `green`, `amber` and `red`. The labels are "Note", "Keep in mind" and "Avoid". Green is the default, always: it does not change to the last color used. Amber is shifted clearly toward orange.
5. **Create.** Color dots in the selection toolbar, green first. One click highlights. The `H` key highlights the selection in green.
6. **Change.** A click on a highlight opens a small menu: change color, comment on the passage, delete. Delete offers Undo.
7. **Overlaps.** The newest color wins. The older highlight is trimmed, split in two, or removed when it is fully covered. Colors never mix.
8. **Comment Marks** keep the yellow fill and amber underline, and gain a small speech bubble icon at the end of the passage. Where a Comment Mark and a highlight share text, the highlight gives the fill, the comment keeps its underline and icon, and a click opens the comment.
9. **List.** A Highlights tab in the comments panel: document order, quote and color, color filter, click to jump.
10. **Edits.** A highlight follows its text as comments do. When its text is gone, it stays in the list as "Not found in this version" until the reader deletes it.
11. **Lifecycle.** Losing access hides highlights, and regaining access brings them back. Deleting the document deletes them.
12. **Print and export** never show highlights or the comment icon.

**Out of scope:** mixed colors, notes on highlights, sharing, CLI, MCP, and `slashdocs local`. In `slashdocs local` the feature must not appear at all.

## Engineering decisions

These were made while writing the briefs, to keep the steps compatible. A worker who finds a better way reports it before changing the contract.

- **The frame computes overlaps, and the server applies them in one transaction.** Documents can render text with scripts, which the server's HTML parser does not see. Only the frame knows the real ranges.
- **A trimmed highlight keeps its id.** A split gives the first piece the old id and the second a new id, with the same color and `created_at`.
- **If two highlights still overlap**, as after a race between two tabs, the newest `created_at` paints on top.
- **No live event is sent for highlights.** The document event stream goes to every reader, so it must not carry them. Another tab of the same reader updates on its next fetch.
- **Limits:** 1,000 highlights per reader per document, a 20,000-character quote, 100 trims per request, and 2 anchors per trim.

## API contract

All routes are in the `authed` group in `api/internal/server/server.go`, so an anonymous caller gets 401. All need `repo.RoleViewer`. Every query is scoped to the document **and** the caller.

| Route                                               | Body               | Answer                       |
| --------------------------------------------------- | ------------------ | ---------------------------- |
| `GET /v1/documents/:id/highlights`                  |                    | `200 {"items": [Highlight]}` |
| `POST /v1/documents/:id/highlights`                 | `CreateHighlight`  | `201 Highlight`              |
| `PATCH /v1/documents/:id/highlights/:highlight_id`  | `{"color": Color}` | `200 Highlight`              |
| `DELETE /v1/documents/:id/highlights/:highlight_id` |                    | `204`                        |

```ts
type Color = "green" | "amber" | "red";

type Highlight = {
  id: string; // "hlt_…"
  document_id: string;
  created_on_version_id: string; // as on a comment
  color: Color;
  anchor: Anchor; // the text anchor of comments; never a point
  current_placement?: object; // the same shape and rule as on a comment
  created_at: string;
  updated_at: string;
};

type CreateHighlight = {
  version_id: string;
  seq?: number; // as for a comment
  color: Color;
  anchor: Anchor;
  // The caller's older highlights that the new one overlaps.
  // No anchors: delete it. One: replace its anchor. Two: split it.
  trims?: { id: string; anchors: Anchor[] }[];
};
```

A highlight of another reader, or of another document, always answers **404**, the same as an id that does not exist. An unknown trim id is skipped for the same reason, and because another tab may have deleted it.

## Security ground rule

A document is untrusted HTML that shares an origin with the bridge, so its scripts can forge any message from the frame. The app must treat each frame message as hostile input: check its shape, cap its arrays, and act only on ids that the app already holds. ADR 0001 accepts that such scripts can _see_ highlights. It does not accept any path that lets another reader see them through slashdocs.

## Working rules

- Work on the branch `feat/highlights`, made from `master`. Make one commit or more per step, in the form `feat: …`, `test: …` or `docs: …`. Do not push, open a PR, or merge.
- Change only what the step needs. Do not rename the existing "highlight" code of comments: note it as a follow-up.
- Match the style of the code around you, comments included.
- Never edit an existing migration or generated file by hand.
- Database tests need Docker or `SLASHDOCS_TEST_DATABASE_URL`. **Without either they are skipped, and `go test` still says `ok`.** Neither `docker` nor `sqlc` was on the PATH when these briefs were written. A skipped test is not a passed test: report it as not run.
- Run `make format` before each commit, and check that it changed only your files.

## Worker handoff

End with this report:

```
STEP: <n>   BASE: <sha>   HEAD: <sha>
DONE: what now works, per acceptance criterion
CHECKS: each command, its result, and any skipped tests
DEVIATIONS: from the brief or the contract, with reasons (or "none")
OPEN: known gaps and risks (or "none")
```

## Reviewer rules

- You are read-only on the repository. Do not fix what you find. Put any probe test in a scratch folder, or remove it before you finish.
- Do not trust the worker's report. Read `git diff BASE..HEAD` in full, and run the checks yourself.
- Report only what you confirmed, with a way to reproduce it. Mark anything else as a question.
- **Blocking:** a broken decision or contract, a privacy or security hole, data loss, a regression, or a missing test for an acceptance criterion. Everything else is a nit.
- A check that you could not run is never a pass. When it covers an acceptance criterion, the verdict is `BLOCKED`.

```
STEP: <n>   REVIEWED: <base sha>..<head sha>
VERDICT: PASS | FAIL | BLOCKED
CRITERIA: each one, met or not, with evidence
BLOCKING: file:line, what happens, how to reproduce (or "none")
NITS: (or "none")
NOT RUN: checks that could not run, and why (or "none")
```

After a `FAIL`, the worker adds new commits, and the reviewer checks the fixes and what they touch.
