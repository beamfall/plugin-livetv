## ADDED Requirements

### Requirement: Xtream-compatible accounts are explicitly owner connected

The connector SHALL accept only an account the owner explicitly attests they
are authorized to use. It SHALL require a non-secret stable account namespace
and a closed `owner-authorized-account` rights basis. Beamfall SHALL NOT bundle
or discover endpoints, catalogues, credentials, entitlement tokens, providers
or geo workarounds. Account availability SHALL NOT imply redistribution rights.

#### Scenario: Configuration omits owner authorization

- **WHEN** an endpoint and valid credentials are supplied without the closed
  owner-authorization basis
- **THEN** construction fails before an account request is made

### Requirement: Product account methods remain dormant pending Core secret transport

Construction SHALL validate configuration without opening a socket. Until
core#249 supplies a closed structured owner-secret request and redacted receipt,
`Categories`, `Lineup`, `Schedule` and `Resolve` SHALL fail with a fixed
unavailable error before invoking the generic document fetcher. They SHALL
return no category, source, slot, origin or provenance state. Core's generic
document URL policy SHALL NOT be weakened or bypassed to carry credential query
parameters.

#### Scenario: A configured account is queried before core#249 lands

- **WHEN** any product-facing account method is called
- **THEN** it returns unavailable and the supplied fetcher's call count remains
  zero

#### Scenario: A dormant call is already cancelled

- **WHEN** a product-facing method receives a cancelled context
- **THEN** cancellation is returned without making a request

### Requirement: Future public requests preserve the host egress boundary

Activation SHALL require core#249 to accept only a canonical public HTTPS
origin, assemble the closed credential-bearing query inside Core, enforce its
public-only SSRF and DNS-rebinding policy, reject redirects and return a receipt
bound to exact origin, purpose and secret epoch. The connector SHALL revalidate
that receipt after an operation before publishing results. Private, loopback,
link-local and cleartext endpoints SHALL NOT fall back around that capability.

#### Scenario: Authorization or secret epoch changes during an operation

- **WHEN** the final receipt no longer matches the capability that began the
  operation
- **THEN** the result is discarded and no snapshot or guide is published

### Requirement: Synthetic foundation work is bounded

The non-product parser foundation SHALL give account, live-category,
live-stream and guide responses independent byte limits and request deadlines.
JSON depth, XML scalar/list sizes, category count, stream count, active
requests, guide parsers and total work SHALL be bounded. Cancellation SHALL
stop queued and active work promptly.

#### Scenario: A synthetic catalogue exceeds a bound

- **WHEN** a response exceeds its byte, depth, item or scalar cap
- **THEN** the operation returns a redacted resource-limit error and publishes
  no partial result

### Requirement: Synthetic guide decoding has one total budget

The complete synthetic schedule operation, including fetch, gzip decode and
XML parse, SHALL have one deadline. Compressed bytes, decoded bytes and
expansion ratio SHALL each have conservative independent limits.

#### Scenario: A gzip guide expands excessively

- **WHEN** a synthetic guide crosses its decoded byte or expansion-ratio cap
- **THEN** parsing stops with a redacted resource-limit error

### Requirement: Refresh publication is serialized

The synthetic foundation SHALL admit at most one refresh publication path at a
time so an older refresh cannot replace newer state. Waiting for that admission
SHALL observe cancellation.

#### Scenario: A refresh waits behind another refresh

- **WHEN** its context expires before publication admission
- **THEN** it returns cancellation and publishes no snapshot

### Requirement: Catalogue pagination is not guessed

The compatibility API defines no trustworthy portable pagination semantics.
The foundation SHALL consume one bounded catalogue response and reject excess
items rather than guess page parameters that could skip or duplicate sources.

#### Scenario: Catalogue exceeds the single-response item cap

- **WHEN** a synthetic response contains more live streams than the connector
  cap
- **THEN** refresh fails instead of requesting undocumented pages

### Requirement: Internal identities are stable

The foundation SHALL accept only closed live stream records with a positive
upstream stream ID. It SHALL derive an internal deduplication key from the
configured account namespace plus that ID, not category, display name, order,
endpoint or credential. Duplicate IDs SHALL fail the refresh.

#### Scenario: Categories and order change

- **WHEN** the same synthetic upstream live stream appears in a different
  category and catalogue position on refresh
- **THEN** its internal key remains unchanged but is not presented as a client
  privacy identifier

### Requirement: Internal hashes are not client privacy identifiers

The account namespace is non-secret, so its hash SHALL NOT be treated as
cryptographically non-enumerable or projected to clients. Activation SHALL
remain blocked on the keyed re-identification contract in core#245.

#### Scenario: A client projection is requested before core#245

- **WHEN** only the foundation's non-secret namespace hash exists
- **THEN** the connector remains dormant rather than exposing that key as a
  privacy boundary

### Requirement: Credentials and private connector state remain secret

Endpoint, username, password, request URLs, response bytes and private provider
state SHALL redact under fmt, GoString, JSON and structured logging. Errors
SHALL not include host errors or attacker-controlled response text. Stored
internal locators SHALL contain no endpoint, username, password, stream URL or
reversible upstream ID. No `/live/{user}/{pass}` path SHALL be constructed.

#### Scenario: Diagnostics render provenance

- **WHEN** private provenance is formatted, JSON encoded or logged
- **THEN** account namespace, upstream ID, rights basis and attribution are all
  redacted

### Requirement: Authorization is checked after foundation operations

The synthetic account/category, refresh and schedule paths SHALL recheck
account active and expiry state after their upstream work and before returning
or publishing data. This check is test evidence only; product activation SHALL
add the core#249 secret-epoch receipt revalidation.

#### Scenario: Account is disabled after a document is fetched

- **WHEN** the final synthetic account check reports disabled
- **THEN** the operation fails and publishes no new data

### Requirement: Unsupported origins return no URL

The product surface SHALL return no origin while dormant. The synthetic tuning
foundation SHALL also return no origin for unknown or removed streams, expired
accounts, unsupported output formats, catch-up and protected playback. It
SHALL never construct the protocol's credential-bearing stream path.

#### Scenario: Live output format is otherwise supported

- **WHEN** synthetic account validation and lookup succeed
- **THEN** resolution still returns an empty origin and the closed stream
  transport error

### Requirement: XMLTV mapping does not widen the account grant

The synthetic foundation SHALL parse only a same-origin account XMLTV document
through the bounded guide collector for the current live lineup. Guide data
SHALL not create sources, origins, rights, replay URLs or cross-provider
aliases.

#### Scenario: Guide names collide across accounts

- **WHEN** two synthetic owner accounts expose equal channel display names
- **THEN** their account-scoped internal keys remain distinct and guide data
  cannot merge them across provider instances

### Requirement: Provenance is closed and non-authoritative until consumers land

Private foundation metadata MAY retain a bounded provider namespace, opaque
account namespace, upstream stable identifier, owner-visible attribution and
the closed owner-authorized-account basis. It SHALL carry no credential or
origin and SHALL redact in every supported diagnostic representation. Until
the SDK/Core rights contract lands, it SHALL not be projected as an
authoritative distribution or territory grant.

#### Scenario: Owner supplies attribution but no territory grant

- **WHEN** a synthetic source is parsed from the authorized account
- **THEN** private provenance retains bounded attribution while availability
  territory remains unknown rather than worldwide
