-- Indexes for read paths measured by the scale test (internal/store/scale_test.go).
-- Recommendations of one music identity: the listening queue, liked songs, the
-- music view's grouping, and the search trigger that runs when metadata arrives.
CREATE INDEX IF NOT EXISTS recommendations_media ON recommendations(media_id, id);
-- One member's songs by listening status: the listening queue.
CREATE INDEX IF NOT EXISTS music_states_listening ON music_states(user_id, listening, media_id);
-- Groups a member belongs to: the group picker and group audiences.
CREATE INDEX IF NOT EXISTS group_members_user ON group_members(user_id, group_id);
-- Recommendations shared with a group: the shelf and group filters.
CREATE INDEX IF NOT EXISTS recommendations_group ON recommendations(group_id, id) WHERE group_id IS NOT NULL;
-- Comments a member wrote: history includes music you talked about.
CREATE INDEX IF NOT EXISTS comments_author ON comments(author_id, recommendation_id);
-- Recommendations by date: the monthly look back and its prompt on Recent.
CREATE INDEX IF NOT EXISTS recommendations_created ON recommendations(created_at, id);
