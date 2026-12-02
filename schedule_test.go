package livetv

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/beamfall/plugin-livetv/xmltv"
	sdk "github.com/beamfall/plugin-sdk"
)

var testWindow = sdk.ScheduleWindow{
	From: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC),
	To:   time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
}

func gzipped(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func at(hour, minute int) time.Time { return time.Date(2026, 12, 1, hour, minute, 0, 0, time.UTC) }

func TestScheduleFromGuide(t *testing.T) {
	f := fixtureFetcher(t)
	f.docs[testGuideURL] = gzipped(t, fixture(t, "guide.xml"))
	cfg := secretConfig()
	cfg.Groups = nil
	p := newTestProvider(t, cfg, f)
	got, err := p.Schedule(context.Background(), testWindow)
	if err != nil {
		t.Fatal(err)
	}
	news, sport, kids := sourceKey("news.example"), sourceKey("sport.example"), sourceKey("Kids")
	type row struct {
		key, title, rating string
		start, end         time.Time
	}
	want := map[row]bool{
		{news, "Morning Bulletin", "TV-PG", at(9, 0), at(10, 0)}:        true,
		{news, "Midday", "", at(10, 0), at(11, 0)}:                      true,
		{news, "Lunchtime", "Unrated-X", at(11, 0), at(12, 0)}:          true,
		{news + "-2", "Morning Bulletin", "TV-PG", at(9, 0), at(10, 0)}: true,
		{news + "-2", "Midday", "", at(10, 0), at(11, 0)}:               true,
		{news + "-2", "Lunchtime", "Unrated-X", at(11, 0), at(12, 0)}:   true,
		{kids, "Cartoons", "TV-Y", at(9, 30), at(10, 30)}:               true,
		{sport, "Match", "", at(9, 0), at(10, 0)}:                       true,
	}
	if len(got) != len(want) {
		t.Fatalf("Schedule() returned %d slots, want %d: %+v", len(got), len(want), got)
	}
	for i, s := range got {
		r := row{s.SourceKey, s.Title, s.Rating, s.Start, s.End}
		if !want[r] {
			t.Fatalf("unexpected slot %+v", s)
		}
		if i > 0 && got[i-1].SourceKey == s.SourceKey && got[i-1].Start.After(s.Start) {
			t.Fatal("slots are not ordered by key then start")
		}
	}
	first := got[slicesIndex(got, news, "Morning Bulletin")]
	if first.Subtitle != "Headlines" || first.Summary != "The news." || fmt.Sprint(first.Tags) != "[News]" ||
		first.ArtworkRef != "https://img.example.test/bulletin.png" {
		t.Fatalf("slot detail = %+v", first)
	}
	guide := f.calls[len(f.calls)-1]
	if guide.url != testGuideURL || guide.maxBytes != MaxGuideBytes || guide.headers["X-Api-Key"] != testSecret {
		t.Fatalf("guide fetch = %+v", guide)
	}
}

func TestScheduleFallsBackToDisplayNameOnlyWhenGuideIDIsMissing(t *testing.T) {
	playlist := "#EXTM3U\n#EXTINF:-1 tvg-id=\"expected\" tvg-name=\"Shared Name\",Viewer title\nhttps://stream.example.test/live\n"
	alias := `<channel id="alias"><display-name>shared name</display-name></channel>
		<programme channel="alias" start="20261201090000" stop="20261201100000"><title>Name match</title></programme>`
	exactChannel := `<channel id="expected"><display-name>shared name</display-name></channel>`
	exactProgramme := `<programme channel="expected" start="20261201090000" stop="20261201100000"><title>ID match</title></programme>`
	for _, tc := range []struct{ name, contents, title string }{
		{"missing ID", alias, "Name match"},
		{"present ID", exactChannel + alias + exactProgramme, "ID match"},
		{"present ID without programmes", exactChannel + alias, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeFetcher{docs: map[string][]byte{
				testPlaylistURL: []byte(playlist),
				testGuideURL:    []byte("<tv>" + tc.contents + "</tv>"),
			}}
			p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL}, f)
			got, err := p.Schedule(context.Background(), testWindow)
			if err != nil {
				t.Fatal(err)
			}
			if tc.title == "" {
				if len(got) != 0 {
					t.Fatalf("Schedule = %+v, want no slots from the alias", got)
				}
				return
			}
			if len(got) != 1 || got[0].SourceKey != sourceKey("expected") || got[0].Title != tc.title {
				t.Fatalf("Schedule = %+v, want only %s", got, tc.title)
			}
		})
	}
}

func TestScheduleMatchesUnicodeCaseFoldedDisplayNames(t *testing.T) {
	playlist := "#EXTM3U\n#EXTINF:-1 tvg-id=\"old\" tvg-name=\"ΚΟΣΜΟΣ\",Viewer title\nhttps://stream.example.test/live\n"
	guide := `<tv><channel id="new"><display-name>κοσμος</display-name></channel>
		<programme channel="new" start="20261201090000" stop="20261201100000"><title>News</title></programme></tv>`
	f := &fakeFetcher{docs: map[string][]byte{
		testPlaylistURL: []byte(playlist),
		testGuideURL:    []byte(guide),
	}}
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL}, f)
	got, err := p.Schedule(context.Background(), testWindow)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].SourceKey != sourceKey("old") {
		t.Fatalf("Schedule = %+v, want the case-folded match", got)
	}
}

func slicesIndex(slots []sdk.ScheduleSlot, key, title string) int {
	for i, s := range slots {
		if s.SourceKey == key && s.Title == title {
			return i
		}
	}
	return -1
}

func TestScheduleUsesAdvertisedGuideWithoutHeaders(t *testing.T) {
	const hint = "https://guide.example.test/hint.xml"
	f := fixtureFetcher(t)
	f.docs[hint] = fixture(t, "guide.xml")
	cfg := secretConfig()
	cfg.GuideURL = ""
	p := newTestProvider(t, cfg, f)
	if _, err := p.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := p.Schedule(context.Background(), testWindow)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 6 {
		t.Fatalf("slots = %d, want the six News slots", len(got))
	}
	if guide := f.calls[len(f.calls)-1]; guide.url != hint || guide.headers != nil {
		t.Fatalf("guide fetch = %+v, want the hint without headers", guide)
	}
	if len(f.calls) != 2 {
		t.Fatalf("fetches = %d, want the cached lineup reused", len(f.calls))
	}
}

func TestScheduleWithoutGuide(t *testing.T) {
	playlist := "#EXTM3U url-tvg=\"ftp://guide.example.test/x.xml\"\n#EXTINF:-1,One\nhttp://s.example.test/1\n"
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL}, &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist)}})
	got, err := p.Schedule(context.Background(), testWindow)
	if err != nil || got != nil {
		t.Fatalf("Schedule() = %v, %v; want no slots", got, err)
	}
}

func TestScheduleDoesNotExtendEarlierProgrammesPastTheirSuccessor(t *testing.T) {
	f := fixtureFetcher(t)
	f.docs[testGuideURL] = []byte(`<tv>
		<programme channel="news.example" start="20261201090000" stop="20261201100000"><title>In window</title></programme>
		<programme channel="news.example" start="20261201070000" stop="20261201073000"><title>Finished before window</title></programme>
		<programme channel="news.example" start="20261201060000"><title>No explicit stop</title></programme>
	</tv>`)
	p := newTestProvider(t, secretConfig(), f)
	got, err := p.Schedule(context.Background(), testWindow)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Title != "In window" || got[1].Title != "In window" {
		t.Fatalf("Schedule returned stale slots: %+v", got)
	}
}

func TestScheduleIncludesAnImplicitSlotStartingBeforeTheWindow(t *testing.T) {
	f := fixtureFetcher(t)
	f.docs[testGuideURL] = []byte(`<tv>
		<programme channel="news.example" start="20261201120000"><title>After window</title></programme>
		<programme channel="news.example" start="20261201073000"><title>Crosses window start</title></programme>
	</tv>`)
	p := newTestProvider(t, secretConfig(), f)
	got, err := p.Schedule(context.Background(), testWindow)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("Schedule returned %d slots, want one per News source", len(got))
	}
	for _, slot := range got {
		if slot.Title != "Crosses window start" || !slot.Start.Equal(at(7, 30)) || !slot.End.Equal(testWindow.To) {
			t.Fatalf("Schedule returned unexpected slot: %+v", slot)
		}
	}
}

func BenchmarkGuideCollectorProgrammeAfterWindow(b *testing.B) {
	collector := guideCollector{
		ctx: context.Background(), window: testWindow,
		lineup:        &lineup{byGuideID: map[string][]string{"known": {"source-1", "source-2"}}},
		after:         map[string]time.Time{},
		exactGuideIDs: map[string]bool{},
	}
	programme := xmltv.Programme{Channel: "known", Start: testWindow.To}
	b.ReportAllocs()
	for b.Loop() {
		if err := collector.programme(programme); err != nil {
			b.Fatal(err)
		}
	}
}

func TestScheduleErrors(t *testing.T) {
	ctx := context.Background()
	p := newTestProvider(t, secretConfig(), fixtureFetcher(t))
	if _, err := p.Schedule(ctx, sdk.ScheduleWindow{From: testWindow.To, To: testWindow.From}); err == nil {
		t.Fatal("inverted window accepted")
	}

	failing := fixtureFetcher(t)
	failing.err = errors.New("refused")
	if _, err := newTestProvider(t, secretConfig(), failing).Schedule(ctx, testWindow); err == nil {
		t.Fatal("playlist failure not reported")
	}

	for name, guide := range map[string][]byte{
		"missing":  nil,
		"bad gzip": {0x1f, 0x8b, 0, 0},
		"bad xml":  []byte("<tv><programme"),
	} {
		f := fixtureFetcher(t)
		if guide != nil {
			f.docs[testGuideURL] = guide
		}
		_, err := newTestProvider(t, secretConfig(), f).Schedule(ctx, testWindow)
		if err == nil || !strings.Contains(err.Error(), "guide") {
			t.Fatalf("%s: err = %v, want a guide error", name, err)
		}
		assertNoSecret(t, name, err.Error())
	}
}

func TestScheduleRedactsGuideParserErrors(t *testing.T) {
	const privateMetadata = "private-feed-metadata"
	f := fixtureFetcher(t)
	f.docs[testGuideURL] = []byte(`<?xml version="1.0" encoding="` + privateMetadata + `"?><tv/>`)

	slots, err := newTestProvider(t, secretConfig(), f).Schedule(context.Background(), testWindow)
	if slots != nil || err == nil {
		t.Fatalf("Schedule returned %d slots and error %v, want a guide error", len(slots), err)
	}
	for _, format := range []string{"%s", "%q", "%v", "%+v", "%#v"} {
		if rendered := fmt.Sprintf(format, err); strings.Contains(rendered, privateMetadata) {
			t.Errorf("Schedule includes raw guide metadata in an error formatted with %s", format)
		}
	}
	if errors.Unwrap(err) == nil {
		t.Fatal("Schedule discarded the parser error")
	}
}

func TestScheduleDecodedGuideCap(t *testing.T) {
	old := guideDecodedLimit
	guideDecodedLimit = 64
	t.Cleanup(func() { guideDecodedLimit = old })
	f := fixtureFetcher(t)
	f.docs[testGuideURL] = gzipped(t, fixture(t, "guide.xml"))
	_, err := newTestProvider(t, secretConfig(), f).Schedule(context.Background(), testWindow)
	if !errors.Is(err, errTooLarge) {
		t.Fatalf("err = %v, want errTooLarge", err)
	}
	r := &cappedReader{r: strings.NewReader("abc"), left: -1}
	if _, err := r.Read(make([]byte, 4)); !errors.Is(err, errTooLarge) {
		t.Fatalf("exhausted reader err = %v", err)
	}
}

// lateCancel reports cancellation once Err has been asked more than n
// times, so a test can end the context after the fetch, mid-parse.
type lateCancel struct {
	context.Context
	n int
}

func (c *lateCancel) Err() error {
	if c.n--; c.n < 0 {
		return context.Canceled
	}
	return nil
}

func TestScheduleStopsWhenCancelledMidParse(t *testing.T) {
	f := fixtureFetcher(t)
	f.docs[testGuideURL] = fixture(t, "guide.xml")
	p := newTestProvider(t, secretConfig(), f)
	if _, err := p.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Two Err calls cover the fetch; the first programme sees the cancel.
	_, err := p.Schedule(&lateCancel{Context: context.Background(), n: 2}, testWindow)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestScheduleCapsSlotsPerSource(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<tv><channel id="news.example"><display-name>News</display-name></channel>`)
	start := testWindow.From
	for range maxProgrammesPerChannel + 10 {
		fmt.Fprintf(&b, `<programme start="%s" channel="news.example"><title>P</title></programme>`, start.Format("20060102150405 -0700"))
		start = start.Add(time.Minute)
	}
	b.WriteString(`</tv>`)
	f := fixtureFetcher(t)
	f.docs[testGuideURL] = []byte(b.String())
	window := sdk.ScheduleWindow{From: testWindow.From, To: testWindow.From.Add(7 * 24 * time.Hour)}
	got, err := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL, Groups: []string{"Sport"}}, f).Schedule(context.Background(), window)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("slots for a filtered-out channel = %d", len(got))
	}
	got, err = newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL, Groups: []string{"News"}}, f).Schedule(context.Background(), window)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2*sdk.MaxSlotsPerLiveSource {
		t.Fatalf("slots = %d, want %d per source", len(got), sdk.MaxSlotsPerLiveSource)
	}
}

func TestScheduleCapsSlotsAcrossGuideAliasesForTheSameSource(t *testing.T) {
	playlist := "#EXTM3U\n#EXTINF:-1 tvg-name=\"One Source\",One Source\nhttps://stream.example.test/live\n"
	perAlias := sdk.MaxSlotsPerLiveSource/2 + 10
	var guide strings.Builder
	guide.WriteString(`<tv>
		<channel id="later"><display-name>One Source</display-name></channel>
		<channel id="earlier"><display-name>One Source</display-name></channel>
		<channel id="no-stop"><display-name>One Source</display-name></channel>
		<programme channel="no-stop" start="20261201080000"><title>Missing stop</title></programme>`)
	for _, alias := range []struct {
		id    string
		first int
	}{{"later", 1}, {"earlier", 0}} {
		for i := range perAlias {
			start := testWindow.From.Add(time.Duration(alias.first+2*i) * time.Minute)
			fmt.Fprintf(&guide, `<programme channel="%s" start="%s" stop="%s"><title>Programme</title></programme>`,
				alias.id, start.Format("20060102150405"), start.Add(time.Minute).Format("20060102150405"))
		}
	}
	guide.WriteString("</tv>")
	fetcher := &fakeFetcher{docs: map[string][]byte{
		testPlaylistURL: []byte(playlist),
		testGuideURL:    []byte(guide.String()),
	}}
	window := sdk.ScheduleWindow{From: testWindow.From, To: testWindow.From.Add(7 * 24 * time.Hour)}
	provider := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL}, fetcher)
	slots, err := provider.Schedule(context.Background(), window)
	if err != nil {
		t.Fatal(err)
	}
	if len(slots) != sdk.MaxSlotsPerLiveSource {
		t.Fatalf("got %d slots for one source, want %d", len(slots), sdk.MaxSlotsPerLiveSource)
	}
	for i, slot := range slots {
		if want := window.From.Add(time.Duration(i) * time.Minute); !slot.Start.Equal(want) {
			t.Fatalf("slot %d starts at %v, want %v", i, slot.Start, want)
		}
	}
}

// A programme with no stop ends where the next programme begins, including
// when that next programme starts after the window: its slot must not vanish
// just because the window ends before the next programme.
func TestScheduleInfersStopFromProgrammeAfterWindow(t *testing.T) {
	guide := `<tv><channel id="news.example"><display-name>News</display-name></channel>` +
		`<programme start="20261201110000 +0000" channel="news.example"><title>Last In Window</title></programme>` +
		`<programme start="20261201140000 +0000" channel="news.example"><title>Later</title></programme>` +
		`<programme start="20261201130000 +0000" channel="news.example"><title>Nearer</title></programme>` +
		`</tv>`
	f := fixtureFetcher(t)
	f.docs[testGuideURL] = []byte(guide)
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL, Groups: []string{"News"}}, f)
	got, err := p.Schedule(context.Background(), testWindow)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 { // the News channel and its backup share the guide id
		t.Fatalf("slots = %+v, want the one in-window programme on each of two sources", got)
	}
	for _, s := range got {
		if s.Title != "Last In Window" || !s.Start.Equal(at(11, 0)) || !s.End.Equal(at(13, 0)) {
			t.Fatalf("slot = %+v, want Last In Window 11:00-13:00 (stop from the nearest later programme)", s)
		}
	}
}
