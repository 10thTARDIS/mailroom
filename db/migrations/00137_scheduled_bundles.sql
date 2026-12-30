-- SPDX-License-Identifier: AGPL-3.0-only
--
-- SCHEDULED BUNDLES (#336, ADR-083): a bundle's mail can wait until a set local time on
-- chosen days.
--
-- app.areas.deliver_minute, deliver_days, deliver_timezone: when, in the form quiet hours
-- have (desk_preferences). NULL deliver_minute: no schedule.
-- app.areas.delivered_through: what came in after this still waits. It is set exactly when
-- there is a schedule. Delivering moves it forward, so no message row is written.
-- app.messages.held_on_arrival: a bundle with a schedule took the message in when it arrived.
-- Mail that somebody files there by hand never waits.
--
-- EXPAND-ONLY (ADR-008): nullable columns and constant defaults, no domain types.

-- +goose Up
ALTER TABLE app.areas
  ADD COLUMN deliver_minute    smallint,
  ADD COLUMN deliver_days      smallint NOT NULL DEFAULT 127,
  ADD COLUMN deliver_timezone  text NOT NULL DEFAULT 'UTC',
  ADD COLUMN delivered_through timestamptz,
  ADD CONSTRAINT areas_delivery CHECK (
    (deliver_minute IS NULL) = (delivered_through IS NULL)
    AND (deliver_minute IS NULL OR (deliver_minute BETWEEN 0 AND 1439 AND presentation = 'bundle'))
    AND deliver_days BETWEEN 1 AND 127);
ALTER TABLE app.messages
  ADD COLUMN held_on_arrival boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE app.messages DROP COLUMN held_on_arrival;
ALTER TABLE app.areas
  DROP CONSTRAINT areas_delivery,
  DROP COLUMN delivered_through,
  DROP COLUMN deliver_timezone,
  DROP COLUMN deliver_days,
  DROP COLUMN deliver_minute;
