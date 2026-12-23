package livetv

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	sdk "github.com/beamfall/plugin-sdk"
)

const (
	MaxHDHomeRunDiscoverBytes = 64 << 10
	MaxHDHomeRunStatusBytes   = 64 << 10
	MaxHDHomeRunLineupBytes   = 4 << 20
	MaxHDHomeRunTuners        = 32
	MaxHDHomeRunStatusSources = 32
	HDHomeRunRequestTimeout   = 5 * time.Second
	maxHDHomeRunRequests      = 2
	maxHDHomeRunInflight      = 16
)

var (
	ErrInvalidHDHomeRunConfig = errors.New("livetv: invalid HDHomeRun configuration")
	ErrHDHomeRunIdentity      = errors.New("livetv: HDHomeRun device identity changed")
	ErrHDHomeRunResourceLimit = errors.New("livetv: HDHomeRun resource limit exceeded")
	// ErrLANDeviceStreamUnsupported keeps the connector fail-closed until Core
	// enrolls a PeerBindingID into the host-bound LANDeviceTransport and opens
	// bound sdk.LiveOrigin values (PeerBindingID + RequestTarget) through that
	// same binding rather than re-resolving a URL.
	ErrLANDeviceStreamUnsupported = errors.New("livetv: device-bound stream transport is not available")
)

// HDHomeRunConfig names the owner-configured endpoint and the DeviceID the
// owner confirmed during setup. Both are redacted from every formatter.
type HDHomeRunConfig struct {
	DeviceEndpoint string
	DeviceID       string
}

func (c HDHomeRunConfig) String() string {
	return "livetv.HDHomeRunConfig{DeviceEndpoint: [redacted], DeviceID: [redacted]}"
}
func (c HDHomeRunConfig) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(c.String())) }
func (c HDHomeRunConfig) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		DeviceEndpoint string
		DeviceID       string
	}{redacted, redacted})
}
func (c HDHomeRunConfig) LogValue() slog.Value {
	return slog.GroupValue(slog.String("DeviceEndpoint", redacted), slog.String("DeviceID", redacted))
}

// LANDeviceStatus is the provider-neutral health projection exposed by LAN
// connectors. It intentionally contains no endpoint, address or device auth.
type LANDeviceStatus struct {
	Online         bool
	ScanInProgress bool
	ScanPossible   bool
	Source         string
	TunerCount     int
}

// LANDeviceProvider is the optional capability Core #239 can discover in
// addition to sdk.LiveSourceProvider.
type LANDeviceProvider interface {
	sdk.LiveSourceProvider
	DeviceStatus(context.Context) (LANDeviceStatus, error)
}

// HDHomeRunProvider implements the official discover.json, lineup_status.json
// and lineup.json HTTP APIs without opening a socket itself.
type HDHomeRunProvider struct {
	cfg       HDHomeRunConfig
	transport LANDeviceTransport
	binding   LANDeviceBinding
	tokens    chan struct{}
	inflight  chan struct{}

	mu          sync.RWMutex
	fingerprint deviceFingerprint
	streams     map[string]string
	tunerCount  int
}

type deviceFingerprint struct {
	deviceID   string
	model      string
	tunerCount int
}

var _ LANDeviceProvider = (*HDHomeRunProvider)(nil)

// Format prevents the transport or cached tune URLs from being printed through
// the provider's unexported fields.
func (p *HDHomeRunProvider) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(f, "livetv.HDHomeRunProvider{Config: %s}", p.cfg.String())
}
func (p *HDHomeRunProvider) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct{ Config HDHomeRunConfig }{p.cfg})
}
func (p *HDHomeRunProvider) LogValue() slog.Value {
	return slog.GroupValue(slog.Any("Config", p.cfg))
}

// NewHDHomeRunProvider returns an unprobed provider. The first operation must
// observe the configured identity through the bound transport before any
// lineup or tune URL is accepted.
func NewHDHomeRunProvider(cfg HDHomeRunConfig, transport LANDeviceTransport) (*HDHomeRunProvider, error) {
	if transport == nil || !validHDHomeRunDeviceID(cfg.DeviceID) {
		return nil, ErrInvalidHDHomeRunConfig
	}
	binding := transport.Binding()
	if !binding.matchesEndpoint(cfg.DeviceEndpoint) {
		return nil, ErrInvalidHDHomeRunConfig
	}
	cfg.DeviceID = strings.ToUpper(cfg.DeviceID)
	return &HDHomeRunProvider{
		cfg: cfg, transport: transport, binding: binding,
		tokens:   make(chan struct{}, maxHDHomeRunRequests),
		inflight: make(chan struct{}, maxHDHomeRunInflight),
		streams:  make(map[string]string),
	}, nil
}

func validHDHomeRunDeviceID(value string) bool {
	if len(value) != 8 {
		return false
	}
	for _, r := range value {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

type hdhrDiscover struct {
	DeviceID    string
	ModelNumber string
	LineupURL   string
	TunerCount  int
}

type hdhrStatus struct {
	ScanInProgress int
	ScanPossible   int
	Source         string
	SourceList     []string
}

type hdhrChannel struct {
	GuideNumber string
	GuideName   string
	URL         string
	DRM         int
}

func (p *HDHomeRunProvider) Lineup(ctx context.Context) ([]sdk.LiveSource, error) {
	discover, err := p.discover(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := p.status(ctx, discover); err != nil {
		return nil, err
	}
	var channels []hdhrChannel
	if err := p.fetchDecoded(ctx, "/lineup.json", MaxHDHomeRunLineupBytes, func(decoder *json.Decoder) (err error) {
		channels, err = decodeBoundedArray[hdhrChannel](decoder, sdk.MaxLineupSources)
		return err
	}); err != nil {
		return nil, err
	}
	sources := make([]sdk.LiveSource, 0, len(channels))
	streams := make(map[string]string, len(channels))
	for _, channel := range channels {
		if channel.DRM != 0 {
			continue
		}
		if !boundedText(channel.GuideNumber, 64) || !boundedText(channel.GuideName, 512) ||
			len(channel.URL) > 2048 || !p.binding.allowsStream(channel.URL) {
			return nil, ErrHDHomeRunResourceLimit
		}
		key := hdhrSourceKey(discover.DeviceID, channel.GuideNumber)
		if _, duplicate := streams[key]; duplicate {
			return nil, ErrHDHomeRunResourceLimit
		}
		source := sdk.LiveSource{Key: key, Number: channel.GuideNumber, Title: channel.GuideName, Locator: key, MaxTunes: discover.TunerCount}
		sources = append(sources, source)
		streams[key] = channel.URL
	}
	if _, err := p.discover(ctx); err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.streams = streams
	p.tunerCount = discover.TunerCount
	p.mu.Unlock()
	return sources, nil
}

func (p *HDHomeRunProvider) Schedule(ctx context.Context, window sdk.ScheduleWindow) ([]sdk.ScheduleSlot, error) {
	if err := window.Validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, nil
}

func (p *HDHomeRunProvider) Resolve(ctx context.Context, locator string) (sdk.LiveOrigin, error) {
	// Re-probe on every tune. A cached lineup must not authorize a replacement
	// device that appeared at the pinned address after the last refresh.
	if _, err := p.discover(ctx); err != nil {
		return sdk.LiveOrigin{}, err
	}
	p.mu.RLock()
	raw, ok := p.streams[locator]
	p.mu.RUnlock()
	if !ok {
		if _, err := p.Lineup(ctx); err != nil {
			return sdk.LiveOrigin{}, err
		}
		p.mu.RLock()
		raw, ok = p.streams[locator]
		p.mu.RUnlock()
	}
	if !ok {
		return sdk.LiveOrigin{}, fmt.Errorf("livetv: %w", sdk.ErrUnknownLocator)
	}
	if !p.binding.allowsStream(raw) {
		return sdk.LiveOrigin{}, ErrInvalidLANDeviceBinding
	}
	// Core coordination dependency: sdk.LiveOrigin supports PeerBindingID +
	// RequestTarget, but LANDeviceTransport does not yet carry a Core-issued
	// PeerBindingID for this binding; remain fail-closed until Core enrolls it.
	return sdk.LiveOrigin{}, ErrLANDeviceStreamUnsupported
}

func (p *HDHomeRunProvider) DeviceStatus(ctx context.Context) (LANDeviceStatus, error) {
	discover, err := p.discover(ctx)
	if err != nil {
		return LANDeviceStatus{}, err
	}
	status, err := p.status(ctx, discover)
	if err != nil {
		return LANDeviceStatus{}, err
	}
	if _, err := p.discover(ctx); err != nil {
		return LANDeviceStatus{}, err
	}
	return LANDeviceStatus{
		Online: true, ScanInProgress: status.ScanInProgress != 0,
		ScanPossible: status.ScanPossible != 0, Source: status.Source,
		TunerCount: discover.TunerCount,
	}, nil
}

func (p *HDHomeRunProvider) discover(ctx context.Context) (hdhrDiscover, error) {
	var discover hdhrDiscover
	if err := p.fetchJSON(ctx, "/discover.json", MaxHDHomeRunDiscoverBytes, &discover); err != nil {
		return hdhrDiscover{}, err
	}
	discover.DeviceID = strings.ToUpper(discover.DeviceID)
	if discover.DeviceID != p.cfg.DeviceID || !boundedText(discover.ModelNumber, 128) ||
		discover.TunerCount < 1 || discover.TunerCount > MaxHDHomeRunTuners || !p.lineupURLAllowed(discover.LineupURL) {
		return hdhrDiscover{}, ErrHDHomeRunIdentity
	}
	fingerprint := deviceFingerprint{
		deviceID: discover.DeviceID, model: discover.ModelNumber, tunerCount: discover.TunerCount,
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fingerprint != (deviceFingerprint{}) && p.fingerprint != fingerprint {
		return hdhrDiscover{}, ErrHDHomeRunIdentity
	}
	p.fingerprint = fingerprint
	return discover, nil
}

func (p *HDHomeRunProvider) lineupURLAllowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, p.binding.endpoint.Scheme) || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || u.EscapedPath() != "/lineup.json" {
		return false
	}
	if strings.EqualFold(u.Scheme, p.binding.endpoint.Scheme) && strings.EqualFold(u.Host, p.binding.endpoint.Host) {
		return true
	}
	address, parseErr := netip.ParseAddr(u.Hostname())
	return parseErr == nil && address.Unmap() == p.binding.pinnedAddress && u.Port() == p.binding.endpoint.Port()
}

func (p *HDHomeRunProvider) status(ctx context.Context, _ hdhrDiscover) (hdhrStatus, error) {
	var status hdhrStatus
	if err := p.fetchJSON(ctx, "/lineup_status.json", MaxHDHomeRunStatusBytes, &status); err != nil {
		return hdhrStatus{}, err
	}
	if !boundedOptionalText(status.Source, 128) || len(status.SourceList) > MaxHDHomeRunStatusSources {
		return hdhrStatus{}, ErrHDHomeRunResourceLimit
	}
	if (status.ScanInProgress != 0 && status.ScanInProgress != 1) ||
		(status.ScanPossible != 0 && status.ScanPossible != 1) {
		return hdhrStatus{}, ErrHDHomeRunResourceLimit
	}
	for _, source := range status.SourceList {
		if !boundedText(source, 128) {
			return hdhrStatus{}, ErrHDHomeRunResourceLimit
		}
	}
	return status, nil
}

func (p *HDHomeRunProvider) fetchJSON(ctx context.Context, path string, maxBytes int64, dst any) error {
	return p.fetchDecoded(ctx, path, maxBytes, func(decoder *json.Decoder) error { return decoder.Decode(dst) })
}

// fetchDecoded fetches one bounded document and hands its decoder to decode.
func (p *HDHomeRunProvider) fetchDecoded(ctx context.Context, path string, maxBytes int64, decode func(*json.Decoder) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case p.inflight <- struct{}{}:
		defer func() { <-p.inflight }()
	default:
		return ErrHDHomeRunResourceLimit
	}
	requestContext, cancel := context.WithTimeout(ctx, HDHomeRunRequestTimeout)
	defer cancel()
	select {
	case p.tokens <- struct{}{}:
		defer func() { <-p.tokens }()
	case <-requestContext.Done():
		return requestContext.Err()
	}
	document, err := p.transport.FetchDeviceDocument(requestContext, LANDeviceRequest{Path: path, MaxBytes: maxBytes})
	if ctxErr := requestContext.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		return errors.New("livetv: HDHomeRun request failed")
	}
	if int64(len(document.Body)) > maxBytes || !p.binding.acceptsReceipt(document.Receipt, path) {
		return ErrInvalidLANDeviceBinding
	}
	decoder := json.NewDecoder(bytes.NewReader(document.Body))
	if err := decode(decoder); err != nil {
		if errors.Is(err, errTooManyArrayItems) {
			return ErrHDHomeRunResourceLimit
		}
		return errors.New("livetv: invalid HDHomeRun response")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("livetv: invalid HDHomeRun response")
	}
	return nil
}

func boundedText(value string, limit int) bool {
	return value != "" && boundedOptionalText(value, limit)
}

func boundedOptionalText(value string, limit int) bool {
	return utf8.ValidString(value) && len(value) <= limit &&
		!strings.ContainsFunc(value, unicode.IsControl)
}

func hdhrSourceKey(deviceID, guideNumber string) string {
	sum := sha256.Sum256([]byte("hdhomerun\x00" + deviceID + "\x00" + guideNumber))
	return "hdhr-" + hex.EncodeToString(sum[:10])
}
