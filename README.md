# gportless

gportless is a local development proxy written in Go and modeled on [portless](https://github.com/vercel-labs/portless). Start an app with the CLI, or give an existing service a hostname by registering its port through the HTTP API.

## Install

With Go 1.25 or later, run

```sh
go install github.com/GZJ/gportless/cmd/gportless@latest
```

To install from a local checkout, run `go install ./cmd/gportless` from the repository root. Add the Go binary directory to your PATH.

Run `gportless version` (or `gportless --version`) to inspect the installed binary. It reports its version, Go toolchain, target platform and available Git metadata. Release archives also include a UTC build timestamp.

## Run an app in one command

```sh
gportless run web --http-port 1355 --app-port 8080 -- python -m http.server 8080 --bind 127.0.0.1
```

Open `http://web.localhost:1355`. Ctrl+C stops the app and releases its route. Use `python3` if that is your Python 3 command.

For a recurring command, define an app in `gportless.toml` and use `gportless run web --open` to open its URL when ready. [Project configuration](docs/usage.md#project-apps)

## Start the proxy and register a service

With your service already listening on port 8080, run:

```sh
gportless proxy start --http-port 1355
gportless register api 8080 --persistent
```

Open `http://api.localhost:1355`. Browse registered services at `http://localhost:1355/`. The mapping survives a proxy restart. Remove it with `gportless unregister <route-id>`, or clear every registration on the running proxy with `gportless unregister --all`.

### Use the default HTTPS port

`gportless proxy start` defaults to HTTPS on port 443. On Linux systems that restrict low ports, grant the binary installed by `go install` permission to bind them:

```sh
sudo setcap 'cap_net_bind_service=+ep' "$(command -v gportless)"
```

Reapply the capability after `go install` replaces the binary. The HTTP example on port 1355 works without this step.

Run `gportless trust` once as your usual user to trust the local CA. Then start the proxy as the same user with `gportless proxy start`. If the HTTP example is already running, stop it with `gportless proxy stop` before switching ports.

The default configuration file is `~/.config/gportless/config.toml` on Windows, macOS, and Linux. [Configuration, HTTPS and HTTP API](docs/usage.md)

## Share a service on your LAN

With the backend running on port 8080, share it with these two commands.

```sh
gportless proxy start --lan --http-port 1355
gportless register api 8080 --lan
```

Open `http://api.local:1355` on a device on the same subnet with mDNS support. The service also keeps its `api.localhost` URL on your computer. For a proxy that is already running, use `gportless proxy start --lan` to enable sharing on its current port. [LAN configuration and HTTPS](docs/usage.md#lan-sharing)

## Release

With GoReleaser v2.20.0 installed, preview the release archives in `dist/` locally.

```sh
goreleaser check
goreleaser release --snapshot --clean
```

To publish, tag the release commit and push the tag (replace `v0.1.0` with the intended version).

```sh
git tag v0.1.0
git push origin v0.1.0
```

After all six native CI jobs pass, GitHub Actions publishes the archives and SHA-256 checksums to GitHub Releases. A tag such as `v0.1.0-rc.1` creates a prerelease.

## License

[MIT](LICENSE)
