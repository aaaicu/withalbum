# Changelog / 변경 기록

## [Unreleased]

## [0.1.0-alpha.44] — 2027-01-01 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.44.md](docs/releases/v0.1.0-alpha.44.md)

### Added (M145)
- **An account made by signing up with Google or Apple can set a password** (`POST /me/password` with a fresh ID token of its linked identity, feature `first_password`). Without one it could not confirm what the dashboard asks the password for: the mail account, the administrator's e-mail, two-step sign-in, deleting a user. The dashboard says so and points to the app. Nothing else changes: devices stay signed in and the Google/Apple sign-in keeps working.

## [0.1.0-alpha.43] — 2026-12-29 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.43.md](docs/releases/v0.1.0-alpha.43.md)

### Added (M144)
- **Copy photos and folders into another folder of the same album** (`POST /folders/{id}/transfer` with `mode: copy` and this album as the target, feature `folder_copy`). The original is still stored once. The copy keeps who added the photo and when, and stays hidden or blurred. Tidying up (`photo-groups`) does not propose to delete copies in other folders.

### Changed
- A deleted photo can be restored while a copy of it is in another folder of the album; `asset_conflict` now means that the place it returns to holds it.

## [0.1.0-alpha.42] — 2026-12-27 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.42.md](docs/releases/v0.1.0-alpha.42.md)

### Fixed (another pose is no copy; M138)
- **The server compares the photos themselves to find copies and similar shots** (`GET /folders/{id}/photo-groups`, feature `photo_groups`). The apps grouped by the 64-bit visual hash alone and called two poses in front of the same background "copies that differ only in size or compression": of 130 photos they proposed to delete in 20 public camera rolls, 81 were other photos. Now a copy has to match in every part of the picture, and two files in which the camera wrote different times are never copies of each other. In the same camera rolls 582 of 600 messenger-like copies are found and none is taken for a copy of another photo.
- Similar photos are shots taken within 30 seconds that show the same scene. A photo joins a group only when it looks like at least half of it, so there are no more chains of photos of which the first and the last have nothing in common.
- Videos take no part (they were compared by their first picture).
- After the update the server compares the photos of every album once, in the background: about 20 ms for each photo with a neighbour in time (a few minutes for tens of thousands of photos).

### Changed (automatic classification; M139)
- **The classifier only gives a name it is sure of.** It always gave the closest of 44 names, so every photo ended up somewhere; in public camera rolls four of ten names were wrong (guitars and walls under "cat"). The new one (SigLIP 2, Apache-2.0, `classifier/README.md`) scores each of 35 names on its own and gives none to most photos. In the same camera rolls 2% of the names it gives are clearly wrong and 9% doubtful.
- **Rebuild the classifier image when you update** (`docker compose --profile ai build --pull classifier`, some 370 MB to download): the tags of the old image are removed and not used any more, and every photo is analyzed again in the background. From now on the server notices a new model by itself. Your own corrections stay.
- `GET /me/tags`: `analysis.available` is false when the classifier does not answer (apps said "analyzing" for ever when the container was not running); `analysis.outdated` tells of an old image.

### Added
- `POST /folders/{id}/trash` and `.../trash/restore`: up to 500 photos to the trash and back in one request (feature `batch_trash`).

## [0.1.0-alpha.41] — 2026-12-26 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.41.md](docs/releases/v0.1.0-alpha.41.md)

### Fixed (RAW photos had no preview; M134)
- **A DNG (iPhone ProRAW, Galaxy Expert RAW) is a photo with a preview now.** The server did not know the format: it kept the original, but the app showed an empty tile. The preview is the JPEG the phone puts into the file, so it needs no extra tool; NEF, CR2, ARW and other TIFF-based files get theirs the same way. A RAW without a JPEG inside (some camera apps, Galaxy phones before 2020) gets one where the server has `sips` (a Mac without Docker); in Docker it stays without a preview. The originals are never changed.
- **DNG files uploaded before get their preview at the first start**, in the background; nothing has to be uploaded again. Their size is shown right too (it was the thumbnail's for some).
- A DNG is served as `image/x-adobe-dng` instead of `application/octet-stream`, so an Android phone can take it into its gallery.

## [0.1.0-alpha.40] — 2026-12-26 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.40.md](docs/releases/v0.1.0-alpha.40.md)

### Changed (backups: smaller, faster, and without photos you deleted; M133)
- **A photo deleted for good now leaves the backup too**, together with the last snapshot that holds it: with a daily backup that keeps 14, about 14 days after it left the trash. After that it cannot be brought back. Before, its original stayed in the backup's `pool/` for ever. Keep every snapshot ("모두 남김", `-keep 0`) to keep every photo. The first backup after the update also removes the originals of photos deleted long ago. Nothing is removed while a snapshot in the folder cannot be read, and never by a backup that failed.
- Snapshots of **another library** in the same backup folder (a server set up anew on the disk of the old one) are no longer counted or removed by `-keep`: they may be the only copy left. Remove them by hand when you do not need them.
- **Snapshots hold the grid thumbnails instead of the full-screen previews** (some 2 GB instead of 17-20 GB for 35,000 photos), and an unchanged thumbnail is not read again: a daily backup used to read every preview on both disks. After a restore the album lists are there at once; the server makes the full-screen previews again in the background (a few hours for 35,000 photos), and at once for a photo someone opens. The old previews leave the backup folder with the last old snapshot.
- The snapshot format is 2: **v0.1.0-alpha.39 and earlier cannot restore a snapshot made by this version** (they say "unsupported format 2"). Older snapshots are restored as before.
- The dashboard proposes to keep 14 snapshots; before, a folder typed on the server's own computer kept all of them. What you have set stays.

### Changed
- Lists of photos, changes, comments and tags are sent compressed (gzip) to clients that ask for it, as the app does: a photo list takes about a sixth of the bytes (35,000 photos: 3 to 5 MB instead of 20 to 27 MB). Replies with tokens, codes or invite links are never compressed.
- Large previews (3072 px) nobody opened for a month and the 1024 px previews of older apps after a week are removed; before, they only went when their caches were full (4 and 2 GiB).
- Docker: each container keeps at most 30 MB of logs, and `docs/DOCKER.md` says how to remove the images and build leftovers that updates leave behind.

## [0.1.0-alpha.39] — 2026-12-25 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.39.md](docs/releases/v0.1.0-alpha.39.md)

### Security (pre-release audit, M129)
- **Docker: only the backup disk is mounted.** `compose.yaml` mounted every external disk of the computer (`/Volumes`) into the server container. Now it mounts the one disk named in `.env` (`WITHALBUM_BACKUP_DISK=/Volumes/<name>`), and none by default. **Before updating, add that line**, otherwise the photo server runs but its backups stop (the dashboard says so). A backup folder chosen earlier on that disk keeps working. `WITHALBUM_DISKS=/Volumes` still mounts all of them for people who swap disks.
- Built with Go 1.27.5: `go.mod` names the toolchain and the Docker image must match it. The Mac DMG is no longer built when `govulncheck` finds a known vulnerability (alpha.38's DMG had Go 1.27.2).
- Preview and playback tools (`sips`, `heif-dec`, `ffmpeg`, `avconvert`) are killed when they take too much memory: half of the computer's, 60% of the container's, at most 3 GiB.
- Photo classifier image: Pillow 13, Python 3.13 and ONNX Runtime 1.32; it decodes JPEG only. Rebuild it with `docker compose --profile ai build --pull classifier`.
- `SECURITY.md` names a private way to report a vulnerability.

### Fixed
- **A phone that changes networks goes on with its upload at once.** Its old connection stays half open, and the request on it kept the upload session: every attempt over the new network was refused as busy until TCP gave the old one up, minutes later. A chunk that has brought no byte for a second now gives way to the next request for the same upload.
- A request whose body stays away ends after two minutes, also when it was refused before the body was read; before, anybody could keep a connection for nothing that way.

### Changed
- `GET /admin/backup` also gives a remote administrator `target_state` (Docker with a disk mounted), and the dashboard warns when the backup disk is not connected.
- Approving a dashboard sign-in in the app no longer shows the forwarding container's address as if it were the browser's (Docker): `ip` is empty.
- Documentation of the connection rules: a pin mismatch at the home address on another Wi-Fi means "not our server here", so apps go on with the public URL or the relay, held to the same pin.

## [0.1.0-alpha.38] — 2026-12-20 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.38.md](docs/releases/v0.1.0-alpha.38.md)

### Fixed
- Moving or copying more than about 230 photos at once (`POST /folders/{id}/move`, `/transfer`) was refused as `invalid_json`: the body was cut at 8 KiB. These two routes now read up to 64 KiB, enough for the 500 items they allow.

## [0.1.0-alpha.37] — 2026-12-19 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.37.md](docs/releases/v0.1.0-alpha.37.md)

### Changed (grid thumbnails made ahead of time)
- The gallery grid can ask for `?size=thumb` (server feature `grid_thumbs`): a thumbnail with a shorter side of 512 px (longer side at most 1024, quality 76), several times lighter than the 1024 px small preview. A background worker makes one for every original after its preview (migration 0040 marks every existing original pending) and again when a new preview is made, so scrolling through an album of tens of thousands of photos no longer waits for the server to make previews two at a time. Kept in `.system/thumbs` (derived data, not backed up, removed with the original).

### Fixed
- Python bytecode caches committed under `classifier/` were removed and are ignored.

## [0.1.0-alpha.36] — 2026-12-19 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.36.md](docs/releases/v0.1.0-alpha.36.md)

### Added (automatic classification by an optional classifier)
- `docker compose --profile ai up -d` adds a photo classifier container (`classifier/`: zero-shot SigLIP base, Apache-2.0 weights, int8 ONNX, model pinned and SHA-256 checked at build time, on the internal network only). A server worker (`WITHALBUM_CLASSIFIER_URL`) sends it the standard preview of each photo whose tags someone may be shown (its uploader turned classification on, or its album allows others' photos and a reader turned it on) and stores up to two tags (`food`, `sea`, `dog`, …) per photo. Migration 0039 (`blobs.ai_state`, `ai_next_at`). `GET /me/tags` also reports `analysis` (`available`, `pending`).

## [0.1.0-alpha.35] — 2026-12-19 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.35.md](docs/releases/v0.1.0-alpha.35.md)

### Added (automatic classification, groundwork)
- Each account may turn automatic classification on (`PATCH /me/settings {"ai_classify"}`); the album owner decides whether tags of photos other members put in the album may be shown (`PATCH /folders/{id} {"analyze_others"}`, folder field `analyze_others`). `GET /me/tags` (ETag) returns the tags an account may see: photos it can read now that it uploaded or that sit in an album allowing it, the analyzer's tags with the account's own corrections (`PUT .../assets/{id}/tags {"add","remove"}`, never overwritten by a new analysis). `POST /me/tags/delete` removes one's corrections, and every analyzer tag when nobody uses classification any more. Migration 0038 (`ai_tags`, `ai_tag_edits`, `users.ai_classify`, `folders.analyze_others`). Server feature `ai_tags`. No analyzer ships yet: apps classify by photo metadata until one does.

### Added (a visual fingerprint for tidying up)
- Assets carry `visual_hash` (server feature `visual_hash`): a 64-bit difference hash of the standard preview as 16 hex digits. The same photo resized or re-compressed, or frames of a burst, are a few bits apart. Apps use it to suggest duplicates and similar photos to compare; the server removes nothing by it. A background worker makes it after the preview (migration 0037 marks every existing original pending; an `asset_updated` event follows each new hash) and again when a new preview is made.

## [0.1.0-alpha.34] — 2026-12-18 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.34.md](docs/releases/v0.1.0-alpha.34.md)

### Fixed (previews of 50-108 MP photos)
- JPEGs above 40 MP (Galaxy 108 MP photos, 48 MP iPhone exports, panoramas) got no preview: the built-in decoder refused them and the preview stayed failed, so the apps showed "could not make a preview". JPEGs up to 120 MP are now taken; the preview is scaled one row at a time without a full-size RGBA copy (a 108 MP JPEG: 1.5 s, 187 MiB peak). PNG and GIF keep the 40 MP limit. Migration 0036 puts failed previews back in the queue once; the apps learn about each new preview through `asset_updated`.

## [0.1.0-alpha.33] — 2026-12-15 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.33.md](docs/releases/v0.1.0-alpha.33.md)

### Added (the photo library's capture time)
- Originals without a capture time of their own (messenger photos, screenshots, exported videos) were shown at their upload time. Apps may send the time the phone's photo library knows: `X-Captured-At` on an upload (single, session, bundle) or `POST /folders/{id}/assets/capture-hints` for originals the album already holds (readers who upload; UPLOADER and VIEWER 403). Used only when the original records none; the first hint per bytes is kept (migration 0035). Server feature `capture_hints`.

### Fixed (share sheet placeholders)
- When thousands of photos are shared at once, the iPhone share sheet can hand over a 340-byte property list instead of the photo. Such uploads are refused with `415 not_media`.

## [0.1.0-alpha.32] — 2026-12-14 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.32.md](docs/releases/v0.1.0-alpha.32.md)

### Added (activity read marks on the server)
- What a person has read in their activity feed was kept only on each phone, so a new install or another phone counted every recent item as new again. `GET`/`POST /api/v1/me/activity/read` keep it per account (migration 0034): `seen_at` (everything at or before it is read, only moves forward, a later time is taken as now) and items read one by one after it (14 days, at most 500). Server feature `activity_read`. They go with the account.

## [0.1.0-alpha.31] — 2026-12-14 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.31.md](docs/releases/v0.1.0-alpha.31.md)

### Fixed (HEIC previews that were a corner of the photo)
- Some iPhone HEIC previews were a single 512x512 grid tile — a zoomed-in corner — instead of the whole photo (the large viewer preview, made later, was right). A HEIF converter output must now have the original's shape (either way round, within 2%), or the preview fails instead of showing a wrong picture. At start the server makes again, once, every HEIF preview whose shape does not match the original, and drops its small and large previews (`.system/preview-heif-shape-1`).

## [0.1.0-alpha.30] — 2026-12-14 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.30.md](docs/releases/v0.1.0-alpha.30.md)

### Fixed (washed-out video previews)
- The preview frame of an HDR video (HLG or PQ in BT.2020 — the default of iPhone videos) was taken as it was, so the preview looked washed out next to the video, whose playback copy is tone mapped. When ffmpeg has the `zscale` and `tonemap` filters (Debian/Ubuntu packages, the Docker image), the preview frame is now tone mapped to BT.709 the same way. At start the server makes the previews of video originals again once, in the background (`.system/preview-video-hdr-1` marks it done; without those filters nothing is changed and no marker is left). A CI job checks the real colours with Ubuntu's ffmpeg.

## [0.1.0-alpha.26] — 2026-12-08 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.26.md](docs/releases/v0.1.0-alpha.26.md)

### Fixed (sideways previews of turned JPEGs)
- Go's JPEG decoder ignores EXIF Orientation, so a photo stored sideways with an orientation (Galaxy portrait photos) got a sideways preview while the asset's width and height were upright; the apps' open/close animation stretched it. Previews (and large previews) are now turned by the orientation (`capturetime.MediaInfo.Orientation`). At start the server makes the previews of such JPEGs again once, in the background (`.system/preview-orientation-1` marks it done), and drops the large previews made before (`.system/previews-large` → `-2`).

## [0.1.0-alpha.25] — 2026-12-08 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.25.md](docs/releases/v0.1.0-alpha.25.md)

### Fixed (Docker backup disks: an empty list said nothing)
- When no disk could be chosen, 서버 › 백업 showed an empty "백업 디스크" card. Now `GET /admin/backup/disks` adds `notes` (the internal disk cannot be chosen in Docker; a read-only disk such as NTFS) and the dashboard says what to do (connect an external disk; restart the server container if it was connected after start). The server logs how many disks it found.

### Fixed (HEIC previews above 12 MP)
- The preview of a HEIC photo larger than 4096 px on a side (24 and 48 MP iPhone photos, live photos included) failed on servers that use `heif-dec` (Docker, Linux): the converter writes the full-size JPEG and its output was refused above 4096 px. Now any output within the converter's pixel limit is accepted and scaled down. Migration 0033 puts every failed preview back in the queue once; the worker makes it again (JPEG/PNG/GIF in-process) and the apps get `asset_updated` when it is ready.

## [0.1.0-alpha.24] — 2026-12-08 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.24.md](docs/releases/v0.1.0-alpha.24.md)

### Fixed (backups of a server in Docker)
- A server in Docker could not choose a backup disk at all: requests reach it through the forwarding container, never from "this computer", and the dashboard still told people to open 127.0.0.1:8787. Now `compose.yaml` mounts the host's disks (`${WITHALBUM_DISKS:-/Volumes}` → `/host-disks`, `WITHALBUM_HOST_DISKS`), and an administrator on the home network (any device) picks one on 서버 › 백업; the server makes its "WithAlbum Backup" folder there and turns on daily backups. Only disk names are shown (`target_disk`), only a listed disk can be chosen, a typed path stays this-computer-only, restore stays this-computer-only. `GET /admin/backup` adds `disk_choice`, `container`, `host_disks`. The Docker dashboard no longer shows the 127.0.0.1 advice.

## [0.1.0-alpha.23] — 2026-12-07 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.23.md](docs/releases/v0.1.0-alpha.23.md)

### Added (blurred photos)
- A photo of an album can be marked blurred (`PATCH .../assets/{id}` `{"blurred": true|false}`, OWNER, MANAGER, CONTRIBUTOR, audited `asset.blur`/`asset.unblur`, one `asset_updated`). Every member's app shows it blurred until they tap it open; for showing an album to friends on one's phone. Display only, not access control. Assets carry `blurred`. Migration 0032 (`folder_assets.blurred_at`, `blurred_by_user_id`). Feature `asset_blur`.

## [0.1.0-alpha.22] — 2026-12-07 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.22.md](docs/releases/v0.1.0-alpha.22.md)

### Added (large previews for the viewer)
- `GET .../assets/{id}/preview?size=large`: a sharper preview for the photo viewer, longer side up to 3072 px (quality 88), enough for an unfolded Galaxy Fold zoomed past 1.2x. Made from the original on first request (built-in JPEG/PNG/GIF, or sips/heif-dec for HEIC), so older photos get it too, and cached in `.system/previews-large` (derived data, not backed up, least recently served removed beyond 4 GiB, removed with the original). Videos and originals no larger than the standard preview get the standard one; `X-Preview-Size` says which. Same access as the preview. Feature `large_previews`; no migration.

## [0.1.0-alpha.21] — 2026-12-07 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.21.md](docs/releases/v0.1.0-alpha.21.md)

### Added (upload parallelism setting)
- Settings › 접속 on the dashboard: how many photos each phone app sends at the same time (1–6, default 2). `GET|PUT /api/v1/admin/server/uploads` (SERVER_ADMIN, audited `server.upload_settings`, saved in `.system/uploads.json`); every app reads it from `GET /me` `upload_parallel`. It is advice for the apps' upload queues, not a server-side limit.

### Changed (sharper previews)
- New previews are up to 2048 px on the longer side (was 1600) and are scaled by averaging the pixels each preview pixel covers instead of picking one (no more jagged edges or moire on JPEG/PNG photos); JPEG quality 86 (was 78), `sips` intermediate 92, video posters `ffmpeg` lanczos `-q:v 2`. Transparent PNG areas are laid on white. Previews made earlier stay as they were.

### Added (upload into an album folder)
- Uploads take `X-Subfolder-ID` (single upload, upload session complete, live photo bundle complete): a new photo goes straight into that folder of the album, in the commit transaction, for those who may organize the album (OWNER, MANAGER, CONTRIBUTOR); anyone else's header is ignored, so an upload-only member learns nothing of the folders. An unknown or removed folder puts the photo at the top; a photo the album already holds stays where it is. Feature `upload_into_folder`; no migration.

### Added (empty an album's trash)
- `POST /api/v1/folders/{id}/trash/empty` (OWNER, MANAGER): every photo in the album's trash is removed for good now, with its likes and comments, in one audited transaction (`trash.empty`); originals no album reaches any more give their space back at once instead of at the next maintenance run. Contributors still move photos to the trash and restore them but cannot empty it. Answers `purged` and `reclaimed_bytes`. Feature `empty_trash`; no migration.

## [0.1.0-alpha.20] — 2026-12-07 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.20.md](docs/releases/v0.1.0-alpha.20.md)

### Changed (dashboard redesign, admin web improvement boards)
- Five menus instead of nine: 홈 · 앨범 · 서버 · 사용자 · 설정. Wide screens keep a side menu (logo, menus, the signed-in account and server version); phones get a header and a bottom tab bar. The header chip "확인할 일 N" (or "모두 정상") opens 서버 › 상태; the 서버 menu shows the same count.
- 서버 holds 상태 · 저장 · 백업 as one page with three tabs. 상태 answers in one line ("확인할 일 N개" / "모두 정상이에요"), lists each to-do as its own card with one button, then four numbers (server, disk, free space, last backup) and the reach (outside route with a badge, home devices). 저장 shows the photo disk as one usage bar (originals, other files, upload reserve, free), counts of kept originals and album items with the space saved by keeping one copy, and the checks in plain words; console commands are folded under "고급". 백업 shows three steps (choose a disk → turn on automatic backups → first backup), the quick and full library checks as two rows, and what a restore does in three lines.
- 홈 shows a one-line server summary for administrators and the first-setup card (moved from 상태) with a progress bar: storage, administrator, home connection, backup disk, outside connection, and the password-recovery mail. The mail reminder no longer sits on top of every page; only this card and 설정 mention it.
- 설정 groups 내 계정 (user ID, two-step sign-in, password, devices as a list), 연결 (outside route with a safety meter per option, the connection QR with "주소 복사", the fingerprint folded under "고급") and 복구 (password-recovery mail with two steps), plus sign-out.
- 사용자: cards on phones, a table on wide screens (name, user ID, role, devices, last seen, state, album creation), and a permission-policy card.
- Wording without developer terms (SHA-256, SPKI, 507, mailer) on the main surfaces; they remain in the folded advanced parts.
- Sign-in screen (boards Admin-Login / Admin-PC-Login): a brand panel beside the form on wide screens, the logo above it on phones; "보기/숨기기" inside the password field; "휴대폰 앱으로 로그인" under an "또는" divider for accounts without a password; a green "로그아웃했어요" after signing out and red for errors; the experimental notice folds into "실험용 버전이에요 · 자세히".

## [0.1.0-alpha.19] — 2026-12-07 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.19.md](docs/releases/v0.1.0-alpha.19.md)

### Added (dashboard sign-in approved in the app, M109)
- Accounts made by signing up with Google or Apple have no password, so they could not open the dashboard, and Google sign-in cannot run there (Google does not accept a home address as a sign-in origin). The login screen now has "앱으로 로그인": `POST /api/v1/auth/web-sign-in` gives the browser a secret `request_id` and a six-digit code; the person types the code into the app (`POST /api/v1/me/web-sign-ins/lookup` shows which browser and address wait, then `.../approve` or `.../deny`), and the browser's `POST /api/v1/auth/web-sign-in/poll` turns into an ordinary dashboard session of the approving account. The code names a request, not an account (nothing about accounts is revealed); requests live in memory for five minutes, are used once, at most 3 per address; only app sessions approve (`403 app_session_required`); wrong codes count like failed logins (429); home connections only. The audit log records the session with method `app_approval` and the approving device. Feature `web_sign_in_approval`; no migration.

### Changed (backup screen)
- When no backup folder is chosen yet, the backup page says why "지금 백업" is off and, on a dashboard opened from another device, where to choose the folder (the server computer's own browser at 127.0.0.1:8787).

### Changed (signed Mac DMG)
- The menu bar app DMG for v0.1.0-alpha.18 (`WithAlbumServer_0.1.0-alpha.18.dmg`) is signed with a Developer ID, notarized and stapled, and attached to that release; its SHA-256 is in the release notes. README and `docs/INSTALL_MACOS.md` now point to it. The CLI ZIP binaries stay unsigned.

## [0.1.0-alpha.18] — 2026-12-07 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.18.md](docs/releases/v0.1.0-alpha.18.md)

### Added (dashboard for every user and backup disks, M103/M104)
- Every user starts on a home page (pending invitations, album covers, recent activity); server status words are shown to regular users only when something is wrong. Administrators get a separate "서버 관리 › 상태" page that answers "is everything fine?" in one sentence with a to-do list (no backup, failed or old backup, backup on the library's disk, failed backup check, low free space, integrity warning, disk gone).
- `GET /api/v1/admin/backup/disks` (this computer only): the system disk and mounted disks with free space and whether the photo library is on the same disk (same device, or the same APFS container). Choosing one (`"disk"` in `PUT /admin/backup/settings`) creates "WithAlbum Backup" on it, registers it and turns on daily backups.
- With automatic backups on, the newest snapshot is verified completely once a week (`last_check`, trigger `schedule`).
- "접속" (was "서버 설정") explains the three ways out of the home — off, tailnet VPN (`tailscale serve`, recommended), public Funnel (only after confirming the login screen is public) — and shows which one is really in use: `GET /admin/server/tls` adds `outside` (`configured`, `last_tailnet_at`, `last_internet_at`, by the PROXY-header client address; memory only). Internet requests put a to-do on the status page (M106).
- Setup guidance (M105): the setup screen ends with the six steps (storage, administrator, home connection, backup disk, out-of-home choice, wrap-up); the status page shows a "처음 설정" checklist computed from what the server reports (LAN on and a phone signed in, backup on another disk with automatic backups, an out-of-home choice or "home only") that disappears when everything is done; console and Docker details are folded under "고급 정보". `GET /admin/server/tls` pairing entries add `qr_png` so the dashboard shows the connection QR.
- `GET /admin/backup` adds `same_disk`, `target_free_bytes`, `target_total_bytes`; `GET /admin/server/storage` adds `total_bytes`.

### Added (album nicknames, M108)
- Each person may go by another name inside one album: `PUT /api/v1/folders/{id}/nickname` (owner and every member, their own only; trimmed, at most 12 characters; 409 `nickname_taken` when another member goes by that name there; `""` goes back to the account name). Inside that album the nickname replaces the account name for comment authors and mentions, likes, activity, members, the uploader of its photos (with `asset_updated` events) and the trash. Albums carry `my_nickname`; accepting an invitation may set one (`{"nickname"}`). The nickname goes when the person leaves or is removed. Feature `album_nicknames`; migration 0031. The dashboard's member list lets the owner change their own.

### Changed (documentation, M107)
- README is now a short user guide; the former README is `docs/DEVELOPMENT.md`. Linux, macOS, Docker and Funnel guides match the current server (tailnet-only `tailscale serve` option, release-tag Docker updates).

## [0.1.0-alpha.17] — 2026-12-07 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.17.md](docs/releases/v0.1.0-alpha.17.md)

### Added (invite by e-mail)
- An invitation or an invite proposal may name the invitee by e-mail (`invited_email`) instead of the invite code: an active account whose login name, or whose linked Google or Apple sign-in e-mail, is that address (exact, case-insensitive). Unknown addresses are the same 404 `invitee_not_found`; an address two accounts answer to is 409 `invitee_ambiguous`. Feature `invite_by_email`.

## [0.1.0-alpha.16] — 2026-12-06 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.16.md](docs/releases/v0.1.0-alpha.16.md)

### Changed (brand, "With Violet")
- The dashboard, the setup page and the invite page use the new WithAlbum brand: violet (`#5B3DF5`, dark `#6A52FF`) instead of green, and the new logo (two U strokes) as inline SVG. The macOS menu bar app gets an app icon (`macos/Support/AppIcon.icns`, `CFBundleIconFile`).

### Added (album covers, M102)
- The owner or a manager chooses the album's cover: a photo of the album (`PUT /folders/{id}/cover {"asset_id"}`), an image of its own (`PUT /folders/{id}/cover/image`, JPEG or PNG ≤ 4 MB, stored in the database so backups carry it), or the default again (`DELETE /folders/{id}/cover`). Readers get `cover` (`asset_id` or `image_sha256`) and `can_set_cover` in the folder JSON and `GET /folders/{id}/cover/image` (ETag). A photo cover in the trash, or hidden from a viewer, falls back to the default. Migration 0030 (`folder_covers`), feature `album_covers`, audit `folder.cover_set`/`folder.cover_clear`.

## [0.1.0-alpha.15] — 2026-12-06 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.15.md](docs/releases/v0.1.0-alpha.15.md)

### Fixed (space of deleted photos, M99)
- A photo removed from an album (trash, removed subfolder, moved to another album) kept its original file on disk forever after the 30-day trash was purged; only purging a whole deleted album freed space. The daily purge now also reclaims originals that only finally removed photos hold (original, preview, paired video): the files, preview and playback copy are deleted under the write lock like an album purge, the rows stay for the album events (`blobs.reclaimed_at`, migration 0029). An original another album or a trash still holds is kept. The same bytes uploaded again bring the file back. `verify`, backups, the startup check, storage usage and the preview/capture/playback workers skip reclaimed originals. Existing leftovers are reclaimed at the first purge after the update. Audit `trash.reclaim_originals`.

### Added (library check and restore from the dashboard, M100)
- 백업·복구 → **원본 전체 검사**: quick (`verify`) or full (`verify -hash`) in the background, read-only, from any administrator's dashboard (`POST /api/v1/admin/backup/verify`, audit `server.verify`).
- **Restore from the dashboard** (this Mac only, confirm by typing 복원): the snapshot is verified completely; if it passes the server writes a restore request at the storage root and restarts itself (exec), and the next start restores it before opening the storage and leaves the result for the dashboard (`POST /api/v1/admin/backup/restore`, `last_restore`/`can_restore` in `GET /admin/backup`, audit `server.restore_request`).

### Fixed
- A restore (console too) replaced `.system` without the server's TLS identity, so the server came back with a new key and every paired app refused it; it now keeps `.system/tls` and the dashboard backup settings (`kept_settings` in the report).

## [0.1.0-alpha.14] — 2026-12-06 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.14.md](docs/releases/v0.1.0-alpha.14.md)

### Added (copy and move into another album, M96)
- `POST /folders/{id}/transfer` `{mode: copy|move, asset_ids, subfolder_ids, to_folder_id, to_subfolder_id}`: one transaction over both albums. Copy needs to read the source, move to organize it (the moved photos and folders go to the source's trash). The target takes them from those who may upload there; a move into an album where the caller only uploads is refused, and an upload-only caller gets 202 without counts. Copies are new assets of the target with the same originals (no extra storage), uploaded by the caller; folders are recreated (same-name folders reused) when the caller may organize the target, else flattened to its top. Likes and comments stay with the source. Audit `asset.transfer`, `asset.transfer_in`. `server_features` adds `album_transfer`.

### Added (folders inside an album, M95)
- An album holds a tree of folders (`album_subfolders`, migration 0028; up to 8 levels, 1000 per album, names unique among siblings). Each photo sits in one folder or at the top (`subfolder_id` on assets, absent at the top). `GET|POST /folders/{id}/subfolders`, `PATCH|DELETE /folders/{id}/subfolders/{sid}`, `POST /folders/{id}/move` (photos and folders into a folder, one transaction, `asset_updated` per moved photo). Folders change `subfolders_rev` on the folder (readers), so the `albums_tag` of `GET /sync/state` changes.
- Organizing is for OWNER, MANAGER and CONTRIBUTOR (`organize_album`); VIEWER sees the tree, UPLOADER nothing. Removing a folder sends its photos and those of its subfolders to the album's trash; a restored photo comes back at the top when its folder is gone. Audit `subfolder.create|update|remove|move_items`. `server_features` adds `album_folders`.

### Added (album managers, renaming, invitation proposals, M94)
- New album role **MANAGER**: a member the owner trusts with the album. A manager does everything a CONTRIBUTOR does and may rename the album, change the roles of the other members (never the owner's or a manager's, never to MANAGER — 403 `owner_only`), invite named accounts and approve or reject proposals. Only the owner makes or unmakes managers; deleting, transferring, archiving, removing members, location hiding, invite links, moderation and reports stay the owner's. Stored as a CONTRIBUTOR row with `folder_members.manager` (migration 0027). On the wire a manager is `role: CONTRIBUTOR` with `is_manager: true` (folder and member views), so apps that predate managers keep working; `PATCH .../members/{uid}` takes `MANAGER`.
- `PATCH /api/v1/folders/{id}` takes `{"name": "..."}` (OWNER, MANAGER; trimmed, 1–80 characters, audited `folder.rename`).
- Invitation proposals: every member may propose a registered account (`POST /folders/{id}/invite-proposals`); nothing is granted until the owner or a manager approves it (`.../{pid}/approve`, optional role), which creates an ordinary invitation from the proposer that the invitee still accepts, or rejects it (`.../reject`). The owner and managers see open proposals in `GET /folders/{id}/members` (`proposals`) and `GET .../invite-proposals`. One open proposal per account and album, 50 per album. Audit `invitation.propose`, `invitation.proposal_reject`.
- `server_features` adds `album_managers`.

### Changed
- An invitation stays answerable while the album keeps the owner it had when the invitation was written (`folder_invitations.owner_user_id`), instead of while its inviter is the owner — invitations from managers and approved proposals work; older rows behave as before.

## [0.1.0-alpha.13] — 2026-12-05 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.13.md](docs/releases/v0.1.0-alpha.13.md)

### Added (backup from the dashboard, M89)
- 백업·복구 runs the same backup as `withalbum-server backup -to` in the background, on a daily or weekly schedule (local time, checked every minute while the server runs; a missed slot runs once when the server or Mac wakes up), keeps the newest N snapshots, lists snapshots and verifies one completely (`restore -check`). Restoring stays a console command.
- Only an administrator on this computer (main listener, loopback address) chooses the backup folder; it must exist, must not overlap the storage root, and is registered like `backup -init` (0700) only after confirming. The LAN dashboard can run a backup and see results but never sees or sets a path. Settings and results in `.system/backup.json`. Routes `GET /api/v1/admin/backup`, `PUT /api/v1/admin/backup/settings`, `POST /api/v1/admin/backup/run`, `POST /api/v1/admin/backup/check`; audit `server.backup_settings`, `server.backup_run`, `server.backup_check`.

### Fixed
- Dashboard → 사용자 → Google·Apple 로그인 showed the link time of accounts created by Google or Apple sign-up as 0001-01-01 00:00 (stored as RFC 3339, read with another layout).

## [0.1.0-alpha.12] — 2026-12-04 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.12.md](docs/releases/v0.1.0-alpha.12.md)

### Fixed (dashboard on a phone)
- The users, albums and server settings pages no longer scroll sideways at phone width: hidden table labels stay inside their table, the album list keeps to its card, and the TLS fingerprint wraps.

### Added (administrators delete accounts, M83)
- Dashboard → 사용자 → a user → "계정 삭제": the same deletion as an account's own (M67), confirmed with the administrator's own password. Owned albums go (30 days in the trash, then purged) only when chosen; photos in other people's albums stay without a name unless moved to the trash. Never one's own account or the last administrator who can sign in. Routes `GET|POST /api/v1/admin/users/{user_id}/delete`; audit `account.delete_by_admin`. Deleting an account also clears its two-step sign-in.

## [0.1.0-alpha.11] — 2026-12-04 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.11.md](docs/releases/v0.1.0-alpha.11.md)

### Added (two-step sign-in with an authenticator app, M80)
- TOTP (RFC 6238; Google Authenticator and the like) for password sign-in, in the dashboard ("기기 · 내 계정") and the API: `GET /api/v1/me/otp`, `POST /api/v1/me/otp/start` (QR code as PNG), `.../confirm` (10 one-time recovery codes), `.../delete`. `POST /api/v1/auth/login` takes `otp` and answers `otp_required` / `otp_invalid`. A code is accepted once; temporary passwords sent by mail need the code too, and a wrong code keeps the old password. Console recovery: `withalbum-server admin disable-otp -login`. Migration 0026. Dependency `rsc.io/qr` (BSD-3-Clause). See docs/TWO_STEP_SIGN_IN.md.

### Added (mail account in the dashboard, M79)
- "메일 연결" takes the mail service (Gmail, Naver, Daum, iCloud), the sending address and the app password, with the administrator's password. The mailer signs in once without sending and reports the result; a refused account is not kept. New routes `PUT /api/v1/admin/server/mail/account` and `POST /api/v1/admin/server/mail/account/delete`; `GET /api/v1/admin/server/mail` adds `account`, `source`, `configurable`, `request` and `providers`.
- The server keeps nothing: it hands the account to the mailer through the outbox, and the mailer keeps it in its own `mail-account` volume (compose `-account`). The SMTP host comes from the provider name, never from the request. An account set in the dashboard overrides `WITHALBUM_SMTP_*`.
- A server that runs directly (no `WITHALBUM_MAIL_OUTBOX`) now runs the same mailer in-process, with its queue and account next to the config file (`mail/`, 0700).

## [0.1.0-alpha.10] — 2026-12-03 (prerelease)

Release notes: [docs/releases/v0.1.0-alpha.10.md](docs/releases/v0.1.0-alpha.10.md)

### Added (mail setup on first run, M78)
- Dashboard "메일 연결" page (`#mail`, administrators): mail connection state with the reason of the last failed send, Gmail app-password steps, the three `.env` lines with the administrator's e-mail filled in (copy button), the 6-digit e-mail confirmation (moved here from "기기 · 내 계정"), and the console recovery command. It opens once after sign-in until the e-mail is confirmed, unless "나중에 하기" was chosen in that browser; until then a notice stays on every page and the menu item shows a dot.
- The setup page's last step and the Docker install steps (`docs/DOCKER.md`) now include the mail settings. The app password is still never entered in a web page: only the `mailer` container reads it.

## [0.1.0-alpha.9] — 2026-12-02 (prerelease)

관리자 이메일 로그인과 비밀번호 초기화. 자세한 내용은 `docs/releases/v0.1.0-alpha.9.md`.

### Added (administrator e-mail and password reset, M77)
- Administrators sign in with an e-mail address they confirm with a mailed 6-digit code (`POST /admin/me/email`, `/confirm`). Until then the old login name keeps working. The setup screen asks for an e-mail address.
- "Forgot password" on the dashboard mails a temporary password (30 minutes, local network only). Signing in with it ends the old password and every session, and the server refuses everything but setting a new password (`password_change_required`). Asking alone changes nothing.
- Mail goes through the operator's own SMTP account: the new `mailer` container in Docker (the server still has no route out), or `WITHALBUM_SMTP_*` directly. `docs/ADMIN_EMAIL.md`. Migration 0025.

### Changed (password change, M76)
- New passwords need 10 characters (was 12) with a special character; existing passwords keep working. `invalid_password` replies carry `reason` (`too_short`, `no_special`, `too_long`, `invalid_text`), `min_length` and `max_bytes`.
- Dashboard: the password form asks for the new password twice, shows the rules while typing, and says next to the form what was not met or that it changed. The add-user and setup pages show the same rule.

## [0.1.0-alpha.8] — 2026-12-02 (prerelease)

즐겨찾기, 답글과 댓글 좋아요. 자세한 내용은 `docs/releases/v0.1.0-alpha.8.md`.

### Added (favorites, M73)
- `PUT|DELETE /api/v1/folders/{id}/assets/{asset_id}/favorite`, `GET /api/v1/me/favorites`: a person's own collection of photos. Nobody else sees it (no event, activity or audit row). `server_features` `favorites`, migration 0023.

### Added (replies and likes of comments, M74)
- `POST .../comments` takes `parent_id`; comments carry `parent_id`, `deleted`, `like_count`, `liked_by_me` and are listed by thread. Deleting a comment with replies leaves its empty place. `GET .../comments/{id}/likes`, `PUT|DELETE .../likes/me`. `server_features` `comment_threads`, migration 0024.
- `GET /me/activity`: new types `reply`, `thread`, `comment_like` and `reply_to_me` (older apps skip unknown types).

## [0.1.0-alpha.7] — 2026-12-02 (prerelease)

신고와 앨범 나가기. 자세한 내용은 `docs/releases/v0.1.0-alpha.7.md`.

### Added (reports and leaving an album, M69)
- `POST /api/v1/folders/{id}/reports`: a reader reports a photo or comment; the owner lists (`GET .../reports`, without the reporter) and closes them (`POST .../reports/{id}/resolve`). Migration 0022 (`content_reports`).
- `POST /api/v1/folders/{id}/leave`: a member leaves an album. `server_features` `content_reports`.

## [0.1.0-alpha.6] — 2026-12-01 (prerelease)

Google 계정을 기본 계정으로, 앱 안 계정 삭제, 보안 보완. 자세한 내용은 `docs/releases/v0.1.0-alpha.6.md`.

### Added (Google accounts and account deletion, M66·M67)
- `GET /api/v1/me` `has_password`: false for accounts made by signing up with Google or Apple. Such an account cannot unlink its only identity (`409 last_sign_in`); an administrator still can.
- `GET|POST /api/v1/me/delete` (`server_features` `account_deletion`): delete the own account, with the password or a fresh ID token of a linked identity. Names, identities, sessions, memberships, likes and comments go; owned albums only with `delete_albums`, uploads to other albums go to their trash with `delete_uploads`. The last administrator cannot be deleted.

### Security (M41 follow-up)
- Docker image built with Go 1.27.4 or newer (GO-2026-6859 net/http server crash, GO-2026-6809 crypto/x509).
- Funnel: at most 48 open connections per client address (IPv6 /64), of 128 in all.
- Password hashing: requests from outside the home network leave one slot free for logins at home.
- Audit log: rows of refused requests are pruned after 180 days and bounded to 100,000.

### Database
- Migration 0021 (`users.has_password`, `users.deleted_at`).

## [0.1.0-alpha.5] — 2026-11-07 (prerelease)

Google·Apple로 가입(M65). 자세한 내용은 `docs/releases/v0.1.0-alpha.5.md`.

### Added (sign up with Google or Apple, M65)
- `POST /api/v1/auth/sign-up`: an account from a verified Google/Apple ID token — with an album invite link it is active at once and joins the album; without one it is created disabled and waits for the administrator (`202 pending`, sign-in `403 sign_up_pending`). An identity that already has an account just signs in. No open sign-up.
- `GET /api/v1/admin/sign-up-requests`, `POST .../{user_id}/approve|reject`, and a 가입 요청 card on the dashboard's 사용자 page. At most 20 requests wait; `WITHALBUM_SIGN_UP_REQUESTS=off` allows link sign-ups only.
- Nonce reply `sign_up` (`invite`, `request`); invite link preview `sign_up_available` is now true when a provider is on. Migration 0020 (`sign_up_requests`).

## [0.1.0-alpha.4] — 2026-11-02 (prerelease)

alpha.3에서 Google 계정을 고른 뒤 앱이 무반응이고 서버에 기록이 없던 문제를 가를 수 있게 함(M62 후속). 자세한 내용은 `docs/releases/v0.1.0-alpha.4.md`.

### Changed (sign-in diagnostics)
- Google·Apple 로그인·연결이 거절되면 이유를 서버 로그에 남김: nonce 발급, 토큰 형식·서명·만료·발급자·audience·nonce 불일치, `provider_disabled`·`provider_unavailable`, 연결 안 된 계정, 연결 시 비밀번호 불일치. audience가 다르면 토큰의 audience(공개 클라이언트 ID)를 함께 적음. 토큰 자체는 남기지 않음.

## [0.1.0-alpha.3] — 2026-11-02 (prerelease)

alpha.2를 Docker로 돌릴 때 Google 로그인이 안 되던 문제 수정(M62). 실기기 검증 결과는 `docs/releases/v0.1.0-alpha.3.md`.

### Added (sign in with Google in the isolated Docker setup, M62)
- `withalbum-server oidc-keys -out DIR [-every 6h] [-once]`: Google·Apple 공개 서명 키(JWKS)를 정해진 두 주소에서만 받아(전달 따라가지 않음) 검사하고 `DIR/google.json`·`apple.json`을 원자적으로 교체(0444). 실패하면 옛 파일 유지·5분 뒤 다시.
- `-oidc-keys-dir`/`WITHALBUM_OIDC_KEYS_DIR`: 서버가 키를 그 파일에서 읽고 외부에 묻지 않음. 72시간 넘게 갱신되지 않은 파일은 믿지 않음(`503 provider_unavailable`).
- `compose.yaml`: `keys` 컨테이너(자기 네트워크, 바깥 길 있음) + `oidc-keys` 볼륨(서버는 읽기 전용) — 서버는 계속 `internal` 네트워크에만. 이미지에 `/keys`.

### Changed (M62)
- 위드앨범 앱의 **공개** Google 클라이언트 ID(iOS, Android가 토큰을 요청하는 웹 클라이언트)를 서버에 내장 — 설정 없이 Google 로그인이 켜짐(`WITHALBUM_GOOGLE_CLIENT_IDS=off`로 끔, 직접 만든 앱이면 그 ID로). 이전: 소스 빌드는 꺼짐.

## [0.1.0-alpha.2] — 2026-10-31 (prerelease)

Docker 격리 구성(M58), Google·Apple 로그인(M54), 빠른 동기화 상태(M53), 초대함 기록·초대 링크(M57). 실기기 검증 결과는 `docs/releases/v0.1.0-alpha.2.md`.

### Added (invitation history and invite links, M57)
- 초대함 기록: `GET /api/v1/invitations`와 `GET .../folders/{folder_id}/invitations`가 대기 초대를 **최신순**으로(이전: 오래된 순), `include=recent&days=N`(1~30, 기본 30)이면 최근 처리한 초대(수락·거절·만료·취소)도 처리 시각 최신순으로. 항목에 `answered_at`·`reason`(취소 사유 `revoked_by_owner`·`album_deleted`·`album_archived`·`owner_changed`)·`member_now`·`source`(`direct`|`link`). `limit`(1~100, 기본 100)·`cursor`/`next_cursor` 페이지. 오너 목록에서 거절은 `not_joined`.
- 410 `invitation_gone`에 `reason`(`accepted`·`declined`·`expired`·`revoked`·`revoked_by_owner`·`album_deleted`·`album_archived`·`owner_changed`·`replaced`).
- 초대 보내기 `"replace_pending": true`: 같은 사람의 대기 초대를 취소(사유 `replaced`, 목록에서 숨김)하고 새 초대.
- 앨범 초대 링크(OWNER): `GET|POST .../folders/{folder_id}/invite-links`, `DELETE .../invite-links/{link_id}`(역할, 만료 1~30일 기본 7, 사용 1~20회 기본 1, 앨범당 사용 가능 링크 20개). 생성 응답에만 토큰·`app_link`(`withalbum://invite?…&token=…`, 페어링 필드 포함)·`web_url`(`/i/<token>`). 공개 `POST /api/v1/invitations/link-preview`(앨범 이름·초대한 사람·역할·만료, `sign_up_available: false`), 로그인 사용자 `POST /api/v1/invitations/link-redeem`(바로 멤버, 사용 1회 소모, 수락된 초대 기록, 같은 앨범 대기 초대는 `replaced`), 공개 안내 페이지 `GET /i/{token}`(스크립트 없음, Funnel·중계에서도). 토큰은 SHA-256만 저장, 로그·감사에 없음, 주소·계정별 속도 제한. 앨범 삭제·보관·오너 변경 시 링크도 취소.
- `/me` `server_features`에 `invitation_history`, `invite_links`. 마이그레이션 **0019**(`folder_invitations.declined_at`·`revoked_at`·`revoke_reason`·`link_id`, `invite_links`). 이전 기록의 처리 시각·사유는 비워 둠(null).

### Added (Docker, M58)
- `Dockerfile`·`compose.yaml`·`docker.env.example`·[`docs/DOCKER.md`](docs/DOCKER.md)(시험판, 실제 Docker 미검증): 서버 컨테이너는 바깥으로 나가는 길이 없는 Docker `internal` 네트워크에만(공유기 설정 없이 서버 → 홈캠·공유기·다른 기기·인터넷 차단), 휴대폰·Funnel 연결은 같은 이미지의 전달 컨테이너가 받음. uid 10001, 읽기 전용 FS, capability 전부 제거, `no-new-privileges`. 미리보기 도구 ffmpeg·libheif.
- `WITHALBUM_CONTAINER=1`(이미지가 설정): Funnel 리스너를 컨테이너 주소(`0.0.0.0:8788`)에 열 수 있음, 디스크 UUID를 읽을 수 없으면 그 확인만 건너뜀(읽히는 UUID가 다르면 여전히 거부, 마커·볼륨 ID는 확인).
- `WITHALBUM_LAN_URL`: 와일드카드 리스너의 연결 QR 주소(`https://<사설 IP>:<포트>`, 쉼표로 여러 개) — 컨테이너 안 주소 대신 호스트의 집 주소.
- `withalbum-server forward -map listen=target`(바이트만 옮기는 TCP 전달기), `withalbum-server reach <host:port>...`(격리 확인: 연결 1회씩, `blocked`/`route`/`OPEN`, 모두 막혀야 종료 코드 0).
- HEIC/HEIF/AVIF 미리보기를 libheif `heif-dec`(옛 이름 `heif-convert`)로도 만듦(Linux에는 `sips`가 없음): 파일 머리의 크기로 1억 2천만 화소 상한을 먼저 확인, 크기를 모르면 실행하지 않음. `WITHALBUM_HEIFDEC`. 순서 sips → heif-dec → ffmpeg.

### Added (sign in with Google or Apple, M54)
- 계정에 Google·Apple 계정을 하나씩 연결하고 비밀번호 대신 로그인: `POST /api/v1/auth/sign-in/nonce`(공개, 1회용 nonce 10분 + 이 서버가 받는 제공자), `POST /api/v1/auth/sign-in`(공개, 연결된 계정으로 비밀번호 로그인과 같은 토큰 응답), `GET|POST /api/v1/me/sign-ins`(목록·연결 — **현재 비밀번호 필요**), `DELETE /api/v1/me/sign-ins/{provider}`, 관리자용 `GET /api/v1/admin/users/{user_id}/sign-ins`·`DELETE …/sign-ins/{provider}`(연결 보기·해제만, 관리자가 연결을 만들 수는 없음). 서버가 ID 토큰을 직접 검증(RS256 서명·발급자·앱 클라이언트 ID·만료·서버가 낸 nonce, 공개키는 요청 시 받아 캐시) — 제공자 비밀값 없음. 계정은 `sub`로만 찾고(이메일로 찾지 않음) 로그인으로 계정을 만들지 않음(`401 identity_not_linked`). 실패는 주소·제공자별 속도 제한(비밀번호 로그인 잠금 없음), 감사 `account.identity_link`·`account.identity_unlink`·`auth.login`의 `method`.
- 설정 `-google-client-ids`/`WITHALBUM_GOOGLE_CLIENT_IDS`(기본 꺼짐, 릴리스 빌드는 ldflags로 내장 가능), `-apple-client-ids`/`WITHALBUM_APPLE_CLIENT_IDS`(기본 `aaaicu.withalbum.app`), `off`로 끔. `/me` `server_features`에 `sign_in`. 공개 라우트 4개 → 6개. 마이그레이션 **0018**(`user_identities`). 설명 [`docs/SIGN_IN.md`](docs/SIGN_IN.md).

### Added (fast sync state, M53)
- `GET /api/v1/sync/state`: 읽을 수 있는 모든 앨범의 피드 끝 커서(호출자 보기 기준)를 한 번에 — 앱이 앨범마다 묻지 않고 커서가 바뀐 앨범만 받음. `albums_tag`(앨범 목록·이름·역할·설정 변화), `tag`=ETag(`If-None-Match`면 304). `wait=1..25`초 롱폴(1초마다 확인, 동시 대기 64개 상한, 넘으면 바로 응답). `digests=1`이면 앨범별 내용 해시 `digest`·`count`(자산 id 순 `id sha256 like_count liked_by_me comment_count` 줄의 SHA-256, 같은 트랜잭션에서 읽은 커서와 함께) — 앱이 로컬 인덱스와 비교해 어긋나면 그 앨범만 다시 받음. 중계·Funnel 허용, `/me` `server_features`에 `sync_state`.

## [0.1.0-alpha.1] — 2026-10-28 (prerelease)

첫 prerelease. 아래는 2026-10-18 첫 후보 초안 이후에 더해진 것과(앞부분), 그 초안의 내용("요약"부터)입니다. 실기기 검증 결과는 `docs/releases/v0.1.0-alpha.1.md`.

### Added (album management, M51)
- 앨범 삭제 `DELETE /api/v1/folders/{folder_id}`(OWNER): 모두에게서 즉시 사라지고(목록에서 빠지고 모든 앨범 경로 404) 대기 초대 취소, 오너만 30일 동안 `GET /api/v1/folders/deleted`로 보고 `POST /api/v1/folders/{folder_id}/restore`로 되살림(그 밖의 호출자는 404). 30일 뒤 6시간 주기 정리가 앨범 행·다른 앨범이 쓰지 않는 원본을 삭제(다른 앨범이 가진 원본은 유지, 원본은 커밋 직전 `.system/purge`로 옮기고 커밋 뒤 삭제, 기동 시 복구). **바뀐 점:** 이전의 `DELETE`(보관)는 `POST /api/v1/folders/{folder_id}/archive`로 이동.
- 사진 삭제 권한: OWNER·**CONTRIBUTOR**가 앨범의 모든 사진을 앨범 휴지통으로 옮김(이전: OWNER만). 휴지통 `GET .../trash`·`GET .../trash/{asset_id}/preview`·`POST .../trash/{asset_id}/restore`(같은 asset id, 좋아요·댓글·비공개 상태 복구, `asset_added`; 같은 원본이 다시 올라와 있으면 409 `asset_conflict`). 30일 뒤 좋아요·댓글 삭제로 확정(원본 파일은 이전처럼 유지). **바뀐 점:** 제거 시 좋아요·댓글을 바로 지우지 않음.
- 비공개 사진 `PATCH .../assets/{asset_id}` `{"hidden": bool}`(OWNER·CONTRIBUTOR): VIEWER에게는 모든 읽기 경로에서 보이지 않음. 피드는 보기마다 변환(관리자: `asset_updated`, VIEWER: `asset_removed`/`asset_added`, 비공개 사진의 모든 이벤트는 `asset_removed`), seq 동일, 커서 epoch은 보기별(역할이 VIEWER↔CONTRIBUTOR로 바뀌면 409로 다시 받기, 업그레이드 후 OWNER·CONTRIBUTOR 기기는 한 번 다시 받음). 자산 JSON `hidden`, 폴더 JSON `can_manage_assets`.
- 멤버 목록 `GET .../members`: 읽기 권한자 모두(이전: OWNER만), `is_me`·`is_owner`, 오너에게만 로그인 불가 계정과 `invitations`.
- 내 좋아요 `GET .../assets?liked_by_me=true`(커서 없음, 비공개 규칙 적용, 그 밖의 값 400 `invalid_filter`).
- 관리자: `GET /admin/server/storage` `deleted_albums`, `GET /admin/users/{user_id}/folders` `deleted_owned`(개수만). 삭제된 앨범만 가진 계정은 비활성화 가능. 대시보드: 앨범 삭제/보관 버튼, 삭제 대기 수.
- `/me` `server_features`에 `album_management`. 마이그레이션 **0017**(`folders.deleted_at`, `folder_assets.removed_by_user_id`·`purged_at`·`hidden_at`·`hidden_by_user_id`, 확정 트리거, `cannot_disable_owner` 갱신, `folder_changes` 재구성 — 기존 제거는 확정으로 표시).

### Added (playback copies of videos, M50)
- 동영상 자산마다 재생용 경량본을 백그라운드에서 만듦: MP4(H.264 + AAC), 보이는 방향 기준 최대 1280×720(회전 반영), moov가 mdat 앞(fast start), 위치 등 메타데이터 제거, HDR→SDR(도구가 할 수 있을 때). macOS는 `/usr/bin/avconvert`(`Preset1280x720`, 하드웨어 인코더) 우선, 없으면 `ffmpeg`(`h264_videotoolbox`/`libx264`, 약 2.5Mbit/s, AAC 128k, 최대 60fps). `WITHALBUM_PLAYBACK=off|avconvert|ffmpeg`, `WITHALBUM_AVCONVERT`.
- 자산 JSON `playback`: 동영상이면 `{"status": "pending"|"ready"|"failed"|"unsupported", "bytes", "width", "height", "mime_type"}`(ready일 때만 값), 그 밖(라이브 포토 포함)은 null. 상태가 바뀌면 `asset_updated`. `GET /api/v1/folders/{folder_id}/assets/{asset_id}/playback`: 원본과 같은 권한(UPLOADER 403, 중계·Funnel 허용)·Range/If-Range·첨부·sandbox CSP, `video/mp4`, 준비 전 404 `playback_not_ready`. `/me` `server_features`에 `video_playback`.
- 경량본이 원본의 80%보다 크면 저장하지 않고 `unsupported`(원본 재생). 실패는 10분·40분 뒤 재시도, 세 번째 실패에서 `failed`. 3시간 넘는 영상은 `unsupported`. 도구가 없으면 `unsupported`(도구가 생긴 뒤 다음 기동에서 다시 대기열). 저장장치가 없거나 여유 공간이 모자라면 멈춤, 종료 시 도구를 끝내고 대기 유지.
- 파생 파일 `.system/playback/<sha[:2]>/<sha>.mp4`(백업에 넣지 않음, 없어지면 다시 만듦). 그 원본을 가진 사용 중 동영상 자산이 없어지면 삭제. 기동 시 DB가 ready라고 하지 않는 파일 삭제, 파일이 없거나 크기가 다른 ready는 다시 대기열.
- 관리자 `GET /admin/server/storage`에 `playback`(도구, pending·ready·failed·unsupported 수, `ready_bytes`), 관리 화면 저장 공간에 "재생용 영상" 줄.
- 마이그레이션 **0016**(`blob_playback`, 링크·재링크 트리거 — 업로드 커밋과 같은 트랜잭션에서 대기열, 기존 동영상 백필).

### Security (independent review, M41)
- 위협 모델 `docs/THREAT_MODEL.md`(진입점별 STRIDE·행위자·테스트 대응), 리뷰 결과·외부 리뷰어 안내 `docs/SECURITY_REVIEW_2026-10.md`, `SECURITY.md` 요약.
- 로그인 계정별 실패 한도를 원격(중계·Funnel)과 집(LAN·이 Mac)으로 나눠 셈: 인터넷에서 비밀번호를 틀려도 집에서의 로그인·새 폰 연결은 막히지 않음(`ratelimit.Scope`).
- 서버가 발급한 적 없는 refresh 토큰은 DB 쓰기 잠금 없이 읽기 조회로 거부(인터넷에서 무작위 토큰을 쏟아 업로드를 막는 공격 방지).
- 저장 파일 이름 `..` 거부(SHA-256으로 대체), 다운로드 `Content-Disposition`에 `.`/`..` 미전송.
- `sips` 변환 전 1억 2천만 화소 초과 이미지 거부(압축 폭탄).
- 댓글·앨범 이름·기기 라벨에서 양방향 덮어쓰기 문자(U+202A–U+202E, U+2066–U+2069), 앨범 이름·기기 라벨에서 제어 문자 거부(기존 400 코드).
- 서버가 root로는 기동 거부(`WITHALBUM_ALLOW_ROOT=1`로만 허용).
- CI `security-checks`(govulncheck linux·darwin, staticcheck, gosec, 짧은 퍼즈; PR·매주), 릴리스는 go.mod 최소 버전 대신 최신 안정 Go로 빌드하고 govulncheck 통과 필요.
- 테스트: 라우트 × 호출자 10종 × 경로(direct·relay·funnel) 권한 전수 매트릭스(분류 없는 라우트는 실패), 다른 앨범 ID 교차 검사, 새 퍼즈(sync·소셜 커서, 댓글, 파일 이름, JSON 본문, Upload-Offset, 페어링 페이로드).
- 리팩터: 원격 경로 표 `relayAllowed`/`remoteOnly`를 `httpapi.RemoteAllowed`/`httpapi.RemoteOnly`로 옮김(동작 동일, 테스트용).

### Added (likes, comments and mentions, M49)
- 좋아요(자산·앨범·계정당 1개, `PUT`/`DELETE .../assets/{asset_id}/likes/me` 멱등, `GET .../likes` 누른 사람 표시 이름), 댓글(`GET`/`POST .../comments`, `PATCH`/`DELETE .../comments/{comment_id}` — 수정은 작성자, 삭제는 작성자·앨범 OWNER, 삭제는 흔적 없이 지움), 멘션(본문 `<@user_id>` 토큰 + `mentions` 목록, 쓰는 순간 앨범 읽기 권한자만, 표시 이름은 읽을 때 현재 이름, 권한을 잃은 사람은 일반 텍스트), `GET /folders/{folder_id}/mentionable`, `GET /me/activity`(나를 멘션한 댓글·내 사진의 댓글·좋아요, 커서 페이지). 권한: OWNER·CONTRIBUTOR·VIEWER(새 동작 `react_to_asset`, 삭제 모더레이션 `moderate_comments`), UPLOADER 403, 비멤버·관리자 404.
- 이벤트 피드에 `likes_updated`·`comment_added`·`comment_updated`·`comment_removed`(`comment_id`), 자산 JSON에 `like_count`·`liked_by_me`·`comment_count`(GET /assets, /sync). `/me` `server_features`에 `reactions_comments`. 모르는 이벤트 종류는 건너뛰는 기존 앱과 호환.
- 정리: 멤버 추방·UPLOADER로 변경 시 그 앨범의 좋아요 삭제(+이벤트), 사진 제거 시 좋아요·댓글 삭제, 보관은 유지. 쓰기 속도 제한(좋아요 60회 후 초당 1, 댓글 20회 후 3초당 1, 429), 감사 로그(본문 없음), 댓글 표시 1,000자·멘션 20명.
- 마이그레이션 **0014**(`asset_likes`, `asset_comments`, `comment_mentions`, `idx_assets_uploader`, `folder_changes` 재구성), 0013 위치 열 위에 적용 — 기존 이벤트·위치 값 보존 테스트).

### Added (camera and pixel size of each original, M48)
- 자산 JSON `camera`(`{"make", "model", "lens", "focal_35mm"}`, 각 값은 기록이 없으면 null) 또는 null, `width`·`height`(보이는 방향 기준 픽셀 크기) 또는 null. 읽기 권한자만, UPLOADER 영수증은 그대로. 라이브 포토는 사진 쪽 값. `GET /me` `server_features`에 `asset_camera`.
- `internal/capturetime.ExtractMediaInfo`: EXIF Make/Model/LensModel/FocalLengthIn35mmFilm·Orientation, JPEG SOF 프레임 크기(없으면 EXIF PixelX/YDimension), HEIF 주 항목(pitm·ipma)의 ispe·irot, TIFF ImageWidth/Length, QuickTime `com.apple.quicktime.make/model`·첫 영상 트랙 tkhd 크기와 90° 회전 행렬. 같은 읽기 제한, 출력 가능한 UTF-8 64바이트까지, 크기 1..131072, 퍼즈 `FuzzExtractMediaInfo`. 일련번호·소유자 이름 등 다른 태그는 읽지 않음.
- 촬영 시각 워커가 함께 읽고 새로 알게 되면 `asset_updated`. 마이그레이션 **0015**가 기존 원본을 `media_state = pending`으로 두어 백필. 0013(위치)·0014(좋아요·댓글) 위에 적용.

### Added (access from outside the home through Tailscale Funnel, M47)
- 서버 `-funnel-url https://<machine>.<tailnet>.ts.net` / `WITHALBUM_FUNNEL_URL`(기본 꺼짐, `-tls`·로그인 가능한 관리자 필요): 루프백 전용 두 번째 리스너(`-funnel-listen` / `WITHALBUM_FUNNEL_LISTEN`, 기본 `127.0.0.1:8788`, 루프백 IP만·바인드 후 재확인·`WITHALBUM_LISTEN`과 달라야 함). Tailscale Funnel **TCP 전달**(`tailscale funnel --bg --tcp=443 --proxy-protocol=2 tcp://127.0.0.1:8788`)로 앱의 핀 TLS가 서버까지 그대로 옴(TLS 종료 방식은 미지원). 중계와 같은 경로 분류(앱 경로만, 관리·대시보드·설치 403 `not_available_via_relay` + `"route":"funnel"`), 동시 연결 128.
- `internal/proxyproto`: 선택 PROXY v1/v2 헤더(퍼즈 `FuzzRead`) → 로그인 속도 제한·감사의 클라이언트 IP, 없으면 경로 공용 키 `funnel-unknown`.
- 페어링 페이로드 선택 `public_url`·`public_route=funnel`(`v=1` 유지), 루프백 전용 서버는 `url`도 공개 주소. `withalbum-server tls -funnel-url`, `GET /api/v1/me`의 `public`·`connection_route`, 관리자 TLS 화면의 `public`.
- `POST /api/v1/me/devices/revoke-others`("내 다른 기기 로그아웃", 1 트랜잭션, 감사 `device.revoke_others`).
- 감사 로그 세부에 `route`(relay/funnel). JSON 요청 본문은 30초 안에 받아야 함(모든 리스너).
- 메뉴 막대 앱: "집 밖에서 접속 (Tailscale Funnel)…"(tailscale CLI·설치 방식 감지, 상태 확인·켜기·끄기는 누를 때만, 정책 꺼짐 시 관리 콘솔 링크, 공개 주소 포함 QR), "내부망 격리 점검…"(입력한 사설 주소만 TCP 1회·2초, 막힘/길 열림/열림, 저장·전송 없음). Funnel이 켜지면 에이전트가 `-tls`로 실행되고 관리 화면은 핀 고정 창으로 열림.
- 문서: `docs/FUNNEL.md`(Tailscale 문서 조사 결과·설계·신뢰 모델·앱 계약·한국어 설치 안내), `docs/HOME_NETWORK_ISOLATION.md`(망 분리·게스트망 유선 주의·UPnP/원격 관리/IPv6 점검·pf와 되돌리기·격리 완료 판정 5단계), `SECURITY.md`, `docs/API_v2.yaml`.

### Added (end-to-end encrypted relay for access from outside the home, M35)
- 새 바이너리 `withalbum-relay`(`./relay`, 표준 라이브러리만): 집 서버 터널(키 증명으로 인증)과 앱 연결(랑데부 ID)을 받아 바이트만 이어 줌. TLS 1.3 전용 바깥 TLS(`-cert`/`-key` PEM, 파일이 바뀌면 다시 읽음), 연결·IP·터널·스트림·속도·대역폭·유휴 제한, 내용·IP 없는 JSON 로그(`-log-ips`로만 IP), 사설 주소의 `GET /healthz`(개수만), SIGTERM 시 드레인. 운영: `docs/RELAY_OPERATIONS.md`.
- `internal/relay`: 프로토콜(`WITHALBUM-RELAY/1 CONNECT|SERVE`, CHALLENGE/PROVE), 랑데부 ID = SPKI 핀에서 유도(base32 32자), 바깥 TLS exporter에 묶인 ECDSA P-256 키 증명, 9바이트 헤더 프레임 다중화(스트림당 256 KiB 신용 기반 흐름 제어, FIN/RST, PING), 재연결 지수 백오프+지터 클라이언트, 퍼즈 `FuzzReadFrame`·`FuzzHandshake`.
- 서버 `-relay host:port` / `WITHALBUM_RELAY`(기본 꺼짐, `-tls`·로그인 가능한 관리자 필요, 수신 포트 없음), `WITHALBUM_RELAY_CA_FILE`(사설 CA 중계). 중계로 온 연결은 같은 핀 TLS·같은 ACL, 단 앱 경로만 허용 — `GET /`와 `/api/v1/admin/*`는 403 `not_available_via_relay`. 로그인 속도 제한은 중계가 알려 준 앱 IP 기준(루프백·잘못된 값은 `relay-unknown`).
- 페어링 페이로드에 선택 `relay=<host:port>&rid=<id>`(버전은 `v=1` 유지 — 기존 앱이 v≠1을 거부하므로), `withalbum-server tls -relay`, `GET /api/v1/me`의 `relay`, `GET /api/v1/admin/server/tls`의 `relay`(`connected` 포함).
- 문서: `docs/RELAY_DESIGN.md`(위협 모델, 메타데이터 고지, 프로토콜, 결정, 앱 연동 계약), `SECURITY.md` 중계 절, `docs/API_v2.yaml`.

### Added / Changed (trust hardening, M37)
- 디스크 식별: 볼륨 마커에 `disk_uuid`(macOS `getattrlist` ATTR_VOL_UUID, Linux `/dev/disk/by-uuid` 최선, 그 외 없음)를 `-init-storage`·설치 화면 등록 때 기록. 기동(`storage.Open`)에서 기록된 UUID와 다르면 `ErrDiskMismatch`, 읽을 수 없으면 `ErrDiskUnknown`으로 `SECURITY:` 안내와 함께 거부(복사된 마커·복제 디스크). 이전 버전 마커는 서버가 첫 기동 때 잠금을 잡은 뒤 그 디스크의 UUID를 채택하고 로그를 남김(`verify` 등 읽기 명령은 마커를 바꾸지 않음). 새 플래그 `-adopt-disk`(서버 중지 필요, 잠금): 의도적으로 옮긴 디스크를 라이브러리 디스크로 다시 기록. 이전 버전 바이너리는 새 필드를 무시(형식 1 유지).
- **동작 변경:** 실행 중 저장소 확인(`Volume.Check`)이 한 번 실패하면 그 프로세스에서는 계속 실패(503 `storage_unavailable`, health `unavailable`) — 디스크를 다시 연결해도 재시작 전까지 쓰지 않음. 혼돈 시험에서 같은 장치 번호로 재연결되면 health가 `ok`로 돌아오지만 DB 핸들·인스턴스 잠금은 분리된 마운트의 것이던 문제를 수정. 저장소가 사라져 세션 확인이 실패하면 500 대신 503 `storage_unavailable`.
- `backup -keep N`: 새 스냅샷이 완성된 뒤 가장 오래된 완성 스냅샷부터 지워 N개 유지(먼저 `.partial-pruned-<id>`로 rename, 공유 원본은 유지, 실패해도 새 스냅샷은 유효·JSON `pruned`/`prune_error`, 종료 코드 1).
- `scripts/install-backup-macos.sh`(매일 `backup -keep N` + 선택 주간 `verify -hash` LaunchAgent, `--print`·`--uninstall`), `scripts/restore-drill.sh`(백업 → `restore -check` → 임시 루트 복원 → `verify -hash` → 임시 포트 기동 확인, `--demo`).
- `scripts/chaos-macos.sh` + `tools/chaos`: hdiutil 스파스 디스크 이미지 위 혼돈 시험(SIGKILL 본문 중·장애 지점, 강제 분리, 재연결·장치 번호 변경, 가득 참, SIGTERM, 복사 마커, 디스크 없는 기동) — 100회 결과 `docs/CHAOS_RESULTS.md`. 장애 지점 정지는 `-tags chaos` 시험 빌드에서만(`server/chaos_on.go`; 기본 빌드는 `chaos_off.go`로 nil).
- `scripts/perf-bench.sh` + `tools/perf`: 합성 10만·50만 자산 측정 `docs/PERFORMANCE.md`. 질의 계획 회귀 테스트(`queryplan_test.go`). 빠진 인덱스는 없었음; 50만 원본에서 기동 재조정이 약 45초(파일 시스템 한계)로 기록.
- README Known limitations·INSTALL_MACOS·MACMINI_E2E_CHECKLIST 5장·DASHBOARD_CHECKLIST·BACKUP_RESTORE·SECURITY·API_v2(health `unavailable` 유지, 인증 경로 503) 갱신.

### Added (storage totals: originals stored once)
- `GET /api/v1/admin/server/storage`에 `usage`(SERVER_ADMIN, 합계만·앨범별 없음): `stored_originals`·`stored_bytes`(pool에 실제로 저장된 원본, SHA-256당 1개), `album_copies`·`album_bytes`(앨범이 담은 대로 센 원본 수·바이트 — 보관된 앨범 포함, 라이브 포토 영상 포함), `dedup_saved_bytes`(같은 바이트를 한 번만 저장해서 아낀 용량). 읽지 못하면 `usage` 없음. 관리 화면 저장 공간에 "저장된 원본 · 중복 제거로 아낀 용량" 줄.
- 테스트 `TestSameBytesStoredOnce`: 같은 바이트를 같은 앨범에 반복(다른 키·같은 키 재시도·업로드 세션·다른 계정), 다른 앨범, 다른 계정의 앨범, UPLOADER, 라이브 포토 두 앨범으로 보내도 pool 파일 1개·디스크 사용량 불변·`blobs` 행 1개·임시 영역 비어 있음, 같은 앨범은 `already_present`(새 자산·이벤트 없음), 다른 앨범은 새 자산이 같은 원본을 가리킴, UPLOADER는 처음 보는 바이트와 같은 202. 중복 저장 버그는 발견되지 않음(동작 변경 없음).

### Added (photo and video location, M46)
- 촬영 위치: 자산 JSON `location`(`{"lat", "lon", "accuracy_m"}` WGS 84 도·미터, 정확도 없으면 null) 또는 null(없음·아직 안 읽음·숨김). 라이브 포토는 사진의 위치, 없으면 영상의 위치. 읽기 권한자(OWNER·CONTRIBUTOR·VIEWER)만, UPLOADER는 영수증만(변경 없음).
- `internal/capturetime.ExtractLocation`: JPEG/TIFF/HEIF EXIF GPS IFD(위도·경도 유리수 + N/S·E/W, `GPSHPositioningError` = 정확도, `GPSStatus` V는 무시), QuickTime/MP4 `com.apple.quicktime.location.ISO6709`(+ `…accuracy.horizontal`)·`udta/©xyz`(ISO 6709 도·도분·도분초, WGS 84 외 CRS 거부). 범위 밖·분모 0·분/초 60 이상·0°,0°는 없음. 고도·방향·속도는 읽지 않음. 1e-7도로 반올림. 같은 읽기 제한, 퍼즈 `FuzzExtractLocation`·`FuzzISO6709`, 테스트 픽스처 `internal/capturetime/geotest`(합성 좌표만).
- 촬영 시각 워커가 위치도 읽음(커밋 후). 새로 알게 되면 `asset_updated`(원본 자산 + 그 영상을 구성으로 가진 라이브 포토). 마이그레이션 0013이 기존 원본을 `location_state = pending`으로 두어 백필.
- 앨범 설정 `PATCH /api/v1/folders/{id}` `{"hide_location": bool}`(OWNER만, 감사 `folder.set_hide_location`, 새 권한 동작 `update_album_settings`): 켜면 멤버에게 `location: null`, 오너는 계속 봄. 값이 바뀌면 위치가 있는 자산마다 `asset_updated`, 같은 값이면 아무것도 쓰지 않음. 폴더 JSON `hide_location`(읽기 권한자만, `member_count`와 같음). 원본의 GPS 태그는 그대로(내려받으면 파일에서 읽을 수 있음 — SECURITY.md).
- 계정별 설정 `PATCH /api/v1/me/settings` `{"hide_my_location": bool}`(감사 `user.set_hide_my_location`), `GET /me`에 `settings.hide_my_location`: 켜면 그 계정이 올린 사진의 위치가 모든 앨범에서 다른 사람(앨범 오너 포함)에게 null, 본인은 봄(앨범 오너가 숨긴 앨범은 예외 없이 멤버에게 null). 값이 바뀌면 영향받는 자산마다 `asset_updated`.
- 미리보기 JPEG에 EXIF·위치 없음을 테스트로 확인(내장 미리보기, sips 변환, 메타데이터를 복사하는 변환기 흉내).
- `GET /me` `server_features`에 `asset_location`.
- 마이그레이션 0013: `blobs.location_state`·`location_lat`·`location_lon`·`location_accuracy_m`(CHECK: 둘 다 있거나 둘 다 없음, 범위, 정확도 > 0), 부분 인덱스 `idx_blobs_location_pending`, `folders.hide_location`, `users.hide_my_location`.

### Added (macOS menu bar app + DMG, M32)
- `macos/`: 메뉴 막대 앱 "WithAlbum Server"(Swift Package, SwiftUI `MenuBarExtra`, macOS 13+, arm64+x86_64, `LSUIElement`). 번들 `Contents/Helpers/withalbum-server`에 유니버설 서버. 서버는 `scripts/install-macos.sh`와 같은 사용자 LaunchAgent(`org.withalbum.server`, `RunAtLoad`·`KeepAlive`·`ThrottleInterval` 30, `~/Library/Logs/WithAlbum` 0700, `WITHALBUM_CONFIG`·`WITHALBUM_ROOT` 그대로)로 실행하고 `launchctl bootstrap|bootout|kickstart`로 관리. 로그인 시 시작을 끄면 plist를 `~/Library/Application Support/WithAlbum/ServerApp/`로 옮김.
- 상태: 기존 `GET /api/v1/health`(설치 모드는 `/setup` 200)와 `launchctl print`만 사용(새 API 없음). 정상 실행 중·무결성 경고·저장 중단·설치 필요·시작하는 중·시작하지 못함(error.log 마지막 오류)·멈춤·관리하지 않는 서버. 프록시를 쓰지 않음.
- 설치 코드: 설치 모드에서 이 Mac의 error.log 마지막 `SETUP: open` 줄을 읽어 표시·복사(어디에도 보내지 않음), 루프백 URL만.
- LAN 접속 허용: 저장소 등록 + 정상 실행 중일 때만, 이 Mac 인터페이스의 사설 주소(RFC 1918, fc00::/7)만 골라 `-tls -allow-lan`. 주소 규칙은 서버 `scopeOf`·스크립트 `--lan` 패턴과 같고, 공유 픽스처 `macos/Tests/Fixtures/listen_scope_cases.json`을 Go(`server/listen_shared_test.go`)와 Swift 테스트가 함께 검사. LAN 동안 상태 확인·관리 화면 창은 `withalbum-server tls -json`의 SPKI 핀이 같은 인증서만 믿음. 페어링 QR(CoreImage).
- 기존 스크립트 설치 감지: 다른 실행 파일을 가리키는 plist는 덮어쓰지 않고 "이 앱으로 관리 전환"(저장소·설정·환경 변수·LAN 주소 유지, 규칙에 맞지 않는 LAN 주소는 루프백으로). DMG·앱 이동(translocation) 경로에서는 등록 거부.
- `scripts/build-macos-app.sh`: 서버 arm64/amd64(`CGO_ENABLED=0 -trimpath -ldflags "-s -w -X main.version"`) + `lipo`, Swift release 빌드(디버그 맵 심볼 strip), Info.plist·LICENSE·NOTICE·`third_party/` 포함, ad-hoc 서명, `--self-check`, 빌드 경로 누출 검사, `hdiutil` UDZO DMG(Applications 링크) + `.sha256`. 서명 없음.
- `scripts/sign-notarize-macos.sh`: `WITHALBUM_SIGN_IDENTITY`(Developer ID Application)·`WITHALBUM_NOTARY_PROFILE`(사람이 `xcrun notarytool store-credentials`로 저장한 키체인 프로필)만 받음. hardened runtime, 예외 없는 entitlements, 앱 공증·staple → DMG 서명·공증·staple → `spctl`. 암호·키 인자 없음. DMG는 GoReleaser가 아닌 관리자 수동 단계(`docs/RELEASING.md` "macOS DMG").
- 테스트: `cd macos && swift test`(29: plist 생성·XML 이스케이프·plutil, 스크립트 plist 감지·전환, 주소 규칙·공유 픽스처, health·launchctl·설치 코드·tls JSON 파싱, P-256 SPKI 핀, 컨트롤러 dry-run 파일 동작, 문구 규칙). `.gitignore`에 `macos/.build/`·`*.dmg`.

### Added (idempotent album creation, video duration)
- `POST /api/v1/folders`에 선택 헤더 `Idempotency-Key`(업로드와 같은 형식 `^[A-Za-z0-9._:-]{1,128}$`, 계정·세션 기기 범위). 같은 키+같은 이름(trim 후) 재시도는 새 폴더를 만들지 않고 처음 만든 폴더를 201 + `Idempotency-Replayed: true`로 돌려줌(역할·`member_count`는 지금 기준, 보관됐으면 404 `folder_not_found`). 같은 키+다른 이름 422 `idempotency_key_reused`, 형식 오류 400 `invalid_idempotency_key`. 재시도도 새 요청처럼 권한 판정(생성 권한이 없어졌으면 403). 같은 키 동시 요청은 폴더 하나(BEGIN IMMEDIATE 트랜잭션 안에서 조회·기록). 키는 30일(업로드 영수증과 같은 정리). 헤더가 없으면 이전과 같음.
- 동영상 재생 시간: 자산 JSON `duration_ms`(정수 ms, 버림, 모르면·영상 아님·아직 안 읽음 null)와 라이브 포토 `components[].duration_ms`. 라이브 포토 자산 자체의 `duration_ms`는 항상 null(원본이 사진; 영상 길이는 구성에). `internal/capturetime.Duration`: QuickTime/MP4 `moov/mvhd`(version 0/1, timescale), mvhd duration이 0인 조각 MP4는 `mvex/mehd`, 무한(all ones)·timescale 0·1주 초과는 모름. 촬영 시각과 같은 읽기 제한·퍼즈 `FuzzDuration`.
- 촬영 시각 워커가 재생 시간도 읽음(커밋 후, 업로드 경로 불변). 새로 알게 되면 `asset_updated`(촬영 시각과 같이 찾으면 한 번) — 영상 원본을 가진 자산 + 그 영상을 `paired_video` 구성으로 가진 자산. 마이그레이션 0012가 기존 원본을 모두 `duration_state = pending`으로 두어 백필(이미 정해진 `captured_at`은 그대로, 사진은 이벤트 없음).
- `GET /me` `server_features`에 `folder_create_idempotency`, `asset_duration` 추가.
- 마이그레이션 0012: `folder_create_receipts`(user·device·key PK, 폴더 삭제 시 함께 삭제), `blobs.duration_state`·`blobs.duration_ms`, 부분 인덱스 `idx_blobs_duration_pending`.

### Added (Live Photos: still + paired video as one asset)
- 라이브 포토 묶음 업로드: `POST /folders/{id}/bundles`(`kind: live_photo`, 구성 `still` 1 + `paired_video` 1, `Idempotency-Key`), `GET|DELETE /folders/{id}/bundles/{bid}`, `POST .../bundles/{bid}/complete`. 각 구성은 기존 재개 업로드 세션(`PATCH /uploads/{uid}`)으로 보냄. 완료 시 두 파일 SHA-256·크기 재계산(틀린 구성만 offset 0, 422 `hash_mismatch` + `role`), 형식(사진 HEIC/HEIF/JPEG, 영상 QuickTime/MP4 아니면 415 `unsupported_component_type`), Apple content identifier 비교(둘 다 있고 다르면 422 `pairing_mismatch`, 하나라도 없으면 `pairing: unverified`로 보관). 두 원본이 pool에 들어간 뒤 한 트랜잭션(권한·볼륨 재확인)에서 커밋 — 그 전에는 자산·이벤트·영수증 없음.
- 중복 규칙(폴더 기준): 새 사진 → 201 `created`; 같은 사진만 있는 자산 → 영상을 붙여 200 `upgraded`(같은 asset_id, `asset_updated`, 감사 `asset.attach_component`); 같은 사진+같은 영상 → 200 `already_present`; 같은 사진+다른 영상 → 409 `component_conflict`(기존 원본 불변). UPLOADER는 언제나 같은 202 영수증(충돌이면 별도 자산으로 보관).
- 자산 JSON에 `media_kind`(항상), 라이브 포토만 `pairing`·`components`(`[{"role":"paired_video","sha256","bytes","mime_type","filename"}]`). `GET /folders/{id}/assets/{aid}/components/paired_video`(원본과 같은 헤더·Range). `POST .../assets/check`의 present 항목에 `paired_sha256`(라이브 포토만). `GET /me`에 `server_features: ["live_photo_bundles"]`. 업로드 세션 응답에 `bundle_id`·`role`(구성 세션만, 그 세션의 complete/DELETE는 409 `upload_in_bundle`).
- 마이그레이션 0011: `upload_bundles`, `upload_sessions.bundle_id`·`role`(+ 묶음·구성 만료를 함께 늘리는 트리거), `asset_components`, `assets.pairing_state`, `upload_receipts` 재생성(`result`에 `upgraded`, `paired_sha256`).
- `internal/livephoto`(+ 테스트용 `livephototest`): HEIC/JPEG EXIF MakerNote Apple 태그 0x0011, MOV `com.apple.quicktime.content.identifier`. 컨테이너 읽기는 `internal/capturetime`의 경계 있는 리더 재사용(`ExifTIFF`, `QuickTimeString` 추가, 기존 추출 동작 불변). 퍼즈 `FuzzStillIdentifier`·`FuzzVideoIdentifier`.
- 만료·복구: 버려진 묶음은 구성 세션·부분 파일과 함께 정리, 기동 시 구성 하나의 바이트가 사라지면 그 구성만 offset 0. 복원은 열린 묶음도 폐기. `verify`는 영상 원본 손상 시 자산과 `role: paired_video`를 보고하고, 영상 행이 없는 라이브 포토를 경고(`live_photos_without_video`).
- 대시보드: 앨범 사진 타일에 작은 "라이브" 표시와 접근성 이름("라이브 포토", 짝 확인 안 됨).

### Added (asset metadata: capture time, uploader name, member count)
- 자산 응답(`GET /folders/{id}/assets` 스냅샷, `GET /folders/{id}/sync`의 `assets`)에 `captured_at`(촬영 시각, nullable)과 `uploaded_by_name`(올린 사람 표시 이름, nullable) 추가. 폴더 응답(`GET /folders`, `GET /folders/{id}`, 생성·초대 수락 응답)에 `member_count`(오너 + 로그인 가능한 활성 멤버, 대기 초대 제외) 추가 — `can_read`일 때만 있음(UPLOADER에게는 키 자체가 없음). 새 라우트 없음, 비멤버·관리자 404와 UPLOADER 403/202 영수증 불변.
- `captured_at`: 서버가 원본에서 읽은 값만. 형식 세 가지 — `2026-10-19T14:03:22+09:00`(현지 시각+오프셋), `2026-10-19T05:03:22Z`(오프셋 없는 순간, 동영상 mvhd), `2026-10-19T14:03:22`(시간대 없는 현지 시각, EXIF OffsetTimeOriginal 없음). 모르면 null, 업로드 시각으로 대체하지 않음.
- `internal/capturetime`: 순수 Go 추출기 — JPEG/TIFF EXIF(DateTimeOriginal + OffsetTimeOriginal), HEIF/HEIC/AVIF(meta/iinf/iloc의 Exif 항목, 파일 오프셋·idat), QuickTime/MP4(`com.apple.quicktime.creationdate`, 없으면 mvhd). io.ReaderAt로 최대 1MiB·4096회 읽기, 상자 2048개·IFD 항목 1024개·세그먼트 128개 제한, 64비트 mdat는 건너뜀(읽지 않음). 손으로 만든 테스트 픽스처(실제 사진 없음)와 퍼즈 테스트 `FuzzExtract`.
- 촬영 시각 워커(`internal/httpapi/captures.go`): 커밋 후 백그라운드에서 읽음(업로드 경로·응답 시간은 새 바이트와 기존 바이트가 같게 유지). 찾으면 그 원본의 모든 폴더 링크에 `asset_updated` 이벤트, 못 찾으면 이벤트 없음. 마이그레이션 0010이 기존 원본을 모두 `pending`으로 두어 같은 워커가 백필(DB 상태라 재시작 안전, 저장장치가 없으면 대기, 읽을 수 없는 원본은 "모름"으로 정리).
- 마이그레이션 0010: `blobs.capture_state`(pending/done), `blobs.captured_at`, `blobs.captured_utc`(정렬용 UTC 순간), 부분 인덱스 `idx_blobs_capture_pending`. 촬영 시각은 바이트의 속성이라 blob에 저장(같은 원본의 모든 자산이 공유).
- 대시보드 앨범 상세: 사진 타일의 제목·접근성 이름에 촬영 시각(없으면 "추가" 시각)과 올린 사람, 오너가 아닌 읽기 권한자의 머리 줄에 "멤버 N명".

### Added (invitation decline)
- `POST /api/v1/invitations/{invitation_id}/decline`: 초대받은 계정이 본인 세션으로 초대를 거절(본문 없음, 204). 수락과 같은 판정 — 없는 ID 404 `invitation_not_found`, 다른 계정(서버 관리자·오너 포함) 403 `forbidden`, 이미 수락·취소·만료·거절·앨범 보관·보낸 사람이 더 이상 오너가 아님 410 `invitation_gone`(아무것도 쓰지 않음). BEGIN IMMEDIATE 1 트랜잭션에서 상태 `declined` + 감사 로그 `invitation.decline`(앨범·역할·보낸 사람, 토큰·비밀 없음). 정책 표 `AccessSession`.
- 마이그레이션 0009: `folder_invitations.status` CHECK에 `declined` 추가(테이블 재생성, 행·열·인덱스·외래 키 유지). 대기 초대 부분 UNIQUE 인덱스는 `pending`만 다루므로 거절 후 오너가 같은 계정을 다시 초대할 수 있음.
- 대시보드 "받은 초대"에 "거절" 버튼(확인 대화상자). 오너의 대기 초대 목록(`GET /folders/{id}/invitations`)과 앨범 상세의 "초대 대기" 행에서는 거절된 초대가 빠짐(따로 "거절함" 표시 없음).

### Changed (dashboard design v2, D-05/06/07)
- 사용자(D-07): 표 열을 이름·역할·상태·기기·마지막 접속·앨범 생성 허용으로. 기기·마지막 접속은 기존 `GET /admin/users/{uid}/devices`(로그인된 기기, 마지막 로그인·연결 갱신 시각)를 계정마다 불러 계산(동시 4개, API 변경 없음). 필터 칩·검색·"…" 열 대신 이름을 눌러 관리 패널. 상태 태그(활성·정지·로그인 불가), 52×32 스위치, 안내 카드 2개. 사용자 추가 대화상자는 이름·아이디·임시 비밀번호만(일반 사용자·앨범 생성 꺼짐으로 생성, 권한은 표에서 변경). 가입 요청·승인은 서버에 없어 표시하지 않음.
- 앨범(D-05/06): 왼쪽 메뉴 "내 앨범" 아래 앨범 목록, 이동 경로 제거, 제목 아래 "사진 N장 · 멤버 N명"(오너가 아니면 역할부터, 영상·기타는 있을 때만), "최근 추가순", 넓은 사진 카드 + "멤버" 카드(작은 역할 태그, 초대는 "초대 대기 · N일 남음", 관리 도구는 "⋯" 아래). 머리의 방패 "원본 N장 보관됨"은 넣지 않음(자산 목록은 서버 재검증 결과가 아님).
- 초대 대화상자: 닫기(X), "누구를 초대할까요"(관리자 오너: 이미 멤버·초대 대기 계정은 고를 수 없게 표시), 처음 역할 "보기", 7일 만료 안내 상자, 보낸 뒤 버튼이 "OO 님에게 초대를 보냈어요 · 닫기"로 바뀜. 역할 설명 갱신(업로드 전용은 자기가 보낸 사진도 볼 수 없음).
- 역할 표시 "소유자" → "오너". 입력·선택 상자는 안쪽 테두리, 포커스 시 안쪽 2px 포커스 색(강제 색상 모드에서는 외곽선).

### 요약
- Mac mini 우선 셀프호스팅 서버의 첫 실험판: SQLite 메타데이터, SHA-256 원본 보관(원자적 커밋·기동 재조정), 계정·기기 세션(Argon2id, 회전 refresh), 앨범 ACL(OWNER/CONTRIBUTOR/VIEWER/UPLOADER)·초대·소유권 이전, sync API v2(cursor·tombstone·멱등 업로드), 재개 업로드, HEIC/영상 프리뷰(선택 도구), 백업·복원·무결성 검사, TLS·LAN 게이트, 내장 관리 화면과 설치 화면.
- 공식 API 규격: `docs/API_v2.yaml` (2.0.0-draft).
- 실험판입니다: 인터넷 공개 금지, 대체 불가능한 원본의 유일한 보관소로 쓰지 말 것, 서명·공증되지 않은 macOS 바이너리. 자세한 제약은 README "Known limitations".

### Added (release prep, M18)
- 토큰 응답 `session_expires_at`: 세션 절대 만료(로그인 + 90일). 로그인과 모든 refresh(유예 refresh 포함) 응답에서 같은 값이며 `refresh_expires_at`은 이 값을 넘지 않음. 앱은 더 이상 로그인 시각으로 계산할 필요 없음.
- 원본 다운로드 Range 규격 명시(`docs/API_v2.yaml`): 단일 범위 206 + `Content-Range`, 끝 초과 범위는 마지막 바이트로 제한, 접미 범위, 여러 범위는 `multipart/byteranges`, 만족 불가·형식 오류·bytes 외 단위는 416 + `Content-Range: bytes */<크기>`(본문은 짧은 text/plain), `If-Range`(Last-Modified), 304. 접근 검사가 먼저(UPLOADER 403·비멤버 404 불변). 테스트 `TestOriginalRange`로 고정. 동작 변경 없음.
- API 규격 Sync model 문단에 `asset_updated` 이벤트(적용 규칙 포함) 추가.
- 릴리스 패키징: `NOTICE`, `third_party/go-modules/`(링크되는 Go 모듈·표준 라이브러리 라이선스, `scripts/third-party-licenses.sh`로 생성·`--check`), `third_party/seed-design/`(Apache-2.0 전문). 압축 파일에 CHANGELOG·SECURITY·백업/실기기 점검 문서 포함.
- `scripts/release-dryrun.sh`: GoReleaser 없이 같은 5개 압축 파일과 `checksums.txt`를 저장소 밖에 만들고 대상·플래그·버전 문자열·포함 파일·경로 누출을 검사.
- `docs/MACMINI_E2E_CHECKLIST.md`: Mac mini 실기기 점검 절차와 결과표.

### Changed (release prep, M18)
- `.goreleaser.yaml`: `-trimpath`, `mod_timestamp`, 라이선스 확인 훅, `release.prerelease: "true"`·`draft: true`(이전 `auto`는 접미사 없는 태그를 정식 릴리스로 냈을 것).
- `release.yml`: `vX.Y.Z-접미사` 태그만, 형식 검사·`docs/releases/<태그>.md` 필수·gofmt·vet·`-race` 테스트·라이선스 확인 후 초안 prerelease. `ci.yml`에 라이선스 확인.
- `scripts/install-macos.sh`: 저장소 인자 생략 시 설치 화면이 등록한 설정 파일의 저장소를 사용(LaunchAgent에 `WITHALBUM_ROOT` 없음, `WITHALBUM_CONFIG` 전달), 미등록이면 설치 모드 안내(코드는 0700 로그에만), 설정 파일과 다른 루트를 주면 경고, `--lan ADDR:PORT`(`-tls -allow-lan`, 관리자 필요), `ThrottleInterval` 30초.

### Changed (upload contract fixes)
- 커밋된 `Idempotency-Key`로 업로드 세션을 다시 만들 때(세션이 24시간 만료·정리·완료 후 취소되었거나 단일 요청 업로드의 키) 409 `upload_already_committed` 대신 **저장된 커밋 결과**를 단일 업로드 재응답과 같은 형태로 돌려줌: 읽기 권한자 201 `created`/200 `already_present` + `asset_id`, UPLOADER 202 영수증(`asset_id` 없음), `Idempotency-Replayed: true`, 세션은 만들지 않음. 현재 역할 기준(권한을 잃었으면 403/404). 결과는 영수증을 찾은 같은 트랜잭션에서 읽음(`meta.UploadCommittedError`). 영수증 보존 기간(30일)이 지나면 새 요청 — 새 세션, 커밋은 `already_present`.
- `asset_updated` 이벤트의 `uploader_device_id`: 비어 있던 값 대신 그 자산을 그 폴더에 올린 업로드의 기기 라벨(같은 자산의 `asset_added`와 같은 값). `asset_removed`는 계속 "".
- 문서: 앱 임시 사본 정리 조건을 "원격 원본 SHA-256 검증 완료 + `preview_status`가 `pending`이 아님(`failed`/`unsupported`면 앱이 자체 썸네일 보관)"으로 `CLAUDE.md`·`docs/API_v2.yaml`·`docs/CLIENT_SYNC_STATES.md`에서 통일. `CLIENT_SYNC_STATES.md`에 NEEDS_ATTENTION(자동 재시도 금지 사유와 사용자 조치 → READY)·RETRY_WAIT·READY→HASHING 전이 반영.

### Added (M24, setup screen on this Mac)
- 설치 모드: 등록된 저장소가 없거나(기본 루트·`WITHALBUM_ROOT`가 미등록) 관리자가 없을 때, **평문 루프백 리스너에서만** 설치 화면(`/setup`)을 제공. `-tls`·`-allow-lan`·비루프백 주소에서는 설치 모드로 뜨지 않음. 별도 라우트 표(`httpapi.SetupRoutes`)로 정상 라우트 표와 분리.
- 1회용 설치 코드: 콘솔에만 출력, 12자(60비트), 메모리에 SHA-256만, 30분, 첫 정답에 소모, 5회 오입력 시 잠김(재시작 필요), 상수시간 비교. 코드 입력 전에는 어떤 정보도 응답하지 않음. 설치 세션 쿠키(HttpOnly, SameSite=Strict, Path=/setup, 1시간) + CSRF 헤더, JSON 전용, 다른 출처(Origin/Sec-Fetch-Site) 거부, 기존 Host 검사(421) 유지, 해시 기반 CSP.
- 저장장치 선택: macOS `/Volumes`(마운트 안 된 폴더는 선택 불가, 시스템 보조 볼륨 제외), 홈 폴더(시스템 디스크 경고), 직접 입력한 기존 폴더, `WITHALBUM_ROOT`가 있으면 그 폴더만. 파일 시스템·여유/전체 공간·기존 WithAlbum 데이터·쓰기 테스트. 사용자가 명시적으로 요청할 때만, 고른 디스크 바로 아래 `WithAlbum` 폴더 하나를 마운트 재확인 직후 생성.
- 등록 후 같은 프로세스에서 정상 기동 순서(`openApp`: 볼륨·잠금·메타데이터·재조정)를 실행하고 잠금을 유지, 관리자 생성(`ClaimBootstrap`, 감사 `account.bootstrap_claim` + `setup.complete`, `via=setup`) 후 요청 핸들러를 정상 API로 원자적 교체. 재시작 불필요.
- 사용자 설정 파일(`WITHALBUM_CONFIG`, 기본 `os.UserConfigDir()/WithAlbum/server.json`, 0600): 설치 화면이 고른 루트와 볼륨 ID. `WITHALBUM_ROOT`가 없을 때 서버·콘솔 명령이 사용하고 볼륨 ID를 고정. 설정 파일의 루트가 없으면 종료(fail closed).

### Changed (M23 follow-up, D-05/06/07)
- 사용자(D-07): 전체·앨범 생성 허용·정지 필터 칩, 이름·아이디 검색, 표(사용자·역할·앨범 생성 허용 스위치·상태·관리), 사용자 추가 대화상자(브라우저에서 만든 초기 비밀번호, 역할, 앨범 생성 허용), 생성 후 "앨범에 초대하기" 안내. 목록 API에 없는 기기 수·참여 앨범·최근 접속·가입 요청은 표시하지 않음.
- 앨범(D-05/06): 목록 → 앨범 상세(`#album/<id>`): 사진·영상 개수(자산 목록에서 계산), 최근 사진 미리보기(세션으로 받은 이미지를 blob: URL로 표시, 대시보드 CSP `img-src blob:`), 멤버와 역할·수락 대기 초대(OWNER), 앨범 설정(소유권 이전·보관), 파일 보내기 테스트. UPLOADER는 사진·수량을 보지 않음.
- 초대 대화상자: SERVER_ADMIN 오너는 관리자 계정 목록에서 선택, 일반 오너는 상대의 사용자 ID 입력(사용자 검색 API 없음). 역할 이름·설명을 실제 권한대로: 참여(보기·원본 받기·올리기, 사진 제거와 멤버 관리는 소유자만), 보기(보기·원본 받기), 업로드 전용(자기 사진만 제출). "기기 · 내 계정"에 내 사용자 ID와 복사 버튼.

### Changed (M23, dashboard design)
- 내장 관리 화면을 SEED Design 토큰 기반 "보관 그린" 디자인으로 재구성: 상단 바(로고·서버 상태 칩·사용자), 왼쪽 관리 메뉴(개요·내 앨범·기기 / 관리자: 저장장치·사용자·백업·복구·서버 설정, 주소 `#해시`로 이동·뒤로 가기), 카드 본문, 라이트/다크(`prefers-color-scheme`), 시스템 서체, 인라인 SVG 아이콘, 터치 44px, 모든 입력에 보이는 라벨. 기존 기능은 모두 유지.
- 저장장치 오류 화면: `health`·`/admin/server/storage`의 `storage: unavailable`이면 상단 "저장 중단됨" 칩, 개요 상태 카드(모든 사용자), 저장장치 화면 경고·점검 결과·다시 시작 단계·재검사(관리자). API 변경 없음.
- 공통 상태 카드(무슨 일·데이터 안전·재시도·다음 행동): 디스크 분리, 서버 오프라인, 세션 만료, 권한 변경, 초대 만료, 빈 앨범, 원본 검증 실패.
- 문구 규칙: "업로드 완료" 제거. 파일 보내기 테스트는 브라우저에서 계산한 SHA-256을 `X-Content-SHA256`으로 보내고, 서버 결과가 일치할 때만 방패 아이콘과 "원본 보관됨"을 표시(업로드 전용 앨범은 "서버가 받았어요"). 테스트 `TestDashboardDesignRules`가 문구·아이콘 접근성·원격 리소스·이모지·다크 토큰을 고정.
- SEED Design(Apache-2.0) 토큰 출처를 `docs/OPEN_SOURCE_DECISIONS.md`에 표기.

### Added (M22, resumable uploads / HEIC and video previews)
- 재개 가능한 업로드 세션: `POST /api/v1/folders/{id}/uploads`(전체 `bytes`·`sha256`·`filename`, `Idempotency-Key` 필수), `GET|PATCH|DELETE .../uploads/{uid}`, `POST .../uploads/{uid}/complete`. 세션은 만든 계정·세션 기기·폴더에만 보이고 그 밖에는 404 `upload_not_found`. 같은 키·같은 내용 재생성은 같은 세션(200), 다른 내용 422, 이미 커밋된 키 409 `upload_already_committed`. 생성 시 전체 크기만큼 여유 공간을 예약(다른 열린 세션의 남은 바이트 포함, 부족하면 507), 단일 요청 업로드도 예약분을 침범하지 않음. 청크는 `Upload-Offset`이 현재 오프셋과 같아야 하고(아니면 409 `offset_mismatch`+현재 오프셋), 선택 `X-Chunk-SHA256` 불일치는 422 `chunk_hash_mismatch`(버림), fsync 후 오프셋 기록. 해시 없는 청크가 끊기면 도착분 보존. 같은 세션 동시 요청 409 `upload_busy`. 완료 시 저장 파일 전체를 다시 해시해 선언과 비교(불일치 422 `hash_mismatch`, 세션 0부터), 단일 업로드와 같은 커밋 경로(트랜잭션 안 권한·볼륨 재확인, 영수증, UPLOADER 202). 완료 재시도는 저장된 결과(`Idempotency-Replayed: true`). 계정당 열린 세션 16개(429 `too_many_uploads`), 세션당 최대 64GiB, 청크 최대 512MiB, 24시간(마지막 변경 기준) 만료 후 6시간 주기 정리에 합류. 기동 시 부분 파일을 기록 오프셋으로 절단·바이트 잃은 세션 삭제·고아 부분 파일 삭제.
- HEIC/영상 프리뷰: 선택적 외부 변환기(macOS `sips`, `ffmpeg`; `WITHALBUM_PREVIEW_TOOLS`/`WITHALBUM_SIPS`/`WITHALBUM_FFMPEG`). 해당 형식은 `preview_status: "pending"`으로 커밋되고 백그라운드 워커가 변환 후 `ready`/`failed`를 기록하며 그 바이트를 가진 모든 폴더에 `asset_updated` 이벤트를 남김. 도구가 없으면 `unsupported`(원본만 보존). 자산·업로드 결과에 `preview_status` 추가.
- 업로드 MIME 판별에 ISO BMFF 브랜드 추가(`image/heic`, `image/heif`, `image/avif`, `video/quicktime`, `video/mp4`, `video/3gpp`).
- 마이그레이션 0008: `upload_sessions`, `assets.preview_state`.

### Fixed (M22)
- 같은 바이트의 동시 업로드에서 pool 승격(`Promote`)이 다른 업로드가 방금 넣은 정상 파일을 손상 파일로 오인해 orphans로 격리하고, 그 사이 pool 경로가 비어 동시 커밋이 500(`storage_failed`/`metadata_write_failed`)으로 실패할 수 있던 경쟁 조건(M17에서 1/16 관찰된 ConcurrentUploads 간헐 500의 원인). 승격을 pool 접두 디렉터리 단위로 직렬화.
- UPLOADER가 응답 시간으로 "이미 있던 바이트"를 추정할 수 있던 차이(바이너리 스모크 중앙값 약 7.7ms → 0.5ms 이내): pool·preview 접두 디렉터리 256개를 시작 시 미리 만들고, 이미 있는 바이트의 승격도 같은 디렉터리에 이름 추가·삭제(하드 링크) 후 동기화. 남은 링크는 기동 재조정이 정리.

### Added (M17, admin / owner web UI)
- 내장 웹 관리 화면(`internal/httpapi/web/index.html`, 의존성 없는 정적 HTML/JS): 개요(서버 상태·받은 초대 수락), 내 앨범(생성·업로드 테스트, OWNER는 멤버 역할 변경·내보내기·초대·초대 취소·소유권 이전·보관), 내 계정(비밀번호 변경·기기 해지), 사용자 관리(SERVER_ADMIN: 생성·역할·앨범 생성 권한·비활성/재활성·기기 해지·보관 앨범 재배정 후 비활성화), 서버·저장소(SERVER_ADMIN: 저장소 상태·여유 공간·시작 시 점검·TLS 지문). 모든 동작은 `docs/API_v2.yaml`의 기존 API만 사용하고, 관리자에게도 타인 앨범 이름·내용은 보이지 않음.
- `GET /api/v1/admin/server/storage`(SERVER_ADMIN): 저장소 ok/unavailable, 여유 공간·업로드 예약, integrity, 기동 재조정 결과 개수(경로·볼륨 ID·해시 없음). 전체 `verify` 결과는 저장하지 않음(콘솔 명령).
- `GET /api/v1/admin/users/{uid}/folders`(SERVER_ADMIN): 계정이 소유한 사용 중 앨범 개수, 보관 앨범 ID·날짜(이름·멤버·내용 없음).
- `POST /api/v1/admin/folders/{fid}/owner`(SERVER_ADMIN, 사용자 승인): **보관된 앨범만** 소유자를 다른 활성 계정으로 재배정. 1 트랜잭션(호출자 재판정, 새 오너의 멤버십 제거, 대기 초대 취소, 감사 `folder.reassign_archived_owner`). 보관 상태 유지라 새 오너·관리자 모두 접근 불가(404). 사용 중 앨범은 없는 앨범과 같은 404. 탈퇴 가족 계정 비활성화용.

### Changed (M17)
- 대시보드 CSP에서 `'unsafe-inline'` 제거: 인라인 `<script>`·`<style>` 각 1개를 임베드된 페이지에서 계산한 SHA-256 해시로만 허용, `img-src 'none'`, `form-action 'none'`, Trusted Types 요구(`require-trusted-types-for 'script'`).

### Added (M16, sync API v2 / idempotent uploads / unified OpenAPI)
- 공식 규격 `docs/API_v2.yaml`(2.0.0-draft) 하나로 통합. `API_AUTH_v1.4.yaml`·`API_v1.2.yaml`은 역사 기록. `internal/httpapi/openapi_test.go`가 라우트 정책 표와 경로·메서드·공개 여부·401/403/404 문서화를 대조.
- 업로드 `Idempotency-Key` 필수(없음 400 `idempotency_key_required`, 형식 오류 400 `invalid_idempotency_key`). 계정·세션 기기·폴더·키 범위의 `upload_receipts`를 커밋과 같은 트랜잭션에 기록(already_present 포함). 같은 키 재시도는 첫 결과 그대로(`Idempotency-Replayed: true`), 같은 키·다른 바이트 422 `idempotency_key_reused`. 영수증 30일 보존 후 정리.
- sync v2: cursor는 문자열 `<epoch>.<seq>`(폴더·DB별, `restore`가 epoch 교체), `limit`(1–500, 기본 100), tombstone `asset_removed`, 409 `cursor_invalid`/`cursor_expired`. 스냅샷 `GET /api/v1/folders/{id}/assets?after=&limit=`, 폴더 범위 `POST .../assets/check`(UPLOADER 403), OWNER 사진 제거 `DELETE .../assets/{aid}`(감사 `asset.remove`, 원본 파일 유지), 선택적 ack `PUT .../sync/cursor`(`device_sync_cursors`).
- 인증: refresh 응답 유실 30초 유예(앱만, 1회, `auth.refresh_grace`), 세션 절대 만료 90일, 로그인 시 Argon2id 파라미터 재해시, 6시간마다 오래된 세션 행·used refresh·영수증 정리, 관리자 `GET|DELETE /api/v1/admin/users/{uid}/devices*`(`device.admin_revoke`), 본인 비밀번호 변경 실패 감사, 권한 거부(403/404) 요약 감사 `access.denied`.
- 마이그레이션 0007: `sync_state`, `folder_sequences.pruned_seq`, `upload_receipts` 재생성(미사용 테이블), `auth_refresh_used.used_at/grace`.

### Changed (M16, breaking for clients)
- `GET .../sync`의 `cursor`·`next_cursor`가 정수에서 문자열로. 정수 cursor는 400, 끝을 넘은 cursor는 이제 409.
- `sync` 응답 `assets`에는 아직 폴더에 있는 자산만 들어감.

### Added (M15, TLS / LAN gate)
- `-tls`: 자체 서명 TLS(`internal/tlsid`). 첫 기동 시 ECDSA P-256 키와 인증서를 `.system/tls/server.pem`(키+인증서 한 파일, 0600, 디렉터리 0700, 임시 파일·fsync·rename)에 생성. TLS 1.3 전용. 인증서는 820일, 만료 60일 전·listen IP 누락 시 **같은 키로** 재발급(핀 불변). 0600이 아니거나 심볼릭 링크·손상 파일은 기동 거부(조용히 새 키를 만들지 않음).
- `-allow-lan`: non-loopback `WITHALBUM_LISTEN`은 `-allow-lan` + `-tls` + 로그인 가능한 활성 SERVER_ADMIN ≥1 모두 충족 시에만, 사설 IP(RFC 1918, fc00::/7) 또는 와일드카드만. 공인 IP·호스트 이름은 거부. 평문 HTTP는 loopback만.
- 지문·페어링: 기동 로그와 `withalbum-server tls [-json]`에 SPKI SHA-256 핀(콜론 hex, curl용 base64), 인증서 SHA-256, 만료일, 페어링 페이로드 `withalbum://pair?v=1&url=…&spki_sha256=…`. `GET /api/v1/admin/server/tls`(SERVER_ADMIN), 대시보드 관리자 섹션. 규격 `docs/API_AUTH_v1.4.yaml` 1.4.4-draft.
- 모든 응답에 `X-Content-Type-Options`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Cross-Origin-Resource-Policy: same-origin`, 소스 없는 CSP. HSTS는 TLS + DNS 호스트(localhost·IP 제외)에만.
- 보안 점검 결과를 `SECURITY.md`에 기록.

### Fixed (security, M15 review)
- 원본 다운로드가 업로드 시 추정한 Content-Type(예: `text/html`) 그대로 서버 origin의 문서로 열릴 수 있던 문제(저장형 XSS): 원본 응답에 `Content-Security-Policy: …; sandbox`와 `Content-Disposition: attachment`.
- 로그인 속도 제한의 IP 키가 IPv6 전체 주소라 /64 안에서 주소를 바꿔 우회 가능 → IPv6는 /64 접두사로.
- 평문 loopback 리스너의 DNS 리바인딩: Host가 localhost·루프백 IP가 아니면 421 `invalid_host`.
- 프리뷰 디코딩을 동시에 1개로 제한(대형 PNG 동시 업로드로 메모리 고갈 방지). `MaxHeaderBytes` 1MiB → 64KiB.

### Added (M14, backup / restore / verify)
- `withalbum-server verify [-hash] [-json]` (`internal/integrity`): DB `integrity_check`·`foreign_key_check`, 모든 원본의 존재·크기, `-hash`면 SHA-256 전수 재검증(같은 크기 내용 손상 감지). 문제마다 원본과 그 자산·폴더를 보고, 아무것도 바꾸지 않음(서버 실행 중 가능). 종료 코드 0 정상 / 1 문제 / 3 검사 불가.
- `withalbum-server backup -init -to DIR` / `backup -to DIR [-rehash]` (`internal/backup`): 백업 대상 마커 `.withalbum-backup-target.json`(저장소 마커와 별개, 쓰기 직전 재확인)·대상 잠금. DB는 `VACUUM INTO` 스냅샷, 원본은 스냅샷에 있는 것만 복사하며 해시 검증(손상 원본이면 실패, 좋은 사본을 덮지 않음), 대상 `pool/`·`previews/` 공유로 증분, `snapshots/<id>/manifest.json`(DB·원본·프리뷰 SHA-256). 미완성 스냅샷은 `.partial-` 이름으로만 존재. 같은 디스크 경고, 0700/0600/0400.
- `withalbum-server restore -from SNAPSHOT [-check] [-replace]`: 전수 검증 → `.system-restore` 스테이징 → 마이그레이션·**모든 세션·기기 폐기**·감사 로그 `storage.restore` → 저널 `.withalbum-restore.json` → 기존 `.system`을 `.system.before-restore-<UTC>`로 보존 rename → 활성화. 기본은 빈 초기화 저장소에만, 서버 실행 중이면 `LOCKED`. 중단 시 재실행으로 완료, 저널이 있는 동안 다른 명령·서버는 기동 거부(`storage.ErrRestorePending`).
- `session.RevokeAllTx`, `session.ReasonRestore`, `storage.InitBackupTarget`/`OpenBackupTarget`/`SameDevice`/`LockFile`.
- 문서 `docs/BACKUP_RESTORE.md`: 백업 형식, 잠금 정책(실행 중 가능/중지 필요), 복원 훈련, 손상 원본 복구, orphans/ 보존 정책(자동 삭제 안 함), launchd 예시.

- 최소 Go 버전 1.23 → 1.26 (지원 종료 버전 탈피), modernc.org/sqlite v1.39.0 → v1.60.1 (SQLite 3.53.4).

### Added (M11, album sharing)
- 초대·멤버·소유권 이전·보관 API(OWNER만, 멤버 403·비멤버/관리자 404): `GET /api/v1/folders/{id}/members`, `PATCH|DELETE /api/v1/folders/{id}/members/{uid}`, `POST /api/v1/folders/{id}/owner`, `GET|POST /api/v1/folders/{id}/invitations`, `DELETE /api/v1/folders/{id}/invitations/{iid}`, `DELETE /api/v1/folders/{id}`(보관). 초대받은 계정: `GET /api/v1/invitations`, `POST /api/v1/invitations/{iid}/accept`. 규격: `docs/API_AUTH_v1.4.yaml`(1.4.3-draft).
- 쓰기마다 BEGIN IMMEDIATE 트랜잭션 안에서 계정·세션·소유자·멤버십을 다시 읽어 재판정하고 감사 로그(`invitation.create|accept|revoke`, `member.role_change|remove`, `folder.transfer_owner|archive`)를 함께 커밋. 초대는 활성 등록 계정만(없음·비활성·잠금은 같은 404), 7일 만료(조회 시 판정), 대상·앨범당 대기 1개, 토큰 없음(수락에 대상 본인 세션 필요). 소유권 이전은 현재 멤버에게만, 이전 오너는 CONTRIBUTOR, 대기 초대 취소.
- 마이그레이션 0006: 대기 초대 부분 UNIQUE 인덱스(`folder_id, invited_user_id WHERE status='pending'`)와 폴더별 인덱스. `authz.ListMembers` 액션(OWNER만).

### Changed (breaking, API)
- 앨범 ACL(M10): 대시보드 페이지·`/api/v1/health`·`/api/v1/auth/login`·`/api/v1/auth/refresh` 외 모든 경로가 세션 필요(없거나 무효하면 401, 알 수 없는 `/api/v1/*` 경로도). 폴더·자산 라우트는 요청마다 DB의 소유자·멤버십으로 판정: 소유·멤버가 아닌 폴더는 SERVER_ADMIN이라도 404 `folder_not_found`, 역할 부족은 403 `forbidden`. 라우트별 접근 정책은 `internal/httpapi/middleware_authz.go` 표 하나에만 선언하며 미선언 라우트는 핸들러 구성 시 panic.
- `POST /api/v1/folders`는 SERVER_ADMIN 또는 `can_create_albums`만(아니면 403), 만든 사람이 유일한 OWNER. `GET /api/v1/folders`는 내가 소유하거나 멤버인 폴더만 `role`·`can_read`·`can_upload`와 함께 반환. `GET /api/v1/folders/{id}` 추가(UPLOADER 포함 멤버에게 최소 메타데이터).
- 자산 ID가 SHA-256에서 폴더별 랜덤 ID로 바뀜(같은 바이트도 폴더마다 다른 자산·파일명). 다운로드는 `GET /api/v1/folders/{fid}/assets/{aid}/original|preview`만, 그 폴더에 연결된 자산이 아니면 404. **무인증 `/api/v1/assets/{sha}/original|preview` 제거.** sync의 `assets`는 자산 ID 키, 각 자산에 `sha256`.
- 업로드 응답: 읽기 권한자는 201 `created`/200 `already_present`(다른 폴더에 같은 바이트가 있어도 `linked`가 아닌 `created`), UPLOADER는 항상 202 `{"result":"accepted","folder_id","sha256","bytes"}`. 커밋 직전 DB 트랜잭션 안에서 계정·세션·멤버십을 다시 읽어 권한 재확인(업로드 중 회수 시 403/404, 기록 없음). 이미 있는 바이트도 pool 파일 재검증·프리뷰 재생성을 똑같이 수행.
- 로컬 대시보드가 로그인(웹 쿠키 세션 + CSRF)을 요구하고 내 앨범만 표시.
- `internal/meta/jsonstore`는 더 이상 `meta.MetadataStore`를 구현하지 않음(이전 버전 데이터 생성용으로 고정).

### Added
- 로그인·기기 세션·계정 관리 API (loopback 전용): `POST /api/v1/auth/login|refresh|logout`, `GET /api/v1/me`, `POST /api/v1/me/password`, `GET /api/v1/me/devices`, `DELETE /api/v1/me/devices/{id}`, `GET|POST /api/v1/admin/users`, `GET|PATCH /api/v1/admin/users/{id}`, `PATCH /api/v1/admin/users/{id}/permissions`. 규격: `docs/API_AUTH_v1.4.yaml`(1.4.1-draft).
- `internal/auth/session`: 256비트 랜덤 토큰(SHA-256만 저장), access 15분·refresh 30일 회전, refresh 재사용 시 세션 전체 폐기, 기기별 해지, 매 요청 계정 재조회. 웹은 HttpOnly·SameSite=Strict 쿠키 + CSRF 토큰(`X-CSRF-Token`).
- `internal/auth/ratelimit`: 로그인 속도 제한(IP 토큰 버킷, 계정+IP·계정 실패 횟수) → 429 + Retry-After. `password.Limiter`: Argon2id 동시 계산 2개 제한(초과 대기 시 503 busy), 없는 계정도 더미 해시로 같은 비용.
- 감사 로그: 로그인 성공/실패(사유), 제한 시작, 로그아웃, 기기 해지, refresh 재사용, 비밀번호 변경.
- 비밀번호 재설정(콘솔·관리자)과 계정 비활성화가 그 계정의 모든 세션을, 본인 비밀번호 변경이 다른 세션을 같은 트랜잭션에서 폐기.
- 마이그레이션 0005: `auth_sessions`에 access 토큰 해시·만료·CSRF 해시·회전 시각·폐기 사유, `auth_refresh_used`(교환된 refresh 해시).
- 계정 코어(**콘솔 전용, HTTP 로그인 없음**): `internal/auth/password` Argon2id(PHC, 기본 m=64MiB·t=3·p=2, 상수시간 검증, 잠금 값 `!` 거부, 재해시 판정, 비밀번호 최소 12자·최대 1024바이트), `internal/users` 사용자 저장소(마지막 활성 관리자 비활성·강등 거부, 소유 앨범 있는 계정 비활성 거부), `internal/audit` 감사 로그 기록(같은 트랜잭션, 비밀 키 거부).
- `withalbum-server admin init | create-user | reset-password`: 최초 관리자는 콘솔에서 잠금 bootstrap 계정을 인수(user_id 유지 → 기존·이관 폴더 소유 유지, 1회만). 비밀번호는 에코 없는 TTY 2회 입력 또는 stdin 한 줄, 명령행 인자 불가. 저장소 잠금이 필요해 서버 실행 중에는 `LOCKED`로 거부.
- 마이그레이션 0004 `account_bootstrap`: bootstrap 관리자를 로그인 이름 대신 user_id로 식별(기존 DB의 잠금 `admin`을 자동 기록).
- 의존성 `golang.org/x/crypto` v0.58.0, `golang.org/x/term` v0.47.0 (BSD-3-Clause), `golang.org/x/sys` v0.48.0 → v0.49.0.
- 저장소 볼륨 가드 `internal/storage`: 루트 직하 볼륨 마커 `.withalbum-volume.json`(format 1, 랜덤 volume_id)을 기동 시 검증하고, 업로드·폴더 생성 직전에 마커와 루트 장치 번호(st_dev)를 재확인한다. **부분 구현, 실기기 미검증.**
- `-init-storage` 플래그: 이미 존재하는 디렉터리에 마커만 원자적으로 기록(기존 `.system/` 데이터 불변).
- 선택 환경변수 `WITHALBUM_VOLUME_ID`: 지정한 볼륨이 아니면 기동 거부.
- `/api/v1/health` 응답에 `storage: ok|unavailable`.
- SQLite 기반 `internal/db` (**아직 HTTP 미연결**): cgo 없는 드라이버 `modernc.org/sqlite` v1.39.0(SQLite 3.50.3), 모든 연결에 `foreign_keys=1`·`journal_mode=WAL`·`synchronous=FULL`·`busy_timeout=5000` 강제, 명시적 트랜잭션은 `BEGIN IMMEDIATE`. `PRAGMA user_version` 기반 내장 마이그레이션(0001 = schema v1.4, 0002 = 레거시 이관 보조 테이블 `legacy_imports`·`legacy_asset_map`·`uploader_device_label` 컬럼), 상위 버전 DB 거부, 적용 전 `integrity_check`.

- SQLite 메타데이터 저장소 `internal/meta/sqlitestore`: 서버가 `.system/withalbum.db`(모드 0600)를 사용한다. 업로드 1건의 blob upsert·자산(랜덤 내부 `asset_id`)·폴더 연결·폴더 시퀀스 증가·변경 이벤트를 `BEGIN IMMEDIATE` 트랜잭션 하나로 커밋하고, 전역 mutex 대신 SQLite 쓰기 락으로 직렬화한다. 읽기는 트랜잭션을 열지 않는다.
- 로컬 bootstrap 관리자 계정(`admin`, 로그인 불가한 잠금 비밀번호 값, SERVER_ADMIN): 계정 기능 전까지 모든 폴더의 소유자.
- 마이그레이션 0003: `assets.preview_ready`.
- `withalbum-server migrate-legacy [-apply] [-json]` (`internal/legacyimport`): 이전 버전 `.system/state.json`을 SQLite로 무손실 이관. 기본은 점검만(state.json 엄격 파싱·일관성 검사, 모든 원본 크기·SHA-256 재계산, 프리뷰 존재 확인, 보고서). `-apply`는 `state.json.bak-<UTC>` 백업 → `withalbum.db.importing`에 스키마+전체 행+`legacy_imports`를 트랜잭션 하나로 기록 → 재오픈 후 전 행 대조 검증 → `withalbum.db`로 rename → state.json을 `state.json.migrated-<UTC>`로 rename(삭제 안 함). 결함 입력은 아무것도 쓰지 않고 거부, 중단 시 재실행으로 이어가거나 처음부터 다시 함. 절차: `docs/MIGRATION_legacy_state.md`.
- `db.MigrateNewTx`: 새 DB의 스키마 생성을 호출자 트랜잭션 안에서 수행.

- 업로드 원자적 커밋·크래시 복구 (**부분 구현, 실기기 미검증**): 성공 응답은 임시 파일 fsync → pool rename → pool 디렉터리 fsync → DB 트랜잭션이 모두 끝난 뒤에만 보낸다. DB 트랜잭션 안에서 COMMIT 직전에 볼륨과 pool 파일을 재확인한다(`meta.CommitRequest.BeforeCommit`).
- 기동 재조정 `blobstore.Reconcile`: `.system/incoming`의 미완료 업로드·프리뷰 임시 파일 삭제, DB에 없는 pool 파일은 `.system/orphans/`로 격리(삭제 안 함), DB에 있으나 pool에 없거나 크기가 다른 원본은 로그 `INTEGRITY ERROR`와 health `integrity: warning`. 결과는 로그 `recovery: ...` 한 줄 요약.
- 여유 공간 사전검사: 업로드 후 여유 공간이 `WITHALBUM_MIN_FREE_BYTES`(기본 1GiB) 미만이면 기록 전에 `507 insufficient_storage`. 길이를 모르는 본문은 예산까지만 받는다. 디스크가 가득 찬 경우(ENOSPC/EDQUOT/SQLITE_FULL)도 507.
- 단일 인스턴스 잠금 `.system/withalbum.lock`(flock): 같은 저장소에서 두 번째 서버나 서버 실행 중 `migrate-legacy -apply`를 `LOCKED`로 거부.
- 같은 SHA-256의 pool 파일이 이미 있으면 해시를 재검증해 재사용하고, 내용이 다르면(손상) `orphans/`로 옮긴 뒤 교체한다. DB에 있으나 pool 파일이 사라진 원본은 같은 파일을 다시 업로드하면 복원된다.
- 테스트 전용 장애 주입 훅 `httpapi.FaultInjector`(프로덕션에서는 nil), 단계별 크래시 이미지 테스트와 실제 SIGKILL 테스트(`server/crash_test.go`).

### Changed
- `/api/v1/health` 응답에 `integrity: ok|warning` 키 추가.
- 업로드 오류 응답 추가: `507 insufficient_storage`, `503 storage_io_error`(디스크 I/O 오류), `503 busy` + `Retry-After: 1`(DB 쓰기 경합이 busy_timeout 5초 초과; 이전에는 500), `500 temp_write_failed`(임시 파일 쓰기 실패; 이전에는 400 `upload_failed`). 폴더 생성의 DB 오류도 같은 규칙(507/503)을 따른다. `X-Device-ID` 길이 검사가 본문 저장 전으로 이동(응답 동일).
- SQLite 연결 PRAGMA에 `fullfsync=1` 추가(macOS에서 커밋을 디스크 캐시 너머까지 기록; 다른 OS는 영향 없음). 측정(내장 SSD, macOS, 1회): 100KiB 업로드 100건 13.4ms → 24.6ms/건, 200MiB 1건 0.31s → 0.34s.
- 프리뷰 파일도 rename 후 디렉터리를 fsync하고, 디코더 패닉은 오류로 바꿔 원본 커밋에 영향을 주지 않는다.
- **업그레이드 시 주의:** 이전 버전의 `.system/state.json`만 있는 저장소에서는 서버가 기동을 거부한다(state.json과 다른 파일을 변경하지 않음, 종료 코드 1). `migrate-legacy`로 이관한 뒤 기동할 것. DB와 state.json이 함께 있으면 state.json이 이관 기록(`legacy_imports`)에 있을 때만 기동한다.
- HTTP 응답 형식은 동일하다. 응답의 `asset_id`는 호환을 위해 계속 SHA-256이며, 내부적으로 sha → 자산을 조회한다.
- **업그레이드 시 필요한 조치:** 서버가 더 이상 저장소 루트를 만들지 않는다. 기존 데이터 폴더도 `withalbum-server -init-storage`를 한 번 실행해야 기동한다(없으면 원인 안내 후 종료).
- 볼륨 확인 실패 시 업로드/폴더 생성은 `503 storage_unavailable`, pool·state에 아무것도 쓰지 않는다.
- `.system/*` 하위 디렉터리는 `MkdirAll` 대신 단계별 `Mkdir`로 생성해, 루트가 사라졌을 때 경로가 재생성되지 않는다.
- CI/Makefile gofmt 검사 대상을 전체 패키지(`gofmt -l .`)로 확대.
- CI 크로스빌드가 `./server`뿐 아니라 전체 패키지(`go build ./...`)를 대상 OS/아키텍처별로 컴파일한다.
- `go.mod`의 go 지시자 표기 `1.23` → `1.23.0` (`go get`이 정규화, 최소 버전 동일).
- **내부 구조 리팩터(HTTP 동작 변경 없음):** `server/main.go`를 설정·기동만 남기고 `internal/httpapi`(핸들러·대시보드), `internal/meta`(`MetadataStore` 인터페이스·도메인 타입), `internal/meta/jsonstore`(state.json 구현), `internal/blobstore`(임시 저장·pool 승격·프리뷰)로 분리. HTTP 계약 테스트(`internal/httpapi/contract_test.go`)와 저장소 적합성 테스트(`internal/meta/metatest`)를 추가해 이후 SQLite 구현을 같은 테스트로 검증한다.

## [v1.5-handoff] — 2026-10-17 (문서·통합 패키지)

- WithAlbum v1.4의 모든 소스·테스트·설치/릴리스 설정·버전별 기획을 하나의 프로젝트로 통합.
- README를 사용 설명 + 파일별 안내 + 상세 구현 상태 + 각 절의 HTML 개발 주석으로 확장.
- `CLAUDE.md`, 기능 상태표, 요구 결정 기록을 추가.
- **Go 서버 기능 변경 없음.** 기존 localhost PoC의 인증/영속 DB/Drive/모바일은 구현되지 않았다.

## [v1.4 design/policy] (기존)

- 계정/폴더 오너/초대/권한 정책 설계, `internal/authz` 및 테스트 추가. HTTP 연결은 미구현.

## [v1.3 design] (기존)

- 위드앨범 이름 확정, Google Drive 저장 방식 설계 및 저장 어댑터 아키텍처.

## [v1.2 PoC / GitHub starter] (기존)

- 기본 Go 로컬 서버, 업로드/해싱/폴더/프리뷰/동기화 데모, 릴리스 자동화 초안.
