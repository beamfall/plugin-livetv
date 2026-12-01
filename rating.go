package livetv

import (
	"slices"
	"strings"

	"github.com/beamfall/plugin-livetv/xmltv"
)

// certificationScale orders the US TV Parental Guidelines and MPA film
// ratings that XMLTV guides carry, low to high, so one Profile ceiling covers
// both. Where the two systems roughly coincide the TV rating sits just below
// the film rating, except that TV-14 sits above PG-13 and TV-MA above R: a
// ceiling at the film rating then withholds the TV rating, never the reverse.
var certificationScale = []string{"TV-Y", "TV-Y7", "TV-G", "G", "TV-PG", "PG", "TV-14", "PG-13", "R", "TV-MA", "NC-17"}

// ratingAliases maps spellings guides use to scale values, after
// upper-casing and turning spaces and underscores into hyphens.
var ratingAliases = map[string]string{
	"TVY": "TV-Y", "TVY7": "TV-Y7", "TV-Y7-FV": "TV-Y7", "TVY7FV": "TV-Y7", "TVG": "TV-G",
	"TVPG": "TV-PG", "TV14": "TV-14", "TVMA": "TV-MA", "PG13": "PG-13", "NC17": "NC-17",
}

// slotRating returns the first rating on the scale, else the first non-empty raw
// rating value, else "". A raw value off the scale is kept on purpose: core
// withholds a slot whose rating a Profile ceiling does not list, so an
// unrecognized rating fails closed rather than reading as unrated.
func slotRating(ratings []xmltv.Rating) string {
	for _, r := range ratings {
		v := strings.ToUpper(strings.NewReplacer(" ", "-", "_", "-").Replace(strings.TrimSpace(r.Value)))
		if alias, ok := ratingAliases[v]; ok {
			v = alias
		}
		if slices.Contains(certificationScale, v) {
			return v
		}
	}
	for _, r := range ratings {
		if v := strings.TrimSpace(r.Value); v != "" {
			return v
		}
	}
	return ""
}
