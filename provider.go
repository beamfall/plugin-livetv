package livetv

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/beamfall/plugin-livetv/m3u"
	"github.com/beamfall/plugin-livetv/xmltv"
	sdk "github.com/beamfall/plugin-sdk"
)

// Fetch and decode bounds.
const (
	// MaxPlaylistBytes caps the playlist document.
	MaxPlaylistBytes = 32 << 20
	// MaxGuideBytes caps the guide document as fetched, plain or gzip.
	MaxGuideBytes = 128 << 20
	// MaxGuideDecodedBytes caps a gzip guide after decompression.
	MaxGuideDecodedBytes = 1 << 30
	// maxProgrammesPerChannel caps the programmes held per guide channel
	// while a guide is read, before the window and slot caps apply.
	maxProgrammesPerChannel = 4 * sdk.MaxSlotsPerLiveSource
)

// Provider is the sdk.LiveSourceProvider for one live Library: an M3U
// playlist for the lineup and an XMLTV guide for the schedule. It is safe for
// concurrent use.
type Provider struct {
	cfg   Config
	fetch Fetcher

	mu      sync.Mutex
	current *lineup
}

var _ sdk.LiveSourceProvider = (*Provider)(nil)

// Format writes the provider's Config as Config.String does, for every fmt
// verb and flag. Go cannot call Config's own redacting methods through the
// provider's unexported cfg field, so without this %v and %+v of a Provider
// would print the playlist and guide addresses and header values.
func (p *Provider) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(f, "livetv.Provider{Config: %s}", p.cfg.String())
}

// NewProvider returns a provider for cfg that fetches through f.
func NewProvider(cfg Config, f Fetcher) (*Provider, error) {
	if f == nil {
		return nil, fmt.Errorf("%w: a fetcher is required", ErrInvalidConfig)
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	cfg.PlaylistHeaders = maps.Clone(cfg.PlaylistHeaders)
	cfg.GuideHeaders = maps.Clone(cfg.GuideHeaders)
	cfg.Groups = slices.Clone(cfg.Groups)
	return &Provider{cfg: cfg, fetch: f}, nil
}

// stream is what Resolve needs for one Live Source. It never leaves the
// provider except as an sdk.LiveOrigin.
type stream struct {
	url          *url.URL
	guideID      string
	displayNames [2]string
	userAgent    string
	referrer     string
}

// lineup is one parsed playlist.
type lineup struct {
	sources       []sdk.LiveSource
	streams       map[string]stream   // by locator
	byGuideID     map[string][]string // guide id -> source keys
	guideHints    []string
	nameIndexOnce sync.Once
	byName        map[string][]string // folded name -> source keys for fallback
}

func (l *lineup) keysForDisplayName(name string) []string {
	l.nameIndexOnce.Do(func() {
		l.byName = make(map[string][]string)
		for _, source := range l.sources {
			names := l.streams[source.Key].displayNames
			for _, displayName := range uniqueFolded(names[:]...) {
				l.byName[displayName] = append(l.byName[displayName], source.Key)
			}
		}
	})
	return l.byName[name]
}

// Lineup fetches the playlist and returns its Live Sources.
func (p *Provider) Lineup(ctx context.Context) ([]sdk.LiveSource, error) {
	l, err := p.refresh(ctx)
	if err != nil {
		return nil, err
	}
	return slices.Clone(l.sources), nil
}

func (p *Provider) refresh(ctx context.Context) (*lineup, error) {
	data, err := fetch(ctx, p.fetch, "playlist", p.cfg.PlaylistURL, p.cfg.PlaylistHeaders, MaxPlaylistBytes)
	if err != nil {
		return nil, err
	}
	l := buildLineup(m3u.Parse(data), p.cfg)
	p.mu.Lock()
	p.current = l
	p.mu.Unlock()
	return l, nil
}

func (p *Provider) cached() *lineup {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current
}

func buildLineup(pl m3u.Playlist, cfg Config) *lineup {
	l := &lineup{
		streams:    map[string]stream{},
		byGuideID:  map[string][]string{},
		guideHints: pl.GuideURLs,
	}
	type kept struct {
		entry    m3u.Entry
		identity string
		url      *url.URL
	}
	var entries []kept
	numbered := false
	for _, e := range pl.Entries {
		if len(entries) == sdk.MaxLineupSources {
			break
		}
		if len(cfg.Groups) > 0 && !slices.ContainsFunc(cfg.Groups, func(g string) bool { return strings.EqualFold(g, e.Group) }) {
			continue
		}
		origin := streamURL(e.URL)
		if origin == nil {
			continue
		}
		identity := cmp.Or(e.GuideID, e.GuideName, e.Title)
		if identity == "" {
			continue
		}
		entries = append(entries, kept{entry: e, identity: identity, url: origin})
		numbered = numbered || e.Number != ""
	}
	seen := map[string]int{}
	for i, k := range entries {
		key := sourceKey(k.identity)
		seen[key]++
		if n := seen[key]; n > 1 {
			key += "-" + strconv.Itoa(n)
		}
		number := k.entry.Number
		if !numbered {
			number = strconv.Itoa(i + 1)
		}
		src := sdk.LiveSource{
			Key:        key,
			Number:     number,
			Title:      cmp.Or(k.entry.Title, k.entry.GuideName, k.entry.GuideID),
			ArtworkRef: artworkRef(k.entry.Logo),
			Locator:    key,
			MaxTunes:   cfg.MaxTunes,
		}
		l.sources = append(l.sources, src)
		l.streams[key] = stream{
			url: k.url, guideID: k.entry.GuideID, displayNames: [2]string{k.entry.GuideName, k.entry.Title},
			userAgent: k.entry.UserAgent, referrer: k.entry.Referrer,
		}
		if k.entry.GuideID != "" {
			l.byGuideID[k.entry.GuideID] = append(l.byGuideID[k.entry.GuideID], key)
		}
	}
	return l
}

// sourceKey derives a stable key from an entry's guide id, name or title. A
// hash keeps it short and space-free whatever the playlist holds, and it
// never includes the stream address.
func sourceKey(identity string) string {
	sum := sha256.Sum256([]byte(identity))
	return "ch-" + hex.EncodeToString(sum[:10])
}

func uniqueFolded(names ...string) []string {
	var out []string
	for _, n := range names {
		if f := strings.Map(foldRune, strings.TrimSpace(n)); f != "" && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

func foldRune(r rune) rune {
	first := r
	for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
		first = min(first, next)
	}
	return first
}

// streamURL parses an absolute http or https address with a host, or
// returns nil. User information is allowed here; Resolve moves it into a
// header.
func streamURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil
	}
	return u
}

// artworkRef keeps a logo address the host can fetch: http or https, with a
// host and no user information.
func artworkRef(raw string) string {
	if validDocumentURL(raw) {
		return raw
	}
	return ""
}

// Resolve returns the origin for a locator from the current lineup,
// refetching the playlist once when the locator is unknown.
func (p *Provider) Resolve(ctx context.Context, locator string) (sdk.LiveOrigin, error) {
	l := p.cached()
	var s stream
	ok := false
	if l != nil {
		s, ok = l.streams[locator]
	}
	if !ok {
		fresh, err := p.refresh(ctx)
		if err != nil {
			return sdk.LiveOrigin{}, err
		}
		if s, ok = fresh.streams[locator]; !ok {
			return sdk.LiveOrigin{}, fmt.Errorf("livetv: %w", sdk.ErrUnknownLocator)
		}
	}
	origin, err := s.origin()
	if err != nil {
		return sdk.LiveOrigin{}, err
	}
	return origin, nil
}

// origin builds the LiveOrigin, moving any user information into a basic
// Authorization header.
func (s stream) origin() (sdk.LiveOrigin, error) {
	u := *s.url
	var headers []sdk.OriginHeader
	if u.User != nil {
		password, _ := u.User.Password()
		credential := base64.StdEncoding.EncodeToString([]byte(u.User.Username() + ":" + password))
		headers = append(headers, sdk.OriginHeader{Name: "Authorization", Value: "Basic " + credential})
		u.User = nil
	}
	if s.userAgent != "" {
		headers = append(headers, sdk.OriginHeader{Name: "User-Agent", Value: s.userAgent})
	}
	if s.referrer != "" {
		headers = append(headers, sdk.OriginHeader{Name: "Referer", Value: s.referrer})
	}
	origin := sdk.LiveOrigin{URL: u.String(), Headers: headers}
	if err := origin.Validate(); err != nil {
		return sdk.LiveOrigin{}, fmt.Errorf("livetv: %w", err)
	}
	return origin, nil
}

// Schedule fetches the guide and returns Schedule Slots overlapping window
// for the current lineup. With no guide configured or advertised it returns
// no slots.
func (p *Provider) Schedule(ctx context.Context, window sdk.ScheduleWindow) ([]sdk.ScheduleSlot, error) {
	if err := window.Validate(); err != nil {
		return nil, err
	}
	l := p.cached()
	if l == nil {
		var err error
		if l, err = p.refresh(ctx); err != nil {
			return nil, err
		}
	}
	guideURL, headers := p.cfg.GuideURL, p.cfg.GuideHeaders
	if guideURL == "" {
		guideURL, headers = firstValid(l.guideHints), nil
	}
	if guideURL == "" {
		return nil, nil
	}
	data, err := fetch(ctx, p.fetch, "guide", guideURL, headers, MaxGuideBytes)
	if err != nil {
		return nil, err
	}
	r, err := guideReader(data)
	if err != nil {
		return nil, err
	}
	g := guideCollector{
		ctx: ctx, lineup: l, window: window,
		nameKeys: map[string][]string{}, programmes: map[string][]xmltv.Programme{},
		before: map[string]xmltv.Programme{}, after: map[string]time.Time{},
		exactGuideIDs: map[string]bool{},
	}
	if err := xmltv.Parse(r, xmltv.Handler{Channel: g.channel, Programme: g.programme}); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if errors.Is(err, errTooLarge) {
			return nil, &fetchError{document: "guide", cause: err}
		}
		return nil, &guideReadError{cause: err}
	}
	return g.slots(), nil
}

func firstValid(urls []string) string {
	for _, u := range urls {
		if validDocumentURL(u) {
			return u
		}
	}
	return ""
}

// guideReadError keeps decoder diagnostics, which can quote upstream data,
// out of ordinary error formatting.
type guideReadError struct {
	cause error
}

func (e *guideReadError) Error() string { return "livetv: reading the guide failed" }
func (e *guideReadError) Unwrap() error { return e.cause }

// guideReader returns a reader over the guide, decompressing gzip within
// MaxGuideDecodedBytes.
func guideReader(data []byte) (io.Reader, error) {
	if !bytes.HasPrefix(data, []byte{0x1f, 0x8b}) {
		return bytes.NewReader(data), nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, &guideReadError{cause: err}
	}
	return &cappedReader{r: zr, left: guideDecodedLimit}, nil
}

// guideDecodedLimit is MaxGuideDecodedBytes; tests lower it.
var guideDecodedLimit int64 = MaxGuideDecodedBytes

// cappedReader fails with errTooLarge once more than left bytes are read.
type cappedReader struct {
	r    io.Reader
	left int64
}

func (c *cappedReader) Read(b []byte) (int, error) {
	if c.left < 0 {
		return 0, errTooLarge
	}
	if int64(len(b)) > c.left+1 {
		b = b[:c.left+1]
	}
	n, err := c.r.Read(b)
	c.left -= int64(n)
	if c.left < 0 {
		return n, errTooLarge
	}
	return n, err
}

// guideCollector gathers the programmes of guide channels that map to Live
// Sources and might overlap the window.
type guideCollector struct {
	ctx        context.Context
	lineup     *lineup
	window     sdk.ScheduleWindow
	nameKeys   map[string][]string // guide channel id -> keys matched by display name
	programmes map[string][]xmltv.Programme
	// exactGuideIDs also records guide channels with no programmes in the window,
	// so an exact ID is never replaced by an unrelated same-named channel.
	exactGuideIDs map[string]bool
	// before keeps the latest programme starting before the window per channel.
	// An earlier programme without a stop cannot extend past that start.
	before map[string]xmltv.Programme
	// after is the earliest start at or after the window's end per guide
	// channel: it ends an in-window programme that has no stop and no later
	// programme inside the window.
	after map[string]time.Time
}

func (g *guideCollector) channel(c xmltv.Channel) error {
	if len(g.lineup.byGuideID[c.ID]) > 0 {
		g.exactGuideIDs[c.ID] = true
	}
	for _, name := range uniqueFolded(c.DisplayNames...) {
		for _, key := range g.lineup.keysForDisplayName(name) {
			if !slices.Contains(g.nameKeys[c.ID], key) {
				g.nameKeys[c.ID] = append(g.nameKeys[c.ID], key)
			}
		}
	}
	return nil
}

func (g *guideCollector) keys(channelID string) []string {
	keys := slices.Clone(g.lineup.byGuideID[channelID])
	for _, key := range g.nameKeys[channelID] {
		if !g.exactGuideIDs[g.lineup.streams[key].guideID] {
			keys = append(keys, key)
		}
	}
	return keys
}

func (g *guideCollector) programme(p xmltv.Programme) error {
	// A large guide takes a while to read; stop as soon as the caller goes.
	if err := g.ctx.Err(); err != nil {
		return err
	}
	if len(g.lineup.byGuideID[p.Channel]) > 0 {
		g.exactGuideIDs[p.Channel] = true
	} else if len(g.nameKeys[p.Channel]) == 0 {
		return nil
	}
	if !p.Start.Before(g.window.To) {
		if first, ok := g.after[p.Channel]; !ok || p.Start.Before(first) {
			g.after[p.Channel] = p.Start
		}
		return nil
	}
	if p.Start.Before(g.window.From) {
		if latest, ok := g.before[p.Channel]; !ok || !p.Start.Before(latest.Start) {
			g.before[p.Channel] = p
		}
		if p.Stop.IsZero() {
			return nil
		}
	}
	if !p.Stop.IsZero() && !p.Stop.After(g.window.From) {
		return nil
	}
	if len(g.programmes[p.Channel]) >= maxProgrammesPerChannel {
		return nil
	}
	g.programmes[p.Channel] = append(g.programmes[p.Channel], p)
	return nil
}

func (g *guideCollector) slots() []sdk.ScheduleSlot {
	for channelID, programme := range g.before {
		if programme.Stop.IsZero() {
			g.programmes[channelID] = append(g.programmes[channelID], programme)
		}
	}
	bySource := make(map[string][]xmltv.Programme)
	for _, channelID := range slices.Sorted(maps.Keys(g.programmes)) {
		programmes := g.programmes[channelID]
		slices.SortStableFunc(programmes, func(a, b xmltv.Programme) int { return a.Start.Compare(b.Start) })
		var kept []xmltv.Programme
		for i, p := range programmes {
			if p.Stop.IsZero() {
				if i+1 < len(programmes) {
					p.Stop = programmes[i+1].Start
				} else {
					p.Stop = g.after[channelID]
				}
			}
			if !p.Stop.After(p.Start) || !p.Stop.After(g.window.From) {
				continue
			}
			kept = append(kept, p)
			if len(kept) == sdk.MaxSlotsPerLiveSource {
				break
			}
		}
		if len(kept) == 0 {
			continue
		}
		slices.SortStableFunc(kept, compareGuideProgrammes)
		for _, key := range g.keys(channelID) {
			bySource[key] = mergeGuideProgrammes(bySource[key], kept)
		}
	}
	var out []sdk.ScheduleSlot
	for _, key := range slices.Sorted(maps.Keys(bySource)) {
		for _, p := range bySource[key] {
			out = append(out, sdk.ScheduleSlot{
				SourceKey:  key,
				Start:      p.Start,
				End:        p.Stop,
				Title:      p.Title,
				Subtitle:   p.SubTitle,
				Summary:    p.Desc,
				Tags:       slices.Clone(p.Categories),
				ArtworkRef: artworkRef(p.Icon),
				Rating:     slotRating(p.Ratings),
			})
		}
	}
	return out
}

func compareGuideProgrammes(a, b xmltv.Programme) int {
	return cmp.Or(a.Start.Compare(b.Start), strings.Compare(a.Title, b.Title))
}

// Multiple XMLTV channel IDs can match one source by display name. Keep the
// earliest programmes across all aliases, within a single per-source budget.
func mergeGuideProgrammes(a, b []xmltv.Programme) []xmltv.Programme {
	if len(a) == 0 {
		return b
	}
	limit := min(len(a)+len(b), sdk.MaxSlotsPerLiveSource)
	merged := make([]xmltv.Programme, 0, limit)
	for len(merged) < limit && len(a) > 0 && len(b) > 0 {
		if compareGuideProgrammes(a[0], b[0]) <= 0 {
			merged = append(merged, a[0])
			a = a[1:]
		} else {
			merged = append(merged, b[0])
			b = b[1:]
		}
	}
	merged = append(merged, a[:min(limit-len(merged), len(a))]...)
	return append(merged, b[:min(limit-len(merged), len(b))]...)
}
