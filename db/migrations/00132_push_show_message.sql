-- SPDX-License-Identifier: AGPL-3.0-only
--
-- NOTIFICATIONS FOR EACH MESSAGE (#365, ADR-073): whether this device's new-mail
-- notifications name the sender and the subject. Off for every device that exists and
-- every new one: a locked screen shows them to whoever looks at it, so it is only ever
-- turned on by someone.
--
-- EXPAND-ONLY (ADR-008): one column with a constant default.

-- +goose Up
ALTER TABLE app.push_subscriptions
  ADD COLUMN show_message boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE app.push_subscriptions
  DROP COLUMN show_message;
