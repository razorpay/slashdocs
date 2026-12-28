-- +goose Up
-- A reader's private highlights of a document. Only the reader who made a
-- highlight ever sees it, so every query that serves a request filters by
-- the owner. A text highlight follows its text as a text comment does:
-- anchor_seq is the seq of the document that its anchor is on.
CREATE TABLE highlights (
  id TEXT PRIMARY KEY,
  document_id TEXT NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  created_on_version_id TEXT NOT NULL REFERENCES versions(id),
  principal_type TEXT NOT NULL CHECK (principal_type IN ('user', 'service_account')),
  principal_id TEXT NOT NULL CHECK (principal_id <> ''),
  color TEXT NOT NULL CHECK (color IN ('green', 'amber', 'red')),
  anchor_json JSONB NOT NULL,
  anchor_seq BIGINT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

COMMENT ON TABLE highlights IS
  'One row per private highlight. The owner is (principal_type, principal_id). No query may return a highlight to anyone else.';

-- Led by document_id, so it serves the list of one reader's highlights, the
-- count for the limit, and the follow of the anchors that are behind, which
-- reads by document alone.
CREATE INDEX idx_highlights_document_principal ON highlights (document_id, principal_type, principal_id);

-- DiscardOpenVersion moves the highlights made on the version it deletes.
CREATE INDEX idx_highlights_version ON highlights (created_on_version_id);

-- +goose Down
DROP TABLE highlights;
