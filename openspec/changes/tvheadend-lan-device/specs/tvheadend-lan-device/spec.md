# TVHeadend LAN device

## ADDED Requirements

### Requirement: TVHeadend uses a device-bound LAN capability

The connector SHALL reuse the provider-neutral LAN transport defined by the
HDHomeRun foundation and perform requests only through that host-supplied
capability, bound to an owner-confirmed HTTP endpoint and one pinned private
address. It SHALL reject redirects, changed final URLs or peers, DNS rebinding,
loopback, link-local, public and unspecified addresses. The public Fetcher
SHALL remain public-address-only.

#### Scenario: An API response comes from another peer

- **WHEN** the connected peer differs from the address pinned by the owner grant
- **THEN** the connector rejects the response before parsing or caching it

### Requirement: Authentication remains secret

The connector SHALL send the owner-configured username and password only in an
Authorization header to the bound endpoint. Configuration, bindings, request
headers, documents, receipts, providers and errors SHALL redact credentials,
endpoints, addresses, identities and response bodies under fmt, JSON and
structured logging. Credentials MAY contain valid UTF-8 Unicode but SHALL NOT
contain control characters, and usernames SHALL NOT contain a colon.

#### Scenario: An authenticated request fails

- **WHEN** the transport error includes the endpoint or Authorization value
- **THEN** the connector returns a generic error containing neither value

### Requirement: Server identity is checked around every operation

The owner SHALL confirm a SHA-256 fingerprint of the server name, software
version, API version and web root returned by `/api/serverinfo`. Lineup, status
and resolve operations SHALL compare that fingerprint before and after their
work and fail if it changes. Empty, `/` and one trailing slash SHALL be
canonicalized consistently; encoded or traversing web roots SHALL be rejected.

#### Scenario: TVHeadend is replaced or upgraded during a lineup read

- **WHEN** the post-read server fingerprint differs from the configured identity
- **THEN** the connector rejects the operation without replacing cached state

### Requirement: Channel ingestion is bounded and stable

The connector SHALL request one explicit channel-grid page no larger than the
SDK lineup maximum plus one sentinel item. It SHALL reject a truncated or
over-limit result, invalid UUIDs, duplicates and unbounded text, and SHALL omit
disabled entries. Stable opaque keys and locators SHALL derive from server
identity and channel UUID and SHALL contain no endpoint, UUID or credential.

#### Scenario: The server has too many visible channels

- **WHEN** the grid total or returned entries exceed the SDK lineup maximum
- **THEN** the whole lineup fails without storing a partial page

### Requirement: Work is cancellation-aware and bounded

Server-info and channel-grid bodies, strings, item counts, request duration and
aggregate request concurrency SHALL have explicit bounds. Waiting and active
requests SHALL return context cancellation promptly.

#### Scenario: More requests arrive than the concurrency bound

- **WHEN** a waiting request is cancelled before a token is available
- **THEN** it returns the context error without reaching the transport

### Requirement: Tune resolution fails closed until the grant reaches open

The connector SHALL NOT request or expose TVHeadend's temporary ticket, ticket
path or private stream URL through `sdk.LiveOrigin`. A future Core contract MAY
request the documented relative path and short-lived ticket only when the same
device-bound capability immediately opens the stream.

#### Scenario: A known channel is resolved before Core supports bound open

- **WHEN** Resolve receives a valid cached locator before both activation
  contracts exist
- **THEN** it returns an explicit unsupported error and an empty origin

### Requirement: Activation waits for keyed opaque source identities

Core SHALL NOT compose or expose the connector until the host also supplies
keyed opaque source identities; deterministic unkeyed hashes are
foundation-only identifiers, not an activation-ready trust boundary.

#### Scenario: The host has no keyed identity contract

- **WHEN** Core has not yet supplied keyed opaque source identities
- **THEN** no production bundle, configuration or registry composes the
  TVHeadend connector

### Requirement: Credentials follow a matching identity probe

The connector SHALL send its server-information probe without credentials and
SHALL send credentials only after that probe matched the recorded identity.

#### Scenario: A different host holds the pinned address

- **WHEN** the server-information probe reports an identity other than the recorded one
- **THEN** the connector fails with an identity error and no request carried the credentials

### Requirement: The server identity is a LAN trust boundary only

The recorded server identity SHALL be documented as built from public,
unauthenticated server-information fields. It detects an accidental replacement
of the device at the pinned address, not a malicious host that copies those
fields, and plain-HTTP endpoints carry credentials in cleartext on the LAN.

#### Scenario: A copied identity on the pinned address

- **WHEN** a host on the pinned address reports the same public identity fields
- **THEN** the connector treats it as the bound device, as the owner's LAN trust allows
