# Add bounded owner-authorized Xtream-compatible ingestion

Ticket: plugin-livetv #10. Contract dependency: plugin-livetv #13 at
`23be4e3cf8b04892ec85d7bb7621c5bb04cead96`. Core activation and secure
configuration remain core #239 and web #59.

## Why

Owners may already have lawful access to an Xtream-compatible account, but the
plugin currently has no account adapter. Treating compatibility as a provider
directory would create a catalogue-distribution and credential-abuse risk.
Unbounded JSON catalogues and credential-bearing URLs also need a stricter
boundary than ordinary display metadata.

## What changes

- Add an explicitly owner-authorized, public-HTTPS-only account configuration.
- Read bounded account, live-category and live-stream documents through the
  host's public SSRF-safe fetcher, rejecting every redirect and final-URL
  mismatch.
- Derive stable opaque source identities from a non-secret account namespace
  and upstream stream ID, independent of order and category changes.
- Revalidate account status and expiry at tune time, but fail stream resolution
  closed until the host owns a structured request whose credential-bearing path
  is redacted through connection, receipt and diagnostics.
- Map the account XMLTV document through existing bounded guide parsing.
- Retain closed private provenance/rights metadata without claiming catalogue
  redistribution rights or projecting fields absent from the current SDK.

## Dependencies and stacking

This change is stacked on the lawful-source contract (#13). The HDHomeRun #14
and TVHeadend #16 LAN capability drafts are parallel foundations, not bases for
this public-HTTPS slice. Private/LAN Xtream endpoints remain unsupported until
Core #239 can supply and preserve the same pinned capability through stream
open. Advisory M3U metadata draft #15 is also parallel and does not grant
rights to this account catalogue.

## Non-goals

- Bundling, discovering, recommending or testing any provider, catalogue,
  credential marketplace or unlicensed restream service.
- Supporting cleartext Internet endpoints, bypassing geo/auth/DRM controls,
  retaining catch-up templates, or inferring rights from API availability.
- Treating the compatibility API as an official or trusted authority.
- Adding SDK/Core provenance persistence before the owning contracts land.

## Failure modes

Invalid/expired accounts, redirects, non-HTTPS or non-public endpoints,
oversized/deep/malformed JSON or XMLTV, excessive items/strings, duplicate
stream IDs, unknown locators and cancellation fail closed with redacted errors.
Unsupported LAN endpoints and protection/replay flows produce no origin.

## Acceptance evidence

Synthetic reserved-domain fixtures cover success, expiry, hostile URLs,
redirect/final-origin changes, oversized/deep catalogues, duplicates,
cancellation, concurrency, credential redaction and stable identity. The full
gate, race suite, vulnerability scan and strict OpenSpec validation pass.

## Rollback

Remove the optional connector constructor and its private state. Existing
M3U/XMLTV and LAN connector behavior is unchanged.
