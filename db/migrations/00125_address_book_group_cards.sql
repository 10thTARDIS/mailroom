-- SPDX-License-Identifier: AGPL-3.0-only
--
-- GROUP CARDS (#340, ADR-066 section 9): a card that lists other cards is kept
-- like any other, so that a later sync knows it has it, and is not a person. It
-- gets a state of its own: 'ask' would put a question to the user about it.
--
-- EXPAND-ONLY (ADR-008): one more allowed value. The table is empty before 2.3.

-- +goose Up
ALTER TABLE app.address_book_cards DROP CONSTRAINT address_book_cards_state_check;
ALTER TABLE app.address_book_cards ADD CONSTRAINT address_book_cards_state_check
  CHECK (state IN ('linked', 'ask', 'unreadable', 'removed', 'group'));

-- +goose Down
-- The wider check stays: going back would refuse group cards already stored.
SELECT 1;
