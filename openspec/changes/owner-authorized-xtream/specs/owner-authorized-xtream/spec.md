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

### Requirement: Public account requests preserve the host egress boundary

The first slice SHALL accept only a canonical public HTTPS endpoint with no
userinfo, query or fragment. Every account document SHALL be fetched through
the host's public-only SSRF and DNS-rebinding gate with a byte cap, deadline and
admission callback. The connector SHALL reject redirects and any final URL
different from the exact credential-bearing request. Private, loopback,
link-local and cleartext endpoints SHALL NOT fall back around that gate.

#### Scenario: Account API redirects after receiving credentials

- **WHEN** the host reports a final URL different from the exact requested URL
- **THEN** the response is discarded and no catalogue or origin is returned

#### Scenario: Owner supplies a LAN account endpoint

- **WHEN** the endpoint is private or cannot use public HTTPS
- **THEN** this connector refuses configuration pending the Core #239
  device-bound request and stream-open capability

### Requirement: Account and catalogue work is bounded

Account, live-category, live-stream and guide responses SHALL have independent
byte limits and request deadlines. JSON depth, category count, stream count,
string sizes, active network requests and total in-flight operations SHALL be
bounded. Cancellation SHALL stop queued and active work promptly. Unknown
fields SHALL NOT escape the response byte/depth budget.

#### Scenario: Catalogue is deep or contains too many streams

- **WHEN** a synthetic response exceeds the JSON depth or item cap
- **THEN** the whole refresh fails with a redacted resource-limit error and no
  partial lineup replaces the previous snapshot

### Requirement: Catalogue pagination is not guessed

The compatibility API defines no trustworthy portable pagination semantics.
The connector SHALL consume one bounded catalogue response and reject excess
items rather than guess page parameters that could skip or duplicate sources.

#### Scenario: Catalogue exceeds the single-response item cap

- **WHEN** the response contains more live streams than the connector cap
- **THEN** refresh fails instead of requesting undocumented pages

### Requirement: Only live sources receive stable opaque identities

The connector SHALL accept only closed live stream records with a positive
upstream stream ID. It SHALL derive the key and locator from the configured
account namespace plus that ID, not category, display name, order, endpoint or
credential. Duplicate IDs SHALL fail the refresh. Disabled/non-live records and
unselected categories SHALL not become sources.

#### Scenario: Categories and order change

- **WHEN** the same upstream live stream appears in a different category and
  catalogue position on refresh
- **THEN** its key and locator remain unchanged

### Requirement: Credentials and account catalogue remain secret

Endpoint, username, password, request URLs, response bytes and private provider
state SHALL redact under fmt, JSON and structured logging. Errors SHALL not
include host errors or attacker-controlled response text. Stored locators SHALL
contain no endpoint, username, password, stream URL or reversible upstream ID.

#### Scenario: A request fails with credentials in its URL

- **WHEN** the host returns an error containing the request URL
- **THEN** the connector returns a generic typed error while preserving only a
  safe wrapped cause for programmatic inspection

### Requirement: Tuning revalidates authorization and fails unsupported paths closed

The connector SHALL recheck account active/expiry state at tune time. Because
the compatibility protocol places credentials in the stream path, the current
URL-only `sdk.LiveOrigin` SHALL NOT be used: resolution SHALL fail closed until
the host owns a structured request that redacts the path through open,
diagnostics and receipts. No credential-bearing URL SHALL be constructed or
persisted.

#### Scenario: Account expires after lineup refresh

- **WHEN** tune-time account status is expired
- **THEN** resolution returns an empty origin and an expiry error

### Requirement: Unsupported origins return no URL

Unknown or removed streams, expired accounts, unsupported output formats,
catch-up and protected playback SHALL return no origin. A private or LAN origin
SHALL remain unsupported until the same pinned capability survives stream open.

#### Scenario: Live output format is unsupported

- **WHEN** the account offers no closed supported live format
- **THEN** the connector returns an empty origin and an unsupported error

### Requirement: XMLTV mapping does not widen the account grant

The XMLTV document SHALL be fetched from the same canonical account origin with
the same credential and request bounds, then parsed through the existing
bounded guide collector for the current live lineup. Guide data SHALL not
create sources, origins, rights, replay URLs or cross-provider aliases.

#### Scenario: Guide names collide across accounts

- **WHEN** two owner accounts expose equal channel display names
- **THEN** their account-scoped keys remain distinct and guide data cannot
  merge them across provider instances

### Requirement: Provenance is closed and non-authoritative until consumers land

Private connector metadata SHALL expose a bounded provider namespace, opaque
account namespace, upstream stable identifier, owner-visible attribution and
the closed owner-authorized-account basis. It SHALL carry no credential or
origin. Until the SDK/Core #11 contract lands, this metadata SHALL not be
projected as an authoritative distribution or territory grant.

#### Scenario: Owner supplies attribution but no territory grant

- **WHEN** a source is ingested from the authorized account
- **THEN** private provenance retains bounded attribution while availability
  territory remains unknown rather than worldwide
