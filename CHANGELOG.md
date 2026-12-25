# Changelog

Newest first. One section per day, plain English, what changed and why.

## 2026-12-26

### Fixed
- On gate, the archive worker makes the scheduled dump. The db worker takes
  over local dumps when they are overdue. Both lock the dump directory so
  cleanup cannot remove a dump during compression. Only completed dumps and
  archives appear under their final names.
- Sync requests a fresh B2 upload URL and retries transient failures up to
  three attempts. It checks for a completed upload after an ambiguous error.
  A failed transfer stops remote cleanup for this cycle. One-shot sync
  returns a nonzero exit code on failure.

## 2026-11-22

### Fixed
- The gate archive could carry a dump up to a full interval older than the
  archive itself. `bdb` (dump, every 12h) and `bbackup` (archive, every 12h)
  are separate programs with separate timers, and they only lined up while they
  had been started together. After a restart of one of them the archive at
  00:02 carried the dump of 12:13 the day before, so a restore would have lost
  almost a day instead of "up to 12 hours".
  `backups.dump_before: true` makes the archive worker take a fresh dump of the
  `db` section right before every archive. A failed dump is logged as an error
  and the archive of the files is still made. The old dumps are not touched
  when the new one failed. At start it warns when `db.path` is not inside
  `backups.inputs` (then the dump would not land in the archive at all).

### Added
- `db.keep_last: N` keeps only the N newest dumps (0 = off, works together with
  `retention_days`). The archive size jumped between 13 and 35 MB only because
  of this: a dump is ~8 MB, everything else in the archive is ~100 KB, so the
  size was the number of dumps lying in `/opt/remnawave/backups` at that
  moment (retention by days plus manual restarts). With `keep_last: 1` an
  archive carries exactly one dump. The history stays in the bucket, every
  archive has its own.

## 2026-11-21

### Fixed
- `bsync restore --latest` picked the wrong archive. The list and the newest
  pick went by the Backblaze upload time, and the sync re-uploads a local
  archive that the bucket retention (`backblaze.retention_days`, by upload time)
  already deleted while the local copy (`backups.retention_days`) is still
  there. With 10 days in the bucket and 14 on disk, an archive of day D comes
  back at D+10 with a fresh upload time and sorts above the genuine newest one.
  Real list of a gate: `gazen_2026-11-11_05-24` uploaded 11-21 06:24 sat above
  `gazen_2026-11-21_05-24`. Newest and `--latest` now go by the timestamp in the
  archive name, `--list` shows made and uploaded side by side. The cause is
  fixed in the sync, see the next entries.
- The sync no longer uploads a local file that is already past
  `backblaze.retention_days` (by the timestamp in its name, mtime as a
  fallback). It used to put it back every day after the cleanup deleted it, as
  long as the local copy lived (`backups.retention_days` is longer).
- The bucket cleanup goes by the timestamp in the name, not by the upload time,
  and only deletes files that start with a prefix of this config
  (`backups.prefix`, `db.prefix`). The bucket is shared by gate, ing and nlg,
  and a host used to delete everything older than ITS retention, other hosts'
  archives included. With no prefix configured the old behaviour stays.
- The cleanup never deletes the 3 newest files of a prefix, however old: a host
  that stopped making archives must not lose its last backups to the retention.
- `retention_days` <= 0 now switches the retention off (cleanup and the skip of
  old uploads). It used to mean "delete everything older than now", that is
  the whole bucket, if the value was simply missing from the config.
- The sync walks the bucket page by page. One call returns at most 1000 names,
  the rest was ignored: files beyond it were uploaded again and never cleaned.

### Changed
- `bsync restore --db --yes` now runs `pg_restore --single-transaction`: all or
  nothing, a failure half way rolls the whole restore back instead of leaving a
  database of half old and half new objects.

### Added
- `make upload-gate` (the gate part of `upload`) and `make seed-gate` (only the
  binary on a NEW gate host, no supervisor restart: its programs do not exist
  there until the archive is restored).
- `make seed-ing` and `make seed-nlg`: the same binary-only seeding for a NEW
  ingress or monitoring host.

## 2026-11-20

### Added
- `bsync restore`: list the archives of a Backblaze bucket (`--list`), download
  and unpack one into an empty directory (`--latest` or `--file`, size and sha1
  are checked, the 7z password is hidden in errors) and feed a pg dump to a
  postgres container (`--db`, a dry run `pg_restore --list` unless `--yes`).
  It never overwrites the live system and, unlike `sync`, never creates a
  missing bucket. Until now backups could only be made, never brought back.
