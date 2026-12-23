// Package livetv is the first-party Live TV plugin: live channels from M3U
// playlists with XMLTV programme guides, supplied to core through the
// plugin-sdk live source seam (ADR-0244).
//
// Bundle declares the plugin and its "live-source" capability. NewProvider
// builds the sdk.LiveSourceProvider for one live Library from a Config and the
// host's egress-gated Fetcher. SetupValidator checks owner setup input offline
// with no network or DNS calls; reachability is checked at first refresh under
// host fetch policy. StoreSensitivity "acquisition-adjacent" keeps App Store
// and Play builds from showing any Library, navigation entry or Layout bound
// to it.
package livetv

import (
	"slices"

	sdk "github.com/beamfall/plugin-sdk"
)

// ID is this plugin's bundle ID.
const ID sdk.ID = "livetv"

// The module's bundles share one version and SDK range.
const (
	bundleVersion = "0.0.1"
	sdkFloor      = "0.7.1"
	sdkCeiling    = "0.7.1"
)

// Bundle returns the Live TV plugin's declarative contribution.
func Bundle() sdk.Bundle {
	return sdk.Bundle{
		ID:               ID,
		Version:          bundleVersion,
		SDKFloor:         sdkFloor,
		SDKCeiling:       sdkCeiling,
		PlayerSpecs:      playerSpecs(),
		DisplayName:      sdk.LocaleString{"en": "Live TV", "fr": "TV en direct"},
		MediaLabel:       sdk.LocaleString{"en": "Channel", "fr": "Chaîne"},
		MediaClasses:     []string{"video"},
		StoreSensitivity: "acquisition-adjacent",
		FileManagement:   &sdk.FileManagementSpec{StorageBacked: false},
		// Core keeps a lineup and guide for this plugin's Libraries and
		// asks NewProvider's provider for them.
		FeatureEligibility: []string{sdk.FeatureLiveSource},
		// Guide entries carry a certification on the scale below, so a
		// managed Profile's ceiling withholds entries above it.
		MediaFields: []sdk.FieldSpec{
			{Name: "certification", Type: "text",
				Label: sdk.LocaleString{"en": "Certification", "fr": "Classification"}},
		},
		MediaSubtitle:      []sdk.LocaleString{{"en": "{certification}"}},
		CertificationScale: slices.Clone(certificationScale),
		LibraryTypes: []sdk.LibraryTypeSpec{{
			ID:          "live",
			DisplayName: sdk.LocaleString{"en": "Live TV", "fr": "TV en direct"},
			Description: sdk.LocaleString{
				"en": "Channels and a guide from an M3U playlist.",
				"fr": "Des chaînes et un guide depuis une playlist M3U.",
			},
			Icon:  "broadcast",
			Group: sdk.LibraryGroupRemote,
			Setup: sdk.LibrarySetupSpec{
				Kind:    sdk.LibrarySetupProvider,
				Folders: sdk.LibraryFolderRange{Min: 0, Max: 0},
				Fields: []sdk.LibrarySetupField{
					{
						Name:     "playlist",
						Type:     sdk.SetupFieldURL,
						Label:    sdk.LocaleString{"en": "Playlist address", "fr": "Adresse de la playlist"},
						Required: true,
						Secret:   true,
					},
					{
						Name:   "guide",
						Type:   sdk.SetupFieldURL,
						Label:  sdk.LocaleString{"en": "Guide address (XMLTV)", "fr": "Adresse du guide (XMLTV)"},
						Secret: true,
					},
					{
						Name:     "headers",
						Type:     sdk.SetupFieldHeaderList,
						Label:    sdk.LocaleString{"en": "Request headers", "fr": "En-têtes de requête"},
						Advanced: true,
					},
					{
						Name:     "groups",
						Type:     sdk.SetupFieldTextList,
						Label:    sdk.LocaleString{"en": "Channel groups to include", "fr": "Groupes de chaînes à inclure"},
						MaxItems: 64,
						Advanced: true,
					},
				},
			},
		}},
		Layouts: []sdk.LayoutSpec{{ID: "home", Role: "browse", Sections: []sdk.SectionSpec{{
			ID:          "all",
			Kind:        "grid",
			Title:       sdk.LocaleString{"en": "All Channels", "fr": "Toutes les chaînes"},
			ArtworkSlot: "poster",
			Source:      sdk.SourceSpec{Kind: "all-items"},
		}}}},
		HomeRows: []sdk.HomeRowSpec{
			{
				SectionSpec: sdk.SectionSpec{
					ID:            "recent-channels",
					Kind:          "shelf",
					Title:         sdk.LocaleString{"en": "Recent Channels", "fr": "Chaînes récentes"},
					ArtworkSlot:   "poster",
					HideWhenEmpty: true,
					Source:        sdk.SourceSpec{Kind: "recently-played"},
				},
				Suggested: true,
			},
			{
				SectionSpec: sdk.SectionSpec{
					ID:            "all-channels",
					Kind:          "shelf",
					Title:         sdk.LocaleString{"en": "All Channels", "fr": "Toutes les chaînes"},
					ArtworkSlot:   "poster",
					HideWhenEmpty: true,
					Source:        sdk.SourceSpec{Kind: "all-items"},
				},
				Suggested: true,
			},
		},
	}
}
