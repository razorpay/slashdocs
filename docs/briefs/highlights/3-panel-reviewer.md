# Step 3, reviewer: the Highlights tab

Read [README.md](README.md), then [the worker's brief](3-panel-worker.md).

## Look for these first

- **False "Not found".** Open a document with a slow load, one that renders its text with a script, and an earlier version. A highlight that is on screen must never be marked as not found, not even briefly.
- **Wrong target.** With the same phrase highlighted twice in different colors, each row must go to its own passage.
- **Changed comments.** Compare the Comments tab with `master`: filters, "for you", drafts, unread dots, counts, "Comment on a spot", and the notification toggle.

## Behavior to try

- Order: make highlights from the bottom of the document up, then insert text above them. The list must follow the document.
- Filter by a color, then recolor or delete the last row in it. The empty state must fit the filter.
- Delete the first, middle, last and only row with the keyboard. Follow the focus each time.
- Delete, close the panel, then press Undo. Delete two quickly, then undo both.
- Jump to a highlight in a closed `<details>`, in a hidden tab, and near the end of a long document.
- Change document while the Highlights tab and a filter are active.
- Signed out: no request to `/highlights`, and a working way to sign in.
- A failed request: Retry must work, and the Comments tab must not be affected.
- 1,000 highlights: opening, filtering and scrolling must stay smooth.

## Accessibility

- Tabs have the roles `tablist`, `tab` and `tabpanel`, the selected state, and arrow keys.
- Color is never the only signal: the label is text, also for a screen reader.
- The delete button's name says which highlight it deletes.
- `Esc` closes the panel, and the focus returns to where it was.

## Code

- One highlights query, one delete hook, and no copied comment component.
- No UI text that calls a Comment Mark a highlight.

## Commands

```bash
git diff BASE..HEAD
cd frontend && npm test && npm run lint && npm run format:check && npm run build
```

Confirm each of the nine acceptance criteria by name.
