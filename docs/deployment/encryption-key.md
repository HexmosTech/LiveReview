# ENCRYPTION_KEY

LiveReview stores git provider tokens (PAT, OAuth access/refresh token, OAuth client
secret, GitHub App installation token), webhook secrets, and the arguments of webhook
and manual-review jobs encrypted with AES-256-GCM. The API and workers need
`ENCRYPTION_KEY` to start. Setting it is the only thing anyone has to do, once.

## Setting it up

| Install | What to do |
|---------|------------|
| `lrops.sh` | Nothing. Install, `start` and `update` create the key in `.env` and say so. |
| Docker Compose | `echo "ENCRYPTION_KEY=$(openssl rand -hex 32)" >> .env`, then `docker compose up -d`. |
| From source | Add the same line to `.env`. |
| Raw deploy (production, staging) | `make setup-encryption-key`. Creates the keys and stores them in the GitHub variables with the other secrets. `check-env-*` refuses to deploy without one. |

**Back the key up** (a password manager is fine). Without it the stored tokens cannot be
read and every git connector has to be set up again. Never change or remove it, and do
not reuse `JWT_SECRET`.

## Upgrading an existing install

There is no migration command. The first start with the new version encrypts what is
already stored and logs its progress:

```
[INFO] One-time upgrade: encrypting 214 stored secrets. This runs only once; please do not stop LiveReview while it runs.
[INFO] One-time upgrade complete: 214 secrets encrypted in 1.2s. ...
```

- It runs in one transaction: if it is interrupted, nothing changes and the next start
  runs it again.
- When several processes start together, one does the work and the others wait.
- Completion is recorded in `system_settings` (`secrets_encryption`). Later starts only
  read that row, which also checks that the key is the right one.
- An older version cannot read encrypted tokens. `lrops.sh update` backs up the
  database first; on other installs, rolling back means restoring a backup.
- If an older version did write plaintext again, the first read logs a warning and the
  next start encrypts it.

## What it protects against

It protects database dumps, backups and replicas. It does not protect against someone
with access to the app host, who can read the key from the env file or process memory.
AI connector keys, chat bot tokens and Sentry/New Relic keys are not yet covered.

## For developers

- `go test ./internal/secretbox` fails if a function queries an encrypted column without
  using `secretbox`.
- On a scratch database, `scripts/securitystandards/secret_tripwire.sql` records every
  plaintext write.
- A new encrypted column goes in `secretColumns` in `internal/secretbox/migrate.go`, with
  `markerVersion` bumped so existing installs encrypt it on their next start.

## Webhook secrets

Each git connector's webhooks have their own secret, derived from `ENCRYPTION_KEY`
and the connector ID. There is nothing extra to set, and the key itself is never
sent to a provider.

- **Upgrading:** the first worker start updates existing webhooks in the background,
  one every 3 seconds. A webhook that is still on the old shared secret keeps being
  accepted until it has been updated. To see how many are left, look for failed
  `webhook_install` jobs, and for `old shared secret` warnings in the API log.
  A webhook that cannot be updated (for example, its token was revoked) stays on the
  old secret until the repository is reconnected.
- **Webhooks you added by hand** to a repository LiveReview has no record of are now
  rejected with 401. Enable the repository from LiveReview so it installs the webhook.
- **Changing `ENCRYPTION_KEY`** changes every webhook secret, so webhooks must be
  reinstalled.
