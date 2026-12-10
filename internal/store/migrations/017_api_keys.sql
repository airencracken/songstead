-- API keys. The full key is shown once; only its lookup prefix and SHA-256
-- digest are stored. scopes holds the space-separated scope names the owner
-- chose (apiscope Grant.String()); an empty list is never stored.
CREATE TABLE IF NOT EXISTS api_keys (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    label TEXT NOT NULL CHECK(length(label) BETWEEN 1 AND 64),
    prefix TEXT NOT NULL UNIQUE CHECK(length(prefix)=12),
    key_hash TEXT NOT NULL CHECK(length(key_hash)=64),
    scopes TEXT NOT NULL CHECK(length(scopes) BETWEEN 1 AND 512 AND scopes=trim(scopes)),
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS api_keys_user ON api_keys(user_id, id);
