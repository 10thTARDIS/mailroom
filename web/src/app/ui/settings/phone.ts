// SPDX-License-Identifier: AGPL-3.0-only

// WHEN SETTINGS DRAWS ITS LIST OF SECTIONS AS A SCREEN OF ITS OWN (v1.105 beta 4).
//
// Settings sits in the content area beside the app's sidebar, so what it has to
// work with is the window MINUS the sidebar. Below this width there is no room for
// a section list and a section side by side, so the list is the first screen and a
// section opens on its own with a back control; above it both are on screen and
// nothing is a screen of its own. It is a decision here and not only a stylesheet
// because the two are different component trees (ui/settings/SettingsLayout.tsx)
// and because Escape means something different in each (core/routes.ts
// escapeTarget). 899 px rather than the shell's 759: between the two the sidebar is
// back but the content area beside it is still only 500 to 650 px wide.
//
// Written again in app/settings.css, which cannot read it.
export const SETTINGS_PHONE_QUERY = "(max-width: 899px)";
