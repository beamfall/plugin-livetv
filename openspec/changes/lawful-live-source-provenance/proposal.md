# Define lawful provider-neutral live source provenance

Ticket: plugin-livetv #11. Related follow-ups: #9, #10 and #12.
Core integration and directory: core #239 and #240. Owner web flow: web #59. Free-tier boundary:
cloud #70.

## Why

The plugin can ingest an owner-supplied M3U playlist and XMLTV guide, but the live-source contract
cannot carry provider provenance, country/language, availability rights, geo restrictions, replay
windows, or protected-playback capability. Adding named services directly would entangle connector
code with catalog redistribution and could imply rights Beamfall does not have.

## What changes

- Define the metadata and enforcement boundary required before official-broadcaster, FAST,
  catch-up, tuner, or account connectors can expose sources consistently.
- Separate connector implementations that may be bundled from stream catalogues, credentials,
  entitlements, and rights decisions that must be user-connected or explicitly licensed.
- Require stable provider-scoped identity and explicit owner aliasing instead of display-name-only
  deduplication.
- Correct current documentation: M3U/XMLTV is implemented; Xtream and LAN tuner adapters are
  tracked work, not current capabilities.

## Dependencies

The SDK, Core storage/API, and client surfaces need the closed fields and enforcement behavior
before this plugin can emit them. This change is therefore design-only and must not be archived as
implemented until those consumer contracts land.

## Non-goals

- Bundling third-party channel lists, restream catalogues, credentials, or entitlement tokens.
- Circumventing DRM, geo controls, authentication, or broadcaster terms.
- Treating an Internet-visible URL or free-to-view stream as permission to redistribute it.
