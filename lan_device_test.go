package livetv

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"
)

func TestLANDeviceBindingRejectsMismatchedIPLiteral(t *testing.T) {
	if _, err := NewLANDeviceBinding("http://192.168.1.10", netip.MustParseAddr("192.168.1.20")); !errors.Is(err, ErrInvalidLANDeviceBinding) {
		t.Fatalf("mismatched IP-literal endpoint error = %v", err)
	}
	if _, err := NewLANDeviceBinding("http://192.168.1.20", netip.MustParseAddr("192.168.1.20")); err != nil {
		t.Fatalf("matching IP-literal endpoint error = %v", err)
	}
	if (LANDeviceBinding{}).allowsStream("http://192.168.1.20:5004/auto/v1") {
		t.Fatal("zero binding allowed a stream")
	}
}

func TestTVHChannelNumberRejectsOverlongNumber(t *testing.T) {
	if _, err := tvhChannelNumber(json.Number("1." + strings.Repeat("0", 64))); !errors.Is(err, ErrTVHeadendResourceLimit) {
		t.Fatalf("overlong number error = %v", err)
	}
}
