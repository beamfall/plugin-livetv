package livetv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxLANDeviceEndpointBytes = 2048

// LANDeviceTransport is an owner-approved network capability bound by Core to
// one endpoint and private address. Implementations must connect directly to
// PinnedAddress for every request, preserve the configured HTTP Host, disable
// proxies and redirects, and never re-resolve the endpoint or reuse a
// connection from another binding. This does not change Fetcher's public-only
// SSRF policy.
type LANDeviceTransport interface {
	Binding() LANDeviceBinding
	FetchDeviceDocument(context.Context, LANDeviceRequest) (LANDeviceDocument, error)
}

// LANDeviceRequest is one bounded relative request through an existing grant.
// Its formatting redacts the path and header values because either may carry
// ticket or authorization material.
type LANDeviceRequest struct {
	Path     string
	Headers  map[string]string
	MaxBytes int64
}

const (
	maxLANRequestHeaders    = 16
	maxLANRequestHeaderName = 128
)

func lanRequestHeaderNames(headers map[string]string) []string {
	names := make([]string, 0, min(len(headers), maxLANRequestHeaders))
	for name := range headers {
		if len(names) == maxLANRequestHeaders || name == "" || len(name) > maxLANRequestHeaderName ||
			strings.ContainsFunc(name, unicode.IsControl) {
			return []string{"[invalid]"}
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (r LANDeviceRequest) String() string {
	return fmt.Sprintf("livetv.LANDeviceRequest{Path: [redacted], Headers: %v, MaxBytes: %d}", lanRequestHeaderNames(r.Headers), r.MaxBytes)
}
func (r LANDeviceRequest) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(r.String())) }
func (r LANDeviceRequest) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Path     string
		Headers  []string
		MaxBytes int64
	}{redacted, lanRequestHeaderNames(r.Headers), r.MaxBytes})
}
func (r LANDeviceRequest) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("Path", redacted), slog.Any("Headers", lanRequestHeaderNames(r.Headers)),
		slog.Int64("MaxBytes", r.MaxBytes))
}

// LANDeviceBinding is the redacted description of the host-owned grant.
type LANDeviceBinding struct {
	endpoint      *url.URL
	pinnedAddress netip.Addr
}

// ErrInvalidLANDeviceBinding reports a malformed or mismatched grant without
// exposing its endpoint or address.
var ErrInvalidLANDeviceBinding = errors.New("livetv: invalid LAN device binding")

// NewLANDeviceBinding validates a binding created by the trusted host. The
// endpoint may include a backend's configured HTTP root but no credentials.
func NewLANDeviceBinding(rawEndpoint string, pinnedAddress netip.Addr) (LANDeviceBinding, error) {
	endpoint, err := canonicalLANEndpoint(rawEndpoint)
	address := pinnedAddress.Unmap()
	if err != nil || !address.IsValid() || !address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() {
		return LANDeviceBinding{}, ErrInvalidLANDeviceBinding
	}
	// An IP-literal endpoint must name the pinned address, so the Host header
	// and the connected peer cannot disagree.
	if literal, parseErr := netip.ParseAddr(endpoint.Hostname()); parseErr == nil && literal.Unmap() != address {
		return LANDeviceBinding{}, ErrInvalidLANDeviceBinding
	}
	return LANDeviceBinding{endpoint: endpoint, pinnedAddress: address}, nil
}

func canonicalLANEndpoint(raw string) (*url.URL, error) {
	if raw == "" || len(raw) > maxLANDeviceEndpointBytes || !utf8.ValidString(raw) ||
		strings.ContainsFunc(raw, unicode.IsControl) {
		return nil, ErrInvalidLANDeviceBinding
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(u.Path) > 256 ||
		strings.Contains(u.EscapedPath(), "%") {
		return nil, ErrInvalidLANDeviceBinding
	}
	normalizedPath := strings.TrimSuffix(u.Path, "/")
	if normalizedPath != "" && path.Clean(u.Path) != normalizedPath {
		return nil, ErrInvalidLANDeviceBinding
	}
	u.Path = normalizedPath
	u.RawPath = ""
	return u, nil
}

func (b LANDeviceBinding) valid() bool {
	return b.endpoint != nil && b.pinnedAddress.IsValid() && b.pinnedAddress.IsPrivate() &&
		!b.pinnedAddress.IsLoopback() && !b.pinnedAddress.IsLinkLocalUnicast()
}

func (b LANDeviceBinding) matchesEndpoint(raw string) bool {
	u, err := canonicalLANEndpoint(raw)
	return err == nil && b.valid() && strings.EqualFold(u.Scheme, b.endpoint.Scheme) &&
		strings.EqualFold(u.Host, b.endpoint.Host) && u.Path == b.endpoint.Path
}

func (b LANDeviceBinding) acceptsReceipt(receipt LANDeviceReceipt, requestPath string) bool {
	if !b.valid() || receipt.Redirected || receipt.PeerAddress.Unmap() != b.pinnedAddress || receipt.FinalURL == nil {
		return false
	}
	relative, err := url.ParseRequestURI(requestPath)
	if err != nil || relative.IsAbs() || relative.Host != "" || !strings.HasPrefix(relative.Path, "/") ||
		strings.HasPrefix(relative.Path, "//") || strings.Contains(relative.EscapedPath(), "%") ||
		path.Clean(relative.Path) != relative.Path {
		return false
	}
	want := *b.endpoint
	want.Path = b.endpoint.Path + relative.Path
	want.RawQuery = relative.RawQuery
	return receipt.FinalURL.String() == want.String()
}

// allowsStream recognizes only the official HDHomeRun port and /auto/ path on
// the endpoint host or its already-pinned literal address. Resolve still fails
// unsupported until Core carries the binding through the actual stream open.
func (b LANDeviceBinding) allowsStream(raw string) bool {
	if !b.valid() {
		return false
	}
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
	return hostMatches
}

func (b LANDeviceBinding) String() string {
	return "livetv.LANDeviceBinding{Endpoint: [redacted], PinnedAddress: [redacted]}"
}
func (b LANDeviceBinding) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(b.String())) }
func (LANDeviceBinding) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct{ Endpoint, PinnedAddress string }{redacted, redacted})
}
func (LANDeviceBinding) LogValue() slog.Value {
	return slog.GroupValue(slog.String("Endpoint", redacted), slog.String("PinnedAddress", redacted))
}

// LANDeviceDocument contains potentially secret response bytes and therefore
// redacts itself under every supported diagnostic representation.
type LANDeviceDocument struct {
	Body    []byte
	Receipt LANDeviceReceipt
}

func (LANDeviceDocument) String() string {
	return "livetv.LANDeviceDocument{Body: [redacted], Receipt: [redacted]}"
}
func (d LANDeviceDocument) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(d.String())) }
func (LANDeviceDocument) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct{ Body, Receipt string }{redacted, redacted})
}
func (LANDeviceDocument) LogValue() slog.Value {
	return slog.GroupValue(slog.String("Body", redacted), slog.String("Receipt", redacted))
}

// LANDeviceReceipt is populated from the actual connection, not response
// headers. Its LAN coordinates are always redacted.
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
	return json.Marshal(struct{ FinalURL, PeerAddress string }{redacted, redacted})
}
func (LANDeviceReceipt) LogValue() slog.Value {
	return slog.GroupValue(slog.String("FinalURL", redacted), slog.String("PeerAddress", redacted))
}

func validSecretText(value string, maxBytes int) bool {
	return value != "" && len(value) <= maxBytes && utf8.ValidString(value) &&
		!strings.ContainsFunc(value, unicode.IsControl)
}

func cloneHeaders(headers map[string]string) map[string]string { return maps.Clone(headers) }
