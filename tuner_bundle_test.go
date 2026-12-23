package livetv_test

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	livetv "github.com/beamfall/plugin-livetv"
	sdk "github.com/beamfall/plugin-sdk"
	sdktest "github.com/beamfall/plugin-sdk/sdktest"
)

func TestTunerBundleConformance(t *testing.T) {
	sdktest.RunBundleConformance(t, livetv.TunerBundle())
}

func TestTunerBundleValidates(t *testing.T) {
	if err := sdk.ValidateBundle(livetv.TunerBundle()); err != nil {
		t.Fatalf("ValidateBundle: %v", err)
	}
}

func TestTunerBundleFileManagementNonStorageBacked(t *testing.T) {
	b := livetv.TunerBundle()
	if err := sdk.ValidateBundle(b); err != nil {
		t.Fatalf("ValidateBundle: %v", err)
	}
	if b.FileManagement == nil {
		t.Fatal("TunerBundle().FileManagement is nil, want non-nil FileManagementSpec")
	}
	if b.FileManagement.StorageBacked {
		t.Fatal("TunerBundle().FileManagement.StorageBacked = true, want false")
	}
}

// TestTunerBundleIsStoreSafe is the ADR-0244 D6 store path: the tuner bundle
// is a separate plugin ID that declares no store sensitivity, so store
// builds can show its Libraries while the playlist bundle stays suppressed.
func TestTunerBundleIsStoreSafe(t *testing.T) {
	b := livetv.TunerBundle()
	if b.ID != livetv.TunerID {
		t.Fatalf("TunerBundle().ID = %q, want %q", b.ID, livetv.TunerID)
	}
	if b.ID == livetv.ID {
		t.Fatalf("TunerBundle().ID = %q shares the store-suppressed bundle's ID", b.ID)
	}
	if b.StoreSensitivity != "" {
		t.Fatalf("TunerBundle().StoreSensitivity = %q, want none", b.StoreSensitivity)
	}
	if !slices.Contains(b.FeatureEligibility, sdk.FeatureLiveSource) {
		t.Fatalf("FeatureEligibility = %v, want %q", b.FeatureEligibility, sdk.FeatureLiveSource)
	}
	if main := livetv.Bundle(); b.Version != main.Version || b.SDKFloor != main.SDKFloor || b.SDKCeiling != main.SDKCeiling {
		t.Fatalf("TunerBundle() version/SDK range = %s %s..%s, want the module's %s %s..%s",
			b.Version, b.SDKFloor, b.SDKCeiling, main.Version, main.SDKFloor, main.SDKCeiling)
	}
}

// TestTunerBundleDisplaySurfacesNameNoAcquisitionSource scans every string
// the bundle declares (labels, descriptions, section titles, IDs) for the
// playlist-provider vocabulary store builds must not carry.
func TestTunerBundleDisplaySurfacesNameNoAcquisitionSource(t *testing.T) {
	raw, err := json.Marshal(livetv.TunerBundle())
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ToLower(string(raw))
	for _, banned := range []string{"iptv", "m3u", "xtream", "playlist", "provider account"} {
		if strings.Contains(text, banned) {
			t.Errorf("TunerBundle() declares %q in a display surface", banned)
		}
	}
}

func TestTunerBundleDeclaresTunerLibraryType(t *testing.T) {
	b := livetv.TunerBundle()
	if len(b.LibraryTypes) != 1 {
		t.Fatalf("len(LibraryTypes) = %d, want 1", len(b.LibraryTypes))
	}
	spec, ok := sdk.LibraryTypeByID(b, "tuner")
	if !ok {
		t.Fatal(`LibraryTypeByID(b, "tuner") = _, false; want true`)
	}
	if spec.Setup.Kind != sdk.LibrarySetupProvider {
		t.Errorf("spec.Setup.Kind = %q, want %q", spec.Setup.Kind, sdk.LibrarySetupProvider)
	}
	if wantFolders := (sdk.LibraryFolderRange{Min: 0, Max: 0}); spec.Setup.Folders != wantFolders {
		t.Errorf("spec.Setup.Folders = %+v, want %+v", spec.Setup.Folders, wantFolders)
	}
	var got []string
	for _, f := range spec.Setup.Fields {
		if !f.Required {
			t.Errorf("field %q is optional, want required", f.Name)
		}
		got = append(got, f.Name+":"+f.Type)
	}
	if want := []string{"device:" + sdk.SetupFieldURL, "device-id:" + sdk.SetupFieldText}; !slices.Equal(got, want) {
		t.Errorf("setup fields = %v, want %v", got, want)
	}
}

func TestTunerSetupValidator(t *testing.T) {
	device := sdk.LibrarySetupValue{Name: "device", Value: "http://192.168.1.20"}
	deviceID := sdk.LibrarySetupValue{Name: "device-id", Value: "1050a1b2"}
	tests := []struct {
		name   string
		typeID string
		values []sdk.LibrarySetupValue
		want   []sdk.LibrarySetupRefusal
	}{
		{name: "valid", typeID: "tuner", values: []sdk.LibrarySetupValue{device, deviceID}},
		{name: "valid host name and root path", typeID: "tuner", values: []sdk.LibrarySetupValue{
			{Name: "device", Value: "http://hdhomerun.local/"}, deviceID,
		}},
		{name: "playlist type is not this bundle's", typeID: "live", values: []sdk.LibrarySetupValue{device, deviceID},
			want: []sdk.LibrarySetupRefusal{{Field: sdk.SetupFieldUnknown, Index: -1, Code: sdk.SetupRefusalOption}}},
		{name: "missing both", typeID: "tuner", want: []sdk.LibrarySetupRefusal{
			{Field: "device", Index: -1, Code: sdk.SetupRefusalRequired},
			{Field: "device-id", Index: -1, Code: sdk.SetupRefusalRequired},
		}},
		{name: "credentials and query", typeID: "tuner", values: []sdk.LibrarySetupValue{
			{Name: "device", Value: "http://user:pass@192.168.1.20/?x=1"}, deviceID,
		}, want: []sdk.LibrarySetupRefusal{{Field: "device", Index: -1, Code: sdk.SetupRefusalInvalidURL}}},
		{name: "rtsp scheme", typeID: "tuner", values: []sdk.LibrarySetupValue{
			{Name: "device", Value: "rtsp://192.168.1.20"}, deviceID,
		}, want: []sdk.LibrarySetupRefusal{{Field: "device", Index: -1, Code: sdk.SetupRefusalInvalidURL}}},
		{name: "public literal", typeID: "tuner", values: []sdk.LibrarySetupValue{
			{Name: "device", Value: "http://8.8.8.8"}, deviceID,
		}, want: []sdk.LibrarySetupRefusal{{Field: "device", Index: -1, Code: sdk.SetupRefusalInvalidURL}}},
		{name: "loopback literal", typeID: "tuner", values: []sdk.LibrarySetupValue{
			{Name: "device", Value: "http://127.0.0.1:5004"}, deviceID,
		}, want: []sdk.LibrarySetupRefusal{{Field: "device", Index: -1, Code: sdk.SetupRefusalInvalidURL}}},
		{name: "device id shape", typeID: "tuner", values: []sdk.LibrarySetupValue{
			device, {Name: "device-id", Value: "1050A1B"},
		}, want: []sdk.LibrarySetupRefusal{{Field: "device-id", Index: -1, Code: sdk.SetupRefusalPattern}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := livetv.TunerSetupValidator{}.ValidateLibrarySetup(context.Background(), tt.typeID,
				sdk.LibrarySetupInput{Values: tt.values})
			if !slices.Equal(got, tt.want) {
				t.Fatalf("refusals = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// The playlist bundle's validator must keep refusing the tuner type, so a
// tuner Library cannot be validated against the store-suppressed bundle.
func TestPlaylistSetupValidatorRefusesTunerType(t *testing.T) {
	got := livetv.SetupValidator{}.ValidateLibrarySetup(context.Background(), "tuner", sdk.LibrarySetupInput{})
	want := []sdk.LibrarySetupRefusal{{Field: sdk.SetupFieldUnknown, Index: -1, Code: sdk.SetupRefusalOption}}
	if !slices.Equal(got, want) {
		t.Fatalf("refusals = %+v, want %+v", got, want)
	}
}

func TestTunerBundleCertificationScale(t *testing.T) {
	tuner := livetv.TunerBundle()
	main := livetv.Bundle()
	if !slices.Equal(tuner.CertificationScale, main.CertificationScale) || len(tuner.CertificationScale) == 0 {
		t.Fatalf("TunerBundle().CertificationScale = %v, want non-empty %v", tuner.CertificationScale, main.CertificationScale)
	}
	if len(tuner.MediaFields) != 1 || tuner.MediaFields[0].Name != "certification" || tuner.MediaFields[0].Type != "text" {
		t.Fatalf("TunerBundle().MediaFields = %+v, want certification text field", tuner.MediaFields)
	}
	if !maps.Equal(tuner.MediaFields[0].Label, main.MediaFields[0].Label) {
		t.Fatalf("MediaFields[0].Label = %+v, want %+v", tuner.MediaFields[0].Label, main.MediaFields[0].Label)
	}
}

func TestTunerBundleHomeRowsAndMediaSubtitle(t *testing.T) {
	tuner := livetv.TunerBundle()
	if len(tuner.HomeRows) != 2 {
		t.Fatalf("len(TunerBundle().HomeRows) = %d, want 2", len(tuner.HomeRows))
	}
	suggested := 0
	for i, row := range tuner.HomeRows {
		if row.Kind != "shelf" || !row.Suggested {
			t.Errorf("TunerBundle().HomeRows[%d] = %+v, want kind=shelf suggested=true", i, row)
		}
		if row.Suggested {
			suggested++
		}
	}
	if suggested > sdk.MaxSuggestedHomeRows {
		t.Fatalf("suggested home rows = %d, want <= %d", suggested, sdk.MaxSuggestedHomeRows)
	}
	if got := sdk.RenderMediaSubtitle(tuner.MediaSubtitle, "en", func(name string) (string, bool) {
		if name == "certification" {
			return "TV-PG", true
		}
		return "", false
	}); got != "TV-PG" {
		t.Fatalf("RenderMediaSubtitle(present) = %q, want %q", got, "TV-PG")
	}
}
