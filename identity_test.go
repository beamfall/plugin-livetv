package livetv

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/beamfall/plugin-livetv/m3u"
	sdk "github.com/beamfall/plugin-sdk"
)

func lineupKeysByTitle(t *testing.T, playlist string, cfg Config) map[string]string {
	t.Helper()
	cfg.PlaylistURL = testPlaylistURL
	p := newTestProvider(t, cfg, &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist)}})
	sources, err := p.Lineup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, s := range sources {
		if err := s.Validate(); err != nil {
			t.Fatalf("source %+v: %v", s, err)
		}
		if _, dup := out[s.Title]; dup {
			t.Fatalf("two sources titled %q", s.Title)
		}
		out[s.Title] = s.Key
	}
	return out
}

func TestLineupKeysIgnorePlaylistOrderAndGroups(t *testing.T) {
	entry := func(group, title, path string) string {
		return fmt.Sprintf("#EXTINF:-1 tvg-id=\"bbc1.uk\" group-title=%q,%s\nhttps://stream.example.test/%s\n", group, title, path)
	}
	london := entry("UK", "BBC One London", "a")
	wales := entry("UK", "BBC One Wales", "b")
	scotland := entry("UK", "BBC One Scotland", "c")
	first := lineupKeysByTitle(t, "#EXTM3U\n"+london+wales+scotland, Config{})
	// Reordered, regrouped and moved to other stream addresses.
	second := lineupKeysByTitle(t, "#EXTM3U\n"+
		entry("Regional", "BBC One Scotland", "z")+entry("Regional", "BBC One London", "y")+entry("Other", "BBC One Wales", "x"),
		Config{})
	if len(first) != 3 || fmt.Sprint(first) != fmt.Sprint(second) {
		t.Fatalf("keys moved with order:\n%v\n%v", first, second)
	}
	for title, key := range first {
		if !strings.HasPrefix(key, "cv-") || strings.Count(key, "-") != 1 {
			t.Fatalf("%s has a positional or plain key %q", title, key)
		}
	}
}

func TestLineupUniqueIdentityKeepsPlainKey(t *testing.T) {
	got := lineupKeysByTitle(t, "#EXTM3U\n"+
		"#EXTINF:-1 tvg-id=\"one\",One\nhttps://stream.example.test/1\n"+
		"#EXTINF:-1 tvg-id=\"two\",Two\nhttps://stream.example.test/2\n", Config{})
	if got["One"] != sourceKey("one") || got["Two"] != sourceKey("two") {
		t.Fatalf("unique identities changed key: %v", got)
	}
}

func TestLineupCollapsesIdenticalEntries(t *testing.T) {
	playlist := "#EXTM3U\n" +
		"#EXTINF:-1 tvg-id=\"news\",News\nhttps://primary.example.test/news\n" +
		"#EXTINF:-1 tvg-id=\"news\",news\nhttps://backup.example.test/news\n" +
		"#EXTINF:-1 tvg-id=\"news\",NEWS\nhttps://third.example.test/news\n"
	f := &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist)}}
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL}, f)
	sources, err := p.Lineup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 1 || sources[0].Key != sourceKey("news") || sources[0].Number != "1" {
		t.Fatalf("Lineup = %+v, want one source with the plain key", sources)
	}
	origin, err := p.Resolve(context.Background(), sources[0].Locator)
	if err != nil || origin.URL != "https://primary.example.test/news" {
		t.Fatalf("Resolve = %v, %v; want the first entry", origin.URL, err)
	}
	conflicts, unlisted := p.IdentityConflicts()
	want := []IdentityConflict{{Kind: ConflictDuplicateEntry, Keys: []string{sourceKey("news")}, Count: 3}}
	if fmt.Sprint(conflicts) != fmt.Sprint(want) || unlisted != 0 {
		t.Fatalf("conflicts = %+v (+%d), want %+v", conflicts, unlisted, want)
	}
}

func TestLineupConfusableNamesStayDistinct(t *testing.T) {
	// "BBC" in Latin letters and "ВВС" in Cyrillic look alike but are
	// different identities and different display names.
	playlist := "#EXTM3U\n" +
		"#EXTINF:-1 tvg-name=\"BBC\",BBC\nhttps://stream.example.test/latin\n" +
		"#EXTINF:-1 tvg-name=\"ВВС\",ВВС\nhttps://stream.example.test/cyrillic\n"
	got := lineupKeysByTitle(t, playlist, Config{})
	if len(got) != 2 || got["BBC"] != sourceKey("BBC") || got["ВВС"] != sourceKey("ВВС") {
		t.Fatalf("confusables merged: %v", got)
	}
	guide := `<tv><channel id="g"><display-name>bbc</display-name></channel>
		<programme channel="g" start="20261201090000" stop="20261201100000"><title>Latin only</title></programme></tv>`
	f := &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist), testGuideURL: []byte(guide)}}
	slots, err := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL}, f).
		Schedule(context.Background(), testWindow)
	if err != nil || len(slots) != 1 || slots[0].SourceKey != sourceKey("BBC") {
		t.Fatalf("Schedule = %+v, %v; want only the Latin source", slots, err)
	}
}

func TestVariantKeyIsUnambiguous(t *testing.T) {
	// Length prefixes keep part boundaries: moving text between parts, or
	// hiding a separator in it, never reproduces another entry's key.
	keys := []string{
		variantKey("a", "", "b\x00c", ""),
		variantKey("a", "", "b", "c"),
		variantKey("a\x00b", "", "c", ""),
		variantKey("a", "", "", "b"),
		variantKey("a", "", "b", ""),
		variantKey("a", "b", "", ""),
		variantKey("", "a", "b", ""),
	}
	if len(slices.Compact(slices.Sorted(slices.Values(keys)))) != len(keys) {
		t.Fatalf("variant keys collide: %v", keys)
	}
	if variantKey("a", "", " Title ", "NAME") != variantKey("a", "", "title", "name") {
		t.Fatal("variant key is not case-folded and trimmed")
	}
	if strings.HasPrefix(variantKey("a", "", "b", "c"), "ch-") {
		t.Fatal("variant keys share the plain key prefix")
	}
}

func TestScheduleNameMatchingIsOneToOne(t *testing.T) {
	playlist := "#EXTM3U\n" +
		// Two regional entries share a name; neither may take a name match.
		"#EXTINF:-1 tvg-id=\"r1\" tvg-name=\"Regional\",Regional North\nhttps://stream.example.test/north\n" +
		"#EXTINF:-1 tvg-id=\"r2\" tvg-name=\"Regional\",Regional South\nhttps://stream.example.test/south\n" +
		// One source named by two guide channels: neither may feed it.
		"#EXTINF:-1 tvg-name=\"Contested\",Contested\nhttps://stream.example.test/contested\n" +
		// A clean one-to-one name match still works.
		"#EXTINF:-1 tvg-name=\"Solo\",Solo\nhttps://stream.example.test/solo\n" +
		// A source whose exact id is claimed keeps only its exact programmes.
		"#EXTINF:-1 tvg-id=\"exact\",Exact\nhttps://stream.example.test/exact\n" +
		// A source with no exact channel, whose name an exact channel also uses.
		"#EXTINF:-1 tvg-name=\"Shadow\",Shadow\nhttps://stream.example.test/shadow\n"
	programme := func(channel, title string) string {
		return fmt.Sprintf(`<programme channel=%q start="20261201090000" stop="20261201100000"><title>%s</title></programme>`, channel, title)
	}
	guide := "<tv>" +
		`<channel id="regional"><display-name>Regional</display-name></channel>` + programme("regional", "Leak") +
		`<channel id="c1"><display-name>Contested</display-name></channel>` + programme("c1", "Leak") +
		`<channel id="c2"><display-name>contested</display-name></channel>` + programme("c2", "Leak") +
		`<channel id="solo-guide"><display-name>SOLO</display-name></channel>` + programme("solo-guide", "Solo show") +
		`<channel id="exact"><display-name>Exact</display-name><display-name>Shadow</display-name></channel>` +
		programme("exact", "Exact show") +
		// An exact channel also named "Shadow" makes this match ambiguous.
		`<channel id="shadow-guide"><display-name>Shadow</display-name></channel>` + programme("shadow-guide", "Leak") +
		"</tv>"
	f := &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist), testGuideURL: []byte(guide)}}
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL}, f)
	slots, err := p.Schedule(context.Background(), testWindow)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range slots {
		got[s.SourceKey] = s.Title
	}
	want := map[string]string{sourceKey("Solo"): "Solo show", sourceKey("exact"): "Exact show"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("Schedule = %v, want %v", got, want)
	}

	conflicts, _ := p.IdentityConflicts()
	var ambiguous []IdentityConflict
	for _, c := range conflicts {
		if c.Kind == ConflictAmbiguousGuideName {
			ambiguous = append(ambiguous, c)
		}
	}
	regional := []string{sourceKey("r1"), sourceKey("r2")}
	slices.Sort(regional)
	wantAmbiguous := []IdentityConflict{
		{Kind: ConflictAmbiguousGuideName, Keys: regional, Count: 1},
		{Kind: ConflictAmbiguousGuideName, Keys: []string{sourceKey("Contested")}, Count: 2},
		{Kind: ConflictAmbiguousGuideName, Keys: []string{sourceKey("Shadow")}, Count: 2},
	}
	sortConflictsForTest(wantAmbiguous)
	if fmt.Sprint(ambiguous) != fmt.Sprint(wantAmbiguous) {
		t.Fatalf("ambiguous conflicts = %+v, want %+v", ambiguous, wantAmbiguous)
	}
	report := fmt.Sprintf("%+v", conflicts)
	for _, leak := range []string{"Regional", "Contested", "contested", "solo-guide", "stream.example.test", "regional"} {
		if strings.Contains(report, leak) {
			t.Fatalf("conflict report leaks %q: %s", leak, report)
		}
	}
}

func sortConflictsForTest(items []IdentityConflict) {
	c := identityConflicts{items: items}
	c.finish()
}

func TestScheduleSharedGuideIDStillFeedsEveryVariant(t *testing.T) {
	// An exact guide id the playlist declares is the owner's own mapping: it
	// still feeds every variant that names it.
	playlist := "#EXTM3U\n" +
		"#EXTINF:-1 tvg-id=\"shared\",East\nhttps://stream.example.test/east\n" +
		"#EXTINF:-1 tvg-id=\"shared\",West\nhttps://stream.example.test/west\n"
	guide := `<tv><programme channel="shared" start="20261201090000" stop="20261201100000"><title>Show</title></programme></tv>`
	f := &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist), testGuideURL: []byte(guide)}}
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL}, f)
	slots, err := p.Schedule(context.Background(), testWindow)
	if err != nil {
		t.Fatal(err)
	}
	if len(slots) != 2 {
		t.Fatalf("Schedule = %+v, want two slots", slots)
	}
	keys := []string{slots[0].SourceKey, slots[1].SourceKey}
	want := []string{variantKey("shared", "shared", "East", ""), variantKey("shared", "shared", "West", "")}
	slices.Sort(want)
	if fmt.Sprint(keys) != fmt.Sprint(want) {
		t.Fatalf("Schedule keys = %v, want %v", keys, want)
	}
	conflicts, _ := p.IdentityConflicts()
	if len(conflicts) != 1 || conflicts[0].Kind != ConflictSharedIdentity || fmt.Sprint(conflicts[0].Keys) != fmt.Sprint(want) ||
		conflicts[0].Count != 2 {
		t.Fatalf("conflicts = %+v", conflicts)
	}
}

func TestIdentityConflictsAreBoundedAndOrdered(t *testing.T) {
	var entries []m3u.Entry
	for i := range maxIdentityConflicts + 5 {
		for _, title := range []string{"A", "B"} {
			entries = append(entries, m3u.Entry{
				GuideID: fmt.Sprintf("id-%03d", i), Title: title,
				URL: fmt.Sprintf("https://stream.example.test/%d/%s", i, title),
			})
		}
	}
	// An identical pair adds a second conflict kind.
	entries = append(entries,
		m3u.Entry{GuideID: "dup", Title: "Dup", URL: "https://stream.example.test/dup1"},
		m3u.Entry{GuideID: "dup", Title: "dup", URL: "https://stream.example.test/dup2"})
	// Ten distinct titles under one identity: the key list is capped.
	for i := range 10 {
		entries = append(entries, m3u.Entry{GuideID: "wide", Title: fmt.Sprint(i), URL: "https://stream.example.test/wide"})
	}
	forward := buildLineup(m3u.Playlist{Entries: entries}, Config{})
	slices.Reverse(entries)
	reverse := buildLineup(m3u.Playlist{Entries: entries}, Config{})
	if len(forward.conflicts.items) != maxIdentityConflicts || forward.conflicts.dropped != 7 ||
		forward.conflicts.items[0].Kind != ConflictDuplicateEntry {
		t.Fatalf("conflicts = %d (+%d)", len(forward.conflicts.items), forward.conflicts.dropped)
	}
	if fmt.Sprint(forward.conflicts.items) != fmt.Sprint(reverse.conflicts.items) {
		t.Fatal("conflict report depends on playlist order")
	}
	for _, c := range forward.conflicts.items {
		if len(c.Keys) > maxIdentityConflictKey || !slices.IsSorted(c.Keys) {
			t.Fatalf("conflict keys unbounded or unsorted: %+v", c)
		}
	}
	if len(forward.sources) != len(entries)-1 || len(forward.sources) > sdk.MaxLineupSources {
		t.Fatalf("sources = %d, want %d", len(forward.sources), len(entries)-1)
	}
}

func TestIdentityConflictsBeforeLineupAndListIsACopy(t *testing.T) {
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL}, fixtureFetcher(t))
	if c, n := p.IdentityConflicts(); c != nil || n != 0 {
		t.Fatalf("conflicts before refresh = %v, %d", c, n)
	}
	if _, err := p.Lineup(context.Background()); err != nil {
		t.Fatal(err)
	}
	first, _ := p.IdentityConflicts()
	if len(first) != 1 || first[0].Kind != ConflictSharedIdentity {
		t.Fatalf("fixture conflicts = %+v", first)
	}
	first[0].Keys[0] = "mutated"
	if again, _ := p.IdentityConflicts(); again[0].Keys[0] == "mutated" {
		t.Fatal("IdentityConflicts returned shared state")
	}
}

func TestScheduleExactProgrammesWithoutChannelBlockNameFallback(t *testing.T) {
	// The guide carries programmes for the source's own guide id but no
	// <channel> element for it; a same-named channel must not add to them.
	playlist := "#EXTM3U\n#EXTINF:-1 tvg-id=\"own\" tvg-name=\"Name\",Name\nhttps://stream.example.test/own\n" +
		"#EXTINF:-1 tvg-id=\"open\",Open\nhttps://stream.example.test/open\n"
	guide := `<tv><channel id="other"><display-name>Name</display-name></channel>
		<programme channel="other" start="20261201090000" stop="20261201100000"><title>Other</title></programme>
		<programme channel="own" start="20261201090000" stop="20261201100000"><title>Own</title></programme>
		<programme channel="open" start="20261201090000"><title>No stop, no successor</title></programme></tv>`
	f := &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist), testGuideURL: []byte(guide)}}
	slots, err := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL}, f).
		Schedule(context.Background(), testWindow)
	if err != nil || len(slots) != 1 || slots[0].Title != "Own" {
		t.Fatalf("Schedule = %+v, %v; want only the exact programme", slots, err)
	}
}

func TestScheduleNameMatchCountsSourcesWithExactGuide(t *testing.T) {
	// London has its own guide channel; the other "BBC One" has none. A guide
	// channel named "BBC One" for some other region names both sources, so it
	// must feed neither.
	playlist := "#EXTM3U\n" +
		"#EXTINF:-1 tvg-id=\"bbc1.london\",BBC One\nhttps://stream.example.test/london\n" +
		"#EXTINF:-1,BBC One\nhttps://stream.example.test/unknown\n"
	guide := `<tv><channel id="bbc1.london"><display-name>London</display-name></channel>
		<channel id="bbc1.wales"><display-name>BBC One</display-name></channel>
		<programme channel="bbc1.wales" start="20261201090000" stop="20261201100000"><title>Wales</title></programme></tv>`
	f := &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist), testGuideURL: []byte(guide)}}
	p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL}, f)
	slots, err := p.Schedule(context.Background(), testWindow)
	if err != nil || len(slots) != 0 {
		t.Fatalf("Schedule = %+v, %v; want no slots", slots, err)
	}
	conflicts, _ := p.IdentityConflicts()
	if !slices.ContainsFunc(conflicts, func(c IdentityConflict) bool { return c.Kind == ConflictAmbiguousGuideName }) {
		t.Fatalf("conflicts = %+v, want an ambiguous guide name", conflicts)
	}
}

func TestLineupKeepsIdentitiesFromDifferentFieldsApart(t *testing.T) {
	// One entry's identity is its name "CNN", the other's its guide id "CNN".
	byName := "#EXTINF:-1 tvg-name=\"CNN\",CNN\nhttps://stream.example.test/name\n"
	byID := "#EXTINF:-1 tvg-id=\"CNN\" tvg-name=\"CNN\",CNN\nhttps://stream.example.test/id\n"
	guide := `<tv><channel id="CNN"><display-name>CNN International</display-name></channel>
		<programme channel="CNN" start="20261201090000" stop="20261201100000"><title>Exact</title></programme></tv>`
	want := variantKey("CNN", "CNN", "CNN", "CNN")
	for _, playlist := range []string{"#EXTM3U\n" + byName + byID, "#EXTM3U\n" + byID + byName} {
		f := &fakeFetcher{docs: map[string][]byte{testPlaylistURL: []byte(playlist), testGuideURL: []byte(guide)}}
		p := newTestProvider(t, Config{PlaylistURL: testPlaylistURL, GuideURL: testGuideURL}, f)
		sources, err := p.Lineup(context.Background())
		if err != nil || len(sources) != 2 {
			t.Fatalf("Lineup = %+v, %v; want two sources", sources, err)
		}
		slots, err := p.Schedule(context.Background(), testWindow)
		if err != nil || len(slots) != 1 || slots[0].SourceKey != want {
			t.Fatalf("Schedule = %+v, %v; want the exact programme on %s", slots, err, want)
		}
	}
}

func TestLineupKeysIgnoreGroupFilterMembership(t *testing.T) {
	entry := func(group, title string) string {
		return fmt.Sprintf("#EXTINF:-1 tvg-id=\"bbc1.uk\" group-title=%q,%s\nhttps://stream.example.test/%s\n", group, title, group)
	}
	cfg := Config{Groups: []string{"UK"}}
	together := lineupKeysByTitle(t, "#EXTM3U\n"+entry("UK", "BBC One London")+entry("UK", "BBC One Wales"), cfg)
	apart := lineupKeysByTitle(t, "#EXTM3U\n"+entry("UK", "BBC One London")+entry("Regional", "BBC One Wales"), cfg)
	if together["BBC One London"] != apart["BBC One London"] || len(apart) != 1 {
		t.Fatalf("regrouping a sibling moved a key: %v vs %v", together, apart)
	}
}

func TestLineupCapCountsSourcesNotCollapsedEntries(t *testing.T) {
	var entries []m3u.Entry
	for range 10 {
		entries = append(entries, m3u.Entry{GuideID: "dup", Title: "Dup", URL: "https://stream.example.test/dup"})
	}
	for i := range sdk.MaxLineupSources {
		entries = append(entries, m3u.Entry{GuideID: fmt.Sprint("id-", i), Title: "T", URL: "https://stream.example.test/u"})
	}
	l := buildLineup(m3u.Playlist{Entries: entries}, Config{})
	if len(l.sources) != sdk.MaxLineupSources {
		t.Fatalf("sources = %d, want %d", len(l.sources), sdk.MaxLineupSources)
	}
}

func TestLineupIdentitiesDifferingOnlyInCaseStayApart(t *testing.T) {
	// "bbc" and "BBC" are different identities whose News entries fold to the
	// same title and name. Neither may change the other's keys or swallow a
	// distinct entry, whatever the playlist order (CORE-4865 review).
	a := m3u.Entry{GuideName: "bbc", Title: "News", URL: "https://stream.example.test/a"}
	b := m3u.Entry{GuideName: "BBC", Title: "News", URL: "https://stream.example.test/b"}
	c := m3u.Entry{GuideName: "BBC", Title: "Sport", URL: "https://stream.example.test/c"}
	keys := func(entries ...m3u.Entry) []string {
		l := buildLineup(m3u.Playlist{Entries: entries}, Config{})
		out := make([]string, 0, len(l.sources))
		for _, s := range l.sources {
			out = append(out, s.Key)
		}
		slices.Sort(out)
		return out
	}
	forward, swapped := keys(a, b, c), keys(b, a, c)
	if len(forward) != 3 || fmt.Sprint(forward) != fmt.Sprint(swapped) {
		t.Fatalf("keys depend on order or collapse distinct entries: %v vs %v", forward, swapped)
	}
}

func TestLineupNumbersFromEmittedSourcesOnly(t *testing.T) {
	// A numbered entry past the lineup cap must not suppress positional
	// numbers on the sources actually emitted.
	var entries []m3u.Entry
	for i := range sdk.MaxLineupSources {
		entries = append(entries, m3u.Entry{GuideID: fmt.Sprint("id-", i), Title: "T", URL: "https://stream.example.test/u"})
	}
	entries = append(entries, m3u.Entry{GuideID: "late", Title: "Late", Number: "7", URL: "https://stream.example.test/late"})
	l := buildLineup(m3u.Playlist{Entries: entries}, Config{})
	if got := l.sources[len(l.sources)-1].Number; got != fmt.Sprint(sdk.MaxLineupSources) {
		t.Fatalf("last source number = %q, want %d", got, sdk.MaxLineupSources)
	}
}
