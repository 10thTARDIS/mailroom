-- SPDX-License-Identifier: AGPL-3.0-only
--
-- THE USER'S LANGUAGE (#298). The words the server itself says (the sign-in,
-- error and app-approval pages, the emails Mailroom sends) follow this setting,
-- and the web app reads it as "the user's setting" when it picks its own
-- language, so one choice holds on every device and app. NULL means "follow the
-- browser": no choice made, the default. A tag is a canonical BCP 47 language
-- tag ("de", "pt-BR"), or the development pseudo-locale "pseudo".
--
-- The API validates the tag fully (internal/servertext CanonicalTag) and stores
-- the canonical form. This CHECK is the backstop for the shape only: language,
-- optional script and region, further subtags, optional extension, at most 35
-- characters.
--
-- EXPAND-ONLY (ADR-008): one nullable column, no rewrite.

-- +goose Up
ALTER TABLE app.desk_preferences
  ADD COLUMN language text
  CHECK (language IS NULL OR language = 'pseudo' OR (
    length(language) <= 35
    AND language ~ '^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?(-([a-z0-9]{5,8}|[0-9][a-z0-9]{3}))*(-[a-wyz0-9](-[a-z0-9]{2,8})+)*$'
  ));

-- +goose Down
ALTER TABLE app.desk_preferences DROP COLUMN IF EXISTS language;
