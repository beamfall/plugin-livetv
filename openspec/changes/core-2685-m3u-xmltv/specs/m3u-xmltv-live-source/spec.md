## ADDED Requirements

### Requirement: The bundle supplies a live source provider

The bundle SHALL list `live-source` in `FeatureEligibility`, keep `StoreSensitivity`
`acquisition-adjacent`, and declare the `certification` Media field with an ordered certification
scale covering US TV and film ratings.

#### Scenario: Bundle declares the live source capability

- **WHEN** core reads the Live TV bundle
- **THEN** it lists `live-source`, stays store-suppressed and passes SDK conformance

### Requirement: M3U playlists become a lineup

`Provider.Lineup` SHALL fetch the configured playlist through the host `Fetcher` and return one
Live Source per playlist entry with an http or https stream address, carrying the entry title,
channel number, logo address and the configured tune limit. Keys and locators SHALL be stable
across refreshes and SHALL NOT contain an address or credential.

#### Scenario: Fixture playlist

- **WHEN** the fixture playlist is ingested
- **THEN** each http or https entry becomes a valid Live Source with its `tvg-logo` as artwork and
  `tvg-chno` as number, and other entries are skipped

#### Scenario: Group filter

- **WHEN** the configuration names groups
- **THEN** only entries whose `group-title` or `#EXTGRP` matches one of them, ignoring case, are kept

### Requirement: XMLTV guides become Schedule Slots

`Provider.Schedule` SHALL fetch the configured guide (or the playlist's guide hint when none is
configured) through the host `Fetcher`, accept plain or gzip XML, and return a Schedule Slot for
each programme overlapping the window on a Live Source matched by guide id or display name, with
title, sub-title, description, categories as tags, icon address and a normalized rating.

#### Scenario: Fixture guide

- **WHEN** the fixture guide is ingested for a window
- **THEN** programmes inside the window map to the matching Live Sources and programmes outside it
  are dropped

### Requirement: Resolve at tune time

`Provider.Resolve` SHALL map a locator from the current lineup to an `sdk.LiveOrigin` carrying the
stream address and any user agent, referrer or basic credentials as headers, refetching the
playlist once on a miss and returning `sdk.ErrUnknownLocator` when the locator is still unknown.

#### Scenario: Unknown locator

- **WHEN** a locator is absent from the playlist after a refetch
- **THEN** `Resolve` returns an error matching `sdk.ErrUnknownLocator`

### Requirement: No secrets in errors or logs

Errors from fetching, parsing and resolving SHALL NOT contain a playlist, guide or stream address,
a header value or a credential, and `Config` SHALL redact addresses and header values under every
`fmt` verb, JSON encoding and `slog`.

#### Scenario: Failed fetch

- **WHEN** the host fetch fails with an error naming the address
- **THEN** the provider's error text does not contain it

### Requirement: Bounded input

The plugin SHALL cap playlist and guide bytes, the decompressed size of a gzip guide, the playlist
entries parsed and the Schedule Slots kept per Live Source.

#### Scenario: Oversized guide

- **WHEN** a gzip guide decompresses past its cap
- **THEN** `Schedule` fails without returning partial slots
