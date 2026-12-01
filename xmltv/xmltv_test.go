package xmltv

import (
	"bytes"
	"errors"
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
	for _, s := range []string{"20261130183000 +0100", "20261130173000", "202611301730", "202611301830 +0100", " 20261130173000+0000 "} {
		got, ok := ParseTime(s)
		if !ok || !got.Equal(want) || got.Location() != time.UTC {
			t.Errorf("ParseTime(%q) = %v %v", s, got, ok)
		}
	}
	if _, ok := ParseTime("2026-11-30"); ok {
		t.Error("ParseTime accepted an ISO date")
	}
}

func TestBounds(t *testing.T) {
	long := "a" + strings.Repeat("é", maxFieldBytes)
	if got := clip(long); len(got) > maxFieldBytes || !strings.HasSuffix(got, "é") {
		t.Errorf("clip len = %d", len(got))
	}
	var b strings.Builder
	b.WriteString(`<tv><programme start="20260101000000" channel="a">`)
	for range maxListItems + 4 {
		b.WriteString(`<category>c</category><rating><value>v</value></rating>`)
	}
	b.WriteString(`<icon src=""/><icon src="https://i.example.test/x.png"/></programme></tv>`)
	var got Programme
	if err := Parse(strings.NewReader(b.String()), Handler{Programme: func(p Programme) error { got = p; return nil }}); err != nil {
		t.Fatal(err)
	}
	if len(got.Categories) != maxListItems || len(got.Ratings) != maxListItems || got.Icon != "https://i.example.test/x.png" {
		t.Errorf("categories %d ratings %d icon %q", len(got.Categories), len(got.Ratings), got.Icon)
	}
}

func TestLatin1ReaderSmallBuffer(t *testing.T) {
	r := &latin1Reader{r: nil}
	r.buf = []byte("é")
	p := make([]byte, 1)
	n, err := r.Read(p)
	if n != 1 || err != nil {
		t.Fatalf("Read = %d %v", n, err)
	}
}
