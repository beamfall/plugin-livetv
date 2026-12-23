package livetv

import (
	"context"
	"net/netip"
	"slices"
	"strings"

	sdk "github.com/beamfall/plugin-sdk"
)

// TunerID is the store-safe network tuner bundle's ID.
const TunerID sdk.ID = "livetv-tuner"

const tunerLibraryTypeID = "tuner"

// TunerBundle returns the store-safe Live TV bundle (ADR-0244 D6): channels
// from a network broadcast tuner the owner has on their home network
// (HDHomeRun-class). Unlike Bundle it declares no StoreSensitivity, so
// store-distributed clients may show its Libraries; it therefore names no
// playlist, provider-account or internet stream source in any surface.
//
// The bundle is declarative only. Its connector (HDHomeRunProvider) needs a
// host-bound LANDeviceTransport and fails tune resolution closed until Core
// #239 carries that binding through the stream open and Core #245 keys
// source identities, so a host must not compose this bundle before both land.
func TunerBundle() sdk.Bundle {
	return sdk.Bundle{
		ID:                 TunerID,
		Version:            bundleVersion,
		SDKFloor:           sdkFloor,
		SDKCeiling:         sdkCeiling,
		PlayerSpecs:        playerSpecs(),
		DisplayName:        sdk.LocaleString{"en": "Broadcast TV", "fr": "Télévision hertzienne"},
		MediaLabel:         sdk.LocaleString{"en": "Channel", "fr": "Chaîne"},
		MediaClasses:       []string{"video"},
		FileManagement:     &sdk.FileManagementSpec{StorageBacked: false},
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
			ID:          tunerLibraryTypeID,
			DisplayName: sdk.LocaleString{"en": "Network tuner", "fr": "Tuner réseau"},
			Description: sdk.LocaleString{
				"en": "Over-the-air channels from a network tuner on your home network.",
				"fr": "Les chaînes hertziennes d'un tuner réseau de votre réseau local.",
			},
			Icon:  "broadcast",
			Group: sdk.LibraryGroupRemote,
			Setup: sdk.LibrarySetupSpec{
				Kind:    sdk.LibrarySetupProvider,
				Folders: sdk.LibraryFolderRange{Min: 0, Max: 0},
				Fields: []sdk.LibrarySetupField{
					{
						Name:  "device",
						Type:  sdk.SetupFieldURL,
						Label: sdk.LocaleString{"en": "Tuner address", "fr": "Adresse du tuner"},
						Description: sdk.LocaleString{
							"en": "The tuner's address on your home network, such as http://192.168.1.20.",
							"fr": "L'adresse du tuner sur votre réseau local, comme http://192.168.1.20.",
						},
						Required: true,
					},
					{
						Name:  "device-id",
						Type:  sdk.SetupFieldText,
						Label: sdk.LocaleString{"en": "Device ID", "fr": "Identifiant de l'appareil"},
						Description: sdk.LocaleString{
							"en": "The eight-character ID printed on the tuner.",
							"fr": "L'identifiant de huit caractères imprimé sur le tuner.",
						},
						Required:  true,
						Pattern:   "^[0-9A-Fa-f]{8}$",
						MaxLength: 8,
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

// TunerSetupValidator validates owner setup input for TunerBundle's "tuner"
// library type offline, with no network or DNS calls. The address must be
// one NewLANDeviceBinding could accept; whether a host name resolves to a
// private address is the host's check when it binds the transport.
type TunerSetupValidator struct{}

var _ sdk.LibrarySetupValidator = TunerSetupValidator{}

// ValidateLibrarySetup checks the "tuner" setup fields without echoing any
// submitted value.
func (TunerSetupValidator) ValidateLibrarySetup(_ context.Context, typeID string, input sdk.LibrarySetupInput) []sdk.LibrarySetupRefusal {
	if typeID != tunerLibraryTypeID {
		return []sdk.LibrarySetupRefusal{{Field: sdk.SetupFieldUnknown, Index: -1, Code: sdk.SetupRefusalOption}}
	}
	var refusals []sdk.LibrarySetupRefusal
	refuse := func(field, code string) {
		refusals = append(refusals, sdk.LibrarySetupRefusal{Field: field, Index: -1, Code: code})
	}
	if device, ok := input.Value("device"); !ok || strings.TrimSpace(device.Value) == "" {
		refuse("device", sdk.SetupRefusalRequired)
	} else if !validTunerAddress(device.Value) {
		refuse("device", sdk.SetupRefusalInvalidURL)
	}
	if id, ok := input.Value("device-id"); !ok || strings.TrimSpace(id.Value) == "" {
		refuse("device-id", sdk.SetupRefusalRequired)
	} else if !validHDHomeRunDeviceID(id.Value) {
		refuse("device-id", sdk.SetupRefusalPattern)
	}
	return refusals
}

// validTunerAddress accepts what canonicalLANEndpoint accepts and, for an IP
// literal, only the private unicast range NewLANDeviceBinding pins.
func validTunerAddress(raw string) bool {
	u, err := canonicalLANEndpoint(raw)
	if err != nil {
		return false
	}
	addr, err := netip.ParseAddr(u.Hostname())
	if err != nil {
		return true
	}
	addr = addr.Unmap()
	return addr.IsPrivate() && !addr.IsLoopback() && !addr.IsLinkLocalUnicast()
}
