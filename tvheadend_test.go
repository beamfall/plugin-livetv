package livetv

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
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
	tvhEndpoint = "http://tvh.lan:9981"
	tvhUsername = "synthetic-owner"
	tvhPassword = "synthetic-password"
)

var tvhAddress = netip.MustParseAddr("192.168.1.30")

type fakeTVHTransport struct {
	binding LANDeviceBinding
	docs    map[string][]byte
	err     error

	mu         sync.Mutex
	requests   []LANDeviceRequest
	redirected bool
	peer       netip.Addr
	finalURL   map[string]string
	active     int
	maxActive  int
	block      <-chan struct{}
	after      func(string)
}

func (f *fakeTVHTransport) Binding() LANDeviceBinding { return f.binding }

func (f *fakeTVHTransport) FetchDeviceDocument(ctx context.Context, request LANDeviceRequest) (LANDeviceDocument, error) {
	f.mu.Lock()
	request.Headers = cloneHeaders(request.Headers)
	f.requests = append(f.requests, request)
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
	rawFinal := f.binding.endpoint.String() + request.Path
	if override := f.finalURL[request.Path]; override != "" {
		rawFinal = override
	}
	final, _ := url.Parse(rawFinal)
	peer := f.peer
	if !peer.IsValid() {
		peer = tvhAddress
	}
	document := LANDeviceDocument{
		Body:    f.docs[request.Path],
		Receipt: LANDeviceReceipt{FinalURL: final, PeerAddress: peer, Redirected: f.redirected},
	}
	if f.after != nil {
		f.after(request.Path)
	}
	return document, nil
}

func tvhFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/tvheadend/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func syntheticTVHIdentity(t *testing.T) string {
	t.Helper()
	identity, err := TVHeadendServerIdentity("Tvheadend", "4.3-synthetic", "", 19)
	if err != nil {
		t.Fatal(err)
	}
	return identity
}

func newFakeTVHTransport(t *testing.T) *fakeTVHTransport {
	t.Helper()
	binding, err := NewLANDeviceBinding(tvhEndpoint, tvhAddress)
	if err != nil {
		t.Fatal(err)
	}
	gridPath := "/api/channel/grid?start=0&limit=" + strconv.Itoa(sdk.MaxLineupSources+1)
	return &fakeTVHTransport{
		binding: binding,
		docs: map[string][]byte{
			"/api/serverinfo": tvhFixture(t, "serverinfo.json"),
			gridPath:          tvhFixture(t, "channels.json"),
		},
		finalURL: make(map[string]string),
	}
}

func newTVHProvider(t *testing.T, transport *fakeTVHTransport) *TVHeadendProvider {
	t.Helper()
	provider, err := NewTVHeadendProvider(TVHeadendConfig{
		Endpoint: tvhEndpoint, Username: tvhUsername, Password: tvhPassword,
		ServerIdentity: syntheticTVHIdentity(t), MaxTunes: 3,
	}, transport)
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestTVHeadendLineupStatusAndFailClosedResolve(t *testing.T) {
	transport := newFakeTVHTransport(t)
	provider := newTVHProvider(t, transport)
	sources, err := provider.Lineup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 2 {
		t.Fatalf("Lineup length = %d, want 2 enabled channels", len(sources))
	}
	wantKey := tvhSourceKey(syntheticTVHIdentity(t), "11111111111111111111111111111111")
	want := sdk.LiveSource{Key: wantKey, Number: "2.1", Title: "Synthetic News", Locator: wantKey, MaxTunes: 3}
	if sources[0] != want {
		t.Fatalf("first source = %+v, want %+v", sources[0], want)
	}
	gridPath := "/api/channel/grid?start=0&limit=" + strconv.Itoa(sdk.MaxLineupSources+1)
	wantPaths := []string{"/api/serverinfo", gridPath, "/api/serverinfo"}
	if len(transport.requests) != len(wantPaths) {
		t.Fatalf("requests = %v", transport.requests)
	}
	credential := "Basic " + base64.StdEncoding.EncodeToString([]byte(tvhUsername+":"+tvhPassword))
	for i, request := range transport.requests {
		wantCredential := credential
		if request.Path == "/api/serverinfo" {
			wantCredential = "" // the identity probe never carries credentials
		}
		if request.Path != wantPaths[i] || request.Headers["Authorization"] != wantCredential {
			t.Fatalf("request %d = %+v", i, request)
		}
	}
	origin, err := provider.Resolve(context.Background(), wantKey)
	if !errors.Is(err, ErrLANDeviceStreamUnsupported) || origin.URL != "" || len(origin.Headers) != 0 {
		t.Fatalf("Resolve = %+v, %v; want fail-closed unsupported", origin, err)
	}
	status, err := provider.DeviceStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !status.Online || status.Source != "TVHeadend" || status.TunerCount != 3 {
		t.Fatalf("status = %+v", status)
	}
}

func TestTVHeadendStableIDsHideIdentityAndUUID(t *testing.T) {
	identity := syntheticTVHIdentity(t)
	uuid := "11111111111111111111111111111111"
	key := tvhSourceKey(identity, uuid)
	if key != tvhSourceKey(identity, uuid) || strings.Contains(key, identity) || strings.Contains(key, uuid) {
		t.Fatalf("unstable or revealing key %q", key)
	}
	if key == tvhSourceKey(identity, "22222222222222222222222222222222") {
		t.Fatal("distinct channels collided")
	}
}

func TestTVHeadendRejectsRedirectFinalURLAndRebinding(t *testing.T) {
	for name, mutate := range map[string]func(*fakeTVHTransport){
		"redirect":  func(f *fakeTVHTransport) { f.redirected = true },
		"final URL": func(f *fakeTVHTransport) { f.finalURL["/api/serverinfo"] = "http://metadata.invalid/latest" },
		"rebind":    func(f *fakeTVHTransport) { f.peer = netip.MustParseAddr("192.168.1.99") },
	} {
		t.Run(name, func(t *testing.T) {
			transport := newFakeTVHTransport(t)
			mutate(transport)
			if _, err := newTVHProvider(t, transport).Lineup(context.Background()); !errors.Is(err, ErrInvalidLANDeviceBinding) {
				t.Fatalf("err = %v, want invalid binding", err)
			}
		})
	}
}

func TestTVHeadendRejectsIdentityChangesBeforeAndDuringWork(t *testing.T) {
	transport := newFakeTVHTransport(t)
	transport.docs["/api/serverinfo"] = []byte(`{"sw_version":"replacement","api_version":19,"name":"Tvheadend","webroot":"","capabilities":[]}`)
	if _, err := newTVHProvider(t, transport).Lineup(context.Background()); !errors.Is(err, ErrTVHeadendIdentity) {
		t.Fatalf("initial identity err = %v", err)
	}

	transport = newFakeTVHTransport(t)
	gridPath := "/api/channel/grid?start=0&limit=" + strconv.Itoa(sdk.MaxLineupSources+1)
	transport.after = func(requestPath string) {
		if requestPath == gridPath {
			transport.docs["/api/serverinfo"] = []byte(`{"sw_version":"replacement","api_version":19,"name":"Tvheadend","webroot":"","capabilities":[]}`)
		}
	}
	provider := newTVHProvider(t, transport)
	if _, err := provider.Lineup(context.Background()); !errors.Is(err, ErrTVHeadendIdentity) {
		t.Fatalf("mid-lineup identity err = %v", err)
	}
	provider.mu.RLock()
	count := len(provider.channels)
	provider.mu.RUnlock()
	if count != 0 {
		t.Fatal("failed lineup replaced cached state")
	}
}

func TestTVHeadendConfigAndValuesRedactSecrets(t *testing.T) {
	transport := newFakeTVHTransport(t)
	transport.err = errors.New("GET " + tvhEndpoint + " Authorization " + tvhPassword)
	provider := newTVHProvider(t, transport)
	_, requestErr := provider.Lineup(context.Background())
	request := LANDeviceRequest{Path: "/api/serverinfo", Headers: map[string]string{"Authorization": tvhPassword}, MaxBytes: 10}
	document := LANDeviceDocument{Body: []byte(tvhPassword), Receipt: LANDeviceReceipt{FinalURL: transport.binding.endpoint, PeerAddress: tvhAddress}}
	value := struct {
		Config   TVHeadendConfig
		Provider *TVHeadendProvider
		Binding  LANDeviceBinding
		Request  LANDeviceRequest
		Document LANDeviceDocument
		Receipt  LANDeviceReceipt
	}{provider.cfg, provider, provider.binding, request, document, document.Receipt}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	slog.New(slog.NewJSONHandler(&log, nil)).Info(
		"values", "config", provider.cfg, "provider", provider, "binding", provider.binding,
		"request", request, "document", document, "receipt", document.Receipt)
	for label, text := range map[string]string{
		"error": requestErr.Error(), "json": string(encoded), "log": log.String(),
		"format": fmt.Sprintf("%+v %+v %+v %+v %+v %+v", provider.cfg, provider, provider.binding, request, document, document.Receipt),
	} {
		for _, secret := range []string{tvhEndpoint, "tvh.lan", tvhAddress.String(), tvhUsername, tvhPassword, provider.cfg.ServerIdentity} {
			if strings.Contains(text, secret) {
				t.Fatalf("%s leaks %q: %s", label, secret, text)
			}
		}
	}
}

func TestTVHeadendBoundsMalformedDataAndCancellation(t *testing.T) {
	gridPath := "/api/channel/grid?start=0&limit=" + strconv.Itoa(sdk.MaxLineupSources+1)
	tests := []struct {
		name string
		path string
		body []byte
	}{
		{"oversize serverinfo", "/api/serverinfo", bytes.Repeat([]byte("x"), MaxTVHeadendServerInfoBytes+1)},
		{"malformed serverinfo", "/api/serverinfo", []byte(`{`)},
		{"trailing serverinfo", "/api/serverinfo", append(tvhFixture(t, "serverinfo.json"), []byte(`{}`)...)},
		{"over total", gridPath, []byte(`{"entries":[],"total":5001}`)},
		{"truncated page", gridPath, []byte(`{"entries":[],"total":1}`)},
		{"invalid uuid", gridPath, []byte(`{"entries":[{"uuid":"bad","enabled":true,"name":"Bad","number":1}],"total":1}`)},
		{"invalid name", gridPath, []byte("{\"entries\":[{\"uuid\":\"11111111111111111111111111111111\",\"enabled\":true,\"name\":\"bad\\nname\",\"number\":1}],\"total\":1}")},
		{"invalid number", gridPath, []byte(`{"entries":[{"uuid":"11111111111111111111111111111111","enabled":true,"name":"Bad","number":1e9}],"total":1}`)},
		{"duplicate", gridPath, []byte(`{"entries":[{"uuid":"11111111111111111111111111111111","enabled":true,"name":"One","number":1},{"uuid":"11111111111111111111111111111111","enabled":true,"name":"Two","number":2}],"total":2}`)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			transport := newFakeTVHTransport(t)
			transport.docs[tc.path] = tc.body
			if _, err := newTVHProvider(t, transport).Lineup(context.Background()); err == nil {
				t.Fatal("Lineup unexpectedly succeeded")
			}
		})
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := newTVHProvider(t, newFakeTVHTransport(t)).Lineup(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled lineup err = %v", err)
	}

	transport := newFakeTVHTransport(t)
	transport.finalURL[gridPath] = "http://other.lan/api/channel/grid"
	if _, err := newTVHProvider(t, transport).Lineup(context.Background()); !errors.Is(err, ErrInvalidLANDeviceBinding) {
		t.Fatalf("grid receipt err = %v", err)
	}
}

func TestTVHeadendRequestConcurrencyIsBounded(t *testing.T) {
	block := make(chan struct{})
	transport := newFakeTVHTransport(t)
	transport.block = block
	provider := newTVHProvider(t, transport)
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
		if active == maxTVHeadendRequests {
			if maximum > maxTVHeadendRequests {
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

func TestTVHeadendScheduleAndUnknownLocator(t *testing.T) {
	provider := newTVHProvider(t, newFakeTVHTransport(t))
	now := time.Now()
	if _, err := provider.Schedule(context.Background(), sdk.ScheduleWindow{From: now, To: now}); !errors.Is(err, sdk.ErrInvalidScheduleWindow) {
		t.Fatalf("invalid window err = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := provider.Schedule(ctx, sdk.ScheduleWindow{From: now, To: now.Add(time.Hour)}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled schedule err = %v", err)
	}
	if slots, err := provider.Schedule(context.Background(), sdk.ScheduleWindow{From: now, To: now.Add(time.Hour)}); err != nil || slots != nil {
		t.Fatalf("Schedule = %v, %v", slots, err)
	}
	transport := newFakeTVHTransport(t)
	transport.docs["/api/channel/grid?start=0&limit="+strconv.Itoa(sdk.MaxLineupSources+1)] = []byte(`{"entries":[],"total":0}`)
	provider = newTVHProvider(t, transport)
	if _, err := provider.Resolve(context.Background(), "missing"); !errors.Is(err, sdk.ErrUnknownLocator) {
		t.Fatalf("unknown locator err = %v", err)
	}

	transport = newFakeTVHTransport(t)
	provider = newTVHProvider(t, transport)
	transport.err = errors.New("offline")
	if _, err := provider.Resolve(context.Background(), "missing"); err == nil {
		t.Fatal("Resolve ignored initial identity failure")
	}

	transport = newFakeTVHTransport(t)
	transport.docs["/api/channel/grid?start=0&limit="+strconv.Itoa(sdk.MaxLineupSources+1)] = []byte(`{`)
	provider = newTVHProvider(t, transport)
	if _, err := provider.Resolve(context.Background(), "missing"); err == nil {
		t.Fatal("Resolve ignored lineup failure")
	}

	transport = newFakeTVHTransport(t)
	provider = newTVHProvider(t, transport)
	provider.channels["known"] = "11111111111111111111111111111111"
	serverInfoCalls := 0
	transport.after = func(requestPath string) {
		if requestPath == "/api/serverinfo" {
			serverInfoCalls++
			if serverInfoCalls == 1 {
				transport.docs[requestPath] = []byte(`{"sw_version":"replacement","api_version":19,"name":"Tvheadend","webroot":"","capabilities":[]}`)
			}
		}
	}
	if _, err := provider.Resolve(context.Background(), "known"); !errors.Is(err, ErrTVHeadendIdentity) {
		t.Fatalf("Resolve post-check err = %v", err)
	}
}

func TestTVHeadendStatusAndServerInfoErrorPaths(t *testing.T) {
	transport := newFakeTVHTransport(t)
	transport.err = errors.New("offline")
	if _, err := newTVHProvider(t, transport).DeviceStatus(context.Background()); err == nil {
		t.Fatal("status ignored initial error")
	}

	transport = newFakeTVHTransport(t)
	calls := 0
	transport.after = func(requestPath string) {
		if requestPath == "/api/serverinfo" {
			calls++
			if calls == 1 {
				transport.docs[requestPath] = []byte(`{"sw_version":"replacement","api_version":19,"name":"Tvheadend","webroot":"","capabilities":[]}`)
			}
		}
	}
	if _, err := newTVHProvider(t, transport).DeviceStatus(context.Background()); !errors.Is(err, ErrTVHeadendIdentity) {
		t.Fatalf("status post-check err = %v", err)
	}

	capabilities := make([]string, MaxTVHeadendCapabilities+1)
	for i := range capabilities {
		capabilities[i] = "cap"
	}
	info := tvhServerInfo{SoftwareVersion: "4.3-synthetic", APIVersion: 19, Name: "Tvheadend", Capabilities: capabilities}
	body, _ := json.Marshal(info)
	transport = newFakeTVHTransport(t)
	transport.docs["/api/serverinfo"] = body
	if _, err := newTVHProvider(t, transport).DeviceStatus(context.Background()); !errors.Is(err, ErrTVHeadendResourceLimit) {
		t.Fatalf("capability count err = %v", err)
	}

	info.Capabilities = []string{"bad\ncapability"}
	body, _ = json.Marshal(info)
	transport = newFakeTVHTransport(t)
	transport.docs["/api/serverinfo"] = body
	if _, err := newTVHProvider(t, transport).DeviceStatus(context.Background()); !errors.Is(err, ErrTVHeadendResourceLimit) {
		t.Fatalf("capability text err = %v", err)
	}
}

func TestTVHeadendConfigBindingAndIdentityValidation(t *testing.T) {
	transport := newFakeTVHTransport(t)
	valid := TVHeadendConfig{Endpoint: tvhEndpoint, Username: tvhUsername, Password: tvhPassword, ServerIdentity: syntheticTVHIdentity(t), MaxTunes: 1}
	if _, err := NewTVHeadendProvider(valid, nil); !errors.Is(err, ErrInvalidTVHeadendConfig) {
		t.Fatalf("nil transport err = %v", err)
	}
	for name, mutate := range map[string]func(*TVHeadendConfig){
		"username colon":   func(c *TVHeadendConfig) { c.Username = "bad:name" },
		"username control": func(c *TVHeadendConfig) { c.Username = "bad\tname" },
		"password empty":   func(c *TVHeadendConfig) { c.Password = "" },
		"password control": func(c *TVHeadendConfig) { c.Password = "bad\npassword" },
		"identity":         func(c *TVHeadendConfig) { c.ServerIdentity = "bad" },
		"tunes":            func(c *TVHeadendConfig) { c.MaxTunes = 0 },
		"endpoint":         func(c *TVHeadendConfig) { c.Endpoint = "http://other.lan:9981" },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := valid
			mutate(&cfg)
			if _, err := NewTVHeadendProvider(cfg, transport); !errors.Is(err, ErrInvalidTVHeadendConfig) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	unicodeConfig := valid
	unicodeConfig.Username = "synthetic-øwner"
	unicodeConfig.Password = "pässword:valid"
	if _, err := NewTVHeadendProvider(unicodeConfig, transport); err != nil {
		t.Fatalf("valid Unicode credentials rejected: %v", err)
	}
	for _, address := range []string{"8.8.8.8", "127.0.0.1", "169.254.169.254", "::1", "fe80::1"} {
		if _, err := NewLANDeviceBinding(tvhEndpoint, netip.MustParseAddr(address)); !errors.Is(err, ErrInvalidLANDeviceBinding) {
			t.Fatalf("address %s err = %v", address, err)
		}
	}
	for _, endpoint := range []string{"ftp://tvh.lan", "http://user:pass@tvh.lan", "http://tvh.lan/a/../b", "http://tvh.lan/%2e%2e"} {
		if _, err := NewLANDeviceBinding(endpoint, tvhAddress); !errors.Is(err, ErrInvalidLANDeviceBinding) {
			t.Fatalf("endpoint %q err = %v", endpoint, err)
		}
	}
	receiptURL, _ := url.Parse(tvhEndpoint + "/api/serverinfo")
	if transport.binding.acceptsReceipt(LANDeviceReceipt{FinalURL: receiptURL, PeerAddress: tvhAddress}, "/not-api") {
		t.Fatal("binding accepted a non-API path")
	}
	if transport.binding.acceptsReceipt(LANDeviceReceipt{FinalURL: receiptURL, PeerAddress: tvhAddress}, "https://attacker.invalid/api/serverinfo") {
		t.Fatal("binding accepted an absolute request URI")
	}
	for _, tc := range []struct {
		name, version, root string
		api                 int
	}{
		{"Wrong", "4.3", "", 19}, {"Tvheadend", "", "", 19}, {"Tvheadend", "4.3", "bad\nroot", 19}, {"Tvheadend", "4.3", "", 0},
	} {
		if _, err := TVHeadendServerIdentity(tc.name, tc.version, tc.root, tc.api); !errors.Is(err, ErrTVHeadendIdentity) {
			t.Fatalf("identity fields %+v err = %v", tc, err)
		}
	}
}

func TestTVHeadendWebRootCanonicalizationAndHeaderNameBounds(t *testing.T) {
	emptyIdentity, err := TVHeadendServerIdentity("Tvheadend", "4.3-synthetic", "", 19)
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"/", "/tvh", "/tvh/"} {
		identity, identityErr := TVHeadendServerIdentity("Tvheadend", "4.3-synthetic", root, 19)
		if identityErr != nil {
			t.Fatalf("root %q: %v", root, identityErr)
		}
		if root == "/" && identity != emptyIdentity {
			t.Fatal("slash and empty web roots have different identities")
		}
	}
	for _, root := range []string{"tvh", "/a/../b", "/%2e%2e"} {
		if _, err := TVHeadendServerIdentity("Tvheadend", "4.3-synthetic", root, 19); !errors.Is(err, ErrTVHeadendIdentity) {
			t.Fatalf("invalid root %q err = %v", root, err)
		}
	}

	binding, err := NewLANDeviceBinding(tvhEndpoint+"/tvh/", tvhAddress)
	if err != nil || binding.endpoint.Path != "/tvh" {
		t.Fatalf("canonical binding = %+v, %v", binding, err)
	}
	transport := newFakeTVHTransport(t)
	transport.binding = binding
	transport.docs["/api/serverinfo"] = []byte(`{"sw_version":"4.3-synthetic","api_version":19,"name":"Tvheadend","webroot":"/tvh/","capabilities":[]}`)
	identity, _ := TVHeadendServerIdentity("Tvheadend", "4.3-synthetic", "/tvh", 19)
	provider, err := NewTVHeadendProvider(TVHeadendConfig{
		Endpoint: tvhEndpoint + "/tvh/", Username: tvhUsername, Password: tvhPassword,
		ServerIdentity: identity, MaxTunes: 1,
	}, transport)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DeviceStatus(context.Background()); err != nil {
		t.Fatalf("canonical webroot status: %v", err)
	}

	request := LANDeviceRequest{Headers: map[string]string{"Z-Last": "secret", "A-First": "secret"}}
	if got := request.String(); !strings.Contains(got, "[A-First Z-Last]") || strings.Contains(got, "secret") {
		t.Fatalf("header formatting = %s", got)
	}
	tooMany := make(map[string]string)
	for i := 0; i <= maxLANRequestHeaders; i++ {
		tooMany[fmt.Sprintf("X-%02d", i)] = "secret"
	}
	if got := lanRequestHeaderNames(tooMany); len(got) != 1 || got[0] != "[invalid]" {
		t.Fatalf("over-limit header names = %v", got)
	}
	if got := lanRequestHeaderNames(map[string]string{"bad\nname": "secret"}); len(got) != 1 || got[0] != "[invalid]" {
		t.Fatalf("control header name = %v", got)
	}
}

func TestTVHeadendEmptyChannelNumberAndActiveRequestDeadline(t *testing.T) {
	gridPath := "/api/channel/grid?start=0&limit=" + strconv.Itoa(sdk.MaxLineupSources+1)
	transport := newFakeTVHTransport(t)
	transport.docs[gridPath] = []byte(`{"entries":[{"uuid":"11111111111111111111111111111111","enabled":true,"name":"No Number"}],"total":1}`)
	sources, err := newTVHProvider(t, transport).Lineup(context.Background())
	if err != nil || len(sources) != 1 || sources[0].Number != "" {
		t.Fatalf("numberless lineup = %v, %v", sources, err)
	}

	blocked := make(chan struct{})
	transport = newFakeTVHTransport(t)
	transport.block = blocked
	provider := newTVHProvider(t, transport)
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if err := provider.fetchJSON(ctx, "/api/serverinfo", MaxTVHeadendServerInfoBytes, &tvhServerInfo{}, false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("active deadline err = %v", err)
	}

	provider = newTVHProvider(t, newFakeTVHTransport(t))
	for range maxTVHeadendRequests {
		provider.tokens <- struct{}{}
	}
	queuedCtx, queuedCancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer queuedCancel()
	if err := provider.fetchJSON(queuedCtx, "/api/serverinfo", MaxTVHeadendServerInfoBytes, &tvhServerInfo{}, false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued cancellation err = %v", err)
	}

	provider = newTVHProvider(t, newFakeTVHTransport(t))
	for range maxTVHeadendInflight {
		provider.inflight <- struct{}{}
	}
	if err := provider.fetchJSON(context.Background(), "/api/serverinfo", MaxTVHeadendServerInfoBytes, &tvhServerInfo{}, false); !errors.Is(err, ErrTVHeadendResourceLimit) {
		t.Fatalf("inflight limit err = %v", err)
	}
}

func TestTVHeadendStreamingGrid(t *testing.T) {
	gridPath := "/api/channel/grid?start=0&limit=" + strconv.Itoa(sdk.MaxLineupSources+1)
	transport := newFakeTVHTransport(t)
	provider := newTVHProvider(t, transport)
	transport.docs[gridPath] = bytes.Replace(transport.docs[gridPath], []byte("{"), []byte(`{"extra":{"nested":[1]},`), 1)
	if _, err := provider.Lineup(t.Context()); err != nil {
		t.Fatalf("unknown fields should be skipped: %v", err)
	}
	for _, body := range []string{"", "[]", `{"entries":false}`, `{"entries":[false]}`, `{"entries":[{}}`, `{"total":{}}`, `{"extra":`} {
		var grid tvhChannelGrid
		if err := decodeTVHChannelGrid(json.NewDecoder(strings.NewReader(body)), &grid); err == nil {
			t.Errorf("accepted malformed grid %q", body)
		}
	}
	transport.docs[gridPath] = []byte(`{"entries":[` + strings.Repeat("{},", sdk.MaxLineupSources) + `{}]}`)
	decoder := json.NewDecoder(bytes.NewReader(transport.docs[gridPath]))
	if err := decodeTVHChannelGrid(decoder, &tvhChannelGrid{}); !errors.Is(err, errTooManyArrayItems) {
		t.Fatalf("oversized grid decoder: got %v, want item limit", err)
	}
	if _, err := provider.Lineup(t.Context()); !errors.Is(err, ErrTVHeadendResourceLimit) {
		t.Fatalf("oversized grid: got %v, want resource limit", err)
	}
}
