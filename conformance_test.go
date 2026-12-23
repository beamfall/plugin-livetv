// Package livetv_test pins the Live TV bundle against the SDK contract vectors.
package livetv_test

import (
	"slices"
	"testing"

	livetv "github.com/beamfall/plugin-livetv"
	sdk "github.com/beamfall/plugin-sdk"
	sdktest "github.com/beamfall/plugin-sdk/sdktest"
)

func TestBundleConformance(t *testing.T) {
	sdktest.RunBundleConformance(t, livetv.Bundle())
}

func TestBundleValidates(t *testing.T) {
	if err := sdk.ValidateBundle(livetv.Bundle()); err != nil {
		t.Fatalf("ValidateBundle: %v", err)
	}
}

func TestBundleFileManagementNonStorageBacked(t *testing.T) {
	b := livetv.Bundle()
	if err := sdk.ValidateBundle(b); err != nil {
		t.Fatalf("ValidateBundle: %v", err)
	}
	if b.FileManagement == nil {
		t.Fatal("Bundle().FileManagement is nil, want non-nil FileManagementSpec")
	}
	if b.FileManagement.StorageBacked {
		t.Fatal("Bundle().FileManagement.StorageBacked = true, want false")
	}
}

// TestBundleIsStoreSuppressed is the App Store floor: removing or changing
// the declared sensitivity would let store-distributed clients render this
// plugin's Libraries.
func TestBundleIsStoreSuppressed(t *testing.T) {
	b := livetv.Bundle()
	if b.ID != livetv.ID {
		t.Fatalf("Bundle().ID = %q, want %q", b.ID, livetv.ID)
	}
	if b.StoreSensitivity != "acquisition-adjacent" {
		t.Fatalf("Bundle().StoreSensitivity = %q, want acquisition-adjacent", b.StoreSensitivity)
	}
}

// TestBundleDeclaresLiveSource keeps the capability core keys the live
// source seam on, and the certification scale a Profile ceiling reads.
func TestBundleDeclaresLiveSource(t *testing.T) {
	b := livetv.Bundle()
	if !slices.Contains(b.FeatureEligibility, sdk.FeatureLiveSource) {
		t.Fatalf("FeatureEligibility = %v, want %q", b.FeatureEligibility, sdk.FeatureLiveSource)
	}
	if !slices.Contains(b.CertificationScale, "TV-MA") || !slices.Contains(b.CertificationScale, "PG-13") {
		t.Fatalf("CertificationScale = %v, want TV and film ratings", b.CertificationScale)
	}
}

func TestBundleDeclaresLibraryTypes(t *testing.T) {
	b := livetv.Bundle()
	if err := sdk.ValidateBundle(b); err != nil {
		t.Fatalf("ValidateBundle: %v", err)
	}
	spec, ok := sdk.LibraryTypeByID(b, "live")
	if !ok {
		t.Fatal(`LibraryTypeByID(b, "live") = _, false; want true`)
	}
	if spec.Group != sdk.LibraryGroupRemote {
		t.Errorf("spec.Group = %q, want %q", spec.Group, sdk.LibraryGroupRemote)
	}
	if spec.Setup.Kind != sdk.LibrarySetupProvider {
		t.Errorf("spec.Setup.Kind = %q, want %q", spec.Setup.Kind, sdk.LibrarySetupProvider)
	}
	if wantFolders := (sdk.LibraryFolderRange{Min: 0, Max: 0}); spec.Setup.Folders != wantFolders {
		t.Errorf("spec.Setup.Folders = %+v, want %+v", spec.Setup.Folders, wantFolders)
	}
	wantFields := []struct {
		name     string
		typ      string
		required bool
		secret   bool
		advanced bool
		maxItems int
	}{
		{name: "playlist", typ: sdk.SetupFieldURL, required: true, secret: true},
		{name: "guide", typ: sdk.SetupFieldURL, secret: true},
		{name: "headers", typ: sdk.SetupFieldHeaderList, secret: true, advanced: true},
		{name: "groups", typ: sdk.SetupFieldTextList, advanced: true, maxItems: 64},
	}
	if len(spec.Setup.Fields) != len(wantFields) {
		t.Fatalf("len(spec.Setup.Fields) = %d, want %d", len(spec.Setup.Fields), len(wantFields))
	}
	for i, want := range wantFields {
		got := spec.Setup.Fields[i]
		if got.Name != want.name || got.Type != want.typ || got.Required != want.required ||
			got.IsSecret() != want.secret || got.Advanced != want.advanced || got.MaxItems != want.maxItems {
			t.Errorf("field[%d] = %+v (IsSecret=%v), want %+v", i, got, got.IsSecret(), want)
		}
	}
}

func TestBundleHomeRowsAndMediaSubtitle(t *testing.T) {
	b := livetv.Bundle()
	if len(b.HomeRows) != 2 {
		t.Fatalf("len(HomeRows) = %d, want 2", len(b.HomeRows))
	}
	wantRows := []struct {
		id         string
		sourceKind string
	}{
		{id: "recent-channels", sourceKind: "recently-played"},
		{id: "all-channels", sourceKind: "all-items"},
	}
	suggested := 0
	for i, want := range wantRows {
		got := b.HomeRows[i]
		if got.ID != want.id || got.Source.Kind != want.sourceKind || got.Kind != "shelf" || !got.Suggested {
			t.Errorf("HomeRows[%d] = %+v, want id=%q source=%q kind=shelf suggested=true", i, got, want.id, want.sourceKind)
		}
		if got.Suggested {
			suggested++
		}
	}
	if suggested > sdk.MaxSuggestedHomeRows {
		t.Fatalf("suggested home rows = %d, want <= %d", suggested, sdk.MaxSuggestedHomeRows)
	}

	if got := sdk.RenderMediaSubtitle(b.MediaSubtitle, "en", func(name string) (string, bool) {
		if name == "certification" {
			return "TV-14", true
		}
		return "", false
	}); got != "TV-14" {
		t.Fatalf("RenderMediaSubtitle(present) = %q, want %q", got, "TV-14")
	}
	if got := sdk.RenderMediaSubtitle(b.MediaSubtitle, "en", func(string) (string, bool) {
		return "", false
	}); got != "" {
		t.Fatalf("RenderMediaSubtitle(missing) = %q, want empty", got)
	}
}
