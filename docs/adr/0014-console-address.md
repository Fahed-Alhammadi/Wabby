# 0014: The console is reached on port 80 first, then at a name of its own

Date: 2026-12-29

## Decision

A new installation opens only ports 80 and 443. The console is set up at `http://SERVER-IP`, gets a name and HTTPS of its own, and
then closes the IP address. Port 8090 stays inside the container, for the health check and for people who open it on purpose.
Installations from before 1.6 do not change: port 80 never leads to their console by itself.

**The state belongs to the machine.** `/data/console/access.json` says how the console may be opened: `off` (made before 1.6), `setup` (open)
or `closed`, the names at which an administrator signed in, whether the address stays open, and the trusted networks. It is a file and not in the
database, because a restore replaces the database: an old backup must not decide whether this machine can be reached. After a restore a closed
address is open again.

**Only a sign-in closes the address.** A finished sign-in of an administrator over HTTPS, at a name that leads to the console in the published
configuration, with a valid certificate, is the proof that the name works. The address test is only advice. When no proven name
leads to the console any more, the address opens again and the administrators get a message.

**Who gets in on port 80.** Plain HTTP, and an IP address or `localhost` as the `Host`, never merely an unknown name: any website on the internet can
point its own name at this server and read the console through a visitor's browser. This is asked before the websites, so a website cannot take the
address over. A closed address answers 404 like any unknown name, and does not lead to the console's name, because that
would tell it to every scanner.

**The way back in is a file in `/run/wabby`.** `wabby console open` writes it, for at most 30 minutes. The engine, the console and the rescue read it
themselves, so it works while any one of them is down. Blocks on addresses, the list of trusted networks and sign-in locks do not hold
for the console in that time.

**When the engine keeps failing,** `wabby-console rescue` answers on port 80 between the tries. It has no database and no secrets, and passes only requests
for an IP address or `localhost` on to the console. It ends before every try, so the engine always gets its port back. A saved
configuration that stops the engine can be left out for one start, when an administrator asks for it.

**Trusted networks.** The check is in the console, for every way in. This machine and its default gateway never count as a visitor's address,
because Docker often shows the gateway instead of the visitor. While there is a list, only proxies that an administrator approved may say
where a visitor is: operators can change the trusted proxies of the configuration, and so could let themselves in.

A local address inside a range of proxies may be a proxy or anybody else, also the gateway of another Docker network, so it only counts when it is
entered by itself. The same holds for the networks of this machine, also with public addresses. A request that carries the headers of a proxy
which is not trusted is refused, because that proxy would stand for all its visitors. One that adds no headers cannot be noticed.

**A session made over plain HTTP does not count over HTTPS**, because its cookie could be read on the network. It also counts only at the host where it
was made. Browsers go on to send it to a name that no longer leads to the console, so the engine takes the console's cookies out of every
request that is not for it, the console ends the sessions of such a name, and only administrators can use the name again. The names of the cookies
hold a random word of the installation (`/data/console/instance`), so the cookies of another Wabby, which may be the app, pass. The sessions from before 1.6
end with the update: they had neither a host nor such a name.

**A website that proxies to the console's own port** keeps the cookies, and the engine then connects to nothing but this machine. It is a website of the console
for the roles too, with its pool: a page beside the console can use it as whoever is signed in there. When the pool leads here by an address
outside the container, such as `http://host.docker.internal:8090`, Wabby cannot see that. Asking the server proves nothing, because a stranger's could pass the
question on. So the first sign-in of an administrator through it decides: whoever stands there gets that session anyway. The address then counts as the console at
this name until no website there uses it, and is not taken over from a backup. Until then a sign-in there is refused with the reason, instead of ending at the sign-in page
again. It is also refused when the website does anything besides leading here, because an operator may have set that up. The refusal names the short way, which needs
no such sign-in: `http://127.0.0.1:8090` as the server in the pool. The security profile does not count there: its redirects and browser headers are gone before the
session is made.

**For the roles a question is enough.** When an operator changes a website, a pool or an access policy, the console sends a random word to the servers in question and sees
whether it arrives here. A server that passes it on without need only keeps its own pool to the administrators. So nobody can prepare such a website
before the first sign-in. One that hides where it leads is not found, but it belongs to whoever runs it, and the first sign-in is still needed for the cookies.

**No page of an operator at the console's names.** Pools, access policies and files of a website of the console belong to it. Its profile holds without redirects and browser
headers, and it never shows an error page that somebody wrote. Everywhere else such pages run in a sandbox without the origin of the website.

## Considered

- **Keep port 8090**: works, but every installation has a second, unencrypted port that people open to the internet or forget.
- **The running console takes port 80 when the engine fails**: a console that hangs would keep the port from the engine, and all
  websites would stay down. So it is a small program of its own.
- **Leave the websites out by itself after some crashes**: a passing fault, such as a slow disk, could then keep all websites off
  until a person acts.
- **The state in the database or in the published configuration**: a restore or going back to a revision could lock people out.
- **Close the address when the test passes**: the test runs on the server and cannot see what a browser at home sees.

## Consequences

- During the setup, the 30 minutes, with "Keep the IP address open", and in the rescue, passwords go over the network unencrypted. The internet
  can reach the page too when the router forwards port 80. The console and the guide say so.
- If port 80 cannot be opened at all, only port 8090 helps. An engine that hangs without stopping starts no rescue.
- That the gateway stands for hidden visitors is a sign and no proof. Other setups can hide addresses in ways Wabby cannot see.
- Somebody with very many addresses can make signing in at the rescue take several tries.
- While there is a list, a new proxy must be approved before anybody can open the console through it.

## Checked by

`internal/door`, `internal/engine/address_test.go`, the `access`, `networks`, `addresstest` and `repair` tests in `internal/manager`,
`tests/smoke.sh`, `tests/update.sh`, `tests/restore.sh`, and the browser tests. What was not tried is in the
[implementation status](../IMPLEMENTATION_STATUS.md).
