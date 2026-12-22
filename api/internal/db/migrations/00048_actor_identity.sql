-- +goose Up
-- Separate human actions (web UI, empty via) from agent actions (MCP, CLI,
-- or service accounts) across comments, reactions, versions, operations, and
-- live document events. Existing rows default to '' (and service_account rows
-- are already recognized as agents by their principal type).

ALTER TABLE comments
  ADD COLUMN author_via TEXT NOT NULL DEFAULT ''
    CHECK (author_via IN ('', 'cli', 'mcp', 'service_account')),
  ADD COLUMN author_agent_name TEXT NOT NULL DEFAULT '';

ALTER TABLE comment_reactions
  ADD COLUMN actor_via TEXT NOT NULL DEFAULT ''
    CHECK (actor_via IN ('', 'cli', 'mcp', 'service_account')),
  ADD COLUMN actor_is_agent BOOLEAN NOT NULL DEFAULT false;

-- Backfill existing service_account reactions so the new primary key keeps
-- agent and human reactions cleanly separated.
UPDATE comment_reactions
SET actor_via = 'service_account', actor_is_agent = true
WHERE principal_type = 'service_account';

ALTER TABLE comment_reactions
  DROP CONSTRAINT comment_reactions_pkey,
  ADD PRIMARY KEY (comment_id, principal_type, principal_id, actor_is_agent, emoji);

ALTER TABLE comment_reads
  ADD COLUMN reader_is_agent BOOLEAN NOT NULL DEFAULT false;

UPDATE comment_reads
SET reader_is_agent = true
WHERE principal_type = 'service_account';

ALTER TABLE comment_reads
  DROP CONSTRAINT comment_reads_pkey,
  ADD PRIMARY KEY (thread_id, principal_type, principal_id, reader_is_agent);

ALTER TABLE versions
  ADD COLUMN created_by_via TEXT NOT NULL DEFAULT ''
    CHECK (created_by_via IN ('', 'cli', 'mcp', 'service_account')),
  ADD COLUMN created_by_agent_name TEXT NOT NULL DEFAULT '';

ALTER TABLE version_authors
  ADD COLUMN author_via TEXT NOT NULL DEFAULT ''
    CHECK (author_via IN ('', 'cli', 'mcp', 'service_account')),
  ADD COLUMN author_is_agent BOOLEAN NOT NULL DEFAULT false;

UPDATE version_authors
SET author_via = 'service_account', author_is_agent = true
WHERE author_type = 'service_account';

ALTER TABLE version_authors
  DROP CONSTRAINT version_authors_pkey,
  ADD PRIMARY KEY (version_id, author_type, author_id, author_is_agent);

ALTER TABLE document_ops
  ADD COLUMN author_via TEXT NOT NULL DEFAULT ''
    CHECK (author_via IN ('', 'cli', 'mcp', 'service_account'));

ALTER TABLE document_kv_events
  ADD COLUMN updated_by_via TEXT NOT NULL DEFAULT ''
    CHECK (updated_by_via IN ('', 'cli', 'mcp', 'service_account')),
  ADD COLUMN updated_by_agent_name TEXT NOT NULL DEFAULT '';

ALTER TABLE approval_requests
  ADD COLUMN requested_by_via TEXT NOT NULL DEFAULT ''
    CHECK (requested_by_via IN ('', 'cli', 'mcp', 'service_account')),
  ADD COLUMN requested_by_agent_name TEXT NOT NULL DEFAULT '';

UPDATE approval_requests
SET requested_by_via = 'service_account'
WHERE requested_by_type = 'service_account';

ALTER TABLE approvals
  ADD COLUMN approver_via TEXT NOT NULL DEFAULT ''
    CHECK (approver_via IN ('', 'cli', 'mcp', 'service_account')),
  ADD COLUMN approver_agent_name TEXT NOT NULL DEFAULT '';

UPDATE approvals
SET approver_via = 'service_account'
WHERE approver_type = 'service_account';

-- +goose Down
ALTER TABLE approvals
  DROP COLUMN approver_agent_name,
  DROP COLUMN approver_via;

ALTER TABLE approval_requests
  DROP COLUMN requested_by_agent_name,
  DROP COLUMN requested_by_via;

ALTER TABLE document_kv_events
  DROP COLUMN updated_by_agent_name,
  DROP COLUMN updated_by_via;

ALTER TABLE document_ops
  DROP COLUMN author_via;

-- Deduplicate before restoring the narrower primary key.
DELETE FROM version_authors a
USING version_authors b
WHERE a.version_id = b.version_id
  AND a.author_type = b.author_type
  AND a.author_id = b.author_id
  AND a.author_is_agent AND NOT b.author_is_agent;

ALTER TABLE version_authors
  DROP CONSTRAINT version_authors_pkey,
  ADD PRIMARY KEY (version_id, author_type, author_id),
  DROP COLUMN author_is_agent,
  DROP COLUMN author_via;

ALTER TABLE versions
  DROP COLUMN created_by_agent_name,
  DROP COLUMN created_by_via;

DELETE FROM comment_reads a
USING comment_reads b
WHERE a.thread_id = b.thread_id
  AND a.principal_type = b.principal_type
  AND a.principal_id = b.principal_id
  AND a.reader_is_agent AND NOT b.reader_is_agent;

ALTER TABLE comment_reads
  DROP CONSTRAINT comment_reads_pkey,
  ADD PRIMARY KEY (thread_id, principal_type, principal_id),
  DROP COLUMN reader_is_agent;

DELETE FROM comment_reactions a
USING comment_reactions b
WHERE a.comment_id = b.comment_id
  AND a.principal_type = b.principal_type
  AND a.principal_id = b.principal_id
  AND a.emoji = b.emoji
  AND a.actor_is_agent AND NOT b.actor_is_agent;

ALTER TABLE comment_reactions
  DROP CONSTRAINT comment_reactions_pkey,
  ADD PRIMARY KEY (comment_id, principal_type, principal_id, emoji),
  DROP COLUMN actor_is_agent,
  DROP COLUMN actor_via;

ALTER TABLE comments
  DROP COLUMN author_agent_name,
  DROP COLUMN author_via;
