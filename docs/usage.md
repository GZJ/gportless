# Configuration and API

## Configuration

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

## HTTPS

Run `gportless trust` to install the local development CA. Use `gportless trust status` to inspect it and `gportless trust remove` to remove trust. Linux updates the system CA store and any supported Chromium NSS databases already present. The system step requires root or sudo, and the NSS step requires `certutil`. With the HTTPS configuration above, a service registered as `api` is available at `https://api.localhost:14443`.

Run both `gportless trust` and `gportless proxy start` as the account that runs your browser.

| Platform | Trust and listener permissions |
| --- | --- |
| Linux | Only the system CA update uses sudo. Existing Chromium NSS databases are updated as your user. If port 443 is restricted, use `proxy start --https-port 14443` or grant the binary `CAP_NET_BIND_SERVICE`. Reinstalling the binary can clear that capability. |
| macOS | Install trust in your login keychain and approve the native prompt if shown. If binding 443 fails, select an available high port. |
| Windows | Use an ordinary terminal. Trust is installed in the current user's Trusted Root Certification Authorities store. If 443 is occupied or reserved, select another port. |

Use `gportless doctor localhost` to check the running proxy. In local CA mode it reports trust status and verifies the HTTPS listener against both your development CA and system trust roots.

## HTTP registration

Start the proxy and read the `controlFile` path from `gportless proxy status --json`. That file contains the local management endpoint and its bearer token. Send requests to this endpoint with `Authorization: Bearer <token>`.

To publish a service already listening on port 8080, send `POST /v1/routes` with `Content-Type: application/json` and a `Registration-Key` generated from 32 random bytes encoded as hex.

```json
{"hostname":"api.localhost","port":8080,"lifetime":"lease","ttlSeconds":60}
```

Reuse the same registration key when retrying a creation request. The default lease is 60 seconds, with a supported range of 15 to 600 seconds. Use the returned `publicUrl` to reach the service. Save the route `id` and registration key. Send the same key when renewing or releasing the route.

| Operation | Request |
| --- | --- |
| Look up a service and its port | `GET /v1/hosts/{hostname}` |
| Renew before the lease expires | `POST /v1/routes/{id}/renew` |
| Release on shutdown | `DELETE /v1/routes/{id}` |

For a fixed mapping that survives a proxy restart, use `"lifetime":"persistent"` and omit `ttlSeconds`. The CLI equivalent is `gportless alias api 8080`.

## Managed process cleanup

`gportless run` sets `HOST` and `PORT` for the application's listener and `GPORTLESS_URL` for its public URL. It also sets `PORTLESS_URL` to the same URL for compatibility with Portless applications. Both URL variables override values inherited from the parent process.

`gportless run` launches a supervisor for each application. If the launcher exits unexpectedly, its private pipe closes and the supervisor terminates the application's process group on Linux and macOS, or its Job Object on Windows. On Unix, descendants that deliberately leave the managed process group are outside its scope. After a launcher crash, the route expires at its lease deadline.

`register` and `alias` publish existing listeners. Their process lifecycle stays with the application that started them.
