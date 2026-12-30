// SPDX-License-Identifier: AGPL-3.0-only

// mail: The DOM-free product rules the web app shares between screens: how hostile sender text is shown, what a signature state means, how search is parsed, what the desk shows.
// Entry point `@mailroom/client-core/mail` (ADR-060 section 2).

export * from "../hostileText";
export * from "../senderAuth";
export * from "../senderWarnings";
export * from "../remoteAllows";
export * from "../pgpSignature";
export * from "../encryption";
export * from "../smime";
export * from "../keyLifecycle";
export * from "../keyWarnings";
export * from "../keyImport";
export * from "../userKeys";
export * from "../contacts";
export * from "../contactDetails";
export * from "../draftLineage";
export * from "../recipients";
export * from "../chips";
export * from "../sendingAddress";
export * from "../draftAutosave";
export * from "../originalMarker";
export * from "../replying";
export * from "../flowed";
export * from "../markdown";
export * from "../snippets";
export * from "../messageSource";
export * from "../headerState";
export * from "../junk";
export * from "../refile";
export * from "../snooze";
export * from "../languageOf";
export * from "../needsCategory";
export * from "../categoryTabs";
export * from "../folderGroups";
export * from "../desk";
export * from "../bundles";
export * from "../ruleIdentity";
export * from "../ruleFromMessage";
export * from "../searchQuery";
export * from "../localSearch";
export * from "../searchForm";
export * from "../searchSuggest";
export * from "../prefsLedger";
export * from "../writebackBanner";
export * from "../labelNames";
export * from "../attachmentScan";
export * from "../bodyChoice";
export * from "../inlineImages";
export * from "../messageMarkers";
export * from "../messageParts";
export * from "../remoteImages";
export * from "../calendar";
