CREATE TABLE IF NOT EXISTS playlists (
    id INTEGER PRIMARY KEY,
    owner_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title TEXT NOT NULL CHECK(length(title) BETWEEN 1 AND 120),
    recipient_id INTEGER REFERENCES users(id) ON DELETE SET NULL CHECK(recipient_id <> owner_id),
    group_id INTEGER REFERENCES groups(id) ON DELETE SET NULL,
    CHECK(recipient_id IS NULL OR group_id IS NULL)
);
CREATE INDEX IF NOT EXISTS playlists_owner ON playlists(owner_id);
CREATE INDEX IF NOT EXISTS playlists_recipient ON playlists(recipient_id);
CREATE INDEX IF NOT EXISTS playlists_group ON playlists(group_id);

CREATE TABLE IF NOT EXISTS playlist_items (
    playlist_id INTEGER NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
    recommendation_id INTEGER NOT NULL REFERENCES recommendations(id) ON DELETE CASCADE,
    position INTEGER NOT NULL CHECK(position >= 0),
    PRIMARY KEY(playlist_id, recommendation_id)
);
CREATE INDEX IF NOT EXISTS playlist_items_order ON playlist_items(playlist_id, position);

CREATE TABLE IF NOT EXISTS alternate_links (
    id INTEGER PRIMARY KEY,
    recommendation_id INTEGER NOT NULL REFERENCES recommendations(id) ON DELETE CASCADE,
    url TEXT NOT NULL CHECK(length(url) BETWEEN 1 AND 4096),
    UNIQUE(recommendation_id, url)
);
