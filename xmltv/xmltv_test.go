package xmltv

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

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
		"2026-11-30", "202611301730 CST", "202611301730 XYZ", "202611301730 +0100 UTC",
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
