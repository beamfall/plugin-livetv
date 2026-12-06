package m3u

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestParseFixture(t *testing.T) {
	data, err := os.ReadFile("testdata/playlist.m3u")
	if err != nil {
		t.Fatal(err)
	}
	p := Parse(data)
	wantGuides := []string{
		"https://guide.example.test/epg.xml.gz",
		"https://guide2.example.test/epg.xml",
		"https://guide3.example.test/x.xml",
	}
	if !reflect.DeepEqual(p.GuideURLs, wantGuides) {
		t.Errorf("GuideURLs = %q, want %q", p.GuideURLs, wantGuides)
	}
	want := []Entry{
		{Title: "Example News HD", GuideID: "news.example", GuideName: "Example News", Number: "7", Group: "News",
			Logo: "https://img.example.test/news.png", URL: "https://stream.example.test/live/news.m3u8"},
		{Title: "Example Sport", GuideID: "sport.example", Number: "12", Group: "Sports, Live",
			Logo: "https://img.example.test/sport.png", URL: "https://stream.example.test/live/sport.ts?token=abc123",
			UserAgent: "ExamplePlayer/1.0", Referrer: "https://portal.example.test/"},
		{Title: "Cartoon Example", GuideName: "Cartoon Example", Group: "Kids",
			URL: "http://viewer:hunter2@kids.example.test/live/cartoons.m3u8"},
		{Title: "Example Music", GuideID: "music.example", Number: "40", URL: "rtmp://legacy.example.test/live/music"},
		{Title: "Example News HD", Group: "News", URL: "https://backup.example.test/news.m3u8"},
		{Title: "bare-channel.m3u8", URL: "https://bare.example.test/path/bare-channel.m3u8"},
	}
	if !reflect.DeepEqual(p.Entries, want) {
		t.Fatalf("Entries =\n%#v\nwant\n%#v", p.Entries, want)
	}
	if p.Truncated {
		t.Error("Truncated = true, want false")
	}
}

func TestParseLeniency(t *testing.T) {
	data := "\xef\xbb\xbf#extinf:-1 TVG-ID='single.quoted' tvg-id=\"second\" tvg-logo=\"unterminated,Lost\n" +
		"#EXTINF:-1,\n" +
		"https://user:secret@host.example.test\n" +
		"#EXTINF:-1 group-title=\"G\",Has Group\n" +
		"https://host.example.test/a\xff\n"
	p := Parse([]byte(data))
	if len(p.Entries) != 1 {
		t.Fatalf("Entries = %#v, want one", p.Entries)
	}
	e := p.Entries[0]
	if e.Title != "" {
		t.Errorf("Title = %q: a path-less address must not become the title", e.Title)
	}
	if strings.Contains(e.Title, "secret") {
		t.Error("credential leaked into title")
	}
}

func TestParseAttrsFirstWinsAndUnterminated(t *testing.T) {
	got := parseAttrs(`-1 TVG-ID='a b' tvg-id="c" bare tvg-logo="unterminated`)
	want := map[string]string{"tvg-id": "a b", "tvg-logo": "unterminated"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseAttrs = %q, want %q", got, want)
	}
}

func TestParseTruncatesAtMaxEntries(t *testing.T) {
	var b strings.Builder
	for range MaxEntries + 2 {
		b.WriteString("https://h.example.test/s\n")
	}
	p := Parse([]byte(b.String()))
	if len(p.Entries) != MaxEntries || !p.Truncated {
		t.Fatalf("len = %d truncated = %v, want %d true", len(p.Entries), p.Truncated, MaxEntries)
	}
}

func TestClipKeepsRunesWhole(t *testing.T) {
	s := "a" + strings.Repeat("é", maxFieldBytes) // odd offset splits a rune at the cap
	got := clip(s)
	if len(got) > maxFieldBytes || !strings.HasSuffix(got, "é") {
		t.Fatalf("clip len = %d, suffix ok = %v", len(got), strings.HasSuffix(got, "é"))
	}
	if clip("a\xffb") != "ab" {
		t.Error("clip must drop invalid UTF-8")
	}
}

func TestFallbackTitle(t *testing.T) {
	cases := map[string]string{
		"https://h.example.test/live/x.ts?token=t": "x.ts",
		"https://h.example.test/":                  "",
		"https://h.example.test":                   "",
		"%zz":                                      "",
	}
	for in, want := range cases {
		if got := fallbackTitle(Entry{}, in); got != want {
			t.Errorf("fallbackTitle(%q) = %q, want %q", in, got, want)
		}
	}
	if got := fallbackTitle(Entry{GuideName: "N"}, "x"); got != "N" {
		t.Errorf("fallbackTitle with tvg-name = %q", got)
	}
}

func TestGuideURLsCapped(t *testing.T) {
	p := Parse([]byte(`#EXTM3U url-tvg="a,b,c,d,e,f,g,h,i,j"`))
	if len(p.GuideURLs) != 8 {
		t.Fatalf("GuideURLs = %d, want 8", len(p.GuideURLs))
	}
}

// A comma inside a single-quoted attribute value is part of the value, as
// parseAttrs already treats it; the title starts at the first comma outside
// any quoted value.
func TestParseSingleQuotedValueWithComma(t *testing.T) {
	data := "#EXTM3U\n" +
		"#EXTINF:-1 tvg-name='News, Live' group-title='A, B' tvg-id=\"n\",Real Title\n" +
		"https://h.example.test/a\n" +
		"#EXTINF:-1 tvg-name=Bob's tvg-id=\"b\",Bob's Show\n" +
		"https://h.example.test/b\n"
	p := Parse([]byte(data))
	want := []Entry{
		{Title: "Real Title", GuideID: "n", GuideName: "News, Live", Group: "A, B", URL: "https://h.example.test/a"},
		{Title: "Bob's Show", GuideID: "b", GuideName: "Bob's", URL: "https://h.example.test/b"},
	}
	if !reflect.DeepEqual(p.Entries, want) {
		t.Fatalf("Entries =\n%#v\nwant\n%#v", p.Entries, want)
	}
}

func TestParseAdvisoryMetadataDropsSecretsAndMalformedHints(t *testing.T) {
	data, err := os.ReadFile("testdata/advisory-hostile.m3u")
	if err != nil {
		t.Fatal(err)
	}
	entries := Parse(data).Entries
	if len(entries) != 2 {
		t.Fatalf("entries = %#v, want two", entries)
	}
	if entries[0].Advisory == nil || entries[1].Advisory == nil {
		t.Fatalf("missing advisory metadata: %#v", entries)
	}
	first := *entries[0].Advisory
	wantFirst := AdvisoryMetadata{
		Countries: []string{"US", "GB"}, Languages: []string{"en-US", "zh-Hant-TW"},
		CatchupMode: CatchupAppend, CatchupDays: 7, Protection: ProtectionWidevine,
	}
	if !reflect.DeepEqual(first, wantFirst) {
		t.Fatalf("first advisory = %#v, want %#v", first, wantFirst)
	}
	second := *entries[1].Advisory
	wantSecond := AdvisoryMetadata{
		Countries: []string{"DE"}, Languages: []string{"de-DE"},
		Protection: ProtectionUnsupported,
	}
	if !reflect.DeepEqual(second, wantSecond) {
		t.Fatalf("second advisory = %#v, want %#v", second, wantSecond)
	}
	rendered := strings.ToLower(strings.TrimSpace(strings.Join([]string{
		entries[0].Title, entries[0].URL, entries[0].UserAgent, entries[0].Referrer,
		strings.Join(first.Countries, ","), strings.Join(first.Languages, ","),
		string(first.CatchupMode), string(first.Protection), string(second.Protection),
	}, " ")))
	for _, forbidden := range []string{
		"never-retain", "attacker-secret", "license.example", "replay.example",
		"attacker-controlled-system-name",
	} {
		if strings.Contains(rendered, forbidden) {
			t.Fatalf("parsed entry retained %q: %s", forbidden, rendered)
		}
	}
}

func TestAdvisoryMetadataBoundsAndClosedValues(t *testing.T) {
	countries := "AD,AE,AF,AG,AI,AL,AM,AO,AQ,AR"
	languages := "en,fr,de,es,it,pt,nl,sv,da,no"
	data := "#EXTINF:-1 tvg-country=\"" + countries + "\" tvg-language=\"" + languages +
		"\" catchup=default catchup-days=31,Bounded\nhttps://stream.example.test/bounded\n"
	entry := Parse([]byte(data)).Entries[0]
	if entry.Advisory == nil {
		t.Fatal("bounded advisory metadata is nil")
	}
	if len(entry.Advisory.Countries) != maxAdvisoryValues ||
		len(entry.Advisory.Languages) != maxAdvisoryValues {
		t.Fatalf("advisory list lengths = %d/%d, want %d/%d", len(entry.Advisory.Countries),
			len(entry.Advisory.Languages), maxAdvisoryValues, maxAdvisoryValues)
	}
	if entry.Advisory.CatchupMode != CatchupDefault || entry.Advisory.CatchupDays != maxCatchupDays {
		t.Fatalf("catch-up = %#v", entry.Advisory)
	}

	oversized := strings.Repeat("en,", maxAdvisoryAttributeBytes) + "en"
	data = "#EXTINF:-1 tvg-country=UK tvg-language=\"" + oversized +
		"\" catchup=append catchup-days=32,Oversized\nhttps://stream.example.test/oversized\n"
	entry = Parse([]byte(data)).Entries[0]
	if entry.Advisory == nil || entry.Advisory.Countries != nil || entry.Advisory.Languages != nil ||
		entry.Advisory.CatchupMode != CatchupAppend || entry.Advisory.CatchupDays != 0 {
		t.Fatalf("oversized/malformed advisory was retained: %#v", entry.Advisory)
	}
	if got := normalizeCatchupMode(strings.Repeat("append", maxAdvisoryValueBytes)); got != "" {
		t.Fatalf("oversized catch-up mode = %q, want empty", got)
	}
	if got := normalizeProtection(strings.Repeat("widevine", maxAdvisoryValueBytes)); got != ProtectionUnsupported {
		t.Fatalf("oversized protection = %q, want unsupported", got)
	}
	noMode := Parse([]byte("#EXTINF:-1 catchup=arbitrary catchup-days=7,None\nhttps://stream.example.test/none\n"))
	if noMode.Entries[0].Advisory != nil {
		t.Fatalf("unrecognized catch-up mode retained a window: %#v", noMode.Entries[0].Advisory)
	}
}

func TestProtectionHintsMergeFailClosedAcrossPropertyOrder(t *testing.T) {
	data := `# an ignored comment
#KODIPROP:inputstream.adaptive.license_type=widevine
#EXTINF:-1,Protected
#KODIPROP:inputstream.adaptive.license_type=playready
https://stream.example.test/protected
`
	entry := Parse([]byte(data)).Entries[0]
	if entry.Advisory == nil || entry.Advisory.Protection != ProtectionUnsupported {
		t.Fatalf("advisory = %#v, want unsupported protection conflict", entry.Advisory)
	}
}

func TestAdvisoryNormalizersCoverClosedValues(t *testing.T) {
	if _, ok := normalizeCountry("USA"); ok {
		t.Fatal("three-letter country was accepted")
	}
	for input, want := range map[string]CatchupMode{
		" shift ": CatchupShift, "FLUSSONIC": CatchupFlussonic, "xc": CatchupXtream,
	} {
		if got := normalizeCatchupMode(input); got != want {
			t.Errorf("normalizeCatchupMode(%q) = %q, want %q", input, got, want)
		}
	}
	for input, want := range map[string]ProtectionSystem{
		"": "", "fairplay1.0": ProtectionFairPlay, "org.w3.clearkey": ProtectionClearKey,
	} {
		if got := normalizeProtection(input); got != want {
			t.Errorf("normalizeProtection(%q) = %q, want %q", input, got, want)
		}
	}
	if got := mergeProtection(ProtectionWidevine, ""); got != ProtectionWidevine {
		t.Fatalf("merge with empty protection = %q", got)
	}
}
