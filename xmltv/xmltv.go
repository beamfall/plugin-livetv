// Package xmltv reads XMLTV programme guides as a stream: each <channel> and
// <programme> element is decoded on its own and handed to a callback, so a
// guide of any length is read in bounded memory.
package xmltv

import (
	"bufio"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

// maxFieldBytes caps any one text value kept from the guide.
const maxFieldBytes = 4096

// maxListItems caps display names, categories and ratings kept per element.
const maxListItems = 16

// Channel is one <channel> element.
type Channel struct {
	// ID is the channel id programmes refer to.
	ID string
	// DisplayNames are the channel's display names in document order.
	DisplayNames []string
	// Icon is the first icon address.
	Icon string
}

// Programme is one <programme> element.
type Programme struct {
	// Channel is the id of the channel the programme airs on.
	Channel string
	// Start is when it begins. Stop is when it ends, or the zero time when
	// the guide omits it.
	Start time.Time
	Stop  time.Time
	// Title, SubTitle and Desc are the first non-empty value of each
	// element, whatever its language.
	Title    string
	SubTitle string
	Desc     string
	// Categories are the category values in document order.
	Categories []string
	// Icon is the first icon address.
	Icon string
	// Ratings are the rating values with their rating system.
	Ratings []Rating
}

// Rating is one <rating> element.
type Rating struct {
	System string
	Value  string
}

// Handler receives decoded elements. A nil callback skips that element kind.
// A callback error stops Parse and is returned as is.
type Handler struct {
	Channel   func(Channel) error
	Programme func(Programme) error
}

// Parse decodes an XMLTV document from r. Elements other than <channel> and
// <programme> are skipped. A programme whose start time does not parse is
// skipped, not fatal; a stop time that does not parse is left zero. Malformed
// XML is an error. Documents declared as ISO-8859-1 or US-ASCII are accepted
// as well as UTF-8.
func Parse(r io.Reader, h Handler) error {
	d := xml.NewDecoder(bufio.NewReader(r))
	d.CharsetReader = charsetReader
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("xmltv: %w", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "channel":
			if err := decodeChannel(d, start, h.Channel); err != nil {
				return err
			}
		case "programme":
			if err := decodeProgramme(d, start, h.Programme); err != nil {
				return err
			}
		}
	}
}

type text struct {
	Value string `xml:",chardata"`
}

type icon struct {
	Src string `xml:"src,attr"`
}

type rawChannel struct {
	ID           string   `xml:"id,attr"`
	DisplayNames textList `xml:"display-name"`
	Icons        []icon   `xml:"icon"`
}

type rawRating struct {
	System string `xml:"system,attr"`
	Value  string `xml:"value"`
}

type textList []string

// Decode up to the retention limit and check the XML syntax of later elements
// without retaining their values.
func (list *textList) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	if len(*list) == maxListItems {
		return d.Skip()
	}
	var raw text
	if err := d.DecodeElement(&raw, &start); err != nil {
		return err
	}
	if value := clip(raw.Value); value != "" {
		*list = append(*list, value)
	}
	return nil
}

type ratingList []Rating

func (list *ratingList) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	if len(*list) == maxListItems {
		return d.Skip()
	}
	var raw rawRating
	if err := d.DecodeElement(&raw, &start); err != nil {
		return err
	}
	if value := clip(raw.Value); value != "" {
		*list = append(*list, Rating{System: clip(raw.System), Value: value})
	}
	return nil
}

type rawProgramme struct {
	Start      string     `xml:"start,attr"`
	Stop       string     `xml:"stop,attr"`
	Channel    string     `xml:"channel,attr"`
	Titles     []text     `xml:"title"`
	SubTitles  []text     `xml:"sub-title"`
	Descs      []text     `xml:"desc"`
	Categories textList   `xml:"category"`
	Icons      []icon     `xml:"icon"`
	Ratings    ratingList `xml:"rating"`
}

func decodeChannel(d *xml.Decoder, start xml.StartElement, fn func(Channel) error) error {
	if fn == nil {
		return skip(d)
	}
	var raw rawChannel
	if err := d.DecodeElement(&raw, &start); err != nil {
		return fmt.Errorf("xmltv: channel: %w", err)
	}
	c := Channel{ID: clip(raw.ID), DisplayNames: raw.DisplayNames, Icon: firstIcon(raw.Icons)}
	if c.ID == "" {
		return nil
	}
	return fn(c)
}

func decodeProgramme(d *xml.Decoder, start xml.StartElement, fn func(Programme) error) error {
	if fn == nil {
		return skip(d)
	}
	var raw rawProgramme
	if err := d.DecodeElement(&raw, &start); err != nil {
		return fmt.Errorf("xmltv: programme: %w", err)
	}
	begin, ok := ParseTime(raw.Start)
	if !ok || strings.TrimSpace(raw.Channel) == "" {
		return nil
	}
	stop, _ := ParseTime(raw.Stop)
	p := Programme{
		Channel:    clip(raw.Channel),
		Start:      begin,
		Stop:       stop,
		Title:      first(raw.Titles),
		SubTitle:   first(raw.SubTitles),
		Desc:       first(raw.Descs),
		Categories: raw.Categories,
		Icon:       firstIcon(raw.Icons),
		Ratings:    raw.Ratings,
	}
	return fn(p)
}

func skip(d *xml.Decoder) error {
	if err := d.Skip(); err != nil {
		return fmt.Errorf("xmltv: %w", err)
	}
	return nil
}

const (
	secondsWithZone = "20060102150405-0700"
	secondsInUTC    = "20060102150405"
	minutesWithZone = "200601021504-0700"
	minutesInUTC    = "200601021504"
)

var timeLayouts = []string{secondsWithZone, secondsInUTC, minutesWithZone, minutesInUTC}

// ParseTime parses an XMLTV timestamp such as "20261130180000 +0100".
func ParseTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if zoneStart := strings.LastIndexAny(s, " \t\r\n"); zoneStart >= 0 {
		// The XMLTV DTD explicitly defines BST as +0100. UTC has zero offset.
		switch s[zoneStart+1:] {
		case "BST":
			s = strings.TrimSpace(s[:zoneStart]) + "+0100"
		case "UTC":
			s = strings.TrimSpace(s[:zoneStart]) + "+0000"
		}
	}
	s = strings.ReplaceAll(s, " ", "")
	// Choose the expected layout for ordinary guide times so valid timestamps
	// do not allocate parse errors for the other layouts.
	preferred := secondsWithZone
	switch len(s) {
	case len(secondsInUTC):
		preferred = secondsInUTC
	case len(minutesWithZone):
		preferred = minutesWithZone
	case len(minutesInUTC):
		preferred = minutesInUTC
	}
	if t, err := time.Parse(preferred, s); err == nil {
		return t.UTC(), true
	}
	// The parser also accepts timestamps with fractions of a second, whose
	// length need not match a layout.
	for _, layout := range timeLayouts {
		if layout == preferred {
			continue
		}
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func first(values []text) string {
	for _, v := range values {
		if s := clip(v.Value); s != "" {
			return s
		}
	}
	return ""
}

func firstIcon(icons []icon) string {
	for _, i := range icons {
		if s := clip(i.Src); s != "" {
			return s
		}
	}
	return ""
}

// clip trims a value and bounds it to maxFieldBytes without splitting a rune.
func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxFieldBytes {
		return s
	}
	cut := maxFieldBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// charsetReader accepts the single-byte encodings guides commonly declare.
func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	switch strings.ToLower(strings.TrimSpace(charset)) {
	case "iso-8859-1", "iso8859-1", "latin1", "latin-1", "us-ascii", "ascii":
		return &latin1Reader{r: bufio.NewReader(input)}, nil
	}
	return nil, fmt.Errorf("unsupported encoding %q", charset)
}

// latin1Reader decodes ISO-8859-1, a superset of US-ASCII, to UTF-8.
type latin1Reader struct {
	r       *bufio.Reader
	pending byte
}

func (l *latin1Reader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	n := 0
	if l.pending != 0 {
		p[0] = l.pending
		l.pending = 0
		n++
	}
	for n < len(p) {
		b, err := l.r.ReadByte()
		if err != nil {
			return n, err
		}
		if b < utf8.RuneSelf {
			p[n] = b
			n++
			continue
		}

		// Non-ASCII Latin-1 characters need exactly two UTF-8 bytes.
		p[n] = 0xc0 | b>>6
		n++
		continuation := 0x80 | b&0x3f
		if n == len(p) {
			l.pending = continuation
			break
		}
		p[n] = continuation
		n++
	}
	return n, nil
}
