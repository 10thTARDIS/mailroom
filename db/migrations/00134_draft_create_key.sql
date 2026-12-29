-- SPDX-License-Identifier: AGPL-3.0-only
--
-- A DRAFT THAT IS MADE ONCE (#306). A program that keeps mail while it is offline makes
-- the draft, then writes down its id. When it ends between the two, it makes the draft
-- again the next time it starts. A phone ends programs often. The program now sends a
-- key with the draft, as it does with a send (submissions.idempotency_key, 00025), and a
-- repeat gets the draft that is there.
--
-- Not a Message-ID made from the key: two versions of a draft must never share one
-- (compose.DraftRequest.KeepMessageID), and everyone who receives a message knows its
-- Message-ID.
--
-- The key goes with the row: when the draft is deleted, so is the key.
--
-- EXPAND-ONLY (ADR-008): one column without a default, and a partial index over it.

-- +goose Up
ALTER TABLE app.messages
  ADD COLUMN create_key text
    CONSTRAINT messages_create_key_bounded CHECK (length(create_key) BETWEEN 8 AND 200);

CREATE UNIQUE INDEX messages_user_create_key
  ON app.messages (user_id, create_key)
  WHERE create_key IS NOT NULL;

-- +goose Down
DROP INDEX app.messages_user_create_key;
ALTER TABLE app.messages DROP COLUMN create_key;
