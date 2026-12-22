-- name: MarkCommentThreadRead :execrows
-- Only a root comment of the named document takes a read mark, so a reply id
-- or a thread of another document marks nothing. Read state is tracked
-- separately for a person in the web UI vs an agent acting on their behalf.
INSERT INTO comment_reads(thread_id, principal_type, principal_id, reader_is_agent)
SELECT c.id, @principal_type, @principal_id, @reader_is_agent::bool
FROM comments c
WHERE c.id = @thread_id AND c.document_id = @document_id AND c.parent_comment_id IS NULL
ON CONFLICT (thread_id, principal_type, principal_id, reader_is_agent) DO UPDATE SET read_at = now();

-- name: ListUnreadCommentThreads :many
-- The threads of a document that have a message by another actor (including
-- the reader's own agent when reading in the web UI, or the human when reading
-- as an agent), newer than the reader's read time.
SELECT DISTINCT c.root_comment_id
FROM comments c
LEFT JOIN comment_reads r
  ON r.thread_id = c.root_comment_id
  AND r.principal_type = @principal_type
  AND r.principal_id = @principal_id
  AND r.reader_is_agent = @reader_is_agent::bool
WHERE c.document_id = @document_id
  AND NOT (
    c.author_type = @principal_type
    AND c.author_id = @principal_id
    AND (c.author_via <> '' OR c.author_type = 'service_account') = @reader_is_agent::bool
  )
  AND (r.read_at IS NULL OR c.created_at > r.read_at);
