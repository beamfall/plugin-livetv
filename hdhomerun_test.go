package livetv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/beamfall/plugin-sdk"
)

const (
	hdhrEndpoint = "http://device.lan"
	hdhrDeviceID = "1234ABCD"
	hdhrSecret   = "fixture-auth-must-never-escape"
)

var hdhrAddress = netip.MustParseAddr("192.168.1.20")

type fakeLANTransport struct {
	binding LANDeviceBinding
	docs    map[string][]byte
	err     error

	mu         sync.Mutex
	redirected bool
	peer       netip.Addr
	finalURL   map[string]string
	calls      []lanCall
	active     int
	maxActive  int
	block      <-chan struct{}
	after      func(string)
}

type lanCall struct {
	path     string
	maxBytes int64
}

func (f *fakeLANTransport) Binding() LANDeviceBinding { return f.binding }

func (f *fakeLANTransport) FetchDeviceDocument(ctx context.Context, request LANDeviceRequest) (LANDeviceDocument, error) {
	path, maxBytes := request.Path, request.MaxBytes
	f.mu.Lock()
	f.calls = append(f.calls, lanCall{path, maxBytes})
	f.active++
	f.maxActive = max(f.maxActive, f.active)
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
			return LANDeviceDocument{}, ctx.Err()
		}
	}
	if f.err != nil {
		return LANDeviceDocument{}, f.err
	}
	rawFinal := hdhrEndpoint + path
	if override := f.finalURL[path]; override != "" {
		rawFinal = override
	}
	final, _ := url.Parse(rawFinal)
	peer := f.peer
	if !peer.IsValid() {
		peer = hdhrAddress
	}
	document := LANDeviceDocument{
		Body:    f.docs[path],
		Receipt: LANDeviceReceipt{FinalURL: final, PeerAddress: peer, Redirected: f.redirected},
	}
	if f.after != nil {
		f.after(path)
	}
	return document, nil
}

func hdhrFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/hdhomerun/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func newFakeLANTransport(t *testing.T) *fakeLANTransport {
	t.Helper()
	binding, err := NewLANDeviceBinding(hdhrEndpoint, hdhrAddress)
	if err != nil {
		t.Fatal(err)
	}
	return &fakeLANTransport{binding: binding, docs: map[string][]byte{
		"/discover.json":      hdhrFixture(t, "discover.json"),
		"/lineup_status.json": hdhrFixture(t, "lineup_status.json"),
		"/lineup.json":        hdhrFixture(t, "lineup.json"),
	}, finalURL: make(map[string]string)}
}

func newHDHRProvider(t *testing.T, transport *fakeLANTransport) *HDHomeRunProvider {
	t.Helper()
	provider, err := NewHDHomeRunProvider(HDHomeRunConfig{DeviceEndpoint: hdhrEndpoint, DeviceID: strings.ToLower(hdhrDeviceID)}, transport)
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestHDHomeRunLineupStatusAndResolve(t *testing.T) {
	transport := newFakeLANTransport(t)
	provider := newHDHRProvider(t, transport)
	sources, err := provider.Lineup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 2 {
		t.Fatalf("Lineup length = %d, want 2 non-DRM sources", len(sources))
	}
	wantCalls := []lanCall{
		{"/discover.json", MaxHDHomeRunDiscoverBytes},
		{"/lineup_status.json", MaxHDHomeRunStatusBytes},
		{"/lineup.json", MaxHDHomeRunLineupBytes},
		{"/discover.json", MaxHDHomeRunDiscoverBytes},
	}
	if fmt.Sprint(transport.calls) != fmt.Sprint(wantCalls) {
		t.Fatalf("bounded API calls = %v, want %v", transport.calls, wantCalls)
	}
	wantKey := hdhrSourceKey(hdhrDeviceID, "2.1")
	if sources[0] != (sdk.LiveSource{Key: wantKey, Number: "2.1", Title: "Synthetic News", Locator: wantKey, MaxTunes: 2}) {
		t.Fatalf("first source = %+v", sources[0])
	}
	origin, err := provider.Resolve(context.Background(), wantKey)
	if !errors.Is(err, ErrLANDeviceStreamUnsupported) || origin.URL != "" || len(origin.Headers) != 0 {
		t.Fatalf("Resolve = %+v, %v; want fail-closed unsupported", origin, err)
	}
	status, err := provider.DeviceStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !status.Online || !status.ScanPossible || status.ScanInProgress || status.Source != "Antenna" || status.TunerCount != 2 {
		t.Fatalf("status = %+v", status)
	}
	if fmt.Sprint(provider.cfg, provider.binding, origin) == "" { // exercise redacting formatters
		t.Fatal("unexpected empty formatting")
	}
}

func TestHDHomeRunStableIDsDoNotContainDeviceOrURL(t *testing.T) {
	key := hdhrSourceKey(hdhrDeviceID, "2.1")
	if key != hdhrSourceKey(hdhrDeviceID, "2.1") || strings.Contains(key, hdhrDeviceID) || strings.Contains(key, "2.1") {
		t.Fatalf("unstable or revealing key %q", key)
	}
	if key == hdhrSourceKey(hdhrDeviceID, "7.1") || key == hdhrSourceKey("DEADBEEF", "2.1") {
		t.Fatal("distinct device/channel identities collided")
	}
}

func TestHDHomeRunRejectsRedirectRebindingAndForeignStreams(t *testing.T) {
	for name, mutate := range map[string]func(*fakeLANTransport){
		"redirect":  func(f *fakeLANTransport) { f.redirected = true },
		"final URL": func(f *fakeLANTransport) { f.finalURL["/discover.json"] = "http://metadata.invalid/latest" },
		"rebind":    func(f *fakeLANTransport) { f.peer = netip.MustParseAddr("192.168.1.99") },
	} {
		t.Run(name, func(t *testing.T) {
			transport := newFakeLANTransport(t)
			mutate(transport)
			_, err := newHDHRProvider(t, transport).Lineup(context.Background())
			if !errors.Is(err, ErrInvalidLANDeviceBinding) {
				t.Fatalf("err = %v, want ErrInvalidLANDeviceBinding", err)
			}
		})
	}
	transport := newFakeLANTransport(t)
	transport.docs["/lineup.json"] = []byte(`[{"GuideNumber":"1","GuideName":"Bad","URL":"http://192.168.1.99:5004/auto/v1"}]`)
	if _, err := newHDHRProvider(t, transport).Lineup(context.Background()); !errors.Is(err, ErrHDHomeRunResourceLimit) {
		t.Fatalf("foreign stream err = %v", err)
	}
	transport = newFakeLANTransport(t)
	transport.docs["/lineup.json"] = []byte(`[{"GuideNumber":"1","GuideName":"Bad","URL":"http://192.168.1.20:5004/auto/../admin"}]`)
	if _, err := newHDHRProvider(t, transport).Lineup(context.Background()); !errors.Is(err, ErrHDHomeRunResourceLimit) {
		t.Fatalf("path traversal stream err = %v", err)
	}
}

func TestHDHomeRunDNSNameTuneURLNeverEscapesBoundTransport(t *testing.T) {
	transport := newFakeLANTransport(t)
	transport.docs["/lineup.json"] = []byte(`[{"GuideNumber":"1","GuideName":"DNS Fixture","URL":"http://device.lan:5004/auto/v1"}]`)
	provider := newHDHRProvider(t, transport)
	sources, err := provider.Lineup(context.Background())
	if err != nil || len(sources) != 1 {
		t.Fatalf("Lineup = %v, %v", sources, err)
	}
	origin, err := provider.Resolve(context.Background(), sources[0].Locator)
	if !errors.Is(err, ErrLANDeviceStreamUnsupported) || origin.URL != "" || len(origin.Headers) != 0 {
		t.Fatalf("Resolve exposed re-resolvable DNS origin: %+v, %v", origin, err)
	}
}

func TestHDHomeRunRejectsIdentityAndModelChanges(t *testing.T) {
	transport := newFakeLANTransport(t)
	provider := newHDHRProvider(t, transport)
	if _, err := provider.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	transport.docs["/discover.json"] = []byte(`{"DeviceID":"1234ABCD","ModelNumber":"replacement","LineupURL":"http://device.lan/lineup.json","TunerCount":2}`)
	if _, err := provider.DeviceStatus(context.Background()); !errors.Is(err, ErrHDHomeRunIdentity) {
		t.Fatalf("replacement err = %v", err)
	}
	transport.docs["/discover.json"] = []byte(`{"DeviceID":"DEADBEEF","ModelNumber":"HDHR5-2US","LineupURL":"http://device.lan/lineup.json","TunerCount":2}`)
	if _, err := provider.Lineup(context.Background()); !errors.Is(err, ErrHDHomeRunIdentity) {
		t.Fatalf("identity err = %v", err)
	}

	transport = newFakeLANTransport(t)
	provider = newHDHRProvider(t, transport)
	if _, err := provider.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	transport.docs["/discover.json"] = []byte(`{"DeviceID":"1234ABCD","ModelNumber":"HDHR5-2US","LineupURL":"http://device.lan/lineup.json","TunerCount":1}`)
	if _, err := provider.DeviceStatus(context.Background()); !errors.Is(err, ErrHDHomeRunIdentity) {
		t.Fatalf("tuner-count replacement err = %v", err)
	}
}

func TestHDHomeRunBoundsAndCancellation(t *testing.T) {
	transport := newFakeLANTransport(t)
	provider := newHDHRProvider(t, transport)
	transport.docs["/discover.json"] = bytes.Repeat([]byte("x"), MaxHDHomeRunDiscoverBytes+1)
	if _, err := provider.Lineup(context.Background()); !errors.Is(err, ErrInvalidLANDeviceBinding) {
		t.Fatalf("oversize err = %v", err)
	}
	transport = newFakeLANTransport(t)
	channels := make([]hdhrChannel, sdk.MaxLineupSources+1)
	for i := range channels {
		channels[i] = hdhrChannel{GuideNumber: fmt.Sprint(i), GuideName: "Synthetic", URL: "http://192.168.1.20:5004/auto/v" + fmt.Sprint(i)}
	}
	transport.docs["/lineup.json"], _ = json.Marshal(channels)
	if _, err := newHDHRProvider(t, transport).Lineup(context.Background()); !errors.Is(err, ErrHDHomeRunResourceLimit) {
		t.Fatalf("item cap err = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := newHDHRProvider(t, newFakeLANTransport(t)).Lineup(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel err = %v", err)
	}
	transport = newFakeLANTransport(t)
	transport.docs["/lineup_status.json"] = []byte(`{"ScanInProgress":2,"ScanPossible":1,"Source":"Antenna","SourceList":[]}`)
	if _, err := newHDHRProvider(t, transport).DeviceStatus(context.Background()); !errors.Is(err, ErrHDHomeRunResourceLimit) {
		t.Fatalf("status flag err = %v", err)
	}
}

func TestHDHomeRunRequestConcurrencyIsBounded(t *testing.T) {
	block := make(chan struct{})
	transport := newFakeLANTransport(t)
	transport.block = block
	provider := newHDHRProvider(t, transport)
	const calls = 8
	var wg sync.WaitGroup
	wg.Add(calls)
	for range calls {
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_, _ = provider.DeviceStatus(ctx)
		}()
	}
	deadline := time.Now().Add(time.Second)
	for {
		transport.mu.Lock()
		active, maximum := transport.active, transport.maxActive
		transport.mu.Unlock()
		if active == maxHDHomeRunRequests {
			if maximum > maxHDHomeRunRequests {
				t.Fatalf("maximum concurrency = %d", maximum)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("requests did not reach concurrency bound")
		}
		time.Sleep(time.Millisecond)
	}
	close(block)
	wg.Wait()
}

func TestHDHomeRunRedactsConfigBindingErrorsAndDeviceAuth(t *testing.T) {
	transport := newFakeLANTransport(t)
	transport.err = errors.New("GET http://device.lan/discover.json?DeviceAuth=" + hdhrSecret)
	provider := newHDHRProvider(t, transport)
	_, requestErr := provider.Lineup(context.Background())
	var log bytes.Buffer
	slog.New(slog.NewJSONHandler(&log, nil)).Info("config", "config", provider.cfg, "binding", provider.binding)
	document := LANDeviceDocument{Body: []byte(hdhrSecret), Receipt: LANDeviceReceipt{
		FinalURL: transport.binding.endpoint, PeerAddress: hdhrAddress,
	}}
	slog.New(slog.NewJSONHandler(&log, nil)).Info("response", "document", document, "receipt", document.Receipt)
	data, err := json.Marshal(struct {
		Config   HDHomeRunConfig
		Binding  LANDeviceBinding
		Provider *HDHomeRunProvider
		Document LANDeviceDocument
		Receipt  LANDeviceReceipt
	}{provider.cfg, provider.binding, provider, document, document.Receipt})
	if err != nil {
		t.Fatal(err)
	}
	for label, text := range map[string]string{
		"error": requestErr.Error(), "format": fmt.Sprintf("%+v %+v", provider.cfg, provider.binding),
		"json": string(data), "log": log.String(), "provider": fmt.Sprintf("%+v", provider),
		"document": fmt.Sprintf("%+v", document), "receipt": fmt.Sprintf("%+v", document.Receipt),
	} {
		for _, secret := range []string{hdhrSecret, "device.lan", "192.168.1.20", hdhrDeviceID} {
			if strings.Contains(text, secret) {
				t.Fatalf("%s leaks %q: %s", label, secret, text)
			}
		}
	}
}

func TestHDHomeRunProviderStructuredLogIsRedacted(t *testing.T) {
	provider := newHDHRProvider(t, newFakeLANTransport(t))
	var log bytes.Buffer
	slog.New(slog.NewJSONHandler(&log, nil)).Info("provider", "value", provider)
	if strings.Contains(log.String(), hdhrEndpoint) || strings.Contains(log.String(), hdhrDeviceID) {
		t.Fatalf("provider log leaks config: %s", log.String())
	}
}

func TestHDHomeRunScheduleAndResolveErrorPaths(t *testing.T) {
	provider := newHDHRProvider(t, newFakeLANTransport(t))
	now := time.Now()
	if _, err := provider.Schedule(context.Background(), sdk.ScheduleWindow{From: now, To: now}); !errors.Is(err, sdk.ErrInvalidScheduleWindow) {
		t.Fatalf("invalid schedule err = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := provider.Schedule(ctx, sdk.ScheduleWindow{From: now, To: now.Add(time.Hour)}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled schedule err = %v", err)
	}
	if slots, err := provider.Schedule(context.Background(), sdk.ScheduleWindow{From: now, To: now.Add(time.Hour)}); err != nil || slots != nil {
		t.Fatalf("schedule = %v, %v", slots, err)
	}

	transport := newFakeLANTransport(t)
	transport.docs["/lineup.json"] = []byte(`[]`)
	provider = newHDHRProvider(t, transport)
	if _, err := provider.Resolve(context.Background(), "missing"); !errors.Is(err, sdk.ErrUnknownLocator) {
		t.Fatalf("unknown locator err = %v", err)
	}
	transport = newFakeLANTransport(t)
	transport.docs["/lineup.json"] = []byte(`not-json`)
	provider = newHDHRProvider(t, transport)
	if _, err := provider.Resolve(context.Background(), "missing"); err == nil {
		t.Fatal("Resolve accepted an invalid lineup")
	}
	transport = newFakeLANTransport(t)
	provider = newHDHRProvider(t, transport)
	provider.streams["bad"] = "http://other.lan:5004/auto/v1"
	if _, err := provider.Resolve(context.Background(), "bad"); !errors.Is(err, ErrInvalidLANDeviceBinding) {
		t.Fatalf("bad cached stream err = %v", err)
	}
	transport = newFakeLANTransport(t)
	provider = newHDHRProvider(t, transport)
	transport.err = errors.New("offline")
	if _, err := provider.Resolve(context.Background(), "missing"); err == nil {
		t.Fatal("Resolve ignored discovery failure")
	}
}

func TestHDHomeRunValidationAndFetchErrorPaths(t *testing.T) {
	if _, err := NewHDHomeRunProvider(HDHomeRunConfig{DeviceEndpoint: hdhrEndpoint, DeviceID: hdhrDeviceID}, nil); !errors.Is(err, ErrInvalidHDHomeRunConfig) {
		t.Fatalf("nil transport err = %v", err)
	}
	transport := newFakeLANTransport(t)
	for _, id := range []string{"short", "1234ABCG"} {
		if _, err := NewHDHomeRunProvider(HDHomeRunConfig{DeviceEndpoint: hdhrEndpoint, DeviceID: id}, transport); !errors.Is(err, ErrInvalidHDHomeRunConfig) {
			t.Fatalf("device id %q err = %v", id, err)
		}
	}

	tests := []struct {
		name string
		path string
		body string
	}{
		{"discover malformed", "/discover.json", `{`},
		{"discover invalid lineup URL", "/discover.json", `{"DeviceID":"1234ABCD","ModelNumber":"HDHR5-2US","LineupURL":"http://device.lan/%zz","TunerCount":2}`},
		{"discover wrong lineup scheme", "/discover.json", `{"DeviceID":"1234ABCD","ModelNumber":"HDHR5-2US","LineupURL":"ftp://192.168.1.20/lineup.json","TunerCount":2}`},
		{"discover trailing", "/discover.json", string(hdhrFixture(t, "discover.json")) + `{}`},
		{"status malformed", "/lineup_status.json", `{`},
		{"lineup malformed", "/lineup.json", `{`},
		{"status too many sources", "/lineup_status.json", `{"ScanInProgress":0,"ScanPossible":1,"SourceList":["1","2","3","4","5","6","7","8","9","10","11","12","13","14","15","16","17","18","19","20","21","22","23","24","25","26","27","28","29","30","31","32","33"]}`},
		{"status invalid source", "/lineup_status.json", `{"ScanInProgress":0,"ScanPossible":1,"SourceList":[""]}`},
		{"duplicate channel", "/lineup.json", `[{"GuideNumber":"1","GuideName":"One","URL":"http://192.168.1.20:5004/auto/v1"},{"GuideNumber":"1","GuideName":"Duplicate","URL":"http://192.168.1.20:5004/auto/v1"}]`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			transport := newFakeLANTransport(t)
			transport.docs[tc.path] = []byte(tc.body)
			if _, err := newHDHRProvider(t, transport).Lineup(context.Background()); err == nil {
				t.Fatal("Lineup unexpectedly succeeded")
			}
		})
	}

	provider := newHDHRProvider(t, newFakeLANTransport(t))
	for range maxHDHomeRunInflight {
		provider.inflight <- struct{}{}
	}
	if err := provider.fetchJSON(context.Background(), "/discover.json", MaxHDHomeRunDiscoverBytes, &hdhrDiscover{}); !errors.Is(err, ErrHDHomeRunResourceLimit) {
		t.Fatalf("inflight queue limit err = %v", err)
	}
	for range maxHDHomeRunInflight {
		<-provider.inflight
	}
	provider.tokens <- struct{}{}
	provider.tokens <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if err := provider.fetchJSON(ctx, "/discover.json", MaxHDHomeRunDiscoverBytes, &hdhrDiscover{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued deadline err = %v", err)
	}
	<-provider.tokens
	<-provider.tokens

	blocked := make(chan struct{})
	transport = newFakeLANTransport(t)
	transport.block = blocked
	provider = newHDHRProvider(t, transport)
	deadlineContext, deadlineCancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer deadlineCancel()
	if err := provider.fetchJSON(deadlineContext, "/discover.json", MaxHDHomeRunDiscoverBytes, &hdhrDiscover{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("in-request deadline err = %v", err)
	}
}

func TestHDHomeRunLiteralLineupAddressAndReplacementDuringOperation(t *testing.T) {
	transport := newFakeLANTransport(t)
	transport.docs["/discover.json"] = []byte(`{"DeviceID":"1234ABCD","ModelNumber":"HDHR5-2US","LineupURL":"http://192.168.1.20/lineup.json","TunerCount":2}`)
	if _, err := newHDHRProvider(t, transport).Lineup(context.Background()); err != nil {
		t.Fatalf("literal pinned lineup URL: %v", err)
	}

	transport = newFakeLANTransport(t)
	changed := false
	transport.after = func(path string) {
		if path == "/lineup.json" && !changed {
			changed = true
			transport.docs["/discover.json"] = []byte(`{"DeviceID":"DEADBEEF","ModelNumber":"replacement","LineupURL":"http://device.lan/lineup.json","TunerCount":2}`)
		}
	}
	if _, err := newHDHRProvider(t, transport).Lineup(context.Background()); !errors.Is(err, ErrHDHomeRunIdentity) {
		t.Fatalf("mid-lineup replacement err = %v", err)
	}

	transport = newFakeLANTransport(t)
	changed = false
	transport.after = func(path string) {
		if path == "/lineup_status.json" && !changed {
			changed = true
			transport.docs["/discover.json"] = []byte(`{"DeviceID":"DEADBEEF","ModelNumber":"replacement","LineupURL":"http://device.lan/lineup.json","TunerCount":2}`)
		}
	}
	if _, err := newHDHRProvider(t, transport).DeviceStatus(context.Background()); !errors.Is(err, ErrHDHomeRunIdentity) {
		t.Fatalf("mid-status replacement err = %v", err)
	}
}

func TestLANDeviceBindingIsPrivateAndEndpointExact(t *testing.T) {
	if _, err := NewLANDeviceBinding("http://"+strings.Repeat("a", maxLANDeviceEndpointBytes), hdhrAddress); !errors.Is(err, ErrInvalidLANDeviceBinding) {
		t.Fatalf("oversized endpoint err = %v", err)
	}
	for _, address := range []string{"8.8.8.8", "127.0.0.1", "169.254.169.254", "::1", "fe80::1"} {
		if _, err := NewLANDeviceBinding(hdhrEndpoint, netip.MustParseAddr(address)); !errors.Is(err, ErrInvalidLANDeviceBinding) {
			t.Fatalf("address %s err = %v", address, err)
		}
	}
	transport := newFakeLANTransport(t)
	for _, endpoint := range []string{"http://other.lan", "http://device.lan/path", "http://user:pass@device.lan", "ftp://device.lan"} {
		if _, err := NewHDHomeRunProvider(HDHomeRunConfig{DeviceEndpoint: endpoint, DeviceID: hdhrDeviceID}, transport); !errors.Is(err, ErrInvalidHDHomeRunConfig) {
			t.Fatalf("endpoint %q err = %v", endpoint, err)
		}
	}
}

func TestDecodeBoundedArrayStopsAfterLimit(t *testing.T) {
	var doc strings.Builder
	doc.WriteString("[")
	for i := 0; i < 1000; i++ {
		if i > 0 {
			doc.WriteString(",")
		}
		doc.WriteString(`{"GuideNumber":"1"}`)
	}
	doc.WriteString("]")
	decoder := json.NewDecoder(strings.NewReader(doc.String()))
	if _, err := decodeBoundedArray[hdhrChannel](decoder, 10); !errors.Is(err, errTooManyArrayItems) {
		t.Fatalf("err = %v, want errTooManyArrayItems", err)
	}
	if decoder.InputOffset() > int64(11*len(`{"GuideNumber":"1"},`)) {
		t.Fatalf("decoder read %d bytes, want it to stop near the limit", decoder.InputOffset())
	}
	items, err := decodeBoundedArray[hdhrChannel](json.NewDecoder(strings.NewReader(`[{"GuideNumber":"1"},{"GuideNumber":"2"}]`)), 10)
	if err != nil || len(items) != 2 {
		t.Fatalf("items = %v, err = %v", items, err)
	}
}
