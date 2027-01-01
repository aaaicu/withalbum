# Sign in with Google or Apple (M54)

An account on the home server can link one Google and one Apple identity and
then sign in with it instead of typing its password. Nothing else changes:
accounts are still created by an administrator (or, later, through an
invitation link), roles and album permissions are the same, and the password
keeps working.

## How it works

1. The app asks the server for a nonce: `POST /api/v1/auth/sign-in/nonce`
   (public; answers the nonce and the providers this server accepts).
2. The app runs the provider's own sign-in on the phone (Google Sign-In,
   Sign in with Apple) with that nonce — Google gets it as is, Apple gets its
   SHA-256 in hex — and receives an **ID token**, a JWT signed by the
   provider.
3. The app sends the token and the nonce to the server.
   - **Link** (once, signed in with the password):
     `POST /api/v1/me/sign-ins {provider, id_token, nonce, current_password}`.
   - **Sign in** (later): `POST /api/v1/auth/sign-in {provider, id_token,
     nonce, device_name, platform}` → the same tokens as a password login.
4. The server verifies the token itself (`internal/auth/oidc`):
   - RS256 signature with the provider's published key
     (`https://www.googleapis.com/oauth2/v3/certs`,
     `https://appleid.apple.com/auth/keys`; fetched on demand, cached for up
     to 6 hours, refetched at most once a minute for an unknown key id);
   - issuer (`https://accounts.google.com` or `accounts.google.com`;
     `https://appleid.apple.com`);
   - audience = one of **this app's client IDs** (below), so a token issued
     to any other app is refused;
   - expiry and issue time (2 minutes of clock skew);
   - the nonce: issued by this server, unused, less than 10 minutes old, and
     named in the token. Every nonce is used up by the first request that
     presents it, whatever the result.
5. The account is found by the provider's stable subject identifier (`sub`),
   **never by e-mail address**. The address in the token is stored only to
   show the account which identity is linked.

## What the server needs

Only the app's **public** client IDs — no secret, key or certificate of
Google or Apple is ever on the home server.

| Setting | Flag | Environment | Default |
|---|---|---|---|
| Google | `-google-client-ids` | `WITHALBUM_GOOGLE_CLIENT_IDS` | the WithAlbum app's public client IDs (built in since M62: the iOS client and the web client Android requests tokens for) |
| Apple | `-apple-client-ids` | `WITHALBUM_APPLE_CLIENT_IDS` | `aaaicu.withalbum.app` (the app's bundle ID) |

Values are comma-separated; `off` turns a provider off. For Google, list the
iOS client ID and the web ("server") client ID the Android app requests ID
tokens for. For Apple, the bundle ID covers native sign-in on iPhone; a
Services ID is needed only for a web flow (Android, browsers), which the app
does not use yet.

The only outbound connections are the two key set URLs above, made when
someone signs in or links. If they cannot be reached and no recent key is
cached, sign-in answers `503 provider_unavailable` and the password login
still works.

### A server with no route out (Docker, M62)

`-oidc-keys-dir <dir>` / `WITHALBUM_OIDC_KEYS_DIR` makes the server read
`<dir>/google.json` and `<dir>/apple.json` instead of fetching — it then
makes no outbound connection at all. Another process keeps the files fresh:

```sh
withalbum-server oidc-keys -out <dir>            # every 6 hours (-every), forever
withalbum-server oidc-keys -out <dir> -once      # one refresh, exit 1 on failure
```

It contacts only the two fixed key set URLs (no redirects), checks that each
document has a usable RSA key of 2048 bits or more, and atomically replaces
the file (mode 0444); a failed download keeps the old file and retries in 5
minutes. The server re-reads a file at most once a minute (when a token names
an unknown key) and every 6 hours, and does not trust a file older than 72
hours (`503 provider_unavailable`). In `compose.yaml` this is the `keys`
container, which shares only the read-only key volume with the server.

## The dashboard for accounts without a password (M109)

An account made by signing up with Google or Apple has no password, and the
provider's sign-in cannot run in the dashboard: Google accepts only
registered web origins, and a home address such as `https://192.168.0.20:8787`
cannot be one. So the dashboard signs in through the app instead:

1. The login screen's "앱으로 로그인" asks `POST /api/v1/auth/web-sign-in`
   and shows the six-digit code it gets (with a secret `request_id` it keeps).
2. In the app, Settings › 웹 관리 화면 로그인 takes the code, shows which
   browser and address wait (`POST /me/web-sign-ins/lookup`), and approves
   or refuses (`/approve`, `/deny`). Only an app session can do this.
3. The browser polls `POST /api/v1/auth/web-sign-in/poll` every two seconds;
   once approved it gets an ordinary dashboard session of the approving
   account.

The code names a waiting request, not an account, so nothing about accounts
is revealed, and typing a code can only sign a browser in to one's own
account. Requests are kept in memory for five minutes, used once, at most
three per client address; wrong codes count against the account like failed
logins. The risk left is someone reading their code to you and asking you to
type it — the app says not to.

## Security notes

- **Linking needs the current password.** A stolen session or an unlocked
  phone must not be enough to add a lasting way into the account.
- **A sign-in never creates an account.** An identity no account linked gets
  `401 identity_not_linked`. Signing up is a separate request (below).

## Sign up with Google or Apple (M65)

`POST /api/v1/auth/sign-up` makes a USER account from a verified ID token,
in one of two ways (the nonce reply's `sign_up` lists those this server
offers):

- **With an album invite link** (`invite_token`): the account is active at
  once and joins that album with the link's role (`201`). The link is checked
  before the nonce is used.
- **Without a link**: the account is created **disabled** and waits for the
  administrator (`202 {"status":"pending"}`); signing in answers
  `403 sign_up_pending` until then. The dashboard's 사용자 page lists the
  requests (가입 요청) to approve (enable) or reject (delete). At most 20 wait
  at once (`429 sign_up_queue_full`). `WITHALBUM_SIGN_UP_REQUESTS=off` turns
  requests off (`403 sign_up_closed`); links keep working.

There is no open sign-up: the server may be reachable from the internet, so
a stranger who knows its address gets no usable account without a link or
the administrator. An identity that already has an account just signs in.
The new account's password is random and never shown, so it signs in with
its identity only; its login name comes from the e-mail address and its
display name from the app, the token's name or the address. Audited as
`account.sign_up`, `account.sign_up_approve`, `account.sign_up_reject`.
- A disabled account cannot sign in (`401 invalid_credentials`, as with the
  password). Disabling or a password reset still revokes every session.
- One identity per provider per account, one account per identity
  (`409 provider_linked` / `409 identity_in_use`).
- Unlinking (`DELETE /api/v1/me/sign-ins/{provider}`) keeps the sessions made
  with it; revoke devices to end them.
- A server administrator can see which providers an account linked
  (`GET /api/v1/admin/users/{user_id}/sign-ins`) and remove a link for a
  lost or taken-over Google or Apple account
  (`DELETE /api/v1/admin/users/{user_id}/sign-ins/{provider}`), but never
  add one: linking always needs the holder's password and their own ID
  token.
- Failed sign-ins count against the client address per provider (the login
  rate limiter, remote and home counted separately); they never lock any
  account's password login.
- Nonces are kept in memory (SHA-256 only): at most 32 outstanding per client
  address and 8192 in all, the oldest dropped first; a restart forgets them.
- Audit: `account.identity_link` (allowed / denied with a reason),
  `account.identity_unlink` (the administrator as actor when they unlinked),
  and `auth.login` with `"method": "google"` or
  `"apple"`. Tokens and subject identifiers are never logged.
- Google and Apple learn that this person used the app's sign-in, as with
  any app that offers it. They learn nothing about the home server.

## People (Apple Developer and Google Cloud)

- Apple: enable **Sign in with Apple** for the App ID `aaaicu.withalbum.app`
  and add the capability to the app target. App Store guideline 4.8 requires
  it when another social sign-in is offered.
- Google: in the Google Cloud project of the app, an OAuth client of type
  iOS (bundle ID `aaaicu.withalbum.app`), one of type Android (package and
  signing certificate SHA-1) and one of type Web (its ID is what the Android
  app asks tokens for). Client IDs are not secrets; client secrets are not
  needed and must not be added to this repository.

## Accounts without a password, and deleting an account (M66, M67)

An account made by signing up has no password (`has_password: false` in
`GET /me`). Its last linked identity cannot be unlinked by the account
itself (`409 last_sign_in`). An administrator can set a password for it
(`admin reset-password`), or remove a taken-over identity.

The account can also set its first password itself (M145, `first_password` in
`server_features`): `POST /api/v1/me/password` with the new password and a fresh
ID token of an identity linked to this account; a session alone is refused
(`403 invalid_credentials`), and an account that has a password changes it with
the current one only (`409 password_exists`). In the app: Settings → sign-in
methods. An administrator needs a password for what the dashboard confirms with
it: the mail account, its e-mail address, two-step sign-in and deleting a user.

Every account can delete itself: `POST /api/v1/me/delete`, proven with the
password or with a fresh ID token of a linked identity. What goes and what
stays is described in `docs/API_v2.yaml`. Photos moved to an album's trash
leave the album after 30 days as usual; the original files in the storage
pool and backups are the server operator's to remove.
