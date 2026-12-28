# Step 1, reviewer: storage and API

Read [README.md](README.md), then [the worker's brief](1-api-worker.md). Your job is to show that a highlight can leak or be lost. Pass the step only when you cannot.

## Check first: did the tests run?

Run the new tests with `go test -v -count=1`. Database tests are skipped without Docker or `SLASHDOCS_TEST_DATABASE_URL`, and the package still says `ok`. If they were skipped, the verdict is `BLOCKED`.

## Privacy

- Read every new SQL query. Each one that serves a request must filter by `document_id`, `principal_type` and `principal_id`. Matching only `principal_id` is a finding.
- Find every caller of the method that reads highlights for all readers. Only the anchor-following code may use it.
- Compare the answers for another reader's highlight id, an id from another document, and an id that does not exist. Status and body must match for PATCH and DELETE.
- Send another reader's id in `trims`. Their row must not change, and the answer must not show that the id exists.
- Search the diff for events, notifications, webhooks, logs and metrics. None may carry a highlight.
- Check whether any existing output now includes highlights: document reads, the inbox, search, MCP and exports.

## Correctness

- **Atomicity.** Make the insert fail after the trims, as with a bad version id. The old highlights must be unchanged.
- **Concurrency.** Send creates in parallel at the limit, and two creates that trim the same highlight. Look for a passed limit, a deadlock, and duplicate pieces.
- **Following.** Edit before, inside and across a highlight, including text with `<br>` and emoji. Compare the result with a comment on the same text: both must end in the same place.
- **Following for others.** Reader A's edit must move reader B's highlight, with no request from B.
- **Regression.** Comments must still follow and still announce their moves. Look at any change to `followAnchors` and `followNow` line by line.
- **Cost.** A document with many readers must not run one query or one HTML parse per highlight. Check the query plan's index.

## Contract

- Compare the JSON with the README field by field, along with the Swagger output and the status codes.
- Send a point anchor, an empty quote, an unknown color, an oversized quote, 101 trims, 3 anchors in one trim, a negative `seq`, and a future `seq`.
- Run the migration up, down and up.

## Commands

```bash
git diff BASE..HEAD
go test -count=1 ./api/... ./cli/... ./internal/...
make lint
make swagger && git diff --exit-code -- api/internal/server/docs
```

Confirm each of the ten acceptance criteria by name, with the test that proves it. A test that would still pass with the feature broken does not count: check at least the privacy and atomicity tests by breaking the code in a scratch copy.
