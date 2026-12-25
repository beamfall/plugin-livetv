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
	"log/slog"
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
	MaxGuideDecodedBytes = 256 << 20
	// maxRetainedGuideBytes bounds aggregate string bytes retained inside
	// guideCollector across matched channels and programmes, so even
	// maximum-sized programmes under the item count caps cannot exhaust memory.
	maxRetainedGuideBytes int64 = 64 << 20
	// maxProgrammesPerChannel caps the programmes held per guide channel
	// while a guide is read, before the window and slot caps apply.
	maxProgrammesPerChannel = 4 * sdk.MaxSlotsPerLiveSource
	// maxRelevantGuideChannels bounds exact and display-name aliases retained
	// for the current lineup. Four aliases per maximum-size lineup leaves room
	// for regional guide variants without making attacker-chosen IDs unbounded.
	maxRelevantGuideChannels = 4 * sdk.MaxLineupSources
	// maxRelevantGuideAssociations separately bounds display-name alias fan-out.
	// One guide identity can otherwise retain every lineup key, multiplying the
	// channel limit into hundreds of millions of string references.
	maxRelevantGuideAssociations = 8 * sdk.MaxLineupSources
	// maxRetainedGuideProgrammes bounds aggregate programme state before aliases
	// are merged into per-source slots.
	maxRetainedGuideProgrammes = 250_000
	// maxScheduleSlots bounds aggregate output and the one cached result. The
	// SDK also applies its smaller per-source slot cap.
	maxScheduleSlots = 250_000
	// maxConcurrentScheduleWork bounds different windows. Identical work is
	// coalesced before it consumes another token.
	maxConcurrentScheduleWork = 4
	// maxInflightScheduleCalls bounds both active and token-waiting distinct
	// windows. Without a queue bound, unique nanosecond windows could retain an
	// unbounded map entry and goroutine even though active fetches were capped.
	maxInflightScheduleCalls = 16
	defaultScheduleCacheTTL  = 30 * time.Second
)

// Tests lower the aggregate limits without constructing huge guides.
var (
	relevantGuideChannelLimit     = maxRelevantGuideChannels
	relevantGuideAssociationLimit = maxRelevantGuideAssociations
	retainedGuideProgrammeLimit   = maxRetainedGuideProgrammes
	retainedGuideBytesLimit       = maxRetainedGuideBytes
	scheduleSlotLimit             = maxScheduleSlots
	inflightScheduleLimit         = maxInflightScheduleCalls
)

// Provider is the sdk.LiveSourceProvider for one live Library: an M3U
// playlist for the lineup and an XMLTV guide for the schedule. It is safe for
// concurrent use.
type Provider struct {
	cfg   Config
	fetch Fetcher

	mu                 sync.Mutex
	current            *lineup
	lineupGeneration   uint64
	scheduleCache      *scheduleCacheEntry
	scheduleInflight   map[scheduleKey]*scheduleCall
	scheduleWorkTokens chan struct{}
	scheduleCacheTTL   time.Duration
	now                func() time.Time
}

type scheduleKey struct {
	generation uint64
	from       time.Time
	to         time.Time
}

type scheduleCacheEntry struct {
	key     scheduleKey
	expires time.Time
	slots   []sdk.ScheduleSlot
}

type scheduleCall struct {
	done        chan struct{}
	cancel      context.CancelFunc
	waiters     int
	finished    bool
	invalidated bool
	slots       []sdk.ScheduleSlot
	err         error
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
	return &Provider{
		cfg: cfg, fetch: f,
		scheduleInflight:   make(map[scheduleKey]*scheduleCall),
		scheduleWorkTokens: make(chan struct{}, maxConcurrentScheduleWork),
		scheduleCacheTTL:   defaultScheduleCacheTTL,
		now:                time.Now,
	}, nil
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
	conflicts     identityConflicts   // fixed once built

	guideMu        sync.Mutex
	guideConflicts identityConflicts // from the last successful guide read
}

func (l *lineup) setGuideConflicts(c identityConflicts) {
	l.guideMu.Lock()
	l.guideConflicts = c
	l.guideMu.Unlock()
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
	defer p.mu.Unlock()
	// A nonempty playlist can legitimately remove every selected group.
	if len(data) == 0 && p.current != nil && len(p.current.sources) > 0 {
		slog.WarnContext(ctx, "livetv: empty playlist response; preserving last-good lineup", "config", p.cfg)
		return p.current, nil
	}
	p.current = l
	p.lineupGeneration++
	p.scheduleCache = nil
	for key, call := range p.scheduleInflight {
		delete(p.scheduleInflight, key)
		call.invalidated = true
		call.cancel()
	}
	return l, nil
}

func (p *Provider) cached() (*lineup, uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current, p.lineupGeneration
}

func buildLineup(pl m3u.Playlist, cfg Config) *lineup {
	l := &lineup{
		streams:    map[string]stream{},
		byGuideID:  map[string][]string{},
		guideHints: pl.GuideURLs,
	}
	// Entries sharing an identity get keys from their guide id, title and
	// name rather than their position, so reordering or regrouping a playlist
	// never moves a key to another stream (CORE-4865). Shared identities are
	// found across every valid entry, before the group filter, so moving a
	// sibling to another group does not change a key either. An identity whose
	// entries are all identical keeps its plain key.
	//
	// Two passes over the parsed playlist: the first counts variants, the
	// second builds sources. The first pass retains one map entry per distinct
	// variant and identity, including filtered entries and those past the cap.
	seenVariant := map[string]bool{}
	distinct := map[string]int{} // identity -> distinct variants
	for _, e := range pl.Entries {
		identity, vk, origin := entryIdentity(e)
		if origin == nil || seenVariant[vk] {
			continue
		}
		seenVariant[vk] = true
		distinct[identity]++
	}
	variants := map[string][]string{} // identity -> keys, when shared
	collapsed := map[string]int{}     // key -> entries collapsed into it
	for _, e := range pl.Entries {
		identity, vk, origin := entryIdentity(e)
		if origin == nil || len(cfg.Groups) > 0 && !slices.ContainsFunc(cfg.Groups, func(g string) bool { return strings.EqualFold(g, e.Group) }) {
			continue
		}
		key := sourceKey(identity)
		if distinct[identity] > 1 {
			key = vk
		}
		if _, dup := l.streams[key]; dup {
			// Identical guide id, title and name: the same channel listed
			// twice. Keep the first in playlist order.
			collapsed[key]++
			continue
		}
		if len(l.sources) == sdk.MaxLineupSources {
			break
		}
		if distinct[identity] > 1 {
			variants[identity] = append(variants[identity], key)
		}
		src := sdk.LiveSource{
			Key:        key,
			Number:     e.Number,
			Title:      cmp.Or(e.Title, e.GuideName, e.GuideID),
			ArtworkRef: artworkRef(e.Logo),
			Locator:    key,
			MaxTunes:   cfg.MaxTunes,
		}
		l.sources = append(l.sources, src)
		l.streams[key] = stream{
			url: origin, guideID: e.GuideID, displayNames: [2]string{e.GuideName, e.Title},
			userAgent: e.UserAgent, referrer: e.Referrer,
		}
		if e.GuideID != "" {
			l.byGuideID[e.GuideID] = append(l.byGuideID[e.GuideID], key)
		}
	}
	// Number positionally only when no emitted source carries a number, so an
	// entry past the lineup cap or collapsed away cannot suppress numbering.
	if !slices.ContainsFunc(l.sources, func(s sdk.LiveSource) bool { return s.Number != "" }) {
		for i := range l.sources {
			l.sources[i].Number = strconv.Itoa(i + 1)
		}
	}
	for key, extra := range collapsed {
		l.conflicts.add(ConflictDuplicateEntry, []string{key}, extra+1)
	}
	for _, keys := range variants {
		l.conflicts.add(ConflictSharedIdentity, keys, len(keys))
	}
	l.conflicts.finish()
	return l
}

// entryIdentity returns an entry's identity, variant key and stream origin,
// or a nil origin when the entry has no usable stream address or nothing to
// identify it by.
func entryIdentity(e m3u.Entry) (identity, vk string, origin *url.URL) {
	identity = cmp.Or(e.GuideID, e.GuideName, e.Title)
	if identity == "" {
		return "", "", nil
	}
	if origin = streamURL(e.URL); origin == nil {
		return "", "", nil
	}
	return identity, variantKey(identity, e.GuideID, e.Title, e.GuideName), origin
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
	l, _ := p.cached()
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l, generation := p.cached()
	if l == nil {
		if _, err := p.refresh(ctx); err != nil {
			return nil, err
		}
		l, generation = p.cached()
	}
	key := scheduleKey{generation: generation, from: window.From.UTC(), to: window.To.UTC()}
	return p.sharedSchedule(ctx, key, l, window)
}

func (p *Provider) sharedSchedule(
	ctx context.Context,
	key scheduleKey,
	l *lineup,
	window sdk.ScheduleWindow,
) ([]sdk.ScheduleSlot, error) {
	slots, cached, call, workContext, err := p.beginSchedule(ctx, key)
	if err != nil {
		return nil, err
	}
	if cached {
		return slots, nil
	}
	if workContext == nil {
		return p.waitSchedule(ctx, key, call)
	}

	go p.runScheduleWhenReady(workContext, key, call, l, window)
	return p.waitSchedule(ctx, key, call)
}

func (p *Provider) beginSchedule(
	ctx context.Context,
	key scheduleKey,
) ([]sdk.ScheduleSlot, bool, *scheduleCall, context.Context, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if key.generation != p.lineupGeneration {
		return nil, false, nil, nil, errScheduleInvalidated
	}
	if slots, ok := p.cachedScheduleLocked(key); ok {
		return slots, true, nil, nil, nil
	}
	if call := p.scheduleInflight[key]; call != nil {
		call.waiters++
		return nil, false, call, nil, nil
	}
	if len(p.scheduleInflight) >= inflightScheduleLimit {
		return nil, false, nil, nil, errGuideResourceLimit
	}
	workContext, cancel := context.WithCancel(context.WithoutCancel(ctx))
	call := &scheduleCall{done: make(chan struct{}), cancel: cancel, waiters: 1}
	p.scheduleInflight[key] = call
	return nil, false, call, workContext, nil
}

func (p *Provider) runScheduleWhenReady(
	ctx context.Context,
	key scheduleKey,
	call *scheduleCall,
	l *lineup,
	window sdk.ScheduleWindow,
) {
	select {
	case p.scheduleWorkTokens <- struct{}{}:
		p.runSchedule(ctx, key, call, l, window)
	case <-ctx.Done():
		p.mu.Lock()
		call.err = ctx.Err()
		if call.invalidated {
			call.err = errScheduleInvalidated
		}
		call.finished = true
		close(call.done)
		p.mu.Unlock()
	}
}

func (p *Provider) cachedScheduleLocked(key scheduleKey) ([]sdk.ScheduleSlot, bool) {
	if p.scheduleCache == nil || p.scheduleCache.key != key {
		return nil, false
	}
	if !p.now().Before(p.scheduleCache.expires) {
		p.scheduleCache = nil
		return nil, false
	}
	return cloneScheduleSlots(p.scheduleCache.slots), true
}

func (p *Provider) runSchedule(
	ctx context.Context,
	key scheduleKey,
	call *scheduleCall,
	l *lineup,
	window sdk.ScheduleWindow,
) {
	defer func() { <-p.scheduleWorkTokens }()
	slots, err := p.loadSchedule(ctx, l, window)
	call.cancel()

	p.mu.Lock()
	active := p.scheduleInflight[key] == call
	if active {
		delete(p.scheduleInflight, key)
		call.slots, call.err = slots, err
	} else if call.invalidated {
		// A lineup refresh removed and canceled this generation. Even if the
		// fetch raced cancellation and completed, never return its stale slots.
		call.err = errScheduleInvalidated
	}
	call.finished = true
	if active && err == nil && p.lineupGeneration == key.generation {
		p.scheduleCache = &scheduleCacheEntry{
			key: key, expires: p.now().Add(p.scheduleCacheTTL), slots: slots,
		}
	}
	close(call.done)
	p.mu.Unlock()
}

func (p *Provider) waitSchedule(ctx context.Context, key scheduleKey, call *scheduleCall) ([]sdk.ScheduleSlot, error) {
	select {
	case <-call.done:
		return cloneScheduleSlots(call.slots), call.err
	default:
	}
	select {
	case <-call.done:
		return cloneScheduleSlots(call.slots), call.err
	case <-ctx.Done():
		p.abandonSchedule(key, call)
		return nil, ctx.Err()
	}
}

func (p *Provider) abandonSchedule(key scheduleKey, call *scheduleCall) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if call.finished || p.scheduleInflight[key] != call {
		return
	}
	call.waiters--
	if call.waiters == 0 {
		delete(p.scheduleInflight, key)
		call.cancel()
	}
}

func cloneScheduleSlots(slots []sdk.ScheduleSlot) []sdk.ScheduleSlot {
	cloned := slices.Clone(slots)
	for i := range cloned {
		cloned[i].Tags = slices.Clone(cloned[i].Tags)
	}
	return cloned
}

func (p *Provider) loadSchedule(ctx context.Context, l *lineup, window sdk.ScheduleWindow) ([]sdk.ScheduleSlot, error) {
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
	g := newGuideCollector(ctx, l, window)
	if err := xmltv.ParseContext(ctx, r, xmltv.Handler{Channel: g.channel, Programme: g.programme}); err != nil {
		if errors.Is(err, errTooLarge) {
			return nil, &fetchError{document: "guide", cause: err}
		}
		if errors.Is(err, errGuideResourceLimit) {
			return nil, errGuideResourceLimit
		}
		return nil, &guideReadError{cause: err}
	}
	slots, err := g.slots()
	if err == nil {
		l.setGuideConflicts(g.conflicts)
	}
	return slots, err
}

func firstValid(urls []string) string {
	for _, u := range urls {
		if validHTTPSDocumentURL(u) {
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

var (
	errGuideResourceLimit  = errors.New("livetv: guide exceeds resource limits")
	errScheduleInvalidated = errors.New("livetv: schedule invalidated by lineup refresh")
)

const (
	maxGuideExpansionRatio int64 = 64
	maxGuideExpansionSlack int64 = 64 << 10
)

// guideReader returns a reader over the guide, decompressing gzip within
// MaxGuideDecodedBytes and an expansion-ratio budget.
func guideReader(data []byte) (io.Reader, error) {
	if !bytes.HasPrefix(data, []byte{0x1f, 0x8b}) {
		return bytes.NewReader(data), nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, &guideReadError{cause: err}
	}
	ratioLimit := int64(len(data))*maxGuideExpansionRatio + maxGuideExpansionSlack
	return &cappedReader{r: zr, left: min(guideDecodedLimit, ratioLimit)}, nil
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
	ctx      context.Context
	lineup   *lineup
	window   sdk.ScheduleWindow
	nameKeys map[string][]string // guide channel id -> keys matched by display name
	// exactNameClaims counts, per source key, the exact-id guide channels
	// whose display names also match it. Those channels never feed the
	// source by name, but they still make a name match ambiguous.
	exactNameClaims  map[string]int
	exactNameClaimed map[[2]string]bool // (guide channel id, source key) counted
	programmes       map[string][]xmltv.Programme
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
	// relevant records every exact or display-name-matched guide channel so
	// attacker-chosen aliases cannot grow the maps independently of the lineup.
	relevant             map[string]bool
	retainedAssociations int
	retainedProgrammes   int
	retainedBytes        int64
	// nameMatch is the one-to-one display-name match per guide channel,
	// settled once the whole guide is read.
	nameMatch map[string]string
	conflicts identityConflicts
}

func (g *guideCollector) channel(c xmltv.Channel) error {
	if err := g.ctx.Err(); err != nil {
		return err
	}
	if len(g.lineup.byGuideID[c.ID]) > 0 {
		// A channel claimed by an exact guide id never also feeds another
		// source by display name.
		if err := g.markRelevant(c.ID); err != nil {
			return err
		}
		g.exactGuideIDs[c.ID] = true
		return g.countExactNameClaims(c.ID, c.DisplayNames)
	}
	for _, name := range uniqueFolded(c.DisplayNames...) {
		keys := g.lineup.keysForDisplayName(name)
		if len(keys) > 0 {
			if err := g.markRelevant(c.ID); err != nil {
				return err
			}
		}
		for _, key := range keys {
			if !slices.Contains(g.nameKeys[c.ID], key) {
				if g.retainedAssociations >= relevantGuideAssociationLimit {
					return errGuideResourceLimit
				}
				g.nameKeys[c.ID] = append(g.nameKeys[c.ID], key)
				g.retainedAssociations++
			}
		}
	}
	return nil
}

func (g *guideCollector) markRelevant(channelID string) error {
	if g.relevant[channelID] {
		return nil
	}
	if len(g.relevant) >= relevantGuideChannelLimit {
		return errGuideResourceLimit
	}
	if err := g.retainBytes(len(channelID)); err != nil {
		return err
	}
	g.relevant[channelID] = true
	return nil
}

func (g *guideCollector) retainProgramme() error {
	if g.retainedProgrammes >= retainedGuideProgrammeLimit {
		return errGuideResourceLimit
	}
	g.retainedProgrammes++
	return nil
}

func (g *guideCollector) retainBytes(n int) error {
	if int64(n) > retainedGuideBytesLimit-g.retainedBytes {
		return errGuideResourceLimit
	}
	g.retainedBytes += int64(n)
	return nil
}

func (g *guideCollector) replaceProgrammeBytes(oldP, newP xmltv.Programme) error {
	delta := int64(programmeBytes(newP)) - int64(programmeBytes(oldP))
	if delta > retainedGuideBytesLimit-g.retainedBytes {
		return errGuideResourceLimit
	}
	g.retainedBytes += delta
	return nil
}

func programmeBytes(p xmltv.Programme) int {
	n := len(p.Channel) + len(p.Title) + len(p.SubTitle) + len(p.Desc) + len(p.Icon) + len(p.Date)
	for _, cat := range p.Categories {
		n += len(cat)
	}
	for _, r := range p.Ratings {
		n += len(r.System) + len(r.Value)
	}
	for _, ep := range p.EpisodeNums {
		n += len(ep.System) + len(ep.Value)
	}
	return n
}

func (g *guideCollector) keys(channelID string) []string {
	keys := slices.Clone(g.lineup.byGuideID[channelID])
	if key, ok := g.nameMatch[channelID]; ok {
		keys = append(keys, key)
	}
	return keys
}

// resolveNames settles display-name matches after the whole guide is read,
// when every exact guide id is known. A guide channel feeds a source by name
// only when the pair is one to one: the channel's names match exactly one
// source, no other guide channel's names match that source, and the source's
// own guide id is not in the guide. Anything else is left unmatched, and a
// name shared by several sources or channels is recorded, so same-named
// regional channels never show each other's programmes (CORE-4865).
func newGuideCollector(ctx context.Context, l *lineup, window sdk.ScheduleWindow) guideCollector {
	return guideCollector{
		ctx: ctx, lineup: l, window: window,
		nameKeys: map[string][]string{}, programmes: map[string][]xmltv.Programme{},
		before: map[string]xmltv.Programme{}, after: map[string]time.Time{},
		exactGuideIDs: map[string]bool{}, relevant: map[string]bool{},
		exactNameClaims: map[string]int{}, exactNameClaimed: map[[2]string]bool{},
	}
}

// countExactNameClaims records which sources an exact-id channel's display
// names would match, within the same association budget as name matches.
// A channel id declared more than once still claims each source once.
func (g *guideCollector) countExactNameClaims(channelID string, names []string) error {
	for _, name := range uniqueFolded(names...) {
		for _, key := range g.lineup.keysForDisplayName(name) {
			pair := [2]string{channelID, key}
			if g.exactNameClaimed[pair] {
				continue
			}
			if g.retainedAssociations >= relevantGuideAssociationLimit {
				return errGuideResourceLimit
			}
			g.exactNameClaimed[pair] = true
			g.exactNameClaims[key]++
			g.retainedAssociations++
		}
	}
	return nil
}

func (g *guideCollector) resolveNames() {
	g.nameMatch = map[string]string{}
	// claims counts, per source key, every guide channel naming it: exact-id
	// channels (counted in channel()) and the rest (nameKeys).
	claims := maps.Clone(g.exactNameClaims)
	for _, keys := range g.nameKeys {
		for _, key := range keys {
			claims[key]++
		}
	}
	for channelID, keys := range g.nameKeys {
		switch {
		case len(keys) > 1:
			g.conflicts.add(ConflictAmbiguousGuideName, keys, 1)
		case claims[keys[0]] == 1 && !g.exactGuideIDs[g.lineup.streams[keys[0]].guideID]:
			g.nameMatch[channelID] = keys[0]
		}
	}
	for key, n := range claims {
		if n > 1 {
			g.conflicts.add(ConflictAmbiguousGuideName, []string{key}, n)
		}
	}
	g.conflicts.finish()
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
	if err := g.markRelevant(p.Channel); err != nil {
		return err
	}
	if !p.Start.Before(g.window.To) {
		if first, ok := g.after[p.Channel]; !ok || p.Start.Before(first) {
			g.after[p.Channel] = p.Start
		}
		return nil
	}
	if p.Start.Before(g.window.From) {
		// Keep the latest no-stop predecessor, or the latest finished
		// predecessor that proves an earlier no-stop programme ended before the
		// window. An explicit programme overlapping the window is retained below
		// and supplies the same successor boundary after sorting.
		if p.Stop.IsZero() || !p.Stop.After(g.window.From) {
			if latest, ok := g.before[p.Channel]; !ok {
				if err := g.retainProgramme(); err != nil {
					return err
				}
				if err := g.retainBytes(programmeBytes(p)); err != nil {
					return err
				}
				g.before[p.Channel] = p
			} else if !p.Start.Before(latest.Start) {
				if err := g.replaceProgrammeBytes(latest, p); err != nil {
					return err
				}
				g.before[p.Channel] = p
			}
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
	if err := g.retainProgramme(); err != nil {
		return err
	}
	if err := g.retainBytes(programmeBytes(p)); err != nil {
		return err
	}
	g.programmes[p.Channel] = append(g.programmes[p.Channel], p)
	return nil
}

func (g *guideCollector) slots() ([]sdk.ScheduleSlot, error) {
	g.resolveNames()
	for channelID, programme := range g.before {
		if programme.Stop.IsZero() {
			g.programmes[channelID] = append(g.programmes[channelID], programme)
		}
	}
	bySource := make(map[string][]xmltv.Programme)
	totalSourceProgrammes := 0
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
		// Each source has at most one guide channel: its exact guide id, or
		// else a one-to-one display-name match (resolveNames).
		for _, key := range g.keys(channelID) {
			if totalSourceProgrammes+len(kept) > scheduleSlotLimit {
				return nil, errGuideResourceLimit
			}
			bySource[key] = kept
			totalSourceProgrammes += len(kept)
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
				Subtitle:   slotSubtitle(p),
				Summary:    p.Desc,
				Tags:       slotTags(p),
				ArtworkRef: artworkRef(p.Icon),
				Rating:     slotRating(p.Ratings),
			})
		}
	}
	return out, nil
}

func slotSubtitle(p xmltv.Programme) string {
	ep := formatEpisodeNums(p.EpisodeNums)
	switch {
	case ep != "" && p.SubTitle != "":
		return ep + " · " + p.SubTitle
	case ep != "":
		return ep
	default:
		return p.SubTitle
	}
}

// episodeIDSystems are episode-num systems that carry a database key, not a
// number to show ("MV00012345.0000", "movie/603").
var episodeIDSystems = map[string]bool{
	"dd_progid": true, "imdb.com": true, "themoviedb.org": true, "thetvdb.com": true,
}

func formatEpisodeNums(nums []xmltv.EpisodeNum) string {
	var xmltvNS, fallback string
	for _, n := range nums {
		switch n.System {
		case "onscreen", "":
			return n.Value
		case "xmltv_ns":
			if xmltvNS == "" {
				xmltvNS = formatXMLTVNS(n.Value)
			}
		}
		if fallback == "" && !episodeIDSystems[strings.ToLower(n.System)] {
			fallback = n.Value
		}
	}
	if xmltvNS != "" {
		return xmltvNS
	}
	return fallback
}

// formatXMLTVNS formats zero-based "season.episode.part" values such as
// "0.4.0/1" into "S01E05". Unparseable or empty season/episode parts are
// omitted; if neither season nor episode parses, it returns "".
func formatXMLTVNS(raw string) string {
	parts := strings.Split(raw, ".")
	parsePart := func(idx int) (int, bool) {
		if idx >= len(parts) {
			return 0, false
		}
		s, _, _ := strings.Cut(parts[idx], "/")
		s = strings.TrimSpace(s)
		if s == "" {
			return 0, false
		}
		v, err := strconv.Atoi(s)
		if err != nil || v < 0 {
			return 0, false
		}
		return v + 1, true
	}
	season, hasSeason := parsePart(0)
	episode, hasEpisode := parsePart(1)
	switch {
	case hasSeason && hasEpisode:
		return fmt.Sprintf("S%02dE%02d", season, episode)
	case hasSeason:
		return fmt.Sprintf("S%02d", season)
	case hasEpisode:
		return fmt.Sprintf("E%02d", episode)
	default:
		return ""
	}
}

func slotTags(p xmltv.Programme) []string {
	tags := slices.Clone(p.Categories)
	if p.Live {
		tags = append(tags, "Live")
	}
	if p.Premiere {
		tags = append(tags, "Premiere")
	}
	if p.PreviouslyShown {
		tags = append(tags, "Repeat")
	}
	if p.Date != "" {
		tags = append(tags, p.Date)
	}
	return tags
}

func compareGuideProgrammes(a, b xmltv.Programme) int {
	return cmp.Or(a.Start.Compare(b.Start), strings.Compare(a.Title, b.Title))
}
