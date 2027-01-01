# Architecture decisions

Short records of decisions that are expensive to change. Add a new numbered file for a new decision; do not rewrite an old one, mark it superseded.

| No. | Decision |
| --- | --- |
| [0001](0001-two-processes.md) | Engine and console are separate processes and images |
| [0002](0002-control-channel.md) | The control channel is a Unix socket with full-snapshot apply |
| [0003](0003-configuration-storage.md) | Configuration is stored as typed resources with drafts and revisions |
| [0004](0004-libraries.md) | Which libraries are used, and what is written in-house |
| [0005](0005-certificates.md) | The console owns certificates; the engine only receives them |
| [0006](0006-crash-recovery.md) | Last-known-good configuration and restart behaviour |
| [0007](0007-secrets.md) | Secrets are encrypted with a key Wabby creates itself |
| [0008](0008-container-user.md) | Containers start as root and drop to PUID:PGID |
| [0009](0009-one-container.md) | One container runs both programs |
| [0010](0010-ports.md) | The container listens on 80 and 443 |
| [0011](0011-website-defaults.md) | Website defaults are filled in by the console; error pages are never files |
| [0012](0012-ip-lists-and-custom-rules.md) | IP lists live apart from the configuration; list rules and custom rules |
| [0013](0013-sign-in-page.md) | A sign-in page of Wabby's own; the cookie says who, the engine knows what |
| [0014](0014-console-address.md) | The console is reached on port 80 first, then at a name of its own |
| [0015](0015-dns-records.md) | DNS records are changed where they are kept |
