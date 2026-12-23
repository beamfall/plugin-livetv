package xmltv

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type cancelAfterRead struct {
	cancel context.CancelFunc
	reader io.Reader
}

func (reader *cancelAfterRead) Read(buffer []byte) (int, error) {
	if len(buffer) > 256 {
		buffer = buffer[:256]
	}
	count, err := reader.reader.Read(buffer)
	reader.cancel()
	return count, err
}

func TestParseContextCancelsChannelOnlyGuideMidElement(t *testing.T) {
	preCanceled, stop := context.WithCancel(context.Background())
	stop()
	if err := ParseContext(preCanceled, strings.NewReader("<tv/>"), Handler{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled ParseContext error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	doc := `<tv><channel id="large"><display-name>` + strings.Repeat("x", 1<<20) + `</display-name></channel></tv>`
	err := ParseContext(ctx, &cancelAfterRead{cancel: cancel, reader: strings.NewReader(doc)}, Handler{Channel: func(Channel) error {
		t.Fatal("canceled parser emitted a channel")
		return nil
	}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseContext error = %v, want context.Canceled", err)
	}
}

func BenchmarkParseOversizedScalar(b *testing.B) {
	doc := `<tv><programme start="20260101000000" channel="a"><title>` + strings.Repeat("x", 1<<20) + `</title></programme></tv>`
	b.ReportAllocs()
	b.SetBytes(int64(len(doc)))
	for b.Loop() {
		if err := Parse(strings.NewReader(doc), Handler{Programme: func(Programme) error { return nil }}); err != nil {
			b.Fatal(err)
		}
	}
}

func parseFixture(t *testing.T) ([]Channel, []Programme) {
	t.Helper()
	f, err := os.Open("testdata/guide.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var channels []Channel
	var programmes []Programme
	err = Parse(f, Handler{
		Channel:   func(c Channel) error { channels = append(channels, c); return nil },
		Programme: func(p Programme) error { programmes = append(programmes, p); return nil },
	})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return channels, programmes
}

func TestParseFixture(t *testing.T) {
	channels, programmes := parseFixture(t)
	wantChannels := []Channel{
		{ID: "news.example", DisplayNames: []string{"Example News", "7 NEWS"}, Icon: "https://img.example.test/news-guide.png"},
		{ID: "cartoon.guide", DisplayNames: []string{"Cartoon Example"}},
	}
	if !reflect.DeepEqual(channels, wantChannels) {
		t.Errorf("channels = %#v", channels)
	}
	at := func(h int) time.Time { return time.Date(2026, 11, 30, h, 0, 0, 0, time.UTC) }
	wantProgrammes := []Programme{
		{Channel: "news.example", Start: at(17), Stop: at(18), Title: "Evening Headlines", SubTitle: "Monday",
			Desc: "The day's news & weather.", Categories: []string{"News", "Weather"},
			Icon: "https://img.example.test/headlines.jpg", Ratings: []Rating{{System: "VCHIP", Value: "TV-PG"}}},
		{Channel: "news.example", Start: at(18), Title: "Late Report"},
		{Channel: "cartoon.guide", Start: at(19), Stop: at(20), Title: "Morning Cartoons", Ratings: []Rating{{System: "MPAA", Value: "G"}}},
	}
	if !reflect.DeepEqual(programmes, wantProgrammes) {
		t.Errorf("programmes =\n%#v\nwant\n%#v", programmes, wantProgrammes)
	}
}

func TestParseNilHandlersSkip(t *testing.T) {
	f, err := os.ReadFile("testdata/guide.xml")
	if err != nil {
		t.Fatal(err)
	}
	if err := Parse(bytes.NewReader(f), Handler{}); err != nil {
		t.Fatalf("Parse: %v", err)
	}
}

func TestParseCallbackErrorStops(t *testing.T) {
	stop := errors.New("stop")
	f, _ := os.ReadFile("testdata/guide.xml")
	if err := Parse(bytes.NewReader(f), Handler{Channel: func(Channel) error { return stop }}); !errors.Is(err, stop) {
		t.Fatalf("channel err = %v", err)
	}
	if err := Parse(bytes.NewReader(f), Handler{Programme: func(Programme) error { return stop }}); !errors.Is(err, stop) {
		t.Fatalf("programme err = %v", err)
	}
}

func TestParseMalformed(t *testing.T) {
	cases := map[string]string{
		"syntax":          `<tv><channel id="a">`,
		"channel body":    `<tv><channel id="a"><display-name></channel></tv>`,
		"programme body":  `<tv><programme start="20260101000000" channel="a"><title></programme></tv>`,
		"skipped channel": `<tv><channel id="a"><x></channel></tv>`,
		"encoding":        `<?xml version="1.0" encoding="EBCDIC"?><tv/>`,
	}
	for name, doc := range cases {
		var h Handler
		if name != "skipped channel" {
			h = Handler{Channel: func(Channel) error { return nil }, Programme: func(Programme) error { return nil }}
		}
		if err := Parse(strings.NewReader(doc), h); err == nil {
			t.Errorf("%s: Parse succeeded, want error", name)
		}
	}
}

func TestParseLatin1(t *testing.T) {
	doc := "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><tv><channel id=\"c\"><display-name>Caf\xe9 TV</display-name></channel></tv>"
	var got []Channel
	if err := Parse(strings.NewReader(doc), Handler{Channel: func(c Channel) error { got = append(got, c); return nil }}); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got) != 1 || got[0].DisplayNames[0] != "Café TV" {
		t.Fatalf("got %#v", got)
	}
}

func TestParseTime(t *testing.T) {
	want := time.Date(2026, 11, 30, 17, 30, 0, 0, time.UTC)
	for _, s := range []string{
		"20261130183000 +0100", "20261130173000", "202611301730",
		"202611301830 +0100", "20261130173000.0", " 20261130173000+0000 ",
		"202611301830 BST", "20261130183000.0\tBST", "20261130173000 UTC",
	} {
		got, ok := ParseTime(s)
		if !ok || !got.Equal(want) || got.Location() != time.UTC {
			t.Errorf("ParseTime(%q) = %v %v", s, got, ok)
		}
	}
	for _, s := range []string{
		"2026-11-30", "202611301730 XYZ", "202611301730 +0100 UTC",
	} {
		if _, ok := ParseTime(s); ok {
			t.Errorf("ParseTime accepted %q", s)
		}
	}
}

func TestParseProgrammeWithNamedZone(t *testing.T) {
	const guide = `<tv><programme channel="example" start="200007281733 BST" stop="20000728180000 BST"><title>Evening News</title></programme></tv>`
	var programmes []Programme
	if err := Parse(strings.NewReader(guide), Handler{Programme: func(p Programme) error {
		programmes = append(programmes, p)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2000, 7, 28, 16, 33, 0, 0, time.UTC)
	stop := time.Date(2000, 7, 28, 17, 0, 0, 0, time.UTC)
	if len(programmes) != 1 || !programmes[0].Start.Equal(start) || !programmes[0].Stop.Equal(stop) {
		t.Fatalf("programmes = %#v, want one programme from %v to %v", programmes, start, stop)
	}
}

func BenchmarkParseTime(b *testing.B) {
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"UTCSeconds", "20261130173000"},
		{"UTCMinutes", "202611301730"},
		{"OffsetSeconds", "20261130183000 +0100"},
		{"OffsetMinutes", "202611301830 +0100"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, ok := ParseTime(tc.raw); !ok {
					b.Fatal("timestamp did not parse")
				}
			}
		})
	}
}

func TestBounds(t *testing.T) {
	long := "a" + strings.Repeat("é", maxFieldBytes)
	if got := clip(long); len(got) > maxFieldBytes || !strings.HasSuffix(got, "é") {
		t.Errorf("clip len = %d", len(got))
	}
	var b strings.Builder
	b.WriteString(`<tv><channel id="a"><display-name> </display-name>`)
	for range maxListItems + 4 {
		b.WriteString(`<display-name>Name</display-name>`)
	}
	b.WriteString(`</channel><programme start="20260101000000" channel="a">
		<category> </category><rating><value> </value></rating>`)
	for range maxListItems + 4 {
		b.WriteString(`<category>c</category><rating><value>v</value></rating>`)
	}
	b.WriteString(`<icon src=""/><icon src="https://i.example.test/x.png"/></programme></tv>`)
	var got Programme
	var channel Channel
	if err := Parse(strings.NewReader(b.String()), Handler{
		Channel:   func(c Channel) error { channel = c; return nil },
		Programme: func(p Programme) error { got = p; return nil },
	}); err != nil {
		t.Fatal(err)
	}
	if len(channel.DisplayNames) != maxListItems || channel.DisplayNames[0] != "Name" {
		t.Errorf("display names = %v", channel.DisplayNames)
	}
	if len(got.Categories) != maxListItems || len(got.Ratings) != maxListItems || got.Icon != "https://i.example.test/x.png" {
		t.Errorf("categories %d ratings %d icon %q", len(got.Categories), len(got.Ratings), got.Icon)
	}
}

func TestMalformedListMetadata(t *testing.T) {
	for _, input := range []string{
		`<tv><channel id="a"><display-name>broken</channel></tv>`,
		`<tv><programme start="20260101000000" channel="a"><rating><value>broken</rating></programme></tv>`,
		`<tv><channel id="a">` + strings.Repeat(`<display-name>Name</display-name>`, maxListItems) +
			`<display-name>broken</channel></tv>`,
		`<tv><programme start="20260101000000" channel="a"><title>kept</title><title>broken</programme></tv>`,
		`<tv><programme start="20260101000000" channel="a"><icon src="kept"/><icon>broken</programme></tv>`,
	} {
		err := Parse(strings.NewReader(input), Handler{
			Channel:   func(Channel) error { t.Error("emitted malformed channel"); return nil },
			Programme: func(Programme) error { t.Error("emitted malformed programme"); return nil },
		})
		if err == nil {
			t.Errorf("parsed malformed list metadata in %q", input)
		}
	}
}

func TestMalformedNestedScalarMetadata(t *testing.T) {
	input := `<tv><programme start="20260101000000" channel="a"><title><b></title></programme></tv>`
	if err := Parse(strings.NewReader(input), Handler{Programme: func(Programme) error {
		t.Error("emitted malformed programme")
		return nil
	}}); err == nil {
		t.Fatal("parsed malformed nested scalar metadata")
	}
}

func TestScalarMetadataIsByteBoundedWhileTheDocumentIsValidated(t *testing.T) {
	huge := "  " + strings.Repeat("é", maxFieldBytes) + " tail  "
	doc := `<tv><channel id="a"><icon src="first"/><icon src="ignored"/></channel>` +
		`<programme start="20260101000000" channel="a">` +
		`<title>` + huge + `</title><title>ignored</title>` +
		`<sub-title>` + huge + `</sub-title><desc>` + huge + `</desc>` +
		`<icon src="first"/><icon src="ignored"/></programme></tv>`
	var channel Channel
	var programme Programme
	if err := Parse(strings.NewReader(doc), Handler{
		Channel:   func(value Channel) error { channel = value; return nil },
		Programme: func(value Programme) error { programme = value; return nil },
	}); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"title": programme.Title, "subtitle": programme.SubTitle, "description": programme.Desc,
	} {
		if len(value) > maxFieldBytes || !utf8.ValidString(value) || !strings.HasPrefix(value, "é") {
			t.Errorf("%s retained %d invalid or untrimmed bytes", name, len(value))
		}
	}
	if channel.Icon != "first" || programme.Icon != "first" || programme.Title == "ignored" {
		t.Fatalf("first scalar values were not retained: channel=%+v programme=%+v", channel, programme)
	}
}

func TestBoundedTextPreservesInternalWhitespaceAndDropsTrailingWhitespace(t *testing.T) {
	if got := clip("  short value  "); got != "short value" {
		t.Fatalf("clip = %q", got)
	}
	doc := "<tv><programme start=\"20260101000000\" channel=\"a\"><title>  Alpha\t β  </title></programme></tv>"
	var got Programme
	if err := Parse(strings.NewReader(doc), Handler{Programme: func(value Programme) error { got = value; return nil }}); err != nil {
		t.Fatal(err)
	}
	if got.Title != "Alpha\t β" {
		t.Fatalf("title = %q, want trimmed text with internal whitespace", got.Title)
	}
	boundary := strings.Repeat("a", maxFieldBytes-2) + " éignored"
	doc = `<tv><programme start="20260101000000" channel="a"><title>` + boundary + `</title></programme></tv>`
	if err := Parse(strings.NewReader(doc), Handler{Programme: func(value Programme) error { got = value; return nil }}); err != nil {
		t.Fatal(err)
	}
	if got.Title != strings.Repeat("a", maxFieldBytes-2) || strings.HasSuffix(got.Title, " ") {
		t.Fatalf("boundary title retained %d bytes with trailing whitespace: %q", len(got.Title), got.Title[len(got.Title)-4:])
	}
}

func TestLongXMLTokensAreChunkedWithoutChangingMetadata(t *testing.T) {
	huge := strings.Repeat("x", 3*xmlTokenChunkBytes)
	doc := `<tv><!--` + huge + `--><programme start="20260101000000" channel="a">` +
		`<title><![CDATA[` + huge + `]]></title><desc>` + huge + `</desc></programme></tv>`
	var got Programme
	if err := Parse(strings.NewReader(doc), Handler{Programme: func(value Programme) error { got = value; return nil }}); err != nil {
		t.Fatal(err)
	}
	if got.Title != strings.Repeat("x", maxFieldBytes) || got.Desc != strings.Repeat("x", maxFieldBytes) {
		t.Fatalf("chunked metadata lengths = title %d desc %d", len(got.Title), len(got.Desc))
	}
}

func TestChunkingPreservesMalformedXMLDetection(t *testing.T) {
	prefix := strings.Repeat("x", xmlTokenChunkBytes)
	for name, doc := range map[string]string{
		"entity":         `<tv><channel id="a"><display-name>` + prefix + `&private;</display-name></channel></tv>`,
		"forbidden text": `<tv><channel id="a"><display-name>` + prefix + `]]></display-name></channel></tv>`,
		"comment":        `<tv><!--` + prefix + `--invalid--></tv>`,
	} {
		if err := Parse(strings.NewReader(doc), Handler{Channel: func(Channel) error { return nil }}); err == nil {
			t.Errorf("%s: malformed XML passed after token chunking", name)
		}
	}
}

func TestOversizedXMLMarkupFailsClosed(t *testing.T) {
	doc := `<tv><channel id="` + strings.Repeat("x", maxXMLMarkupBytes) + `"/></tv>`
	if err := Parse(strings.NewReader(doc), Handler{Channel: func(Channel) error { return nil }}); !errors.Is(err, errXMLMarkupTooLarge) {
		t.Fatalf("err = %v, want errXMLMarkupTooLarge", err)
	}
}

func BenchmarkParseRepeatedProgrammeMetadata(b *testing.B) {
	const field = "<category>News</category><rating system=\"TV\"><value>TV-G</value></rating>"
	guide := "<tv><programme start=\"20260101000000\" channel=\"a\">" +
		strings.Repeat(field, 256) + "</programme></tv>"
	handler := Handler{Programme: func(p Programme) error {
		if len(p.Categories) != maxListItems || len(p.Ratings) != maxListItems {
			b.Fatalf("retained %d categories and %d ratings", len(p.Categories), len(p.Ratings))
		}
		return nil
	}}
	b.SetBytes(int64(len(guide)))
	b.ReportAllocs()
	for b.Loop() {
		if err := Parse(strings.NewReader(guide), handler); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseHugeDiscardedScalarMetadata(b *testing.B) {
	huge := strings.Repeat("metadata", 128<<10)
	guide := `<tv><programme start="20260101000000" channel="a"><title>kept</title><title>` + huge + `</title></programme></tv>`
	b.SetBytes(int64(len(guide)))
	b.ReportAllocs()
	for b.Loop() {
		if err := Parse(strings.NewReader(guide), Handler{Programme: func(Programme) error { return nil }}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestLatin1ReaderSmallBuffer(t *testing.T) {
	r := &latin1Reader{r: bufio.NewReader(strings.NewReader("\xe9A"))}
	if n, err := r.Read(nil); n != 0 || err != nil {
		t.Fatalf("empty Read = %d %v", n, err)
	}
	p := make([]byte, 1)
	for _, want := range []byte("éA") {
		if n, err := r.Read(p); n != 1 || err != nil || p[0] != want {
			t.Fatalf("Read = %d %v %x, want %x", n, err, p[:n], want)
		}
	}
	if n, err := r.Read(p); n != 0 || err != io.EOF {
		t.Fatalf("final Read = %d %v", n, err)
	}
}

type terminalErrorReader struct {
	err error
}

func (r *terminalErrorReader) Read(p []byte) (int, error) {
	if r.err == nil {
		return 0, io.EOF
	}
	err := r.err
	r.err = nil
	return copy(p, "Caf\xe9"), err
}

func TestLatin1ReaderPreservesTerminalError(t *testing.T) {
	sentinel := errors.New("guide download interrupted")
	r := &latin1Reader{r: bufio.NewReader(&terminalErrorReader{err: sentinel})}
	got, err := io.ReadAll(r)
	if string(got) != "Café" || !errors.Is(err, sentinel) {
		t.Fatalf("ReadAll = %q, %v, want Café with original error", got, err)
	}
}

func BenchmarkLatin1Reader(b *testing.B) {
	guide := bytes.Repeat([]byte("Caf\xe9 TV\n"), 16*1024)
	b.SetBytes(int64(len(guide)))
	b.ReportAllocs()
	for b.Loop() {
		r := &latin1Reader{r: bufio.NewReader(bytes.NewReader(guide))}
		if _, err := io.Copy(io.Discard, r); err != nil {
			b.Fatal(err)
		}
	}
}

func TestParseProgrammeMetadata(t *testing.T) {
	doc := `<tv>
  <programme channel="ch1" start="20261130180000 +0000" stop="20261130190000 +0000">
    <title>Drama</title>
    <sub-title>Pilot</sub-title>
    <date>2026</date>
    <episode-num system="xmltv_ns">0.0.0/1</episode-num>
    <episode-num system="onscreen">S01E01</episode-num>
    <episode-num system="empty"></episode-num>
    <previously-shown start="20261129180000 +0000"/>
    <premiere>Series premiere</premiere>
    <live/>
  </programme>
  <programme channel="ch1" start="20261130190000 +0000">
    <title>Many Episodes</title>` +
		strings.Repeat(`<episode-num system="onscreen">E</episode-num>`, maxListItems+3) + `
  </programme>
</tv>`
	var got []Programme
	if err := Parse(strings.NewReader(doc), Handler{
		Programme: func(p Programme) error { got = append(got, p); return nil },
	}); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(programmes) = %d, want 2", len(got))
	}
	first := got[0]
	wantEp := []EpisodeNum{
		{System: "xmltv_ns", Value: "0.0.0/1"},
		{System: "onscreen", Value: "S01E01"},
	}
	if !reflect.DeepEqual(first.EpisodeNums, wantEp) {
		t.Errorf("EpisodeNums = %+v, want %+v", first.EpisodeNums, wantEp)
	}
	if first.Date != "2026" || !first.PreviouslyShown || !first.Premiere || !first.Live {
		t.Errorf("metadata = date:%q prev:%v prem:%v live:%v", first.Date, first.PreviouslyShown, first.Premiere, first.Live)
	}
	if len(got[1].EpisodeNums) != maxListItems {
		t.Errorf("len(EpisodeNums) = %d, want %d", len(got[1].EpisodeNums), maxListItems)
	}

	malformed := `<tv><programme channel="ch1" start="20261130180000 +0000"><episode-num>unclosed</programme></tv>`
	if err := Parse(strings.NewReader(malformed), Handler{Programme: func(Programme) error { return nil }}); err == nil {
		t.Fatal("expected error for malformed episode-num")
	}
}

func TestParseTimeFractionalSecondsAndNamedZones(t *testing.T) {
	cases := []struct {
		in   string
		want time.Time
	}{
		{"20261130180000.5 +0000", time.Date(2026, 11, 30, 18, 0, 0, 500_000_000, time.UTC)},
		{"20261130180000.123456 -0500", time.Date(2026, 11, 30, 23, 0, 0, 123_456_000, time.UTC)},
		{"20261130180000.250", time.Date(2026, 11, 30, 18, 0, 0, 250_000_000, time.UTC)},
		{"20261130180000,25", time.Date(2026, 11, 30, 18, 0, 0, 250_000_000, time.UTC)},
		{"20261130180000Z", time.Date(2026, 11, 30, 18, 0, 0, 0, time.UTC)},
		{"20261130180000 Z", time.Date(2026, 11, 30, 18, 0, 0, 0, time.UTC)},
		{"20261130180000 GMT", time.Date(2026, 11, 30, 18, 0, 0, 0, time.UTC)},
		{"20261130180000.125 UTC", time.Date(2026, 11, 30, 18, 0, 0, 125_000_000, time.UTC)},
		{"20261130180000 EST", time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC)},
		{"20261130180000 EDT", time.Date(2026, 11, 30, 22, 0, 0, 0, time.UTC)},
		{"20261130180000 CST", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
		{"20261130180000 CDT", time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC)},
		{"20261130180000 MST", time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)},
		{"20261130180000 MDT", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
		{"202612312330\tMST", time.Date(2027, 1, 1, 6, 30, 0, 0, time.UTC)},
		{"20261130180000.25 MDT", time.Date(2026, 12, 1, 0, 0, 0, 250_000_000, time.UTC)},
		{"20261130180000 PST", time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC)},
		{"20261130180000 PDT", time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)},
		{"20261130180000 CET", time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)},
		{"20261130180000 CEST", time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)},
	}
	for _, tc := range cases {
		got, ok := ParseTime(tc.in)
		if !ok || !got.Equal(tc.want) || got.Location() != time.UTC {
			t.Errorf("ParseTime(%q) = (%v, %v), want (%v, true)", tc.in, got, ok, tc.want)
		}
	}
}
