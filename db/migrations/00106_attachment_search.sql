-- SPDX-License-Identifier: AGPL-3.0-only
--
-- SEARCH INSIDE OFFICE AND OPENDOCUMENT ATTACHMENTS (ADR-058 §9, #21).
-- EXPAND-ONLY (ADR-008): new columns with defaults that need no rewrite, one new
-- table, nothing backfilled here. The backfill is a throttled job.
--
-- 1. app.attachments gains the per-attachment extraction RECORD. It says what
--    became of each attachment, so a refusal is remembered (and counted) instead
--    of retried forever, and so a report can say "extracted / refused by reason /
--    pending / failed" without reading a single document.
--      text_state    NULL = not yet visited (pending); 'extracted'; 'refused';
--                    'failed' (a transient fault that exhausted its attempts).
--                    Deliberately not a CHECK constraint, like scan_status: the
--                    vocabulary belongs to the application.
--      text_reason   the refusal code (officetext's, or the gate's) or the
--                    failure class. Never document content.
--      text_attempts transient failures so far.
--      text_at       when the state was last written.
--    extracted_text_hash (00001, never written until now) is the SHA-256 of the
--    extracted text, written in the same transaction as the Email change row that
--    makes the indexer re-read the message.
--
-- 2. app.attachment_text holds the extracted text, SEALED (XChaCha20-Poly1305
--    under the user's mail key, the user and attachment id as associated data).
--    It lives here, and not in the search index alone, because the index replaces
--    a message's whole document each time anything about the message changes
--    (a read flag is enough): the text must be there to put back. It is a
--    database row rather than a blob-store file so that it goes with its
--    attachment (ON DELETE CASCADE from app.attachments and app.messages) and
--    cannot be orphaned or left behind by a purge. Turning the setting off
--    deletes these rows.
--
-- 3. app.desk_preferences.attachment_search_enabled: the per-user switch, default
--    ON (operator decision, ADR-058 §9).

-- +goose Up

ALTER TABLE app.attachments
  ADD COLUMN text_state    text,
  ADD COLUMN text_reason   text,
  ADD COLUMN text_attempts smallint NOT NULL DEFAULT 0,
  ADD COLUMN text_at       timestamptz;

-- The extraction queue: only parts that could be an Office or OpenDocument file
-- AND have not been visited. Small by construction (it empties as the backfill
-- runs), so "what is left to do" costs the work left and not the mailbox. The
-- predicate is repeated verbatim by store.textCandidateSQL; the planner matches
-- them structurally, so change both or neither.
CREATE INDEX attachments_user_text_pending ON app.attachments (user_id, message_id)
  WHERE text_state IS NULL
    AND (filename ~* '\.(docx|xlsx|pptx|odt|ods|odp|docm|dotm|xlsm|xltm|xlam|pptm|potm|ppsm|ppam|sldm|doc|dot|xls|xlt|xla|ppt|pps|pot|xlsb)$'
         OR content_type ~* 'opendocument|openxmlformats|macroenabled|msword|ms-excel|ms-powerpoint');

CREATE TABLE app.attachment_text (
  attachment_id app.ulid PRIMARY KEY REFERENCES app.attachments(id) ON DELETE CASCADE,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id    app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  sealed        bytea NOT NULL,
  chars         integer NOT NULL CHECK (chars >= 0),
  -- UTF-8 size of the text: what the index's per-attachment cap clips (the report counts it).
  bytes         integer NOT NULL DEFAULT 0 CHECK (bytes >= 0),
  created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX attachment_text_user_message ON app.attachment_text (user_id, message_id);
ALTER TABLE app.attachment_text ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.attachment_text FORCE ROW LEVEL SECURITY;
CREATE POLICY attachment_text_isolation ON app.attachment_text
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON app.attachment_text TO mailroom_app;

ALTER TABLE app.desk_preferences ADD COLUMN attachment_search_enabled boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE app.desk_preferences DROP COLUMN IF EXISTS attachment_search_enabled;
DROP TABLE IF EXISTS app.attachment_text;
ALTER TABLE app.attachments
  DROP COLUMN IF EXISTS text_at,
  DROP COLUMN IF EXISTS text_attempts,
  DROP COLUMN IF EXISTS text_reason,
  DROP COLUMN IF EXISTS text_state;
