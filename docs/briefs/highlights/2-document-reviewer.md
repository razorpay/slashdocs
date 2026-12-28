# Step 2, reviewer: highlights in the document

Read [README.md](README.md), then [the worker's brief](2-document-worker.md). This step has the most risk: it changes code that comments and live editing depend on.

## The three worst failures

Test these first. Any one of them fails the step.

1. **A private highlight saved into the shared document.** Highlight text, edit inside it, beside it and across its edge, and save. Read the stored source: it must have no mark, class or attribute from the bridge. Repeat with a highlight nested in a Comment Mark, and with formatting such as bold applied over a highlight.
2. **Highlights lost on a failed save.** Make the create request fail while the new highlight overlaps two old ones. All old highlights must return, on screen and after a reload.
3. **Comments broken.** Comment painting, activation, the comment map, `N` and `Shift+N`, drafts, unread bars and live following must work as before. Look for highlight ids in comment state.

## Code review

- List every use of `slashdocs-mark` in the repository. For each one, decide whether the new mark needs the same treatment, and check that it got it. Include `source-map.ts`, `cursors.ts`, `document-export.ts` and `internal/render/page.css`.
- Read the frame message handlers as an attacker who controls the document. Try an unknown color, a huge array, an id the app does not hold, an id of a comment, and a create with no user action.
- Check that wrapping and anchoring code is shared, not copied.
- Check that existing tests were not weakened to pass.

## Behavior to try

Use a real browser if one can run. Otherwise use the jsdom harness, and list the rest under `NOT RUN`.

- A selection across paragraphs, list items, table cells, a link, inline code and SVG text.
- Overlap at the left, the right, the middle, the whole, an exact match, and across two highlights of different colors.
- The same phrase three times in one document: only the chosen one is highlighted, also after a reload.
- `H` with a selection, with none, in a text field, in Edit mode, and after `Esc`.
- A document that renders its text with a script after load.
- The menu near each edge of the window, on a narrow screen, and with the keyboard only.
- Comment on a highlighted passage, then delete the highlight: the comment stays.
- The comment icon must not move text. Compare the positions of nearby text with and without it, also at the end of a line.
- Colors on a light and a dark document, and in simulated red-green color blindness. Color names must be in the accessible names.
- `slashdocs local`: no dots, no `H`, and no request to `/highlights`.
- Print preview, and its HTML source.

## Commands

```bash
git diff BASE..HEAD
cd frontend && npm test && npm run lint && npm run format:check && npm run build
cd .. && go test -count=1 ./internal/... ./api/...
```

Confirm each of the twelve acceptance criteria by name. Check that the worker's list of cases for step 4 is complete.
