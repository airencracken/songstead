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
| Read | `read` | Reading your listening queue: titles, artists, services, links, listening status and order. Nothing can be changed. |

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
| Bad `limit`, `offset` or another parameter | 400 | none |
| An unknown path | 404 | none |
| A method other than `GET` or `HEAD` | 405 | none |
