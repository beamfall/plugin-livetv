package livetv

import (
	"context"
	"net/url"
	"strings"
	"unicode"

	sdk "github.com/beamfall/plugin-sdk"
)

const liveLibraryTypeID = "live"

// SetupValidator validates owner setup input for the "live" library type
// offline. It makes no network or DNS calls; reachability is checked at first
// refresh under host fetch policy.
type SetupValidator struct{}

var _ sdk.LibrarySetupValidator = SetupValidator{}

// ValidateLibrarySetup checks the "live" setup fields declared by Bundle
// without touching the network or echoing any submitted value.
func (SetupValidator) ValidateLibrarySetup(ctx context.Context, typeID string, input sdk.LibrarySetupInput) []sdk.LibrarySetupRefusal {
	if typeID != liveLibraryTypeID {
		return []sdk.LibrarySetupRefusal{{
			Field: sdk.SetupFieldUnknown,
			Index: -1,
			Code:  sdk.SetupRefusalOption,
		}}
	}

	var refusals []sdk.LibrarySetupRefusal
	refuse := func(field string, index int, code string) {
		refusals = append(refusals, sdk.LibrarySetupRefusal{Field: field, Index: index, Code: code})
	}

	if playlist, ok := input.Value("playlist"); !ok || strings.TrimSpace(playlist.Value) == "" {
		refuse("playlist", -1, sdk.SetupRefusalRequired)
	} else if !validSetupURL(playlist.Value) {
		refuse("playlist", -1, sdk.SetupRefusalInvalidURL)
	}

	if guide, ok := input.Value("guide"); ok && strings.TrimSpace(guide.Value) != "" {
		if !validSetupURL(guide.Value) {
			refuse("guide", -1, sdk.SetupRefusalInvalidURL)
		}
	}

	if headers, ok := input.Value("headers"); ok {
		for i, h := range headers.Headers {
			if !isHeaderToken(h.Name) || containsControl(h.Value) {
				refuse("headers", i, sdk.SetupRefusalShape)
			}
		}
	}

	if groups, ok := input.Value("groups"); ok {
		seen := make(map[string]struct{}, len(groups.Values))
		for i, item := range groups.Values {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" || containsControl(item) {
				refuse("groups", i, sdk.SetupRefusalShape)
				continue
			}
			key := strings.ToLower(trimmed)
			if _, dup := seen[key]; dup {
				refuse("groups", i, sdk.SetupRefusalDuplicate)
				continue
			}
			seen[key] = struct{}{}
		}
	}

	return refusals
}

func validSetupURL(raw string) bool {
	if strings.ContainsAny(raw, " \t\r\n\x00") {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

// isHeaderToken reports whether s is a non-empty RFC 9110 field-name token.
// Token bytes are visible ASCII, so valid names cannot contain CR, LF or
// other control characters.
func isHeaderToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') ||
			strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0 {
			continue
		}
		return false
	}
	return true
}

func containsControl(s string) bool {
	return strings.ContainsFunc(s, unicode.IsControl)
}
