# Step 3, worker: the Highlights tab

Read [README.md](README.md) first. Step 2 must have passed review.

## Outcome

The comments panel has two tabs, Comments and Highlights. The Highlights tab lists every highlight that the reader made in the document, and takes them to any of them.

## Read these

- `frontend/src/pages/doc-comments.tsx`: `CommentsList`, its filters, `Quote`, `PlacementBadge` and the empty state
- `frontend/src/pages/doc-workspace.tsx`: the panel, `listOpen`, `pickComment` and `jumpToComment`
- `frontend/src/lib/comment-order.ts`: `inDocumentOrder`
- `frontend/src/components/layout/doc-bar-frame.tsx`: `CommentsToggle`
- `frontend/src/pages/doc-comments-list.test.tsx`: the test pattern
- The query, positions and delete hook from step 2

## Build

1. **Tabs.** Add Comments and Highlights at the top of the panel, with the correct tab roles and arrow keys. Comments is the default. Remember the tab while the document is open. The panel's accessible name must fit both tabs.
2. **Its own component**, in its own file. Do not grow `CommentsList` with conditions. Share small parts, such as `Quote` and the "Not found" badge.
3. **Rows.** A color swatch with its label as text, the quote, and when it was made. Order by place in the document, using the positions from step 2. Highlights with no place go last, oldest first.
4. **Filter.** All, Note, Keep in mind and Avoid, each with its swatch and count. A new document resets the filter.
5. **Jump.** A click closes the panel as it does for comments, scrolls to the highlight and pulses it. It must also open a closed `<details>` or tab that hides the text, as comments do (`revealHiddenMarks`). It does not open the menu.
6. **Delete.** A button on each row, with Undo from the step 2 hook. The focus goes to the next row, not to the page. This is the only way to delete a highlight whose text is gone.
7. **Not found.** Show "Not found in this version" by the same rule as comments: what the frame reports, and the server's `current_placement` where the frame cannot tell. Such a row does not jump, and says why.
8. **States.** Loading, failed with Retry, empty, empty for this filter, and signed out with a sign-in button. The empty state explains how to highlight, `H` included.
9. **`slashdocs local`** keeps the panel as it is today, with no tabs.

## Traps

- The bar's count is the number of open threads. Highlights must not change it.
- Do not add a second highlights query. Use the one in `DocWorkspace`.
- The frame reports positions after it paints. The list must not jump around or show "Not found" while the document loads.
- `Esc C` opens the panel. It must still work, and must open the Comments tab.
- Say "Highlight" only for this feature in the UI text.

## Acceptance criteria

Each needs a component test.

1. The tabs switch by pointer and keyboard, and Comments behaves as before.
2. Rows are in document order, with the right color label, quote and time.
3. Each filter shows the right rows and counts.
4. A click jumps to the right highlight, also inside a closed `<details>`.
5. Delete and Undo work from the list, and the document updates at once. The focus stays in the list.
6. A highlight whose text is gone is listed, marked, and can be deleted.
7. Every state in item 8 shows.
8. The panel works as a bottom sheet on a narrow screen.
9. `slashdocs local` has no tabs.

## Checks

```bash
cd frontend && npm test && npm run lint && npm run format:check && npm run build
```
