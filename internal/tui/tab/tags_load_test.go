package tab

import (
	"context"
	"reflect"
	"testing"

	"github.com/EugeneShtoka/yt-tui/internal/domain"
)

type latestBackend struct {
	*fakeBackend
	latest map[string]domain.Video
}

func (b latestBackend) GetChannelLatestAll(context.Context) (map[string]domain.Video, error) {
	return b.latest, nil
}

// Only tagged channels' videos are read, and a channel whose videos all fall
// outside the capped list still shows its latest one.
func TestTagsLoadReadsTaggedChannelsOnly(t *testing.T) {
	var asked []string
	be := latestBackend{
		fakeBackend: &fakeBackend{
			allChannels: func(context.Context) ([]domain.Channel, error) {
				return []domain.Channel{
					{ID: "busy", State: domain.SubYT, Tags: []string{"news"}},
					{ID: "quiet", State: domain.SubYT, Tags: []string{"essays"}},
					{ID: "untagged", State: domain.SubYT},
				}, nil
			},
			getAllChannelVideos: func(_ context.Context, ids []string) ([]domain.Video, error) {
				asked = ids
				return []domain.Video{{ID: "b1", ChannelID: "busy", UploadDate: "20250101"}}, nil
			},
		},
		latest: map[string]domain.Video{
			"busy":     {ID: "b1", ChannelID: "busy", UploadDate: "20250101"},
			"quiet":    {ID: "q1", ChannelID: "quiet", UploadDate: "20200101"},
			"untagged": {ID: "u1", ChannelID: "untagged", UploadDate: "20250102"},
		},
	}
	tg := NewTags(context.Background(), be, testKeys(), false, TagsOpts{Mode: "subscribed", StaleDays: 30})
	m, _ := tg.Update(sized(80, 24))
	m, _ = m.(Tags).Update(m.(Tags).tagsDataLoadCmd()())
	if !reflect.DeepEqual(asked, []string{"busy", "quiet"}) {
		t.Errorf("asked for the videos of %v, want the tagged channels", asked)
	}
	got := map[string]string{}
	for _, r := range m.(Tags).sortedTagRows {
		got[r.Tag] = r.Latest.ID
	}
	if want := map[string]string{"news": "b1", "essays": "q1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("latest per tag = %v, want %v", got, want)
	}
}
