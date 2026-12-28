# How the inbox works

Recommendations are gifts. There are no deadlines, streaks, unread counts, read
receipts, reminders or rankings.

## Shelf, Recent and History

**Shelf** (`/shelf`) holds music friends and groups sent you, in the order it
arrived. Old `/inbox` links still work.

**Recent** shows posts shared with everyone on this instance, newest first. Only
signed-in members can see it. A shared post's music, note and conversation are
visible to all of them. Private sends never appear in Recent, and a shared copy
of the same song never reveals a private send's note or conversation.

**History** holds your direct and group gifts, shared posts you wrote, and
shared music you organized or commented on. Opening a shared post does not add
it.

When sharing, choose everyone here, one friend or a group. Group members can
share with the group and see its music and comments, including music from before
they joined. Removing someone ends their access. Direct sends stay between the
sender and recipient.

If you connect Overlook, its Today page shows you what was sent or written to
you and has not been dealt with. Only you see it, it has no counts, and nobody
is told whether you looked. See the [API](api.md#get-apiv1for-you).

## Browsing

Every list starts in the music view: one card per song, with each
recommendation's sender, note and date underneath. **Filters and display** lets you
view by person, group or each recommendation, and filter by kind, person, group
or listening status. Choose **List** or **Tiles**; both show artwork. Genre and
tag buttons match exact names, ignoring case. Pages keep your filters.

Songstead treats links as the same song when they share a YouTube video ID or
Spotify track, album or artist ID, or when the cleaned-up URLs match. It never
guesses that recordings on different services are the same.

## Your own listening

Listening status (saved, explored, listened, dismissed, unheard, revisit later)
is private and follows the song across recommendations. Personal notes stay
with one recommendation. Posting a recommendation marks it listened for you;
you can change that afterwards.

Use **Add to my queue** to keep a music link for yourself. It starts as Saved,
or Revisit later if you had already marked the music as listened. Its note
and music details are private. Open the music directly from your queue.

**Like song** saves a private like that follows the song across matching links.
**Liked songs** filters your shelf, Recent or History. Likes have no counts and
do not change your listening status.

## Genres, tags and discovery

The sender can add a genre (up to 80 characters) and up to 20 comma-separated
tags (up to 40 characters each), when sharing or later from **Genre & tags**.
Labels follow the recommendation's audience; labels on a private send stay with
that send.

In **Your settings → Discovery preferences**, list genres and tags to hide from
Recent or bring to the top. Hiding wins over favorites. Unlabeled music stays
visible. **Your preferences** applies your preferences; **All music** shows everything.
Preferences never hide anything from your shelf or history.

## Timestamped comments

Comments recognize `m:ss` and `h:mm:ss` times, such as `2:43`. A track has a
recording automatically. For an album, identify the track by its link and title,
optionally with its duration, and choose it when commenting. Use one comment per
album track. A known duration adds a clickable timeline; timestamp links work
without it.

**Your settings → Spoiler preferences** sets one mode for everything. The
**Spoiler settings** disclosure on a recommendation changes the same setting.

- **Show immediately**: all comments appear.
- **Spoiler-free**: a timestamped comment appears once the position you set
  passes its latest timestamp.
- **Hidden**: timestamped comments appear when you choose to reveal them.

Hidden comments are left out of the page entirely. Comments without timestamps
always show. Songstead never tracks playback, and setting a position tells
nobody else anything.

## Witmoot discussions

Depending on the owner's setting, you comment here, in Witmoot, or either.
Posting in Witmoot needs a separate Witmoot account.

**Prepare a Witmoot discussion** opens a review page, then Witmoot's draft
chooser, where you pick a board or topic. The draft carries the title, artist,
music link and a link back here. Friends' notes, group names and your listening
notes stay in Songstead. Sign in to Witmoot first if it asks.

You can paste a recommendation link into any Witmoot message; opening it still
needs Songstead access. Save a discussion link on a recommendation to find it
later. Saved links are private to you, are never fetched, and you can remove
them at any time. Songstead keeps working when Witmoot is down.

## Previews, artwork and pictures

Pasting a YouTube, Spotify or SoundCloud link previews its title, artist and
artwork. You can always edit the details or share without a preview. Artwork is
fetched by the server and cached, so your browser never contacts the music
service for images. Missing artwork shows the jukebox. The optional YouTube
player loads only when you open it.

Profile pictures can be PNG, JPEG or GIF, up to 2 MiB and 512 by 512 pixels,
with up to 64 frames for animated GIFs. Members see them only when signed in.
Turn off animation in Your settings; browsers that prefer reduced motion get the
still version.

Links shared to chat apps show the instance name and jukebox, never a song,
note or person. Music links open in a new tab without sending where you came
from.
