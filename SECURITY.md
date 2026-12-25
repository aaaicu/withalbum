# Security Policy (prototype)

WithAlbum Server is **experimental**. Accounts, device sessions, album access control, backups and a TLS-gated LAN mode exist and are tested, but the code has not had an external review or real-device testing. Do not store unique, irreplaceable or private photos only on this server, and **never expose it to the internet** (no port forwarding, no public reverse proxy). The only supported routes from outside the home are the end-to-end encrypted relay and the Tailscale Funnel TCP route below, both of which keep the pinned TLS session end to end and serve app routes only.

## Reporting a vulnerability

Please report it **privately** through GitHub: [Security → Report a vulnerability](https://github.com/aaaicu/withalbum/security/advisories/new). Do not open a public issue, and do not include real photos, passwords, tokens or your server's address.

## Network exposure (M15)

| Listen address (`WITHALBUM_LISTEN`) | Allowed when |
|---|---|
| loopback (`127.0.0.1`, `::1`, `localhost`) — default `127.0.0.1:8787` | always; plain HTTP or `-tls` |
| private LAN address (RFC 1918 IPv4, `fc00::/7` IPv6) or the wildcard `0.0.0.0` / `[::]` / `:port` | **all of** `-allow-lan`, `-tls`, and at least one active `SERVER_ADMIN` whose password is usable (`admin init` done) |
| public IP addresses, host names | never |

Every missing condition is named and the server refuses to start; nothing is listened on. Plain HTTP is therefore only ever reachable from the machine itself. A wildcard listener also binds interfaces that may be reachable from outside (for example a global IPv6 address); the server logs a warning, and the router must not forward the port.

On the plain loopback listener, requests whose `Host` is not `localhost` or a loopback IP are answered `421 invalid_host` (DNS-rebinding protection).

### TLS identity and pinning (decision D13)

- With `-tls` the server creates, on first use, an ECDSA P-256 key and a self-signed certificate in `WITHALBUM_ROOT/.system/tls/server.pem` (one file, mode `0600`, directory `0700`, written atomically). A file that is not a regular `0600` file, or cannot be parsed, is refused — it is never silently replaced, because a new key breaks every paired device.
- Devices do **not** trust the certificate through a CA or check the host name. They pin the **SHA-256 of the certificate's SubjectPublicKeyInfo** (SPKI). The pin and a pairing payload `withalbum://pair?v=1&url=<https URL>&spki_sha256=<hex>` are printed at startup and by `withalbum-server tls` (safe while the server runs), and shown to a `SERVER_ADMIN` in the dashboard (`GET /api/v1/admin/server/tls`). Compare the fingerprint with the console output before pairing; a page reached through an intercepted connection could show a forged one.
- The certificate is valid 820 days (Apple platforms reject longer server certificates) and is re-issued **with the same key** 60 days before it expires or when the listen IP is not in it, so the pin stays the same.
- TLS 1.3 only (all its cipher suites are AEAD with forward secrecy). No client certificates.
- The private key is never logged or printed; only fingerprints are.
- Browsers show a certificate warning for a self-signed certificate. Open the dashboard on the server machine (`https://localhost:<port>` or a plain loopback instance) where possible.
- Rotating the key: stop the server, move `.system/tls/server.pem` away, start with `-tls`, and pair every device again.
- Backups (`backup -to`) do not contain the TLS key. After `restore`, the old `.system` (with `tls/`) is kept as `.system.before-restore-<UTC>`; move its `tls/server.pem` back before starting to keep the pairing, or pair devices again (restore signs every device out anyway).
- curl example: `curl -k --pinnedpubkey 'sha256//<base64 pin>' https://<lan-ip>:8787/api/v1/health` (`-k` only skips CA/host-name checks; the pin is still enforced).

### Relay: access from outside the home (M35)

Off by default. With `-relay host:port` (or `WITHALBUM_RELAY`) the server **dials out** to a relay (`withalbum-relay`, public, AGPL) and keeps that one connection; it opens no inbound port. Apps connect to the relay and run the **same pinned TLS 1.3 session** with the server through it, so the relay forwards ciphertext only and never holds the server key. Full threat model, metadata list and protocol: [`docs/RELAY_DESIGN.md`](docs/RELAY_DESIGN.md).

- Requires `-tls` and an administrator who can log in (same gate as a LAN listener); `-allow-lan` is not needed.
- The server proves its TLS key to the relay with a signature bound to the outer TLS connection (exporter); the rendezvous ID is derived from the key's pin, so no one can register under another server's ID, and a malicious relay cannot impersonate the server (the app's pin check fails).
- **Enabling the relay makes the login endpoint reachable from the internet** for anyone who knows the rendezvous ID (it is in the pairing QR and derived from the pin; it is not a secret). Use strong passwords; login limits apply per app IP (as reported by the relay), per account and IP, and per account.
- Through the relay only app routes are served: `GET /` (dashboard) and `/api/v1/admin/*` answer `403 not_available_via_relay`, also for administrators. Administer on the Mac or the home network.
- The relay operator can see: rendezvous IDs, IP addresses, connection times and durations, byte counts per connection, the inner TLS ClientHello. Never content. The relay logs no IPs unless started with `-log-ips`, and keeps nothing on disk.
- Relay abuse limits: connections and new connections per IP, tunnels per IP and in total, streams and new streams per server, bandwidth per server, handshake and idle timeouts; strict framing (fuzzed) that closes a tunnel on any violation.
- The connection to the relay itself is TLS 1.3 verified against the system roots (or `WITHALBUM_RELAY_CA_FILE`).

### Public route through Tailscale Funnel (M47)

Off by default. With `-tls -funnel-url https://<machine>.<tailnet>.ts.net` (or `WITHALBUM_FUNNEL_URL`) the server opens a **second listener on loopback only** (`-funnel-listen`, default `127.0.0.1:8788`; a non-loopback address is refused, also after binding) for a Tailscale Funnel **raw TCP forwarder** (`tailscale funnel --bg --tcp=443 --proxy-protocol=2 tcp://127.0.0.1:8788`). Details, sources and the app contract: [`docs/FUNNEL.md`](docs/FUNNEL.md).

- **TLS passes through end to end.** Funnel's relays route by SNI without decrypting, and tailscaled forwards the bytes; the app runs the same pinned TLS 1.3 session with the server's own key as on the LAN. Neither Tailscale's servers nor tailscaled on the Mac can read or change it, and a wrong key fails the pin. A TLS-terminating Funnel (`tailscale funnel 8788`, `--https`, `--tls-terminated-tcp`) is **not supported**: tailscaled on the same Mac would then decrypt and apps would have to trust a CA-issued ts.net certificate instead of the pin; such a setup fails closed because the pin does not match.
- **The login endpoint becomes reachable from the internet** for anyone who knows the URL (it is in the pairing QR; not a secret). Only app routes are served (same table as the relay); the dashboard, the setup screen and `/api/v1/admin/*` answer `403 not_available_via_relay` with `"route":"funnel"`, also for administrators.
- Login limits: per client IP from the optional PROXY v1/v2 header, else one shared key `funnel-unknown` for the whole route; per-account limits always, counted separately for remote (funnel, relay) and home logins, so failures from the internet never lock an account out at home (M41). The header is accepted only on the loopback listener and only used as a rate-limit/audit key. Forwarding headers are never read.
- Exposure limits on the funnel listener: 128 connections at once, 10 s for the PROXY header and the TLS handshake, JSON bodies 8 KiB within 30 s (all listeners), 64 KiB headers. Audit entries of logins, refreshes, logouts and device revocations carry `"route":"funnel"` or `"relay"`.
- Lost device: `POST /api/v1/me/devices/revoke-others` signs out every other device of the account (served on every route).
- Tailscale sees client IPs, the ts.net name, times and byte counts. Funnel is a beta service with unpublished bandwidth limits.
- Funnel does not protect the rest of the home network: isolate the Mac from cameras and home automation ([`docs/HOME_NETWORK_ISOLATION.md`](docs/HOME_NETWORK_ISOLATION.md)); the menu bar app has a connection check for typed addresses. Without a router that can separate networks, the Docker setup ([`docs/DOCKER.md`](docs/DOCKER.md)) keeps the server on a Docker network with no route out, so a compromised server cannot open connections to the home network; check it with `withalbum-server reach`. It does not protect cameras from other compromised devices on the same Wi-Fi.

### Sign in with Google or Apple (M54)

An account can link one Google and one Apple identity (with its current password) and then sign in with it. The server verifies each ID token itself against the provider's published keys — signature, issuer, the app's client IDs as audience, expiry, and a one-attempt nonce the server issued — and finds the account by the provider's subject identifier, never by e-mail. No provider secret is on the server and no account is created by a sign-in. The only outbound requests are the providers' key sets, on demand. Details: [`docs/SIGN_IN.md`](docs/SIGN_IN.md).

### Response hardening

Every response carries `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Cross-Origin-Resource-Policy: same-origin` and `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'` (the dashboard page sets its own: its single inline script and single inline style are allowed by SHA-256 hash only — no `'unsafe-inline'` —, `connect-src 'self'`, `img-src blob:` (album preview tiles the script fetched through the session API; no image is loaded by URL), `form-action 'none'`, `frame-ancestors 'none'`, and `require-trusted-types-for 'script'`; the page writes the DOM with `textContent` only; the setup page is the same with `img-src 'none'`). Downloaded originals additionally get `sandbox` and `Content-Disposition: attachment`, so a stored HTML or SVG file never runs as a page of the server origin.

`Strict-Transport-Security: max-age=31536000` (no `includeSubDomains`, no `preload`) is sent only over TLS and only when `Host` is a DNS name other than `localhost`: browsers ignore HSTS for IP addresses and on connections with certificate errors, and HSTS for `localhost` would force HTTPS on every other local server of the machine.

Cookies are `Secure` automatically on TLS requests (`HttpOnly` and `SameSite=Strict` always).

## External preview tools (M22)

HEIC and other still images are converted with macOS `sips`, videos with
`ffmpeg`, only if they are installed (`WITHALBUM_PREVIEW_TOOLS=off`
disables both). Uploaded files are untrusted input to these tools, so:

- they run directly with an argument list, never through a shell, with a
  minimal environment (no inherited secrets), no stdin, bounded captured
  output, a 90 s timeout and their own process group (killed as a whole);
- they read the original from the pool, where it is mode 0400; its size,
  mode and modification time are compared before and after each run;
- they write only into a fresh directory under `.system/work`, removed
  afterwards and at startup;
- their output is accepted only if it decodes as a JPEG of sane size and
  dimensions, and the stored preview is re-encoded by the server;
- `ffmpeg` may only open local files (`-protocol_whitelist file`) with the
  usual container demuxers (`-format_whitelist`), so a playlist or concat
  file disguised as a movie cannot make it read other files or the network;
  it runs single-threaded with a 256 MiB allocation cap;
- a tool that takes too much memory is killed (M129): the server looks at
  it ten times a second and allows half of the computer's memory, 60% of
  the container's limit in Docker, and never more than 3 GiB. Conversions
  run one at a time and still images over 256 MiB are not converted.

Keep the tools updated; decoder vulnerabilities in them are outside the
server's control. Without the tools nothing is lost: the original is stored
and its preview reported as "unsupported".

## Playback copies of videos (M50)

For each video asset the server makes a smaller MP4 for streaming
(H.264 + AAC, at most 1280x720, fast start) with macOS `avconvert`
(AVFoundation) or, without it, `ffmpeg` with an H.264 encoder
(`WITHALBUM_PLAYBACK=off|avconvert|ffmpeg`, `WITHALBUM_AVCONVERT`,
`WITHALBUM_FFMPEG`). The video is untrusted input to these tools, so the
rules of the preview tools apply, and:

- the arguments are a fixed list built by the server (no shell, no
  user-supplied text: the input is the pool path of the hash, or for
  avconvert a symbolic link to it named `source.mov` in the scratch
  directory, the output a fixed name in that directory, both absolute and
  never taken for an option); minimal environment, no stdin, bounded
  output, own process group, nice 10;
- one conversion at a time, a pause between conversions, a time limit of
  four times the video's length plus two minutes (5 minutes to 2 hours;
  one hour when the length is unknown), videos over 3 hours are not
  converted; the output is watched while the tool runs and the tool is
  stopped when it grows past the original's size (plus 16 MiB); no
  conversion starts unless the free space exceeds the upload reserve plus
  the original's size;
- `ffmpeg` gets `-protocol_whitelist file`, `-format_whitelist`, a 512 MiB
  allocation cap, two threads, `-map_metadata -1`; `avconvert` keeps its
  metadata filter on, so the copy carries no location;
- the original (mode 0400) is compared before and after the run; a change
  is logged as INTEGRITY and the copy is failed;
- the output is accepted only if its top-level boxes are sane, it starts
  with `ftyp`, has `moov` before `mdat`, an H.264 sample entry and a
  displayed size within 1920x1920, and is at most 80% of the original
  (otherwise nothing is kept and clients stream the original); then it is
  fsynced, made read-only and renamed into `.system/playback/<sha[:2]>/<sha>.mp4`;
- failures are retried twice with a backoff (10 and 40 minutes), then
  recorded as failed; a shutdown kills the tool and leaves the video
  pending; a missing or unavailable volume pauses the worker.

The copy is served by `GET .../assets/{asset_id}/playback` under the same
route policy as the original (readers only, UPLOADER 403, other albums
404), as an attachment with the sandbox CSP. It is deleted when no video
asset in use holds the original any more. The same memory limit as for
previews applies. Keep the tools updated.

## Live Photo bundles (M26): threat model

A Live Photo is uploaded as two originals (a HEIC/JPEG still and a
QuickTime video) through an upload bundle and committed as one asset.

- **Parsing untrusted files.** The server reads only the Apple content
  identifier: from the still's EXIF MakerNote and from the movie's
  `moov/meta` keys. The containers are walked by `internal/capturetime`
  with its fixed limits (at most 1 MiB read in a bounded number of reads,
  counted boxes, segments and items, metadata blocks cut at 256 KiB, the
  movie data box skipped by seeking); `internal/livephoto` then walks at
  most 1024 directory entries with checked offsets and accepts an
  identifier of at most 64 printable ASCII characters. Nothing is allocated
  by a size read from the file. Both parsers have fuzz tests. Pure Go, no
  external tool.
- **No partial visibility.** Neither original becomes an asset, event or
  receipt until both are hash-verified, in the pool, and committed in one
  transaction that re-checks the caller's permission and the volume.
- **No overwrite.** An existing original is never replaced: the same still
  with another video is refused (409) for readers of the folder.
- **No oracle for upload-only members.** An UPLOADER gets the same 202
  receipt (echoing only what it sent) whether the Live Photo was new,
  attached to an existing photo, already present or conflicting (then it is
  stored as an asset of its own), so it learns nothing about the folder.
  The pairing check depends only on the uploaded bytes. Bundles, like
  upload sessions, are visible only to the account, device and folder that
  created them, and every byte of both components must be sent.
- **Attach only within the folder.** Attaching a video to an existing
  photo changes only an asset that no other folder shares.
- Downloads of the video (`.../components/paired_video`) have the same
  access checks and headers (attachment, sandbox CSP, no-store) as
  `/original`.

## Video duration and idempotent folder creation (M31)

- **Parsing untrusted files.** The playing time of a movie is read by
  `internal/capturetime.Duration` from `moov/mvhd` (and `moov/mvex/mehd`
  for fragmented movies) with the same limits as the capture time: at most
  1 MiB in a bounded number of reads, counted boxes, the movie data box
  skipped by seeking, nothing allocated by a size read from the file. The
  value is computed without overflow and a length over one week is
  discarded. Pure Go, fuzz-tested (`FuzzDuration`), read after the commit
  by the capture worker, never on the upload path.
- **Same visibility as the capture time.** `duration_ms` is part of the
  asset only for readers of the folder; an UPLOADER still gets only its
  202 receipt.
- **Folder creation keys.** An `Idempotency-Key` on `POST /folders` is
  scoped to the account and the session's device; another account's key
  never matches. A retry is authorized exactly like a new request and
  answers with the folder as the caller sees it now (404 once it is
  archived), so a stored key never grants access the caller lost.

## Photo and video location (M46)

A location says where someone was, often where they live. It is treated
as sensitive personal data.

- **Parsing untrusted files.** `internal/capturetime.ExtractLocation`
  reads the EXIF GPS directory (JPEG, TIFF, HEIF/HEIC/AVIF) and the
  QuickTime/MP4 ISO 6709 location (`com.apple.quicktime.location.ISO6709`,
  `udta/©xyz`) with the limits of the capture time (1 MiB, counted reads,
  boxes and entries, the movie data skipped). Pure Go, fuzz-tested
  (`FuzzExtractLocation`, `FuzzISO6709`), run by the capture worker after
  the commit, never on the upload path. Out-of-range values, zero
  denominators, a void GPS status, other datums and 0°, 0° count as no
  location. Altitude, heading and speed are not read or stored.
- **Who sees it.** `location` is part of the asset only for readers of the
  album (OWNER, CONTRIBUTOR, VIEWER). An UPLOADER gets only its 202
  receipt, as before; an outsider and a server administrator who is not a
  member get 404. The album owner can hide locations from members
  (`PATCH /api/v1/folders/{id}` `{"hide_location": true}`, audited
  `folder.set_hide_location`): members then get `null`, the owner still
  sees them. Each account can also hide the location of the photos it
  uploaded from everyone else, in every album (`PATCH /api/v1/me/settings`
  `{"hide_my_location": true}`, audited `user.set_hide_my_location`); the
  album owner does not override it. Both settings are re-read for every
  request.
- **What hiding does not do.** Originals are kept byte for byte (the
  integrity rule), GPS tags included. Anyone allowed to download an
  original can read its location from the file, whatever the setting. To
  share photos without a location, remove it on the device before
  uploading. Previews are re-encoded from decoded pixels by the server
  (`writeJPEGPreview`, also after sips/ffmpeg) and carry no EXIF; this is
  tested with geotagged sources and a converter that copies metadata.
- **Server logs and the relay** never contain coordinates: the worker
  logs only hashes and errors, and the relay only sees encrypted bytes.
- **Map tiles** are fetched by the app, not the server; see the app's
  privacy notice (tile requests reveal the viewed area, never photos).

## Likes, comments and mentions (M49)

- **Readers only.** Liking, commenting, reading likes and comments, the
  mentionable list and the activity list follow the album read right
  (OWNER, CONTRIBUTOR, VIEWER). An UPLOADER is refused (403) before
  anything is read and never gets a social event (it cannot read the
  feed), a like count or a comment; it is never listed as mentionable and
  cannot be mentioned. A server administrator who is not a member gets
  404 like for every album route: administrators cannot read other
  albums' comments. Every write re-checks the caller inside its
  transaction; edits are the author's only, deletes the author's or the
  owner's (decided on the stored comment).
- **Names are shown only to and of current readers.** Likers, comment
  authors and mentioned people are resolved when read: an account that
  is no longer a reader of the album (removed, changed to UPLOADER,
  disabled, unable to log in) is not listed or counted as a liker, is
  shown as no author, and a mention of it becomes plain text with the
  name it had when the comment was written. The mentionable list exposes
  the user_id and display name of the album's readers to its readers,
  which is what mentions need (uploaders and the uploaded_by_name of
  assets already expose display names within the album).
- **Separate per album.** Likes and threads are keyed by folder and asset;
  an asset linked to several folders (PoC imports) does not share them.
- **Cleanup.** A member removed from the album, or changed to UPLOADER,
  loses its likes in that album (with likes_updated events); its comments
  stay, without author. A photo removed from the album keeps its likes and
  comments in the album trash and loses them when the removal becomes
  final, 30 days later (M51). A deleted comment is deleted with its mentions (no
  tombstone); SQLite may keep the bytes in free pages until they are
  reused (no secure_delete). An archived album keeps everything and is
  unreachable like the rest of its data.
- **Abuse limits.** Per account, in memory: likes a burst of 60 then one
  per second, comment writes (create, edit, delete) a burst of 20 then one
  every 3 seconds; 429 rate_limited with Retry-After. Comments are at
  most 1,000 characters as shown (16 KiB stored), 20 mentions, no control
  characters besides newline and tab. Request bodies are capped at 64 KiB.
- **Audit without content.** asset.like, asset.unlike, comment.create,
  comment.edit and comment.delete rows carry ids and counts only, never
  the comment text. The text is stored in the album database like file
  names, readable by whoever can read the disk.
- **Rendering.** The server returns plain text segments; clients must
  render them as text, never as markup.

## Album management (M51): deleted albums, trash, hidden photos

- **Hidden photos are an app-level visibility, not a protection of the
  bytes.** An OWNER or CONTRIBUTOR may hide an asset; a VIEWER then gets
  it on no read path (snapshot, feed, duplicate check, original, preview,
  Live Photo component, playback copy, likes, comments, activity, "my
  likes"; 404 asset_not_found for direct requests). The original stays on
  the server disk unchanged and unencrypted, server backups contain it,
  anyone who can read the disk can read it, and copies a VIEWER downloaded
  before it was hidden stay on that VIEWER's devices. Do not present it to
  users as deletion or as protection from people who already saw it.
- **What a VIEWER still learns.** The feed keeps one sequence for
  everyone, so a VIEWER sees that an event happened (its seq, time and an
  opaque asset id turned into asset_removed) when a hidden photo is
  hidden, commented on or liked, but never its data, hash, uploader or
  comment. Event kinds are rewritten from the current hidden state at
  read time, and the two views carry different cursor epochs, so a role
  change between VIEWER and CONTRIBUTOR forces a snapshot reload instead
  of leaving hidden data on a demoted device's index.
- **Deleted albums are hidden from everyone at once** (every route 404,
  invitations revoked) and only their owner can list and restore them,
  for 30 days; the restore re-checks the stored owner inside its
  transaction and answers 404 to everyone else, members included. A
  server administrator sees only how many albums are deleted, never which.
- **Purge (the only code that deletes originals).** 30 days after
  deletion the maintenance loop deletes the album's rows and then only
  the blobs no remaining asset holds (as original, preview or Live Photo
  component). Their pool files are renamed to `.system/purge` inside the
  purge transaction, under the same per-prefix lock as uploads, right
  before COMMIT, and deleted after it; startup recovery (before the
  reconciliation) puts back files whose rows survived a crash and deletes
  the rest. An upload of the same bytes racing a purge either commits
  first (the blob is then held and kept) or finds the pool file gone in
  its pre-commit check and fails without a success reply (tested). A
  backup taken while a purge runs may report the purged originals as
  missing; run it again. Removed photos (the album trash) are never
  deleted from disk: their removal becomes final after 30 days (likes and
  comments deleted) and the original stays, as before.

## Album invite links (M57): threat model

An album's OWNER can create an invite link (role, expiry 1–30 days,
default 7, 1–20 uses, default 1, at most 20 usable links per album) and
share it through any messenger. Whoever redeems it with an account of
this server joins the album with that role. The token is the only secret
in the link; the rest is the public pairing information (server URL, TLS
pin, relay and public route), the same as the pairing QR.

- **The token is a bearer secret.** 32 random bytes (256 bits,
  base64url); the server stores only its SHA-256 (`invite_links.token_sha256`,
  like refresh tokens), returns the token once in the create reply
  (`Cache-Control: no-store`) and never writes it to a log line, an audit
  row or an error. Lookups are by hash (an index), so response times do
  not depend on how much of a token matches.
- **Forwarding.** Anyone the link is forwarded to can use it: that is what
  a link is. The limits are the owner's choices (role, uses, expiry), the
  requirement of an account on this server (a link never creates one:
  there is no sign-up, the person asks the server's administrator), and
  revocation (`DELETE .../invite-links/{id}`; deleting or archiving the
  album or changing its owner revokes every link too). The owner sees
  every account that joined through a link in the album's invitation
  history (`source: "link"`) and in the member list, and can remove it.
  Prefer one use per person, and an UPLOADER or VIEWER role for links
  sent to groups.
- **Leakage before redemption.** The preview (`POST
  /api/v1/invitations/link-preview`) and the landing page (`GET
  /i/<token>`) need no session and tell the holder of a usable token the
  album's name, the inviter's display name, the role and the expiry —
  never contents, members or remaining uses; an unusable or unknown token
  shows nothing about the album. Neither spends a use, so link previewers
  of messengers cannot consume a link (they may see the album name if
  they can reach the server). The landing page has no script
  (CSP `default-src 'none'` plus one hashed style), `X-Robots-Tag:
  noindex`, `Referrer-Policy: no-referrer`, and is not cached. The
  token is in the URL path of `web_url`; the server does not log request
  paths, but a browser history or a forwarding proxy may record it.
- **Brute force.** 2^256 tokens: guessing is hopeless; the limits keep
  lookups cheap: per client address 10 at once and then one every 6 s,
  and 10 unknown tokens per address per 15 minutes (preview, landing
  page and redeem share the address budget); redeem also counts 30
  unknown tokens per account from any address. Funnel connections without
  a PROXY header share one address key, so their lookups share one budget
  (only the link pages are affected). Limits are in memory.
- **Races.** A redemption is one `BEGIN IMMEDIATE` transaction that
  re-reads the account, the link and the album; the use is spent with a
  conditional update and a `CHECK(use_count <= max_uses)`, so concurrent
  redemptions of the last use admit exactly one account (tested). A
  member or the owner redeeming spends nothing.
- **Pins from links.** An app that pairs from an invite link trusts the
  pin the link carries, as it trusts a QR code: a link from someone who
  can tamper with the message can point the app at another server. The
  server's own landing page uses its self-signed certificate, so a
  browser shows a warning; someone who accepts it on a hostile network
  may be shown a page whose "open in app" link carries another pin. The
  app therefore shares a static page on GitHub Pages
  (https://aaaicu.github.io/withalbum/invite/) with the link fields in
  the URL fragment, which browsers do not send to GitHub. That page has
  a strict CSP (no external resources, no network access) and removes
  the fragment after reading it, but whoever can push to that repository
  could change it to read tokens: it is a trust point of its own. GitHub
  sees the visitor's IP address and browser, not the invite. Apps
  should show the server's name and fingerprint on first pairing from a
  link, and the people sharing links should use the message itself.
- **Invitation history** shows the invitee its own invitations of the last
  30 days with their outcome, and the owner the album's (a decline is
  shown to the owner as the neutral `not_joined`). 410 answers name the
  reason (`revoked_by_owner`, `album_deleted`, …) only to the invitee.

## Setup screen (M24): threat model

The browser setup screen lets the person at the Mac pick the storage disk and create the first administrator without typing console commands. It runs **before any account exists**, so it is the most exposed moment of the server's life. Design and threat model, written before the implementation:

**What it protects.** Who becomes the first administrator (and therefore owns every folder of an existing, unclaimed storage); which directory receives the originals; the setup secrets themselves.

**Who could attack it, and how.**

| Attacker | Attack | Defence |
|---|---|---|
| Device on the LAN or internet | Reach the setup routes and claim the administrator first | Setup mode exists only on the **plain loopback listener** (`127.0.0.1`/`::1`/`localhost`, no `-tls`, no `-allow-lan`). The server refuses to start setup mode on any other listen configuration; LAN and TLS listeners never get a setup route (they require an administrator anyway, M15). The bound address is re-checked after `listen` (`checkBoundAddr`). |
| Web page in the user's browser (another site) | Cross-site requests to `127.0.0.1` (CSRF), or DNS rebinding of its own name to `127.0.0.1` | `Host` must be loopback (`421 invalid_host`, same as normal mode); every setup API call needs `Content-Type: application/json` (no CORS preflight is ever answered), a same-origin `Origin`/`Sec-Fetch-Site` when the browser sends them, and after unlocking a per-session CSRF token header. The session cookie is `HttpOnly`, `SameSite=Strict`, `Path=/setup`. |
| Another local account on the same Mac, a browser extension, a local malicious page or process | Talk to the loopback port directly | A **one-time setup code** printed only on the console that started the server: 12 characters from a 32-letter alphabet (60 bits, `crypto/rand`), kept only in memory as a SHA-256, compared in constant time, valid **30 minutes**, **single use** (the first correct entry consumes it and opens one setup session), and **5 wrong entries disable it** until the server is restarted (a new code is printed then). Nothing about the machine — not even the disk list — is answered before the code is entered. |
| Script injection into the setup page | Run script in the page that holds the session | Strict CSP: the single inline script and style are allowed by SHA-256 hash only, `default-src 'none'`, `connect-src 'self'`, `img-src 'none'`, `form-action 'none'`, `frame-ancestors 'none'`, Trusted Types required; the page writes the DOM with `textContent` only. Paths and volume names are data, never markup. |
| Wrong disk (M1) | Data written to the internal disk because an external disk was unplugged | The server never creates a storage root on its own. The setup screen only registers a directory the user picked: an existing directory, or one new `WithAlbum` folder directly under a disk the user explicitly selected — and only after re-checking that the disk is still mounted (its device differs from `/Volumes`). Disks under `/Volumes` that are not mounted are shown but cannot be chosen. Registration uses the same `storage.Init` / `storage.Open` volume checks as the console, and the chosen root and volume id are pinned in the per-user config file (below). |
| Copied marker / returning disk (M37) | A copy of the volume marker (or of the whole library) on another disk is opened as the library; or a disk that was detached comes back and the running server resumes writing through database handles and an instance lock that belonged to the old mount | The marker records the disk UUID (macOS `getattrlist` volume UUID, Linux `/dev/disk/by-uuid`); a different or unreadable UUID refuses to start with a `SECURITY` error until an operator runs `-adopt-disk`. Older markers adopt the UUID of their disk on the first start (under the instance lock, logged). Once a write-time volume check fails, the running server keeps refusing (503 `storage_unavailable`, health `unavailable`) until it is restarted. Tested on hdiutil disk images (`docs/CHAOS_RESULTS.md`), not on real external disks. |
| Long-running exposure | Setup mode left open | Setup routes exist only while the server is in setup mode. When the administrator is created, the same process switches to normal mode and the setup routes are gone (`404`); a restarted server never enters setup mode again for that storage. |

**Information shown.** After the code is entered: candidate directories with their path, file system type, free/total space, and whether they hold WithAlbum data. Paths are acceptable here because only the person at the console can unlock the screen and only over loopback; nothing of this is reachable in normal mode.

**Where the choice is kept.** Without `WITHALBUM_ROOT`, the chosen storage root and its volume id are written to a per-user config file (`WITHALBUM_CONFIG`, default `os.UserConfigDir()/WithAlbum/server.json`, mode `0600`, directory `0700`, written atomically). Later starts and the console commands use it; `WITHALBUM_ROOT` always takes precedence. A root named in that file that is missing or unregistered stops the server (fail closed) instead of entering setup mode, because it means the registered disk is not there.

**Switching to normal mode without a restart.** Setup mode and normal mode use the same plain loopback listener. Registering the storage runs the normal startup sequence (`openApp`: volume check, instance lock, metadata, reconciliation), and the lock is held from then on, so no console command can change the storage meanwhile. Creating the administrator uses the same `ClaimBootstrap` transaction as `admin init` (audit rows `account.bootstrap_claim` and `setup.complete`, `via=setup`); only then is the request handler atomically replaced by the normal API handler built from that same opened storage. No setup state survives the switch.

**Accepted risks.** Anyone who can read the server's console output (the terminal, or the LaunchAgent log file) can complete setup within the code's lifetime; protect that log like the console. A local process can burn the code with 5 wrong guesses (denial of service until restart). The plain loopback listener is not encrypted; other local users cannot read loopback traffic of another user's browser on macOS, but a local administrator (root) can.

## Administrator accounts and recovery (console only)

The first administrator can be created at the server console or, on the machine itself, with the setup screen above; never over the network:

```bash
WITHALBUM_ROOT=/path/to/root withalbum-server admin init -login <name>
```

`admin init` takes over the locked bootstrap account (`admin`) that owns every folder created before accounts existed, keeping its user id, so those folders keep their owner. It works once; a second run is refused without changes. Passwords are Argon2id hashes (PHC string with its parameters); they are typed twice on the terminal without echo, or read as one line from stdin when stdin is not a terminal. They are never accepted as command-line arguments and never printed or logged. Avoid passing a password through `echo`/`printf` in an interactive shell, because shells may keep it in their history; use the terminal prompt or a file with restricted permissions.

**Lost administrator password:** stop the server (the admin commands need the storage lock and refuse with `LOCKED` while it runs), then at the server console run

```bash
WITHALBUM_ROOT=/path/to/root withalbum-server admin reset-password -login <name>
```

Anyone with console access to the server and write access to the storage can do this; protect the machine and its user account accordingly. Every account change is recorded in the `audit_log` table (without passwords or hashes). A reset signs out every device of the account (all its sessions are revoked in the same transaction); disabling an account does the same.

## v1.4 계정/앨범 권한 설계 상태

`internal/authz`의 정책은 HTTP 서버의 모든 관리자·앨범 라우트에서 매 요청 적용됩니다(`internal/httpapi/middleware_authz.go`). 최초 관리자는 콘솔 명령(`admin init`)으로만 만들 수 있고, 대시보드 페이지·health·login·refresh·초대 링크 미리보기·초대 링크 안내 페이지 외 모든 API는 세션이 필요합니다. 서버 관리자도 소유·멤버가 아닌 앨범의 데이터는 읽을 수 없습니다(404). 초대·역할 변경·추방·소유권 이전은 앨범 OWNER만 할 수 있고 같은 트랜잭션에서 감사 로그에 남습니다. LAN 공개는 위 조건(TLS + 관리자 + 명시적 플래그)에서만 가능하며, 인터넷 공개나 실사용 원본의 유일 저장소로 사용하면 안 됩니다.

최종 정책은 [ACCESS_CONTROL_v1.4.md](docs/ACCESS_CONTROL_v1.4.md) 참조.

## Security review (M41, 2026-10)

Internal adversarial review after the internet routes (funnel, relay) and the social, location and camera features: threat model [`docs/THREAT_MODEL.md`](docs/THREAT_MODEL.md) (STRIDE per entry point and actor), findings and the brief for an external reviewer in [`docs/SECURITY_REVIEW_2026-10.md`](docs/SECURITY_REVIEW_2026-10.md). Summary:

- **Fixed:** remote login failures could lock an account out at home too (per-account limit now counted separately for remote and home logins); random refresh tokens from the internet took the database write lock (now refused read-only first); release binaries were built with the minimum Go version of `go.mod` (now the latest stable Go, gated by `govulncheck`); a stored filename could be `..`; `sips` decoded arbitrarily large canvases (now ≤ 120 MP); bidirectional-override and control characters in comments, album names and device labels; the server could run as root (now refused unless `WITHALBUM_ALLOW_ROOT=1`).
- **Fixed since:** funnel connection slots per client address (at most 48 of 128), an Argon2id slot that remote logins can never take, failed-login audit rows pruned (180 days, 100,000 rows), a memory limit for the preview and playback tools (M129).
- **Accepted:** originals keep their GPS tags even when locations are hidden in the API; a small timing difference for UPLOADER duplicates; the PROXY header is trusted from local processes (rate-limit key only); a verified backup is trusted content on restore.
- **Automated:** CI job `security-checks` (`govulncheck` linux+darwin, `staticcheck`, `gosec` with triaged exclusions, short fuzz runs) on every PR and weekly; an exhaustive route × caller × transport authorization matrix (`internal/httpapi/authz_matrix_test.go`) that fails on any unclassified route.
- **Still required:** an external human review (see the brief) before relying on a public route for irreplaceable photos.

## Security review (M15, 2026-10)

Scope: the change that allows a LAN listener, and the whole unauthenticated and authenticated surface it exposes. Method: code reading of every route and middleware, plus tests (`server/listen_test.go`, `internal/tlsid`, `internal/httpapi/security_test.go`, `authz_test.go`) and a binary smoke test over a real private LAN address with a pinned client.

| # | Area | Finding | Risk | Status |
|---|---|---|---|---|
| 1 | Downloads | Originals were served with the Content-Type sniffed at upload; an uploaded HTML (or XHTML/SVG-as-XML) file opened by URL ran as a page of the server origin, next to the readable CSRF cookie and the session cookies (stored XSS by any CONTRIBUTOR). | High | **Fixed:** `Content-Security-Policy: …; sandbox` + `Content-Disposition: attachment` on originals; test `TestStoredHTMLIsNotServedAsDocument`. |
| 2 | Transport | Non-loopback listen must not be possible without TLS, a usable administrator and an explicit flag; public addresses and names must be refused. | High | **Implemented:** `checkListen` (table test `TestCheckListen`), `listenAllowed` (`TestListenAllowedNeedsUsableAdmin`), smoke test of every refusal. |
| 3 | Headers | No frame, referrer or CSP protection on API responses. | Medium | **Fixed:** `securityHeaders` on every response; HSTS policy as above. |
| 4 | Rate limiting | The per-IP login limit keyed on the full IPv6 address: one LAN host can rotate through its /64 (privacy addresses) for a fresh budget. | Medium | **Fixed:** IPv6 keys use the /64 prefix (`rateKey`); the per-account limit was already independent of the IP. Forwarding headers stay untrusted (TCP peer only). |
| 5 | Preview decoder | Concurrent uploads each decoded an image of up to 40 MP (16-bit PNG: ~320 MiB) at the same time: memory exhaustion by an authenticated uploader on small devices. | Medium | **Mitigated:** previews are decoded one at a time. The 40 MP cap stays; a streaming decoder / lower cap for Pi is follow-up. |
| 6 | DNS rebinding | A web page could re-point its own name at 127.0.0.1 and talk to the plain loopback listener (login attempts, health). | Medium | **Fixed:** `421 invalid_host` unless Host is loopback (plain listener). On TLS the pin/certificate check of browsers blocks it. |
| 7 | Limits | `MaxHeaderBytes` was 1 MiB. | Low | **Fixed:** 64 KiB. `ReadHeaderTimeout` 10 s (also bounds the TLS handshake), `IdleTimeout` 60 s. No `ReadTimeout`/`WriteTimeout` on purpose (multi-minute uploads/downloads over Wi-Fi), but a body that brings no byte for 2 minutes ends its request (M129); bodies are only read after authentication, upload size is capped at 512 MiB and by the free-space reserve. |
| 8 | Health | Unauthenticated `GET /api/v1/health` returns `status`, `version`, `storage` (ok/unavailable) and `integrity` (ok/warning) — no paths, volume ids or counts. | Low | **Accepted:** the app needs version and state before login; the booleans reveal no data. |
| 9 | Cookies | `Secure` is set from `r.TLS`; verified over TLS (test and smoke). `__Host-` prefixes are not used. | Low | Accepted; prefix rename would break existing browser sessions only, follow-up. |
| 10 | Logs | `http: TLS handshake error from <ip>` lines from LAN scanners are logged without rate limit. | Low | Accepted (no secrets in them). |
| 11 | Connections | No cap on concurrent connections per client. | Low | Deferred (home LAN; Argon2id work is already bounded to 2 concurrent hashes, 503 busy beyond). |
| 12 | Auth/session/CSRF | Re-checked: 256-bit opaque tokens stored as SHA-256, constant-time compare, refresh rotation with reuse detection, account re-read per request, CSRF token required for cookie-authenticated unsafe methods, JSON content type required (no CORS preflight answered), dummy hash against account enumeration. | — | No change needed. |
| 13 | Routes | Re-checked all 33 declared routes: 4 public (dashboard page, health, login, refresh), every other path under `/api/v1/` including unknown ones is 401 without a session — over TLS too (`TestLANOverPinnedTLS`, smoke sweep of 30 paths). New `GET /api/v1/admin/server/tls` is SERVER_ADMIN only and returns fingerprints only. | — | Verified. |
| 14 | File paths | Pool/preview paths derive only from SHA-256 values computed by the server or validated as 64 lowercase hex on import; ids in URLs are only database keys; upload filenames are reduced to a base name and only stored/echoed (now RFC 2231-encoded in Content-Disposition). | — | No change needed. |
| 15 | Error messages | Unexpected errors are logged and answered with a fixed code (`internal_error`, `metadata_read_failed`, …); no paths, SQL or stack traces reach clients. The password policy message names only the rule. | — | No change needed. |

Not covered: external penetration test, fuzzing of the image decoders, real-device iOS/Android pinning implementation, behavior behind a reverse proxy (not supported; `-trust-proxy` is a follow-up).
