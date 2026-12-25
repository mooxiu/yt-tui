package tab

import (
	"context"
	"slices"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/EugeneShtoka/yt-tui/internal/api"
	"github.com/EugeneShtoka/yt-tui/internal/domain"
	"github.com/EugeneShtoka/yt-tui/internal/domain/feed"
	tuipkg "github.com/EugeneShtoka/yt-tui/internal/tui"
	"github.com/EugeneShtoka/yt-tui/internal/tui/keymap"
	"github.com/EugeneShtoka/yt-tui/internal/tui/videotable"
)

// feedMode is the Feed tab's source filter, chosen from the mode picker. It
// merges the former Recommended and Subscriptions tabs into one panel: the
// recommended feed, the subscribed-channels feed, or the deduplicated union.
type feedMode int

const (
	feedRecommended feedMode = iota
	feedSubscribed
	feedMixed
	feedStale // latest videos from stale tagged channels ("catch up on channels I forgot about")
)

// needsRec / needsSub / needsStale report which source slices a mode projects
// from, so the tab only loads (and refreshes) the data the active mode shows.
func (m feedMode) needsRec() bool   { return m == feedRecommended || m == feedMixed }
func (m feedMode) needsSub() bool   { return m == feedSubscribed || m == feedMixed }
func (m feedMode) needsStale() bool { return m == feedStale }

// feedModes is the picker's ordered option list; the index matches the feedMode
// value, so picker selection maps straight to a mode.
var feedModes = []struct {
	mode  feedMode
	label string // picker option + header label
}{
	{feedRecommended, "Recommended"},
	{feedSubscribed, "Subscribed"},
	{feedMixed, "Mixed"},
	{feedStale, "Stale"},
}

// parseFeedMode maps a config string to a feedMode, defaulting to recommended
// (preserving the pre-merge "first feed is the recommendations" behavior).
func parseFeedMode(s string) feedMode {
	switch s {
	case "subscribed":
		return feedSubscribed
	case "mixed":
		return feedMixed
	case "stale":
		return feedStale
	default:
		return feedRecommended
	}
}

var feedTarget = tuipkg.TabTarget{Tab: tuipkg.TabFeed}

// feedRecCacheMsg carries the recommended feed cache (fast local seed).
type feedRecCacheMsg struct {
	tuipkg.TabTarget
	videos []domain.Video
	err    error
}

// feedRecFetchedMsg carries the network Recommended() result to merge into the
// recommended source.
type feedRecFetchedMsg struct {
	tuipkg.TabTarget
	videos []domain.Video
	err    error
}

// feedSubLoadedMsg carries the subscribed-channels videos read from the DB.
type feedSubLoadedMsg struct {
	tuipkg.TabTarget
	videos []domain.Video
	err    error
}

// feedStaleLoadedMsg carries the latest videos from stale tagged channels.
type feedStaleLoadedMsg struct {
	tuipkg.TabTarget
	videos []domain.Video
	err    error
}

// feedHiddenMsg confirms a video was hidden from recommendations (write
// succeeded), so the row can be removed from the recommended source.
type feedHiddenMsg struct {
	tuipkg.TabTarget
	videoID string
}

// Feed is the unified video-feed tab. It keeps two source slices (recommended,
// subscribed) and projects the visible list from whichever the active mode
// selects, so switching modes is instant once each source is loaded. Mixed mode
// dedups the union by video ID.
// feedBackend is the narrow slice of the backend the Feed tab needs: recommended
// feed + feed cache, channel listing, and the shared aux data (watched/positions/
// local/subs). Declared consumer-side so the tab depends only on what it uses (ISP).
type feedBackend interface {
	api.FeedBackend
	api.ChannelBackend
	videotable.AuxBackend
}

type Feed struct {
	ctx      context.Context //nolint:containedctx // app-lifetime context from main (H-1); Update takes none
	backend  feedBackend
	keys     keymap.KeyMap
	circular bool

	width, height int

	mode   feedMode
	picker modePicker

	// Source data per mode; the displayed feed is projected from these.
	recVideos   []domain.Video
	subVideos   []domain.Video
	staleVideos []domain.Video
	// subLoaded is the last list read for subVideos, which itself is sorted and
	// edited in place. Polls bringing the same list again are ignored.
	subLoaded []domain.Video
	// Per-source fetch lifecycle. A single loadState per source replaces the old
	// loaded/loading bool pairs, so "loaded && loading" can't be represented (L-3).
	recLoad   loadState
	subLoad   loadState
	staleLoad loadState
	staleDays int // stale threshold (days) for the stale mode's channel set

	// Recommended-feed display filters, applied to the cumulative recVideos on
	// every load/merge (see FeedOpts). 0 disables the respective filter.
	recMaxAgeDays      int
	recMinDurationSecs int
	recMinViews        int

	feed         feed.Feed // the currently displayed, sorted projection
	spinnerFrame string
	nav          videotable.TableNav
	cols         []videotable.ColumnDef[videotable.VideoData]
	aux          videotable.AuxData

	sort sortState

	// pendingUnsub holds the videos removed for an in-flight unsubscribe,
	// keyed by channel ID, so they can be restored if the backend call fails.
	pendingUnsub map[string][]domain.Video
	// pendingBlock is the same escrow for an in-flight block, keyed by channel
	// ID. A block spans all three sources, so it stores one slice per source.
	pendingBlock map[string]blockedSources
}

// blockedSources holds the videos a pending block removed, split by the source
// slice each came from, so a failed block restores them where they belong.
type blockedSources struct{ rec, sub, stale []domain.Video }

// feedColumns is the full, natural-order column set for the Feed video list.
// Extracted so the per-panel column selector and tab.PanelColumnKeys catalog
// share one source of truth.
func feedColumns() []videotable.ColumnDef[videotable.VideoData] {
	return videotable.StandardVideoColumnsWithChannel()
}

// FeedOpts carries the Feed-tab configuration. Grouping the two adjacent string
// fields (Mode, Sort) behind names prevents silent transposition at the call site.
type FeedOpts struct {
	Mode      string // default feed mode (recommended/subscribed/mixed/stale)
	Sort      string // default sort mode
	StaleDays int    // age threshold for "stale"
	// Recommended-feed filters. The recommended source is cumulative (fetched
	// batches merge into the cached set), so these are applied to the whole
	// accumulated list on every load/merge — not just to each incoming batch —
	// so already-cached videos that violate them drop out too. 0 disables a filter.
	RecMaxAgeDays      int
	RecMinDurationSecs int
	RecMinViews        int
}

func NewFeed(ctx context.Context, backend feedBackend, keys keymap.KeyMap, circular bool, opts FeedOpts, wantCols ...string) Feed {
	cols, sortKeys := panelColumns(feedColumns(), wantCols, videotable.KeyWatched, videotable.KeyCount)
	mode := parseFeedMode(opts.Mode)
	labels := make([]string, len(feedModes))
	for i := range feedModes {
		labels[i] = feedModes[i].label
	}
	return Feed{
		ctx:      ctx,
		backend:  backend,
		keys:     keys,
		circular: circular,
		mode:     mode,
		picker:   newModePicker("Mode", labels, circular),
		// Seed the loading flags for the default mode's sources in the constructor
		// (not Init, whose value receiver would discard the mutation) so the first
		// View shows the spinner instead of "No videos". (L-8)
		recLoad:            initLoad(mode.needsRec()),
		subLoad:            initLoad(mode.needsSub()),
		staleLoad:          initLoad(mode.needsStale()),
		staleDays:          opts.StaleDays,
		recMaxAgeDays:      opts.RecMaxAgeDays,
		recMinDurationSecs: opts.RecMinDurationSecs,
		recMinViews:        opts.RecMinViews,
		feed:               feed.New(nil),
		nav:                videotable.NewTableNav(cols, circular, 2),
		cols:               cols,
		sort:               newSortState(sortModeOr(opts.Sort, feed.SortDate), sortKeys),
		pendingUnsub:       make(map[string][]domain.Video),
		pendingBlock:       make(map[string]blockedSources),
	}
}

func (t Feed) ID() tuipkg.TabID      { return tuipkg.TabFeed }
func (t Feed) Title() string         { return "Feed" }
func (t Feed) InterceptsInput() bool { return t.picker.isOpen() }
func (t Feed) SelectedVideo() (domain.Video, bool) {
	return t.feed.At(t.nav.Index())
}

// Loading reports whether a fetch the active mode depends on is in flight.
// WithListBorderDimmed fades the list frame while a focused info panel sits over
// it (satisfies the app.listDimmable seam). Value receiver: returns the copy.
func (t Feed) WithListBorderDimmed(dimmed bool) tuipkg.Tab {
	t.nav.SetBorderDimmed(dimmed)
	return t
}

func (t Feed) Loading() bool {
	return (t.mode.needsRec() && t.recLoad.inFlight()) ||
		(t.mode.needsSub() && t.subLoad.inFlight()) ||
		(t.mode.needsStale() && t.staleLoad.inFlight())
}

func (t Feed) ShortHelp() []key.Binding {
	base := []key.Binding{t.keys.Play, t.keys.Download, t.keys.PanelMode}
	if t.mode.needsRec() {
		base = append(base, t.keys.HideVideo)
	}
	if t.mode.needsSub() {
		base = append(base, t.keys.Unsubscribe)
	}
	return append(base, t.keys.CopyURL, t.keys.VideoInfo, t.keys.SortChord)
}

func (t Feed) Init() tea.Cmd {
	cmds := []tea.Cmd{videotable.LoadAuxDataCmd(t.ctx, t.backend)}
	if t.mode.needsRec() {
		cmds = append(cmds, t.recCacheCmd())
	}
	if t.mode.needsSub() {
		cmds = append(cmds, t.subLoadCmd())
	}
	if t.mode.needsStale() {
		cmds = append(cmds, t.staleLoadCmd())
	}
	return tea.Batch(cmds...)
}

func (t Feed) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {

	case tuipkg.ContentSizeMsg:
		t.width, t.height = m.Width, m.Height
		t.nav.Resize(m.Width, m.Height)
		t.setRows()

	case tuipkg.SpinnerFrameMsg:
		t.spinnerFrame = m.Frame

	case tuipkg.PollTickMsg:
		// Reload subscribed videos so a background crawl's new rows appear live.
		// The recommended feed isn't fed by backfill, so only the sub view polls.
		if t.mode.needsSub() {
			return t, t.subLoadCmd()
		}
		return t, nil

	case feedRecCacheMsg:
		return t.onRecCache(m)

	case feedRecFetchedMsg:
		return t.onRecFetched(m)

	case feedSubLoadedMsg:
		return t.onSubLoaded(m)

	case feedStaleLoadedMsg:
		return t.onStaleLoaded(m)

	case feedHiddenMsg:
		t.recVideos = feed.RemoveVideoByID(t.recVideos, m.videoID)
		t.rebuild()

	case videotable.AuxDataMsg:
		t.aux = m
		t.setRows()

	case tuipkg.UnsubscribeResultMsg:
		return t.onUnsubscribeResult(m), nil

	case tuipkg.BlockChannelResultMsg:
		return t.onBlockResult(m), nil

	case tea.KeyPressMsg:
		return t.handleKey(m)
	}
	return t, nil
}

// filterRec applies the recommended-feed display filters (age, min duration, min
// views) to the cumulative recommended list. Because the feed is cumulative —
// fetched batches merge into whatever the cache already held — these must run on
// the whole set, not just each incoming batch, or videos cached before a filter
// was set (or from an older threshold) linger forever. Each filter is a no-op
// when its threshold is 0. Recommended-only: subscribed/stale sources are left
// untouched, matching the "recommended_*" config semantics.
func (t Feed) filterRec(vids []domain.Video) []domain.Video {
	return feed.FilterRecommended(vids, t.recMaxAgeDays, t.recMinDurationSecs, t.recMinViews)
}

// onRecCache loads the recommended source without fetching from YouTube.
// The cached set is filtered against the current display thresholds.
func (t Feed) onRecCache(m feedRecCacheMsg) (tea.Model, tea.Cmd) {
	t.recLoad = srcLoaded
	if m.err != nil {
		t.rebuild()
		return t, errMsg("feed cache: " + m.err.Error())
	}
	t.recVideos = t.filterRec(m.videos)
	t.rebuild()
	return t, nil
}

// onRecFetched merges the network recommended result into the source, persists
// the cache, and clears the recommended loading flag. The merged (cumulative)
// list is re-filtered before display and save so the persisted cache self-heals
// to the current thresholds rather than growing without bound.
func (t Feed) onRecFetched(m feedRecFetchedMsg) (tea.Model, tea.Cmd) {
	t.recLoad = srcLoaded
	if m.err != nil {
		t.rebuild()
		return t, errMsg("feed: " + m.err.Error())
	}
	t.recVideos = t.filterRec(feed.MergeVideos(t.recVideos, m.videos))
	t.rebuild()
	return t, t.recSaveCacheCmd()
}

// onSubLoaded stores the subscribed source read from the DB.
func (t Feed) onSubLoaded(m feedSubLoadedMsg) (tea.Model, tea.Cmd) {
	t.subLoad = srcLoaded
	if m.err != nil {
		t.rebuild()
		return t, errMsg("feed: " + m.err.Error())
	}
	if len(m.videos) > 0 && slices.Equal(m.videos, t.subLoaded) {
		return t, nil
	}
	t.subLoaded = slices.Clone(m.videos)
	t.subVideos = m.videos
	t.rebuild()
	return t, nil
}

// onStaleLoaded stores the stale-channels video source read from the DB.
func (t Feed) onStaleLoaded(m feedStaleLoadedMsg) (tea.Model, tea.Cmd) {
	t.staleLoad = srcLoaded
	if m.err != nil {
		t.rebuild()
		return t, errMsg("feed: " + m.err.Error())
	}
	t.staleVideos = m.videos
	t.rebuild()
	return t, nil
}

// onUnsubscribeResult restores an optimistically-removed channel's videos if the
// backend unsubscribe failed (the result is broadcast to every tab).
func (t Feed) onUnsubscribeResult(m tuipkg.UnsubscribeResultMsg) tea.Model {
	removed, ok := t.pendingUnsub[m.Channel.ID]
	delete(t.pendingUnsub, m.Channel.ID)
	if m.Err != nil && ok {
		t.subVideos = feed.MergeVideos(t.subVideos, removed)
		t.rebuild()
	}
	return t
}

func (t Feed) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if t.picker.isOpen() {
		return t.handlePickerKey(msg)
	}

	if t.sort.handleChord(msg, t.keys.Sort, func(int) { t.rebuild() }) {
		return t, nil
	}

	if t.nav.HandleNav(msg, t.keys, t.feed.Len()) {
		return t, nil
	}

	keys := t.keys
	// List-level actions that don't need a highlighted video.
	switch {
	case key.Matches(msg, keys.PanelMode):
		t.picker.openAt(int(t.mode))
		return t, nil
	case key.Matches(msg, keys.Refresh):
		cmd := t.refreshCmd(false) // pointer receiver mutates t; call before return
		return t, cmd
	case key.Matches(msg, keys.ForceRefresh):
		cmd := t.refreshCmd(true)
		return t, cmd
	case key.Matches(msg, keys.SortChord):
		t.sort.chordActive = true
		return t, nil
	}

	// Everything else operates on the highlighted video.
	v, ok := t.feed.At(t.nav.Index())
	if !ok {
		return t, nil
	}
	switch {
	case key.Matches(msg, keys.HideVideo):
		if t.mode.needsRec() {
			return t, t.hideVideoCmd(v)
		}
	case key.Matches(msg, keys.Unsubscribe):
		if t.mode.needsSub() {
			return t.unsubscribe(v)
		}
	case key.Matches(msg, keys.HideChannel):
		if v.ChannelID != "" {
			return t.blockChannel(v)
		}
		// No channel ID to block on — fall through to the shared handler, which
		// reports it rather than silently doing nothing.
		if cmd, ok := HandleVideoAction(msg, v, keys); ok {
			return t, cmd
		}
	default:
		if cmd, ok := HandleVideoAction(msg, v, keys); ok {
			return t, cmd
		}
	}
	return t, nil
}

// handlePickerKey drives the mode picker: applying the chosen mode loads any
// source it newly needs and re-projects the feed from the top.
func (t Feed) handlePickerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch t.picker.handleKey(msg, t.keys) {
	case pickerCommitted:
		t.mode = feedModes[t.picker.selection()].mode
		cmd := t.ensureModeCmd()
		t.rebuild()
		t.nav.GotoRow(0)
		return t, cmd
	case pickerCanceled, pickerOngoing:
	}
	return t, nil
}

// unsubscribe optimistically drops the channel's videos from the subscribed
// source and asks Root to run the backend call; UnsubscribeResultMsg restores
// them if it fails.
func (t Feed) unsubscribe(v domain.Video) (tea.Model, tea.Cmd) {
	ch := domain.Channel{ID: v.ChannelID, Name: v.Channel}
	t.pendingUnsub[ch.ID] = channelVideos(t.subVideos, ch)
	t.subVideos = feed.RemoveChannelVideos(t.subVideos, ch)
	t.rebuild()
	return t, func() tea.Msg { return tuipkg.UnsubscribeMsg{Channel: ch} }
}

// blockChannel optimistically drops the channel's videos from every source and
// asks Root to run the guarded block transition; BlockChannelResultMsg restores
// them if it fails. This is the Feed-side half of making the block key work from
// a video row: the backend write makes it survive a restart, this makes the rows
// disappear on the keypress rather than on the next fetch.
func (t Feed) blockChannel(v domain.Video) (tea.Model, tea.Cmd) {
	ch := domain.Channel{ID: v.ChannelID, Name: v.Channel}
	t.pendingBlock[ch.ID] = t.removeChannel(ch)
	t.rebuild()
	return t, func() tea.Msg { return tuipkg.BlockChannelMsg{Channel: ch, Block: true} }
}

// removeChannel drops a channel's videos from all three source slices, returning
// what it removed from each so a failed transition can put them back.
func (t *Feed) removeChannel(ch domain.Channel) blockedSources {
	removed := blockedSources{
		rec:   channelVideos(t.recVideos, ch),
		sub:   channelVideos(t.subVideos, ch),
		stale: channelVideos(t.staleVideos, ch),
	}
	t.recVideos = feed.RemoveChannelVideos(t.recVideos, ch)
	t.subVideos = feed.RemoveChannelVideos(t.subVideos, ch)
	t.staleVideos = feed.RemoveChannelVideos(t.staleVideos, ch)
	return removed
}

// onBlockResult reconciles a block with the feed's sources. A failed block that
// this tab started restores the escrowed videos; a successful one removes the
// channel unconditionally, which also covers a block started somewhere else —
// the result is broadcast to every tab, so blocking from the Channels tab clears
// the feed too instead of leaving the rows until the next fetch.
func (t Feed) onBlockResult(m tuipkg.BlockChannelResultMsg) tea.Model {
	removed, pending := t.pendingBlock[m.Channel.ID]
	delete(t.pendingBlock, m.Channel.ID)
	switch {
	case m.Err != nil:
		if !pending {
			return t
		}
		t.recVideos = feed.MergeVideos(t.recVideos, removed.rec)
		t.subVideos = feed.MergeVideos(t.subVideos, removed.sub)
		t.staleVideos = feed.MergeVideos(t.staleVideos, removed.stale)
	case m.Block:
		t.removeChannel(m.Channel)
	default:
		return t // an unblock adds nothing back; the next fetch surfaces it
	}
	t.rebuild()
	return t
}

// ── projection ────────────────────────────────────────────────────────────────

// visibleVideos projects the active mode's video list from the source slices.
// Mixed dedups the union by video ID (MergeVideos, subscribed wins on conflict).
func (t Feed) visibleVideos() []domain.Video {
	switch t.mode {
	case feedSubscribed:
		return t.subVideos
	case feedMixed:
		return feed.MergeVideos(t.recVideos, t.subVideos)
	case feedStale:
		return t.staleVideos
	default:
		return t.recVideos
	}
}

// rebuild recomputes the visible projection, sorts it, and refreshes the table
// rows, keeping the cursor on its video across the change.
func (t *Feed) rebuild() {
	prevID := ""
	if v, ok := t.feed.At(t.nav.Index()); ok {
		prevID = v.ID
	}
	t.feed.SetVideos(t.visibleVideos())
	t.feed.Sort(t.sort.mode)
	t.setRows()
	if prevID != "" {
		for i, v := range t.feed.Videos() {
			if v.ID == prevID {
				t.nav.GotoRow(i)
				break
			}
		}
	}
}

// setRows re-enriches and re-lays the displayed feed into the nav table.
func (t *Feed) setRows() {
	videotable.SetVideoRows(&t.nav, t.feed.Videos(), t.aux, t.cols)
}
