package xmltv

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func FuzzParse(f *testing.F) {
	if data, err := os.ReadFile("testdata/guide.xml"); err == nil {
		f.Add(data)
	}
	for _, seed := range []string{
		"",
		"<tv/>",
		`<tv><channel id="a"><display-name>A</display-name><icon src="i"/></channel>` +
			`<programme start="20261130170000 +0100" stop="bad" channel="a"><title>T</title><rating system="S"><value>V</value></rating></programme></tv>`,
		`<?xml version="1.0" encoding="ISO-8859-1"?><tv><channel id="caf` + "\xe9" + `"/></tv>`,
		`<?xml version="1.0" encoding="UTF-16"?><tv/>`,
		`<tv><programme start="2026" channel=" "><title>x</programme>`,
		`<tv><channel id="a"><display-name>` + strings.Repeat("é", 4000) + `</display-name></channel></tv>`,
		`<!DOCTYPE tv [<!ENTITY a "aaaa"><!ENTITY b "&a;&a;&a;">]><tv><channel id="&b;"/></tv>`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		check := func(vals ...string) {
			for _, v := range vals {
				if len(v) > maxFieldBytes || !utf8.ValidString(v) {
					t.Fatalf("value %q is oversized or not UTF-8", v)
				}
			}
		}
		h := Handler{
			Channel: func(c Channel) error {
				if c.ID == "" || len(c.DisplayNames) > maxListItems {
					t.Fatalf("bad channel %+v", c)
				}
				check(append([]string{c.ID, c.Icon}, c.DisplayNames...)...)
				return nil
			},
			Programme: func(p Programme) error {
				if strings.TrimSpace(p.Channel) == "" || len(p.Categories) > maxListItems || len(p.Ratings) > maxListItems {
					t.Fatalf("bad programme %+v", p)
				}
				check(append([]string{p.Channel, p.Title, p.SubTitle, p.Desc, p.Icon}, p.Categories...)...)
				return nil
			},
		}
		_ = Parse(bytes.NewReader(data), h)
		// A nil handler skips elements but must read the same document.
		_ = Parse(bytes.NewReader(data), Handler{})
	})
}

func FuzzParseTime(f *testing.F) {
	for _, s := range []string{"20261130180000 +0100", "202611301800", "", "2026113018000099", "20261130180000 -2500", "\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if got, ok := ParseTime(s); ok && got.Location() != time.UTC {
			t.Fatalf("ParseTime(%q) = %v, not in UTC", s, got)
		}
	})
}
