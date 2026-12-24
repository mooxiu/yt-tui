package db

import (
	"context"
	"reflect"
	"testing"

	"github.com/EugeneShtoka/yt-tui/internal/domain"
)

// TestGetChannelLatestAllFollowsChanges: the memoized result must match a fresh
// derivation after every kind of write that can affect it.
func TestGetChannelLatestAllFollowsChanges(t *testing.T) {
	ctx := context.Background()
	d := newTestDB(t)
	save := func(d *DB, ch string, vv ...domain.Video) {
		t.Helper()
		if err := d.SaveChannelVideos(ctx, ch, vv); err != nil {
			t.Fatal(err)
		}
	}
	check := func(step, ch, want string) {
		t.Helper()
		got, err := d.GetChannelLatestAll(ctx)
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if got[ch].ID != want {
			t.Errorf("%s: latest of %s = %q, want %q", step, ch, got[ch].ID, want)
		}
		tx, err := d.sql.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		fresh, err := deriveLatestAll(ctx, tx)
		_ = tx.Rollback()
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, fresh) {
			t.Errorf("%s: cached %+v, derived %+v", step, got, fresh)
		}
		clear(got) // callers own the map; this must not reach the cache
	}

	save(d, "ch1", domain.Video{ID: "a", UploadDate: "20240101"}, domain.Video{ID: "b", UploadDate: "20240102"})
	save(d, "ch2", domain.Video{ID: "x", UploadDate: "20240101"})
	check("first read", "ch1", "b")
	check("unchanged", "ch1", "b")

	save(d, "ch1", domain.Video{ID: "c", UploadDate: "20240103"})
	check("new video", "ch1", "c")

	if err := d.UpdateVideoUploadDate(ctx, "a", "20240110"); err != nil {
		t.Fatal(err)
	}
	check("corrected date", "ch1", "a")

	if err := d.UpsertVideo(ctx, "a", "Renamed", "", "", 1, 1, "20240110", ""); err != nil {
		t.Fatal(err)
	}
	check("changed title", "ch1", "a")

	if err := d.DeleteChannelVideos(ctx, "ch2"); err != nil {
		t.Fatal(err)
	}
	check("deleted channel", "ch2", "")

	// Losing the connection takes the change tracking with it.
	if _, err := d.sql.ExecContext(ctx, `DROP TABLE temp.latest_dirty; DROP TRIGGER temp.latest_dirty_link; DROP TRIGGER temp.latest_dirty_unlink; DROP TRIGGER temp.latest_dirty_video`); err != nil {
		t.Fatal(err)
	}
	save(d, "ch1", domain.Video{ID: "d", UploadDate: "20240201"})
	check("tracking lost", "ch1", "d")
}

// TestGetChannelLatestAllSeesOtherConnections: a second process writes behind the
// back of our triggers.
func TestGetChannelLatestAllSeesOtherConnections(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	open := func() *DB {
		d, err := New(dir, false, 90)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		return d
	}
	ours, theirs := open(), open()
	for _, id := range []string{"a", "b"} {
		if err := theirs.SaveChannelVideos(ctx, "ch1", []domain.Video{{ID: id, UploadDate: "2024010" + id}}); err != nil {
			t.Fatal(err)
		}
		got, err := ours.GetChannelLatestAll(ctx)
		if err != nil || got["ch1"].ID != id {
			t.Errorf("latest = %q (err %v), want %q", got["ch1"].ID, err, id)
		}
	}
}
