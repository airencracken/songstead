# Songstead architecture

Songstead is one static Go binary with SQLite, server-rendered HTML and HTMX.
It follows Witmoot's structure and Imvault's quiet blue look. Sessions,
invitations and recovery links are stored as hashes. Comfylib supplies session
CSRF, password prompts and image normalization.

## Layers

- `internal/media`: URL identity and provider metadata.
- `internal/store`: transactions, migrations and access rules.
- `internal/web`: handlers and templates.

Migrations use SQLite `user_version`, run in one transaction, and refuse a
database from a newer binary.

## Access

Each recommendation keeps its source URL and sender note apart from the shared
music identity. Group access follows current membership. Direct access follows
the sender and recipient. Posts shared with everyone are visible to any active
signed-in account. One visibility check guards reads, writes and thumbnails.
Recent only reads shared posts, so private context never reaches it. A schema
constraint stops a post from being both group-only and shared.

Listening status and song likes belong to the viewer and the music identity.
Personal notes and older ratings stay with their recommendation. None of this
is shown to anyone else.

Genres and tags belong to one recommendation and follow its audience. Only the
sender edits them, along with title, artist and kind corrections. Edits and
deletes check the author inside the write transaction. A post with timestamped
comments keeps its music identity so the timestamps stay attached.

The monthly look back reads recommendations from other members inside one
month, bounded in the member's display time zone, through the same visibility
check. Comment counts apply spoiler rules first. "New artists" compares only
with earlier recommendations the member can see, so a private post to someone
else never changes it. Only the member's own listening state and likes shape
"What you kept".

Discovery preferences filter Recent before pagination. Exclusions win over
favorites. They never change access, the shelf or history.

## API keys

`/api/` is served apart from the pages. The middleware never reads session or
CSRF cookies there; it reads only `Authorization: Bearer`, finds the key by
its prefix, compares the SHA-256 fingerprint in constant time, and refuses
keys of suspended members. Every API route is registered on comfylib's
`apiscope` router with the one scope it needs, so a route without a scope
cannot exist and an unknown path reaches no handler. Scopes are stored as the
grant's text form; a stored list naming a scope this release does not know
makes the key invalid rather than weaker. Keys never authenticate pages, and
the queue endpoint reads the same private queue as the Queue page. Creating
a key needs the member's current password and counts wrong guesses against
the sign-in limit, as a password change does.

`/connect` lets Overlook ask for a key, through comfylib's `connect` provider.
Approving follows the rules of the API keys form: the same password check, the
same limits and the same kind of key. The approval page checks its own form
token and sets its own Content-Security-Policy; `/connect/token` and
`/connect/end` are called by Overlook's server and use no session. A sign-in
that began at an approval page returns to it. Changing or resetting the
password ends an approval that has not become a key yet.

## Comments and timestamps

Recordings are tracks or named album tracks. Comment timestamps point at a
recording and store their position in the original text. Spoiler preferences
filter comments before rendering. Positions are entered by hand; Songstead
tracks no playback. See [how the inbox works](quiet-inbox.md).

## Metadata

YouTube, Spotify and SoundCloud links use bounded oEmbed lookups. DNS answers
are checked and pinned, redirects and proxies are refused, and provider HTML is
ignored. Artwork from allowed hosts is normalized and cached as PNG in SQLite.
Lookups retry in the background and never block saving. Other links are never
fetched.

## Other apps

Comfylib's `reference` package builds Witmoot draft links. Witmoot asks for its
own sign-in, audience and post action. The apps share no database, accounts or
runtime services.

## Exports and backups

An export reads one transaction: recommendations you can see, your own private
state, comments you wrote and your discussion links. Backups use SQLite
`VACUUM INTO`. Restore checks schema, integrity and foreign keys before
installing into an empty private directory.

## Administration

Instance settings are stored as an override and read on each request, so saves
apply at once. Owner checks, invitation use, account changes and the last-owner
rule run inside write transactions. Requests to join use Comfylib's `join`
package: a pending account is a users row with `join_nonce` set, every query
for an active member requires `join_nonce IS NULL`, and a pending account only
ever holds a signed waiting ticket (keyed by a random secret stored in the
database), never a session. A password reset changes the password,
revokes sessions and uses up the link together. Branding uploads normalize both
images before one database update.

There is no engagement scoring, completion tracking, deadlines or reminders.
Instance metrics are aggregate operational totals only.
