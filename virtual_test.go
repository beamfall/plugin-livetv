package livetv_test

import (
	"context"
	"errors"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	tv "github.com/beamfall/plugin-livetv"
	"github.com/beamfall/plugin-sdk/sdktest"
)

func TestVirtualBundle(t *testing.T) {
	b := tv.VirtualBundle()
	sdktest.RunBundleConformance(t, b)
	if b.ID != "virtual-channels" || len(b.FeatureEligibility) != 0 || b.StoreSensitivity != "" {
		t.Fatal("unexpected virtual provider declaration")
	}
}

func TestVirtualTimeline(t *testing.T) {
	base := time.Date(2026, 1, 1, 20, 0, 0, 0, time.UTC)
	items := []tv.VirtualItem{
		{MediaID: "a", Title: "A", Duration: 20 * time.Minute},
		{MediaID: "b", Title: "B", Duration: 40 * time.Minute},
	}
	for _, tc := range []struct {
		minute int
		repeat bool
		ids    []string
		offset int
	}{
		{-1, true, nil, 0},
		{0, false, []string{"a", "b"}, 0},
		{20, false, []string{"b"}, 0},
		{59, false, []string{"b"}, 39},
		{60, false, nil, 0},
		{60, true, []string{"a", "b"}, 0},
		{147, true, []string{"b", "a"}, 7},
	} {
		p := tv.VirtualProvider(func(context.Context, string, string) (tv.VirtualWindow, error) {
			return tv.VirtualWindow{Epoch: base, Items: items, Repeat: tc.repeat}, nil
		})
		at := base.Add(time.Duration(tc.minute) * time.Minute)
		got, err := p.Tune(t.Context(), "p", "ch", at)
		if tc.ids == nil {
			if !errors.Is(err, tv.ErrVirtualOffAir) {
				t.Fatalf("%+v: %v", tc, err)
			}
			continue
		}
		if err != nil || !slices.Equal(got.Queue, tc.ids) || got.Repeat != tc.repeat || got.Offset != time.Duration(tc.offset)*time.Minute || len(got.Guide) != len(tc.ids) {
			t.Fatalf("%+v: %+v %v", tc, got, err)
		}
		start := at.Add(-got.Offset)
		for i, id := range tc.ids {
			item := items[0]
			if id == "b" {
				item = items[1]
			}
			slot := got.Guide[i]
			if slot.SourceKey != "ch" || slot.Title != item.Title || !slot.Start.Equal(start) || !slot.End.Equal(start.Add(item.Duration)) {
				t.Fatalf("%+v: %+v", tc, slot)
			}
			start = slot.End
		}
	}
}

func TestVirtualProfiles(t *testing.T) {
	base := time.Unix(100, 0)
	p := tv.VirtualProvider(func(ctx context.Context, profile, channel string) (tv.VirtualWindow, error) {
		if channel != "ch" {
			t.Fatal(channel)
		}
		w := tv.VirtualWindow{Epoch: base, Repeat: true, Items: []tv.VirtualItem{{MediaID: "public", Title: "Public", Duration: time.Minute}}}
		if profile == "adult" {
			w.Items = append(w.Items, tv.VirtualItem{MediaID: "private", Title: "Private", Duration: time.Minute})
		}
		return w, ctx.Err()
	})
	at := base.Add(90 * time.Second)
	for _, profile := range []string{"adult", "child"} {
		got, err := p.Tune(t.Context(), profile, "ch", at)
		if err != nil {
			t.Fatal(err)
		}
		if profile == "adult" && got.Queue[0] != "private" || profile == "child" && (!slices.Equal(got.Queue, []string{"public"}) || len(got.Guide) != 2 || got.Guide[0].Title != "Public" || got.Guide[1].Title != "Public" || !got.Guide[1].Start.Equal(base.Add(2*time.Minute)) || !got.Guide[1].End.Equal(base.Add(3*time.Minute))) {
			t.Fatal(got)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, err := p.Tune(ctx, "adult", "ch", at)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, tv.VirtualTune{}) {
		t.Fatal(got, err)
	}
}

func TestVirtualInvalid(t *testing.T) {
	base := time.Unix(1, 0)
	valid := tv.VirtualItem{MediaID: "a", Duration: time.Second}
	for _, w := range []tv.VirtualWindow{
		{},
		{Items: []tv.VirtualItem{valid}},
		{Epoch: base, Items: make([]tv.VirtualItem, 201)},
		{Epoch: base, Items: []tv.VirtualItem{{MediaID: "a"}}},
		{Epoch: base, Items: []tv.VirtualItem{{Duration: time.Minute}}},
		{Epoch: base, Items: []tv.VirtualItem{valid, {MediaID: "b", Duration: math.MaxInt64}}},
		{Epoch: base.AddDate(-300, 0, 0), Items: []tv.VirtualItem{valid}, Repeat: true},
	} {
		p := tv.VirtualProvider(func(context.Context, string, string) (tv.VirtualWindow, error) { return w, nil })
		if _, err := p.Tune(t.Context(), "p", "ch", base); err == nil {
			t.Fatal(w)
		}
	}
	var p tv.VirtualProvider
	if _, err := p.Tune(t.Context(), "", "", base); err == nil {
		t.Fatal("accepted nil provider")
	}
}

func TestVirtualSourceMode(t *testing.T) {
	for _, tc := range []struct {
		classes, caps []string
		want          string
	}{
		{nil, nil, ""},
		{[]string{"image"}, nil, ""},
		{[]string{"video"}, nil, "preset"},
		{[]string{"video"}, []string{"live-source"}, ""},
		{[]string{"audio"}, []string{"live-source"}, ""},
		{[]string{"audio"}, nil, "manual"},
		{[]string{"video", "audio"}, []string{"party"}, "manual"},
		{[]string{"video"}, []string{"party"}, "manual"},
		{[]string{"video", "image"}, nil, "preset"},
	} {
		if got := tv.VirtualSourceMode(tc.classes, tc.caps); got != tc.want {
			t.Errorf("%+v: got %q", tc, got)
		}
	}
}
