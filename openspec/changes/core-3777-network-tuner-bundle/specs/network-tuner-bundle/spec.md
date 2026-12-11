# Network tuner bundle

## ADDED Requirements

### Requirement: The tuner bundle is store-safe

The module SHALL declare a second bundle, `livetv-tuner`, for user-owned network
broadcast tuners. It SHALL declare no store sensitivity, SHALL declare the
`live-source` capability, and SHALL share the module's bundle version and SDK
range. The `livetv` bundle SHALL keep `acquisition-adjacent`.

#### Scenario: A store build lists plugin bundles

- **WHEN** a store-distributed client filters Libraries by bundle store sensitivity
- **THEN** a `livetv-tuner` Library is eligible and a `livetv` Library is not

### Requirement: The tuner bundle names no acquisition source

No string the tuner bundle declares SHALL name a playlist, IPTV, M3U, Xtream or
provider-account source.

#### Scenario: A display string names a playlist format

- **WHEN** a tuner bundle label, description or section title contains "M3U"
- **THEN** the display-string scan test fails

### Requirement: Tuner setup is validated offline

The `tuner` library type SHALL require the tuner's address and device ID. The
validator SHALL make no network or DNS call, SHALL accept only an http or https
address without credentials, query or fragment whose IP literal, if any, is a
private, non-loopback, non-link-local address, and SHALL accept only an
eight-hex-digit device ID. Refusals SHALL not echo submitted values.

#### Scenario: The owner enters a public address

- **WHEN** the tuner address is `http://8.8.8.8`
- **THEN** the validator refuses the `device` field as an invalid URL
