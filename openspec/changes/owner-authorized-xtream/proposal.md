# Add a dormant bounded owner-authorized Xtream-compatible foundation

Ticket: plugin-livetv #10. Contract dependency: plugin-livetv #13 at
`23be4e3cf8b04892ec85d7bb7621c5bb04cead96`. Core activation and secure
configuration remain core #239 and web #59. Structured secret-bearing host
requests landed under core #249; consumer composition remains under review.
Keyed client re-identification is core #245.

## Why

Owners may already have lawful access to an Xtream-compatible account, but the
plugin currently has no account adapter. Treating compatibility as a provider
directory would create a catalogue-distribution and credential-abuse risk.
Unbounded JSON catalogues and credential-bearing URLs also need a stricter
boundary than ordinary display metadata.

## What changes

- Add explicitly owner-authorized non-secret account policy; Core retains the
  public-HTTPS origin, credentials and request schema.
- Keep every product-facing account method dormant before the structured client;
  Core's public document policy remains unchanged and rejects credential queries.
- Retain a synthetic-only parser foundation for bounded account, category,
  live-stream and XMLTV documents, with no claim of current integration.
- Use only core #249's scoped document-client shape in the synthetic foundation;
  Core owns secret URL assembly, binds and checks the secret epoch on the
  capability, and validates the receipt's origin commitment, purpose, decision,
  byte count and duration before returning bytes. Core also rejects successful
  bodies that reflect credentials or the provider origin.
- Treat the stable non-secret namespace hash as an internal deduplication key;
  block client projection on the keyed re-identification contract in core #245.
- Bound the whole guide operation, compressed/decoded bytes, compression ratio,
  XML scalars/items, concurrent work and refresh publication; revalidate account
  authorization after foundation operations.
- Retain closed private provenance/rights metadata without claiming catalogue
  redistribution rights or projecting fields absent from the current SDK.

## Dependencies and stacking

This change is stacked on the lawful-source contract (#13). Product activation
also requires reviewed core #249 composition, core #245, core #248 and the
tagged SDK client contract. The HDHomeRun #14
and TVHeadend #16 LAN capability drafts are parallel foundations, not bases for
this public-HTTPS slice. Private/LAN Xtream endpoints remain unsupported until
Core #239 can supply and preserve the same pinned capability through stream
open. Advisory M3U metadata draft #15 is also parallel and does not grant
rights to this account catalogue.

The immutable SDK `v0.5.0` tag is not a provider-client release and currently
does not match main's source identity. A reviewed SDK follow-up must repair that
identity, cut the next unused immutable tag (expected `v0.5.1`), then replace
this branch's structural seam with `sdk.ProviderFetchClient` and pin that exact
tag. Neither this draft nor an activation change may move or recreate `v0.5.0`.

## Non-goals

- Bundling, discovering, recommending or testing any provider, catalogue,
  credential marketplace or unlicensed restream service.
- Supporting cleartext Internet endpoints, bypassing geo/auth/DRM controls,
  retaining catch-up templates, or inferring rights from API availability.
- Treating the compatibility API as an official or trusted authority.
- Adding SDK/Core provenance persistence before the owning contracts land.

## Failure modes

Before full activation every public method returns a fixed unavailable error
and makes zero structured-client calls. Within the synthetic foundation,
invalid or expired accounts,
oversized/deep/malformed JSON or XMLTV, excessive items/strings, duplicate
stream IDs, decompression bombs, elapsed whole-operation deadlines, stale
refreshes, authorization changes, unknown locators and cancellation fail closed
with redacted errors. Unsupported LAN endpoints and protection/replay flows
produce no origin.

## Acceptance evidence

Synthetic fixtures cover dormancy/no-call behavior, closed-purpose success,
expiry, oversized/deep catalogues, duplicates,
cancellation, total deadlines, gzip ratio/decoded limits, scalar limits,
refresh serialization, post-operation authorization, provenance/credential
redaction and stable internal identity. The full gate, race suite,
vulnerability scan and strict OpenSpec validation pass.

## Rollback

Remove the dormant constructor and internal synthetic foundation. Existing
M3U/XMLTV and LAN connector behavior is unchanged.
