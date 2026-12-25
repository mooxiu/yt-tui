package tab

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/EugeneShtoka/yt-tui/internal/domain"
	tuipkg "github.com/EugeneShtoka/yt-tui/internal/tui"
)

// refreshBackend records what a channel-list refresh asks the backend for.
type refreshBackend struct {
	fakeBackend
	stored []domain.Channel
	latest []string
	full   []string
}

func newRefreshBackend(stored ...domain.Channel) *refreshBackend {
	b := &refreshBackend{stored: stored}
	b.allChannels = func(context.Context) ([]domain.Channel, error) { return b.stored, nil }
	b.subscribedChannels = b.allChannels
	b.channelLatestN = func(_ context.Context, _, id string, _ int) ([]domain.Video, error) {
		b.latest = append(b.latest, id)
		return nil, nil
	}
	b.channelVideos = func(_ context.Context, _, id string) ([]domain.Video, error) {
		b.full = append(b.full, id)
		return nil, nil
	}
	return b
}

func ytChannel(id string, refreshedAt int64) domain.Channel {
	return domain.Channel{ID: id, Name: id, State: domain.SubYT, VideosRefreshedAt: refreshedAt}
}

func refreshTab(t *testing.T, b channelsBackend) Channels {
	t.Helper()
	c := NewChannels(t.Context(), b, testKeys(), false, ChannelsOpts{LatestCount: 3, RefreshMinutes: 60, View: "subscribed", StaleDays: 30})
	c, _ = settleChannels(c, c.chsLoadCmd())
	return c
}

// settleChannels runs cmd and everything it leads to, returning the statuses shown.
func settleChannels(c Channels, cmd tea.Cmd) (Channels, []tuipkg.StatusMsg) {
	if cmd == nil {
		return c, nil
	}
	var statuses []tuipkg.StatusMsg
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, child := range msg {
			var s []tuipkg.StatusMsg
			c, s = settleChannels(c, child)
			statuses = append(statuses, s...)
		}
	case tuipkg.StatusMsg:
		statuses = append(statuses, msg)
	default:
		m, next := c.Update(msg)
		return settleChannels(m.(Channels), next)
	}
	return c, statuses
}

func press(c Channels, k string) (Channels, tea.Cmd) {
	m, cmd := c.Update(tea.KeyPressMsg{Text: k})
	return m.(Channels), cmd
}

// r works with an empty list, picks up channels the sync found, and fetches the
// latest videos of every subscribed channel, least recently fetched first.
func TestChannelsListRefresh(t *testing.T) {
	b := newRefreshBackend()
	b.syncSubscriptions = func(context.Context) ([]domain.Channel, error) {
		b.stored = []domain.Channel{
			ytChannel("c", 30), ytChannel("a", 0), ytChannel("e", 50), ytChannel("b", 20), ytChannel("d", 40),
			{ID: "blocked", Blocked: true}, {ID: "tagged-only", State: domain.SubNone},
		}
		return b.stored, nil
	}
	c := refreshTab(t, b)

	c, cmd := press(c, "r")
	if !c.Loading() || !strings.Contains(c.View().Content, "syncing subscriptions") {
		t.Fatal("refresh should show that it is running")
	}
	c, statuses := settleChannels(c, cmd)

	// Settling is depth-first, so only the first fetch's place in line is fixed.
	first := b.latest[0]
	slices.Sort(b.latest)
	if want := []string{"a", "b", "c", "d", "e"}; first != "a" || !slices.Equal(b.latest, want) {
		t.Errorf("fetched %v, want %v", b.latest, want)
	}
	if len(b.full) != 0 {
		t.Errorf("r must not re-fetch whole catalogs, got %v", b.full)
	}
	if c.Loading() || len(c.sortedChs) != 5 {
		t.Errorf("after refresh: loading=%v, %d channels listed, want 5", c.Loading(), len(c.sortedChs))
	}
	if len(statuses) != 1 || statuses[0].IsErr || !strings.Contains(statuses[0].Text, "5") {
		t.Errorf("statuses = %+v, want one summary of 5 channels", statuses)
	}
	if c.channelStale("a") {
		t.Error("a refreshed channel must not auto-refresh again on drill-in")
	}
}

func TestChannelsListForceRefreshFetchesEverything(t *testing.T) {
	b := newRefreshBackend(ytChannel("a", 1), ytChannel("b", 2))
	c, cmd := press(refreshTab(t, b), "R")
	settleChannels(c, cmd)
	if !slices.Equal(b.full, []string{"a", "b"}) || len(b.latest) != 0 {
		t.Errorf("full=%v latest=%v, want every channel fetched in full", b.full, b.latest)
	}
}

// Neither a failed sync nor a failing channel stops the others.
func TestChannelsListRefreshReportsFailures(t *testing.T) {
	b := newRefreshBackend(ytChannel("a", 1), ytChannel("b", 2))
	b.syncSubscriptions = func(context.Context) ([]domain.Channel, error) { return nil, errors.New("no cookies") }
	b.channelLatestN = func(_ context.Context, _, id string, _ int) ([]domain.Video, error) {
		b.latest = append(b.latest, id)
		if id == "a" {
			return nil, errors.New("boom")
		}
		return nil, nil
	}
	c, cmd := press(refreshTab(t, b), "r")
	c, statuses := settleChannels(c, cmd)

	if len(b.latest) != 2 || c.Loading() {
		t.Errorf("fetched %v, loading=%v; want both channels tried", b.latest, c.Loading())
	}
	var text string
	for _, s := range statuses {
		text += s.Text + "\n"
	}
	for _, want := range []string{"no cookies", "1 failed", "boom"} {
		if !strings.Contains(text, want) {
			t.Errorf("statuses %q should mention %q", text, want)
		}
	}
}

// Esc cancels the run; what it still had in flight is ignored, and r starts over.
func TestChannelsListRefreshStop(t *testing.T) {
	b := newRefreshBackend(ytChannel("a", 1), ytChannel("b", 2))
	c, cmd := press(refreshTab(t, b), "r")
	if _, again := press(c, "r"); again != nil {
		t.Error("r during a refresh must not start a second one")
	}
	run := c.refresh.run
	c, _ = press(c, "esc")
	if c.Loading() || run.ctx.Err() == nil {
		t.Fatal("Esc should cancel the refresh")
	}
	c, _ = settleChannels(c, cmd)
	if len(b.latest) != 0 || c.Loading() {
		t.Errorf("stopped refresh went on: fetched %v, loading=%v", b.latest, c.Loading())
	}
	c, cmd = press(c, "r")
	settleChannels(c, cmd)
	if len(b.latest) != 2 {
		t.Errorf("refresh after a stop fetched %v, want both channels", b.latest)
	}
}

// At most chRefreshWorkers channels are fetched at once, and a channel
// unsubscribed or blocked while waiting is skipped.
func TestChannelsListRefreshQueue(t *testing.T) {
	var chans []domain.Channel
	for i, id := range []string{"a", "b", "c", "d", "e", "f"} {
		chans = append(chans, ytChannel(id, int64(i)))
	}
	c, cmd := press(refreshTab(t, newRefreshBackend(chans...)), "r")
	m, _ := c.Update(cmd())
	c = m.(Channels)
	if got := len(c.refresh.queue); got != len(chans)-chRefreshWorkers {
		t.Fatalf("%d channels waiting, want %d", got, len(chans)-chRefreshWorkers)
	}
	m, _ = c.Update(tuipkg.UnsubscribeResultMsg{Channel: chans[4]})
	m, _ = m.(Channels).Update(tuipkg.BlockChannelResultMsg{Channel: chans[5], Block: true})
	c = m.(Channels)
	if len(c.refresh.queue) != 1 || c.refresh.queue[0].ID != "d" || c.refresh.total != 4 {
		t.Errorf("queue=%v total=%d, want only d waiting of 4", c.refresh.queue, c.refresh.total)
	}
}
