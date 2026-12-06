## ADDED Requirements

### Requirement: Every non-playlist connector is explicitly user-connected or licensed

A live connector SHALL identify whether its endpoint and catalogue are supplied by the owner or
are bundled under an explicit rightsholder grant. Beamfall SHALL NOT bundle or discover stream
catalogues, credentials, entitlement tokens, geo workarounds, or unlicensed restream providers.
Connector code and synthetic conformance fixtures MAY be bundled independently of content.

#### Scenario: Owner connects an authorized service

- **WHEN** an owner enters an endpoint and credentials they are authorized to use
- **THEN** the connector may resolve that account through the host security boundary without
  publishing the endpoint, catalogue, credentials, or tokens to other installations

#### Scenario: A source is merely free to view

- **WHEN** a stream is publicly reachable but no redistribution grant is recorded
- **THEN** Beamfall does not add it to a bundled catalogue or represent that it may be redistributed

### Requirement: Live source provenance and availability use closed bounded fields

The live-source contract SHALL carry a bounded provider namespace and upstream stable identifier,
optional ISO country and BCP-47 language, owner-visible attribution, and explicit availability
territories/windows when supplied authoritatively. Core SHALL preserve these fields across refresh,
backup, and API projection and SHALL enforce authoritative windows rather than treating them as
display-only metadata.

#### Scenario: An official feed declares a territory and end time

- **WHEN** an authorized connector returns an authoritative territory and availability end
- **THEN** Core exposes the attribution and refuses new playback outside that boundary

#### Scenario: Metadata is absent

- **WHEN** an owner-supplied playlist has no authoritative rights metadata
- **THEN** Beamfall labels the fields unknown and does not invent worldwide or perpetual rights

### Requirement: Catch-up is distinct from live tuning

Catch-up SHALL use an explicit replay window and a tune-time replay origin bound to the requested
source and programme. A live origin SHALL NOT be transformed into an arbitrary historical URL from
untrusted playlist text. Requests outside the window SHALL fail closed.

#### Scenario: A programme is inside an authorized replay window

- **WHEN** an owner requests a programme whose authoritative catch-up window is active
- **THEN** the provider resolves a programme-bound replay origin without persisting its short-lived
  credential

#### Scenario: Replay has expired

- **WHEN** the catch-up window ended before tune-time resolution
- **THEN** the provider refuses it even if an old URL or Schedule Slot remains cached

### Requirement: Protected playback never implies circumvention

A connector SHALL declare when an origin requires authentication or DRM. Beamfall SHALL either use
a separately supported licensed playback flow or return an explicit unsupported capability; it
SHALL NOT capture, derive, export, or bypass content-protection secrets.

#### Scenario: A FAST or broadcaster feed is DRM protected

- **WHEN** the connector identifies a protected origin without a supported licensed playback flow
- **THEN** the source remains discoverable only as policy permits and playback fails with a clear
  unsupported-protection reason

### Requirement: Cross-provider identity never merges by display name alone

Source identity SHALL be scoped by provider namespace plus upstream stable identifier and variant.
Display names MAY propose an owner-reviewed alias but SHALL NOT automatically merge sources or guide
data. Alias and failover graphs SHALL be bounded and deterministic across refresh order.

#### Scenario: Regional channels share a name

- **WHEN** two providers return channels with the same folded display name but different stable IDs
  or regions
- **THEN** they remain distinct unless the owner explicitly aliases them
