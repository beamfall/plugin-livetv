## ADDED Requirements

### Requirement: Lineup keys do not depend on playlist order

`Provider.Lineup` SHALL give an entry whose guide id, name or title is unique in the lineup the
key derived from that identity alone, and SHALL give entries that share an identity keys derived
from the identity, their guide id and their case-folded title and name. Keys SHALL NOT depend on playlist order,
group or category and SHALL NOT be derived from the stream address. Entries identical in identity,
guide id, title and name SHALL become one Live Source.

#### Scenario: Reordered playlist

- **WHEN** a playlist with two entries sharing a guide id is refreshed with the entries swapped
  and their groups changed
- **THEN** each entry keeps its key

#### Scenario: Same-name regional channels

- **WHEN** two entries share a guide id but have different titles
- **THEN** they become two Live Sources with distinct keys and neither takes a positional suffix

#### Scenario: Confusable names

- **WHEN** two entries' names differ only by a Latin letter and a Cyrillic look-alike
- **THEN** their names are not treated as equal

### Requirement: Guide display names match one to one

`Provider.Schedule` SHALL attach a guide channel to a Live Source by display name only when the
guide channel matches exactly one Live Source, no other guide channel matches that Live Source by
name, the guide channel is not matched by an exact guide id, and the Live Source's guide id is
absent from the guide. Exact guide id matches SHALL be unchanged.

#### Scenario: Ambiguous guide name

- **WHEN** a guide channel's display name matches two Live Sources, or two guide channels' names
  match one Live Source
- **THEN** none of them is attached by name and the ambiguity is recorded

### Requirement: Identity conflicts are recorded without secrets

The provider SHALL record a bounded list of identity conflicts (collapsed duplicate entries,
shared identities and ambiguous guide names) carrying only a kind, source keys and a count, never
an address, header value, credential or guide text.

#### Scenario: Conflict report

- **WHEN** a playlist and guide with duplicates and ambiguous names are ingested
- **THEN** `IdentityConflicts` lists them, and its formatted form contains no address or guide id
