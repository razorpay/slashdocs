-- +goose NO TRANSACTION
-- +goose Up
-- Separate human actions (web UI, empty via) from agent actions (MCP, CLI,
-- or service accounts) across comments, reactions, reads, versions,
-- operations, approvals, and live document events.
--
-- Runs without a single outer transaction so each table's metadata lock is
-- released immediately, CHECK constraints validate with SHARE UPDATE EXCLUSIVE
-- (NOT VALID + VALIDATE CONSTRAINT), unique indexes build CONCURRENTLY without
-- blocking writes, and comment_reads keeps its original 3-column primary key
-- for zero-downtime rolling deploys (agent read state lives in the additive
-- comment_agent_reads table).

ALTER TABLE comments
  ADD COLUMN IF NOT EXISTS author_via TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS author_agent_name TEXT NOT NULL DEFAULT '';

-- +goose StatementBegin
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'comments_author_via_check') THEN
    ALTER TABLE comments
      ADD CONSTRAINT comments_author_via_check
      CHECK (author_via IN ('', 'cli', 'mcp', 'service_account')) NOT VALID;
  END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE comments VALIDATE CONSTRAINT comments_author_via_check;

ALTER TABLE comment_reactions
  ADD COLUMN IF NOT EXISTS actor_via TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS actor_is_agent BOOLEAN NOT NULL DEFAULT false;

-- +goose StatementBegin
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'comment_reactions_actor_via_check') THEN
    ALTER TABLE comment_reactions
      ADD CONSTRAINT comment_reactions_actor_via_check
      CHECK (actor_via IN ('', 'cli', 'mcp', 'service_account')) NOT VALID;
  END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE comment_reactions VALIDATE CONSTRAINT comment_reactions_actor_via_check;

-- Backfill existing service_account reactions before building the new unique
-- index so agent and human reactions stay cleanly separated.
UPDATE comment_reactions
SET actor_via = 'service_account', actor_is_agent = true
WHERE principal_type = 'service_account' AND (actor_via <> 'service_account' OR NOT actor_is_agent); -- nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type/table, not a Google credential.

-- Clean up any invalid index left behind by an interrupted CONCURRENTLY build
-- so retries self-heal instead of failing PRIMARY KEY USING INDEX.
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (
    SELECT 1
    FROM pg_index i
    JOIN pg_class c ON c.oid = i.indexrelid
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = current_schema()
      AND c.relname = 'comment_reactions_actor_pkey_idx'
      AND NOT i.indisvalid
  ) THEN
    DROP INDEX comment_reactions_actor_pkey_idx;
  END IF;
END $$;
-- +goose StatementEnd

CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS comment_reactions_actor_pkey_idx
  ON comment_reactions (comment_id, principal_type, principal_id, actor_is_agent, emoji);

-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conrelid = 'comment_reactions'::regclass AND contype = 'p' AND array_length(conkey, 1) <> 5
  ) THEN
    ALTER TABLE comment_reactions
      DROP CONSTRAINT comment_reactions_pkey,
      ADD CONSTRAINT comment_reactions_pkey PRIMARY KEY USING INDEX comment_reactions_actor_pkey_idx;
  END IF;
END $$;
-- +goose StatementEnd

DROP INDEX CONCURRENTLY IF EXISTS comment_reactions_actor_pkey_idx;

-- Keep comment_reads unchanged so existing pods running
-- ON CONFLICT (thread_id, principal_type, principal_id) never fail during a
-- rolling deploy. Track agent read marks in an additive table instead.
CREATE TABLE IF NOT EXISTS comment_agent_reads (
  thread_id TEXT NOT NULL REFERENCES comments(id) ON DELETE CASCADE,
  principal_type TEXT NOT NULL CHECK (principal_type IN ('user', 'service_account')), -- nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type/table, not a Google credential.
  principal_id TEXT NOT NULL,
  read_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (thread_id, principal_type, principal_id)
);

INSERT INTO comment_agent_reads (thread_id, principal_type, principal_id, read_at)
SELECT thread_id, principal_type, principal_id, read_at
FROM comment_reads
WHERE principal_type = 'service_account' -- nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type/table, not a Google credential.
ON CONFLICT (thread_id, principal_type, principal_id) DO NOTHING;

ALTER TABLE versions
  ADD COLUMN IF NOT EXISTS created_by_via TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS created_by_agent_name TEXT NOT NULL DEFAULT '';

-- +goose StatementBegin
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'versions_created_by_via_check') THEN
    ALTER TABLE versions
      ADD CONSTRAINT versions_created_by_via_check
      CHECK (created_by_via IN ('', 'cli', 'mcp', 'service_account')) NOT VALID;
  END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE versions VALIDATE CONSTRAINT versions_created_by_via_check;

ALTER TABLE version_authors
  ADD COLUMN IF NOT EXISTS author_via TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS author_is_agent BOOLEAN NOT NULL DEFAULT false;

-- +goose StatementBegin
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'version_authors_author_via_check') THEN
    ALTER TABLE version_authors
      ADD CONSTRAINT version_authors_author_via_check
      CHECK (author_via IN ('', 'cli', 'mcp', 'service_account')) NOT VALID;
  END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE version_authors VALIDATE CONSTRAINT version_authors_author_via_check;

UPDATE version_authors
SET author_via = 'service_account', author_is_agent = true
WHERE author_type = 'service_account' AND (author_via <> 'service_account' OR NOT author_is_agent); -- nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type/table, not a Google credential.

-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (
    SELECT 1
    FROM pg_index i
    JOIN pg_class c ON c.oid = i.indexrelid
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = current_schema()
      AND c.relname = 'version_authors_actor_pkey_idx'
      AND NOT i.indisvalid
  ) THEN
    DROP INDEX version_authors_actor_pkey_idx;
  END IF;
END $$;
-- +goose StatementEnd

CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS version_authors_actor_pkey_idx
  ON version_authors (version_id, author_type, author_id, author_is_agent);

-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conrelid = 'version_authors'::regclass AND contype = 'p' AND array_length(conkey, 1) <> 4
  ) THEN
    ALTER TABLE version_authors
      DROP CONSTRAINT version_authors_pkey,
      ADD CONSTRAINT version_authors_pkey PRIMARY KEY USING INDEX version_authors_actor_pkey_idx;
  END IF;
END $$;
-- +goose StatementEnd

DROP INDEX CONCURRENTLY IF EXISTS version_authors_actor_pkey_idx;

ALTER TABLE document_ops
  ADD COLUMN IF NOT EXISTS author_via TEXT NOT NULL DEFAULT '';

-- +goose StatementBegin
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'document_ops_author_via_check') THEN
    ALTER TABLE document_ops
      ADD CONSTRAINT document_ops_author_via_check
      CHECK (author_via IN ('', 'cli', 'mcp', 'service_account')) NOT VALID;
  END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE document_ops VALIDATE CONSTRAINT document_ops_author_via_check;

ALTER TABLE document_kv_events
  ADD COLUMN IF NOT EXISTS updated_by_via TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS updated_by_agent_name TEXT NOT NULL DEFAULT '';

-- +goose StatementBegin
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'document_kv_events_updated_by_via_check') THEN
    ALTER TABLE document_kv_events
      ADD CONSTRAINT document_kv_events_updated_by_via_check
      CHECK (updated_by_via IN ('', 'cli', 'mcp', 'service_account')) NOT VALID;
  END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE document_kv_events VALIDATE CONSTRAINT document_kv_events_updated_by_via_check;

ALTER TABLE approval_requests
  ADD COLUMN IF NOT EXISTS requested_by_via TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS requested_by_agent_name TEXT NOT NULL DEFAULT '';

-- +goose StatementBegin
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'approval_requests_requested_by_via_check') THEN
    ALTER TABLE approval_requests
      ADD CONSTRAINT approval_requests_requested_by_via_check
      CHECK (requested_by_via IN ('', 'cli', 'mcp', 'service_account')) NOT VALID;
  END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE approval_requests VALIDATE CONSTRAINT approval_requests_requested_by_via_check;

UPDATE approval_requests
SET requested_by_via = 'service_account'
WHERE requested_by_type = 'service_account' AND requested_by_via <> 'service_account'; -- nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type/table, not a Google credential.

ALTER TABLE approvals
  ADD COLUMN IF NOT EXISTS approver_via TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS approver_agent_name TEXT NOT NULL DEFAULT '';

-- +goose StatementBegin
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'approvals_approver_via_check') THEN
    ALTER TABLE approvals
      ADD CONSTRAINT approvals_approver_via_check
      CHECK (approver_via IN ('', 'cli', 'mcp', 'service_account')) NOT VALID;
  END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE approvals VALIDATE CONSTRAINT approvals_approver_via_check;

UPDATE approvals
SET approver_via = 'service_account'
WHERE approver_type = 'service_account' AND approver_via <> 'service_account'; -- nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type/table, not a Google credential.

-- +goose Down
ALTER TABLE approvals
  DROP COLUMN IF EXISTS approver_agent_name,
  DROP COLUMN IF EXISTS approver_via;

ALTER TABLE approval_requests
  DROP COLUMN IF EXISTS requested_by_agent_name,
  DROP COLUMN IF EXISTS requested_by_via;

ALTER TABLE document_kv_events
  DROP COLUMN IF EXISTS updated_by_agent_name,
  DROP COLUMN IF EXISTS updated_by_via;

ALTER TABLE document_ops
  DROP COLUMN IF EXISTS author_via;

-- Deduplicate before restoring the narrower primary key.
DELETE FROM version_authors a
USING version_authors b
WHERE a.version_id = b.version_id
  AND a.author_type = b.author_type
  AND a.author_id = b.author_id
  AND a.author_is_agent AND NOT b.author_is_agent;

-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (
    SELECT 1
    FROM pg_index i
    JOIN pg_class c ON c.oid = i.indexrelid
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = current_schema()
      AND c.relname = 'version_authors_legacy_pkey_idx'
      AND NOT i.indisvalid
  ) THEN
    DROP INDEX version_authors_legacy_pkey_idx;
  END IF;
END $$;
-- +goose StatementEnd

CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS version_authors_legacy_pkey_idx
  ON version_authors (version_id, author_type, author_id);

-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conrelid = 'version_authors'::regclass AND contype = 'p' AND array_length(conkey, 1) <> 3
  ) THEN
    ALTER TABLE version_authors
      DROP CONSTRAINT version_authors_pkey,
      ADD CONSTRAINT version_authors_pkey PRIMARY KEY USING INDEX version_authors_legacy_pkey_idx;
  END IF;
END $$;
-- +goose StatementEnd

DROP INDEX CONCURRENTLY IF EXISTS version_authors_legacy_pkey_idx;

ALTER TABLE version_authors
  DROP COLUMN IF EXISTS author_is_agent,
  DROP COLUMN IF EXISTS author_via;

ALTER TABLE versions
  DROP COLUMN IF EXISTS created_by_agent_name,
  DROP COLUMN IF EXISTS created_by_via;

DROP TABLE IF EXISTS comment_agent_reads;

DELETE FROM comment_reactions a
USING comment_reactions b
WHERE a.comment_id = b.comment_id
  AND a.principal_type = b.principal_type
  AND a.principal_id = b.principal_id
  AND a.emoji = b.emoji
  AND a.actor_is_agent AND NOT b.actor_is_agent;

-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (
    SELECT 1
    FROM pg_index i
    JOIN pg_class c ON c.oid = i.indexrelid
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = current_schema()
      AND c.relname = 'comment_reactions_legacy_pkey_idx'
      AND NOT i.indisvalid
  ) THEN
    DROP INDEX comment_reactions_legacy_pkey_idx;
  END IF;
END $$;
-- +goose StatementEnd

CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS comment_reactions_legacy_pkey_idx
  ON comment_reactions (comment_id, principal_type, principal_id, emoji);

-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conrelid = 'comment_reactions'::regclass AND contype = 'p' AND array_length(conkey, 1) <> 4
  ) THEN
    ALTER TABLE comment_reactions
      DROP CONSTRAINT comment_reactions_pkey,
      ADD CONSTRAINT comment_reactions_pkey PRIMARY KEY USING INDEX comment_reactions_legacy_pkey_idx;
  END IF;
END $$;
-- +goose StatementEnd

DROP INDEX CONCURRENTLY IF EXISTS comment_reactions_legacy_pkey_idx;

ALTER TABLE comment_reactions
  DROP COLUMN IF EXISTS actor_is_agent,
  DROP COLUMN IF EXISTS actor_via;

ALTER TABLE comments
  DROP COLUMN IF EXISTS author_agent_name,
  DROP COLUMN IF EXISTS author_via;
