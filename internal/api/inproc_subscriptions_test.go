package api_test

import (
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/EugeneShtoka/yt-tui/internal/backend/service"
	"github.com/EugeneShtoka/yt-tui/internal/db"
	"github.com/EugeneShtoka/yt-tui/internal/domain"
)

// These run against a real database: what a sync does to the stored list is
// decided by the service and the SQL together, and each looked right on its own.

type fakeYTAccount struct {
	service.ChannelSource
	ids          []string
	fetchErr     error
	duringFetch  func()
	unsubscribed []string
}

func (a *fakeYTAccount) SubscribedChannels(context.Context) ([]domain.Channel, error) {
	var out []domain.Channel
	for _, id := range a.ids {
		out = append(out, domain.Channel{ID: id, Name: id})
	}
	if a.duringFetch != nil {
		a.duringFetch()
	}
	return out, a.fetchErr
}
func (a *fakeYTAccount) Subscribe(context.Context, string) error { return nil }
func (a *fakeYTAccount) Unsubscribe(_ context.Context, id string) error {
	a.unsubscribed = append(a.unsubscribed, id)
	return nil
}

func newSubsService(t *testing.T, account *fakeYTAccount) (*service.ChannelService, *db.DB) {
	t.Helper()
	d, err := db.New(t.TempDir(), false, 90)
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	s := service.NewChannelService(d, account)
	s.SetYTAPI(account)
	return s, d
}

func mustSync(t *testing.T, s *service.ChannelService) {
	t.Helper()
	if _, err := s.SubscribedChannels(context.Background()); err != nil {
		t.Fatalf("SubscribedChannels: %v", err)
	}
}

func wantStates(t *testing.T, d *db.DB, want map[string]domain.SubscriptionState) {
	t.Helper()
	chs, err := d.AllChannels(context.Background())
	if err != nil {
		t.Fatalf("AllChannels: %v", err)
	}
	got := map[string]domain.SubscriptionState{}
	for i := range chs {
		got[chs[i].ID] = chs[i].State
	}
	if !maps.Equal(got, want) {
		t.Errorf("stored states = %v, want %v", got, want)
	}
}

func TestSyncFollowsYouTubeAndKeepsLocal(t *testing.T) {
	ctx := context.Background()
	account := &fakeYTAccount{ids: []string{"keep", "gone", "gone-tagged"}}
	s, d := newSubsService(t, account)
	if err := s.Subscribe(ctx, domain.Channel{ID: "local", Name: "local", IsLocal: true}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	mustSync(t, s)
	if err := d.SetChannelTags(ctx, "gone-tagged", []string{"music"}); err != nil {
		t.Fatalf("SetChannelTags: %v", err)
	}
	wantStates(t, d, map[string]domain.SubscriptionState{
		"local": domain.SubLocal, "keep": domain.SubYT, "gone": domain.SubYT, "gone-tagged": domain.SubYT,
	})

	account.ids = []string{"keep", "new"}
	mustSync(t, s)
	after := map[string]domain.SubscriptionState{
		"local": domain.SubLocal, "keep": domain.SubYT, "new": domain.SubYT, "gone-tagged": domain.SubNone,
	}
	wantStates(t, d, after)

	// Neither a failed fetch nor an empty one says anything about subscriptions.
	account.ids, account.fetchErr = []string{"new"}, errors.New("cut short")
	if _, err := s.SubscribedChannels(ctx); err == nil {
		t.Error("a failed fetch should be reported")
	}
	account.ids, account.fetchErr = nil, nil
	mustSync(t, s)
	wantStates(t, d, after)
}

func TestUnsubscribeRemovesStoredSubscription(t *testing.T) {
	ctx := context.Background()
	account := &fakeYTAccount{ids: []string{"yt", "yt-tagged"}}
	s, d := newSubsService(t, account)
	mustSync(t, s)
	if err := s.Subscribe(ctx, domain.Channel{ID: "local", IsLocal: true}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if err := d.SetChannelTags(ctx, "yt-tagged", []string{"music"}); err != nil {
		t.Fatalf("SetChannelTags: %v", err)
	}
	if err := d.SetChannelFetchOffset(ctx, "yt-tagged", domain.FetchOffsetComplete); err != nil {
		t.Fatalf("SetChannelFetchOffset: %v", err)
	}

	// From a video row the channel comes without its state, hence not IsLocal.
	for _, id := range []string{"yt", "yt-tagged", "local"} {
		if err := s.Unsubscribe(ctx, domain.Channel{ID: id}); err != nil {
			t.Fatalf("Unsubscribe %s: %v", id, err)
		}
	}
	wantStates(t, d, map[string]domain.SubscriptionState{"yt-tagged": domain.SubNone})
	if len(account.unsubscribed) != 2 {
		t.Errorf("YouTube was asked to unsubscribe %v, want the two YouTube channels", account.unsubscribed)
	}
	chs, _ := d.AllChannels(ctx)
	if len(chs) == 1 && (chs[0].FullyCrawled() || len(chs[0].Tags) != 1) {
		t.Errorf("kept row = %+v, want its tag kept and its videos due a new crawl", chs[0])
	}
}

// A list fetched before the user changed a subscription must not undo the change.
func TestSyncDoesNotRevertConcurrentEdits(t *testing.T) {
	ctx := context.Background()
	account := &fakeYTAccount{ids: []string{"a", "b"}}
	s, d := newSubsService(t, account)
	mustSync(t, s)

	account.duringFetch = func() {
		if err := s.Unsubscribe(ctx, domain.Channel{ID: "b"}); err != nil {
			t.Errorf("Unsubscribe: %v", err)
		}
		if err := s.Subscribe(ctx, domain.Channel{ID: "c", State: domain.SubYT}); err != nil {
			t.Errorf("Subscribe: %v", err)
		}
	}
	mustSync(t, s)
	wantStates(t, d, map[string]domain.SubscriptionState{"a": domain.SubYT, "c": domain.SubYT})
}
