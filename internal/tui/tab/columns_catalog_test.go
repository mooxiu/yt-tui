package tab

import (
	"context"
	"slices"
	"testing"

	"github.com/EugeneShtoka/yt-tui/internal/config"
	"github.com/EugeneShtoka/yt-tui/internal/domain/feed"
	"github.com/EugeneShtoka/yt-tui/internal/tui/videotable"
)

// Every buildable panel type offers a non-empty, well-formed column set, and
// each set matches what its constructor actually renders (same builder source).
func TestPanelColumnKeysCoversEveryPanelType(t *testing.T) {
	for _, p := range append([]config.Panel{{Type: "tags"}}, config.DefaultPanels...) {
		keys := PanelColumnKeys(p.Type)
		if len(keys) == 0 {
			t.Errorf("panel type %q offers no columns", p.Type)
		}
		// The number index column is a structural default-on column present on
		// every panel's primary list.
		if keys[0] != videotable.KeyNum {
			t.Errorf("panel type %q: first column = %q, want %q", p.Type, keys[0], videotable.KeyNum)
		}
	}
}

func TestPanelColumnKeysUnknownTypeIsNil(t *testing.T) {
	if got := PanelColumnKeys("nosuch"); got != nil {
		t.Errorf("unknown type should offer nil columns, got %v", got)
	}
}

// The feed offers exactly its rendered set (guards catalog/constructor drift).
func TestPanelColumnKeysFeedMatchesBuilder(t *testing.T) {
	got := PanelColumnKeys("feed")
	want := videotable.ColumnKeys(feedColumns())
	if len(got) != len(want) {
		t.Fatalf("feed catalog = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("feed catalog[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

// Columns hidden by default stay out of sight but can still be sorted by, and show
// up when the config asks for them.
func TestPanelColumnsDefaultsAndOverride(t *testing.T) {
	ctx := context.Background()
	f := NewFeed(ctx, &fakeBackend{}, testKeys(), false, FeedOpts{})
	if got, want := videotable.ColumnKeys(f.cols), []string{"num", "ind", "title", "ch", "dur", "date"}; !slices.Equal(got, want) {
		t.Errorf("feed columns = %v, want %v", got, want)
	}
	if !f.sort.enabled[feed.SortViews] {
		t.Error("feed can't be sorted by views while the column is hidden by default")
	}
	c := NewChannels(ctx, &fakeBackend{}, testKeys(), false, ChannelsOpts{})
	if got, want := videotable.ColumnKeys(c.chCols), []string{"num", "ind", "chname", "title", "dur", "date"}; !slices.Equal(got, want) {
		t.Errorf("channel columns = %v, want %v", got, want)
	}
	if !c.sort.enabled[feed.SortSubscribers] || !c.sort.enabled[feed.SortTags] {
		t.Error("channels can't be sorted by subscribers or tags while hidden by default")
	}

	f = NewFeed(ctx, &fakeBackend{}, testKeys(), false, FeedOpts{}, "title", "count")
	if got, want := videotable.ColumnKeys(f.cols), []string{"title", "count"}; !slices.Equal(got, want) {
		t.Errorf("configured feed columns = %v, want %v", got, want)
	}
	if !f.sort.enabled[feed.SortViews] || f.sort.enabled[feed.SortDate] {
		t.Error("configured columns should decide which sorts work")
	}
}
