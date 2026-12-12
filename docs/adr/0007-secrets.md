# 0007. Secrets are encrypted with a key Wabby creates itself

**Status:** accepted

## Decision
- On first start the console creates a 32-byte master key at `/data/console/master.key` (mode 0600). No secret has to be supplied in `.env`.
- Stored secrets (certificate keys, DNS tokens, SMTP and ntfy credentials, webhook secrets, the OIDC client secret, CrowdSec key, backup passphrase, TOTP seeds) are sealed with AES-256-GCM and a `v1:` prefix so the format can change later.
- The API returns an empty value and a `…Set: true` flag instead of a secret. Sending an empty value keeps the stored one.
- At start the console checks that the key opens a known sealed value. A wrong or missing key stops the start with a clear message instead of failing later.
- Backups are encrypted separately with the user's passphrase and contain the master key, so a backup can be restored on a new machine.

## Consequences
- The key and the database are on the same volume. This protects against leaking the database alone (a copied file, a support bundle), not against someone who reads the whole volume.
- Losing the key without a backup loses the stored secrets. Certificates can be issued again; tokens must be entered again.
