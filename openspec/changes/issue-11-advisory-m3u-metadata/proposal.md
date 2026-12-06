# Normalize advisory M3U source metadata

Ticket: plugin-livetv #11. Stacked on the provider-neutral contract in draft PR #13.

## Why

Owner-supplied M3U playlists commonly carry country, language, catch-up and
protected-playback hints, but the parser currently discards all of them. The
plugin SDK and Core do not yet have the authoritative provenance and rights
contract required by #11, so emitting these hints as rights metadata would be
unsafe.

## What changes

- Parse only bounded ISO country and BCP-47 language hints into a normalized
  advisory value retained with the private tune-time lineup.
- Recognize a closed set of catch-up modes and a short bounded replay-window
  hint without retaining a replay URL template.
- Recognize only a DRM system capability from `#KODIPROP`, while discarding
  license keys, license URLs and every unknown property.
- Keep this metadata internal until the SDK/Core/client contract from #11 is
  implemented and independently reviewed.

## Non-goals

- Treating playlist text as authoritative provenance, rights or geo policy.
- Emitting new `sdk.LiveSource` fields before the SDK/Core dependency lands.
- Resolving catch-up origins, handling DRM licenses, or bundling providers,
  catalogues, stream URLs, credentials or entitlement material.

