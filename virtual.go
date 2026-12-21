package livetv

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	sdk "github.com/beamfall/plugin-sdk"
)

// VirtualBundle identifies the library-backed provider. It deliberately does
// not advertise live-source: a queue position is not a network origin.
func VirtualBundle() sdk.Bundle {
	return sdk.Bundle{
		ID:         "virtual-channels",
		Version:    bundleVersion,
		SDKFloor:   sdkFloor,
		SDKCeiling: sdkCeiling,
		Layouts: []sdk.LayoutSpec{{ID: "home", Role: "browse", Sections: []sdk.SectionSpec{{
			ID:          "channels",
			Kind:        "shelf",
			Title:       sdk.LocaleString{"en": "Library Channels", "fr": "Chaînes de la bibliothèque"},
			ArtworkSlot: "poster",
			Source:      sdk.SourceSpec{Kind: "all-items"},
		}}}},
		DisplayName:  sdk.LocaleString{"en": "Virtual Channels", "fr": "Chaînes virtuelles"},
		MediaLabel:   sdk.LocaleString{"en": "Channel", "fr": "Chaîne"},
		MediaClasses: []string{"video", "audio"},
	}
}

// VirtualItem references a playable library item. Duration must be known.
type VirtualItem struct {
	MediaID, Title string
	Duration       time.Duration
}

// VirtualWindow is one cycle in Core's chronological or seeded shuffle order.
// Epoch anchors the first item and must remain stable across requests.
type VirtualWindow struct {
	Epoch  time.Time
	Items  []VirtualItem
	Repeat bool
}

// VirtualProvider is a host callback resolving (profileID, channelID). Core
// must check channel visibility and filter items before returning the window.
// Never share the resolved window or resulting guide across profiles.
type VirtualProvider func(ctx context.Context, profileID, channelID string) (VirtualWindow, error)

// VirtualTune describes one bounded queue and its matching guide. The host
// starts Queue[0] at Offset and retains the channel context during playback.
// On exhaustion of a repeating queue, resolve again under current policy.
type VirtualTune struct {
	Queue  []string
	Repeat bool
	Offset time.Duration
	Guide  []sdk.ScheduleSlot
}

// ErrVirtualOffAir means the channel has no programme at the requested time.
var ErrVirtualOffAir = errors.New("virtual channel off air")

var errVirtualInvalid = errors.New("invalid virtual channel or window")

// Tune computes a read-only playback plan. Browsing the guide does not replace
// a queue. Resolve again at playback time before installing the queue.
func (p VirtualProvider) Tune(ctx context.Context, profileID, channelID string, at time.Time) (VirtualTune, error) {
	if p == nil || strings.TrimSpace(profileID) == "" || strings.TrimSpace(channelID) == "" || at.IsZero() {
		return VirtualTune{}, errVirtualInvalid
	}
	w, err := p(ctx, profileID, channelID)
	if err != nil {
		return VirtualTune{}, err
	}
	if len(w.Items) == 0 || at.Before(w.Epoch) {
		return VirtualTune{}, ErrVirtualOffAir
	}
	if w.Epoch.IsZero() || len(w.Items) > 200 {
		return VirtualTune{}, errVirtualInvalid
	}
	var cycle time.Duration
	for _, item := range w.Items {
		if strings.TrimSpace(item.MediaID) == "" || item.Duration <= 0 || item.Duration > math.MaxInt64-cycle {
			return VirtualTune{}, errVirtualInvalid
		}
		cycle += item.Duration
	}
	at = at.UTC()
	elapsed := at.Sub(w.Epoch)
	// Sub saturates outside the duration range. Never silently tune a different cycle.
	if !w.Epoch.Add(elapsed).Equal(at) {
		return VirtualTune{}, errVirtualInvalid
	}
	if !w.Repeat && elapsed >= cycle {
		return VirtualTune{}, ErrVirtualOffAir
	}
	offset := elapsed % cycle
	first := 0
	for offset >= w.Items[first].Duration {
		offset -= w.Items[first].Duration
		first++
	}
	result := VirtualTune{Offset: offset, Repeat: w.Repeat}
	start := at.Add(-offset)
	count := len(w.Items) - first
	if w.Repeat {
		count = len(w.Items)
	}
	for i := 0; i < count; i++ {
		item := w.Items[(first+i)%len(w.Items)]
		end := start.Add(item.Duration)
		result.Queue = append(result.Queue, item.MediaID)
		result.Guide = append(result.Guide, sdk.ScheduleSlot{SourceKey: channelID, Title: item.Title, Start: start, End: end})
		start = end
	}
	// Show the next airing even when there is only one playable item.
	if w.Repeat && count == 1 {
		next := result.Guide[0]
		next.Start = start
		next.End = start.Add(cycle)
		result.Guide = append(result.Guide, next)
	}
	return result, nil
}

// VirtualSourceMode decides whether to offer a source in the editor or
// also create a preset. Empty means the source cannot supply this provider.
func VirtualSourceMode(mediaClasses, capabilities []string) string {
	if slices.Contains(capabilities, sdk.FeatureLiveSource) {
		return ""
	}
	video := slices.Contains(mediaClasses, "video")
	if video && !slices.Contains(mediaClasses, "audio") && !slices.Contains(capabilities, sdk.FeatureParty) {
		return "preset"
	}
	if video || slices.Contains(mediaClasses, "audio") {
		return "manual"
	}
	return ""
}
