package tab

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/EugeneShtoka/yt-tui/internal/domain"
	tuipkg "github.com/EugeneShtoka/yt-tui/internal/tui"
	"github.com/EugeneShtoka/yt-tui/internal/tui/videotable"
)

// Opening a channel from the search results fills its list in stages, so there is
// something to read long before a whole back-catalog has been pulled (which takes
// yt-dlp minutes for a large channel):
//
//	cached → whatever the DB already holds, at once
//	latest → the newest videos, one short yt-dlp call
//	full   → the rest of the catalog, in the background
//
// While the full stage runs, Root's poll tick re-reads the DB to surface each page
// as it is saved. Leaving the channel cancels whatever is still in flight.
type drillStage int

const (
	drillCached drillStage = iota
	drillLatest
	drillFull
	drillPolled
)

// drillLatestCount is how many videos the latest stage asks for: one page of
// YouTube's own channel listing, so asking for fewer saves next to nothing.
const drillLatestCount = 30

type srchChannelVideosMsg struct {
	tuipkg.TabTarget
	seq      int // the drill-in this belongs to; results of an earlier one are dropped
	stage    drillStage
	videos   []domain.Video
	complete bool // latest stage: the DB already holds the whole catalog
	err      error
}

type drillState struct {
	ch     *domain.Channel
	videos []domain.Video
	load   loadState
	seq    int
	ctx    context.Context //nolint:containedctx // scoped to the open channel; Update takes none
	cancel context.CancelFunc
	nav    videotable.TableNav
	cols   []videotable.ColumnDef[videotable.VideoData]
}

func newDrillState(circular bool) drillState {
	cols := videotable.StandardVideoColumns()
	return drillState{
		nav:  videotable.NewTableNav(cols, circular, 5),
		cols: cols,
	}
}

func (d *drillState) resize(w, h int) {
	d.nav.Resize(w, h)
}

// open enters ch with an empty list.
func (d *drillState) open(parent context.Context, ch domain.Channel, aux videotable.AuxData) {
	d.close()
	d.ctx, d.cancel = context.WithCancel(parent)
	d.seq++
	d.ch = &ch
	d.load = srcLoading
	d.setVideos(nil, aux)
	d.nav.GotoRow(0)
}

// close leaves the channel and cancels its outstanding fetches.
func (d *drillState) close() {
	if d.cancel != nil {
		d.cancel()
	}
	d.ctx, d.cancel = nil, nil
	d.ch, d.videos, d.load = nil, nil, srcUnloaded
}

func (d *drillState) setVideos(videos []domain.Video, aux videotable.AuxData) {
	d.videos = videos
	videotable.SetVideoRows(&d.nav, videos, aux, d.cols)
}

// updateVideos replaces the list under the user: a cursor that has moved off the
// top stays on its video even when newer ones were inserted above it.
func (d *drillState) updateVideos(videos []domain.Video, aux videotable.AuxData) {
	cur, ok := d.currentVideo()
	idx := d.nav.Index()
	d.setVideos(videos, aux)
	if !ok || idx == 0 {
		return
	}
	for i := range videos {
		if videos[i].ID == cur.ID {
			if i != idx {
				d.nav.GotoRow(i)
			}
			return
		}
	}
}

func (d *drillState) currentVideo() (domain.Video, bool) {
	idx := d.nav.Index()
	if idx >= 0 && idx < len(d.videos) {
		return d.videos[idx], true
	}
	return domain.Video{}, false
}

func (t Search) openDrill(ch domain.Channel) (tea.Model, tea.Cmd) {
	t.drill.open(t.ctx, ch, t.aux)
	return t, t.drillReadCmd(drillCached)
}

// drillReadCmd reads the channel's videos from the DB, without network.
func (t Search) drillReadCmd(stage drillStage) tea.Cmd {
	ctx, ch, seq := t.drill.ctx, *t.drill.ch, t.drill.seq
	return func() tea.Msg {
		videos, err := t.backend.GetChannelVideos(ctx, ch.ID)
		return srchChannelVideosMsg{TabTarget: tuipkg.TabTarget{Tab: tuipkg.TabSearch}, seq: seq, stage: stage, videos: videos, err: err}
	}
}

func (t Search) drillLatestCmd() tea.Cmd {
	ctx, ch, seq := t.drill.ctx, *t.drill.ch, t.drill.seq
	return func() tea.Msg {
		videos, err := t.backend.ChannelLatestN(ctx, ch.URL, ch.ID, drillLatestCount)
		return srchChannelVideosMsg{
			TabTarget: tuipkg.TabTarget{Tab: tuipkg.TabSearch}, seq: seq, stage: drillLatest, videos: videos, err: err,
			// Not inferred from a short result: listings drop entries that aren't
			// playable, so fewer than asked for does not mean there are no more.
			complete: err == nil && t.fullyCrawled(ctx, ch.ID),
		}
	}
}

func (t Search) drillFullCmd() tea.Cmd {
	ctx, ch, seq := t.drill.ctx, *t.drill.ch, t.drill.seq
	return func() tea.Msg {
		videos, err := t.backend.ChannelVideos(ctx, ch.URL, ch.ID)
		return srchChannelVideosMsg{TabTarget: tuipkg.TabTarget{Tab: tuipkg.TabSearch}, seq: seq, stage: drillFull, videos: videos, err: err}
	}
}

// fullyCrawled reports whether the DB is known to hold the channel's whole
// catalog. That is only recorded for subscribed channels; a failed lookup merely
// costs a redundant background crawl.
func (t Search) fullyCrawled(ctx context.Context, channelID string) bool {
	subs, err := t.backend.GetSubscribedChannels(ctx)
	if err != nil {
		return false
	}
	for i := range subs {
		if subs[i].ID == channelID {
			return subs[i].FullyCrawled()
		}
	}
	return false
}

func (t Search) onChannelVideos(m srchChannelVideosMsg) (tea.Model, tea.Cmd) {
	d := &t.drill
	if d.ch == nil || d.seq != m.seq {
		return t, nil
	}
	switch m.stage {
	case drillCached:
		// An unreadable cache is no reason not to ask YouTube.
		if len(m.videos) > 0 {
			d.updateVideos(m.videos, t.aux)
			d.load = srcRefreshing
		}
		return t, t.drillLatestCmd()

	case drillPolled:
		if d.load.inFlight() && len(m.videos) > len(d.videos) {
			d.updateVideos(m.videos, t.aux)
		}
		return t, nil

	case drillLatest, drillFull:
	}

	if m.err != nil {
		d.load = d.load.settled()
		return t, errMsg("channel videos: " + m.err.Error())
	}
	d.updateVideos(m.videos, t.aux)
	d.load = srcLoaded
	if m.stage == drillFull {
		t.crawled[d.ch.ID] = true
	} else if !m.complete && !t.crawled[d.ch.ID] {
		d.load = srcRefreshing
		return t, t.drillFullCmd()
	}
	return t, nil
}
