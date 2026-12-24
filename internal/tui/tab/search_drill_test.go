package tab

import (
	"context"
	"errors"
	"strconv"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/EugeneShtoka/yt-tui/internal/domain"
	tuipkg "github.com/EugeneShtoka/yt-tui/internal/tui"
)

func numbered(n int) []domain.Video {
	out := make([]domain.Video, n)
	for i := range out {
		out[i] = domain.Video{ID: "v" + strconv.Itoa(i)}
	}
	return out
}

// drillInto opens channel UC1 from a channels-only search result.
func drillInto(t *testing.T, fb *fakeBackend) (Search, tea.Cmd) {
	t.Helper()
	fb.search = func(context.Context, string) ([]domain.Channel, []domain.Video, error) {
		return []domain.Channel{{ID: "UC1", Name: "Chan One", URL: "http://x"}}, nil, nil
	}
	s := NewSearch(t.Context(), fb, testKeys(), false)
	s, _ = updateSearch(s, sized(80, 24))
	s, cmd := updateSearch(s, tuipkg.SearchActivateMsg{Query: "go"})
	s, _ = updateSearch(s, runCmd(cmd).(srchResultMsg))
	s, cmd = updateSearch(s, tea.KeyPressMsg{Code: tea.KeyEnter})
	if s.drill.ch == nil || s.drill.ch.ID != "UC1" || s.drill.load != srcLoading {
		t.Fatalf("after drill-in: ch = %#v, load = %v", s.drill.ch, s.drill.load)
	}
	return s, cmd
}

// step runs a drill command and feeds its result back, checking its stage.
func step(t *testing.T, s Search, cmd tea.Cmd, want drillStage) (Search, tea.Cmd) {
	t.Helper()
	msg, ok := runCmd(cmd).(srchChannelVideosMsg)
	if !ok || msg.stage != want {
		t.Fatalf("got %#v, want a srchChannelVideosMsg of stage %d", msg, want)
	}
	return updateSearch(s, msg)
}

// TestSearchDrillStages: an unknown channel shows its newest videos first, grows
// as the background crawl saves pages, and settles on the full list.
func TestSearchDrillStages(t *testing.T) {
	saved := 0
	fb := &fakeBackend{
		cachedChannelVideos: func(context.Context, string) ([]domain.Video, error) { return numbered(saved), nil },
		channelLatestN: func(_ context.Context, _, id string, n int) ([]domain.Video, error) {
			if id != "UC1" || n != drillLatestCount {
				t.Errorf("ChannelLatestN(%q, %d), want UC1, %d", id, n, drillLatestCount)
			}
			return numbered(n), nil
		},
		channelVideos: func(context.Context, string, string) ([]domain.Video, error) { return numbered(500), nil },
	}
	s, cmd := drillInto(t, fb)

	s, cmd = step(t, s, cmd, drillCached)
	if s.drill.load != srcLoading {
		t.Errorf("an empty cache must keep the loading state, got %v", s.drill.load)
	}
	s, full := step(t, s, cmd, drillLatest)
	if len(s.drill.videos) != drillLatestCount || s.drill.load != srcRefreshing {
		t.Fatalf("after latest: %d videos, load = %v", len(s.drill.videos), s.drill.load)
	}

	saved = 200
	s, poll := updateSearch(s, tuipkg.PollTickMsg{})
	s, _ = step(t, s, poll, drillPolled)
	if len(s.drill.videos) != 200 {
		t.Errorf("poll shows %d videos, want the 200 saved so far", len(s.drill.videos))
	}

	s, cmd = step(t, s, full, drillFull)
	if len(s.drill.videos) != 500 || s.drill.load != srcLoaded || cmd != nil {
		t.Errorf("after full: %d videos, load = %v, cmd = %v", len(s.drill.videos), s.drill.load, cmd != nil)
	}
	if _, cmd := updateSearch(s, tuipkg.PollTickMsg{}); cmd != nil {
		t.Error("nothing is loading any more, so a poll tick must not read the DB")
	}
}

// TestSearchDrillShowsCacheAtOnce: cached videos appear before any network call.
func TestSearchDrillShowsCacheAtOnce(t *testing.T) {
	fb := &fakeBackend{
		cachedChannelVideos: func(context.Context, string) ([]domain.Video, error) { return numbered(40), nil },
		channelLatestN: func(context.Context, string, string, int) ([]domain.Video, error) {
			return nil, errors.New("offline")
		},
	}
	s, cmd := drillInto(t, fb)
	s, cmd = step(t, s, cmd, drillCached)
	if len(s.drill.videos) != 40 || s.drill.load != srcRefreshing {
		t.Fatalf("cached: %d videos, load = %v", len(s.drill.videos), s.drill.load)
	}
	// A failed refresh is reported, and leaves the cached list in place.
	s, cmd = step(t, s, cmd, drillLatest)
	if len(s.drill.videos) != 40 || s.drill.load != srcLoaded {
		t.Errorf("after failed refresh: %d videos, load = %v", len(s.drill.videos), s.drill.load)
	}
	if sm, ok := runCmd(cmd).(tuipkg.StatusMsg); !ok || !sm.IsErr {
		t.Errorf("want an error status, got %#v", sm)
	}
}

// TestSearchDrillCrawlsUnlessComplete: the full crawl is skipped only for a channel
// recorded as fully crawled. A short latest result proves nothing — unplayable
// entries are dropped from it.
func TestSearchDrillCrawlsUnlessComplete(t *testing.T) {
	tests := map[string]struct {
		subs  []domain.Channel
		crawl bool
	}{
		"unknown channel":            {nil, true},
		"subscribed, partly crawled": {[]domain.Channel{{ID: "UC1", FetchedVideos: 200}}, true},
		"subscribed, fully crawled":  {[]domain.Channel{{ID: "UC1", FetchedVideos: domain.FetchOffsetComplete}}, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s, cmd := drillInto(t, &fakeBackend{
				channelLatestN: func(context.Context, string, string, int) ([]domain.Video, error) {
					return numbered(drillLatestCount - 1), nil
				},
				subscribedChannels: func(context.Context) ([]domain.Channel, error) { return tt.subs, nil },
			})
			s, cmd = step(t, s, cmd, drillCached)
			s, cmd = step(t, s, cmd, drillLatest)
			if crawl := cmd != nil; crawl != tt.crawl || s.drill.load.inFlight() != tt.crawl {
				t.Errorf("crawl = %v, load = %v, want crawl %v", crawl, s.drill.load, tt.crawl)
			}
		})
	}
}

// TestSearchDrillBackCancels: leaving a channel cancels its fetch, and a result
// that still arrives is dropped — even if the same channel was reopened.
func TestSearchDrillBackCancels(t *testing.T) {
	s, first := drillInto(t, &fakeBackend{
		cachedChannelVideos: func(context.Context, string) ([]domain.Video, error) { return numbered(5), nil },
	})
	ctx, late := s.drill.ctx, runCmd(first)
	s, _ = updateSearch(s, tea.KeyPressMsg{Text: "h"})
	if s.drill.ch != nil || s.drill.videos != nil || len(s.channels) != 1 {
		t.Fatalf("back should close the channel and keep the results: %#v", s.drill.ch)
	}
	if ctx.Err() == nil {
		t.Error("leaving the channel must cancel its fetches")
	}
	s, _ = updateSearch(s, tea.KeyPressMsg{Code: tea.KeyEnter})
	s, cmd := updateSearch(s, late)
	if cmd != nil || len(s.drill.videos) != 0 {
		t.Error("a result of the previous visit must be ignored")
	}
}

// TestSearchDrillKeepsCursorOnVideo: newer videos inserted above the cursor must
// not move it to a different video.
func TestSearchDrillKeepsCursorOnVideo(t *testing.T) {
	s, cmd := drillInto(t, &fakeBackend{
		cachedChannelVideos: func(context.Context, string) ([]domain.Video, error) { return numbered(5), nil },
		channelLatestN: func(context.Context, string, string, int) ([]domain.Video, error) {
			return append([]domain.Video{{ID: "newest"}}, numbered(5)...), nil
		},
	})
	s, cmd = step(t, s, cmd, drillCached)
	s.drill.nav.GotoRow(2)
	s, _ = step(t, s, cmd, drillLatest)
	if v, _ := s.drill.currentVideo(); v.ID != "v2" {
		t.Errorf("cursor is on %q, want v2", v.ID)
	}
}
