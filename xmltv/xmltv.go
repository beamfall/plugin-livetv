// Package xmltv reads XMLTV programme guides as a stream: each <channel> and
// <programme> element is decoded on its own and handed to a callback, so a
// guide of any length is read in bounded memory.
package xmltv

import (
	"bufio"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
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
	// EpisodeNums are the episode numbers with their numbering system.
	EpisodeNums []EpisodeNum
	// Date is the first non-empty <date> value (e.g. production year).
	Date string
	// PreviouslyShown, Premiere, and Live record the presence of the
	// corresponding XMLTV programme flags.
	PreviouslyShown bool
	Premiere        bool
	Live            bool
}

// EpisodeNum is one <episode-num> element.
type EpisodeNum struct {
	System string
	Value  string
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
	return ParseContext(context.Background(), r, h)
}

// ParseContext is Parse with cancellation observed while the decoder reads,
// including channel-only documents and oversized elements that have not yet
// reached a callback.
func ParseContext(ctx context.Context, r io.Reader, h Handler) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d := xml.NewDecoder(newChunkXMLReader(contextReader{ctx: ctx, reader: r}))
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

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (reader contextReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	count, err := reader.reader.Read(buffer)
	if contextErr := reader.ctx.Err(); contextErr != nil {
		return count, contextErr
	}
	return count, err
}

type rawChannel struct {
	ID           string    `xml:"id,attr"`
	DisplayNames textList  `xml:"display-name"`
	Icon         firstIcon `xml:"icon"`
}

type rawRating struct {
	System string      `xml:"system,attr"`
	Value  boundedText `xml:"value"`
}

type textList []string

// boundedText decodes an element's direct character data without ever retaining
// more than maxFieldBytes. Leading and trailing Unicode whitespace is removed,
// matching clip, while the decoder still consumes and validates the whole
// element after the retained prefix fills.
type boundedText string

func (value *boundedText) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	text, err := decodeBoundedText(d, start)
	*value = boundedText(text)
	return err
}

type boundedTextBuilder struct {
	value   []byte
	pending []byte
	started bool
	full    bool
}

func (b *boundedTextBuilder) add(data []byte) {
	for len(data) > 0 && !b.full {
		r, size := utf8.DecodeRune(data)
		data = data[size:]
		if unicode.IsSpace(r) {
			if b.started && len(b.value)+len(b.pending)+size <= maxFieldBytes {
				b.pending = utf8.AppendRune(b.pending, r)
			}
			continue
		}
		b.started = true
		if len(b.value)+len(b.pending)+size > maxFieldBytes {
			b.full = true
			b.pending = b.pending[:0]
			return
		}
		b.value = append(b.value, b.pending...)
		b.pending = b.pending[:0]
		b.value = utf8.AppendRune(b.value, r)
	}
}

func decodeBoundedText(d *xml.Decoder, start xml.StartElement) (string, error) {
	var b boundedTextBuilder
	for {
		token, err := d.Token()
		if err != nil {
			return "", err
		}
		switch token := token.(type) {
		case xml.CharData:
			b.add(token)
		case xml.StartElement:
			if err := d.Skip(); err != nil {
				return "", err
			}
		case xml.EndElement:
			if token.Name == start.Name {
				return string(b.value), nil
			}
		}
	}
}

// Decode up to the retention limit and check the XML syntax of later elements
// without retaining their values.
func (list *textList) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	if len(*list) == maxListItems {
		return d.Skip()
	}
	value, err := decodeBoundedText(d, start)
	if err != nil {
		return err
	}
	if value != "" {
		*list = append(*list, value)
	}
	return nil
}

// firstText retains the first non-empty occurrence of a scalar element and
// validates every later occurrence without allocating its body.
type firstText string

func (value *firstText) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	if *value != "" {
		return d.Skip()
	}
	text, err := decodeBoundedText(d, start)
	if text != "" {
		*value = firstText(text)
	}
	return err
}

// firstIcon retains only the first non-empty src attribute and skips every
// icon body. Attributes are already materialized by encoding/xml, but no icon
// slice or repeated value survives the element callback.
type firstIcon string

func (value *firstIcon) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	if *value == "" {
		for _, attr := range start.Attr {
			if attr.Name.Local == "src" {
				if src := clip(attr.Value); src != "" {
					*value = firstIcon(src)
				}
				break
			}
		}
	}
	return d.Skip()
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
	if value := string(raw.Value); value != "" {
		*list = append(*list, Rating{System: clip(raw.System), Value: value})
	}
	return nil
}

type episodeNumList []EpisodeNum

func (list *episodeNumList) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	if len(*list) == maxListItems {
		return d.Skip()
	}
	var system string
	for _, attr := range start.Attr {
		if attr.Name.Local == "system" {
			system = clip(attr.Value)
			break
		}
	}
	value, err := decodeBoundedText(d, start)
	if err != nil {
		return err
	}
	if value != "" {
		*list = append(*list, EpisodeNum{System: system, Value: value})
	}
	return nil
}

type xmlFlag bool

func (flag *xmlFlag) UnmarshalXML(d *xml.Decoder, _ xml.StartElement) error {
	*flag = true
	return d.Skip()
}

type rawProgramme struct {
	Start           string         `xml:"start,attr"`
	Stop            string         `xml:"stop,attr"`
	Channel         string         `xml:"channel,attr"`
	Title           firstText      `xml:"title"`
	SubTitle        firstText      `xml:"sub-title"`
	Desc            firstText      `xml:"desc"`
	Categories      textList       `xml:"category"`
	Icon            firstIcon      `xml:"icon"`
	Ratings         ratingList     `xml:"rating"`
	EpisodeNums     episodeNumList `xml:"episode-num"`
	Date            firstText      `xml:"date"`
	PreviouslyShown xmlFlag        `xml:"previously-shown"`
	Premiere        xmlFlag        `xml:"premiere"`
	Live            xmlFlag        `xml:"live"`
}

func decodeChannel(d *xml.Decoder, start xml.StartElement, fn func(Channel) error) error {
	if fn == nil {
		return skip(d)
	}
	var raw rawChannel
	if err := d.DecodeElement(&raw, &start); err != nil {
		return fmt.Errorf("xmltv: channel: %w", err)
	}
	c := Channel{ID: clip(raw.ID), DisplayNames: raw.DisplayNames, Icon: string(raw.Icon)}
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
	channel := clip(raw.Channel)
	begin, ok := ParseTime(clip(raw.Start))
	if !ok || channel == "" {
		return nil
	}
	stop, _ := ParseTime(clip(raw.Stop))
	p := Programme{
		Channel:         channel,
		Start:           begin,
		Stop:            stop,
		Title:           string(raw.Title),
		SubTitle:        string(raw.SubTitle),
		Desc:            string(raw.Desc),
		Categories:      raw.Categories,
		Icon:            string(raw.Icon),
		Ratings:         raw.Ratings,
		EpisodeNums:     raw.EpisodeNums,
		Date:            string(raw.Date),
		PreviouslyShown: bool(raw.PreviouslyShown),
		Premiere:        bool(raw.Premiere),
		Live:            bool(raw.Live),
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
	secondsWithFracZone = "20060102150405.999999999-0700"
	secondsWithFracUTC  = "20060102150405.999999999"
	secondsWithZone     = "20060102150405-0700"
	secondsInUTC        = "20060102150405"
	minutesWithZone     = "200601021504-0700"
	minutesInUTC        = "200601021504"
)

var timeLayouts = []string{
	secondsWithFracZone,
	secondsWithFracUTC,
	secondsWithZone,
	secondsInUTC,
	minutesWithZone,
	minutesInUTC,
}

var namedTimezones = map[string]string{
	"UTC":  "+0000",
	"GMT":  "+0000",
	"Z":    "+0000",
	"BST":  "+0100",
	"CET":  "+0100",
	"CEST": "+0200",
	"EST":  "-0500",
	"EDT":  "-0400",
	"CST":  "-0600",
	"CDT":  "-0500",
	"MST":  "-0700",
	"MDT":  "-0600",
	"PST":  "-0800",
	"PDT":  "-0700",
}

// ParseTime parses an XMLTV timestamp such as "20261130180000 +0100".
func ParseTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if zoneStart := strings.LastIndexAny(s, " \t\r\n"); zoneStart >= 0 {
		if offset, ok := namedTimezones[s[zoneStart+1:]]; ok {
			s = strings.TrimSpace(s[:zoneStart]) + offset
		}
	} else if strings.HasSuffix(s, "Z") {
		s = s[:len(s)-1] + "+0000"
	}
	s = strings.ReplaceAll(s, " ", "")
	// Choose the expected layout for ordinary guide times so valid timestamps
	// do not allocate parse errors for the other layouts.
	preferred := secondsWithZone
	switch {
	case strings.ContainsRune(s, '.'):
		if strings.ContainsAny(s, "+-") {
			preferred = secondsWithFracZone
		} else {
			preferred = secondsWithFracUTC
		}
	case len(s) == len(secondsInUTC):
		preferred = secondsInUTC
	case len(s) == len(minutesWithZone):
		preferred = minutesWithZone
	case len(s) == len(minutesInUTC):
		preferred = minutesInUTC
	}
	if t, err := time.Parse(preferred, s); err == nil {
		return t.UTC(), true
	}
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

// clip trims a value and bounds it to maxFieldBytes without splitting a rune.
func clip(s string) string {
	originalLen := len(s)
	s = strings.TrimSpace(s)
	if len(s) <= maxFieldBytes {
		if len(s) != originalLen {
			return strings.Clone(s)
		}
		return s
	}
	cut := maxFieldBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.Clone(s[:cut])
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
