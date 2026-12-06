## ADDED Requirements

### Requirement: Playlist locale hints are bounded and advisory

The M3U parser SHALL retain at most eight unique ISO 3166-1 alpha-2 country
codes and eight unique well-formed BCP-47 language tags per entry. Accepted
values SHALL be canonical. Malformed or oversized optional values SHALL be
dropped without dropping the channel.

#### Scenario: A channel mixes valid and hostile locale values

- **WHEN** an entry contains valid country/language values plus unknown,
  control-bearing, private-use or over-limit values
- **THEN** the entry remains available with only the bounded canonical values

### Requirement: Playlist hints never grant rights

Country, language, catch-up and protection values parsed from an owner-supplied
playlist SHALL remain advisory. They SHALL NOT establish provenance, grant
distribution rights or override an authoritative Core availability decision.

#### Scenario: A playlist claims worldwide availability

- **WHEN** playlist text supplies a country or capability hint without an
  authoritative provider contract
- **THEN** the plugin retains at most the hint and does not enforce or emit it
  as a rights decision

### Requirement: Catch-up hints never become replay origins

The parser SHALL recognize only a closed catch-up mode and an integer window
from one through 31 days. It SHALL retain no `catchup-source`, replay URL
template, token or credential. A catch-up hint SHALL NOT authorize replay or
construct a historical origin.

#### Scenario: A playlist embeds a credential in a catch-up template

- **WHEN** an entry includes a recognized catch-up mode and a template carrying
  a credential
- **THEN** only the bounded capability/window hint is retained and the template
  is absent from the parsed entry and private lineup metadata

### Requirement: Protected-playback hints retain no license material

The parser SHALL map a `#KODIPROP` adaptive license type to a closed protection
system capability. It SHALL ignore license-key and license-URL properties and
retain no property value other than the normalized closed system. An unknown
non-empty license type SHALL be represented only as unsupported protected
playback, never as its attacker-controlled text.

#### Scenario: A protected entry supplies a license URL

- **WHEN** a playlist places a secret-bearing license-key property before a
  protected channel
- **THEN** the parsed capability identifies protected playback without
  retaining or exposing the URL or secret

### Requirement: SDK emission waits for the authoritative contract

Advisory playlist metadata MAY be retained in the plugin's private refreshed
lineup, but SHALL NOT be projected into `sdk.LiveSource`, used for geo/rights
enforcement, or persisted as authoritative metadata until the #11 SDK and Core
contracts land.

#### Scenario: Current SDK has no provenance fields

- **WHEN** the plugin builds a lineup with advisory metadata
- **THEN** the existing compatible `sdk.LiveSource` output is unchanged

