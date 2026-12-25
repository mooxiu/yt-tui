-- 0003_newest_videos_index — make "the newest videos of a channel" an index lookup.
--
-- Which channel a video is linked to and when it was uploaded live in different
-- tables, so ranking a channel's videos meant visiting every one of them: seconds
-- on a large library, over the one connection everything else waits for. The date
-- is now copied to the link, where an index can cover both. The triggers keep the
-- copy right whichever code path writes, older builds of the app included.
ALTER TABLE channel_videos ADD COLUMN upload_date TEXT NOT NULL DEFAULT '';
UPDATE channel_videos SET upload_date =
    COALESCE((SELECT upload_date FROM videos WHERE id = channel_videos.video_id), '');
CREATE INDEX idx_channel_videos_newest
    ON channel_videos(channel_id, upload_date DESC, video_id DESC);

CREATE TRIGGER channel_videos_copy_date AFTER INSERT ON channel_videos
BEGIN
    UPDATE channel_videos SET upload_date =
        COALESCE((SELECT upload_date FROM videos WHERE id = NEW.video_id), '')
    WHERE channel_id = NEW.channel_id AND video_id = NEW.video_id;
END;
CREATE TRIGGER videos_copy_date AFTER UPDATE OF upload_date ON videos
WHEN OLD.upload_date IS NOT NEW.upload_date
BEGIN
    UPDATE channel_videos SET upload_date = COALESCE(NEW.upload_date, '')
    WHERE video_id = NEW.id;
END;

-- A channel's own listing doesn't repeat the channel on each video, so these were
-- saved without one, which left them out of everything that looks a video's channel
-- up: activity, hide counts, blocking from a video row. SaveChannelVideos now fills
-- it in.
UPDATE videos SET channel_id =
    (SELECT cv.channel_id FROM channel_videos cv WHERE cv.video_id = videos.id)
WHERE COALESCE(channel_id, '') = ''
    AND EXISTS (SELECT 1 FROM channel_videos cv WHERE cv.video_id = videos.id);

-- For the startup removal of members-only videos (deleteMemberVideos).
CREATE INDEX idx_videos_no_views ON videos(id) WHERE view_count = 0;
