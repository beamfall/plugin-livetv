// Package m3u parses extended M3U playlists of live channels: the #EXTM3U
// header's guide hints, #EXTINF entries with their tvg-* and group-title
// attributes, #EXTGRP groups and the #EXTVLCOPT user agent and referrer.
//
// The parser is lenient about formatting and strict about size: it never
// fails on a malformed entry, it skips it, and it stops after MaxEntries.
package m3u

import (
	"bytes"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/language"
)

// MaxEntries caps the entries Parse returns. Playlists that also list
// on-demand titles can hold hundreds of thousands of lines; a live lineup
// never needs that many.
const MaxEntries = 100_000

// maxFieldBytes caps any one text value kept from an entry.
const maxFieldBytes = 2048

const (
	maxAdvisoryAttributeBytes = 512
	maxAdvisoryValueBytes     = 63
	maxAdvisoryValues         = 8
	maxCatchupDays            = 31
)

// CatchupMode is a closed advisory M3U catch-up mechanism. It does not
// authorize replay or carry the catchup-source URL template.
type CatchupMode string

const (
	CatchupDefault   CatchupMode = "default"
	CatchupAppend    CatchupMode = "append"
	CatchupShift     CatchupMode = "shift"
	CatchupFlussonic CatchupMode = "flussonic"
	CatchupXtream    CatchupMode = "xc"
)

// ProtectionSystem is a closed protected-playback hint. ProtectionUnsupported
// means a non-empty license type was present but no licensed flow is known.
type ProtectionSystem string

const (
	ProtectionWidevine    ProtectionSystem = "widevine"
	ProtectionPlayReady   ProtectionSystem = "playready"
	ProtectionFairPlay    ProtectionSystem = "fairplay"
	ProtectionClearKey    ProtectionSystem = "clearkey"
	ProtectionUnsupported ProtectionSystem = "unsupported"
)

// AdvisoryMetadata contains bounded, untrusted playlist hints. It deliberately
// has no provider identity, rights decision, origin, replay template, license
// URL, token or credential. Core must not treat these fields as authoritative.
type AdvisoryMetadata struct {
	Countries   []string
	Languages   []string
	CatchupMode CatchupMode
	CatchupDays uint8
	Protection  ProtectionSystem
}

// Playlist is a parsed M3U playlist.
type Playlist struct {
	// GuideURLs are the guide addresses the header advertises through
	// url-tvg or x-tvg-url, in order. They are untrusted hints.
	GuideURLs []string
	// Entries are the playlist entries with a stream address, in order.
	Entries []Entry
	// Truncated reports that the playlist held more than MaxEntries
	// entries and the rest were not read.
	Truncated bool
}

// Entry is one playlist entry.
type Entry struct {
	// Title is the display name after the #EXTINF comma.
	Title string
	// GuideID is the tvg-id attribute: the guide channel id.
	GuideID string
	// GuideName is the tvg-name attribute.
	GuideName string
	// Number is the channel number from tvg-chno, channel-number or
	// tvg-num, in that order of preference.
	Number string
	// Group is the group-title attribute, else the #EXTGRP before the entry.
	Group string
	// Logo is the tvg-logo attribute.
	Logo string
	// URL is the stream address line.
	URL string
	// UserAgent and Referrer come from #EXTVLCOPT http-user-agent and
	// http-referrer lines before the stream address.
	UserAgent string
	Referrer  string
	// Advisory holds bounded non-authoritative locale and capability hints.
	// It is nil for the common case where the playlist declares none.
	Advisory *AdvisoryMetadata
}

// Parse reads an M3U playlist. A leading byte order mark, CRLF line ends and
// a missing #EXTM3U header are accepted. A stream address with no #EXTINF
// before it becomes an entry titled by the address's last path element.
func Parse(data []byte) Playlist {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var (
		p        Playlist
		pending  Entry
		hasInfo  bool
		extGroup string
	)
	reset := func() {
		pending, hasInfo, extGroup = Entry{}, false, ""
	}
	for len(data) > 0 {
		var line []byte
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = data[:i], data[i+1:]
		} else {
			line, data = data, nil
		}
		text := strings.TrimSpace(string(line))
		switch {
		case text == "":
			continue
		case hasPrefixFold(text, "#EXTM3U"):
			p.GuideURLs = appendGuideURLs(p.GuideURLs, parseAttrs(text[len("#EXTM3U"):]))
		case hasPrefixFold(text, "#EXTINF:"):
			// #EXTGRP, #EXTVLCOPT and #KODIPROP lines may sit before or after the
			// #EXTINF line; all belong to the next stream address.
			info := parseExtinf(text[len("#EXTINF:"):])
			info.UserAgent, info.Referrer = pending.UserAgent, pending.Referrer
			if pending.Advisory != nil && pending.Advisory.Protection != "" {
				if info.Advisory == nil {
					info.Advisory = &AdvisoryMetadata{}
				}
				info.Advisory.Protection = mergeProtection(
					info.Advisory.Protection, pending.Advisory.Protection)
			}
			pending, hasInfo = info, true
		case hasPrefixFold(text, "#EXTGRP:"):
			extGroup = clip(strings.TrimSpace(text[len("#EXTGRP:"):]))
		case hasPrefixFold(text, "#EXTVLCOPT:"):
			name, value, _ := strings.Cut(text[len("#EXTVLCOPT:"):], "=")
			switch strings.ToLower(strings.TrimSpace(name)) {
			case "http-user-agent":
				pending.UserAgent = clip(strings.TrimSpace(value))
			case "http-referrer", "http-referer":
				pending.Referrer = clip(strings.TrimSpace(value))
			}
		case hasPrefixFold(text, "#KODIPROP:"):
			name, value, _ := strings.Cut(text[len("#KODIPROP:"):], "=")
			if strings.EqualFold(strings.TrimSpace(name), "inputstream.adaptive.license_type") {
				protection := normalizeProtection(value)
				if protection != "" {
					if pending.Advisory == nil {
						pending.Advisory = &AdvisoryMetadata{}
					}
					pending.Advisory.Protection = mergeProtection(
						pending.Advisory.Protection, protection)
				}
			}
		case strings.HasPrefix(text, "#"):
			continue
		default:
			if len(p.Entries) == MaxEntries {
				p.Truncated = true
				return p
			}
			entry := pending
			entry.URL = text
			if entry.Group == "" {
				entry.Group = extGroup
			}
			if !hasInfo || entry.Title == "" {
				entry.Title = fallbackTitle(entry, text)
			}
			if utf8.ValidString(entry.URL) && len(entry.URL) <= 8192 {
				p.Entries = append(p.Entries, entry)
			}
			reset()
		}
	}
	return p
}

// parseExtinf parses the text after "#EXTINF:": a duration, attributes and
// the title after the first comma outside quotes.
func parseExtinf(s string) Entry {
	head, title := splitTitle(s)
	attrs := parseAttrs(head)
	e := Entry{
		Title:     clip(strings.TrimSpace(title)),
		GuideID:   clip(attrs["tvg-id"]),
		GuideName: clip(attrs["tvg-name"]),
		Group:     clip(attrs["group-title"]),
		Logo:      clip(attrs["tvg-logo"]),
	}
	catchupMode := normalizeCatchupMode(attrs["catchup"])
	catchupDays := normalizeCatchupDays(attrs["catchup-days"])
	if catchupMode == "" {
		catchupDays = 0
	}
	advisory := AdvisoryMetadata{
		Countries:   normalizeAdvisoryList(attrs["tvg-country"], normalizeCountry),
		Languages:   normalizeAdvisoryList(attrs["tvg-language"], normalizeLanguage),
		CatchupMode: catchupMode,
		CatchupDays: catchupDays,
	}
	if !advisory.empty() {
		e.Advisory = &advisory
	}
	for _, name := range []string{"tvg-chno", "channel-number", "tvg-num"} {
		if v := attrs[name]; v != "" {
			e.Number = clip(v)
			break
		}
	}
	return e
}

func (m AdvisoryMetadata) empty() bool {
	return len(m.Countries) == 0 && len(m.Languages) == 0 && m.CatchupMode == "" &&
		m.CatchupDays == 0 && m.Protection == ""
}

func normalizeAdvisoryList(raw string, normalize func(string) (string, bool)) []string {
	if raw == "" || len(raw) > maxAdvisoryAttributeBytes || !utf8.ValidString(raw) {
		return nil
	}
	seen := make(map[string]struct{}, maxAdvisoryValues)
	values := make([]string, 0, maxAdvisoryValues)
	for token := range strings.FieldsFuncSeq(raw, func(r rune) bool { return r == ',' || r == ';' }) {
		if len(values) == maxAdvisoryValues {
			break
		}
		value, ok := normalize(strings.TrimSpace(token))
		if !ok {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		values = append(values, value)
	}
	if len(values) == 0 {
		return nil
	}
	return values
}

// ISO 3166-1 alpha-2 assigned codes. Keeping the closed set local prevents
// reserved or user-assigned region tags from being mistaken for countries.
const isoAlpha2Countries = " AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW "

func normalizeCountry(value string) (string, bool) {
	if len(value) != 2 || !asciiLetter(value[0]) || !asciiLetter(value[1]) {
		return "", false
	}
	value = strings.ToUpper(value)
	return value, strings.Contains(isoAlpha2Countries, " "+value+" ")
}

func normalizeLanguage(value string) (string, bool) {
	if value == "" || len(value) > maxAdvisoryValueBytes ||
		strings.HasPrefix(strings.ToLower(value), "x-") {
		return "", false
	}
	for i := range len(value) {
		if c := value[i]; !asciiLetter(c) && (c < '0' || c > '9') && c != '-' {
			return "", false
		}
	}
	tag, err := language.Parse(value)
	if err != nil || tag == language.Und {
		return "", false
	}
	canonical := tag.String()
	return canonical, len(canonical) <= maxAdvisoryValueBytes
}

func asciiLetter(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

func normalizeCatchupMode(value string) CatchupMode {
	if len(value) > maxAdvisoryValueBytes {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case string(CatchupDefault):
		return CatchupDefault
	case string(CatchupAppend):
		return CatchupAppend
	case string(CatchupShift):
		return CatchupShift
	case string(CatchupFlussonic):
		return CatchupFlussonic
	case string(CatchupXtream):
		return CatchupXtream
	default:
		return ""
	}
}

func normalizeCatchupDays(value string) uint8 {
	if value == "" || len(value) > 2 {
		return 0
	}
	days, err := strconv.Atoi(value)
	if err != nil || days < 1 || days > maxCatchupDays {
		return 0
	}
	return uint8(days)
}

func normalizeProtection(value string) ProtectionSystem {
	if len(value) > maxAdvisoryValueBytes {
		return ProtectionUnsupported
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return ""
	case "com.widevine.alpha", "widevine":
		return ProtectionWidevine
	case "com.microsoft.playready", "playready":
		return ProtectionPlayReady
	case "com.apple.fps", "fairplay", "fairplay1.0":
		return ProtectionFairPlay
	case "org.w3.clearkey", "clearkey":
		return ProtectionClearKey
	default:
		return ProtectionUnsupported
	}
}

func mergeProtection(current, next ProtectionSystem) ProtectionSystem {
	if next == "" || current == next {
		return current
	}
	if current == "" {
		return next
	}
	return ProtectionUnsupported
}

// splitTitle splits at the first comma outside a quoted value. A double quote
// opens a quoted value anywhere; a single quote only right after '=', as in
// parseAttrs, so an apostrophe in an unquoted value or the title is not one.
func splitTitle(s string) (head, title string) {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || (c == '\'' && i > 0 && s[i-1] == '='):
			quote = c
		case c == ',':
			return s[:i], s[i+1:]
		}
	}
	return s, ""
}

// parseAttrs reads key="value", key='value' and key=value pairs. Keys are
// lower-cased; the first occurrence of a key wins. Bare words such as the
// leading duration are ignored.
func parseAttrs(s string) map[string]string {
	attrs := map[string]string{}
	for i := 0; i < len(s); {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		start := i
		for i < len(s) && s[i] != '=' && s[i] != ' ' && s[i] != '\t' {
			i++
		}
		key := strings.ToLower(s[start:i])
		if i >= len(s) || s[i] != '=' {
			continue
		}
		i++ // '='
		var value string
		if i < len(s) && (s[i] == '"' || s[i] == '\'') {
			quote := s[i]
			i++
			end := strings.IndexByte(s[i:], quote)
			if end < 0 {
				value, i = s[i:], len(s)
			} else {
				value, i = s[i:i+end], i+end+1
			}
		} else {
			vstart := i
			for i < len(s) && s[i] != ' ' && s[i] != '\t' {
				i++
			}
			value = s[vstart:i]
		}
		if _, seen := attrs[key]; !seen && key != "" {
			attrs[key] = strings.TrimSpace(value)
		}
	}
	return attrs
}

func appendGuideURLs(urls []string, attrs map[string]string) []string {
	for _, name := range []string{"url-tvg", "x-tvg-url"} {
		for _, u := range strings.Split(attrs[name], ",") {
			if u = strings.TrimSpace(u); u != "" && len(u) <= 8192 && len(urls) < 8 {
				urls = append(urls, u)
			}
		}
	}
	return urls
}

// fallbackTitle names an entry with no title: its tvg-name, else the last
// element of the stream address's path. It never uses the host, user
// information or query, which can carry credentials; an address with no
// path element leaves the title empty.
func fallbackTitle(e Entry, rawURL string) string {
	if e.GuideName != "" {
		return e.GuideName
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	base := path.Base(u.Path)
	if base == "." || base == "/" {
		return ""
	}
	return clip(base)
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// clip bounds a value to maxFieldBytes without splitting a rune and drops
// invalid UTF-8.
func clip(s string) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= maxFieldBytes {
		return s
	}
	cut := maxFieldBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
