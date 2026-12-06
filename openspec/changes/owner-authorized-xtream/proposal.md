# Add a dormant bounded owner-authorized Xtream-compatible foundation

Ticket: plugin-livetv #10. Contract dependency: plugin-livetv #13 at
`23be4e3cf8b04892ec85d7bb7621c5bb04cead96`. Core activation and secure
configuration remain core #239 and web #59. Structured secret-bearing host
requests are owned by core #249; keyed client re-identification is core #245.

## Why

Owners may already have lawful access to an Xtream-compatible account, but the
plugin currently has no account adapter. Treating compatibility as a provider
directory would create a catalogue-distribution and credential-abuse risk.
Unbounded JSON catalogues and credential-bearing URLs also need a stricter
boundary than ordinary display metadata.

## What changes

- Add an explicitly owner-authorized, public-HTTPS-only account configuration.
- Keep every product-facing account method dormant before the generic fetcher;
  Core's document URL policy correctly rejects the protocol's credential query.
- Retain a synthetic-only parser foundation for bounded account, category,
  live-stream and XMLTV documents, with no claim of current integration.
- Require core #249 to own secret URL assembly and return a purpose-, origin-
  and secret-epoch-bound redacted receipt before any product request is enabled.
- Treat the stable non-secret namespace hash as an internal deduplication key;
  block client projection on the keyed re-identification contract in core #245.
- Bound the whole guide operation, compressed/decoded bytes, compression ratio,
  XML scalars/items, concurrent work and refresh publication; revalidate account
  authorization after foundation operations.
- Retain closed private provenance/rights metadata without claiming catalogue
  redistribution rights or projecting fields absent from the current SDK.

## Dependencies and stacking

This change is stacked on the lawful-source contract (#13). Product activation
also requires core #249 and core #245. The HDHomeRun #14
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

Without core #249 every public method returns a fixed unavailable error and
makes zero fetcher calls. Within the synthetic foundation, invalid/expired
accounts, redirects, non-HTTPS or non-public endpoints,
oversized/deep/malformed JSON or XMLTV, excessive items/strings, duplicate
stream IDs, decompression bombs, elapsed whole-operation deadlines, stale
refreshes, authorization changes, unknown locators and cancellation fail closed
with redacted errors. Unsupported LAN endpoints and protection/replay flows
produce no origin.

## Acceptance evidence

Synthetic reserved-domain fixtures cover dormancy/no-call behavior, success,
expiry, hostile URLs,
redirect/final-origin changes, oversized/deep catalogues, duplicates,
cancellation, total deadlines, gzip ratio/decoded limits, scalar limits,
refresh serialization, post-operation authorization, provenance/credential
redaction and stable internal identity. The full gate, race suite,
vulnerability scan and strict OpenSpec validation pass.

## Rollback

Remove the dormant constructor and internal synthetic foundation. Existing
M3U/XMLTV and LAN connector behavior is unchanged.
