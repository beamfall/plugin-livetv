package livetv

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	sdk "github.com/beamfall/plugin-sdk"
)

const (
	MaxTVHeadendServerInfoBytes  = 64 << 10
	MaxTVHeadendChannelGridBytes = 4 << 20
	MaxTVHeadendCapabilities     = 256
	MaxTVHeadendTuneLimit        = 64
	TVHeadendRequestTimeout      = 5 * time.Second
	maxTVHeadendRequests         = 2
	maxTVHeadendInflight         = 16
)

var (
	ErrInvalidTVHeadendConfig = errors.New("livetv: invalid TVHeadend configuration")
	ErrTVHeadendIdentity      = errors.New("livetv: TVHeadend server identity changed")
	ErrTVHeadendResourceLimit = errors.New("livetv: TVHeadend resource limit exceeded")
)

// TVHeadendConfig is one owner-confirmed server. Endpoint, credentials and the
// server fingerprint are all redacted under supported diagnostic formats.
type TVHeadendConfig struct {
	Endpoint       string
	Username       string
	Password       string
	ServerIdentity string
	MaxTunes       int
}

func (c TVHeadendConfig) String() string {
	return fmt.Sprintf("livetv.TVHeadendConfig{Endpoint: [redacted], Username: [redacted], Password: [redacted], ServerIdentity: [redacted], MaxTunes: %d}", c.MaxTunes)
}
func (c TVHeadendConfig) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(c.String())) }
func (c TVHeadendConfig) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Endpoint, Username, Password, ServerIdentity string
		MaxTunes                                     int
	}{redacted, redacted, redacted, redacted, c.MaxTunes})
}
func (c TVHeadendConfig) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("Endpoint", redacted), slog.String("Username", redacted),
		slog.String("Password", redacted), slog.String("ServerIdentity", redacted),
		slog.Int("MaxTunes", c.MaxTunes))
}

// TVHeadendProvider implements the documented JSON metadata API. It does not
// request a streaming ticket while the SDK cannot preserve the LAN grant.
type TVHeadendProvider struct {
	cfg           TVHeadendConfig
	transport     LANDeviceTransport
	binding       LANDeviceBinding
	authorization string
	tokens        chan struct{}
	inflight      chan struct{}

	mu       sync.RWMutex
	channels map[string]string
}

var _ LANDeviceProvider = (*TVHeadendProvider)(nil)

func (p *TVHeadendProvider) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(f, "livetv.TVHeadendProvider{Config: %s}", p.cfg.String())
}
func (p *TVHeadendProvider) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct{ Config TVHeadendConfig }{p.cfg})
}
func (p *TVHeadendProvider) LogValue() slog.Value {
	return slog.GroupValue(slog.Any("Config", p.cfg))
}

// NewTVHeadendProvider validates but does not probe cfg.
func NewTVHeadendProvider(cfg TVHeadendConfig, transport LANDeviceTransport) (*TVHeadendProvider, error) {
	if transport == nil || !validTVHeadendConfig(cfg) {
		return nil, ErrInvalidTVHeadendConfig
	}
	binding := transport.Binding()
	if !binding.matchesEndpoint(cfg.Endpoint) {
		return nil, ErrInvalidTVHeadendConfig
	}
	cfg.ServerIdentity = strings.ToLower(cfg.ServerIdentity)
	credential := base64.StdEncoding.EncodeToString([]byte(cfg.Username + ":" + cfg.Password))
	return &TVHeadendProvider{
		cfg: cfg, transport: transport, binding: binding,
		authorization: "Basic " + credential,
		tokens:        make(chan struct{}, maxTVHeadendRequests), channels: make(map[string]string),
		inflight: make(chan struct{}, maxTVHeadendInflight),
	}, nil
}

func validTVHeadendConfig(cfg TVHeadendConfig) bool {
	if !validSecretText(cfg.Username, 256) || strings.ContainsAny(cfg.Username, ":\r\n") ||
		!validSecretText(cfg.Password, 1024) || cfg.MaxTunes < 1 || cfg.MaxTunes > MaxTVHeadendTuneLimit ||
		len(cfg.ServerIdentity) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(cfg.ServerIdentity)
	return err == nil
}

type tvhServerInfo struct {
	SoftwareVersion string   `json:"sw_version"`
	APIVersion      int      `json:"api_version"`
	Name            string   `json:"name"`
	WebRoot         string   `json:"webroot"`
	Capabilities    []string `json:"capabilities"`
}

type tvhChannelGrid struct {
	Entries []tvhChannel `json:"entries"`
	Total   int          `json:"total"`
}

// decodeTVHChannelGrid reads the grid object, streaming "entries" so at most
// MaxLineupSources+1 channels are ever decoded.
func decodeTVHChannelGrid(decoder *json.Decoder, grid *tvhChannelGrid) error {
	if token, err := decoder.Token(); err != nil {
		return err
	} else if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return errors.New("livetv: expected a JSON object")
	}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		key, _ := token.(string)
		switch key {
		case "entries":
			entries, err := decodeBoundedArray[tvhChannel](decoder, sdk.MaxLineupSources)
			if err != nil {
				return err
			}
			grid.Entries = entries
		case "total":
			if err := decoder.Decode(&grid.Total); err != nil {
				return err
			}
		default:
			var skip json.RawMessage
			if err := decoder.Decode(&skip); err != nil {
				return err
			}
		}
	}
	_, err := decoder.Token()
	return err
}

type tvhChannel struct {
	UUID    string      `json:"uuid"`
	Enabled bool        `json:"enabled"`
	Name    string      `json:"name"`
	Number  json.Number `json:"number"`
}

// TVHeadendServerIdentity computes the owner-confirmed server fingerprint from
// the documented serverinfo fields. Software upgrades intentionally require
// reconfirmation rather than silently weakening replacement detection.
func TVHeadendServerIdentity(name, softwareVersion, webRoot string, apiVersion int) (string, error) {
	canonicalRoot, ok := canonicalTVHWebRoot(webRoot)
	if name != "Tvheadend" || !boundedTVHText(softwareVersion, 256) || !ok ||
		apiVersion < 1 || apiVersion > 10_000 {
		return "", ErrTVHeadendIdentity
	}
	sum := sha256.Sum256([]byte(name + "\x00" + softwareVersion + "\x00" + strconv.Itoa(apiVersion) + "\x00" + canonicalRoot))
	return hex.EncodeToString(sum[:]), nil
}

func (p *TVHeadendProvider) Lineup(ctx context.Context) ([]sdk.LiveSource, error) {
	if _, err := p.serverInfo(ctx); err != nil {
		return nil, err
	}
	var grid tvhChannelGrid
	gridPath := "/api/channel/grid?start=0&limit=" + strconv.Itoa(sdk.MaxLineupSources+1)
	if err := p.fetchDecoded(ctx, gridPath, MaxTVHeadendChannelGridBytes, true, func(decoder *json.Decoder) error {
		return decodeTVHChannelGrid(decoder, &grid)
	}); err != nil {
		return nil, err
	}
	if grid.Total < 0 || grid.Total > sdk.MaxLineupSources || len(grid.Entries) != grid.Total || len(grid.Entries) > sdk.MaxLineupSources {
		return nil, ErrTVHeadendResourceLimit
	}
	sources := make([]sdk.LiveSource, 0, len(grid.Entries))
	channels := make(map[string]string, len(grid.Entries))
	for _, channel := range grid.Entries {
		if !channel.Enabled {
			continue
		}
		uuid := strings.ToLower(channel.UUID)
		name := strings.TrimSpace(channel.Name)
		if !validTVHUUID(uuid) || !boundedTVHText(name, 512) {
			return nil, ErrTVHeadendResourceLimit
		}
		number, err := tvhChannelNumber(channel.Number)
		if err != nil {
			return nil, ErrTVHeadendResourceLimit
		}
		key := tvhSourceKey(p.cfg.ServerIdentity, uuid)
		if _, duplicate := channels[key]; duplicate {
			return nil, ErrTVHeadendResourceLimit
		}
		sources = append(sources, sdk.LiveSource{
			Key: key, Number: number, Title: name, Locator: key, MaxTunes: p.cfg.MaxTunes,
		})
		channels[key] = uuid
	}
	if _, err := p.serverInfo(ctx); err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.channels = channels
	p.mu.Unlock()
	return sources, nil
}

func (p *TVHeadendProvider) Schedule(ctx context.Context, window sdk.ScheduleWindow) ([]sdk.ScheduleSlot, error) {
	if err := window.Validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, nil
}

func (p *TVHeadendProvider) Resolve(ctx context.Context, locator string) (sdk.LiveOrigin, error) {
	if _, err := p.serverInfo(ctx); err != nil {
		return sdk.LiveOrigin{}, err
	}
	p.mu.RLock()
	_, ok := p.channels[locator]
	p.mu.RUnlock()
	if !ok {
		if _, err := p.Lineup(ctx); err != nil {
			return sdk.LiveOrigin{}, err
		}
		p.mu.RLock()
		_, ok = p.channels[locator]
		p.mu.RUnlock()
	}
	if !ok {
		return sdk.LiveOrigin{}, fmt.Errorf("livetv: %w", sdk.ErrUnknownLocator)
	}
	if _, err := p.serverInfo(ctx); err != nil {
		return sdk.LiveOrigin{}, err
	}
	// Core coordination dependency: sdk.LiveOrigin supports PeerBindingID +
	// RequestTarget, but LANDeviceTransport does not yet carry a Core-issued
	// PeerBindingID for this binding; remain fail-closed until Core enrolls it.
	return sdk.LiveOrigin{}, ErrLANDeviceStreamUnsupported
}

func (p *TVHeadendProvider) DeviceStatus(ctx context.Context) (LANDeviceStatus, error) {
	info, err := p.serverInfo(ctx)
	if err != nil {
		return LANDeviceStatus{}, err
	}
	if _, err := p.serverInfo(ctx); err != nil {
		return LANDeviceStatus{}, err
	}
	return LANDeviceStatus{Online: info.APIVersion > 0, Source: "TVHeadend", TunerCount: p.cfg.MaxTunes}, nil
}

func (p *TVHeadendProvider) serverInfo(ctx context.Context) (tvhServerInfo, error) {
	var info tvhServerInfo
	if err := p.fetchJSON(ctx, "/api/serverinfo", MaxTVHeadendServerInfoBytes, &info, false); err != nil {
		return tvhServerInfo{}, err
	}
	if len(info.Capabilities) > MaxTVHeadendCapabilities {
		return tvhServerInfo{}, ErrTVHeadendResourceLimit
	}
	for _, capability := range info.Capabilities {
		if !boundedTVHText(capability, 128) {
			return tvhServerInfo{}, ErrTVHeadendResourceLimit
		}
	}
	canonicalRoot, ok := canonicalTVHWebRoot(info.WebRoot)
	identity, err := TVHeadendServerIdentity(info.Name, info.SoftwareVersion, info.WebRoot, info.APIVersion)
	if err != nil || !ok || identity != p.cfg.ServerIdentity || canonicalRoot != p.binding.endpoint.Path {
		return tvhServerInfo{}, ErrTVHeadendIdentity
	}
	return info, nil
}

// fetchJSON fetches one bounded document. The identity probe is sent without
// credentials so a host that has taken over the pinned address never receives
// them; authenticated requests are made only after that probe matched.
func (p *TVHeadendProvider) fetchJSON(ctx context.Context, requestPath string, maxBytes int64, dst any, authenticated bool) error {
	return p.fetchDecoded(ctx, requestPath, maxBytes, authenticated, func(decoder *json.Decoder) error { return decoder.Decode(dst) })
}

// fetchDecoded fetches one bounded document and hands its decoder to decode.
func (p *TVHeadendProvider) fetchDecoded(ctx context.Context, requestPath string, maxBytes int64, authenticated bool, decode func(*json.Decoder) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case p.inflight <- struct{}{}:
		defer func() { <-p.inflight }()
	default:
		return ErrTVHeadendResourceLimit
	}
	requestContext, cancel := context.WithTimeout(ctx, TVHeadendRequestTimeout)
	defer cancel()
	select {
	case p.tokens <- struct{}{}:
		defer func() { <-p.tokens }()
	case <-requestContext.Done():
		return requestContext.Err()
	}
	request := LANDeviceRequest{Path: requestPath, MaxBytes: maxBytes}
	if authenticated {
		request.Headers = cloneHeaders(map[string]string{"Authorization": p.authorization})
	}
	document, err := p.transport.FetchDeviceDocument(requestContext, request)
	if ctxErr := requestContext.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		return errors.New("livetv: TVHeadend request failed")
	}
	if int64(len(document.Body)) > maxBytes || !p.binding.acceptsReceipt(document.Receipt, requestPath) {
		return ErrInvalidLANDeviceBinding
	}
	decoder := json.NewDecoder(bytes.NewReader(document.Body))
	decoder.UseNumber()
	if err := decode(decoder); err != nil {
		if errors.Is(err, errTooManyArrayItems) {
			return ErrTVHeadendResourceLimit
		}
		return errors.New("livetv: invalid TVHeadend response")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("livetv: invalid TVHeadend response")
	}
	return nil
}

func validTVHUUID(value string) bool {
	if len(value) != 32 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// maxTVHChannelNumberBytes matches the HDHomeRun GuideNumber bound.
const maxTVHChannelNumberBytes = 64

func tvhChannelNumber(number json.Number) (string, error) {
	if number == "" || number == "0" {
		return "", nil
	}
	value, err := number.Float64()
	if len(number) > maxTVHChannelNumberBytes || err != nil || value < 0 || value > 1_000_000 ||
		strings.ContainsAny(number.String(), "eE") {
		return "", ErrTVHeadendResourceLimit
	}
	return number.String(), nil
}

func boundedTVHText(value string, limit int) bool {
	return value != "" && boundedTVHOptionalText(value, limit)
}

func boundedTVHOptionalText(value string, limit int) bool {
	return utf8.ValidString(value) && len(value) <= limit && !strings.ContainsFunc(value, unicode.IsControl)
}

func canonicalTVHWebRoot(value string) (string, bool) {
	if value == "" || value == "/" {
		return "", true
	}
	if !strings.HasPrefix(value, "/") || len(value) > 256 || !boundedTVHOptionalText(value, 256) ||
		strings.Contains(value, "%") {
		return "", false
	}
	normalized := strings.TrimSuffix(value, "/")
	if path.Clean(value) != normalized {
		return "", false
	}
	return normalized, true
}

func tvhSourceKey(identity, uuid string) string {
	sum := sha256.Sum256([]byte("tvheadend\x00" + identity + "\x00" + uuid))
	return "tvh-" + hex.EncodeToString(sum[:10])
}
