package m3u

import (
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

// FuzzParse feeds Parse arbitrary playlists. It never fails on a malformed
// entry, so the contract is: no panic, every kept value valid UTF-8 and
// within its cap, and no entry without a stream address.
func FuzzParse(f *testing.F) {
	for _, fixture := range []string{"testdata/playlist.m3u", "testdata/advisory-hostile.m3u"} {
		if data, err := os.ReadFile(fixture); err == nil {
			f.Add(data)
		}
	}
	for _, seed := range []string{
		"",
		"#EXTM3U\n",
		"\xef\xbb\xbf#EXTM3U url-tvg=\"a,b\"\r\n#EXTINF:-1 tvg-id=\"x\",T\r\nhttp://h/p\r\n",
		"#EXTINF:-1 tvg-name='A,B' group-title=\"G, H\",Title, more\nhttp://h/a/b/c.m3u8\n",
		"#EXTINF:-1 a=\"unterminated,T\nhttp://h/\n",
		"#EXTGRP:G\n#EXTVLCOPT:http-user-agent=UA\n#EXTVLCOPT:http-referer=R\nhttp://u:p@h/x?q=1\n",
		"=\n= = =\n#EXTINF:= =,=\n=\n",
		"#EXTINF:\xff\xfe,\xc3\n\xff\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		p := Parse(data)
		if len(p.Entries) > MaxEntries {
			t.Fatalf("%d entries exceed MaxEntries", len(p.Entries))
		}
		if len(p.GuideURLs) > 8 {
			t.Fatalf("%d guide URLs", len(p.GuideURLs))
		}
		for _, e := range p.Entries {
			if e.URL == "" || len(e.URL) > 8192 || !utf8.ValidString(e.URL) || strings.TrimSpace(e.URL) != e.URL {
				t.Fatalf("bad stream address %q", e.URL)
			}
			for _, v := range []string{e.Title, e.GuideID, e.GuideName, e.Number, e.Group, e.Logo, e.UserAgent, e.Referrer} {
				if len(v) > maxFieldBytes || !utf8.ValidString(v) {
					t.Fatalf("bad field value %q in %+v", v, e)
				}
			}
			if e.Advisory == nil {
				continue
			}
			if len(e.Advisory.Countries) > maxAdvisoryValues ||
				len(e.Advisory.Languages) > maxAdvisoryValues ||
				e.Advisory.CatchupDays > maxCatchupDays {
				t.Fatalf("advisory metadata exceeds its bound")
			}
			for _, country := range e.Advisory.Countries {
				if normalized, ok := normalizeCountry(country); !ok || normalized != country {
					t.Fatalf("non-canonical country %q", country)
				}
			}
			for _, language := range e.Advisory.Languages {
				if normalized, ok := normalizeLanguage(language); !ok || normalized != language {
					t.Fatalf("non-canonical language %q", language)
				}
			}
			switch e.Advisory.CatchupMode {
			case "", CatchupDefault, CatchupAppend, CatchupShift, CatchupFlussonic, CatchupXtream:
			default:
				t.Fatalf("open catch-up mode %q", e.Advisory.CatchupMode)
			}
			switch e.Advisory.Protection {
			case "", ProtectionWidevine, ProtectionPlayReady, ProtectionFairPlay,
				ProtectionClearKey, ProtectionUnsupported:
			default:
				t.Fatalf("open protection system %q", e.Advisory.Protection)
			}
		}
	})
}
