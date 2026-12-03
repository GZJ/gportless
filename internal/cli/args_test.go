package cli

import (
	"slices"
	"strings"
	"testing"
)

func TestInvalidInvocation(t *testing.T) {
	for _, args := range []string{
		"trust -- status",
		"trust --force",
		"proxy stop -- --force",
		"proxy stop --http-port 80",
		"proxy start --http-port 80 --https-port 443",
		"proxy start --config --foreground",
		"routes a b",
		"register api 8080 --persistent --ttl 60s",
		"run api --",
		"run api --persistent -- server",
		"env",
		"env FOO=web --open",
		"register web 8080 --open",
	} {
		t.Run(args, func(t *testing.T) {
			if _, _, _, err := parse(strings.Fields(args)); err == nil {
				t.Fatal("invalid command accepted")
			}
		})
	}
}

func TestRunPreservesChildArguments(t *testing.T) {
	child := []string{"app", "--config", "app file", "--", "--help"}
	args := append([]string{"--state-dir", "path with spaces", "run", "web", "--http-port", "1355", "--"}, child...)
	words, options, got, err := parse(args)
	if err != nil || !slices.Equal(words, []string{"run", "web"}) || options["--http-port"] != "1355" || !slices.Equal(got, child) {
		t.Fatal(words, options, got, err)
	}
}

func TestSudoUserGuard(t *testing.T) {
	for _, words := range [][]string{{"trust"}, {"trust", "device"}, {"proxy", "start"}, {"run"}, {"register"}, {"alias"}, {"_daemon"}} {
		if checkUserInvocation(words, 0, "developer") == nil {
			t.Errorf("allowed sudo invocation: %v", words)
		}
		if err := checkUserInvocation(words, 1000, "developer"); err != nil {
			t.Fatal(err)
		}
	}
	for _, words := range [][]string{{"trust", "remove"}, {"proxy", "stop"}} {
		if err := checkUserInvocation(words, 0, "developer"); err != nil {
			t.Fatal(err)
		}
	}
}
