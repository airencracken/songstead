# Changelog

## 0.28.0

Owners now see a warning when automatic backups have stopped. It appears on
the shelf and says when the last good backup was made.
**Instance settings** explains why and gives the setting to change. Members never see it. One
failure that passes on the next try does not cause a warning.
See [automatic backups](docs/automatic-backups.md).

A backup that is over a size limit or fills the disk now waits for the next
scheduled backup, a day later by default, instead of trying again every 15
minutes. Set `SONGSTEAD_BACKUP_INTERVAL` to `0` to turn off automatic backups and
the warning.

The database is unchanged. This release uses Comfylib 0.22.0.

## 0.27.0

Connect Overlook to Songstead without copying a key. Press Connect in
Overlook, check what it asks to read, and enter your Songstead password. If
you need to sign in first, you come back to that page afterwards. The
connection is listed under API keys in Your settings, where you can revoke it.

Connecting needs HTTPS, or both apps on the same machine. `SONGSTEAD_HOME_HTTP=true`
also allows plain HTTP at private IP addresses, unencrypted, and can list names
and other ranges; it is off by default. See [plain HTTP on a home network](docs/suite.md#plain-http-on-a-home-network).

Forms, sign-in included, now work over plain HTTP at a network address. Browsers
hid the origin that the cross-site check needs.

Overlook's Today page can now show songs friends and groups sent you, with
their notes, and comments written to you. A song leaves Today once you give it
a listening status or comment on it, and a comment once you answer it or after
a week. Looking at Today changes nothing and tells nobody. Programs can read the
same list at [`GET /api/v1/for-you`](docs/api.md#get-apiv1for-you).

Overlook can also search Songstead along with your other apps. It finds what
your Search page finds, and Songstead keeps no record of what you search for.
Programs use [`GET /api/v1/search`](docs/api.md#get-apiv1search).

Overlook's Sunday paper can list the music people shared during the week, with
their notes. It shows what you can see in Songstead, and never who listened.
Programs use [`GET /api/v1/shared`](docs/api.md#get-apiv1shared).

An existing key was approved for your queue alone, so it keeps reading only
that. To allow the rest, connect again from Overlook or create a new key.

This release uses Comfylib 0.21.0. Startup applies
schema 19, which records what each API key was approved for. Back up the data
directory first; older versions cannot open it afterward.

## 0.26.0

Song cards are shorter and put your friend's note right under the song.

On a phone, the header is one row with the name, **Jump to** and **Account**
over a second row of links you swipe. It used to take up to a third of the
screen. Wide screens look the same.

`make demo` starts with an owner account again instead of the setup page, and
builds use Go's usual cache directory rather than `/tmp`.

This release uses Comfylib 0.20.0. Back up the data directory before upgrading.
The database schema is unchanged.

## 0.25.0

Jump straight to your queue, playlists, monthly look back or the music
recommendation form from another connected app. Search for a song from
the same place you search discussions or posts.

Press Ctrl K or Command K to open **Jump to**. With connected apps, type
`@` to browse shortcuts or enter a search and choose its destination.
Typing stays local. Only the app you choose receives the search.

This release uses Comfylib 0.19.0. Back up the data directory before upgrading.

## 0.24.0

- **Requests to join.** "Who can join?" has a new mode, Requests: anyone can
  ask to join at `/join` with a username, a password and a short message to
  the owners, and an owner approves each account. Until then the request can
  do nothing: signing in shows only a page saying it is waiting, with buttons
  to sign out or withdraw it, and it never appears in member lists, groups,
  playlists, recommendations or a look back, nor works with an API key.
  Invitation links still make an account at once in every mode but Closed.
- Owners find waiting requests at the top of Accounts, with Approve and
  Decline, and a count beside Admin and the Accounts tab on every page.
  Approved accounts are ordinary members, and their entry says who approved
  them and when, with their message. Declined and withdrawn requests are
  deleted, and requests nobody answers are deleted after 30 days. Songstead
  sends no email about requests.
- Owners can change how many requests may wait at once (default 50) and how
  many one visitor may send an hour (default 5) on the settings page.

### For owners and operators

- Back up the stopped data directory before upgrading and keep it for a
  downgrade. Startup applies schema 18, which adds the request columns to the
  accounts table and a table holding a random key that signs the waiting
  page's cookie. It runs once on first start; an older binary cannot open the
  upgraded database.
- Requests stay off after the upgrade: the mode you had is kept, and an
  owner must choose Requests to turn them on. No service setting changes.
- `songstead list-users` shows waiting requests in their own section after
  the accounts; `set-role` and `set-password` leave them out. Backups and `songstead rehearse-restore` include waiting
  requests; restoring an older backup brings back the requests it held.
- This release uses Comfylib 0.18.0 and the ComfySSO module 0.1.1, and its binaries are built with Go 1.27.5.

## 0.23.1

0.23.0 was tagged but never published, so 0.23.1 is the first release of this series and contains everything listed under 0.23.0. Its binaries are built with Go 1.27.5, which fixes standard library vulnerabilities GO-2026-7037, GO-2026-7038, GO-2026-7039, GO-2026-7049, GO-2026-7051 and GO-2026-7052. Follow the upgrade notes under 0.23.0.

This release uses Comfylib 0.15.1.

## 0.23.0

- **Look back** shows a month of music friends shared with you: the most
  talked about, what you kept, artists new to you, and everything else. Choose
  an earlier month or one audience (shared with everyone, sent to you, or a
  group). Recent offers last month's look back during the first week of a
  month. Months follow your display time zone, and nobody else's listening
  status, notes or likes are shown or used.
- **API keys.** Under Your settings, create a key that can read your listening
  queue, for an Overlook widget or similar. Keys hold only the permissions you
  tick, starting with Read; a key with none cannot be created, and creating
  one asks for your current password. The full key is shown once and only a
  fingerprint is stored. `GET /api/v1/queue` returns your queue in order with
  title, artist, service, link, listening status and position, a page at a
  time. Each member can hold up to 10 keys. See [the API](docs/api.md).
- A password reset, through an owner's recovery link or
  `songstead set-password`, revokes all of the member's API keys. Changing
  your own password keeps them, and the sign-in page says how many still work
  and takes you to them so you can revoke any you no longer trust.
- Recent, your shelf, history, liked songs and the listening queue stay quick
  on large instances. Opening Recent with 20,000 recommendations went from
  about 115 ms to under 20 ms in the new scale test (`make test-scale`).
- Moving a song in a long listening queue saves only the songs that moved.
- Sharing links from SoundCloud, Spotify, Bandcamp, Apple Music and YouTube no
  longer turn one song into several when the share button adds tracking
  parameters such as `si=` or `utm_source=`. Existing links are matched up
  where that is safe; songs already saved twice stay as they are.
- Saving a group with an unknown or suspended member is refused with a clear
  error instead of a server error.

### For owners and operators

- Back up the stopped data directory before upgrading and keep it for a
  downgrade. Startup applies schema 16, which adds indexes for the pages
  above and re-keys existing shared links, and schema 17, which adds the API
  key table. Both run once on first start; an older binary cannot open the
  upgraded database.
- No settings change. The API is served under `/api/` by the same listener
  as the pages, so a reverse proxy that forwards all paths needs no change.
  It takes keys only from the `Authorization` header and never accepts
  sign-in cookies.
- Backups and `songstead rehearse-restore` include API key fingerprints.
  Restoring an older backup brings back the keys it held, including any
  revoked since, so revoke them again after a restore.
- Suspending a member stops their keys until the account is restored.
- Continuous integration runs the main checks and the mutation tests as
  parallel jobs, and the store and web tests run in parallel, which roughly
  halves the time of the race tests. `make check` still runs everything
  locally, and `make test-mutation-shard MUTATION_SHARD=I/N` runs one part of
  the mutation tests.
- This release uses Comfylib 0.15.0 and go-jose 4.1.6. The go-jose update
  fixes crashes and excessive memory use from malformed ComfySSO sign-in
  tokens and keys (GO-2026-6810, GO-2026-6812 and GO-2026-6813).

## 0.22.1

Create private playlists, drag tracks into order, and share a playlist with a friend or group. Listeners can open tracks they already have permission to see and append the playlist to their queue. Music recommendations can include alternate links to the same recording.

Run `songstead rehearse-restore` to check a backup through the restore and upgrade process. Back up your data directory before upgrading to schema 15.

This release uses Comfylib 0.13.0.

## 0.21.0

Move a track to the top from anywhere in the listening queue, including search results.

The queue highlights what is up next. Mark a track listened to move ahead and keep your notes, rating, and like in History.

## 0.20.2

Invitations use the shared Comfyware lifetime rules. The default is seven days, and a blank expiry or zero means no expiry.

This release uses Comfylib 0.12.0.

## 0.20.0

Add a recommendation directly to your private Listening queue, move it back to your shelf, or reorder it. Existing queue entries and their order are preserved.

Optional ComfySSO sign-in can link an existing Songstead account through the browser. This release uses Comfylib 0.11.0 and keeps the existing database schema.

## 0.19.3

Return to the item you opened from your shelf, Recent, Search, listening history, or the Listening queue. Recent comments link back to the original comment in the list.

This release uses Comfylib 0.10.0 and keeps the existing database schema.

## 0.19.1

Open **Listening queue** to reorder songs marked **Saved** or **Revisit** and download their links in order. The queue is private and follows your access to the original recommendations.

Back up your data before upgrading. Songstead adds database schema 14 for queue order.

## 0.18.1

- Optional authenticator-app sign-in is available on the account page after
  the operator sets `SONGSTEAD_TOTP_KEY`. Members can enroll, save recovery
  codes, and choose whether to use the feature.
- An enrolled account needs an authenticator or recovery code after password
  or community sign-in. Enabling it signs out the account's other sessions.

Back up the data directory before upgrading. This release adds a database
migration for encrypted authenticator secrets and sign-in challenges.

## 0.17.3

- Recommendations link back to the originating shelf, Recent, history, or search view with its filters intact.
- The Filters and display disclosure groups secondary controls. The Recent view identifies member-selected discovery settings as Your preferences.
- Uses Comfylib 0.7.3. No database migration is needed.

## 0.17.1

- Color palettes change colors without changing Songstead's fonts or heading weights.
- Uses Comfylib 0.7.2. No database migration is needed.

## 0.17.0

- A calmer shelf and recommendation page: shorter explanations, one link for
  each place, spoiler settings tucked away, and pages that keep every filter.
- Pick System, Light or Dark and a color palette from the Account menu. Owners
  choose the site palette under **Site colors**: Sage (the default) or Slate.
- Errors now show a plain page inside Songstead instead of bare text.
- Password and upload messages say what to change ("Use a shorter password.",
  "up to 2 MiB").
- Invitation and recovery links get a Copy link button.

### For owners and operators

- **Admin → Metrics** shows site health only: requests, error rate, response
  times per route, data served, failed sign-ins, refused attempts and rejected
  links. Songstead no longer records who signs in or which recommendations
  people open.
- Schema 12 deletes the per-account sign-in and per-recommendation view records
  kept by 0.15 and 0.16. Back up the stopped data directory before upgrading and
  keep it for a downgrade.
- A failed automatic backup shows a short notice on the dashboard; the details
  stay in the server log.
- Uses Comfylib 0.7.1 for metrics, palettes, theme script, error pages, the
  password rule and copy buttons. `make check` also runs `check-docs`.

## 0.16.0

- Choose your timezone under **Times and dates** in Your settings. UTC is the
  default. **Use this device's timezone** fills the field when JavaScript is on;
  saving is always your choice. Dates on the admin dashboard follow it; reporting
  days stay in UTC.
- Uses Comfylib 0.6.0. Startup adds a small table for the preference. Back up
  the stopped data directory before upgrading and keep it for a downgrade.

## 0.15.0

- Owners see a shared metrics dashboard with daily sign-ins and views, recent
  sign-ins by account and the most viewed recommendations for the past week. (Removed after 0.16.0; schema
  12 deletes these records.)
- Uses Comfylib 0.5.0. Back up before upgrading.

## 0.14.0

- Owners see instance totals, storage, recent activity, backup status and
  configured connections under **Admin → Metrics**. The pages work without
  JavaScript.
- Uses Comfylib 0.4.0 for rate limits and release tooling. No database migration.

## 0.13.2

- Import the suite helpers directly from published Comfylib 0.3.0 and use its
  embedded styles and browser controls.
- Replace the local OpenID Connect protocol adapter with the separately versioned
  Comfylib OIDC module 0.1.0. Existing local session and permission hooks remain
  application-owned.

This maintenance release adds no application database migration or new default
integration. Back up your data before upgrading. When upgrading from older
versions, follow the earlier release notes for any migrations you have not run.

## 0.13.1

- Forward optional app navigation and community sign-in settings through OpenRC
  and Docker Compose. Native templates document disabled defaults.

## 0.13.0

- Add an optional Apps menu and consistent keyboard, focus and account controls.
- Add explicitly linked community sign-in using OpenID Connect, state, nonce and
  PKCE. Existing local accounts and passwords remain available; accounts are never
  created or linked by matching email addresses. Configure this only when wanted.
- Use published Comfylib v0.2.0 and require Go 1.26.11 or newer for source builds.
- Upgrade golang.org/x/crypto to v0.59.0 and scan the actual release executables
  for vulnerable dependencies before publication.

- Add comfortable and compact spacing, simplified navigation, Music details
  disclosures, and a More filters section, preserving edits and no-JavaScript use.
- Add a trigram search index for selective music searches while preserving exact
  matching, Unicode folding, audience checks, and the common-query fallback.
- Return from deliberately posted Witmoot discussions to an explicit link-saving
  confirmation page. Posting never changes the recommendation audience.

Read [Suite integration](docs/suite.md) for configuration and security boundaries.
Back up the stopped data directory before upgrading. Shared sign-in creates an
additive identity-binding table when configured. Keep the pre-upgrade backup
for a downgrade.

This release applies schema 11 (`011_search_index.sql`) at startup. Allow time
for the initial search index build on large libraries. Account export format 6
and existing song likes, listening history, comments and audiences are preserved.

## 0.12.1

- Standardize shipped service configs and documented environment examples on
  `KEY="value"`, including numbers, booleans, and empty values.
- Identify the service manager and installed config path in every template.
- Pass ordinary backup override assignments to the OpenRC service process.

Existing configuration values remain supported and local files are preserved.
No database migration is introduced.

## 0.12.0

- Add browser first-owner setup through `songstead setup`, with a private host key,
  confirmed passwords, and setup closing once an owner exists.
- Align `create-owner` and `set-password` across Comfyware: hidden confirmed input
  by default, plus `--password-prompt`, `--password-stdin`, `--password-file`,
  and `--data-dir`. Password changes end earlier signed-in sessions.
- Use published Comfylib v0.1.8 and retain existing account command aliases.

## 0.11.3

- Use published Comfylib v0.1.7 for invitation/account styles and availability.
- Wrap long backup directory names on mobile settings pages.
- Preserve schema 10 and account export format 6.

## 0.11.2

- Align invitation and account screens with Imvault and Witmoot.
- Remove decorative eyebrow labels and retain sharing context as ordinary text.
- Show invitation availability and preserve drafts after validation errors.
- Preserve schema 10 and account export format 6.

## 0.11.1

- Publish tested amd64 and arm64 images to GitHub Container Registry.
- Add a non-root container, hardened Compose setup, and upgrade/restore guide.
- Preserve schema 10 and account export format 6.

## 0.11.0

- Let authors edit a post's music link, title, artist, kind, note, genre and tags,
  with corrections scoped to that post and its existing audience.
- Add author-only post deletion with a confirmation page. Other recommendations
  and private music likes and listening history remain intact.
- Recognize YouTube album playlists and fetch playlist titles and artwork.
  Retry missing previews on upgrade, including previously unsupported playlists.
- Apply schema 10 for per-post music corrections; preserve older backups.

## 0.10.0

- Add private song likes and a Liked songs filter across URL duplicates.
- Group Recent by music by default, keeping each recommendation's sender, date,
  note and conversation within its audience. Each recommendation remains an option.
- Migrate existing private feedback with schema 9 and include song likes in
  account export format 6. Cross-provider matching remains unchanged.

## 0.9.1

- Mark music as listened for the sender when posting a recommendation to any audience.
  Preserve other people's listening status and existing ratings and personal notes.

## 0.9.0

Daily compressed automatic backups with bounded retention and owner-only status.
See [automatic backups](docs/automatic-backups.md). No new schema migration.

## 0.8.0

- Add signed-in search for music titles, artists, genres, tags and shared messages.
- Search authorized conversations, including private sends and groups, with spoiler rules applied before pagination.
- Match literal substrings with Unicode-aware case mapping; exclude personal listening notes and ratings.
- Include thumbnails, stable older-result links and native browser forms.
- Preserve schema 8 and Comfylib 0.1.5.


## 0.7.0

- Add members-only profile pages, linked from recommendation senders and comment authors.
- Let members optionally save a name, a plain-text bio and five labeled HTTP/HTTPS links in Your settings.
- Keep credentials, private listening feedback and viewer preferences off profile pages.
- Preserve drafts on validation errors and confirm successful saves; clearing all fields is supported.
- Validate shared profile fields through Comfylib 0.1.5, without fetching external links.
- Apply schema 8 and include only the exporting member’s profile details in account export format 5.


## 0.6.0

- Add Recent → Comments for chronological reactions on music shared with everyone.
- Include author avatars, artwork and links to the exact conversation comment.
- Apply saved annotation preferences and indicated positions before pagination;
  hidden comments never enter feed HTML or consume page space.
- Keep private sends, group conversations and personal listening feedback out.
- Use stable comment cursors so new activity does not repeat older pages.
- Retain existing local comments in Witmoot mode and keep schema 7, export format 4
  and Comfylib 0.1.4.

## 0.5.0

- Add an owner setting for Songstead, Witmoot or Both discussion locations.
- Keep local participation available without a Witmoot account in Songstead
  and Both; explain separate accounts and invitations before Witmoot posting.
- Enforce local commenting policy transactionally, disable unused handoff routes,
  and keep existing comments, annotation controls and personal bookmarks readable.
- Preserve older configured connections as Both and local-only instances as
  Songstead. Validate modes and connection addresses without partial settings writes.
- Retain schema 7, private feedback, Comfylib 0.1.4 and browser draft handoffs;
  no API key, account creation or automatic cross-app posting is introduced.

## 0.4.1

- Show compact cached thumbnails and artwork fallbacks in List, including Shelf
  and History. Refresh pending artwork in both List and Tiles.
- Separate view/discovery switches, genre/tag pickers and advanced filters into
  clear rows. Apply secondary filters together without losing current choices.
- Rename Account to Your settings and add shortcuts to profile, animation,
  spoiler, discovery, password and data preferences.
- Keep schema 7 and the existing Comfylib 0.1.4 dependency.

## 0.4.0

- Preview titles, artists and thumbnails when pasting supported music links.
- Refresh pending artwork locally, retry failed previews, and fetch YouTube
  thumbnails independently of its metadata endpoint.
- Switch Chips/Tiles immediately; use compact genre/tag pickers and tuck secondary
  dropdowns into More filters. Preserve active filters across layout switches.
- Open external music links in a new tab. Fix YouTube error 153 by sending an
  origin-only referrer to the optional player.
- Upload PNG, JPEG or animated GIF profile pictures. Add an account setting to
  disable animation; browser reduced-motion preferences always choose stills.
- Use Comfylib 0.1.4 for bounded, re-encoded profile images.
- Add generic public sharing cards without exposing private recommendation data.
- Migrate to schema 7 and export format 4; retry existing missing artwork.


## 0.2.1

- Disable terminal echo before displaying either password prompt using Comfylib 0.1.3.

## 0.2.0

- Add owner administration for persistent identity, joining policy and Witmoot URLs.
- Add expiring, use-limited invitation links with delegated permission, attribution and revocation.
- Add account roles and suspension with transactional last-active-owner protection.
- Add single-use one-hour recovery links and current-password account changes, with session revocation.
- Add configurable welcome text, house rules, contact, source link, version display and normalized mascot/favicon uploads.
- Add explicit local `set-role` for upgrading an existing member to owner.
- Share password confirmation, image normalization and the mutation engine through Comfylib 0.1.2.
- Preserve schema 3/4 backups, existing accounts and sessions, and all music privacy boundaries.

## 0.1.2

- Add transparent jukebox favicons matching the Imvault and Witmoot icon sizes.
- Add local owner provisioning, account role listings, and hidden, confirmed password prompts.
- Read installed OpenRC/systemd data directories for account and backup commands, and preserve service account ownership when invoked as root.
- Add command-specific flags and help. Reject duplicate owner accounts without changing their passwords, roles, or sessions.
- Preserve existing member accounts and schema 3 backups during the owner-role upgrade. Account commands require the updated server to migrate an existing database first.

## 0.1.1

- Add `songstead sandbox` and `sandbox --check` using Comfylib's Bubblewrap service policy.
- Add OpenRC opt-in configuration and a systemd drop-in. Sandbox failures stop startup.
- Keep only the private data directory writable on the host, strip unrelated inherited settings, and disable nested user namespaces.

## 0.1.0

First Songstead release: a signed-in Recent tab for music shared with everyone
here, an explicit audience selector, private recommendations from friends and groups,
views by music, person, group and recommendation, shared personal organization
for duplicate music, timestamped comments tied to recordings, annotation
preferences with manual listening positions, and explicit Witmoot draft handoffs.

Go, SQLite and HTMX; local accounts, static Linux binaries, backups, restore,
account exports, OpenRC/systemd configuration and a friendly jukebox mascot.
AGPL-3.0-or-later. No playback telemetry, deadlines, read receipts or reminders.

Uses published Comfylib v0.1.1 with verified module checksums.
