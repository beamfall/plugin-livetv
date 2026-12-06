## ADDED Requirements

### Requirement: Guide work has aggregate resource bounds

The Live TV provider SHALL bound retained XMLTV field bytes and values, relevant guide channels,
retained programmes and duplicate concurrent guide work. Exceeding an aggregate relevant-guide
budget SHALL fail without returning partial Schedule Slots, and the error text SHALL NOT contain
guide content, an address, a header value or a credential.

#### Scenario: Oversized retained field

- **WHEN** a retained XMLTV field contains more bytes than the field budget
- **THEN** the provider keeps a valid UTF-8 prefix within the budget and continues validating the
  rest of the XML document without retaining it

#### Scenario: Relevant alias fan-out exceeds its budget

- **WHEN** more guide channel identities match the current lineup than the aggregate channel budget
- **THEN** `Schedule` returns a redacted resource-limit error and no partial slots

#### Scenario: Concurrent identical schedule reads

- **WHEN** callers request the same schedule window concurrently for one lineup generation
- **THEN** they share one guide fetch and parse while retaining independent cancellation

#### Scenario: Many distinct windows arrive while guide workers are busy

- **WHEN** callers fill the active guide-work budget and continue requesting distinct windows
- **THEN** the provider bounds queued distinct work and refuses excess requests with the redacted
  resource-limit error while identical requests may still join admitted work

#### Scenario: Lineup refresh invalidates guide results

- **WHEN** the playlist is refreshed after a schedule result was cached
- **THEN** the provider cancels old-generation in-flight work and a later schedule request does not
  reuse the prior lineup generation's guide result

#### Scenario: Channel-only guide parsing is canceled

- **WHEN** cancellation occurs while a large guide is still decoding channel metadata
- **THEN** parsing stops promptly without waiting for a programme callback or returning partial slots
