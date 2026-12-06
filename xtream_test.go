package livetv

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/beamfall/plugin-sdk"
)

const (
	xtreamEndpoint  = "https://account.example/base"
	xtreamUsername  = "synthetic-owner"
	xtreamPassword  = "synthetic-password"
	xtreamNamespace = "0123456789abcdef0123456789abcdef"
)

type xtreamCall struct {
	rawURL   string
	maxBytes int64
}

type fakeXtreamFetcher struct {
	mu        sync.Mutex
	docs      map[string][]byte
	finalURL  string
	finalURLs map[string]string
	err       error
	block     <-chan struct{}
	calls     []xtreamCall
	active    int
	maximum   int
	nilFinal  bool
	after     func(string)
}

func (f *fakeXtreamFetcher) FetchDocumentLimited(ctx context.Context, rawURL string, _ map[string]string, maxBytes int64, admit func() error) ([]byte, *url.URL, error) {
	if err := admit(); err != nil {
		return nil, nil, err
	}
	f.mu.Lock()
	f.calls = append(f.calls, xtreamCall{rawURL: rawURL, maxBytes: maxBytes})
	f.active++
	f.maximum = max(f.maximum, f.active)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.active--
		f.mu.Unlock()
	}()
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, nil, f.err
	}
	u, _ := url.Parse(rawURL)
	key := u.Path
	if action := u.Query().Get("action"); action != "" {
		key += "?action=" + action
	}
	final := rawURL
	if override := f.finalURLs[key]; override != "" {
		final = override
	}
	if f.finalURL != "" {
		final = f.finalURL
	}
	if f.after != nil {
		f.after(key)
	}
	if f.nilFinal {
		return append([]byte(nil), f.docs[key]...), nil, nil
	}
	parsedFinal, _ := url.Parse(final)
	return append([]byte(nil), f.docs[key]...), parsedFinal, nil
}

func xtreamFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/xtream/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func newFakeXtreamFetcher(t *testing.T) *fakeXtreamFetcher {
	t.Helper()
	return &fakeXtreamFetcher{docs: map[string][]byte{
		"/base/player_api.php":                            xtreamFixture(t, "account.json"),
		"/base/player_api.php?action=get_live_categories": xtreamFixture(t, "categories.json"),
		"/base/player_api.php?action=get_live_streams":    xtreamFixture(t, "streams.json"),
		"/base/xmltv.php":                                 xtreamFixture(t, "guide.xml"),
	}, finalURLs: map[string]string{}}
}

func validXtreamConfigForTest() XtreamConfig {
	return XtreamConfig{
		Endpoint: xtreamEndpoint, Username: xtreamUsername, Password: xtreamPassword,
		AccountNamespace: xtreamNamespace, RightsBasis: XtreamRightsOwnerAuthorized,
		Attribution: "Synthetic account", MaxTunes: 4,
	}
}

type xtreamFoundationProvider struct{ *XtreamProvider }

func (p *xtreamFoundationProvider) Categories(ctx context.Context) ([]XtreamCategory, error) {
	return p.categoriesFoundation(ctx)
}
func (p *xtreamFoundationProvider) Lineup(ctx context.Context) ([]sdk.LiveSource, error) {
	return p.lineupFoundation(ctx)
}
func (p *xtreamFoundationProvider) Schedule(ctx context.Context, window sdk.ScheduleWindow) ([]sdk.ScheduleSlot, error) {
	return p.scheduleFoundation(ctx, window)
}
func (p *xtreamFoundationProvider) Resolve(ctx context.Context, locator string) (sdk.LiveOrigin, error) {
	return p.resolveFoundation(ctx, locator)
}

func newXtreamProvider(t *testing.T, fetcher *fakeXtreamFetcher) *xtreamFoundationProvider {
	t.Helper()
	provider, err := NewXtreamProvider(validXtreamConfigForTest(), fetcher)
	if err != nil {
		t.Fatal(err)
	}
	provider.now = func() time.Time { return time.Date(2027, 1, 1, 0, 15, 0, 0, time.UTC) }
	return &xtreamFoundationProvider{provider}
}

func TestXtreamProductSurfaceIsDormantWithoutCoreSecretCapability(t *testing.T) {
	fetcher := newFakeXtreamFetcher(t)
	provider, err := NewXtreamProvider(validXtreamConfigForTest(), fetcher)
	if err != nil {
		t.Fatal(err)
	}
	window := sdk.ScheduleWindow{
		From: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		To:   time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC),
	}
	if categories, callErr := provider.Categories(context.Background()); categories != nil || !errors.Is(callErr, ErrXtreamHostTransportUnavailable) {
		t.Fatalf("categories = %#v, %v", categories, callErr)
	}
	if sources, callErr := provider.Lineup(context.Background()); sources != nil || !errors.Is(callErr, ErrXtreamHostTransportUnavailable) {
		t.Fatalf("lineup = %#v, %v", sources, callErr)
	}
	if slots, callErr := provider.Schedule(context.Background(), window); slots != nil || !errors.Is(callErr, ErrXtreamHostTransportUnavailable) {
		t.Fatalf("schedule = %#v, %v", slots, callErr)
	}
	if origin, callErr := provider.Resolve(context.Background(), "locator"); origin.URL != "" || len(origin.Headers) != 0 || !errors.Is(callErr, ErrXtreamHostTransportUnavailable) {
		t.Fatalf("origin = %s, %v", origin.String(), callErr)
	}
	if _, ok := provider.SourceProvenance("locator"); ok {
		t.Fatal("dormant provider exposed provenance")
	}
	if len(fetcher.calls) != 0 {
		t.Fatalf("dormant provider made %d host calls", len(fetcher.calls))
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, callErr := provider.Categories(cancelled); !errors.Is(callErr, context.Canceled) {
		t.Fatalf("cancelled dormant categories err = %v", callErr)
	}
	if _, callErr := provider.Lineup(cancelled); !errors.Is(callErr, context.Canceled) {
		t.Fatalf("cancelled dormant lineup err = %v", callErr)
	}
	if _, callErr := provider.Schedule(cancelled, window); !errors.Is(callErr, context.Canceled) {
		t.Fatalf("cancelled dormant schedule err = %v", callErr)
	}
	if _, callErr := provider.Schedule(context.Background(), sdk.ScheduleWindow{}); !errors.Is(callErr, sdk.ErrInvalidScheduleWindow) {
		t.Fatalf("invalid dormant schedule err = %v", callErr)
	}
	if _, callErr := provider.Resolve(cancelled, "locator"); !errors.Is(callErr, context.Canceled) {
		t.Fatalf("cancelled dormant resolve err = %v", callErr)
	}
}

func TestXtreamLineupCategoriesResolveScheduleAndProvenance(t *testing.T) {
	fetcher := newFakeXtreamFetcher(t)
	provider := newXtreamProvider(t, fetcher)
	categories, err := provider.Categories(context.Background())
	if err != nil || len(categories) != 2 || categories[0].Title != "Synthetic News" || !validXtreamOpaqueKey(categories[0].Key, "xtcat-") {
		t.Fatalf("categories = %#v, %v", categories, err)
	}
	provider.cfg.CategoryKeys = []string{categories[0].Key}
	sources, err := provider.Lineup(context.Background())
	if err != nil || len(sources) != 1 {
		t.Fatalf("lineup = %#v, %v", sources, err)
	}
	source := sources[0]
	if source.Title != "Synthetic News" || source.Number != "1" || source.MaxTunes != 3 || source.Key != source.Locator || !validXtreamOpaqueKey(source.Key, "xt-") {
		t.Fatalf("source = %#v", source)
	}
	provenance, ok := provider.SourceProvenance(source.Locator)
	if !ok || provenance.ProviderNamespace != "owner.xtream-compatible" || provenance.AccountNamespace != xtreamNamespace ||
		provenance.UpstreamStableID != "100" || provenance.RightsBasis != XtreamRightsOwnerAuthorized || provenance.Attribution != "Synthetic account" {
		t.Fatalf("provenance = %#v, %t", provenance, ok)
	}
	origin, err := provider.Resolve(context.Background(), source.Locator)
	if !errors.Is(err, ErrXtreamStreamUnsupported) || origin.URL != "" || len(origin.Headers) != 0 {
		t.Fatalf("origin = %s, %v", origin.String(), err)
	}
	window := sdk.ScheduleWindow{
		From: time.Date(2027, 1, 1, 0, 10, 0, 0, time.UTC),
		To:   time.Date(2027, 1, 1, 0, 50, 0, 0, time.UTC),
	}
	slots, err := provider.Schedule(context.Background(), window)
	if err != nil || len(slots) != 1 || slots[0].SourceKey != source.Key || slots[0].Title != "Synthetic Bulletin" {
		t.Fatalf("slots = %#v, %v", slots, err)
	}
	for _, call := range fetcher.calls {
		u, parseErr := url.Parse(call.rawURL)
		if parseErr != nil || u.Scheme != "https" || u.Host != "account.example" ||
			u.Query().Get("username") != xtreamUsername || u.Query().Get("password") != xtreamPassword {
			t.Fatalf("call boundary = %#v", call)
		}
	}
}

func TestXtreamIdentityIgnoresOrderCategoryAndNames(t *testing.T) {
	first := newXtreamProvider(t, newFakeXtreamFetcher(t))
	firstSources, err := first.Lineup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	secondFetcher := newFakeXtreamFetcher(t)
	secondFetcher.docs["/base/player_api.php?action=get_live_streams"] = []byte(`[
		{"num":9,"name":"Renamed Sport","stream_type":"live","stream_id":200,"category_id":"1"},
		{"num":8,"name":"Renamed News","stream_type":"live","stream_id":100,"category_id":"2"}]`)
	second := newXtreamProvider(t, secondFetcher)
	secondSources, err := second.Lineup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, source := range firstSources {
		keys[source.Key] = true
	}
	for _, source := range secondSources {
		if !keys[source.Key] {
			t.Fatalf("unstable key %q", source.Key)
		}
	}
}

func TestXtreamConfigurationAndDiagnosticsRedact(t *testing.T) {
	valid := validXtreamConfigForTest()
	if _, err := NewXtreamProvider(valid, nil); !errors.Is(err, ErrInvalidXtreamConfig) {
		t.Fatalf("nil fetcher err = %v", err)
	}
	mutations := map[string]func(*XtreamConfig){
		"empty endpoint":        func(c *XtreamConfig) { c.Endpoint = "" },
		"http":                  func(c *XtreamConfig) { c.Endpoint = "http://account.example" },
		"userinfo":              func(c *XtreamConfig) { c.Endpoint = "https://user:pass@account.example" },
		"query":                 func(c *XtreamConfig) { c.Endpoint += "?secret=1" },
		"fragment":              func(c *XtreamConfig) { c.Endpoint += "#secret" },
		"encoded path":          func(c *XtreamConfig) { c.Endpoint = "https://account.example/%2e%2e" },
		"traversal":             func(c *XtreamConfig) { c.Endpoint = "https://account.example/a/../b" },
		"localhost":             func(c *XtreamConfig) { c.Endpoint = "https://device.local" },
		"private":               func(c *XtreamConfig) { c.Endpoint = "https://192.168.1.2" },
		"trailing host dot":     func(c *XtreamConfig) { c.Endpoint = "https://account.example." },
		"unicode host":          func(c *XtreamConfig) { c.Endpoint = "https://accøunt.example" },
		"username":              func(c *XtreamConfig) { c.Username = "bad/name" },
		"password":              func(c *XtreamConfig) { c.Password = "bad\npassword" },
		"rights":                func(c *XtreamConfig) { c.RightsBasis = "unknown" },
		"namespace":             func(c *XtreamConfig) { c.AccountNamespace = "not-hex" },
		"namespace invalid hex": func(c *XtreamConfig) { c.AccountNamespace = strings.Repeat("g", 32) },
		"attribution":           func(c *XtreamConfig) { c.Attribution = "bad\tattribution" },
		"tunes":                 func(c *XtreamConfig) { c.MaxTunes = 0 },
		"category":              func(c *XtreamConfig) { c.CategoryKeys = []string{"raw-upstream-id"} },
		"duplicate category": func(c *XtreamConfig) {
			key := xtreamOpaqueKey("xtcat-", xtreamNamespace, "1")
			c.CategoryKeys = []string{key, key}
		},
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			cfg := valid
			mutate(&cfg)
			if _, err := NewXtreamProvider(cfg, newFakeXtreamFetcher(t)); !errors.Is(err, ErrInvalidXtreamConfig) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	cfg := valid
	cfg.Endpoint += "/"
	provider, err := NewXtreamProvider(cfg, newFakeXtreamFetcher(t))
	if err != nil || provider.endpoint.String() != xtreamEndpoint {
		t.Fatalf("canonical endpoint = %v, %v", provider.endpoint, err)
	}
	provenance := XtreamProvenance{
		ProviderNamespace: "owner.xtream-compatible", AccountNamespace: xtreamNamespace,
		UpstreamStableID: "100", RightsBasis: XtreamRightsOwnerAuthorized, Attribution: "Synthetic account",
	}
	var provenanceLog bytes.Buffer
	slog.New(slog.NewTextHandler(&provenanceLog, nil)).Info("provenance", "value", provenance)
	for _, rendered := range []string{
		fmt.Sprintf("%+v", cfg), fmt.Sprintf("%#v", cfg), string(mustJSON(t, cfg)),
		fmt.Sprintf("%+v", provider), fmt.Sprintf("%#v", provider), string(mustJSON(t, provider)),
		slogValueString(cfg.LogValue()), slogValueString(provider.LogValue()),
		fmt.Sprintf("%v", provenance), fmt.Sprintf("%+v", provenance), fmt.Sprintf("%#v", provenance), provenance.GoString(),
		fmt.Sprintf("%s", provenance), fmt.Sprintf("%q", provenance), string(mustJSON(t, provenance)),
		slogValueString(provenance.LogValue()), provenanceLog.String(),
	} {
		for _, secret := range []string{xtreamEndpoint, xtreamUsername, xtreamPassword, xtreamNamespace, "Synthetic account"} {
			if strings.Contains(rendered, secret) {
				t.Fatalf("diagnostic leaked %q in %q", secret, rendered)
			}
		}
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func slogValueString(value slog.Value) string {
	return value.String()
}

func TestXtreamAccountFailuresAndOutputPolicy(t *testing.T) {
	tests := map[string]struct {
		account string
		want    error
	}{
		"unauthorized":     {`{"user_info":{"auth":0,"status":"Disabled","exp_date":"0","active_cons":"0","max_connections":"1","allowed_output_formats":["ts"]}}`, ErrXtreamUnauthorized},
		"bad auth":         {`{"user_info":{"auth":"x","status":"Active","exp_date":"0","active_cons":"0","max_connections":"1","allowed_output_formats":["ts"]}}`, ErrXtreamUnauthorized},
		"bad status text":  {`{"user_info":{"auth":1,"status":"bad\nstatus","exp_date":"0","active_cons":"0","max_connections":"1","allowed_output_formats":["ts"]}}`, ErrXtreamResourceLimit},
		"expired":          {`{"user_info":{"auth":1,"status":"Active","exp_date":"1","active_cons":"0","max_connections":"1","allowed_output_formats":["ts"]}}`, ErrXtreamAccountExpired},
		"bad expiry":       {`{"user_info":{"auth":1,"status":"Active","exp_date":"x","active_cons":"0","max_connections":"1","allowed_output_formats":["ts"]}}`, ErrXtreamResourceLimit},
		"expiry overflow":  {`{"user_info":{"auth":1,"status":"Active","exp_date":"99999999999999999999","active_cons":"0","max_connections":"1","allowed_output_formats":["ts"]}}`, ErrXtreamResourceLimit},
		"bad active":       {`{"user_info":{"auth":1,"status":"Active","exp_date":"0","active_cons":"x","max_connections":"1","allowed_output_formats":["ts"]}}`, ErrXtreamResourceLimit},
		"bad maximum":      {`{"user_info":{"auth":1,"status":"Active","exp_date":"0","active_cons":"0","max_connections":"x","allowed_output_formats":["ts"]}}`, ErrXtreamResourceLimit},
		"too many formats": {`{"user_info":{"auth":1,"status":"Active","exp_date":"0","active_cons":"0","max_connections":"1","allowed_output_formats":["a","b","c","d","e","f","g","h","i"]}}`, ErrXtreamResourceLimit},
		"bad format text":  {`{"user_info":{"auth":1,"status":"Active","exp_date":"0","active_cons":"0","max_connections":"1","allowed_output_formats":["bad\nformat"]}}`, ErrXtreamResourceLimit},
		"unsupported":      {`{"user_info":{"auth":1,"status":"Active","exp_date":"0","active_cons":"0","max_connections":"1","allowed_output_formats":["mp4"]}}`, ErrXtreamUnsupportedFormat},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			fetcher := newFakeXtreamFetcher(t)
			fetcher.docs["/base/player_api.php"] = []byte(tc.account)
			_, err := newXtreamProvider(t, fetcher).Lineup(context.Background())
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestXtreamFetchAndJSONBoundaryFailures(t *testing.T) {
	tests := map[string]struct {
		mutate func(*fakeXtreamFetcher)
		want   error
	}{
		"redirect":           {func(f *fakeXtreamFetcher) { f.finalURL = "https://other.example/player_api.php" }, ErrXtreamRedirect},
		"missing receipt":    {func(f *fakeXtreamFetcher) { f.nilFinal = true }, ErrXtreamRedirect},
		"host error":         {func(f *fakeXtreamFetcher) { f.err = errors.New("https://account.example/?password=must-not-leak") }, ErrXtreamRequest},
		"malformed":          {func(f *fakeXtreamFetcher) { f.docs["/base/player_api.php"] = []byte(`{`) }, ErrXtreamResourceLimit},
		"balanced malformed": {func(f *fakeXtreamFetcher) { f.docs["/base/player_api.php"] = []byte(`{]`) }, ErrXtreamRequest},
		"trailing":           {func(f *fakeXtreamFetcher) { f.docs["/base/player_api.php"] = []byte(`{} {}`) }, ErrXtreamRequest},
		"deep": {func(f *fakeXtreamFetcher) {
			f.docs["/base/player_api.php"] = []byte(strings.Repeat("[", MaxXtreamJSONDepth+1) + strings.Repeat("]", MaxXtreamJSONDepth+1))
		}, ErrXtreamResourceLimit},
		"oversized": {func(f *fakeXtreamFetcher) {
			f.docs["/base/player_api.php"] = bytes.Repeat([]byte(" "), MaxXtreamAccountBytes+1)
		}, ErrXtreamResourceLimit},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			fetcher := newFakeXtreamFetcher(t)
			tc.mutate(fetcher)
			_, err := newXtreamProvider(t, fetcher).Lineup(context.Background())
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if strings.Contains(fmt.Sprint(err), xtreamPassword) || strings.Contains(fmt.Sprint(err), "must-not-leak") {
				t.Fatalf("error leaked credential: %v", err)
			}
		})
	}
}

func TestXtreamCategoryAndStreamResourceFailures(t *testing.T) {
	tests := map[string]struct {
		path string
		body string
	}{
		"bad category id":      {"/base/player_api.php?action=get_live_categories", `[{"category_id":"0","category_name":"Bad"}]`},
		"bad category name":    {"/base/player_api.php?action=get_live_categories", `[{"category_id":"1","category_name":"bad\nname"}]`},
		"duplicate category":   {"/base/player_api.php?action=get_live_categories", `[{"category_id":"1","category_name":"A"},{"category_id":"1","category_name":"B"}]`},
		"unknown category":     {"/base/player_api.php?action=get_live_streams", `[{"num":1,"name":"Bad","stream_type":"live","stream_id":1,"category_id":"9"}]`},
		"bad stream id":        {"/base/player_api.php?action=get_live_streams", `[{"num":1,"name":"Bad","stream_type":"live","stream_id":0,"category_id":"1"}]`},
		"bad stream name":      {"/base/player_api.php?action=get_live_streams", `[{"num":1,"name":"bad\nname","stream_type":"live","stream_id":1,"category_id":"1"}]`},
		"bad epg id":           {"/base/player_api.php?action=get_live_streams", `[{"num":1,"name":"Bad","stream_type":"live","stream_id":1,"epg_channel_id":"bad\nid","category_id":"1"}]`},
		"direct source":        {"/base/player_api.php?action=get_live_streams", `[{"num":1,"name":"Bad","stream_type":"live","stream_id":1,"category_id":"1","direct_source":"https://other.example/secret"}]`},
		"bad number":           {"/base/player_api.php?action=get_live_streams", `[{"num":"x","name":"Bad","stream_type":"live","stream_id":1,"category_id":"1"}]`},
		"duplicate stream":     {"/base/player_api.php?action=get_live_streams", `[{"num":1,"name":"A","stream_type":"live","stream_id":1,"category_id":"1"},{"num":2,"name":"B","stream_type":"live","stream_id":1,"category_id":"2"}]`},
		"malformed categories": {"/base/player_api.php?action=get_live_categories", `{`},
		"malformed streams":    {"/base/player_api.php?action=get_live_streams", `{`},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			fetcher := newFakeXtreamFetcher(t)
			fetcher.docs[tc.path] = []byte(tc.body)
			_, err := newXtreamProvider(t, fetcher).Lineup(context.Background())
			if !errors.Is(err, ErrXtreamResourceLimit) {
				t.Fatalf("err = %v", err)
			}
		})
	}

	fetcher := newFakeXtreamFetcher(t)
	var categories strings.Builder
	categories.WriteByte('[')
	for i := 1; i <= MaxXtreamCategories+1; i++ {
		if i > 1 {
			categories.WriteByte(',')
		}
		fmt.Fprintf(&categories, `{"category_id":"%d","category_name":"C%d"}`, i, i)
	}
	categories.WriteByte(']')
	fetcher.docs["/base/player_api.php?action=get_live_categories"] = []byte(categories.String())
	if _, err := newXtreamProvider(t, fetcher).Lineup(context.Background()); !errors.Is(err, ErrXtreamResourceLimit) {
		t.Fatalf("category count err = %v", err)
	}

	fetcher = newFakeXtreamFetcher(t)
	var streams strings.Builder
	streams.WriteByte('[')
	for i := 1; i <= sdk.MaxLineupSources+1; i++ {
		if i > 1 {
			streams.WriteByte(',')
		}
		fmt.Fprintf(&streams, `{"num":%d,"name":"S%d","stream_type":"live","stream_id":%d,"category_id":"1"}`, i, i, i)
	}
	streams.WriteByte(']')
	fetcher.docs["/base/player_api.php?action=get_live_streams"] = []byte(streams.String())
	if _, err := newXtreamProvider(t, fetcher).Lineup(context.Background()); !errors.Is(err, ErrXtreamResourceLimit) {
		t.Fatalf("stream count err = %v", err)
	}
}

func TestXtreamCancellationConcurrencyAndAdmission(t *testing.T) {
	provider := newXtreamProvider(t, newFakeXtreamFetcher(t))
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := provider.Lineup(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled lineup err = %v", err)
	}
	for range maxXtreamOperations {
		provider.work <- struct{}{}
	}
	if _, err := provider.Categories(context.Background()); !errors.Is(err, ErrXtreamResourceLimit) {
		t.Fatalf("operation bound err = %v", err)
	}

	block := make(chan struct{})
	fetcher := newFakeXtreamFetcher(t)
	fetcher.block = block
	provider = newXtreamProvider(t, fetcher)
	const callers = 6
	var wg sync.WaitGroup
	wg.Add(callers)
	for range callers {
		go func() {
			defer wg.Done()
			ctx, stop := context.WithTimeout(context.Background(), time.Second)
			defer stop()
			_, _ = provider.Categories(ctx)
		}()
	}
	deadline := time.Now().Add(time.Second)
	for {
		fetcher.mu.Lock()
		active, maximum := fetcher.active, fetcher.maximum
		fetcher.mu.Unlock()
		if active == maxXtreamRequests {
			if maximum > maxXtreamRequests {
				t.Fatalf("maximum = %d", maximum)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("request bound not reached")
		}
		time.Sleep(time.Millisecond)
	}
	close(block)
	wg.Wait()

	provider = newXtreamProvider(t, newFakeXtreamFetcher(t))
	for range maxXtreamRequests {
		provider.tokens <- struct{}{}
	}
	ctx, stop := context.WithTimeout(context.Background(), time.Millisecond)
	defer stop()
	if _, err := provider.Categories(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued deadline err = %v", err)
	}

	fetcher = newFakeXtreamFetcher(t)
	provider = newXtreamProvider(t, fetcher)
	afterCtx, afterCancel := context.WithCancel(context.Background())
	fetcher.after = func(string) { afterCancel() }
	if _, err := provider.Categories(afterCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("post-fetch cancellation err = %v", err)
	}
}

func TestXtreamRefreshRejectsFinalAuthorizationChange(t *testing.T) {
	fetcher := newFakeXtreamFetcher(t)
	fetcher.after = func(key string) {
		if key == "/base/player_api.php?action=get_live_streams" {
			fetcher.docs["/base/player_api.php"] = []byte(`{"user_info":{"auth":0,"status":"Disabled","exp_date":"0","active_cons":"0","max_connections":"1","allowed_output_formats":["ts"]}}`)
			fetcher.after = nil
		}
	}
	if _, err := newXtreamProvider(t, fetcher).Lineup(context.Background()); !errors.Is(err, ErrXtreamUnauthorized) {
		t.Fatalf("final account err = %v", err)
	}
}

func TestXtreamCategoriesRejectFinalAuthorizationChange(t *testing.T) {
	fetcher := newFakeXtreamFetcher(t)
	fetcher.after = func(key string) {
		if key == "/base/player_api.php?action=get_live_categories" {
			fetcher.docs["/base/player_api.php"] = []byte(`{"user_info":{"auth":0,"status":"Disabled","exp_date":"0","active_cons":"0","max_connections":"1","allowed_output_formats":["ts"]}}`)
			fetcher.after = nil
		}
	}
	if _, err := newXtreamProvider(t, fetcher).Categories(context.Background()); !errors.Is(err, ErrXtreamUnauthorized) {
		t.Fatalf("final account err = %v", err)
	}
}

func TestXtreamCategoriesFoundationRejectsMalformedDocument(t *testing.T) {
	fetcher := newFakeXtreamFetcher(t)
	fetcher.docs["/base/player_api.php?action=get_live_categories"] = []byte(`{`)
	if _, err := newXtreamProvider(t, fetcher).Categories(context.Background()); !errors.Is(err, ErrXtreamResourceLimit) {
		t.Fatalf("malformed categories err = %v", err)
	}
}

func TestXtreamRefreshSingleFlightWaitIsCancellable(t *testing.T) {
	provider := newXtreamProvider(t, newFakeXtreamFetcher(t))
	provider.refreshes <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if _, err := provider.Lineup(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("refresh wait err = %v", err)
	}
	<-provider.refreshes
	provider.mu.RLock()
	snapshot := provider.current
	provider.mu.RUnlock()
	if snapshot != nil {
		t.Fatal("cancelled refresh published a stale snapshot")
	}
}

func TestXtreamResolveAndScheduleFailures(t *testing.T) {
	provider := newXtreamProvider(t, newFakeXtreamFetcher(t))
	if _, ok := provider.SourceProvenance("missing"); ok {
		t.Fatal("provenance succeeded without a snapshot")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := provider.Resolve(cancelled, "missing"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled resolve err = %v", err)
	}
	if _, err := provider.Resolve(context.Background(), "missing"); !errors.Is(err, sdk.ErrUnknownLocator) {
		t.Fatalf("unknown locator err = %v", err)
	}
	if _, ok := provider.SourceProvenance("missing"); ok {
		t.Fatal("unknown provenance succeeded")
	}
	if _, err := provider.Schedule(context.Background(), sdk.ScheduleWindow{}); !errors.Is(err, sdk.ErrInvalidScheduleWindow) {
		t.Fatalf("invalid schedule err = %v", err)
	}
	badFetcher := newFakeXtreamFetcher(t)
	badFetcher.docs["/base/player_api.php"] = []byte(`{"user_info":{"auth":0,"status":"Disabled","exp_date":"0","active_cons":"0","max_connections":"1","allowed_output_formats":["ts"]}}`)
	if _, err := newXtreamProvider(t, badFetcher).Resolve(context.Background(), "missing"); !errors.Is(err, ErrXtreamUnauthorized) {
		t.Fatalf("resolve refresh err = %v", err)
	}

	fetcher := newFakeXtreamFetcher(t)
	provider = newXtreamProvider(t, fetcher)
	sources, err := provider.Lineup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	fetcher.docs["/base/player_api.php"] = []byte(`{"user_info":{"auth":1,"status":"Active","exp_date":"4102444800","active_cons":"3","max_connections":"3","allowed_output_formats":["m3u8"]}}`)
	if _, err := provider.Resolve(context.Background(), sources[0].Locator); !errors.Is(err, ErrXtreamTuneLimit) {
		t.Fatalf("tune limit err = %v", err)
	}
	fetcher.docs["/base/player_api.php"] = []byte(`{"user_info":{"auth":1,"status":"Active","exp_date":"4102444800","active_cons":"0","max_connections":"3","allowed_output_formats":["ts"]}}`)
	if _, err := provider.Resolve(context.Background(), sources[0].Locator); !errors.Is(err, ErrXtreamUnsupportedFormat) {
		t.Fatalf("changed format err = %v", err)
	}
	fetcher.docs["/base/player_api.php"] = []byte(`{"user_info":{"auth":0,"status":"Disabled","exp_date":"0","active_cons":"0","max_connections":"1","allowed_output_formats":["ts"]}}`)
	if _, err := provider.Resolve(context.Background(), sources[0].Locator); !errors.Is(err, ErrXtreamUnauthorized) {
		t.Fatalf("resolve account err = %v", err)
	}

	fetcher.docs["/base/player_api.php"] = xtreamFixture(t, "account.json")
	fetcher.docs["/base/xmltv.php"] = []byte(`<tv><bad></tv>`)
	window := sdk.ScheduleWindow{From: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)}
	if _, err := provider.Schedule(context.Background(), window); err == nil {
		t.Fatal("malformed guide succeeded")
	}
}

func TestXtreamScheduleSecurityAndResourceFailures(t *testing.T) {
	window := sdk.ScheduleWindow{From: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)}

	provider := newXtreamProvider(t, newFakeXtreamFetcher(t))
	if slots, err := provider.Schedule(context.Background(), window); err != nil || len(slots) != 1 {
		t.Fatalf("fresh schedule = %#v, %v", slots, err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := provider.Schedule(cancelled, window); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled schedule err = %v", err)
	}
	for range maxXtreamGuides {
		provider.guides <- struct{}{}
	}
	queuedCtx, queuedCancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer queuedCancel()
	if _, err := provider.Schedule(queuedCtx, window); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued guide err = %v", err)
	}

	fetcher := newFakeXtreamFetcher(t)
	fetcher.docs["/base/player_api.php"] = []byte(`{"user_info":{"auth":0,"status":"Disabled","exp_date":"0","active_cons":"0","max_connections":"1","allowed_output_formats":["ts"]}}`)
	if _, err := newXtreamProvider(t, fetcher).Schedule(context.Background(), window); !errors.Is(err, ErrXtreamUnauthorized) {
		t.Fatalf("refresh account err = %v", err)
	}

	fetcher = newFakeXtreamFetcher(t)
	provider = newXtreamProvider(t, fetcher)
	if _, err := provider.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	fetcher.docs["/base/player_api.php"] = []byte(`{"user_info":{"auth":0,"status":"Disabled","exp_date":"0","active_cons":"0","max_connections":"1","allowed_output_formats":["ts"]}}`)
	if _, err := provider.Schedule(context.Background(), window); !errors.Is(err, ErrXtreamUnauthorized) {
		t.Fatalf("schedule account err = %v", err)
	}

	fetcher = newFakeXtreamFetcher(t)
	provider = newXtreamProvider(t, fetcher)
	if _, err := provider.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	fetcher.finalURLs["/base/xmltv.php"] = "https://other.example/xmltv.php"
	if _, err := provider.Schedule(context.Background(), window); !errors.Is(err, ErrXtreamRedirect) {
		t.Fatalf("guide redirect err = %v", err)
	}

	fetcher = newFakeXtreamFetcher(t)
	provider = newXtreamProvider(t, fetcher)
	if _, err := provider.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	fetcher.docs["/base/xmltv.php"] = []byte{0x1f, 0x8b, 0x00}
	if _, err := provider.Schedule(context.Background(), window); err == nil {
		t.Fatal("invalid gzip guide succeeded")
	}

	fetcher = newFakeXtreamFetcher(t)
	provider = newXtreamProvider(t, fetcher)
	if _, err := provider.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	fetcher.docs["/base/xmltv.php"] = gzipXtreamFixture(t, fixtureGuideDocument())
	oldDecodedLimit := xtreamGuideDecodedLimit
	xtreamGuideDecodedLimit = 1
	_, err := provider.Schedule(context.Background(), window)
	xtreamGuideDecodedLimit = oldDecodedLimit
	if !errors.Is(err, ErrXtreamResourceLimit) {
		t.Fatalf("decoded guide limit err = %v", err)
	}

	fetcher = newFakeXtreamFetcher(t)
	provider = newXtreamProvider(t, fetcher)
	if _, err := provider.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	oldRelevantLimit := relevantGuideChannelLimit
	relevantGuideChannelLimit = 0
	_, err = provider.Schedule(context.Background(), window)
	relevantGuideChannelLimit = oldRelevantLimit
	if !errors.Is(err, errGuideResourceLimit) {
		t.Fatalf("guide channel limit err = %v", err)
	}

	fetcher = newFakeXtreamFetcher(t)
	provider = newXtreamProvider(t, fetcher)
	if _, err := provider.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	fetcher.after = func(key string) {
		if key == "/base/xmltv.php" {
			fetcher.docs["/base/player_api.php"] = []byte(`{"user_info":{"auth":0,"status":"Disabled","exp_date":"0","active_cons":"0","max_connections":"1","allowed_output_formats":["ts"]}}`)
			fetcher.after = nil
		}
	}
	if _, err := provider.Schedule(context.Background(), window); !errors.Is(err, ErrXtreamUnauthorized) {
		t.Fatalf("post-guide account err = %v", err)
	}
}

func TestXtreamScheduleTotalDeadlineAndHostileGuideBudgets(t *testing.T) {
	window := sdk.ScheduleWindow{From: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)}

	fetcher := newFakeXtreamFetcher(t)
	provider := newXtreamProvider(t, fetcher)
	if _, err := provider.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	block := make(chan struct{})
	fetcher.block = block
	oldTimeout := xtreamGuideOperationTimeout
	xtreamGuideOperationTimeout = time.Millisecond
	_, err := provider.Schedule(context.Background(), window)
	xtreamGuideOperationTimeout = oldTimeout
	close(block)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("total operation deadline err = %v", err)
	}

	if _, err := xtreamGuideReader(bytes.Repeat([]byte("x"), MaxXtreamGuideBytes+1)); !errors.Is(err, ErrXtreamResourceLimit) {
		t.Fatalf("compressed input limit err = %v", err)
	}

	fetcher = newFakeXtreamFetcher(t)
	provider = newXtreamProvider(t, fetcher)
	if _, err := provider.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	hostile := []byte("<tv>" + strings.Repeat(" ", 2<<20) + "</tv>")
	fetcher.docs["/base/xmltv.php"] = gzipXtreamFixture(t, hostile)
	if _, err := provider.Schedule(context.Background(), window); !errors.Is(err, ErrXtreamResourceLimit) {
		t.Fatalf("expansion ratio err = %v", err)
	}

	fetcher = newFakeXtreamFetcher(t)
	provider = newXtreamProvider(t, fetcher)
	if _, err := provider.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	longTitle := strings.Repeat("t", 32<<10)
	fetcher.docs["/base/xmltv.php"] = []byte(`<tv><channel id="synthetic.news"><display-name>Synthetic News</display-name></channel><programme channel="synthetic.news" start="20270101000000 +0000" stop="20270101003000 +0000"><title>` + longTitle + `</title></programme></tv>`)
	slots, err := provider.Schedule(context.Background(), window)
	if err != nil || len(slots) != 1 || len(slots[0].Title) > 4096 {
		t.Fatalf("scalar budget slots = %#v, %v", slots, err)
	}
}

func fixtureGuideDocument() []byte {
	return []byte(`<?xml version="1.0"?><tv><channel id="synthetic.news"><display-name>Synthetic News</display-name></channel></tv>`)
}

func gzipXtreamFixture(t *testing.T, data []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	writer := gzip.NewWriter(&out)
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestXtreamScalarDepthAndKeyHelpers(t *testing.T) {
	for _, host := range []string{"", strings.Repeat("a", 254), "bad..example", "-bad.example", strings.Repeat("a", 64) + ".example", "bad:port"} {
		if asciiXtreamHost(host) {
			t.Fatalf("invalid host accepted: %q", host)
		}
	}
	if !asciiXtreamHost("2001:4860:4860::8888") || !asciiXtreamHost("account.example") {
		t.Fatal("valid host rejected")
	}
	for _, tc := range []struct {
		raw string
		ok  bool
	}{{`"12"`, true}, {`12`, true}, {`"01"`, false}, {`-1`, false}, {`null`, false}, {`"`, false}, {``, false}} {
		_, ok := xtreamNonNegativeDecimal(json.RawMessage(tc.raw), 2)
		if ok != tc.ok {
			t.Fatalf("scalar %q ok = %t", tc.raw, ok)
		}
	}
	for _, data := range []string{`{"value":"[{}]"}`, `[]`, `{}`} {
		if !xtreamJSONDepthAllowed([]byte(data), MaxXtreamJSONDepth) {
			t.Fatalf("valid depth rejected: %s", data)
		}
	}
	for _, data := range []string{`]`, `"unterminated`, `"escaped\\`} {
		if xtreamJSONDepthAllowed([]byte(data), MaxXtreamJSONDepth) {
			t.Fatalf("invalid depth accepted: %s", data)
		}
	}
	if got := preferredXtreamFormat(map[string]bool{"ts": true}); got != "ts" {
		t.Fatalf("format = %q", got)
	}
	if got := preferredXtreamFormat(nil); got != "" {
		t.Fatalf("format = %q", got)
	}
	if validXtreamOpaqueKey("bad", "xt-") {
		t.Fatal("invalid key accepted")
	}
	if value, ok := xtreamPositiveDecimal(json.RawMessage(`0`), 1); ok || value != "0" {
		t.Fatalf("positive zero = %q, %t", value, ok)
	}
	if _, err := strconv.Atoi("1"); err != nil {
		t.Fatal(err)
	}
}
