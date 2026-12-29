# Getting help

Wabby is made by one person. A question with the right details gets a good answer much sooner.

## Look here first

| What you see | Try this |
| --- | --- |
| A website does not open at all | Does its name lead to your server? A missing or misspelt DNS entry is the usual reason. |
| "This address is not served here" | The website is not published yet, or the name in Wabby is spelled differently. |
| 502 or 503 | The app behind it does not answer. Look at **Upstreams**. |
| 403 on something you did yourself | **Security events** names the rule. You can exclude a false alarm right there. |
| The certificate does not come | **Certificates** shows the last error of the certificate authority. |
| The console does not open any more | `docker exec wabby wabby console open` on the server, then [the way back in](docs/guides/install.md#the-way-back-in). |
| You forgot the password of the console | [Set a new one](docs/guides/using-wabby.md) on the server. |
| Every website answers 503 | [When the engine cannot start](docs/guides/install.md#when-the-engine-cannot-start) |
| An app behaves oddly behind Wabby | [App guides](docs/guides/apps.md) |

The [documentation](docs/README.md) has the rest, and `docker logs wabby` often says it in one line.

## Ask

- **A question or a problem:** [open an issue](https://github.com/Fahed-Alhammadi/Wabby/issues/new/choose). Look through the
  [existing ones](https://github.com/Fahed-Alhammadi/Wabby/issues?q=is%3Aissue) first, also the closed ones.
- **A security problem:** [report it privately](https://github.com/Fahed-Alhammadi/Wabby/security/advisories/new).

Please leave out passwords, tokens, your public address and the addresses of your visitors.

Only the [latest release](https://github.com/Fahed-Alhammadi/Wabby/releases/latest) is supported. If yours is older, update
first: the problem may be gone.
