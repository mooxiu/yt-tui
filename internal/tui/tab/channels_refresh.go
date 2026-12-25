package tab

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/EugeneShtoka/yt-tui/internal/domain"
	tuipkg "github.com/EugeneShtoka/yt-tui/internal/tui"
)

// chRefreshWorkers is how many channels a latest-N refresh fetches at once. It
// stays small because every fetch is a yt-dlp process hitting YouTube; a full
// re-fetch, which pages through whole catalogs, goes one channel at a time.
const chRefreshWorkers = 3

// chRefreshRun identifies one refresh of the channel list. Messages carry the
// pointer, so results of a stopped run are told apart from the current one.
type chRefreshRun struct {
	ctx    context.Context //nolint:containedctx // bounds the run's fetches, which are issued across several Updates
	cancel context.CancelFunc
	full   bool // whole catalogs rather than the latest N
}

// chListRefresh is the progress of the channel-list refresh (r / R in the list
// pane): sync the subscription list from YouTube, then fetch each subscribed
// channel's videos. The zero value is idle.
type chListRefresh struct {
	run     *chRefreshRun // nil when idle
	queue   []domain.Channel
	total   int // 0 while the subscription list is still syncing
	done    int
	failed  int
	lastErr error
}

func (r chListRefresh) active() bool { return r.run != nil }

// label is the header text for a refresh in progress.
func (r chListRefresh) label() string {
	if r.total == 0 {
		return "syncing subscriptions…"
	}
	return fmt.Sprintf("refreshing %d/%d…", r.done, r.total)
}

// next takes the next queued channel.
func (r *chListRefresh) next() (domain.Channel, bool) {
	if len(r.queue) == 0 {
		return domain.Channel{}, false
	}
	ch := r.queue[0]
	r.queue = r.queue[1:]
	return ch, true
}

// drop removes a channel that is still waiting, so one unsubscribed or blocked
// during the refresh doesn't get its just-deleted videos fetched again.
func (r *chListRefresh) drop(channelID string) {
	kept := make([]domain.Channel, 0, len(r.queue))
	for i := range r.queue {
		if r.queue[i].ID != channelID {
			kept = append(kept, r.queue[i])
		}
	}
	r.total -= len(r.queue) - len(kept)
	r.queue = kept
}

// chSubsSyncedMsg reports the subscription sync that opens a refresh. chans is
// the stored list, which is still usable when syncErr is set.
type chSubsSyncedMsg struct {
	tuipkg.TabTarget
	run     *chRefreshRun
	chans   []domain.Channel
	syncErr error
	err     error
}

// chRefreshedMsg reports one channel fetched by a refresh.
type chRefreshedMsg struct {
	tuipkg.TabTarget
	run       *chRefreshRun
	channelID string
	err       error
}

// startListRefresh begins a refresh of every subscribed channel. A second press
// while one is running is ignored; the header already shows its progress.
func (t Channels) startListRefresh(full bool) (tea.Model, tea.Cmd) {
	if t.refresh.active() {
		return t, nil
	}
	ctx, cancel := context.WithCancel(t.ctx)
	run := &chRefreshRun{ctx: ctx, cancel: cancel, full: full || t.channelLatestCount <= 0}
	t.refresh = chListRefresh{run: run}
	return t, t.chSubsSyncCmd(run)
}

// stopListRefresh cancels the running refresh, killing its fetches. Channels
// already fetched keep their new videos.
func (t Channels) stopListRefresh() (tea.Model, tea.Cmd) {
	text := "Channel refresh stopped"
	if t.refresh.total > 0 {
		text = fmt.Sprintf("%s at %d/%d", text, t.refresh.done, t.refresh.total)
	}
	t.refresh.run.cancel()
	t.refresh = chListRefresh{}
	return t, tea.Batch(t.chsLoadCmd(), func() tea.Msg { return tuipkg.StatusMsg{Text: text} })
}

func (t Channels) onChSubsSynced(m chSubsSyncedMsg) (tea.Model, tea.Cmd) {
	if m.run != t.refresh.run {
		return t, nil
	}
	if m.err != nil {
		m.run.cancel()
		t.refresh = chListRefresh{}
		return t, errMsg("refresh channels: " + m.err.Error())
	}
	for i := range m.chans {
		if ch := m.chans[i]; ch.IsSubscribed() && !ch.Blocked {
			t.refresh.queue = append(t.refresh.queue, ch)
		}
	}
	// Least recently fetched first, so stopping and refreshing again carries on
	// with the channels the last run didn't reach.
	slices.SortStableFunc(t.refresh.queue, func(a, b domain.Channel) int {
		return cmp.Compare(a.VideosRefreshedAt, b.VideosRefreshedAt)
	})
	t.refresh.total = len(t.refresh.queue)

	// Show newly found subscriptions right away.
	cmds := []tea.Cmd{t.chsLoadCmd()}
	if m.syncErr != nil {
		cmds = append(cmds, errMsg("sync subscriptions: "+m.syncErr.Error()))
	}
	if t.refresh.total == 0 {
		m.run.cancel()
		t.refresh = chListRefresh{}
		if m.syncErr == nil {
			cmds = append(cmds, func() tea.Msg { return tuipkg.StatusMsg{Text: "No subscribed channels to refresh"} })
		}
		return t, tea.Batch(cmds...)
	}
	workers := chRefreshWorkers
	if m.run.full {
		workers = 1
	}
	for range workers {
		if ch, ok := t.refresh.next(); ok {
			cmds = append(cmds, t.chRefreshOneCmd(m.run, ch))
		}
	}
	return t, tea.Batch(cmds...)
}

// onChRefreshed counts one finished channel and starts the next. A failed
// channel doesn't stop the rest; failures are summed up at the end.
func (t Channels) onChRefreshed(m chRefreshedMsg) (tea.Model, tea.Cmd) {
	if m.run != t.refresh.run {
		return t, nil
	}
	t.refresh.done++
	if m.err != nil {
		t.refresh.failed++
		t.refresh.lastErr = m.err
	} else {
		t.lastRefresh[m.channelID] = time.Now()
	}
	if ch, ok := t.refresh.next(); ok {
		return t, t.chRefreshOneCmd(m.run, ch)
	}
	if t.refresh.done < t.refresh.total {
		return t, nil // other workers are still fetching
	}

	r := t.refresh
	m.run.cancel()
	t.refresh = chListRefresh{}
	status := tuipkg.StatusMsg{Text: fmt.Sprintf("Refreshed %d channels", r.done)}
	if r.failed > 0 {
		status = tuipkg.StatusMsg{
			Text:  fmt.Sprintf("Refreshed %d channels, %d failed: %v", r.done-r.failed, r.failed, r.lastErr),
			IsErr: true,
		}
	}
	return t, tea.Batch(t.chsLoadCmd(), func() tea.Msg { return status })
}

// chSubsSyncCmd pulls the subscription list from YouTube, then reads back the
// stored one. A failed sync (offline, no cookies) is reported but not fatal: the
// channels already known, local subscriptions included, can still be refreshed.
func (t Channels) chSubsSyncCmd(run *chRefreshRun) tea.Cmd {
	return func() tea.Msg {
		_, syncErr := t.backend.SubscribedChannels(run.ctx)
		chans, err := t.backend.GetSubscribedChannels(run.ctx)
		return chSubsSyncedMsg{
			TabTarget: tuipkg.TabTarget{Tab: tuipkg.TabChannels},
			run:       run, chans: chans, syncErr: syncErr, err: err,
		}
	}
}

// chRefreshOneCmd fetches one channel's videos. The backend persists them, so
// only the outcome is reported and the list reloads from the DB.
func (t Channels) chRefreshOneCmd(run *chRefreshRun, ch domain.Channel) tea.Cmd {
	n := t.channelLatestCount
	return func() tea.Msg {
		var err error
		if run.full {
			_, err = t.backend.ChannelVideos(run.ctx, ch.URL, ch.ID)
		} else {
			_, err = t.backend.ChannelLatestN(run.ctx, ch.URL, ch.ID, n)
		}
		return chRefreshedMsg{
			TabTarget: tuipkg.TabTarget{Tab: tuipkg.TabChannels},
			run:       run, channelID: ch.ID, err: err,
		}
	}
}
