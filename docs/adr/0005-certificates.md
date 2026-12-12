# 0005. The console owns certificates; the engine only receives them

**Status:** accepted

## Decision
- The console requests, renews, imports and stores certificates. Private keys are encrypted in its database (see 0007).
- The engine gets certificates and keys as part of each snapshot and keeps them in memory, and in its last-good file (mode 0600).
- ACME challenges are answered by the engine, because it owns ports 80 and 443. The console hands it the token for HTTP-01 or the temporary certificate for TLS-ALPN-01 over the control channel and removes it afterwards. DNS-01 is done by the console alone.
- The internal certificate authority is created by the console on first use. Its key never leaves the console.
- A site whose certificate is missing or failed still loads the rest of the configuration. The engine presents a self-signed placeholder for that name and the console shows the reason.
- An expired certificate is still presented (a browser warning is better than a closed port), and the console alerts well before.

## Consequences
- Renewal needs the console to be running. If it is down for weeks, certificates expire. Alerts cover this; the default renewal window is 30 days.
- A restored backup brings back the same keys and the same internal CA, so devices that trust the CA keep trusting it.
