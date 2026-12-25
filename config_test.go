package livetv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/beamfall/plugin-livetv/xmltv"
)

const (
	testPlaylistURL = "https://lists.example.test/get.m3u?account=42"
	testGuideURL    = "https://guide.example.test/epg.xml.gz"
	testSecret      = "Bearer s3cret-token"
)

// fakeFetcher serves fixture bytes by address and records each call. Its
// errors name the address, as the host's do, so tests can prove the
// provider hides them.
type fakeFetcher struct {
	docs  map[string][]byte
	err   error
	calls []fetchCall
	hook  func()
}

type fetchCall struct {
	url      string
	headers  map[string]string
	maxBytes int64
}

func (f *fakeFetcher) FetchDocumentLimited(ctx context.Context, rawURL string, headers map[string]string, maxBytes int64, admit func() error) ([]byte, *url.URL, error) {
	f.calls = append(f.calls, fetchCall{rawURL, headers, maxBytes})
	if f.hook != nil {
		f.hook()
	}
	if err := admit(); err != nil {
		return nil, nil, err
	}
	if f.err != nil {
		return nil, nil, fmt.Errorf("fetch %s: %w", rawURL, f.err)
	}
	data, ok := f.docs[rawURL]
	if !ok {
		return nil, nil, fmt.Errorf("fetch %s: 404", rawURL)
	}
	u, _ := url.Parse(rawURL)
	return data, u, nil
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func secretConfig() Config {
	return Config{
		PlaylistURL:     testPlaylistURL,
		PlaylistHeaders: map[string]string{"Authorization": testSecret},
		GuideURL:        testGuideURL,
		GuideHeaders:    map[string]string{"X-Api-Key": testSecret},
		Groups:          []string{"News"},
		MaxTunes:        2,
	}
}

func assertNoSecret(t *testing.T, label, text string) {
	t.Helper()
	for _, secret := range []string{testSecret, "s3cret", "lists.example.test", "guide.example.test", "streams.example.test", "account=42"} {
		if strings.Contains(text, secret) {
			t.Fatalf("%s leaks %q: %s", label, secret, text)
		}
	}
}

func TestConfigRedactsEverywhere(t *testing.T) {
	c := secretConfig()
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		assertNoSecret(t, verb, fmt.Sprintf(verb, c))
	}
	if got := c.String(); !strings.Contains(got, "Authorization") || !strings.Contains(got, "X-Api-Key") || !strings.Contains(got, redacted) {
		t.Fatalf("String() = %s, want header names and the redaction marker", got)
	}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	assertNoSecret(t, "json", string(data))
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("config", "cfg", c)
	assertNoSecret(t, "slog", buf.String())
	if !strings.Contains(buf.String(), "MaxTunes") {
		t.Fatalf("slog output lacks fields: %s", buf.String())
	}
	if got := redactURL(""); got != "" {
		t.Fatalf("redactURL(\"\") = %q, want empty", got)
	}
}

func TestProviderRedactsWhenFormatted(t *testing.T) {
	p := newTestProvider(t, secretConfig(), fixtureFetcher(t))
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		got := fmt.Sprintf(verb, p)
		assertNoSecret(t, verb, got)
		if !strings.Contains(got, redacted) {
			t.Fatalf("%s = %s, want the redaction marker", verb, got)
		}
	}
}

func TestNewProviderValidates(t *testing.T) {
	for name, cfg := range map[string]Config{
		"no playlist":                     {},
		"playlist ftp":                    {PlaylistURL: "ftp://lists.example.test/x.m3u"},
		"playlist userinfo":               {PlaylistURL: "https://user:s3cret@lists.example.test/x.m3u"},
		"playlist relative":               {PlaylistURL: "/x.m3u"},
		"playlist bad":                    {PlaylistURL: "https://lists.example.test/%zz"},
		"guide no host":                   {PlaylistURL: testPlaylistURL, GuideURL: "https:///epg.xml"},
		"negative max tunes":              {PlaylistURL: testPlaylistURL, MaxTunes: -1},
		"playlist header empty name":      {PlaylistURL: testPlaylistURL, PlaylistHeaders: map[string]string{"": testSecret}},
		"playlist header space in name":   {PlaylistURL: testPlaylistURL, PlaylistHeaders: map[string]string{"Bad Name": testSecret}},
		"playlist header colon in name":   {PlaylistURL: testPlaylistURL, PlaylistHeaders: map[string]string{"Bad:Name": testSecret}},
		"playlist header crlf in name":    {PlaylistURL: testPlaylistURL, PlaylistHeaders: map[string]string{"Bad\r\nName": testSecret}},
		"playlist header reserved host":   {PlaylistURL: testPlaylistURL, PlaylistHeaders: map[string]string{"Host": "evil.example.test"}},
		"playlist header reserved length": {PlaylistURL: testPlaylistURL, PlaylistHeaders: map[string]string{"Content-Length": "42"}},
		"playlist header reserved te":     {PlaylistURL: testPlaylistURL, PlaylistHeaders: map[string]string{"TE": "trailers"}},
		"playlist header reserved proxy":  {PlaylistURL: testPlaylistURL, PlaylistHeaders: map[string]string{"Proxy-Authorization": testSecret}},
		"playlist header crlf in value":   {PlaylistURL: testPlaylistURL, PlaylistHeaders: map[string]string{"Authorization": testSecret + "\r\nX-Injected: 1"}},
		"playlist header nul in value":    {PlaylistURL: testPlaylistURL, PlaylistHeaders: map[string]string{"X-Api-Key": "s3cret\x00value"}},
		"guide header invalid name":       {PlaylistURL: testPlaylistURL, GuideURL: testGuideURL, GuideHeaders: map[string]string{"Bad Header": testSecret}},
		"guide header reserved host":      {PlaylistURL: testPlaylistURL, GuideURL: testGuideURL, GuideHeaders: map[string]string{"host": "evil.example.test"}},
		"guide header reserved proxy":     {PlaylistURL: testPlaylistURL, GuideURL: testGuideURL, GuideHeaders: map[string]string{"proxy-s3cret": "1"}},
		"guide header lf in value":        {PlaylistURL: testPlaylistURL, GuideURL: testGuideURL, GuideHeaders: map[string]string{"X-Api-Key": "s3cret\nvalue"}},
	} {
		_, err := NewProvider(cfg, &fakeFetcher{})
		if !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("%s: err = %v, want ErrInvalidConfig", name, err)
		}
		assertNoSecret(t, name, err.Error())
	}
	if _, err := NewProvider(secretConfig(), nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil fetcher: err = %v, want ErrInvalidConfig", err)
	}
	cfg := secretConfig()
	p, err := NewProvider(cfg, &fakeFetcher{})
	if err != nil {
		t.Fatal(err)
	}
	cfg.PlaylistHeaders["Authorization"] = "changed"
	cfg.Groups[0] = "changed"
	if p.cfg.PlaylistHeaders["Authorization"] != testSecret || p.cfg.Groups[0] != "News" {
		t.Fatal("NewProvider shares the caller's maps or slices")
	}
}

func TestSlotRating(t *testing.T) {
	for _, tc := range []struct {
		in   []string
		want string
	}{
		{nil, ""},
		{[]string{"", "  "}, ""},
		{[]string{"TVPG"}, "TV-PG"},
		{[]string{"tv 14"}, "TV-14"},
		{[]string{"tv_y7_fv"}, "TV-Y7"},
		{[]string{"pg13"}, "PG-13"},
		{[]string{"R"}, "R"},
		{[]string{"12A", "PG"}, "PG"},
		{[]string{"", " 12A ", "FSK 16"}, "12A"},
	} {
		var ratings []xmltv.Rating
		for _, v := range tc.in {
			ratings = append(ratings, xmltv.Rating{Value: v})
		}
		if got := slotRating(ratings); got != tc.want {
			t.Fatalf("slotRating(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
