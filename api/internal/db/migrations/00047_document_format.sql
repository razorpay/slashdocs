-- +goose Up
-- The language of the source of a document: html, or another format, such
-- as markdown, which the server shows as an HTML page.
ALTER TABLE documents ADD COLUMN format TEXT NOT NULL DEFAULT 'html';

-- +goose Down
ALTER TABLE documents DROP COLUMN format;
