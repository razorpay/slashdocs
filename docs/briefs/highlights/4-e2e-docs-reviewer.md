# Step 4, reviewer: browser tests, docs and final sign-off

Read [README.md](README.md), then [the worker's brief](4-e2e-docs-worker.md). You review this step, and then the feature as a whole. You are the last check before a person sees it.

## The browser tests

- Run them yourself, on a stack built from this branch. If you cannot, the verdict is `BLOCKED`.
- Check that each test can fail. In a scratch copy, break at least these, and see the right test go red: the owner filter in the list query, the unwrapping of highlights on save, and the trims.
- The privacy test must inspect network responses and the event stream, not only the page.
- Look for fixed waits, skipped tests, and assertions that pass on an empty page.
- Run the new file three times. One flaky result is a finding.

## The docs

- Follow `docs/highlights.md` as a new user, step by step. Each statement must be true.
- The privacy limit must be easy to find and clear to a reader who does not write code.
- The words must match `GLOSSARY.md`, and nothing may promise out-of-scope features.

## The whole feature

Read `git diff master...HEAD` in full, and check what the single steps could not show:

- **Each settled decision** in the README, 1 to 12. Give the evidence for each one.
- **The contract** is still the same on the server and in the client.
- **Upgrade.** During a rolling deploy, the old frontend meets the new server, and the new frontend meets the old one. A 404 from `/highlights` must not break the document or its comments.
- **Privacy, end to end.** As a second reader and as the owner, search every response, event, log line and saved source for a known highlighted phrase plus its color or id.
- **Performance.** Open a document with 1,000 highlights and 200 comments. Compare load and typing with `master`.
- **Leftovers.** Debug code, unused exports, TODOs, and unrelated changes.
- **Findings from earlier reviews** are fixed, or listed as follow-ups.

## Commands

```bash
git diff master...HEAD
make ci
make e2e-browser
cd frontend && npx playwright test e2e/highlights.spec.ts --repeat-each=3
```

## Final report

Use the README's format, and add:

```
FEATURE VERDICT: READY | NOT READY
DECISIONS: 1 to 12, each met or not, with evidence
FOLLOW-UPS: worth doing later, not blocking
```

`READY` means ready for a person to review. Do not push, open a PR or merge.
