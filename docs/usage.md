# Usage and HTTP API

## Proxy

### Configuration

The default configuration file on **Windows, macOS and Linux** is `~/.config/gportless/config.toml`. On Windows, `~` is the current user's home directory. On Unix, an absolute `XDG_CONFIG_HOME` overrides the default configuration directory. Pass `--config FILE` to select a file explicitly. A missing default file uses built-in settings. An explicit missing file or unknown TOML field reports an error.

```toml
[proxy]
scheme = "https"
port = 14443
allowed_suffixes = ["localhost"]
allowed_hosts = ["api.dev.example.test"]

[tls]
mode = "local_ca"
```

By default the proxy serves HTTPS on port 443. Choose a high port if your OS restricts binding low ports. Restart the proxy after changing the file. Explicit listener flags take precedence. For example, `--http-port 1355` selects both HTTP and port 1355. Point your custom hostnames at loopback through DNS or your hosts file. Register their current ports through the API or CLI. A short CLI name such as `web` expands to `web.localhost`. The API takes a full hostname.

| Data | Unix default | Windows default |
| --- | --- | --- |
| Persistent routes and instance lock | `~/.local/state/gportless/` | `%LOCALAPPDATA%\gportless\state\` |
| Development CA and trust records | `~/.local/share/gportless/pki/` | `%LOCALAPPDATA%\gportless\pki\` |
| Control discovery | `$XDG_RUNTIME_DIR/gportless/control.json`, falling back to `run/control.json` under the state directory | `%LOCALAPPDATA%\gportless\run\control.json` |

Absolute XDG state and data paths override the Unix defaults. An explicit `--state-dir DIR` takes precedence over `GPORTLESS_STATE_DIR` and puts the instance lock, route snapshot and discovery file together in DIR. It leaves configuration and CA selection independent. Use a different public port for each simultaneous instance. [XDG directories](https://specifications.freedesktop.org/basedir/latest/)

The proxy creates `index.html` beside the configuration file on first startup and reads it at each subsequent startup. Existing templates are preserved across upgrades. To restore the bundled page, remove the file and restart the proxy.

### HTTPS

Run `gportless trust` to install the local development CA. Use `gportless trust status` to inspect it and `gportless trust remove` to remove trust. Linux updates the system CA store and any supported Chromium NSS databases already present. The system step requires root or sudo, and the NSS step requires `certutil`. With the HTTPS configuration above, a service registered as `api` is available at `https://api.localhost:14443`.

Run both `gportless trust` and `gportless proxy start` as the account that runs your browser.

| Platform | Trust and listener permissions |
| --- | --- |
| Linux | Only the system CA update uses sudo. Existing Chromium NSS databases are updated as your user. If port 443 is restricted, use `proxy start --https-port 14443` or grant the binary `CAP_NET_BIND_SERVICE`. Reinstalling the binary can clear that capability. |
| macOS | Install trust in your login keychain and approve the native prompt if shown. If binding 443 fails, select an available high port. |
| Windows | Use an ordinary terminal. Trust is installed in the current user's Trusted Root Certification Authorities store. If 443 is occupied or reserved, select another port. |

Use `gportless doctor localhost` to check the running proxy. In local CA mode it reports trust status and verifies the HTTPS listener against both your development CA and system trust roots.

### Redirect HTTP to HTTPS

Use `gportless proxy start --redirect-http-port 80` with the HTTPS listener, or set `redirect_http_port = 80` in the global `[proxy]` table. The extra loopback listener issues a 308 redirect for localhost and registered hosts, preserving the path, query and destination HTTPS port. It is disabled by default. Restart the proxy to change either listener.

### Start at login

Run `gportless service install` as your usual user to start a resident proxy at the next login. Configure the listener in your global configuration file first. Explicit `--config` and `--state-dir` paths are recorded as absolute paths. Linux uses a systemd user unit, macOS uses a LaunchAgent and Windows uses the current user's Run key. Use `gportless service status` to inspect the entry or `gportless service uninstall` to remove it. Use `proxy start` or `proxy stop` for the current session. Reinstall the entry if you move the binary.

On Linux and macOS, installation also records absolute XDG configuration, data and state directory overrides so the login process finds the same settings, certificates and persistent routes.

## Applications

### Project apps

Save a `gportless.toml` in your repository to share app launch commands. The following profile runs the `dev:raw` npm script in `apps/web`. The app should listen on the supplied `HOST` and `PORT`.

```toml
[apps.web]
name = "platformx"
cwd = "apps/web"
command = ["npm", "run", "dev:raw"]
```

```sh
gportless run web --open
```

The profile key selects the app. Its optional `name` selects the route and defaults to the profile key. The CLI searches from the current directory up to the nearest Git root (or the filesystem root outside Git). It uses the first project file it finds. Paths in `cwd` are relative to that file and default to its directory. The command array contains an executable followed by literal arguments.

Use `gportless run NAME -- COMMAND [ARGS...]` to run an inline command from the current directory. Both forms accept the same run flags. With `--open`, gportless activates the route, then probes the app's loopback HTTP listener at `/` using the public Host header. A response below 500, including a login redirect or a 401, opens the public URL once. The probe gives up after one minute and the app keeps running. Set `BROWSER` to a browser executable or use `BROWSER=none` or `OPEN=0` to suppress opening.

For apps with their own environment variable names, add mappings to the profile.

```toml
[apps.web]
name = "hamx"
cwd = "ui/web"
command = ["npm", "run", "dev:raw"]
url_env = ["VITE_HAMX_API_URL"]
port_env = ["WEB_PORT"]

[apps.web.env]
HAMX_CONTROL_PORT = "18083"
```

`port_env` sets each variable to the actual backend port. `url_env` supplies the public URL and `env` supplies literal defaults for variables the caller has left unset. The standard `HOST`, `PORT`, `GPORTLESS_URL`, `PORTLESS_URL` and `GPORTLESS_LAN_URL` names are reserved. Use the global `--config FILE` option for proxy settings.

### Backend port selection

By default `run` asks the OS for a free port. Use `--stable-port` to prefer a repeatable port based on the hostname, or `--port-range 4200-4299` to constrain selection. Combine both flags for stable selection within that range. Occupied and reserved ports are skipped. `--app-port N` requests one exact port. Global defaults can be set in TOML.

```toml
[ports]
strategy = "stable"
min = 4200
max = 4299
```

### Managed process cleanup

`gportless run` sets `HOST` and `PORT` for the application's listener and `GPORTLESS_URL` for its public URL. It also sets `PORTLESS_URL` to the same URL for compatibility with Portless applications. Both URL variables override values inherited from the parent process. Shared apps also receive `GPORTLESS_LAN_URL` with their LAN URL.

`gportless run` launches a supervisor for each application. If the launcher exits unexpectedly, its private pipe closes and the supervisor terminates the application's process group on Linux and macOS, or its Job Object on Windows. On Unix, descendants that deliberately leave the managed process group are outside its scope. After a launcher crash, the route expires at its lease deadline.

`register` and `alias` publish existing listeners. Their process lifecycle stays with the application that started them.

## Routes and API

### HTTP registration

Start the proxy and read the `controlFile` path from `gportless proxy status --json`. That file contains the local management endpoint and its bearer token. Send requests to this endpoint with `Authorization: Bearer <token>`.

To change LAN mode on the running instance, set `endpoint` and `token` from its control file, then run

```sh
curl -X PUT "$endpoint/v1/proxy/lan" \
  -H "Authorization: Bearer $token" -H "Content-Type: application/json" \
  -d '{"enabled":true}'
```

Send `{"enabled":false}` to close the LAN listener and withdraw its mDNS names. Either request returns `204 No Content`, including repeated requests for the same state. Routes keep their IDs and sharing preferences. Re-enabling restores the LAN names of active shared routes. The API setting lasts for the current daemon process and preserves its resident or on-demand lifecycle. If activation fails, the API returns `503 lan_unavailable` with the cause, and local traffic continues. Use `GET /v1/info` to read the current state.

To publish a service already listening on port 8080, send `POST /v1/routes` with `Content-Type: application/json` and a `Registration-Key` generated from 32 random bytes encoded as hex.

```json
{"hostname":"api.localhost","port":8080,"lifetime":"lease","ttlSeconds":60}
```

To share the route on a LAN-enabled proxy, include `"lan": true` in the same request. For example, registering `{"hostname":"api.localhost","port":8080,"lan":true}` returns a local `publicUrl` and a second `lanUrl`. A local-only proxy returns `409 lan_disabled`. An mDNS name conflict returns `409 lan_name_in_use`.

Reuse the same registration key when retrying a creation request. The default lease is 60 seconds, with a supported range of 15 to 600 seconds. Use the returned `publicUrl` to reach the service. Save the route `id` and registration key. Send the same key when renewing or releasing the route.

| Operation | Request |
| --- | --- |
| Look up a service and its port | `GET /v1/hosts/{hostname}` |
| Renew before the lease expires | `POST /v1/routes/{id}/renew` |
| Release on shutdown | `DELETE /v1/routes/{id}` |

For a fixed mapping that survives a proxy restart, use `"lifetime":"persistent"` and omit `ttlSeconds`. The CLI equivalent is `gportless alias api 8080`.

### Multiple names and wildcard subdomains

`gportless register web 8080 --alias admin --wildcard --persistent` registers `web.localhost`, `admin.localhost`, and one subdomain label under either name (for example, `tenant.web.localhost`). Repeat `--alias NAME` to add more names. The API equivalents are `"aliases":["admin.localhost"]` and `"wildcard":true`. All names share one registration, lease and backend. Exact routes take precedence. Removing a declared name removes its entire registration. Implicit wildcard matches cannot be used for removal.

With LAN sharing, exact localhost names receive corresponding LAN names. Wildcards on LAN require wildcard router DNS; mDNS publishes individual names. Custom HTTPS certificates must cover the names used.


For a wildcard hostname, `gportless routes HOST` shows the effective registration. API clients can request the same match with `GET /v1/hosts/{hostname}?match=1`. Omit the query for exact registered names, including explicit aliases.

### HTTPS backends

Use `gportless register api 8443 --upstream-https --upstream-name api.internal.test` to verify the backend certificate against a DNS name while connecting to loopback. These flags also work with `run` and `alias`. Without a name, the certificate must cover the loopback IP. Upstream TLS is independent of the proxy's public HTTP or HTTPS listener. In the registration API use `"upstreamScheme":"https"` and optional `"serverName":"api.internal.test"`. The public Host header is preserved.

System roots are used by default. To trust a private backend CA, configure `ca_file = "backend-ca.pem"` in the global `[upstream]` table and restart the proxy. Relative paths resolve beside the configuration file.

### Export service URLs

With the proxy running, resolve several service names in one call, including names you plan to register later.

```sh
gportless env WEB_URL=web API_URL=api
# export WEB_URL='https://web.localhost'
# export API_URL='https://api.localhost'
```

To apply these variables in a POSIX shell, use `eval "$(gportless env WEB_URL=web API_URL=api)"`. Use `gportless env WEB_URL=web API_URL=api --json` for scripts or PowerShell. If any mapping is invalid, the command exits with an error before printing any values.

### Route management and diagnostics

Use `gportless url NAME --running` to require an active registration. It exits with an error for a missing or pending route. `gportless unregister --name NAME` reads the registration ID and revision before removing it. A concurrent replacement requires a fresh invocation. Run `gportless doctor --json` to check control discovery, the public listener, system TLS verification for HTTPS, and active and pending route counts. An unsuccessful check returns a nonzero exit status.

### Synchronize the hosts file

Run `gportless hosts sync --dry-run` to check for changes, then `gportless hosts sync` to write the exact names of active local routes. Repeat after registration changes. `gportless hosts clear` removes the managed section and also works while the proxy is stopped. Use `--file PATH` to target an existing alternate hosts file. A conflicting user-managed address or an incomplete marker aborts the update. Wildcard DNS and LAN names are managed separately.

System hosts files typically require administrator access. On Unix, run `gportless proxy status` as the proxy owner, then use `sudo /absolute/path/to/gportless --state-dir /directory/containing/control.json hosts sync`. On Windows use an elevated terminal for the same account. The proxy itself runs as the usual user.

## LAN sharing

`gportless proxy start --lan` adds a listener on one private IPv4 address. Each service opts in with `run --lan`, `register --lan`, `alias --lan`, or the API field `"lan": true`. The service index and management API stay on loopback. The LAN listener accepts requests from the selected interface's subnet. Devices on that subnet can reach each shared service with the application's own access controls.

This command starts the app and publishes its LAN name.

```sh
gportless run web --lan --http-port 1355 --app-port 8080 -- python -m http.server 8080 --bind 127.0.0.1
```

Open `http://web.local:1355` on the other device. The app can keep listening on loopback. If the app validates the HTTP Host header, add `web.local` to its allowed hosts. For an existing listener, use `gportless register web 8080 --lan`. Add `--persistent` to restore the mapping across restarts. Run `gportless proxy start --lan` to enable LAN on a running local-only proxy. It reuses the current scheme and port and keeps existing local connections and leases active.

To keep LAN mode enabled across starts, add a `[lan]` section to `~/.config/gportless/config.toml`.

```toml
[lan]
enabled = true           # Start a LAN listener by default
address = "192.168.1.20" # An address assigned to this computer
domain = "local"         # Use mDNS for .local
```

- **Address.** Omit `address` to select the only eligible private IPv4 address. If several qualify, startup lists the choices. Pick the Wi-Fi or Ethernet address reachable by the client. After an address change, disable and re-enable LAN to repeat address selection. Restart the proxy to load edits to the configuration file.
- **Names.** A route such as `web.localhost` gets the alias `web.local`. Nested names keep their labels (for example, `site.demo.localhost` becomes `site.demo.local`). A single-label service name works with clients that restrict mDNS lookups to two labels. gportless publishes it over IPv4 mDNS when the route becomes active and withdraws it on removal or lease expiry. If a name is taken, choose a different service name. To share a backend that already has a private registration, add a second name with `gportless alias web-demo 8080 --lan`. Allow UDP 5353 for mDNS and the proxy's TCP port on the chosen network. Guest Wi-Fi with client isolation can prevent access.
- **Router DNS.** Set `domain = "lan"` to use `web.lan`. Add an A record for `web.lan` (or a wildcard for the zone you manage) pointing at the selected address in your LAN DNS. gportless uses your DNS for domains other than `local`.
- **HTTPS.** With the default port, open `https://web.local`. Transfer the proxy's public `ca.pem` through a trusted channel and trust it on each client that needs HTTPS. Keep `ca-key.pem` on the proxy host. With custom TLS, the configured certificate must cover the LAN hostname. The HTTP example above needs no CA installation.

Use `gportless proxy status` to see the selected address and domain. `gportless routes web` includes `lanUrl` when the LAN alias is available. A persistent shared route also works locally when the proxy starts with LAN disabled.

### Trust a phone or tablet

Start the HTTPS proxy once, then run `gportless trust device` on your computer. Open the printed URL on the phone over a trusted LAN. Compare the certificate's SHA-256 fingerprint with the terminal before enabling trust. The download contains the public root certificate and expires after five minutes or one download. Set `[lan].address` when several interfaces qualify. Install the downloaded CA in the device's certificate settings. On iOS, install the downloaded profile, then enable full trust under Settings → General → About → Certificate Trust Settings. [Apple's instructions](https://support.apple.com/en-us/102390)
