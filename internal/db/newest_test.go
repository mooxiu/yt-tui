package db

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/EugeneShtoka/yt-tui/internal/domain"
)

// The upload date copied to channel_videos decides which videos count as a
// channel's newest, so it has to follow every way a date gets in or changes.
func TestNewestVideoFollowsDates(t *testing.T) {
	d := newTestDB(t)
	ctx := context.Background()
	seedSubscribed(t, d, "UC", []domain.Video{vid("a", "20250101"), vid("b", "20250102")})
	wantNewest := func(when, want string) {
		t.Helper()
		latest, err := d.GetChannelLatestAll(ctx)
		if err != nil || latest["UC"].ID != want || latest["UC"].ChannelID != "UC" {
			t.Errorf("%s: latest = %+v (err %v), want %s of UC", when, latest["UC"], err, want)
		}
		d.latest.byChannel = nil // the full derivation has to agree with the update
		if latest, err = d.GetChannelLatestAll(ctx); err != nil || latest["UC"].ID != want {
			t.Errorf("%s, derived anew: latest = %+v (err %v), want %s", when, latest["UC"], err, want)
		}
		videos, err := d.GetChannelVideos(ctx, "UC")
		if err != nil || videos[0].ID != want {
			t.Errorf("%s: channel's first video = %+v (err %v), want %s", when, videos[0], err, want)
		}
		ids, err := d.ThumbnailEligibleIDs(ctx, 1)
		if err != nil || len(ids) != 1 || !ids[want] {
			t.Errorf("%s: newest one = %v (err %v), want %s", when, ids, err, want)
		}
	}
	wantNewest("saved", "b")
	if err := d.UpdateVideoUploadDate(ctx, "a", "20250103"); err != nil {
		t.Fatalf("UpdateVideoUploadDate: %v", err)
	}
	wantNewest("exact date fetched", "a")
	if err := d.SaveChannelVideos(ctx, "UC", []domain.Video{vid("b", "20250104")}); err != nil {
		t.Fatalf("SaveChannelVideos: %v", err)
	}
	wantNewest("saved again", "b")
	if _, err := d.sql.ExecContext(ctx, `DELETE FROM channel_videos WHERE video_id='b'`); err != nil {
		t.Fatal(err)
	}
	wantNewest("unlinked", "a")
}

// A database from before 0003 gets the dates and channel IDs it lacks.
func TestMigrateCopiesDatesAndFillsChannels(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	d, err := New(dir, false, 90)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// Take the schema back to version 2.
	if _, err = d.sql.ExecContext(ctx, `
		DROP TRIGGER channel_videos_copy_date; DROP TRIGGER videos_copy_date;
		DROP INDEX idx_channel_videos_newest; DROP INDEX idx_videos_no_views;
		ALTER TABLE channel_videos DROP COLUMN upload_date;
		INSERT INTO videos (id, title, channel_id, view_count, upload_date) VALUES
			('new', 'N', '', 1, '20990102'), ('older', 'O', '', 1, '20990101'), ('other', 'X', 'elsewhere', 1, NULL);
		INSERT INTO channel_videos (channel_id, video_id) VALUES ('UC', 'new'), ('UC', 'older'), ('UC', 'other');
		PRAGMA user_version = 2;
	`); err != nil {
		t.Fatalf("downgrade: %v", err)
	}
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	if d, err = New(dir, false, 90); err != nil {
		t.Fatalf("New on %s: %v", filepath.Join(dir, "yt-tui.db"), err)
	}
	defer func() { _ = d.Close() }()
	videos, err := d.GetChannelVideos(ctx, "UC")
	if err != nil || len(videos) != 3 {
		t.Fatalf("GetChannelVideos = %+v (err %v), want 3 videos", videos, err)
	}
	for i, want := range []struct{ id, channel string }{{"new", "UC"}, {"older", "UC"}, {"other", "elsewhere"}} {
		if videos[i].ID != want.id || videos[i].ChannelID != want.channel {
			t.Errorf("video %d = %+v, want %+v", i, videos[i], want)
		}
	}
}

// A channel's own listing leaves the channel out of each video.
func TestSaveChannelVideosFillsInChannel(t *testing.T) {
	d := newTestDB(t)
	ctx := context.Background()
	if err := d.SaveChannelVideos(ctx, "UC", []domain.Video{{ID: "v", Title: "T"}, {ID: "w", Title: "T", ChannelID: "own"}}); err != nil {
		t.Fatalf("SaveChannelVideos: %v", err)
	}
	videos, err := d.GetChannelVideos(ctx, "UC")
	got := map[string]string{}
	for _, v := range videos {
		got[v.ID] = v.ChannelID
	}
	if err != nil || got["v"] != "UC" || got["w"] != "own" {
		t.Errorf("channels = %v (err %v), want v:UC w:own", got, err)
	}
}

// Every video is checked for emojis once, and all of them again after the option
// was off for a while.
func TestEmojiCleanupSkipsCheckedVideos(t *testing.T) {
	d := newTestDB(t)
	ctx := context.Background()
	const emoji = "Hi \U0001F600"
	setTitle := func(id string) {
		t.Helper()
		if err := d.UpsertVideo(ctx, id, emoji, "C", "ch", 1, 1, "20990101", "u"); err != nil {
			t.Fatalf("UpsertVideo: %v", err)
		}
	}
	clean := func(enabled bool, id string) bool {
		t.Helper()
		if err := d.cleanNewEmojiTitles(enabled); err != nil {
			t.Fatalf("cleanNewEmojiTitles: %v", err)
		}
		var title string
		if err := d.sql.QueryRowContext(ctx, `SELECT title FROM videos WHERE id=?`, id).Scan(&title); err != nil {
			t.Fatal(err)
		}
		return title != emoji
	}
	setTitle("a")
	if !clean(true, "a") {
		t.Error("first video not cleaned")
	}
	setTitle("b")
	if !clean(true, "b") {
		t.Error("video added since not cleaned")
	}
	setTitle("a") // checked before, so left alone
	if clean(true, "a") {
		t.Error("checked video was gone through again")
	}
	clean(false, "a")
	if !clean(true, "a") {
		t.Error("video not cleaned after the option was off")
	}
}

// The remembered list has to give way to any change, from here or another process,
// and must not be reachable through what a caller does to its copy.
func TestGetAllChannelVideosNoticesChanges(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	d, err := New(dir, false, 90)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	other, err := New(dir, false, 90)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = d.Close(); _ = other.Close() })
	want := func(when string, channels []string, ids ...string) {
		t.Helper()
		for range 2 { // read, then remembered
			videos, err := d.GetAllChannelVideos(ctx, channels)
			var got []string
			for i := range videos {
				got = append(got, videos[i].ID)
				videos[i].ID = "scribbled over"
			}
			if err != nil || !slices.Equal(got, ids) {
				t.Errorf("%s: videos = %v (err %v), want %v", when, got, err, ids)
			}
		}
	}
	save := func(d *DB, ch string, v domain.Video) {
		t.Helper()
		if err := d.SaveChannelVideos(ctx, ch, []domain.Video{v}); err != nil {
			t.Fatalf("SaveChannelVideos: %v", err)
		}
	}
	save(d, "UC", vid("a", "20990101"))
	want("first", []string{"UC"}, "a")
	save(d, "UC", vid("b", "20990102"))
	want("after a save", []string{"UC"}, "b", "a")
	save(other, "UC2", vid("c", "20990103"))
	want("other channels, saved elsewhere", []string{"UC", "UC2"}, "c", "b", "a")
	save(other, "UC", vid("d", "20990104"))
	want("saved elsewhere", []string{"UC", "UC2"}, "d", "c", "b", "a")
	if err := d.UpdateVideoUploadDate(ctx, "a", "20990105"); err != nil {
		t.Fatal(err)
	}
	want("date changed", []string{"UC", "UC2"}, "a", "d", "c", "b")
}
