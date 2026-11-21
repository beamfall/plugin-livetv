// Package livetv is the first-party Live TV plugin bundle: live channels from
// M3U playlists, Xtream Codes accounts and XMLTV guides.
//
// The bundle is deliberately minimal until its design ADR is ratified: it
// declares identity, labels and StoreSensitivity "acquisition-adjacent", so
// App Store and Play builds suppress every Library, navigation entry and
// Layout bound to it. It contributes one browse Layout (the SDK requires
// exactly one) and no Entity Kinds, scrapers, importers or Integration Worker
// yet.
package livetv

import sdk "github.com/beamfall/plugin-sdk"

// ID is this plugin's bundle ID.
const ID sdk.ID = "livetv"

// Bundle returns the Live TV plugin's declarative contribution.
func Bundle() sdk.Bundle {
	return sdk.Bundle{
		ID:               ID,
		Version:          "0.0.1",
		SDKFloor:         "0.4.7",
		SDKCeiling:       "0.4.7",
		DisplayName:      sdk.LocaleString{"en": "Live TV", "fr": "TV en direct"},
		MediaLabel:       sdk.LocaleString{"en": "Channel", "fr": "Chaîne"},
		MediaClasses:     []string{"video"},
		StoreSensitivity: "acquisition-adjacent",
		Layouts: []sdk.LayoutSpec{{ID: "home", Role: "browse", Sections: []sdk.SectionSpec{{
			ID:          "all",
			Kind:        "grid",
			Title:       sdk.LocaleString{"en": "All Channels", "fr": "Toutes les chaînes"},
			ArtworkSlot: "poster",
			Source:      sdk.SourceSpec{Kind: "all-items"},
		}}}},
	}
}
