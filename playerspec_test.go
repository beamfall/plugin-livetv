package livetv_test

import (
	"encoding/json"
	"reflect"
	"testing"

	livetv "github.com/beamfall/plugin-livetv"
	sdk "github.com/beamfall/plugin-sdk"
)

// TestBundlePlayerSpecs pins the Player Specs the bundle declares
// (ADR-0246) and requires them to validate with no diagnostics at all,
// warnings included, against the bundle's own kinds, classes and actions.
func TestBundlePlayerSpecs(t *testing.T) {
	b := livetv.Bundle()
	ctx := sdk.PlayerSpecContext{MediaClasses: b.MediaClasses}
	for _, kind := range b.EntityKinds {
		ctx.EntityKinds = append(ctx.EntityKinds, kind.Name)
	}
	for _, action := range b.Actions {
		ctx.Actions = append(ctx.Actions, action.ID)
	}
	raws := make([]json.RawMessage, 0, len(b.PlayerSpecs))
	for _, spec := range b.PlayerSpecs {
		if spec.SchemaVersion != sdk.PlayerSpecSchemaVersion {
			t.Errorf("spec %q schemaVersion = %d, want %d", spec.ID, spec.SchemaVersion, sdk.PlayerSpecSchemaVersion)
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			t.Fatalf("marshal spec %q: %v", spec.ID, err)
		}
		raws = append(raws, raw)
	}
	accepted, diags := sdk.ValidatePlayerSpecs(raws, ctx)
	if len(diags) != 0 {
		t.Fatalf("ValidatePlayerSpecs diagnostics = %+v, want none", diags)
	}
	if want := []string{"channel"}; !reflect.DeepEqual(accepted, want) {
		t.Fatalf("accepted Player Specs = %v, want %v", accepted, want)
	}
}
