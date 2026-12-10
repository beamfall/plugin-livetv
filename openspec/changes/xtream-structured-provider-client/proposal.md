# Adopt the structured provider client in the dormant Xtream foundation

Ticket: plugin-livetv #10. Core capability: CORE-249 / core PR #253. SDK contract dependency:
`core-249-provider-fetch-client` (review and immutable tag still required).

## Why

The Xtream foundation currently proves parser behavior with a generic raw-URL fetcher and keeps
every public method dormant. Core now owns a structured secret-bearing capability, so the
foundation can stop assembling credential URLs and consume only opaque purposes with non-secret
parameters while remaining unavailable to product callers.

## What Changes

- Replace the Xtream foundation's endpoint, username, password and raw document fetcher with the
  exact provider-neutral structural client seam proposed for plugin-sdk.
- Give account, category, live catalogue and XMLTV documents distinct closed purposes and pass no
  raw URL, credential, secret reference, header or transport policy through the plugin.
- Preserve parser, concurrency, whole-operation, response and decompression budgets and fixed
  redacted errors.
- Keep `Categories`, `Lineup`, `Schedule` and `Resolve` fail-closed before any client call until
  owner mutation/configuration, CORE-245 keyed identity, CORE-248 pagination, a tagged SDK pin and
  independent activation review land.

## Non-goals

- Product activation, provider discovery, bundled accounts, credential entry or stream-path secret
  construction.
- Raw URL fallback, public-fetch fallback, LAN/private-network access, redirects or plugin-owned
  networking.

## Impact

The synthetic-only foundation no longer handles credential material. It temporarily declares the
exact structural method shape so this draft remains independently buildable; after the SDK change
is reviewed and tagged, a follow-up aliases the tagged SDK interface and updates the exact module
pin without changing runtime behavior.
