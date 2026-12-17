# Live agent cursors

[Friends.dev](https://friends.dev/how-it-works.html) pairs [file changes](https://unpkg.com/friends.dev@0.2.18/server/helper.mjs) with [explicit agent pointers](https://unpkg.com/friends.dev@0.2.18/server/mcp.mjs). SlashDocs already streams edits, cursors, chat and comment threads. Reuse that connection.

```mermaid
sequenceDiagram
    Agent->>SlashDocs: point_document or edit_document
    SlashDocs->>Reader: Relay actor, session, target and revision
    Reader->>Reader: Match the displayed revision and locate the target
```

- Editors call `POST /v1/documents/{id}/agent-cursor` with `looking` or `editing` and an element ID or unique visible text. Label the pointer with the optional coding tool and authenticated editor. Click its name tag to jump to an offscreen target. Clear on `done`, revision change or after 30 seconds.
- After an MCP edit, show the changed HTML block for five seconds if the live patch identifies exactly one. Skip ambiguous changes. Cursor failures never undo a save.
- Relay up to 60 updates per caller per minute per server. Use `SLASHDOCS_KV_EVENTS_MODE=notify` across replicas. Keep cursors out of history, comments and replay.
