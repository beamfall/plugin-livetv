# M3U playlists and XMLTV guides as a live source

Ticket: CORE-2685 (`queue:core:main`). Design: ADR-0244 (core live-source seam); SDK vocabulary:
CORE-3771 (`LiveSourceProvider`, plugin-sdk v0.5.0).

## Why

Core keeps a lineup and a rolling Schedule Slot window for live Libraries and asks a plugin for
both, then asks it to resolve an opaque locator to an origin when a viewer tunes in. This plugin
is the first supplier: it reads an M3U playlist into Live Sources and an XMLTV guide into
Schedule Slots. Domain words (M3U, XMLTV, channel, programme, group) stay in this plugin.

## What Changes

- The bundle lists `live-source` in `FeatureEligibility`, declares the `certification` Media field
  and an ordered certification scale so a managed profile's ceiling applies to guide entries.
- `m3u` package: a bounded parser for extended M3U playlists (`#EXTM3U` guide hints, `#EXTINF`
  attributes `tvg-id`, `tvg-name`, `tvg-logo`, `tvg-chno`, `group-title`, `#EXTGRP`, and the
  `#EXTVLCOPT` user agent and referrer).
- `xmltv` package: a streaming XMLTV parser (`<channel>` and `<programme>`, gzip accepted) that
  keeps only programmes overlapping the requested window.
- `livetv.Provider`: a `LiveSourceProvider` built from a `Config` (playlist address, optional
  guide address, request headers, group filter, tune limit) and a host `Fetcher` whose method
  matches core's SSRF-gated, size-capped document fetch. Every fetch goes through it; the plugin
  opens no network connection itself.

## Behaviour

- Keys and locators are derived from a hash of the entry's guide id (else name, else title), so
  they are stable across refreshes and never carry an address or credential. Duplicates take a
  positional suffix.
- Only http and https stream addresses become Live Sources. User information in a stream address
  moves into an `Authorization: Basic` header at resolve time.
- `Resolve` looks the locator up in the last lineup, refetches the playlist once on a miss, and
  returns `sdk.ErrUnknownLocator` when it is still absent.
- Guide programmes map to Live Sources by guide id, then by case-folded display name. A missing
  stop time is inferred from the next programme on the same guide channel.
- When no playlist entry declares a channel number, entries are numbered in playlist order.
- Lineups above `sdk.MaxLineupSources` keep the first entries in playlist order; the group filter
  lets a manager choose which part of a large playlist to keep.

## Failure modes

- Fetch, decompression or parse failures return errors whose text never contains an address, a
  header value or a credential; `Config` redacts itself under `fmt`, JSON and `slog`.
- Oversized documents fail closed: the playlist and guide have byte caps, and a gzip guide has a
  decompressed cap.
- A malformed programme or entry is skipped rather than failing the whole guide or lineup.

## Non-goals

- Xtream Codes accounts (CORE-3776).
- Source entry UI (web Console, direct-distribution macOS Manager) and compiling this bundle into
  core (blocked on the store denylists, CORE-2693).
- Channel groups as lineup data: the SDK `LiveSource` has no group field; groups only filter.

## Acceptance evidence

- Fixture tests ingest an M3U playlist and an XMLTV guide into lineup entries and Schedule Slots
  through `sdk.LiveSourceProvider`.
- Tests show errors and formatted configuration never contain the playlist address, a stream
  address or a header value.
- `script/gate.sh` green.

## Rollback

Revert the change. Core does not compile this bundle in yet, so no stored data depends on it.
