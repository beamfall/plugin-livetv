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
	"strings"
	"unicode/utf8"
)

// MaxEntries caps the entries Parse returns. Playlists that also list
// on-demand titles can hold hundreds of thousands of lines; a live lineup
// never needs that many.
const MaxEntries = 100_000

// maxFieldBytes caps any one text value kept from an entry.
const maxFieldBytes = 2048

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
	// Shift is the tvg-shift attribute (time-shift offset).
	Shift string
	// Catchup is the catchup attribute (catchup mode).
	Catchup string
	// CatchupDays is the catchup-days attribute.
	CatchupDays string
	// CatchupSource is the catchup-source attribute, redacted to "[redacted]"
	// when it contains a URL or credentials.
	CatchupSource string
	// URL is the stream address line.
	URL string
	// UserAgent and Referrer come from #EXTVLCOPT http-user-agent and
	// http-referrer lines before the stream address.
	UserAgent string
	Referrer  string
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
			// #EXTGRP and #EXTVLCOPT lines may sit before or after the
			// #EXTINF line; both belong to the next stream address.
			info := parseExtinf(text[len("#EXTINF:"):])
			info.UserAgent, info.Referrer = pending.UserAgent, pending.Referrer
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
		Title:         clip(strings.TrimSpace(title)),
		GuideID:       clip(attrs["tvg-id"]),
		GuideName:     clip(attrs["tvg-name"]),
		Group:         clip(attrs["group-title"]),
		Logo:          clip(attrs["tvg-logo"]),
		Shift:         clip(attrs["tvg-shift"]),
		Catchup:       clip(attrs["catchup"]),
		CatchupDays:   clip(attrs["catchup-days"]),
		CatchupSource: redactCatchupSource(attrs["catchup-source"]),
	}
	for _, name := range []string{"tvg-chno", "channel-number", "tvg-num"} {
		if v := attrs[name]; v != "" {
			e.Number = clip(v)
			break
		}
	}
	return e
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

const redacted = "[redacted]"

// redactCatchupSource returns raw bounded by clip, or "[redacted]" when raw
// contains a URL (scheme, host, or protocol-relative prefix), credentials, or
// sensitive query parameters.
func redactCatchupSource(raw string) string {
	s := clip(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") || strings.HasPrefix(s, "//") || strings.Contains(s, "@") {
		return redacted
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return redacted
	}
	if hasSensitiveQuery(u.RawQuery) || hasSensitiveQuery(u.Fragment) {
		return redacted
	}
	if u.RawQuery == "" && strings.Contains(u.Path, "=") && hasSensitiveQuery(u.Path) {
		return redacted
	}
	return s
}

func hasSensitiveQuery(q string) bool {
	if q == "" {
		return false
	}
	for _, part := range strings.FieldsFunc(q, func(r rune) bool { return r == '&' || r == ';' }) {
		key, _, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		if unescaped, err := url.QueryUnescape(key); err == nil {
			key = unescaped
		}
		if isSensitiveQueryKey(key) {
			return true
		}
	}
	return false
}

func isSensitiveQueryKey(key string) bool {
	norm := strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(strings.TrimSpace(key)))
	switch norm {
	case "token", "accesstoken", "refreshtoken", "idtoken", "authtoken", "sessiontoken",
		"password", "pass", "passwd", "pwd",
		"secret", "clientsecret", "apisecret",
		"key", "apikey", "accesskey", "secretkey", "privatekey", "authkey",
		"auth", "authorization", "bearer",
		"credential", "credentials",
		"session", "sessionid", "sid",
		"sig", "signature",
		"username", "user", "login",
		"jwt":
		return true
	}
	return strings.HasSuffix(norm, "token") ||
		strings.HasSuffix(norm, "secret") ||
		strings.HasSuffix(norm, "password") ||
		strings.HasSuffix(norm, "passwd") ||
		strings.HasSuffix(norm, "apikey") ||
		strings.HasSuffix(norm, "auth")
}
