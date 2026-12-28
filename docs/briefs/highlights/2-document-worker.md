# Step 2, worker: highlights in the document

Read [README.md](README.md) first. Step 1 must have passed review.

## Outcome

A reader can highlight a selection, see their highlights when they come back, and recolor, comment on or delete one by clicking it. Comment Marks have their new icon.

## Read these

- `frontend/bridge/highlight.ts`: wraps text in marks. This is the Comment Mark code, despite its name.
- `frontend/bridge/bridge.ts`: `injectStyles`, `paint`, `placeComments`, `anchorByQuote`, `highlightIntact`, `repairAfterMutations`, `holdHighlights`, `releaseHighlights`, `activate`, `watchAnchor`, `selection`, `onModeKey`
- `frontend/bridge/document-export.ts`: `snapshotForPrint`
- `frontend/src/pages/doc-render-frame.tsx`: `paint`, and the handler for messages from the frame
- `frontend/src/pages/doc-workspace.tsx`, `doc-context.ts` and `doc-comment-popover.tsx`
- `frontend/src/api.ts` and `frontend/src/lib/queryKeys.ts`
- `frontend/tests/bridge.test.ts` and `frontend/tests/live-highlights.test.ts`: the test harness

## Build

1. **API client and data.** Add the four calls, a `highlights` query key, and one query in `DocWorkspace` that feeds both the frame and, later, the list. Do not run it for a signed-out reader.
2. **An on/off flag.** Give `DocWorkspace` a `highlights` property, as `notifications` is. `frontend/src/local/app.tsx` turns it off: no dots, no `H`, no request, no help text.
3. **Painting.** Send highlights to the frame beside the comments in `slashdocs:paint`, in their own field. Give them their own class and data attribute, such as `mark.slashdocs-reader-highlight[data-hid]`, so no comment query matches them. Share the wrapping, anchoring and following code instead of copying it.
   - Report results and positions in their own messages. Comment state, the comment map and the thread count must not see highlight ids.
   - Paint in `created_at` order, so the newest is on top.
   - Support text in SVG as Comment Marks do.
4. **Colors.** One flat fill each, no underline. Keep the forced dark text. Starting values: green `#bbf7d0`, amber `#fdba74`, red `#fca5a5`. Tune them so all three and the comment yellow `#fef3c7` are easy to tell apart, on light and dark documents. Text contrast must be at least 4.5:1.
5. **Toolbar.** Three dots, green first, named "Highlight: Note", "Highlight: Keep in mind" and "Highlight: Avoid", with tooltips. They must be reachable by keyboard and work with the compact layout on narrow screens.
6. **`H` key.** Add it beside `C` in `onModeKey`, with the same guards. With nothing selected it does nothing.
7. **Overlaps.** Before a create, the frame compares the new range with the ranges of the painted highlights, and sends `trims` as the contract says. Use `describeAnchor` for the pieces that remain. Drop a piece that has only white space. Snap to words as comments do.
8. **Create flow.** Paint at once, then save. If the save fails, restore the earlier state exactly, and show a toast with Retry.
9. **Menu.** A click on a highlight opens a small app menu beside it: three colors with the current one marked, "Comment", and "Delete". Place it as the comment popover is placed. Esc and a click outside close it. "Comment" starts a comment draft on the same passage. Only one of the menu and the comment popover is open at a time.
10. **Delete with Undo.** Put it in a hook that step 3 can reuse. Undo creates the highlight again with the same color and anchor. A new id is fine.
11. **Comment Mark icon.** A small speech bubble at the end of the **last** mark of a passage, drawn with CSS so that it is not in the text. It must not move the author's text: position it out of the flow. Marks in SVG and unsent drafts do not need it.
12. **Shared text.** Where the two marks nest, in either order, show the highlight's fill and the comment's underline and icon. A click opens the comment.
13. **Signed out.** The dots and `H` go to sign-in, and the reader returns to the document. Restoring the selection is not needed.
14. **Shortcuts dialog.** Add `H`, only where highlights are on.

## Traps

- **Saving edits.** In Edit mode the frame turns the live DOM back into source. Every place that knows the bridge's own nodes must learn the new mark, or **a private highlight is written into the shared document**. See `BRIDGE_WRAPPER` and `BRIDGE_NODE` in `frontend/bridge/source-map.ts`, and `BRIDGE_ELEMENTS` in `frontend/bridge/cursors.ts`. Search for every use of `slashdocs-mark`.
- **Print.** `printDocumentHTML` in `frontend/src/lib/document-export.ts` and the print styles in `injectStyles` hide marks by class. Unwrap highlights in the snapshot, so not even their attributes leave. Hide the comment icon too.
- **Author styles.** `internal/render/page.css` styles `.prose mark:not(.slashdocs-mark)`. Without a change, highlights in Markdown documents get the wrong look.
- **`Esc` then `H`** goes home already. That chord must keep working and must not highlight.
- **`H` is a letter.** It must type normally in Edit mode, inputs and the document's own fields.
- **Forged messages.** Check the color against the three values, validate anchors, cap arrays, and accept trims only for ids in the loaded list, with at most two anchors. Ignore a create when `navigator.userActivation` exists and is not active.
- **Text selection.** Painting splits text nodes. Use the existing save and restore of the selection.

## Acceptance criteria

Cover each with unit tests in `frontend/tests` or beside the component, except where only a real browser can show it. List those for step 4.

1. A dot highlights in its color, `H` in green, and the highlight returns after a reload.
2. Overlaps trim, split and remove as decided, including across elements and with two old highlights at once.
3. A failed save restores the earlier highlights, trimmed ones included.
4. The menu recolors, comments and deletes, and Undo restores.
5. Highlights stay on their text through live edits and script changes to the DOM.
6. An edit saved over highlighted text produces source with no trace of the highlight.
7. Print output has no highlight mark, attribute or comment icon.
8. On shared text, the click opens the comment, and the fill and underline are as decided.
9. The icon shows once per comment, and copied text does not include it.
10. Forged or malformed frame messages change nothing.
11. `slashdocs local` shows no highlight feature and makes no highlight request.
12. All earlier comment tests pass without weaker assertions.

## Checks

```bash
cd frontend && npm test && npm run lint && npm run format:check && npm run build
cd .. && go test ./internal/... ./api/...
```
