package livetv

import sdk "github.com/beamfall/plugin-sdk"

// playerSpecs declares how the player presents a channel (ADR-0246): the
// live host preset, with a live-edge control and scrubbing only within the
// DVR window. It selects every play.
func playerSpecs() []sdk.PlayerSpec {
	return []sdk.PlayerSpec{{
		SchemaVersion:        sdk.PlayerSpecSchemaVersion,
		ID:                   "channel",
		Extends:              "live",
		RequiredCapabilities: []string{},
	}}
}
