package livetv

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/beamfall/plugin-livetv/m3u"
	sdk "github.com/beamfall/plugin-sdk"
)

func newTestProvider(t *testing.T, cfg Config, f *fakeFetcher) *Provider {
	t.Helper()
	p, err := NewProvider(cfg, f)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func fixtureFetcher(t *testing.T) *fakeFetcher {
	return &fakeFetcher{docs: map[string][]byte{testPlaylistURL: fixture(t, "lineup.m3u")}}
}

func TestLineupFromPlaylist(t *testing.T) {
	f := fixtureFetcher(t)
	cfg := secretConfig()
	cfg.Groups = nil
	p := newTestProvider(t, cfg, f)
	got, err := p.Lineup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	news, backup := fixtureNewsKeys()
	sport, kids := sourceKey("sport.example"), sourceKey("Kids")
	want := []sdk.LiveSource{
		{Key: news, Number: "101", Title: "Example News", ArtworkRef: "https://img.example.test/news.png", Locator: news, MaxTunes: 2},
		{Key: sport, Number: "102", Title: "Example Sport", Locator: sport, MaxTunes: 2},
		{Key: kids, Title: "Kids Channel", Locator: kids, MaxTunes: 2},
		{Key: backup, Title: "Example News Backup", Locator: backup, MaxTunes: 2},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("Lineup() =\n%v\nwant\n%v", got, want)
	}
	for _, s := range got {
		if err := s.Validate(); err != nil {
			t.Fatalf("source %s: %v", s.Key, err)
		}
		assertNoSecret(t, "source", fmt.Sprintf("%+v", s))
	}
	if len(f.calls) != 1 || f.calls[0].maxBytes != MaxPlaylistBytes || f.calls[0].headers["Authorization"] != testSecret {
		t.Fatalf("fetch calls = %+v", f.calls)
	}
}

// fixtureNewsKeys are the keys of the fixture's two entries sharing the
// news.example guide id.
func fixtureNewsKeys() (news, backup string) {
	return variantKey("news.example", "news.example", "Example News", ""), variantKey("news.example", "news.example", "Example News Backup", "")
}

func BenchmarkBuildLineup(b *testing.B) {
	playlist := m3u.Playlist{Entries: make([]m3u.Entry, sdk.MaxLineupSources)}
	for i := range playlist.Entries {
		playlist.Entries[i] = m3u.Entry{
			GuideID: fmt.Sprintf("channel-%d", i),
			Title:   fmt.Sprintf("Channel %d", i),
			URL:     fmt.Sprintf("https://stream.example.test/channel/%d?format=ts", i),
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		if got := buildLineup(playlist, Config{}); len(got.sources) != len(playlist.Entries) {
			b.Fatalf("got %d channels, want %d", len(got.sources), len(playlist.Entries))
		}
	}
}

func TestLineupGroupFilter(t *testing.T) {
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, Groups: []string{"news"}}, fixtureFetcher(t))
	got, err := p.Lineup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Title != "Example News" || got[1].Title != "Example News Backup" {
		t.Fatalf("Lineup() = %v, want the two News entries", got)
	}
}

func TestLineupNumbersByPositionWithoutChannelNumbers(t *testing.T) {
	playlist := "#EXTM3U\n#EXTINF:-1,One\nhttp://s.example.test/1\n#EXTINF:-1,Two\nhttp://s.example.test/2\n"
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL}, &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist)}})
	got, err := p.Lineup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Number != "1" || got[1].Number != "2" {
		t.Fatalf("Lineup() = %v, want numbers 1 and 2", got)
	}
}

func TestLineupCapsSources(t *testing.T) {
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for i := range sdk.MaxLineupSources + 5 {
		fmt.Fprintf(&b, "#EXTINF:-1,Channel %d\nhttp://s.example.test/%d\n", i, i)
	}
	l := buildLineup(m3u.Parse([]byte(b.String())), Config{})
	if len(l.sources) != sdk.MaxLineupSources {
		t.Fatalf("sources = %d, want %d", len(l.sources), sdk.MaxLineupSources)
	}
}

func TestLineupFetchErrorIsRedacted(t *testing.T) {
	f := fixtureFetcher(t)
	f.err = errors.New("dial refused")
	p := newTestProvider(t, secretConfig(), f)
	_, err := p.Lineup(context.Background())
	var fe *fetchError
	if !errors.As(err, &fe) || !strings.Contains(err.Error(), "playlist") {
		t.Fatalf("err = %v, want a playlist fetchError", err)
	}
	assertNoSecret(t, "error", err.Error())
	if !strings.Contains(errors.Unwrap(err).Error(), "dial refused") {
		t.Fatalf("cause lost: %v", errors.Unwrap(err))
	}
}

func TestFetchHonoursContextAndSizeCap(t *testing.T) {
	f := fixtureFetcher(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fetch(ctx, f, "playlist", testPlaylistURL, nil, 10); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled fetch err = %v", err)
	}
	_, err := fetch(context.Background(), f, "playlist", testPlaylistURL, nil, 10)
	if !errors.Is(err, errTooLarge) {
		t.Fatalf("oversized fetch err = %v, want errTooLarge", err)
	}
	assertNoSecret(t, "error", err.Error())
}

func TestResolve(t *testing.T) {
	f := fixtureFetcher(t)
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL}, f)
	ctx := context.Background()

	// Resolve with no cached lineup fetches the playlist.
	newsKey, _ := fixtureNewsKeys()
	news, err := p.Resolve(ctx, newsKey)
	if err != nil {
		t.Fatal(err)
	}
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("viewer:s3cret"))
	if news.URL != "https://streams.example.test/news.m3u8" || len(news.Headers) != 1 ||
		news.Headers[0] != (sdk.OriginHeader{Name: "Authorization", Value: basic}) {
		t.Fatalf("news origin URL %q headers %d", news.URL, len(news.Headers))
	}
	assertNoSecret(t, "origin", fmt.Sprintf("%v %+v", news, news.Headers))

	// A cached locator resolves without a fetch.
	sport, err := p.Resolve(ctx, sourceKey("sport.example"))
	if err != nil {
		t.Fatal(err)
	}
	want := []sdk.OriginHeader{{Name: "User-Agent", Value: "BeamfallTest/1.0"}, {Name: "Referer", Value: "https://portal.example.test/"}}
	if sport.URL != "https://streams.example.test/sport.m3u8" || fmt.Sprint(sport.Headers) != fmt.Sprint(want) ||
		sport.Headers[0].Value != want[0].Value || sport.Headers[1].Value != want[1].Value {
		t.Fatalf("sport origin %q %v", sport.URL, sport.Headers)
	}
	if len(f.calls) != 1 {
		t.Fatalf("fetches = %d, want 1", len(f.calls))
	}

	// An unknown locator refetches once, then fails.
	if _, err := p.Resolve(ctx, "ch-missing"); !errors.Is(err, sdk.ErrUnknownLocator) {
		t.Fatalf("unknown locator err = %v", err)
	}
	if len(f.calls) != 2 {
		t.Fatalf("fetches = %d, want 2", len(f.calls))
	}

	// A failed refetch is reported redacted.
	f.err = errors.New("timeout")
	if _, err := p.Resolve(ctx, "ch-missing"); err == nil || strings.Contains(err.Error(), "example.test") {
		t.Fatalf("refetch err = %v", err)
	}
}

func TestResolveRejectsInvalidOrigin(t *testing.T) {
	playlist := "#EXTM3U\n#EXTINF:-1,Bad\n#EXTVLCOPT:http-user-agent=bad\x7fagent\nhttp://s.example.test/1\n"
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL}, &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist)}})
	_, err := p.Resolve(context.Background(), sourceKey("Bad"))
	if !errors.Is(err, sdk.ErrInvalidLiveOrigin) {
		t.Fatalf("err = %v, want ErrInvalidLiveOrigin", err)
	}
}

func TestLineupPreservesLastGoodOnEmptyResponse(t *testing.T) {
	f := fixtureFetcher(t)
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL}, f)
	first, err := p.Lineup(context.Background())
	if err != nil || len(first) == 0 {
		t.Fatalf("initial Lineup() = (%d, %v)", len(first), err)
	}

	f.docs[testPlaylistURL] = []byte{}
	second, err := p.Lineup(context.Background())
	if err != nil {
		t.Fatalf("Lineup() on empty 200 err = %v", err)
	}
	if len(second) != len(first) {
		t.Fatalf("Lineup() wiped last-good lineup: got %d, want %d", len(second), len(first))
	}
}

func TestLineupNonemptyResponseClearsRemovedGroups(t *testing.T) {
	for name, playlist := range map[string]string{
		"other group": "#EXTM3U\n#EXTINF:-1 group-title=\"Sports\",Sport\nhttps://s.example.test/sport\n",
		"header only": "#EXTM3U\n",
	} {
		t.Run(name, func(t *testing.T) {
			f := fixtureFetcher(t)
			p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, Groups: []string{"news"}}, f)
			first, err := p.Lineup(t.Context())
			if err != nil || len(first) == 0 {
				t.Fatalf("initial Lineup() = (%d, %v)", len(first), err)
			}
			f.docs[testPlaylistURL] = []byte(playlist)
			if got, err := p.Lineup(t.Context()); err != nil || len(got) != 0 {
				t.Fatalf("refreshed Lineup() = (%d, %v), want no channels", len(got), err)
			}
			if _, err := p.Resolve(t.Context(), first[0].Key); !errors.Is(err, sdk.ErrUnknownLocator) {
				t.Fatalf("Resolve removed channel: %v, want ErrUnknownLocator", err)
			}
		})
	}
}

func TestGuideReaderEnforcesGzipExpansionRatio(t *testing.T) {
	var buf strings.Builder
	buf.WriteString("<tv>")
	for range 2 << 20 {
		buf.WriteByte(' ')
	}
	buf.WriteString("</tv>")

	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	if _, err := zw.Write([]byte(buf.String())); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	r, err := guideReader(gz.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(r)
	if !errors.Is(err, errTooLarge) {
		t.Fatalf("guideReader expansion err = %v, want errTooLarge", err)
	}
}
