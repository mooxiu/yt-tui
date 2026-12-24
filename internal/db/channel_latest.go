package db

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"sync"

	"github.com/EugeneShtoka/yt-tui/internal/domain"
)

// latestCache memoizes GetChannelLatestAll. Deriving every channel's newest video
// ranks the whole channel_videos table — seconds on a large library — while the
// Channels tab asks for it on every poll tick, over the one connection everything
// else waits for. Temporary triggers record which channels were touched since the
// last read, so only those are derived again, whichever code path changed them.
type latestCache struct {
	mu        sync.Mutex
	byChannel map[string]domain.Video // nil until first derived
	// version is PRAGMA data_version at the time byChannel was read: it moves when
	// another connection (a second process) writes, which our triggers cannot see.
	version int64
}

// trackLatestSQL installs the change tracking on the current connection. Trigger
// bodies must name tables unqualified; the temp schema is searched first.
const trackLatestSQL = `
	CREATE TEMP TABLE IF NOT EXISTS latest_dirty (channel_id TEXT PRIMARY KEY);
	CREATE TEMP TRIGGER IF NOT EXISTS latest_dirty_link AFTER INSERT ON main.channel_videos
	WHEN NOT EXISTS (SELECT 1 FROM latest_dirty WHERE channel_id = NEW.channel_id)
	BEGIN
		INSERT INTO latest_dirty VALUES (NEW.channel_id);
	END;
	CREATE TEMP TRIGGER IF NOT EXISTS latest_dirty_unlink AFTER DELETE ON main.channel_videos
	WHEN NOT EXISTS (SELECT 1 FROM latest_dirty WHERE channel_id = OLD.channel_id)
	BEGIN
		INSERT INTO latest_dirty VALUES (OLD.channel_id);
	END;
	CREATE TEMP TRIGGER IF NOT EXISTS latest_dirty_video AFTER UPDATE ON main.videos
	WHEN OLD.title IS NOT NEW.title OR OLD.channel IS NOT NEW.channel
		OR OLD.channel_id IS NOT NEW.channel_id OR OLD.duration IS NOT NEW.duration
		OR OLD.view_count IS NOT NEW.view_count OR OLD.upload_date IS NOT NEW.upload_date
		OR OLD.url IS NOT NEW.url
	BEGIN
		INSERT INTO latest_dirty
			SELECT DISTINCT channel_id FROM channel_videos
			WHERE video_id = NEW.id AND channel_id NOT IN (SELECT channel_id FROM latest_dirty);
	END;
`

// GetChannelLatestAll returns the most recent video per channel derived from channel_videos.
// Same-day uploads are broken deterministically by video id (descending) — a bare
// MAX()+GROUP BY self-join lets SQLite pick an arbitrary row on ties, which made
// channel ordering flicker between refreshes. Only the first call derives every
// channel; see latestCache.
func (d *DB) GetChannelLatestAll(ctx context.Context) (map[string]domain.Video, error) {
	d.latest.mu.Lock()
	defer d.latest.mu.Unlock()

	var (
		byChannel map[string]domain.Video
		version   int64
	)
	err := d.withTx(ctx, "GetChannelLatestAll", func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&version); err != nil {
			return fmt.Errorf("data_version: %w", err)
		}
		// The tracking table lives on the connection, so failing to read it means
		// the tracking has to be (re)installed and nothing cached can be trusted.
		dirty, dirtyErr := queryList(ctx, tx, `SELECT channel_id FROM temp.latest_dirty`, scanString)
		if dirtyErr != nil {
			if _, err := tx.ExecContext(ctx, trackLatestSQL); err != nil {
				return fmt.Errorf("track changes: %w", err)
			}
		}

		var err error
		if dirtyErr != nil || d.latest.byChannel == nil || version != d.latest.version {
			byChannel, err = deriveLatestAll(ctx, tx)
		} else {
			byChannel, err = rederiveLatest(ctx, tx, d.latest.byChannel, dirty)
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM temp.latest_dirty`); err != nil {
			return fmt.Errorf("reset changes: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("GetChannelLatestAll: %w", err)
	}
	d.latest.byChannel, d.latest.version = byChannel, version
	return maps.Clone(byChannel), nil
}

func deriveLatestAll(ctx context.Context, tx *sql.Tx) (map[string]domain.Video, error) {
	return queryMap(ctx, tx, `
		WITH ranked AS (
			SELECT cv.channel_id AS ch_id, v.id, v.title, v.channel, v.channel_id,
			       v.duration, v.view_count, v.upload_date, v.url,
			       ROW_NUMBER() OVER (
			           PARTITION BY cv.channel_id ORDER BY v.upload_date DESC, v.id DESC
			       ) AS rn
			FROM channel_videos cv
			JOIN videos v ON v.id = cv.video_id
		)
		SELECT ch_id, id, title, COALESCE(channel,''), COALESCE(channel_id,''),
		       COALESCE(duration,0), COALESCE(view_count,0),
		       COALESCE(upload_date,''), COALESCE(url,'')
		FROM ranked WHERE rn = 1
	`, func(rows *sql.Rows) (string, domain.Video, error) {
		var chID string
		v, err := scanVideo(rows, &chID)
		return chID, v, err
	})
}

// rederiveLatest returns cached with the dirty channels brought up to date. cached
// itself is left alone: the surrounding transaction may still fail.
func rederiveLatest(ctx context.Context, tx *sql.Tx, cached map[string]domain.Video, dirty []string) (map[string]domain.Video, error) {
	if len(dirty) == 0 {
		return cached, nil
	}
	out := maps.Clone(cached)
	for _, chID := range dirty {
		latest, err := queryList(ctx, tx, `
			SELECT v.id, v.title, COALESCE(v.channel,''), COALESCE(v.channel_id,''),
			       COALESCE(v.duration,0), COALESCE(v.view_count,0),
			       COALESCE(v.upload_date,''), COALESCE(v.url,'')
			FROM channel_videos cv
			JOIN videos v ON v.id = cv.video_id
			WHERE cv.channel_id = ?
			ORDER BY v.upload_date DESC, v.id DESC LIMIT 1
		`, scanVideoRow, chID)
		if err != nil {
			return nil, err
		}
		if len(latest) == 0 {
			delete(out, chID)
			continue
		}
		out[chID] = latest[0]
	}
	return out, nil
}
