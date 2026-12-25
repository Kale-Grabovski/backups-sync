## Backup postgres dumps to dropbox

```
cp app.example.yaml app.yaml
```

## Gate backup schedule

Keep both Supervisor programs running. With `backups.dump_before: true`,
`db.path` inside the archive inputs and a positive archive interval no longer
than the DB interval, `bbackup` makes the scheduled dump. At the gate's 12h
interval, `bdb` checks once a minute and creates a local dump if the latest
one is missing or older than 12h 1m. It checks the file name, modification
time and custom dump header. A restore test is still needed for integrity.
If the archive worker fails, the fallback covers local dumps only.

The two workers need access to the same dump directory. Run them under the
same user. A failed pre-archive dump still allows the files and previous
dump to be archived. Check the dump timestamp inside the archive.

From this repository, `make upload-gate` deploys and restarts the three gate
workers. This starts a backup cycle. The existing gate config needs no edits.
Confirm the latest archive with `bsync restore --list` after the next sync.

## Restore

Needs `backblaze` (id, key, bucket), `backups.pwd`, `backups.path_7z` and, for
`--db`, the `db` section. Keep the password OUTSIDE the backup it protects.

    bsync restore --list
    bsync restore --latest --to /root/restore    # or --file NAME
    bsync restore --db DUMP                      # dry run: pg_restore --list
    bsync restore --db DUMP --yes                # really restores

Archives unpack into an EMPTY directory, never over the live system.
