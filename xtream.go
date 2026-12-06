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
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/beamfall/plugin-livetv/xmltv"
	sdk "github.com/beamfall/plugin-sdk"
)

const (
	MaxXtreamAccountBytes    = 64 << 10
	MaxXtreamCategoriesBytes = 256 << 10
	MaxXtreamStreamsBytes    = 4 << 20
	MaxXtreamCategories      = 256
	MaxXtreamJSONDepth       = 16
	MaxXtreamTuneLimit       = 64
	XtreamRequestTimeout     = 5 * time.Second
	maxXtreamRequests        = 2
	maxXtreamOperations      = 16
	maxXtreamGuides          = 2
	maxXtreamEndpointBytes   = 2048
	maxXtreamCredentialBytes = 1024
	maxXtreamAttribution     = 512
	maxXtreamFormats         = 8
)

type XtreamRightsBasis string

const XtreamRightsOwnerAuthorized XtreamRightsBasis = "owner-authorized-account"

var (
	ErrInvalidXtreamConfig     = errors.New("livetv: invalid Xtream-compatible account configuration")
	ErrXtreamRequest           = errors.New("livetv: Xtream-compatible account request failed")
	ErrXtreamRedirect          = errors.New("livetv: Xtream-compatible account request changed origin")
	ErrXtreamResourceLimit     = errors.New("livetv: Xtream-compatible account exceeds resource limits")
	ErrXtreamUnauthorized      = errors.New("livetv: Xtream-compatible account is not active")
	ErrXtreamAccountExpired    = errors.New("livetv: Xtream-compatible account expired")
	ErrXtreamUnsupportedFormat = errors.New("livetv: Xtream-compatible live output is unsupported")
	ErrXtreamTuneLimit         = errors.New("livetv: Xtream-compatible account tune limit reached")
	ErrXtreamStreamUnsupported = errors.New("livetv: secret-bearing Xtream-compatible stream transport is unavailable")
)

// XtreamConfig describes one independently authorized account. Every field is
// redacted because endpoint, attribution and category selection can identify a
// private subscription even when they are not authentication secrets.
type XtreamConfig struct {
	Endpoint         string
	Username         string
	Password         string
	AccountNamespace string
	RightsBasis      XtreamRightsBasis
	Attribution      string
	CategoryKeys     []string
	MaxTunes         int
}

func (c XtreamConfig) String() string {
	return fmt.Sprintf("livetv.XtreamConfig{Endpoint: [redacted], Username: [redacted], Password: [redacted], AccountNamespace: [redacted], RightsBasis: [redacted], Attribution: [redacted], CategoryKeys: [redacted:%d], MaxTunes: %d}", len(c.CategoryKeys), c.MaxTunes)
}
func (c XtreamConfig) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(c.String())) }
func (c XtreamConfig) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Endpoint, Username, Password, AccountNamespace, RightsBasis, Attribution string
		CategoryKeyCount                                                         int
		MaxTunes                                                                 int
	}{redacted, redacted, redacted, redacted, redacted, redacted, len(c.CategoryKeys), c.MaxTunes})
}
func (c XtreamConfig) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("Endpoint", redacted), slog.String("Username", redacted),
		slog.String("Password", redacted), slog.String("AccountNamespace", redacted),
		slog.String("RightsBasis", redacted), slog.String("Attribution", redacted),
		slog.Int("CategoryKeyCount", len(c.CategoryKeys)), slog.Int("MaxTunes", c.MaxTunes))
}

// XtreamCategory is a safe owner-visible category projection. Key is opaque;
// it is not the upstream category identifier.
type XtreamCategory struct {
	Key   string
	Title string
}

// XtreamProvenance stays private to this connector until the SDK/Core rights
// contract lands. It grants no distribution or territorial right.
type XtreamProvenance struct {
	ProviderNamespace string
	AccountNamespace  string
	UpstreamStableID  string
	RightsBasis       XtreamRightsBasis
	Attribution       string
}

// XtreamProvider implements the compatibility API's bounded account, live
// catalogue and XMLTV surfaces without opening a socket itself.
type XtreamProvider struct {
	cfg      XtreamConfig
	fetcher  Fetcher
	endpoint *url.URL
	tokens   chan struct{}
	work     chan struct{}
	guides   chan struct{}
	now      func() time.Time

	mu      sync.RWMutex
	current *xtreamSnapshot
}

type xtreamSnapshot struct {
	streams map[string]xtreamStream
	guide   *lineup
}

type xtreamStream struct {
	id     string
	format string
}

type xtreamAccount struct {
	formats        map[string]bool
	maxConnections int
	active         int
}

type xtreamAccountEnvelope struct {
	UserInfo struct {
		Auth                 json.RawMessage `json:"auth"`
		Status               string          `json:"status"`
		ExpDate              json.RawMessage `json:"exp_date"`
		ActiveConnections    json.RawMessage `json:"active_cons"`
		MaxConnections       json.RawMessage `json:"max_connections"`
		AllowedOutputFormats []string        `json:"allowed_output_formats"`
	} `json:"user_info"`
}

type xtreamCategoryDocument struct {
	CategoryID   string `json:"category_id"`
	CategoryName string `json:"category_name"`
}

type xtreamStreamDocument struct {
	Number       json.RawMessage `json:"num"`
	Name         string          `json:"name"`
	StreamType   string          `json:"stream_type"`
	StreamID     json.RawMessage `json:"stream_id"`
	EPGChannelID string          `json:"epg_channel_id"`
	CategoryID   string          `json:"category_id"`
	DirectSource string          `json:"direct_source"`
}

var _ sdk.LiveSourceProvider = (*XtreamProvider)(nil)

func (p *XtreamProvider) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(f, "livetv.XtreamProvider{Config: %s}", p.cfg.String())
}
func (p *XtreamProvider) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct{ Config XtreamConfig }{p.cfg})
}
func (p *XtreamProvider) LogValue() slog.Value { return slog.GroupValue(slog.Any("Config", p.cfg)) }

func NewXtreamProvider(cfg XtreamConfig, fetcher Fetcher) (*XtreamProvider, error) {
	endpoint, err := canonicalXtreamEndpoint(cfg.Endpoint)
	if fetcher == nil || err != nil || !validXtreamConfig(cfg) {
		return nil, ErrInvalidXtreamConfig
	}
	cfg.Endpoint = endpoint.String()
	cfg.AccountNamespace = strings.ToLower(cfg.AccountNamespace)
	cfg.CategoryKeys = slices.Clone(cfg.CategoryKeys)
	return &XtreamProvider{
		cfg: cfg, fetcher: fetcher, endpoint: endpoint,
		tokens: make(chan struct{}, maxXtreamRequests),
		work:   make(chan struct{}, maxXtreamOperations),
		guides: make(chan struct{}, maxXtreamGuides), now: time.Now,
	}, nil
}

func validXtreamConfig(cfg XtreamConfig) bool {
	if !validXtreamCredential(cfg.Username, 256) || !validXtreamCredential(cfg.Password, maxXtreamCredentialBytes) ||
		cfg.RightsBasis != XtreamRightsOwnerAuthorized || cfg.MaxTunes < 1 || cfg.MaxTunes > MaxXtreamTuneLimit ||
		len(cfg.AccountNamespace) != 32 || !validXtreamOptionalText(cfg.Attribution, maxXtreamAttribution) ||
		len(cfg.CategoryKeys) > MaxXtreamCategories {
		return false
	}
	if _, err := hex.DecodeString(cfg.AccountNamespace); err != nil {
		return false
	}
	seen := make(map[string]struct{}, len(cfg.CategoryKeys))
	for _, key := range cfg.CategoryKeys {
		if !validXtreamOpaqueKey(key, "xtcat-") {
			return false
		}
		if _, duplicate := seen[key]; duplicate {
			return false
		}
		seen[key] = struct{}{}
	}
	return true
}

func validXtreamCredential(value string, maxBytes int) bool {
	return value != "" && len(value) <= maxBytes && utf8.ValidString(value) &&
		!strings.ContainsFunc(value, unicode.IsControl) && !strings.ContainsAny(value, "/\\?#")
}

func validXtreamOptionalText(value string, maxBytes int) bool {
	return utf8.ValidString(value) && len(value) <= maxBytes && !strings.ContainsFunc(value, unicode.IsControl)
}

func canonicalXtreamEndpoint(raw string) (*url.URL, error) {
	if raw == "" || len(raw) > maxXtreamEndpointBytes || !utf8.ValidString(raw) || strings.ContainsFunc(raw, unicode.IsControl) {
		return nil, ErrInvalidXtreamConfig
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		len(u.Path) > 256 || strings.Contains(u.EscapedPath(), "%") || !asciiXtreamHost(u.Hostname()) {
		return nil, ErrInvalidXtreamConfig
	}
	hostname := strings.ToLower(u.Hostname())
	if hostname == "localhost" || strings.HasSuffix(hostname, ".localhost") || strings.HasSuffix(hostname, ".local") ||
		strings.HasSuffix(hostname, ".home.arpa") {
		return nil, ErrInvalidXtreamConfig
	}
	if address, parseErr := netip.ParseAddr(hostname); parseErr == nil {
		address = address.Unmap()
		if !address.IsGlobalUnicast() || address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() {
			return nil, ErrInvalidXtreamConfig
		}
	}
	normalizedPath := strings.TrimSuffix(u.Path, "/")
	if normalizedPath != "" && path.Clean(u.Path) != normalizedPath {
		return nil, ErrInvalidXtreamConfig
	}
	u.Scheme = "https"
	u.Host = strings.ToLower(u.Host)
	u.Path, u.RawPath = normalizedPath, ""
	return u, nil
}

func asciiXtreamHost(host string) bool {
	if host == "" || len(host) > 253 || strings.HasSuffix(host, ".") {
		return false
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	if strings.Contains(host, ":") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			switch {
			case r == '-', r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			default:
				return false
			}
		}
	}
	return true
}

func (p *XtreamProvider) begin(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case p.work <- struct{}{}:
		return func() { <-p.work }, nil
	default:
		return nil, ErrXtreamResourceLimit
	}
}

func (p *XtreamProvider) Categories(ctx context.Context) ([]XtreamCategory, error) {
	done, err := p.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	if _, err := p.account(ctx); err != nil {
		return nil, err
	}
	categories, _, err := p.categories(ctx)
	return categories, err
}

func (p *XtreamProvider) Lineup(ctx context.Context) ([]sdk.LiveSource, error) {
	done, err := p.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	snapshot, err := p.refresh(ctx)
	if err != nil {
		return nil, err
	}
	return slices.Clone(snapshot.guide.sources), nil
}

func (p *XtreamProvider) refresh(ctx context.Context) (*xtreamSnapshot, error) {
	account, err := p.account(ctx)
	if err != nil {
		return nil, err
	}
	_, categoryIDs, err := p.categories(ctx)
	if err != nil {
		return nil, err
	}
	var documents []xtreamStreamDocument
	if err := p.fetchJSON(ctx, "live catalogue", "player_api.php", url.Values{"action": {"get_live_streams"}}, MaxXtreamStreamsBytes, &documents); err != nil {
		return nil, err
	}
	if len(documents) > sdk.MaxLineupSources {
		return nil, ErrXtreamResourceLimit
	}
	selected := make(map[string]bool, len(p.cfg.CategoryKeys))
	for _, key := range p.cfg.CategoryKeys {
		selected[key] = true
	}
	snapshot := &xtreamSnapshot{
		streams: make(map[string]xtreamStream, len(documents)),
		guide: &lineup{
			sources: make([]sdk.LiveSource, 0, len(documents)), streams: make(map[string]stream, len(documents)),
			byGuideID: make(map[string][]string),
		},
	}
	format := preferredXtreamFormat(account.formats)
	if format == "" {
		return nil, ErrXtreamUnsupportedFormat
	}
	for _, document := range documents {
		if document.StreamType != "live" {
			continue
		}
		name := strings.TrimSpace(document.Name)
		if !validXtreamText(name, 512) || !validXtreamOptionalText(document.EPGChannelID, 512) ||
			strings.TrimSpace(document.EPGChannelID) != document.EPGChannelID ||
			!validXtreamOptionalText(document.DirectSource, 2048) || document.DirectSource != "" {
			return nil, ErrXtreamResourceLimit
		}
		streamID, ok := xtreamPositiveDecimal(document.StreamID, 10)
		if !ok {
			return nil, ErrXtreamResourceLimit
		}
		categoryKey, knownCategory := categoryIDs[document.CategoryID]
		if !knownCategory {
			return nil, ErrXtreamResourceLimit
		}
		if len(selected) > 0 && !selected[categoryKey] {
			continue
		}
		number := ""
		if len(document.Number) > 0 {
			value, numberOK := xtreamNonNegativeDecimal(document.Number, 7)
			if !numberOK {
				return nil, ErrXtreamResourceLimit
			}
			if value != "0" {
				number = value
			}
		}
		key := xtreamOpaqueKey("xt-", p.cfg.AccountNamespace, streamID)
		if _, duplicate := snapshot.streams[key]; duplicate {
			return nil, ErrXtreamResourceLimit
		}
		maxTunes := p.cfg.MaxTunes
		if account.maxConnections > 0 && account.maxConnections < maxTunes {
			maxTunes = account.maxConnections
		}
		source := sdk.LiveSource{Key: key, Number: number, Title: name, Locator: key, MaxTunes: maxTunes}
		snapshot.streams[key] = xtreamStream{id: streamID, format: format}
		snapshot.guide.sources = append(snapshot.guide.sources, source)
		snapshot.guide.streams[key] = stream{guideID: document.EPGChannelID, displayNames: [2]string{name, name}}
		if document.EPGChannelID != "" {
			snapshot.guide.byGuideID[document.EPGChannelID] = append(snapshot.guide.byGuideID[document.EPGChannelID], key)
		}
	}
	if _, err := p.account(ctx); err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.current = snapshot
	p.mu.Unlock()
	return snapshot, nil
}

func (p *XtreamProvider) Schedule(ctx context.Context, window sdk.ScheduleWindow) ([]sdk.ScheduleSlot, error) {
	if err := window.Validate(); err != nil {
		return nil, err
	}
	done, err := p.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	snapshot := p.snapshot()
	if snapshot == nil {
		snapshot, err = p.refresh(ctx)
		if err != nil {
			return nil, err
		}
	}
	if _, err := p.account(ctx); err != nil {
		return nil, err
	}
	select {
	case p.guides <- struct{}{}:
		defer func() { <-p.guides }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	data, err := p.fetchDocument(ctx, "XMLTV guide", "xmltv.php", nil, MaxGuideBytes)
	if err != nil {
		return nil, err
	}
	r, err := guideReader(data)
	if err != nil {
		return nil, err
	}
	collector := guideCollector{
		ctx: ctx, lineup: snapshot.guide, window: window,
		nameKeys: map[string][]string{}, programmes: map[string][]xmltv.Programme{},
		before: map[string]xmltv.Programme{}, after: map[string]time.Time{},
		exactGuideIDs: map[string]bool{}, relevant: map[string]bool{},
	}
	if err := xmltv.ParseContext(ctx, r, xmltv.Handler{Channel: collector.channel, Programme: collector.programme}); err != nil {
		if errors.Is(err, errTooLarge) {
			return nil, ErrXtreamResourceLimit
		}
		if errors.Is(err, errGuideResourceLimit) {
			return nil, errGuideResourceLimit
		}
		return nil, &guideReadError{cause: err}
	}
	if _, err := p.account(ctx); err != nil {
		return nil, err
	}
	return collector.slots()
}

func (p *XtreamProvider) Resolve(ctx context.Context, locator string) (sdk.LiveOrigin, error) {
	done, err := p.begin(ctx)
	if err != nil {
		return sdk.LiveOrigin{}, err
	}
	defer done()
	snapshot := p.snapshot()
	if snapshot == nil {
		snapshot, err = p.refresh(ctx)
		if err != nil {
			return sdk.LiveOrigin{}, err
		}
	}
	streamValue, ok := snapshot.streams[locator]
	if !ok {
		return sdk.LiveOrigin{}, fmt.Errorf("livetv: %w", sdk.ErrUnknownLocator)
	}
	account, err := p.account(ctx)
	if err != nil {
		return sdk.LiveOrigin{}, err
	}
	if !account.formats[streamValue.format] {
		return sdk.LiveOrigin{}, ErrXtreamUnsupportedFormat
	}
	if account.maxConnections > 0 && account.active >= account.maxConnections {
		return sdk.LiveOrigin{}, ErrXtreamTuneLimit
	}
	// The compatibility protocol places both credentials in the stream path.
	// sdk.LiveOrigin redacts itself, but its URL-only contract cannot prove that
	// every host transport diagnostic and receipt redacts path segments. Do not
	// construct the path until Core owns a structured secret-bearing request.
	return sdk.LiveOrigin{}, ErrXtreamStreamUnsupported
}

func (p *XtreamProvider) SourceProvenance(locator string) (XtreamProvenance, bool) {
	snapshot := p.snapshot()
	if snapshot == nil {
		return XtreamProvenance{}, false
	}
	streamValue, ok := snapshot.streams[locator]
	if !ok {
		return XtreamProvenance{}, false
	}
	return XtreamProvenance{
		ProviderNamespace: "owner.xtream-compatible", AccountNamespace: p.cfg.AccountNamespace,
		UpstreamStableID: streamValue.id, RightsBasis: p.cfg.RightsBasis, Attribution: p.cfg.Attribution,
	}, true
}

func (p *XtreamProvider) snapshot() *xtreamSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.current
}

func (p *XtreamProvider) account(ctx context.Context) (xtreamAccount, error) {
	var envelope xtreamAccountEnvelope
	if err := p.fetchJSON(ctx, "account status", "player_api.php", nil, MaxXtreamAccountBytes, &envelope); err != nil {
		return xtreamAccount{}, err
	}
	auth, authOK := xtreamNonNegativeDecimal(envelope.UserInfo.Auth, 1)
	if !validXtreamText(envelope.UserInfo.Status, 32) {
		return xtreamAccount{}, ErrXtreamResourceLimit
	}
	if !authOK || auth != "1" || !strings.EqualFold(envelope.UserInfo.Status, "Active") {
		return xtreamAccount{}, ErrXtreamUnauthorized
	}
	expiry, ok := xtreamNonNegativeDecimal(envelope.UserInfo.ExpDate, 20)
	if !ok {
		return xtreamAccount{}, ErrXtreamResourceLimit
	}
	if expiry != "0" {
		seconds, parseErr := strconv.ParseInt(expiry, 10, 64)
		if parseErr != nil {
			return xtreamAccount{}, ErrXtreamResourceLimit
		}
		if !p.now().Before(time.Unix(seconds, 0)) {
			return xtreamAccount{}, ErrXtreamAccountExpired
		}
	}
	activeText, ok := xtreamNonNegativeDecimal(envelope.UserInfo.ActiveConnections, 7)
	if !ok {
		return xtreamAccount{}, ErrXtreamResourceLimit
	}
	maxText, ok := xtreamNonNegativeDecimal(envelope.UserInfo.MaxConnections, 7)
	if !ok || len(envelope.UserInfo.AllowedOutputFormats) > maxXtreamFormats {
		return xtreamAccount{}, ErrXtreamResourceLimit
	}
	active, _ := strconv.Atoi(activeText)
	maximum, _ := strconv.Atoi(maxText)
	formats := make(map[string]bool, len(envelope.UserInfo.AllowedOutputFormats))
	for _, format := range envelope.UserInfo.AllowedOutputFormats {
		if len(format) > 16 || !validXtreamOptionalText(format, 16) {
			return xtreamAccount{}, ErrXtreamResourceLimit
		}
		format = strings.ToLower(format)
		if format == "ts" || format == "m3u8" {
			formats[format] = true
		}
	}
	return xtreamAccount{formats: formats, maxConnections: maximum, active: active}, nil
}

func preferredXtreamFormat(formats map[string]bool) string {
	if formats["m3u8"] {
		return "m3u8"
	}
	if formats["ts"] {
		return "ts"
	}
	return ""
}

func (p *XtreamProvider) categories(ctx context.Context) ([]XtreamCategory, map[string]string, error) {
	var documents []xtreamCategoryDocument
	if err := p.fetchJSON(ctx, "live categories", "player_api.php", url.Values{"action": {"get_live_categories"}}, MaxXtreamCategoriesBytes, &documents); err != nil {
		return nil, nil, err
	}
	if len(documents) > MaxXtreamCategories {
		return nil, nil, ErrXtreamResourceLimit
	}
	categories := make([]XtreamCategory, 0, len(documents))
	ids := make(map[string]string, len(documents))
	keys := make(map[string]bool, len(documents))
	for _, document := range documents {
		name := strings.TrimSpace(document.CategoryName)
		if !validXtreamDecimalText(document.CategoryID, 10, true) || !validXtreamText(name, 512) {
			return nil, nil, ErrXtreamResourceLimit
		}
		key := xtreamOpaqueKey("xtcat-", p.cfg.AccountNamespace, document.CategoryID)
		if _, duplicate := ids[document.CategoryID]; duplicate || keys[key] {
			return nil, nil, ErrXtreamResourceLimit
		}
		ids[document.CategoryID], keys[key] = key, true
		categories = append(categories, XtreamCategory{Key: key, Title: name})
	}
	return categories, ids, nil
}

func (p *XtreamProvider) fetchJSON(ctx context.Context, document, endpointPath string, query url.Values, maxBytes int64, dst any) error {
	data, err := p.fetchDocument(ctx, document, endpointPath, query, maxBytes)
	if err != nil {
		return err
	}
	if !xtreamJSONDepthAllowed(data, MaxXtreamJSONDepth) {
		return ErrXtreamResourceLimit
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(dst); err != nil {
		return ErrXtreamRequest
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return ErrXtreamRequest
	}
	return nil
}

func (p *XtreamProvider) fetchDocument(ctx context.Context, document, endpointPath string, query url.Values, maxBytes int64) ([]byte, error) {
	requestContext, cancel := context.WithTimeout(ctx, XtreamRequestTimeout)
	defer cancel()
	select {
	case p.tokens <- struct{}{}:
		defer func() { <-p.tokens }()
	case <-requestContext.Done():
		return nil, requestContext.Err()
	}
	u := *p.endpoint
	u.Path = p.endpoint.Path + "/" + endpointPath
	values := url.Values{"username": {p.cfg.Username}, "password": {p.cfg.Password}}
	for key, entries := range query {
		for _, value := range entries {
			values.Add(key, value)
		}
	}
	u.RawQuery = values.Encode()
	data, finalURL, err := p.fetcher.FetchDocumentLimited(requestContext, u.String(), nil, maxBytes, requestContext.Err)
	if ctxErr := requestContext.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrXtreamRequest, document)
	}
	if finalURL == nil || finalURL.String() != u.String() {
		return nil, ErrXtreamRedirect
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrXtreamResourceLimit
	}
	return data, nil
}

func xtreamJSONDepthAllowed(data []byte, maxDepth int) bool {
	depth, inString, escaped := 0, false, false
	for _, b := range data {
		if inString {
			if escaped {
				escaped = false
				continue
			}
			switch b {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
		case '{', '[':
			depth++
			if depth > maxDepth {
				return false
			}
		case '}', ']':
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0 && !inString && !escaped
}

func xtreamNonNegativeDecimal(raw json.RawMessage, maxDigits int) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	value := string(raw)
	if raw[0] == '"' {
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", false
		}
	}
	return value, validXtreamDecimalText(value, maxDigits, false)
}

func xtreamPositiveDecimal(raw json.RawMessage, maxDigits int) (string, bool) {
	value, ok := xtreamNonNegativeDecimal(raw, maxDigits)
	return value, ok && value != "0"
}

func validXtreamDecimalText(value string, maxDigits int, positive bool) bool {
	if value == "" || len(value) > maxDigits || value[0] == '0' && len(value) > 1 || positive && value == "0" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func validXtreamText(value string, maxBytes int) bool {
	return value != "" && validXtreamOptionalText(value, maxBytes)
}

func xtreamOpaqueKey(prefix, namespace, upstreamID string) string {
	sum := sha256.Sum256([]byte(prefix + "\x00" + namespace + "\x00" + upstreamID))
	return prefix + hex.EncodeToString(sum[:10])
}

func validXtreamOpaqueKey(value, prefix string) bool {
	if len(value) != len(prefix)+20 || !strings.HasPrefix(value, prefix) {
		return false
	}
	_, err := hex.DecodeString(value[len(prefix):])
	return err == nil
}
