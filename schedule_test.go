package livetv

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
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
	news, backup := fixtureNewsKeys()
	sport, kids := sourceKey("sport.example"), sourceKey("Kids")
	type row struct {
		key, title, rating string
		start, end         time.Time
	}
	want := map[row]bool{
		{news, "Morning Bulletin", "TV-PG", at(9, 0), at(10, 0)}:   true,
		{news, "Midday", "", at(10, 0), at(11, 0)}:                 true,
		{news, "Lunchtime", "Unrated-X", at(11, 0), at(12, 0)}:     true,
		{backup, "Morning Bulletin", "TV-PG", at(9, 0), at(10, 0)}: true,
		{backup, "Midday", "", at(10, 0), at(11, 0)}:               true,
		{backup, "Lunchtime", "Unrated-X", at(11, 0), at(12, 0)}:   true,
		{kids, "Cartoons", "TV-Y", at(9, 30), at(10, 30)}:          true,
		{sport, "Match", "", at(9, 0), at(10, 0)}:                  true,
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
		<programme channel="news.example" start="20261201060000"><title>No explicit stop</title></programme>
		<programme channel="news.example" start="20261201070000" stop="20261201073000"><title>Finished before window</title></programme>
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
	known := &lineup{byGuideID: map[string][]string{"known": {"source-1", "source-2"}}}
	collector := newGuideCollector(b.Context(), known, testWindow)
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
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.Schedule(cancelled, testWindow); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Schedule error = %v", err)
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

func TestScheduleStopsWhenCancelledMidParse(t *testing.T) {
	f := fixtureFetcher(t)
	f.docs[testGuideURL] = fixture(t, "guide.xml")
	p := newTestProvider(t, secretConfig(), f)
	if _, err := p.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.hook = cancel
	_, err := p.Schedule(ctx, testWindow)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	waitForScheduleIdle(t, p)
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

func TestScheduleBoundsRelevantGuideAliases(t *testing.T) {
	old := relevantGuideChannelLimit
	relevantGuideChannelLimit = 2
	t.Cleanup(func() { relevantGuideChannelLimit = old })
	playlist := "#EXTM3U\n#EXTINF:-1 tvg-name=\"Shared\",Shared\nhttps://stream.example.test/live\n"
	guide := `<tv>` +
		`<channel id="private-alias-one"><display-name>Shared</display-name></channel>` +
		`<channel id="private-alias-two"><display-name>Shared</display-name></channel>` +
		`<channel id="private-alias-three"><display-name>Shared</display-name></channel></tv>`
	f := &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist), testGuideURL: []byte(guide)}}
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL}, f)
	slots, err := p.Schedule(context.Background(), testWindow)
	if slots != nil || !errors.Is(err, errGuideResourceLimit) {
		t.Fatalf("Schedule = %v, %v; want a resource-limit error and no slots", slots, err)
	}
	if strings.Contains(err.Error(), "private-alias") {
		t.Fatalf("resource error leaks guide content: %v", err)
	}
}

func TestScheduleBoundsAnExactRelevantGuideChannel(t *testing.T) {
	old := relevantGuideChannelLimit
	relevantGuideChannelLimit = 0
	t.Cleanup(func() { relevantGuideChannelLimit = old })
	f := fixtureFetcher(t)
	f.docs[testGuideURL] = []byte(`<tv><channel id="news.example"><display-name>News</display-name></channel></tv>`)
	slots, err := newTestProvider(t, secretConfig(), f).Schedule(context.Background(), testWindow)
	if slots != nil || !errors.Is(err, errGuideResourceLimit) {
		t.Fatalf("Schedule = %v, %v; want exact-channel resource limit", slots, err)
	}
}

func TestScheduleBoundsDisplayNameAssociationFanout(t *testing.T) {
	old := relevantGuideAssociationLimit
	relevantGuideAssociationLimit = 2
	t.Cleanup(func() { relevantGuideAssociationLimit = old })
	playlist := `#EXTM3U
#EXTINF:-1 tvg-name="Shared",One
https://stream.example.test/one
#EXTINF:-1 tvg-name="Shared",Two
https://stream.example.test/two
#EXTINF:-1 tvg-name="Shared",Three
https://stream.example.test/three
`
	guide := `<tv><channel id="private-alias"><display-name>Shared</display-name></channel></tv>`
	f := &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist), testGuideURL: []byte(guide)}}
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL}, f)
	slots, err := p.Schedule(context.Background(), testWindow)
	if slots != nil || !errors.Is(err, errGuideResourceLimit) {
		t.Fatalf("Schedule = %v, %v; want an association resource-limit error", slots, err)
	}
	if strings.Contains(err.Error(), "private-alias") {
		t.Fatalf("resource error leaks guide content: %v", err)
	}
}

func TestScheduleIgnoresUnmatchedChannelsForTheAggregateBudget(t *testing.T) {
	old := relevantGuideChannelLimit
	relevantGuideChannelLimit = 1
	t.Cleanup(func() { relevantGuideChannelLimit = old })
	var guide strings.Builder
	guide.WriteString(`<tv>`)
	for i := range 100 {
		fmt.Fprintf(&guide, `<channel id="unmatched-%d"><display-name>Other %d</display-name></channel>`, i, i)
	}
	guide.WriteString(`<channel id="news.example"><display-name>News</display-name></channel>`)
	guide.WriteString(`<programme channel="news.example" start="20261201090000" stop="20261201100000"><title>News</title></programme></tv>`)
	f := fixtureFetcher(t)
	f.docs[testGuideURL] = []byte(guide.String())
	slots, err := newTestProvider(t, secretConfig(), f).Schedule(context.Background(), testWindow)
	if err != nil || len(slots) != 2 {
		t.Fatalf("Schedule = %d slots, %v; unmatched guide channels consumed the budget", len(slots), err)
	}
}

func TestScheduleBoundsAggregateRetainedProgrammes(t *testing.T) {
	old := retainedGuideProgrammeLimit
	retainedGuideProgrammeLimit = 2
	t.Cleanup(func() { retainedGuideProgrammeLimit = old })
	guide := `<tv><channel id="news.example"><display-name>News</display-name></channel>` +
		`<programme channel="news.example" start="20261201090000" stop="20261201093000"><title>One</title></programme>` +
		`<programme channel="news.example" start="20261201093000" stop="20261201100000"><title>Two</title></programme>` +
		`<programme channel="news.example" start="20261201100000" stop="20261201103000"><title>Three</title></programme></tv>`
	f := fixtureFetcher(t)
	f.docs[testGuideURL] = []byte(guide)
	slots, err := newTestProvider(t, secretConfig(), f).Schedule(context.Background(), testWindow)
	if slots != nil || !errors.Is(err, errGuideResourceLimit) {
		t.Fatalf("Schedule = %v, %v; want aggregate programme limit", slots, err)
	}
}

func TestGuideCollectorCancellationAndPredecessorLimit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	collector := guideCollector{ctx: ctx}
	if err := collector.programme(xmltv.Programme{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled collector error = %v", err)
	}

	oldChannels, oldProgrammes := relevantGuideChannelLimit, retainedGuideProgrammeLimit
	relevantGuideChannelLimit, retainedGuideProgrammeLimit = 1, 0
	t.Cleanup(func() {
		relevantGuideChannelLimit, retainedGuideProgrammeLimit = oldChannels, oldProgrammes
	})
	collector = guideCollector{
		ctx: context.Background(), window: testWindow,
		lineup:        &lineup{byGuideID: map[string][]string{"known": {"source"}}},
		nameKeys:      map[string][]string{},
		programmes:    map[string][]xmltv.Programme{},
		before:        map[string]xmltv.Programme{},
		after:         map[string]time.Time{},
		exactGuideIDs: map[string]bool{},
		relevant:      map[string]bool{"already": true},
	}
	if err := collector.programme(xmltv.Programme{Channel: "known", Start: testWindow.From}); !errors.Is(err, errGuideResourceLimit) {
		t.Fatalf("programme relevant-channel error = %v", err)
	}
	collector.relevant = map[string]bool{"known": true}
	if err := collector.programme(xmltv.Programme{Channel: "known", Start: testWindow.From.Add(-time.Hour)}); !errors.Is(err, errGuideResourceLimit) {
		t.Fatalf("predecessor programme error = %v", err)
	}
}

func TestScheduleInternalCancellationPaths(t *testing.T) {
	p := newTestProvider(t, secretConfig(), fixtureFetcher(t))
	key := scheduleKey{generation: 1, from: testWindow.From, to: testWindow.To}
	p.lineupGeneration = 2
	if _, _, _, _, err := p.beginSchedule(context.Background(), key); !errors.Is(err, errScheduleInvalidated) {
		t.Fatalf("stale generation begin error = %v", err)
	}
	p.lineupGeneration = 1
	done := make(chan struct{})
	close(done)
	call := &scheduleCall{done: done, slots: []sdk.ScheduleSlot{{Title: "done"}}}
	if slots, err := p.waitSchedule(context.Background(), key, call); err != nil || len(slots) != 1 {
		t.Fatalf("completed wait = %v, %v", slots, err)
	}

	workContext, cancel := context.WithCancel(context.Background())
	call = &scheduleCall{done: make(chan struct{}), cancel: cancel, waiters: 1}
	p.scheduleInflight[key] = call
	p.abandonSchedule(key, call)
	if _, ok := p.scheduleInflight[key]; ok || !errors.Is(workContext.Err(), context.Canceled) {
		t.Fatalf("abandon left call active: present=%v context=%v", ok, workContext.Err())
	}
	call.finished = true
	p.abandonSchedule(key, call)

	queued := &scheduleCall{done: make(chan struct{}), invalidated: true}
	for range cap(p.scheduleWorkTokens) {
		p.scheduleWorkTokens <- struct{}{}
	}
	cancelled, cancelQueued := context.WithCancel(context.Background())
	cancelQueued()
	p.runScheduleWhenReady(cancelled, key, queued, nil, testWindow)
	for range cap(p.scheduleWorkTokens) {
		<-p.scheduleWorkTokens
	}
	if !queued.finished || !errors.Is(queued.err, errScheduleInvalidated) {
		t.Fatalf("invalidated queued call = finished %v, error %v", queued.finished, queued.err)
	}

}

func TestGuideCollectorChannelCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	collector := guideCollector{ctx: ctx}
	if err := collector.channel(xmltv.Channel{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled channel callback error = %v", err)
	}
}

func TestScheduleBoundsAggregateOutputAcrossDuplicateSources(t *testing.T) {
	old := scheduleSlotLimit
	scheduleSlotLimit = 1
	t.Cleanup(func() { scheduleSlotLimit = old })
	guide := `<tv><programme channel="news.example" start="20261201090000" stop="20261201100000"><title>News</title></programme></tv>`
	f := fixtureFetcher(t)
	f.docs[testGuideURL] = []byte(guide)
	slots, err := newTestProvider(t, secretConfig(), f).Schedule(context.Background(), testWindow)
	if slots != nil || !errors.Is(err, errGuideResourceLimit) {
		t.Fatalf("Schedule = %v, %v; want aggregate output limit", slots, err)
	}
}

type blockingGuideFetcher struct {
	mu         sync.Mutex
	docs       map[string][]byte
	guideCalls int
	started    chan struct{}
	release    chan struct{}
	startOnce  sync.Once
}

func (f *blockingGuideFetcher) FetchDocumentLimited(
	ctx context.Context,
	rawURL string,
	_ map[string]string,
	_ int64,
	admit func() error,
) ([]byte, *url.URL, error) {
	if rawURL == testGuideURL {
		f.mu.Lock()
		f.guideCalls++
		f.mu.Unlock()
		f.startOnce.Do(func() { close(f.started) })
		select {
		case <-f.release:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	if err := admit(); err != nil {
		return nil, nil, err
	}
	u, _ := url.Parse(rawURL)
	return f.docs[rawURL], u, nil
}

func (f *blockingGuideFetcher) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.guideCalls
}

func waitForGuideCalls(t *testing.T, f *blockingGuideFetcher, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if f.calls() == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("guide fetches did not reach %d; got %d", want, f.calls())
}

func newBlockingGuideFetcher(t *testing.T) *blockingGuideFetcher {
	t.Helper()
	return &blockingGuideFetcher{
		docs: map[string][]byte{
			testPlaylistURL: fixture(t, "lineup.m3u"),
			testGuideURL:    fixture(t, "guide.xml"),
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
}

func waitForScheduleWaiters(t *testing.T, p *Provider, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		got := 0
		for _, call := range p.scheduleInflight {
			got += call.waiters
		}
		p.mu.Unlock()
		if got == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("schedule waiters did not reach %d", want)
}

func waitForScheduleKeyWaiters(t *testing.T, p *Provider, key scheduleKey, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		call := p.scheduleInflight[key]
		got := 0
		if call != nil {
			got = call.waiters
		}
		p.mu.Unlock()
		if got == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("schedule waiters for %+v did not reach %d", key, want)
}

func waitForScheduleIdle(t *testing.T, p *Provider) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		idle := len(p.scheduleInflight) == 0
		p.mu.Unlock()
		if idle && len(p.scheduleWorkTokens) == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("schedule work did not become idle")
}

func TestConcurrentSchedulesShareGuideWorkAndCloneCachedResults(t *testing.T) {
	f := newBlockingGuideFetcher(t)
	p, err := NewProvider(secretConfig(), f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}

	const callers = 8
	start := make(chan struct{})
	results := make(chan []sdk.ScheduleSlot, callers)
	errs := make(chan error, callers)
	var ready sync.WaitGroup
	ready.Add(callers)
	for range callers {
		go func() {
			ready.Done()
			<-start
			slots, err := p.Schedule(context.Background(), testWindow)
			results <- slots
			errs <- err
		}()
	}
	ready.Wait()
	close(start)
	<-f.started
	waitForScheduleWaiters(t, p, callers)
	close(f.release)

	var first []sdk.ScheduleSlot
	for range callers {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
		slots := <-results
		if len(slots) == 0 {
			t.Fatal("coalesced caller received no slots")
		}
		if first == nil {
			first = slots
		}
	}
	if got := f.calls(); got != 1 {
		t.Fatalf("guide fetches = %d, want one", got)
	}
	first[0].Tags[0] = "mutated"
	cached, err := p.Schedule(context.Background(), testWindow)
	if err != nil {
		t.Fatal(err)
	}
	if cached[0].Tags[0] == "mutated" || f.calls() != 1 {
		t.Fatalf("cached result was shared or refetched: tags=%v calls=%d", cached[0].Tags, f.calls())
	}
}

func TestScheduleWaiterCancellationDoesNotCancelOtherWaiters(t *testing.T) {
	f := newBlockingGuideFetcher(t)
	p, err := NewProvider(secretConfig(), f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() {
		_, err := p.Schedule(ctx, testWindow)
		first <- err
	}()
	<-f.started
	second := make(chan error, 1)
	go func() {
		_, err := p.Schedule(context.Background(), testWindow)
		second <- err
	}()
	waitForScheduleWaiters(t, p, 2)
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter err = %v", err)
	}
	close(f.release)
	if err := <-second; err != nil {
		t.Fatalf("remaining waiter err = %v", err)
	}
	if got := f.calls(); got != 1 {
		t.Fatalf("guide fetches = %d, want one", got)
	}
}

func TestScheduleBoundsDistinctWorkAndCancelsWhileWaitingForAToken(t *testing.T) {
	f := newBlockingGuideFetcher(t)
	p, err := NewProvider(secretConfig(), f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}

	errs := make(chan error, maxConcurrentScheduleWork)
	for offset := range maxConcurrentScheduleWork {
		window := sdk.ScheduleWindow{
			From: testWindow.From.Add(time.Duration(offset) * time.Minute),
			To:   testWindow.To.Add(time.Duration(offset) * time.Minute),
		}
		go func() {
			_, err := p.Schedule(context.Background(), window)
			errs <- err
		}()
	}
	waitForGuideCalls(t, f, maxConcurrentScheduleWork)

	soleWindow := sdk.ScheduleWindow{From: testWindow.From.Add(2 * time.Hour), To: testWindow.To.Add(2 * time.Hour)}
	soleKey := scheduleKey{generation: p.lineupGeneration, from: soleWindow.From, to: soleWindow.To}
	soleContext, cancelSole := context.WithCancel(context.Background())
	soleBlocked := make(chan error, 1)
	go func() {
		_, err := p.Schedule(soleContext, soleWindow)
		soleBlocked <- err
	}()
	waitForScheduleKeyWaiters(t, p, soleKey, 1)
	cancelSole()
	if err := <-soleBlocked; !errors.Is(err, context.Canceled) {
		t.Fatalf("sole blocked Schedule error = %v, want context.Canceled", err)
	}
	waitForScheduleKeyWaiters(t, p, soleKey, 0)

	blockedWindow := sdk.ScheduleWindow{From: testWindow.From.Add(time.Hour), To: testWindow.To.Add(time.Hour)}
	blockedKey := scheduleKey{generation: p.lineupGeneration, from: blockedWindow.From, to: blockedWindow.To}
	ctx, cancel := context.WithCancel(context.Background())
	firstBlocked := make(chan error, 1)
	go func() {
		_, err := p.Schedule(ctx, blockedWindow)
		firstBlocked <- err
	}()
	waitForScheduleKeyWaiters(t, p, blockedKey, 1)
	secondBlocked := make(chan error, 1)
	go func() {
		_, err := p.Schedule(context.Background(), blockedWindow)
		secondBlocked <- err
	}()
	waitForScheduleKeyWaiters(t, p, blockedKey, 2)
	if got := f.calls(); got != maxConcurrentScheduleWork {
		t.Fatalf("guide fetches = %d while tokens are occupied, want %d", got, maxConcurrentScheduleWork)
	}
	cancel()
	if err := <-firstBlocked; !errors.Is(err, context.Canceled) {
		t.Fatalf("blocked Schedule error = %v, want context.Canceled", err)
	}

	close(f.release)
	if err := <-secondBlocked; err != nil {
		t.Fatalf("joined waiter did not finish after the creator cancelled: %v", err)
	}
	for range maxConcurrentScheduleWork {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	waitForScheduleIdle(t, p)
}

func TestScheduleBoundsQueuedDistinctWindowsButStillCoalesces(t *testing.T) {
	old := inflightScheduleLimit
	inflightScheduleLimit = 1
	t.Cleanup(func() { inflightScheduleLimit = old })
	f := newBlockingGuideFetcher(t)
	p, err := NewProvider(secretConfig(), f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	go func() {
		_, err := p.Schedule(context.Background(), testWindow)
		first <- err
	}()
	<-f.started

	distinct := sdk.ScheduleWindow{From: testWindow.From.Add(time.Nanosecond), To: testWindow.To}
	if slots, err := p.Schedule(context.Background(), distinct); slots != nil || !errors.Is(err, errGuideResourceLimit) {
		t.Fatalf("excess distinct window = %v, %v; want resource limit", slots, err)
	}
	joined := make(chan error, 1)
	go func() {
		_, err := p.Schedule(context.Background(), testWindow)
		joined <- err
	}()
	waitForScheduleWaiters(t, p, 2)
	close(f.release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-joined; err != nil {
		t.Fatal(err)
	}
	if got := f.calls(); got != 1 {
		t.Fatalf("guide fetches = %d, want one admitted coalesced call", got)
	}
}

func TestLineupRefreshCancelsInflightOldGeneration(t *testing.T) {
	f := newBlockingGuideFetcher(t)
	p, err := NewProvider(secretConfig(), f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	oldSchedule := make(chan error, 1)
	go func() {
		_, err := p.Schedule(context.Background(), testWindow)
		oldSchedule <- err
	}()
	<-f.started
	if _, err := p.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-oldSchedule; !errors.Is(err, errScheduleInvalidated) {
		t.Fatalf("old-generation schedule error = %v, want invalidated", err)
	}
	waitForScheduleIdle(t, p)
	close(f.release)
	if _, err := p.Schedule(context.Background(), testWindow); err != nil {
		t.Fatalf("new generation schedule: %v", err)
	}
}

func TestScheduleCacheExpiresAndLineupRefreshInvalidatesIt(t *testing.T) {
	f := newBlockingGuideFetcher(t)
	close(f.release)
	p, err := NewProvider(secretConfig(), f)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	p.now = func() time.Time { return now }
	p.scheduleCacheTTL = time.Minute
	if _, err := p.Schedule(context.Background(), testWindow); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Schedule(context.Background(), testWindow); err != nil || f.calls() != 1 {
		t.Fatalf("cache hit = %v, calls %d", err, f.calls())
	}
	now = now.Add(2 * time.Minute)
	if _, err := p.Schedule(context.Background(), testWindow); err != nil || f.calls() != 2 {
		t.Fatalf("expired cache = %v, calls %d", err, f.calls())
	}
	if _, err := p.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Schedule(context.Background(), testWindow); err != nil || f.calls() != 3 {
		t.Fatalf("refreshed lineup cache = %v, calls %d", err, f.calls())
	}
}

func BenchmarkScheduleJoinInFlight(b *testing.B) {
	key := scheduleKey{generation: 1, from: testWindow.From, to: testWindow.To}
	call := &scheduleCall{done: make(chan struct{}), waiters: 1}
	p := &Provider{lineupGeneration: 1, scheduleInflight: map[scheduleKey]*scheduleCall{key: call}}
	b.ReportAllocs()
	for b.Loop() {
		_, cached, joined, workContext, err := p.beginSchedule(context.Background(), key)
		if err != nil || cached || joined != call || workContext != nil {
			b.Fatalf("join = cached %v call %p context %v error %v", cached, joined, workContext, err)
		}
		p.mu.Lock()
		call.waiters--
		p.mu.Unlock()
	}
}

func TestScheduleBoundsExactChannelNameClaims(t *testing.T) {
	// An exact channel's display names count against the association budget
	// too; two names reaching the same source count once.
	old := relevantGuideAssociationLimit
	relevantGuideAssociationLimit = 1
	t.Cleanup(func() { relevantGuideAssociationLimit = old })
	playlist := `#EXTM3U
#EXTINF:-1 tvg-id="exact",Exact
https://stream.example.test/exact
#EXTINF:-1 tvg-name="Alpha",Alpha Title
https://stream.example.test/alpha
#EXTINF:-1 tvg-name="Beta",Beta
https://stream.example.test/beta
`
	guide := `<tv><channel id="exact"><display-name>Alpha</display-name><display-name>Alpha Title</display-name><display-name>Beta</display-name></channel></tv>`
	f := &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist), testGuideURL: []byte(guide)}}
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL}, f)
	slots, err := p.Schedule(context.Background(), testWindow)
	if slots != nil || !errors.Is(err, errGuideResourceLimit) {
		t.Fatalf("Schedule = %v, %v; want an association resource-limit error", slots, err)
	}
}

func TestScheduleRepeatedExactChannelClaimsNamesOnce(t *testing.T) {
	// The same exact channel declared twice is still one claim on "Solo":
	// with Solo's own guide channel that makes two claims, not three.
	playlist := `#EXTM3U
#EXTINF:-1 tvg-id="exact",Exact
https://stream.example.test/exact
#EXTINF:-1 tvg-name="Solo",Solo
https://stream.example.test/solo
`
	declare := `<channel id="exact"><display-name>Solo</display-name></channel>`
	guide := `<tv>` + declare + declare + `<channel id="solo-guide"><display-name>Solo</display-name></channel>` +
		`<programme channel="solo-guide" start="20261201090000" stop="20261201100000"><title>Show</title></programme></tv>`
	f := &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist), testGuideURL: []byte(guide)}}
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL}, f)
	if _, err := p.Schedule(context.Background(), testWindow); err != nil {
		t.Fatal(err)
	}
	conflicts, _ := p.IdentityConflicts()
	want := []IdentityConflict{{Kind: ConflictAmbiguousGuideName, Keys: []string{sourceKey("Solo")}, Count: 2}}
	if fmt.Sprint(conflicts) != fmt.Sprint(want) {
		t.Fatalf("conflicts = %+v, want one exact and one plain claim %+v", conflicts, want)
	}
}

func TestScheduleSurfacesProgrammeMetadata(t *testing.T) {
	playlist := "#EXTM3U\n#EXTINF:-1 tvg-id=\"ch1\",Ch1\nhttps://stream.example.test/ch1\n"
	guide := `<tv>
  <channel id="ch1"><display-name>Ch1</display-name></channel>
  <programme channel="ch1" start="20261201080000 +0000" stop="20261201083000 +0000">
    <title>Onscreen + Subtitle</title>
    <sub-title>Pilot</sub-title>
    <category>Drama</category>
    <episode-num system="xmltv_ns">0.4.0/1</episode-num>
    <episode-num system="onscreen">1x05</episode-num>
    <date>2026</date>
    <live/>
    <premiere/>
    <previously-shown/>
  </programme>
  <programme channel="ch1" start="20261201083000 +0000" stop="20261201090000 +0000">
    <title>XMLTV NS Only</title>
    <episode-num system="xmltv_ns">1.11.0/1</episode-num>
  </programme>
  <programme channel="ch1" start="20261201090000 +0000" stop="20261201093000 +0000">
    <title>Season Only</title>
    <episode-num system="xmltv_ns">2</episode-num>
  </programme>
  <programme channel="ch1" start="20261201093000 +0000" stop="20261201100000 +0000">
    <title>Episode Only</title>
    <episode-num system="xmltv_ns">.6.</episode-num>
  </programme>
  <programme channel="ch1" start="20261201100000 +0000" stop="20261201103000 +0000">
    <title>Fallback System</title>
    <episode-num system="xmltv_ns">-1.x</episode-num>
    <episode-num system="dd_progid">EP01234</episode-num>
  </programme>
</tv>`
	f := &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist), testGuideURL: []byte(guide)}}
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL}, f)
	slots, err := p.Schedule(context.Background(), testWindow)
	if err != nil {
		t.Fatalf("Schedule: %v", err)
	}
	if len(slots) != 5 {
		t.Fatalf("len(slots) = %d, want 5", len(slots))
	}
	if slots[0].Subtitle != "1x05 · Pilot" {
		t.Errorf("slots[0].Subtitle = %q, want %q", slots[0].Subtitle, "1x05 · Pilot")
	}
	wantTags := []string{"Drama", "Live", "Premiere", "Repeat", "2026"}
	if fmt.Sprint(slots[0].Tags) != fmt.Sprint(wantTags) {
		t.Errorf("slots[0].Tags = %v, want %v", slots[0].Tags, wantTags)
	}
	if slots[1].Subtitle != "S02E12" {
		t.Errorf("slots[1].Subtitle = %q, want %q", slots[1].Subtitle, "S02E12")
	}
	if slots[2].Subtitle != "S03" {
		t.Errorf("slots[2].Subtitle = %q, want %q", slots[2].Subtitle, "S03")
	}
	if slots[3].Subtitle != "E07" {
		t.Errorf("slots[3].Subtitle = %q, want %q", slots[3].Subtitle, "E07")
	}
	if slots[4].Subtitle != "-1.x" {
		t.Errorf("slots[4].Subtitle = %q, want %q", slots[4].Subtitle, "-1.x")
	}
}

func TestEpisodeNumsNeverShowDatabaseIDs(t *testing.T) {
	for _, tc := range []struct {
		name string
		nums []xmltv.EpisodeNum
		want string
	}{
		{"film", []xmltv.EpisodeNum{{System: "dd_progid", Value: "MV00012345.0000"}}, ""},
		{"other databases", []xmltv.EpisodeNum{
			{System: "themoviedb.org", Value: "movie/603"},
			{System: "thetvdb.com", Value: "episode/1"},
			{System: "IMDB.com", Value: "title/tt0133093"},
		}, ""},
		{"beside a number", []xmltv.EpisodeNum{
			{System: "dd_progid", Value: "EP00012345.0006"}, {System: "xmltv_ns", Value: "0.5."},
		}, "S01E06"},
		{"other systems", []xmltv.EpisodeNum{
			{System: "dd_progid", Value: "EP00012345.0006"}, {System: "common", Value: "S01E06"},
		}, "S01E06"},
	} {
		if got := formatEpisodeNums(tc.nums); got != tc.want {
			t.Errorf("%s: formatEpisodeNums = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestScheduleRequiresHTTPSForAdvertisedGuideHints(t *testing.T) {
	const (
		httpHint  = "http://guide.example.test/insecure.xml"
		httpsHint = "https://guide.example.test/secure.xml"
	)
	playlist := "#EXTM3U url-tvg=\"" + httpHint + ",https://user:pass@guide.example.test/u.xml," + httpsHint + "\"\n" +
		"#EXTINF:-1 tvg-id=\"news.example\",News\nhttps://stream.example.test/news\n"
	f := &fakeFetcher{docs: map[string][]byte{
		testPlaylistURL: []byte(playlist),
		httpHint:        fixture(t, "guide.xml"),
		httpsHint:       fixture(t, "guide.xml"),
	}}
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL}, f)
	got, err := p.Schedule(context.Background(), testWindow)
	if err != nil || len(got) == 0 {
		t.Fatalf("Schedule() = %d slots, %v; want slots from HTTPS hint", len(got), err)
	}
	guide := f.calls[len(f.calls)-1]
	if guide.url != httpsHint || guide.headers != nil {
		t.Fatalf("guide fetch = %+v, want %s without headers", guide, httpsHint)
	}

	insecureOnly := "#EXTM3U url-tvg=\"" + httpHint + "\" x-tvg-url=\"ftp://guide.example.test/x.xml\"\n" +
		"#EXTINF:-1 tvg-id=\"news.example\",News\nhttps://stream.example.test/news\n"
	f2 := &fakeFetcher{docs: map[string][]byte{
		testPlaylistURL: []byte(insecureOnly),
		httpHint:        fixture(t, "guide.xml"),
	}}
	p2 := newTestProvider(t, Config{PlaylistURL: testPlaylistURL}, f2)
	got2, err := p2.Schedule(context.Background(), testWindow)
	if err != nil || got2 != nil {
		t.Fatalf("insecure-only hint Schedule() = %v, %v; want nil, nil", got2, err)
	}
	if len(f2.calls) != 1 {
		t.Fatalf("insecure-only hint made %d fetches, want only playlist fetch", len(f2.calls))
	}
}

func TestScheduleBoundsRetainedGuideBytes(t *testing.T) {
	if MaxGuideDecodedBytes != 256<<20 {
		t.Fatalf("MaxGuideDecodedBytes = %d, want 256 MiB", MaxGuideDecodedBytes)
	}

	old := retainedGuideBytesLimit
	t.Cleanup(func() { retainedGuideBytesLimit = old })

	// Channel ID alone exceeds budget inside markRelevant.
	retainedGuideBytesLimit = 4
	collector := newGuideCollector(context.Background(), &lineup{byGuideID: map[string][]string{"long-channel-id": {"s1"}}}, testWindow)
	if err := collector.markRelevant("long-channel-id"); !errors.Is(err, errGuideResourceLimit) {
		t.Fatalf("markRelevant over byte budget = %v, want errGuideResourceLimit", err)
	}

	// Programme fields count against retainedGuideBytesLimit.
	sample := xmltv.Programme{
		Channel:     "ch",
		Start:       testWindow.From,
		Stop:        testWindow.To,
		Title:       "title",
		SubTitle:    "sub",
		Desc:        "desc",
		Icon:        "icon",
		Date:        "2026",
		Categories:  []string{"News"},
		Ratings:     []xmltv.Rating{{System: "TV", Value: "PG"}},
		EpisodeNums: []xmltv.EpisodeNum{{System: "xmltv_ns", Value: "0.1."}},
	}
	wantBytes := len("ch") + len("title") + len("sub") + len("desc") + len("icon") + len("2026") +
		len("News") + len("TV") + len("PG") + len("xmltv_ns") + len("0.1.")
	if got := programmeBytes(sample); got != wantBytes {
		t.Fatalf("programmeBytes = %d, want %d", got, wantBytes)
	}

	// In-window programme exceeding budget returns errGuideResourceLimit.
	retainedGuideBytesLimit = int64(len("ch") + wantBytes - 1)
	collector = newGuideCollector(context.Background(), &lineup{byGuideID: map[string][]string{"ch": {"s1"}}}, testWindow)
	if err := collector.programme(sample); !errors.Is(err, errGuideResourceLimit) {
		t.Fatalf("in-window programme over byte budget = %v, want errGuideResourceLimit", err)
	}

	// New predecessor exceeding budget returns errGuideResourceLimit.
	predSmall := xmltv.Programme{Channel: "ch", Start: testWindow.From.Add(-2 * time.Hour), Title: "a"}
	predLarge := xmltv.Programme{Channel: "ch", Start: testWindow.From.Add(-time.Hour), Title: "abcdefghij"}
	retainedGuideBytesLimit = int64(len("ch") + programmeBytes(predSmall) - 1)
	collector = newGuideCollector(context.Background(), &lineup{byGuideID: map[string][]string{"ch": {"s1"}}}, testWindow)
	if err := collector.programme(predSmall); !errors.Is(err, errGuideResourceLimit) {
		t.Fatalf("new predecessor over byte budget = %v, want errGuideResourceLimit", err)
	}

	// Replacing a predecessor with a larger one exceeding budget fails cleanly.
	retainedGuideBytesLimit = int64(len("ch") + programmeBytes(predSmall) + 2)
	collector = newGuideCollector(context.Background(), &lineup{byGuideID: map[string][]string{"ch": {"s1"}}}, testWindow)
	if err := collector.programme(predSmall); err != nil {
		t.Fatalf("initial predecessor failed: %v", err)
	}
	if err := collector.programme(predLarge); !errors.Is(err, errGuideResourceLimit) {
		t.Fatalf("predecessor replacement over byte budget = %v, want errGuideResourceLimit", err)
	}

	// Replacing a predecessor with a smaller one releases bytes.
	predStart := xmltv.Programme{Channel: "ch", Start: testWindow.From.Add(-2 * time.Hour), Title: "longtitle"}
	predTiny := xmltv.Programme{Channel: "ch", Start: testWindow.From.Add(-time.Hour), Title: "x"}
	retainedGuideBytesLimit = int64(len("ch") + programmeBytes(predStart))
	collector = newGuideCollector(context.Background(), &lineup{byGuideID: map[string][]string{"ch": {"s1"}}}, testWindow)
	if err := collector.programme(predStart); err != nil {
		t.Fatalf("initial large predecessor failed: %v", err)
	}
	if err := collector.programme(predTiny); err != nil {
		t.Fatalf("smaller predecessor replacement failed: %v", err)
	}
	if want := int64(len("ch") + programmeBytes(predTiny)); collector.retainedBytes != want {
		t.Fatalf("retainedBytes after shrink = %d, want %d", collector.retainedBytes, want)
	}
}
