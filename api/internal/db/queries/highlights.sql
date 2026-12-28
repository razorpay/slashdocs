-- name: InsertHighlight :one
INSERT INTO highlights(id, document_id, created_on_version_id, principal_type, principal_id, color, anchor_json, anchor_seq, created_at, updated_at)
VALUES (@id, @document_id, @created_on_version_id, @principal_type, @principal_id, @color, @anchor_json, @anchor_seq, @created_at, @created_at)
RETURNING id, document_id, created_on_version_id, color, anchor_json, anchor_seq, created_at, updated_at;

-- name: ListHighlights :many
-- The highlights of one reader in one document, in document order of
-- creation.
SELECT id, document_id, created_on_version_id, color, anchor_json, anchor_seq, created_at, updated_at
FROM highlights
WHERE document_id = @document_id AND principal_type = @principal_type AND principal_id = @principal_id
ORDER BY created_at, id;

-- name: GetHighlightForUpdate :one
-- Locks one highlight of the reader, for a trim.
SELECT id, document_id, created_on_version_id, color, anchor_json, anchor_seq, created_at, updated_at
FROM highlights
WHERE id = @id AND document_id = @document_id AND principal_type = @principal_type AND principal_id = @principal_id
FOR UPDATE;

-- name: LockHighlightOwner :exec
-- Serializes the creates of one reader in one document, so that two at one
-- time cannot both pass the limit.
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: CountHighlights :one
SELECT count(*)::bigint FROM highlights
WHERE document_id = @document_id AND principal_type = @principal_type AND principal_id = @principal_id;

-- name: UpdateHighlightColor :one
UPDATE highlights SET color = @color, updated_at = now()
WHERE id = @id AND document_id = @document_id AND principal_type = @principal_type AND principal_id = @principal_id
RETURNING id, document_id, created_on_version_id, color, anchor_json, anchor_seq, created_at, updated_at;

-- name: UpdateHighlightAnchor :execrows
UPDATE highlights SET anchor_json = @anchor_json, anchor_seq = @anchor_seq, updated_at = now()
WHERE id = @id AND document_id = @document_id AND principal_type = @principal_type AND principal_id = @principal_id;

-- name: DeleteHighlight :execrows
DELETE FROM highlights
WHERE id = @id AND document_id = @document_id AND principal_type = @principal_type AND principal_id = @principal_id;

-- name: ListHighlightAnchorsBehind :many
-- The highlights of all readers in a document whose anchors are on a seq
-- before the live document. Only the follow of the anchors uses it: it
-- returns no color, and no owner.
SELECT h.id, h.anchor_json, h.anchor_seq
FROM highlights h JOIN documents d ON d.id = h.document_id
WHERE h.document_id = @document_id AND h.anchor_seq < d.seq;

-- name: MoveHighlightAnchors :exec
-- Moves the anchors of highlights to seq, each one only while it is still on
-- its seq in was. It leaves updated_at as it is: a follow is not an edit.
UPDATE highlights h SET anchor_json = m.anchor_json, anchor_seq = @seq::bigint
FROM (SELECT unnest(@ids::text[]) AS id, unnest(@was::bigint[]) AS was, unnest(@anchors::jsonb[]) AS anchor_json) m
WHERE h.id = m.id AND h.anchor_seq = m.was;
