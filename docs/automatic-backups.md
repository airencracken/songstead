# Automatic backups

The running service makes a verified, compressed backup every 24 hours. You do
not need cron or a timer. The first attempt starts one minute after startup.
Later attempts follow the last successful backup, across restarts. A failed
attempt retries after 15 minutes, except as described under [warnings](#warnings).

Backups go in `backups/` inside the data directory. Each snapshot directory holds
`manifest.json` and `snapshot.tar.zst` when `zstd` is on the service's PATH, or
`snapshot.tar.gz` otherwise. If zstd is installed but fails, the backup fails;
Songstead does not switch to gzip.

## Limits

Set these in `/etc/conf.d/songstead` (OpenRC) or `/etc/songstead/songstead.env`
(systemd), then restart:

```sh
SONGSTEAD_BACKUP_INTERVAL="24h"
SONGSTEAD_BACKUP_KEEP="7"
SONGSTEAD_BACKUP_MAX_BYTES="10737418240"
SONGSTEAD_BACKUP_COPY_MAX_BYTES="5368709120"
```

- Interval: 1 hour to 365 days. `0` turns automatic backups off.
- Copies kept: 1 to 30, default 7.
- Total compressed archives: default 10 GiB.
- One uncompressed snapshot: default 5 GiB.

Rotation keeps the newest snapshot and removes older ones to stay within both
limits. A snapshot too large for the archive limit is rejected and nothing is
deleted. Manual backups and pre-migration snapshots are never rotated. A failed
backup leaves older copies alone. Leave free space for one uncompressed snapshot
and its archive while a backup runs.

Owners see the status, destination, limits, last success, last error and next
attempt in **Admin → Instance settings**. Errors also go to the service log.
Backups do not include service configuration; keep that separately.

## Warnings

If backups stop, owners see a warning on the shelf, with the reason
and the setting to change on **Instance settings**. A single failure
that passes on the next try does not cause one. A full disk or a size limit
does so at once, and is tried again at the next scheduled backup or a minute
after a restart. Setting the interval to `0` turns off backups and the warning.

## Recovery

Copy completed snapshots to another machine. Local copies do not survive a lost
disk, and they contain password hashes and private data.

Test an automatic backup with the Comfylib rehearsal command, or use
Songstead directly with a manual SQLite snapshot:

```sh
comfy-rehearse-restore --app songstead --backup /private/backups/SNAPSHOT
songstead rehearse-restore --input /private/backups/songstead.db
```

Both commands apply migrations to a disposable private copy and check that
the upgraded database can be read. Run as an account that can read the backup.
Use `--scratch-dir` to choose a filesystem with room for the temporary copies.
For permanent recovery, use `songstead restore` with an empty private data
directory. Stop the service before pointing it at the restored directory.
