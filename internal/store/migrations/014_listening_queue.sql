CREATE TABLE IF NOT EXISTS music_queue_order (
    media_id INTEGER NOT NULL,
    user_id INTEGER NOT NULL,
    position INTEGER NOT NULL CHECK(position >= 0),
    PRIMARY KEY(media_id,user_id),
    FOREIGN KEY(media_id,user_id) REFERENCES music_states(media_id,user_id) ON DELETE CASCADE
);

CREATE TRIGGER IF NOT EXISTS clear_finished_queue_position AFTER UPDATE OF listening ON music_states
WHEN NEW.listening NOT IN ('saved','revisit')
BEGIN
    DELETE FROM music_queue_order WHERE user_id=NEW.user_id AND media_id=NEW.media_id;
END;
