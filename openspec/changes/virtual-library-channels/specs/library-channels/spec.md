## ADDED Requirements

### Requirement: Library channel tuning
The plugin SHALL derive both guide and playback from the same profile-authorized, host-ordered window and explicit clock, without fetching streams or persisting schedules.

#### Scenario: Tune during a repeating programme
- **WHEN** the clock falls inside a programme after one or more cycles
- **THEN** the queue begins with that item at the elapsed offset and the guide shows its actual start and next programme

#### Scenario: Finite schedule ends
- **WHEN** a non-repeating window reaches its exclusive end
- **THEN** no tune result is available

#### Scenario: Different profile
- **WHEN** a viewer requests a guide or tune
- **THEN** the provider resolves the window for that viewer before computing times and returns no metadata on failure

### Requirement: Source eligibility
Virtual Channels SHALL derive automatic and manual source eligibility from plugin declarations without relying on library titles.

#### Scenario: A declared live source
- **WHEN** the library plugin advertises live-source
- **THEN** it is excluded from both presets and the custom editor

#### Scenario: Default lineup
- **WHEN** the host supplies declared media classes and capabilities
- **THEN** video libraries, including mixed video and image archives, are automatic unless they advertise audio or party playback. Other timed libraries require explicit selection
