# API

Songstead has a small read-only API for things like an Overlook widget that
shows what is next in your listening queue. It acts as one member, through an
API key that member creates.

## Connecting Overlook

Overlook needs no copied key. Press Connect in Overlook; Songstead then shows
what Overlook will be able to read and asks for your current password. Allowing
it makes a key with only `read`, named after Overlook's address, and hands it
to Overlook's server. It counts toward your 10 keys. End the connection from
Overlook, or revoke the key in Your settings.

## Keys

Create a key under **Your settings → API keys**. Give it a name you will
recognize, tick what it may do, and enter your current password. A key with
nothing ticked cannot be created, and no permission is granted unless you
tick it. A key acts as you, so creating one asks for your password the way
changing your password does, and wrong passwords count against the same
limit as signing in.

| Permission | Scope | Allows |
| --- | --- | --- |
| Read | `read` | Reading your listening queue: titles, artists, services, links, listening status and order; music friends and groups sent you that you have not dealt with, with their notes; comments written to you; and searching the music, notes and comments you can see. Nothing can be changed. |

A key made by 0.26 or earlier was approved for the queue alone. It goes on
reading the queue and nothing more, and your settings list it as **Read (queue
only)**. Connect again from Overlook, or create a new key, to allow the rest.

Songstead shows the full key once, when it is created, and stores only its
first part and a SHA-256 fingerprint. Revoke a key on the same page; it stops
working at once. Each member can hold up to 10 keys. Suspending a member stops
their keys until the account is restored, and deleting the account deletes
them.

A password reset, through an owner's recovery link or `songstead
set-password`, revokes all of that member's keys in the same step that signs
them out everywhere, because a reset often means someone else had the
password. Changing your own password from Your settings keeps your keys; the
sign-in page then says how many still work and signing in takes you to them,
so you can revoke any you no longer trust.

Send the key in the `Authorization` header:

```sh
curl -H "Authorization: Bearer sgs_..." https://music.example.org/api/v1/queue
```

Keys look like `sgs_` followed by 12 and then 32 lowercase letters or digits,
separated by `_`. Keys are accepted only under `/api/`, and sign-in cookies are
never accepted there. A key in the query string is ignored.

## GET /api/v1/queue

Needs `read`. Returns the key owner's listening queue in queue order, the
same queue they see on the Queue page.

| Parameter | Default | Allowed |
| --- | --- | --- |
| `limit` | 50 | 1 to 100 |
| `offset` | 0 | 0 to 100000 |

Any other parameter, a repeated parameter, or a value that is not a plain
whole number is refused with 400.

```json
{
  "items": [
    {
      "position": 1,
      "title": "Hoppípolla",
      "artist": "Sigur Rós",
      "service": "youtube",
      "service_name": "YouTube",
      "link": "https://www.youtube.com/watch?v=...",
      "status": "saved"
    }
  ],
  "total": 12,
  "offset": 0,
  "limit": 1,
  "next": "/api/v1/queue?limit=1&offset=1"
}
```

- `position` counts from 1 across the whole queue, not the page.
- `service` is one of `youtube`, `spotify`, `apple`, `bandcamp`,
  `soundcloud`, `pandora` or `other`. `service_name` is the name to
  show, or the link's host for `other`.
- `status` is the owner's listening status: `saved` (Listen later) or
  `revisit` (Listen again).
- `artist` may be empty when Songstead does not know it.
- `next` is the path of the next page, or `null` on the last one.
- `items` is an empty list past the end of the queue.

Listening notes, ratings, senders and comments are never included.

## GET /api/v1/for-you

Needs `read`. Lists what other members sent or wrote to the key's owner, newest
first, for Overlook's Today page. `limit` is 1 to 20, 10 without it, and is the
only parameter.

```json
{
  "items": [
    {
      "kind": "song",
      "id": 12,
      "page_id": 12,
      "from": "sam",
      "text": "This one stayed with me.",
      "about": "Hoppípolla – Sigur Rós",
      "at": "2026-12-28T10:15:00Z"
    }
  ],
  "more": false
}
```

| `kind` | What it is | It leaves when the owner |
| --- | --- | --- |
| `song` | Music sent to the owner, or to a group they are in, which `group` then names | gives the song any listening status but unheard, or comments on it |
| `comment` | A comment on music the owner shared | comments after it |
| `answer` | A comment on music sent to the owner alone | comments after it |

- The item is at `/recommendations/PAGE_ID`, and a comment at `#comment-ID` there.
- `text` is the note or comment, one line of at most 280 characters of plain
  text. `about` is the song. Escape both before showing them in a page.
- Songstead keeps no record of which comments a member has read, so a comment
  nobody answers leaves after 7 days. Music leaves after 14 and stays on the shelf.
- A comment hidden by the owner's spoiler preference is not listed.
- Reading the list changes nothing, and senders are not told.
- `more` says that others are waiting.

## GET /api/v1/search

Needs `read`. Finds the music and comments the key's owner would find on the
Search page, newest first, for searching all their apps from Overlook. `q` is 1
to 200 characters, matched as written; `limit` is 1 to 20, 10 without it.

The reply has the shape of `/api/v1/for-you`. `kind` is `song` or `comment`, and
`text` is the passage of the note or comment around the match.

- A comment hidden by the owner's spoiler preference is not found, and neither
  are ratings, likes and notes to self.
- Songstead does not log or keep what you search for. A reverse proxy may write
  addresses, `q` included, to its access log; see that proxy's settings.

## GET /api/v1/shared

Needs `read`. Lists the music shared between two times that the key's owner can
see: what they sent, what was sent to them or their groups, and what was shared
with everyone, newest first. Overlook's Sunday paper asks for one week.
`from` and `until` are times with a UTC offset, such as
`2026-12-20T08:00:00Z`, at most 8 days apart; `until` itself is not included.
`limit` is 1 to 20, 20 without it. Anything else answers 400.

The reply has the shape of `/api/v1/for-you`. `kind` is `song`, `text` is the
sender's note, up to 600 characters on one line, and `artist` is apart from
`about`, the title. Comments, ratings and listening are not in it, and reading
the list changes nothing.

## Responses

Every response has `Cache-Control: no-store`. Results and refusals of a
known route are JSON; a refusal carries an `error` message and, for
authentication, an RFC 6750 challenge. Unknown paths and methods get a plain
text 404 or 405 before any key is checked against a route.

| Situation | Status | `WWW-Authenticate` |
| --- | --- | --- |
| No key | 401 | `Bearer realm="songstead"` |
| A key that is unknown, revoked, malformed or belongs to a suspended member or an unapproved request to join | 401 | `Bearer realm="songstead", error="invalid_token"` |
| A key without the route's permission | 403 | `Bearer realm="songstead", error="insufficient_scope", scope="read"` |
| A key approved for the queue alone, asking for `/api/v1/for-you`, `/api/v1/search` or `/api/v1/shared`; `error` is `approval_needed` | 403 | none |
| Bad `q`, `from`, `until`, `limit`, `offset` or another parameter | 400 | none |
| An unknown path | 404 | none |
| A method other than `GET` or `HEAD` | 405 | none |
