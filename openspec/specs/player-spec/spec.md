# player-spec Specification

## Purpose

The Player Specs this plugin declares, which tell core and the clients how the player presents its Media (ADR-0246).

## Requirements

### Requirement: The bundle declares its Player Spec

This plugin SHALL declare a Player Spec (`channel`) with `schemaVersion` 1 and an explicit `requiredCapabilities`: the `live` host preset: a live-edge control and scrubbing only within the DVR window. The specs SHALL pass the plugin-sdk validator with no diagnostics.

#### Scenario: Watch a channel

- **WHEN** a client resolves the Player Spec for a live channel
- **THEN** the resolved spec is the `live` preset
