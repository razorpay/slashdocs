# Step 1, worker: storage and API

Read [README.md](README.md) first. It holds the API contract and the rules.

## Outcome

A signed-in reader can create, list, recolor and delete private highlights through the HTTP API. Overlaps apply atomically, and highlights follow live edits. No UI changes.

## Before you start

Create `feat/highlights` from `master`. Commit `GLOSSARY.md`, `docs/adr/` and `docs/briefs/` first, as `docs: …`, if they are not committed yet.

## Read these

- `api/internal/server/handlers_comments.go`: `createComment`, `listComments`, `anchorSeq`, `validCommentAnchor`
- `api/internal/server/comment_follow.go`: how anchors follow live edits
- `api/internal/server/comment_placement.go`: `placementOf`
- `api/internal/server/server.go`: the `reader` and `authed` route groups, and `activityRateLimit`
- `api/internal/repo/repo.go` and `api/internal/repo/postgres/postgres.go`: `CreateComment`, `AnchorsBehind`, `MoveAnchors`
- `api/internal/db/migrations/00042_comment_reads.sql`: a table with one owner per row

## Build

1. **Migration** `00048_highlights.sql`, or the next free number, with a working Down.
   - Columns: `id`, `document_id`, `created_on_version_id`, `principal_type`, `principal_id`, `color`, `anchor_json`, `anchor_seq`, `created_at`, `updated_at`.
   - `document_id` references `documents` with `ON DELETE CASCADE`. Follow what `comments` does for the version reference.
   - A CHECK on `color`, and the same principal CHECKs as `comment_reads`.
   - An index led by `document_id`, then the principal. Check that it also serves the query for anchors that are behind.
2. **Queries** in `api/internal/db/queries/highlights.sql`. Generate with the version that made the current files: `go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 generate`.
3. **Repository.** Each method that serves a request takes the owner, and its SQL filters by it. No method may return highlights by document alone, except the internal one that follows anchors.
4. **Create, in one transaction:** apply the trims, check the limit, then insert. If any part fails, nothing changes. Two creates at the same time must not pass the limit or leave a half-applied trim.
5. **Handlers** in a new `handlers_highlights.go`, with Swagger comments. Reject a point anchor, an empty or too long quote, an unknown color, and anything over the limits, with 400. Give the write routes their own `activityRateLimit` budget.
6. **Following edits.** Extend `followAnchors` so highlights move with the text too. Reuse `followText`, and share the version texts that it already loads.
   - Move the highlights of **all** readers, not only the caller's. The edit log is not kept forever, so an anchor that waits too long can no longer be moved.
   - Do **not** call `announceThreadOf`, or send any event, for a highlight.
   - Follow before a list, as `listComments` does, and after a create whose `seq` is behind.
7. **Placement.** Fill `current_placement` with the code that comments use.
8. Run `make swagger` and commit its output.

## Traps

- `reader` routes admit anonymous callers. Highlights belong in `authed`.
- `followNow` is written for comments: its return value drives events to every reader. Keep moved highlights out of that value.
- A 403 for another reader's highlight reveals that it exists. Answer 404.
- Logs and metrics must not hold quotes or colors.

## Acceptance criteria

Each needs an automated test, in `api/internal/server` or `api/internal/repo/postgres`.

1. Create, list, recolor and delete work, and the contract's shapes and status codes hold.
2. With two readers on one document, neither can list, recolor, delete or trim the other's highlights. This holds when one of them owns the document. Each attempt changes nothing.
3. A viewer can highlight. An anonymous caller gets 401 on all four routes, also on a public document. A caller with no access is refused as on other document routes.
4. A trim with zero, one and two anchors deletes, shrinks and splits. The pieces keep their color and `created_at`.
5. A create that fails leaves every older highlight as it was.
6. A highlight follows an edit before it and inside it. When its text is deleted, it keeps its quote and reports the same placement status as a comment does.
7. Creating, recoloring, deleting and following a highlight adds no document event.
8. Losing access hides the highlights, regaining it shows them, and deleting the document deletes the rows.
9. Every limit is enforced.
10. The migration goes up, down and up again.

## Checks

```bash
go test ./api/... ./cli/... ./internal/...
make lint
make swagger && git diff --exit-code -- api/internal/server/docs
```

Use `go test -v` on your new tests to prove that they ran and were not skipped.
