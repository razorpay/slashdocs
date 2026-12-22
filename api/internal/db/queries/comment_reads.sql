-- name: MarkCommentThreadRead :execrows
-- Only a root comment of the named document takes a read mark, so a reply id
-- or a thread of another document marks nothing.
INSERT INTO comment_reads(thread_id, principal_type, principal_id)
SELECT c.id, @principal_type, @principal_id
FROM comments c
WHERE c.id = @thread_id AND c.document_id = @document_id AND c.parent_comment_id IS NULL
ON CONFLICT (thread_id, principal_type, principal_id) DO UPDATE SET read_at = now();

-- name: MarkCommentThreadAgentRead :execrows
-- Tracks agent read marks separately from human web-UI reads without altering
-- comment_reads's primary key.
INSERT INTO comment_agent_reads(thread_id, principal_type, principal_id)
SELECT c.id, @principal_type, @principal_id
FROM comments c
WHERE c.id = @thread_id AND c.document_id = @document_id AND c.parent_comment_id IS NULL
ON CONFLICT (thread_id, principal_type, principal_id) DO UPDATE SET read_at = now();

-- name: ListUnreadCommentThreads :many
-- The threads of a document that have a message by another actor (including
-- the reader's own agent when reading in the web UI, or the human when reading
-- as an agent), newer than the reader's read time.
SELECT DISTINCT c.root_comment_id
FROM comments c
LEFT JOIN comment_reads hr
  ON NOT @reader_is_agent::bool
  AND hr.thread_id = c.root_comment_id
  AND hr.principal_type = @principal_type
  AND hr.principal_id = @principal_id
LEFT JOIN comment_agent_reads ar
  ON @reader_is_agent::bool
  AND ar.thread_id = c.root_comment_id
  AND ar.principal_type = @principal_type
  AND ar.principal_id = @principal_id
WHERE c.document_id = @document_id
  AND NOT (
    c.author_type = @principal_type
    AND c.author_id = @principal_id
    AND (c.author_via <> '' OR c.author_type = 'service_account') = @reader_is_agent::bool -- nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type/table, not a Google credential.
  )
  AND (COALESCE(ar.read_at, hr.read_at) IS NULL OR c.created_at > COALESCE(ar.read_at, hr.read_at));
