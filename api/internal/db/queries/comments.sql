-- name: InsertComment :one
INSERT INTO comments(id,document_id,created_on_version_id,author_type,author_id,author_email,author_name,author_via,author_agent_name,body,selected_text,anchor_json,status,root_comment_id,anchor_seq)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'open',$1,sqlc.narg(anchor_seq))
RETURNING created_at;

-- name: InsertCommentReply :one
INSERT INTO comments(id,document_id,created_on_version_id,author_type,author_id,author_email,author_name,author_via,author_agent_name,body,selected_text,anchor_json,status,parent_comment_id,root_comment_id)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'','{}'::jsonb,'open',$11,$12)
RETURNING created_at;

-- name: ListComments :many
SELECT id,document_id,created_on_version_id,author_type,author_id,author_email,author_name,author_via,author_agent_name,body,selected_text,anchor_json,status,parent_comment_id,root_comment_id,created_at,resolved_at,edited
FROM comments c WHERE c.document_id= @document_id AND (@status::text='' OR c.root_comment_id IN (SELECT thread.id FROM comments thread WHERE thread.status= @status)) AND (@version_id::text='' OR created_on_version_id= @version_id) AND (@thread_id::text='' OR c.root_comment_id= @thread_id) ORDER BY created_at, id;

-- name: InsertCommentMention :exec
INSERT INTO comment_mentions(comment_id, principal_type, principal_id, offset_utf16, length_utf16, label_text)
VALUES(
  @comment_id,
  @principal_type,
  @principal_id,
  CAST(@offset_utf16::bigint AS integer),
  CAST(@length_utf16::bigint AS integer),
  @label_text
);

-- name: DeleteCommentMentions :exec
DELETE FROM comment_mentions WHERE comment_id = $1;

-- name: ListCommentMentions :many
SELECT
  cm.comment_id,
  cm.principal_type,
  cm.principal_id,
  COALESCE(u.email, '') AS principal_email,
  COALESCE(u.name, sa.name, '') AS principal_name,
  COALESCE(u.picture_url, '') AS principal_picture_url,
  cm.offset_utf16,
  cm.length_utf16,
  cm.label_text
FROM comment_mentions cm
LEFT JOIN users u
  ON cm.principal_type = 'user' AND cm.principal_id = u.id
-- nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type/table, not a Google credential.
LEFT JOIN service_accounts sa -- nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type/table, not a Google credential.
  -- nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type, not a Google credential.
  ON cm.principal_type = 'service_account' AND cm.principal_id = sa.id -- nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type/table, not a Google credential.
WHERE cm.comment_id = ANY(@comment_ids::text[])
ORDER BY cm.comment_id, cm.offset_utf16, cm.principal_type, cm.principal_id;

-- name: GetMentionUser :one
SELECT id, email, name, picture_url
FROM users
WHERE id = $1
FOR KEY SHARE;

-- name: GetMentionServiceAccount :one
-- nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type/table, not a Google credential.
SELECT id, name
FROM service_accounts -- nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type/table, not a Google credential.
WHERE id = $1
FOR KEY SHARE;

-- name: UpdateCommentBody :exec
UPDATE comments SET body=$1, edited=true WHERE id=$2;

-- name: UpdateCommentStatus :exec
UPDATE comments SET status=$1, resolved_at=CASE WHEN $1='resolved' THEN now() ELSE NULL END WHERE id=$2;

-- name: ListAnchorsBehind :many
-- The text comments of a document whose anchors are on a seq before the
-- live document.
SELECT c.id, c.anchor_json, c.anchor_seq::bigint AS anchor_seq
FROM comments c JOIN documents d ON d.id = c.document_id
WHERE c.document_id = @document_id AND c.anchor_seq < d.seq;

-- name: MoveAnchors :exec
-- Moves the anchors of text comments to seq, each one only while it is still
-- on its seq in was.
UPDATE comments c SET anchor_json = m.anchor_json, selected_text = m.anchor_json->>'quote', anchor_seq = @seq::bigint
FROM (SELECT unnest(@ids::text[]) AS id, unnest(@was::bigint[]) AS was, unnest(@anchors::jsonb[]) AS anchor_json) m
WHERE c.id = m.id AND c.anchor_seq = m.was;

-- name: UpdateCommentAnchor :exec
UPDATE comments SET anchor_json=$1, selected_text=$2 WHERE id=$3;

-- name: DeleteComment :exec
DELETE FROM comments WHERE id=$1;

-- name: GetComment :one
SELECT id, document_id, created_on_version_id, author_type, author_id, author_email, author_name, author_via, author_agent_name, body, selected_text, anchor_json, status, parent_comment_id, root_comment_id, created_at, resolved_at, edited
FROM comments
WHERE id = $1;

-- name: GetCommentForReply :one
SELECT id, document_id, created_on_version_id, author_type, author_id, author_email, author_name, author_via, author_agent_name, body, selected_text, anchor_json, status, parent_comment_id, root_comment_id, created_at, resolved_at, edited
FROM comments
WHERE id = $1
FOR KEY SHARE;

-- name: GetCommentForUpdate :one
SELECT id, document_id, created_on_version_id, author_type, author_id, author_email, author_name, author_via, author_agent_name, body, selected_text, anchor_json, status, parent_comment_id, root_comment_id, created_at, resolved_at, edited
FROM comments
WHERE id = $1
FOR UPDATE;
