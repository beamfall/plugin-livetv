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
