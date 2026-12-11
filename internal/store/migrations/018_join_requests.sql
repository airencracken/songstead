-- Requests to join (comfylib join). The nonce marks a pending account: set
-- on request, cleared on approval. A pending account can do nothing; every
-- query that treats a user as an active member adds join_nonce IS NULL.
ALTER TABLE users ADD COLUMN join_nonce TEXT
  CHECK (join_nonce IS NULL OR (length(join_nonce) = 32 AND join_nonce NOT GLOB '*[^0-9a-f]*'));
-- The request itself, kept after approval as the record of how the account
-- joined. NULL or empty for a member who did not join by request.
ALTER TABLE users ADD COLUMN join_requested_at INTEGER;
ALTER TABLE users ADD COLUMN join_message TEXT NOT NULL DEFAULT '' CHECK (length(join_message) <= 500);
ALTER TABLE users ADD COLUMN join_via TEXT NOT NULL DEFAULT '';
-- Set on approval: when, and which owner. ON DELETE SET NULL keeps a reused
-- id from ever naming the wrong approver.
ALTER TABLE users ADD COLUMN join_approved_at INTEGER;
ALTER TABLE users ADD COLUMN join_approved_by INTEGER REFERENCES users(id) ON DELETE SET NULL;
CREATE INDEX users_join_pending ON users(join_requested_at) WHERE join_nonce IS NOT NULL;
-- The key that signs waiting tickets. Songstead has no key file, so the
-- migration stores 32 random bytes made by the server.
CREATE TABLE join_ticket_key (
    id INTEGER PRIMARY KEY CHECK(id = 1),
    secret BLOB NOT NULL CHECK(length(secret) = 32)
);
