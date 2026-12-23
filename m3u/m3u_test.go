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

func TestParseCatchupAndShiftAttributes(t *testing.T) {
	data := "#EXTM3U\n" +
		`#EXTINF:-1 tvg-id="c1" tvg-shift="+2" catchup="append" catchup-days="7" catchup-source="?utc={utc}&lutc={lutc}",Append Channel` + "\n" +
		"https://h.example.test/c1\n" +
		`#EXTINF:-1 tvg-id="c2" TVG-SHIFT="-1.5" CATCHUP="default" CATCHUP-DAYS="3" CATCHUP-SOURCE="https://user:secret@catchup.example.test/{utc}.m3u8",URL Catchup` + "\n" +
		"https://h.example.test/c2\n" +
		`#EXTINF:-1 tvg-id="c3" catchup="fs" catchup-source="//cdn.example.test/archive/{utc}.ts",ProtoRel Catchup` + "\n" +
		"https://h.example.test/c3\n" +
		`#EXTINF:-1 tvg-id="c4" catchup="shift" catchup-source="user:pass@host.example.test/path",Userinfo Catchup` + "\n" +
		"https://h.example.test/c4\n" +
		`#EXTINF:-1 tvg-id="c5" catchup="default" catchup-source="http:opaque-target",Opaque Catchup` + "\n" +
		"https://h.example.test/c5\n" +
		`#EXTINF:-1 tvg-id="c6" catchup="default" catchup-source="",Empty Catchup` + "\n" +
		"https://h.example.test/c6\n" +
		`#EXTINF:-1 tvg-id="c7" catchup="append" catchup-source="?token=secret&utc={utc}",Query Token Catchup` + "\n" +
		"https://h.example.test/c7\n" +
		`#EXTINF:-1 tvg-id="c8" catchup="append" catchup-source="/archive/{utc}.ts?flag&x-api-key=secret;utc={utc}",Path Query API Key Catchup` + "\n" +
		"https://h.example.test/c8\n" +
		`#EXTINF:-1 tvg-id="c9" catchup="append" catchup-source="token=secret&utc={utc}",Bare Query Token Catchup` + "\n" +
		"https://h.example.test/c9\n" +
		`#EXTINF:-1 tvg-id="c10" catchup="append" catchup-source="?utc={utc}#password=secret",Fragment Password Catchup` + "\n" +
		"https://h.example.test/c10\n" +
		`#EXTINF:-1 tvg-id="c11" catchup="append" catchup-source=":bad",Malformed Catchup` + "\n" +
		"https://h.example.test/c11\n"

	p := Parse([]byte(data))
	want := []Entry{
		{
			Title: "Append Channel", GuideID: "c1", URL: "https://h.example.test/c1",
			Shift: "+2", Catchup: "append", CatchupDays: "7", CatchupSource: "?utc={utc}&lutc={lutc}",
		},
		{
			Title: "URL Catchup", GuideID: "c2", URL: "https://h.example.test/c2",
			Shift: "-1.5", Catchup: "default", CatchupDays: "3", CatchupSource: "[redacted]",
		},
		{
			Title: "ProtoRel Catchup", GuideID: "c3", URL: "https://h.example.test/c3",
			Catchup: "fs", CatchupSource: "[redacted]",
		},
		{
			Title: "Userinfo Catchup", GuideID: "c4", URL: "https://h.example.test/c4",
			Catchup: "shift", CatchupSource: "[redacted]",
		},
		{
			Title: "Opaque Catchup", GuideID: "c5", URL: "https://h.example.test/c5",
			Catchup: "default", CatchupSource: "[redacted]",
		},
		{
			Title: "Empty Catchup", GuideID: "c6", URL: "https://h.example.test/c6",
			Catchup: "default", CatchupSource: "",
		},
		{
			Title: "Query Token Catchup", GuideID: "c7", URL: "https://h.example.test/c7",
			Catchup: "append", CatchupSource: "[redacted]",
		},
		{
			Title: "Path Query API Key Catchup", GuideID: "c8", URL: "https://h.example.test/c8",
			Catchup: "append", CatchupSource: "[redacted]",
		},
		{
			Title: "Bare Query Token Catchup", GuideID: "c9", URL: "https://h.example.test/c9",
			Catchup: "append", CatchupSource: "[redacted]",
		},
		{
			Title: "Fragment Password Catchup", GuideID: "c10", URL: "https://h.example.test/c10",
			Catchup: "append", CatchupSource: "[redacted]",
		},
		{
			Title: "Malformed Catchup", GuideID: "c11", URL: "https://h.example.test/c11",
			Catchup: "append", CatchupSource: "[redacted]",
		},
	}
	if !reflect.DeepEqual(p.Entries, want) {
		t.Fatalf("Entries =\n%#v\nwant\n%#v", p.Entries, want)
	}
	for _, e := range p.Entries {
		if strings.Contains(e.CatchupSource, "secret") || strings.Contains(e.CatchupSource, "pass") || strings.Contains(e.CatchupSource, "example.test") {
			t.Errorf("entry %q leaked sensitive CatchupSource: %q", e.GuideID, e.CatchupSource)
		}
	}
}
