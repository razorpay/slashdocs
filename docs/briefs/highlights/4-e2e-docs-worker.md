# Step 4, worker: browser tests and docs

Read [README.md](README.md) first. Step 3 must have passed review.

## Outcome

Browser tests prove the whole feature against a real server, and the docs tell readers what it does and what "private" means.

This step needs Docker for the test stack. If it cannot run, write the tests, report them as **not run**, and say so plainly.

## Read these

- `frontend/e2e/comments.spec.ts`, `anchoring.spec.ts`, `coedit-comments.spec.ts` and `public-view.spec.ts`
- `frontend/e2e/fixtures.ts`: `renderedDocument`, `reviewerOn`, `signedOutPage`, `startEditing`, `latestSource`
- The "Running Tests" part of `CONTRIBUTING.md`
- The step 2 worker's list of cases that need a real browser

## Browser tests

Add `frontend/e2e/highlights.spec.ts`:

1. Highlight with a dot and with `H`, reload, and sign in from a new browser context. The highlights are there, in the right colors.
2. A second reader on the same document sees nothing: not in the page, not in the panel, and not in any response or event that their browser receives. Check it in both directions, with the owner as one of the readers.
3. A viewer can highlight. A signed-out reader on a public document is sent to sign in and returns.
4. Overlaps trim, split and remove, and stay so after a reload.
5. Recolor, delete and Undo, from the menu and from the list.
6. Comment on a highlighted passage. A click then opens the comment, and both marks look as decided.
7. Another person edits before and inside a highlight. It stays on its text. When its text is deleted, the list says "Not found in this version".
8. Edit highlighted text and save. `latestSource` has no trace of the highlight.
9. Jump from the list, also into a closed `<details>`.
10. `Esc` then `H` still goes home, and `H` types in Edit mode.
11. The print snapshot has no highlight and no comment icon.
12. The comment icon does not move the text around it.

Add each remaining case from step 2's list. Wait on conditions, never on fixed times.

## Docs

- **`README.md`:** one line in the feature list, near the one for comments.
- **A new `docs/highlights.md`:** how to highlight, what the colors mean, overlaps, edits, and what happens when access is lost. Link it from the README.
- **The privacy limit, in plain words, in that file:** other people cannot see your highlights in slashdocs, but a document can contain scripts, and a script written by its author could detect them.
- **`docs/self-hosting.md`:** only if operators need to know something, such as the new table.
- **`GLOSSARY.md` and ADR 0001:** correct them only where the built feature differs, and report it.

Do not claim support for the CLI, MCP or `slashdocs local`.

## If a test finds a bug

Fix it here when it is small and local, in its own `fix: …` commit with a test. Otherwise stop and report it, so it goes back to the step that owns it.

## Acceptance criteria

1. All twelve browser cases exist and pass three times in a row.
2. The earlier browser tests still pass. List any that also fail on `master`.
3. The docs match what the feature does, and state the privacy limit.
4. `make ci` passes, with the database tests run and not skipped.

## Checks

```bash
make ci
make e2e-browser
cd frontend && npx playwright test e2e/highlights.spec.ts --repeat-each=3
```

`make e2e-browser` reuses a healthy stack that already listens on ports 8080 and 5556. Make sure that it runs **this branch's** build.
