package tab

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/EugeneShtoka/yt-tui/internal/domain"
	"github.com/EugeneShtoka/yt-tui/internal/domain/feed"
	tuipkg "github.com/EugeneShtoka/yt-tui/internal/tui"
)

func (t Tags) tagsDataLoadCmd() tea.Cmd {
	return func() tea.Msg {
		ctx := t.ctx
		// Load the full channel universe so the mode picker can slice it
		// (subscribed / recommended / mixed) client-side without refetching.
		chans, err := t.backend.AllChannels(ctx)
		if err != nil {
			return tuipkg.StatusMsg{Text: "tags: " + err.Error(), IsErr: true}
		}
		ids := make([]string, 0, len(chans))
		for i := range chans {
			if chans[i].IsSubscribed() && len(chans[i].Tags) > 0 {
				ids = append(ids, chans[i].ID)
			}
		}
		subVideos := t.taggedVideos(ctx, ids)
		feed.SortVideos(subVideos, feed.SortDate)
		// The recommended-feed cache backs the recommended/mixed modes (tags on
		// channels we don't subscribe to). Best-effort.
		recVideos, _ := t.backend.GetFeedCache(ctx, "recommended")
		return tagsDataMsg{TabTarget: tuipkg.TabTarget{Tab: tuipkg.TabTags}, chans: chans, subVideos: subVideos, recVideos: recVideos}
	}
}

// taggedVideos returns the newest videos of the given channels. That list is
// capped, so every channel's latest video is added: a channel that rarely uploads
// would otherwise look empty next to busy ones. Best-effort.
func (t Tags) taggedVideos(ctx context.Context, ids []string) []domain.Video {
	if len(ids) == 0 {
		return nil
	}
	videos, _ := t.backend.GetAllChannelVideos(ctx, ids)
	latest, _ := t.backend.GetChannelLatestAll(ctx)
	newest := make([]domain.Video, 0, len(ids))
	for _, id := range ids {
		if v, ok := latest[id]; ok {
			v.ChannelID = id // as GetAllChannelVideos has it: the channel it is listed under
			newest = append(newest, v)
		}
	}
	return feed.MergeVideos(newest, videos)
}
