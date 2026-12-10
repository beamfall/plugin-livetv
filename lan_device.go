package livetv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxLANDeviceEndpointBytes = 2048

// LANDeviceTransport is an owner-approved, device-bound network capability.
// Core constructs one only after its owner setup flow has pinned endpoint to
// one private address. The implementation must connect to PinnedAddress on
// every request, send the configured HTTP Host, and refuse proxies,
// redirects, DNS re-resolution and connection reuse across bindings.
//
// This deliberately differs from Fetcher: Fetcher remains public-address-only.
// A plugin cannot turn an arbitrary URL into a LAN grant; it can only request
// one relative API path from the already-bound capability it was given.
type LANDeviceTransport interface {
	Binding() LANDeviceBinding
	FetchDeviceDocument(ctx context.Context, path string, maxBytes int64) (LANDeviceDocument, error)
}

// LANDeviceBinding describes the non-secret parts of a host-owned grant. Its
// formatter and JSON representation still redact the configured endpoint and
// pinned address so diagnostics cannot become a LAN inventory.
type LANDeviceBinding struct {
	endpoint      *url.URL
	pinnedAddress netip.Addr
}

// NewLANDeviceBinding validates the endpoint and address a trusted host has
// pinned for a LAN grant. It does not perform discovery and is not itself a
// network capability.
func NewLANDeviceBinding(rawEndpoint string, pinnedAddress netip.Addr) (LANDeviceBinding, error) {
	endpoint, err := canonicalDeviceEndpoint(rawEndpoint)
	if err != nil || !pinnedAddress.IsValid() || !pinnedAddress.IsPrivate() || pinnedAddress.IsLoopback() || pinnedAddress.IsLinkLocalUnicast() {
		return LANDeviceBinding{}, ErrInvalidLANDeviceBinding
	}
	return LANDeviceBinding{endpoint: endpoint, pinnedAddress: pinnedAddress.Unmap()}, nil
}

// ErrInvalidLANDeviceBinding reports an invalid or mismatched host grant.
var ErrInvalidLANDeviceBinding = errors.New("livetv: invalid LAN device binding")

func canonicalDeviceEndpoint(raw string) (*url.URL, error) {
	if raw == "" || len(raw) > maxLANDeviceEndpointBytes || !utf8.ValidString(raw) ||
		strings.ContainsFunc(raw, unicode.IsControl) {
		return nil, ErrInvalidLANDeviceBinding
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, ErrInvalidLANDeviceBinding
	}
	u.Path = ""
	u.RawPath = ""
	return u, nil
}

func (b LANDeviceBinding) valid() bool {
	return b.endpoint != nil && b.pinnedAddress.IsValid() && b.pinnedAddress.IsPrivate() &&
		!b.pinnedAddress.IsLoopback() && !b.pinnedAddress.IsLinkLocalUnicast()
}

func (b LANDeviceBinding) matchesEndpoint(raw string) bool {
	u, err := canonicalDeviceEndpoint(raw)
	return err == nil && b.valid() && sameOrigin(b.endpoint, u)
}

func (b LANDeviceBinding) acceptsReceipt(receipt LANDeviceReceipt, path string) bool {
	if !b.valid() || receipt.Redirected || receipt.PeerAddress.Unmap() != b.pinnedAddress || receipt.FinalURL == nil {
		return false
	}
	want := *b.endpoint
	want.Path = path
	return receipt.FinalURL.String() == want.String()
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

// AllowsStream reports whether raw is the HDHomeRun stream endpoint on this
// binding. The official API uses port 5004 and /auto/ paths. Hostnames may be
// replaced with the already-pinned literal address, but no other host is
// accepted.
func (b LANDeviceBinding) allowsStream(raw string) bool {
	u, err := url.Parse(raw)
	escapedPath := ""
	if u != nil {
		escapedPath = u.EscapedPath()
	}
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		u.Port() != "5004" || !strings.HasPrefix(escapedPath, "/auto/") ||
		strings.Contains(escapedPath, "%") || path.Clean(escapedPath) != escapedPath {
		return false
	}
	hostMatches := strings.EqualFold(u.Hostname(), b.endpoint.Hostname())
	if address, parseErr := netip.ParseAddr(u.Hostname()); parseErr == nil {
		hostMatches = address.Unmap() == b.pinnedAddress
	}
	return b.valid() && hostMatches
}

func (b LANDeviceBinding) String() string {
	return "livetv.LANDeviceBinding{Endpoint: [redacted], PinnedAddress: [redacted]}"
}
func (b LANDeviceBinding) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(b.String())) }
func (b LANDeviceBinding) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Endpoint      string
		PinnedAddress string
	}{redacted, redacted})
}
func (b LANDeviceBinding) LogValue() slog.Value {
	return slog.GroupValue(slog.String("Endpoint", redacted), slog.String("PinnedAddress", redacted))
}

// LANDeviceDocument is a bounded response plus the transport observation the
// plugin independently checks. Body may contain device credentials and must
// never be formatted or logged.
type LANDeviceDocument struct {
	Body    []byte
	Receipt LANDeviceReceipt
}

func (LANDeviceDocument) String() string {
	return "livetv.LANDeviceDocument{Body: [redacted], Receipt: [redacted]}"
}
func (d LANDeviceDocument) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(d.String())) }
func (LANDeviceDocument) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Body    string
		Receipt string
	}{redacted, redacted})
}
func (LANDeviceDocument) LogValue() slog.Value {
	return slog.GroupValue(slog.String("Body", redacted), slog.String("Receipt", redacted))
}

// LANDeviceReceipt proves which connection served a document. The transport
// supplies it from the actual connection, never from response headers.
type LANDeviceReceipt struct {
	FinalURL    *url.URL
	PeerAddress netip.Addr
	Redirected  bool
}

func (LANDeviceReceipt) String() string {
	return "livetv.LANDeviceReceipt{FinalURL: [redacted], PeerAddress: [redacted]}"
}
func (r LANDeviceReceipt) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(r.String())) }
func (LANDeviceReceipt) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		FinalURL    string
		PeerAddress string
	}{redacted, redacted})
}
func (LANDeviceReceipt) LogValue() slog.Value {
	return slog.GroupValue(slog.String("FinalURL", redacted), slog.String("PeerAddress", redacted))
}
