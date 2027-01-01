# Everyday use

Where to find the things you do most, and what to do when you are locked out.

- **A website:** Websites → New website. Choose files, a single-page app, a reverse proxy or PHP, enter the domain, choose HTTPS and a security profile. Then **Review & publish**.
- **A certificate:** HTTPS → Certificates → Request certificate. One window asks for the domains, who issues it and, for a wildcard, the DNS provider. A website with HTTPS gets its certificate by itself.
- **A DNS record:** Hosting → DNS records, for the names at home (UniFi) and on the internet (Cloudflare). See the [guide](dns-records.md).
- **Several websites at once:** the Websites list has the security profile as a dropdown in every row. Change it there, then publish once.
- **Protection:** start a new app with the *Monitor* profile, look at Security events for a few days, then switch to *Balanced*. A false alarm can be excluded from the event itself.
- **Sign in with a passkey:** open the console over HTTPS, go to your name → Account → Passkeys → Add a passkey. If you open it by IP address or plain HTTP, the same card leads to **Secure Wabby**, which gives the console [a name and HTTPS of its own](install.md#a-secure-address-for-the-console). From then on the sign-in page has "Sign in with a passkey". Passkeys work only over HTTPS and by a name (or on `localhost`), not by IP address or plain HTTP.
- **Behind a CDN:** Settings → Engine and network → Proxies in front of Wabby. Enter the CDN's address ranges and, if it has one, its header with the visitor's address. Websites behind different CDNs: add each CDN with its own header under *CDNs with a header of their own*. See the [guide](behind-a-cdn.md).
- **Your own console:** Settings → Secure address shows how it is reached and [who can open it](install.md#who-can-open-the-console).
- **The console does not open any more:** this command on the server opens it at `http://YOUR_SERVER_IP` for 30 minutes. [More about it](install.md#the-way-back-in).

  ```bash
  docker exec wabby wabby console open
  ```

- **Forgot the password:** this also turns off two-factor sign-in and removes the passkeys of that user.

  ```bash
  docker exec -it wabby wabby-console reset-password admin
  ```

- **Command line:** create an API token under Settings → API tokens, then use the address at which you open the console. If only [trusted networks](install.md#who-can-open-the-console) can open it, run this from one of them.

  ```bash
  export WABBY_URL=https://wabby.example.com WABBY_TOKEN=YOUR_API_TOKEN
  wabby-cli status
  wabby-cli config export wabby.json
  wabby-cli config apply wabby.json --publish
  ```
