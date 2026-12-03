package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

const usage = `Usage: gportless [--config FILE] [--state-dir DIR] COMMAND

Applications
  run APP [--open]                           Run an app from gportless.toml
  run NAME [--open] -- COMMAND [ARGS...]     Run an inline command
  register NAME PORT [--lan] [--ttl 60s | --persistent] [--json]
  alias NAME PORT [--lan] [--json]

Routes
  routes [NAME] [--json]
  url NAME [--running]
  env KEY=NAME [KEY=NAME ...] [--json]
  unregister ID | unregister --name NAME | unregister --all

Proxy
  proxy start [--redirect-http-port N] [--lan] [--foreground] [--http-port N | --https-port N]
  proxy status [--json]
  proxy stop [--force]
  service install | status | uninstall
  hosts sync | clear [--dry-run] [--file PATH]

Certificates and diagnostics
  trust [status [--json] | remove | device]
  doctor [HOST] (or doctor --json)
  version (or --version)

Both run forms accept --stable-port, --port-range MIN-MAX, --lan, --app-port N, --ttl DURATION and --json.
run, register and alias also accept --alias NAME (repeatable), --wildcard,
--upstream-https [--upstream-name HOST] and --http-port or --https-port.`

type options map[string]string

func parse(args []string) ([]string, options, []string, error) {
	var words []string
	o := options{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--":
			return words, o, args[i+1:], validate(words, o, args[i+1:])
		case "--file", "--alias", "--redirect-http-port", "--upstream-name", "--port-range", "--name", "--state-dir", "--config", "--ttl", "--app-port", "--http-port", "--https-port":
			i++
			if i == len(args) || args[i] == "" || strings.HasPrefix(args[i], "--") {
				return nil, nil, nil, fmt.Errorf("%s needs a value", a)
			}
			if a == "--alias" && o[a] != "" {
				o[a] += "," + args[i]
			} else {
				o[a] = args[i]
			}
		case "--dry-run", "--wildcard", "--upstream-https", "--stable-port", "--running", "--lan", "--all", "--foreground", "--open", "--persistent", "--force", "--json":
			o[a] = "1"
		default:
			if strings.HasPrefix(a, "-") {
				return nil, nil, nil, fmt.Errorf("unknown flag %s", a)
			}
			words = append(words, a)
		}
	}
	return words, o, nil, validate(words, o, nil)
}

// Validate the entire invocation before loading configuration or touching the daemon.
func validate(words []string, opts options, child []string) error {
	if len(words) == 0 {
		return errors.New("missing command (see gportless --help)")
	}
	command := words[0]
	args := words[1:]
	if command == "proxy" || command == "service" || command == "hosts" || command == "trust" && len(args) > 0 {
		if len(args) == 0 {
			return fmt.Errorf("%s needs a subcommand (see gportless --help)", command)
		}
		command += " " + args[0]
		args = args[1:]
	}
	if command == "run" && child != nil && len(child) == 0 {
		return errors.New("expected a command after --")
	}
	if command != "run" && child != nil {
		return fmt.Errorf("%s does not accept a child command", command)
	}

	var count int
	var flags string
	switch command {
	case "run":
		count, flags = 1, "--alias --wildcard --upstream-https --upstream-name --stable-port --port-range --open --lan --app-port --http-port --https-port --ttl --json"
	case "register":
		count, flags = 2, "--alias --wildcard --upstream-https --upstream-name --lan --persistent --http-port --https-port --ttl --json"
	case "alias":
		count, flags = 2, "--alias --wildcard --upstream-https --upstream-name --lan --http-port --https-port --json"
	case "routes":
		count, flags = min(1, len(args)), "--json"
	case "unregister":
		flags = "--all --name"
		if opts["--all"] != "" && opts["--name"] != "" {
			return errors.New("choose --all or --name")
		}
		if opts["--all"] == "" && opts["--name"] == "" {
			count = 1
		}
	case "url":
		count, flags = 1, "--running"
	case "doctor":
		count = min(len(args), 1)
		if count == 0 {
			flags = "--json"
		}
	case "env":
		count, flags = max(1, len(args)), "--json"
	case "proxy start":
		flags = "--redirect-http-port --lan --foreground --http-port --https-port"
	case "proxy status", "trust status":
		flags = "--json"
	case "proxy stop":
		flags = "--force"
	case "hosts sync", "hosts clear":
		flags = "--file --dry-run"
	case "service install", "service status", "service uninstall", "trust", "trust remove", "trust device":
	case "_daemon":
		flags = "--redirect-http-port --lan --http-port --https-port"
		if len(args) == 1 && args[0] == "resident" {
			count = 1
		}
	default:
		return fmt.Errorf("unknown command %q (see gportless --help)", command)
	}
	if len(args) != count {
		return fmt.Errorf("invalid arguments for %s (see gportless --help)", command)
	}
	allowed := strings.Fields(flags)
	for flag := range opts {
		if flag != "--config" && flag != "--state-dir" && !slices.Contains(allowed, flag) {
			return fmt.Errorf("%s does not accept %s", command, flag)
		}
	}
	if opts["--upstream-name"] != "" && opts["--upstream-https"] == "" {
		return errors.New("--upstream-name requires --upstream-https")
	}
	if opts["--http-port"] != "" && opts["--https-port"] != "" {
		return errors.New("choose one listener")
	}
	if opts["--ttl"] != "" && opts["--persistent"] != "" {
		return errors.New("--persistent and --ttl cannot be combined")
	}
	return nil
}
