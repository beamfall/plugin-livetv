# HDHomeRun LAN device

## ADDED Requirements

### Requirement: LAN access is a device-bound capability

The connector SHALL perform network work only through a host-supplied transport
bound to an owner-configured HTTP endpoint and one pinned private address. The
public-address Fetcher policy SHALL remain unchanged.

The transport and connector SHALL reject redirects, a different final URL, a
different connected peer, DNS rebinding, loopback, link-local, public and
unspecified addresses.

#### Scenario: A device response redirects to another host

- **WHEN** a bound HDHomeRun request observes a redirect or foreign final URL
- **THEN** the connector refuses the response without parsing or caching it

### Requirement: Device identity is stable

The owner SHALL explicitly configure an eight-hex-digit HDHomeRun DeviceID. The
connector SHALL compare it and the first observed model on every lineup, status
and tune operation, and SHALL refuse a changed identity.

#### Scenario: Hardware changes at the pinned address

- **WHEN** a later discover response changes DeviceID or model
- **THEN** lineup, status and tune resolution fail without replacing cached state

### Requirement: Device work is bounded

Discover, lineup status and lineup bodies SHALL have independent byte caps.
The lineup SHALL contain at most the SDK lineup maximum. Device strings, status
sources, the configured endpoint, each request's duration, queued requests and
aggregate request concurrency SHALL be bounded and cancellation-aware. Device
identity checks SHALL include the tuner count that controls `MaxTunes`.

#### Scenario: A lineup exceeds a resource bound

- **WHEN** a response exceeds its byte, item, string, time or concurrency bound
- **THEN** the operation fails without retaining a partial lineup

### Requirement: Channels are safe and stable

Channel keys and locators SHALL be deterministic hashes of DeviceID and guide
number and SHALL contain no endpoint or credential. Tune URLs SHALL use the
bound device address, official port 5004 and an `/auto/` path. DRM-marked
channels SHALL be omitted. Every source SHALL carry the device tuner count as
its Library-wide `MaxTunes`.

#### Scenario: A lineup contains clear and DRM channels

- **WHEN** the connector accepts a bounded lineup
- **THEN** it returns stable opaque clear-channel sources with the device tune limit and omits DRM channels

### Requirement: Tune resolution remains grant-bound

The connector SHALL NOT return a private tune URL through `sdk.LiveOrigin`
until the SDK and Core can carry the same device-bound capability through the
actual stream open. Core SHALL NOT compose or expose the connector until the
host also supplies keyed opaque source identities; deterministic unkeyed hashes
are foundation-only identifiers, not an activation-ready trust boundary.

#### Scenario: A valid DNS-name tune URL is resolved

- **WHEN** the SDK cannot preserve the pinned device capability at stream open
  or the host cannot supply keyed opaque source identities
- **THEN** Resolve returns an explicit unsupported error and no origin URL

### Requirement: LAN details are redacted

Configuration, bindings, receipts, documents, provider formatting and errors
SHALL NOT expose endpoint URLs, pinned addresses, DeviceID, DeviceAuth or
response bodies through fmt, JSON or structured logging.

#### Scenario: Device auth appears in discovery

- **WHEN** a discover response contains DeviceAuth
- **THEN** the connector ignores it and formatting, JSON, logs and errors omit it
