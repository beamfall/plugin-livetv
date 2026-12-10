## ADDED Requirements

### Requirement: Xtream documents use distinct opaque purposes

The dormant Xtream foundation SHALL request account status, categories, live catalogue and XMLTV
guide documents through four distinct opaque purposes on a host-issued provider client. It SHALL
NOT receive or construct the provider origin, endpoint path, username, password, credential query,
secret reference, header, capability bearer, transport request or receipt.

#### Scenario: Foundation refreshes a synthetic catalogue

- **WHEN** synthetic tests exercise account, category and catalogue parsing
- **THEN** the foundation selects the corresponding closed purposes with no secret parameters or
  credential-bearing URL

### Requirement: Xtream keeps local resource policy after host fetch

The foundation SHALL preserve its operation, concurrency, fetched-byte, JSON depth/item, XMLTV
decoded-byte and expansion-ratio limits after adopting the structured client. It SHALL honor caller
cancellation and map host failures to fixed plugin errors without upstream or authority detail.

#### Scenario: Host rejects a credentialed request

- **WHEN** the structured client returns an error containing hostile implementation detail
- **THEN** the foundation returns its fixed request failure and no detail or partial result

### Requirement: Xtream product methods remain dormant

`Categories`, `Lineup`, `Schedule` and `Resolve` SHALL return the fixed host-transport-unavailable
error before invoking the provider client until reviewed owner configuration, keyed identity,
bounded pagination and tagged SDK composition are present. No fallback transport is permitted.

#### Scenario: Product method is called before activation

- **WHEN** any product-facing method is called with valid input and a configured synthetic client
- **THEN** it returns unavailable and the client observes zero calls

### Requirement: Xtream stream resolution does not construct secret paths

The foundation SHALL continue to refuse tune resolution because compatibility stream paths carry
credentials and no reviewed structured stream-open capability exists.

#### Scenario: Synthetic catalogue contains a valid stream

- **WHEN** the internal foundation resolves its opaque locator
- **THEN** it returns the fixed stream-unsupported error without constructing or exposing a stream
  URL
