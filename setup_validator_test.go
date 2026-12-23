package livetv_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	livetv "github.com/beamfall/plugin-livetv"
	sdk "github.com/beamfall/plugin-sdk"
)

func TestSetupValidator(t *testing.T) {
	validPlaylist := sdk.LibrarySetupValue{
		Name:  "playlist",
		Value: "https://lists.example.test/channels.m3u",
	}

	tests := []struct {
		name   string
		typeID string
		input  sdk.LibrarySetupInput
		want   []sdk.LibrarySetupRefusal
	}{
		{
			name:   "valid minimal playlist only",
			typeID: "live",
			input:  sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{validPlaylist}},
			want:   nil,
		},
		{
			name:   "valid full setup with headers and groups",
			typeID: "live",
			input: sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{
				{Name: "playlist", Value: "http://lists.example.test:8080/live.m3u?k=v"},
				{Name: "guide", Value: "https://guide.example.test/epg.xml.gz"},
				{Name: "headers", Headers: []sdk.LibrarySetupHeader{
					{Name: "Authorization", Value: "Bearer tok-123"},
					{Name: "X-Custom_Token!#$%&'*+-.^`|~09", Value: "v=1; a=2"},
				}},
				{Name: "groups", Values: []string{"News", " Sports ", "Kids"}},
			}},
			want: nil,
		},
		{
			name:   "playlist rejects userinfo",
			typeID: "live",
			input: sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{
				{Name: "playlist", Value: "http://user:pass@lists.example.test:8080/live.m3u"},
			}},
			want: []sdk.LibrarySetupRefusal{
				{Field: "playlist", Index: -1, Code: sdk.SetupRefusalInvalidURL},
			},
		},
		{
			name:   "guide rejects userinfo",
			typeID: "live",
			input: sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{
				validPlaylist,
				{Name: "guide", Value: "https://user:pass@guide.example.test/epg.xml.gz"},
			}},
			want: []sdk.LibrarySetupRefusal{
				{Field: "guide", Index: -1, Code: sdk.SetupRefusalInvalidURL},
			},
		},
		{
			name:   "valid blank optional guide",
			typeID: "live",
			input: sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{
				validPlaylist,
				{Name: "guide", Value: "   "},
			}},
			want: nil,
		},
		{
			name:   "unknown type id",
			typeID: "vod",
			input:  sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{validPlaylist}},
			want: []sdk.LibrarySetupRefusal{
				{Field: sdk.SetupFieldUnknown, Index: -1, Code: sdk.SetupRefusalOption},
			},
		},
		{
			name:   "empty type id",
			typeID: "",
			input:  sdk.LibrarySetupInput{},
			want: []sdk.LibrarySetupRefusal{
				{Field: sdk.SetupFieldUnknown, Index: -1, Code: sdk.SetupRefusalOption},
			},
		},
		{
			name:   "missing playlist",
			typeID: "live",
			input:  sdk.LibrarySetupInput{},
			want: []sdk.LibrarySetupRefusal{
				{Field: "playlist", Index: -1, Code: sdk.SetupRefusalRequired},
			},
		},
		{
			name:   "blank playlist",
			typeID: "live",
			input: sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{
				{Name: "playlist", Value: " \t "},
			}},
			want: []sdk.LibrarySetupRefusal{
				{Field: "playlist", Index: -1, Code: sdk.SetupRefusalRequired},
			},
		},
		{
			name:   "playlist invalid scheme",
			typeID: "live",
			input: sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{
				{Name: "playlist", Value: "ftp://lists.example.test/channels.m3u"},
			}},
			want: []sdk.LibrarySetupRefusal{
				{Field: "playlist", Index: -1, Code: sdk.SetupRefusalInvalidURL},
			},
		},
		{
			name:   "playlist missing host",
			typeID: "live",
			input: sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{
				{Name: "playlist", Value: "https:///channels.m3u"},
			}},
			want: []sdk.LibrarySetupRefusal{
				{Field: "playlist", Index: -1, Code: sdk.SetupRefusalInvalidURL},
			},
		},
		{
			name:   "playlist malformed url",
			typeID: "live",
			input: sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{
				{Name: "playlist", Value: "://not-a-url"},
			}},
			want: []sdk.LibrarySetupRefusal{
				{Field: "playlist", Index: -1, Code: sdk.SetupRefusalInvalidURL},
			},
		},
		{
			name:   "playlist contains whitespace",
			typeID: "live",
			input: sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{
				{Name: "playlist", Value: "https://lists.example.test/a b.m3u"},
			}},
			want: []sdk.LibrarySetupRefusal{
				{Field: "playlist", Index: -1, Code: sdk.SetupRefusalInvalidURL},
			},
		},
		{
			name:   "guide invalid scheme",
			typeID: "live",
			input: sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{
				validPlaylist,
				{Name: "guide", Value: "file:///etc/hosts"},
			}},
			want: []sdk.LibrarySetupRefusal{
				{Field: "guide", Index: -1, Code: sdk.SetupRefusalInvalidURL},
			},
		},
		{
			name:   "guide missing host",
			typeID: "live",
			input: sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{
				validPlaylist,
				{Name: "guide", Value: "http://:8080/epg.xml"},
			}},
			want: []sdk.LibrarySetupRefusal{
				{Field: "guide", Index: -1, Code: sdk.SetupRefusalInvalidURL},
			},
		},
		{
			name:   "headers invalid names and control chars in values",
			typeID: "live",
			input: sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{
				validPlaylist,
				{Name: "headers", Headers: []sdk.LibrarySetupHeader{
					{Name: "X-Good", Value: "ok"},
					{Name: "", Value: "empty-name"},
					{Name: "Bad Name", Value: "space-in-name"},
					{Name: "Bad:Colon", Value: "colon-in-name"},
					{Name: "Bad\r\nName", Value: "crlf-in-name"},
					{Name: "X-CR", Value: "val\rue"},
					{Name: "X-LF", Value: "val\nue"},
					{Name: "X-Ctrl", Value: "val\x00ue"},
				}},
			}},
			want: []sdk.LibrarySetupRefusal{
				{Field: "headers", Index: 1, Code: sdk.SetupRefusalShape},
				{Field: "headers", Index: 2, Code: sdk.SetupRefusalShape},
				{Field: "headers", Index: 3, Code: sdk.SetupRefusalShape},
				{Field: "headers", Index: 4, Code: sdk.SetupRefusalShape},
				{Field: "headers", Index: 5, Code: sdk.SetupRefusalShape},
				{Field: "headers", Index: 6, Code: sdk.SetupRefusalShape},
				{Field: "headers", Index: 7, Code: sdk.SetupRefusalShape},
			},
		},
		{
			name:   "groups blank, control chars and duplicates",
			typeID: "live",
			input: sdk.LibrarySetupInput{Values: []sdk.LibrarySetupValue{
				validPlaylist,
				{Name: "groups", Values: []string{
					"News",
					"   ",
					"Sports\nLive",
					"Kids\x7f",
					"News",
					" news ",
				}},
			}},
			want: []sdk.LibrarySetupRefusal{
				{Field: "groups", Index: 1, Code: sdk.SetupRefusalShape},
				{Field: "groups", Index: 2, Code: sdk.SetupRefusalShape},
				{Field: "groups", Index: 3, Code: sdk.SetupRefusalShape},
				{Field: "groups", Index: 4, Code: sdk.SetupRefusalDuplicate},
				{Field: "groups", Index: 5, Code: sdk.SetupRefusalDuplicate},
			},
		},
	}

	var validator livetv.SetupValidator
	spec := livetv.Bundle().LibraryTypes[0].Setup
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := validator.ValidateLibrarySetup(context.Background(), tc.typeID, tc.input)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("ValidateLibrarySetup() = %+v, want nil", got)
				}
				return
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("ValidateLibrarySetup() = %+v, want %+v", got, tc.want)
			}
			if sanitized := sdk.SanitizeLibrarySetupRefusals(spec, got); !slices.Equal(sanitized, got) {
				t.Fatalf("SanitizeLibrarySetupRefusals changed refusals: got %+v, sanitized %+v", got, sanitized)
			}
		})
	}
}

func TestSetupValidatorRefusalsNeverEchoSecrets(t *testing.T) {
	const (
		urlSentinel    = "SECRET-TOKEN-123"
		headerSentinel = "SECRET-HEADER-456"
		groupSentinel  = "SECRET-GROUP-789"
	)

	var validator livetv.SetupValidator
	refusals := validator.ValidateLibrarySetup(context.Background(), "live", sdk.LibrarySetupInput{
		Values: []sdk.LibrarySetupValue{
			{Name: "playlist", Value: "ftp://provider.example.test/list.m3u?token=" + urlSentinel},
			{Name: "guide", Value: "file:///epg/" + urlSentinel + ".xml"},
			{Name: "headers", Headers: []sdk.LibrarySetupHeader{
				{Name: "Authorization", Value: "Bearer " + headerSentinel + "\r\nX-Injected: 1"},
			}},
			{Name: "groups", Values: []string{groupSentinel + "\n", groupSentinel, groupSentinel}},
		},
	})
	if len(refusals) != 5 {
		t.Fatalf("len(refusals) = %d (%+v), want 5", len(refusals), refusals)
	}

	formatted := fmt.Sprintf("%+v", refusals)
	for _, sentinel := range []string{urlSentinel, headerSentinel, groupSentinel} {
		if strings.Contains(formatted, sentinel) {
			t.Fatalf("refusals leaked sentinel %q: %s", sentinel, formatted)
		}
	}
}
