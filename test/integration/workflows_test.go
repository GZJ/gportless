// Package integration exercises the installed CLI's process and HTTP boundaries.
package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// The test executable doubles as an app that binds the port assigned by run.
func TestManagedApp(t *testing.T) {
	stopFile := os.Getenv("GPORTLESS_TEST_STOP_FILE")
	if stopFile == "" {
		return
	}
	if got, want := os.Getenv("PORTLESS_URL"), os.Getenv("GPORTLESS_URL"); got != want {
		t.Fatalf("PORTLESS_URL = %q, want GPORTLESS_URL %q", got, want)
	}
	if value := os.Getenv("GPORTLESS_LAN_URL"); value != "" {
		t.Fatalf("private application inherited LAN URL %q", value)
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort(os.Getenv("HOST"), os.Getenv("PORT")))
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, os.Getenv("GPORTLESS_URL"))
	})}
	go func() {
		for {
			if _, err := os.Stat(stopFile); err == nil {
				server.Close()
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	if err := server.Serve(listener); err != http.ErrServerClosed {
		t.Fatal(err)
	}
}

// The managed process spawns a descendant which owns the actual listener.
func TestManagedParent(t *testing.T) {
	if os.Getenv("GPORTLESS_TEST_STOP_FILE") == "" {
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := exec.Command(self, "-test.run=^TestManagedApp$").Run(); err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		if check() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("timed out waiting for workflow transition")
}

func TestCLIWorkflows(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if errors.Is(err, syscall.EPERM) && os.Getenv("CI") == "" {
		t.Skip("loopback unavailable")
	}
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	listener.Close()
	dir := t.TempDir()
	bin := filepath.Join(dir, "gportless")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, "../../cmd/gportless")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %s: %v", output, err)
	}

	for _, mode := range []string{"run", "crash", "resident"} {
		t.Run(mode, func(t *testing.T) {
			state := t.TempDir()
			cfg := filepath.Join(state, "config.toml")
			if err := os.WriteFile(cfg, nil, 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cmd := func(ctx context.Context, args ...string) *exec.Cmd {
				return exec.CommandContext(ctx, bin, append([]string{"--state-dir", state, "--config", cfg}, args...)...)
			}
			call := func(args ...string) []byte {
				t.Helper()
				out, err := cmd(ctx, args...).CombinedOutput()
				if err != nil {
					t.Fatalf("%v: %v: %s", args, err, out)
				}
				return out
			}
			controlFile := filepath.Join(state, "control.json")
			stopped := func() bool { _, err := os.Stat(controlFile); return errors.Is(err, os.ErrNotExist) }
			t.Cleanup(func() {
				if stopped() {
					return
				}
				end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				cmd(end, "proxy", "stop", "--force").Run()
				eventually(t, stopped)
			})
			host := mode + ".localhost:" + port
			httpClient := &http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
			served := func(want string) bool {
				req, err := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:"+port+"/", nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Host = host
				res, err := httpClient.Do(req)
				if err != nil {
					return false
				}
				defer res.Body.Close()
				body, err := io.ReadAll(res.Body)
				return err == nil && res.StatusCode == 200 && string(body) == want
			}
			if mode == "crash" {
				self, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				stopFile := filepath.Join(state, "stop")
				child := cmd(ctx, "run", mode, "--http-port", port, "--", self, "-test.run=^TestManagedParent$")
				child.Env = append(os.Environ(), "GPORTLESS_TEST_STOP_FILE="+stopFile)
				if err := child.Start(); err != nil {
					t.Fatal(err)
				}
				defer func() {
					os.WriteFile(stopFile, nil, 0600)
					if child.ProcessState == nil {
						child.Process.Kill()
						child.Wait()
					}
				}()
				eventually(t, func() bool { return served("http://" + host) })
				var route struct{ Upstream struct{ Port int } }
				if err := json.Unmarshal(call("routes", mode, "--json"), &route); err != nil || route.Upstream.Port == 0 {
					t.Fatal("invalid route", err)
				}
				if err := child.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				if err := child.Wait(); err == nil {
					t.Fatal("launcher exited successfully after kill")
				}
				eventually(t, func() bool {
					l, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(route.Upstream.Port)))
					if err != nil {
						return false
					}
					l.Close()
					return true
				})
				return
			}
			if mode == "run" {
				t.Setenv("PORTLESS_URL", "https://old.localhost")
				t.Setenv("GPORTLESS_LAN_URL", "https://old.local")
				t.Setenv("GPORTLESS_URL", "https://previous.localhost")
				self, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				stopFile := filepath.Join(state, "stop")
				child := cmd(ctx, "run", mode, "--http-port", port, "--", self, "-test.run=^TestManagedApp$")
				child.Env = append(os.Environ(), "GPORTLESS_TEST_STOP_FILE="+stopFile)
				var log bytes.Buffer
				child.Stdout, child.Stderr = &log, &log
				if err := child.Start(); err != nil {
					t.Fatal(err)
				}
				done := make(chan struct{})
				var waitErr error
				go func() { waitErr = child.Wait(); close(done) }()
				defer func() {
					if err := os.WriteFile(stopFile, nil, 0600); err != nil {
						t.Error(err)
					}
					select {
					case <-done:
						if waitErr != nil {
							t.Errorf("run: %v: %s", waitErr, log.String())
						}
					case <-ctx.Done():
						t.Error(ctx.Err())
					}
					if !t.Failed() {
						eventually(t, stopped)
					}
				}()
				eventually(t, func() bool { return served("http://" + host) })
				return
			}

			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.Host) }))
			defer backend.Close()
			appPort := strconv.Itoa(backend.Listener.Addr().(*net.TCPAddr).Port)
			start := func() { call("proxy", "start", "--http-port", port) }
			start()
			if out, err := cmd(ctx, "register", mode, appPort, "--lan").CombinedOutput(); err == nil || !bytes.Contains(out, []byte("running proxy is local-only")) {
				t.Fatalf("request to share on a private proxy: %v, %s", err, out)
			}
			out := call("register", mode, appPort, "--persistent", "--json")
			var row struct{ ID string }
			if err := json.Unmarshal(out, &row); err != nil || row.ID == "" {
				t.Fatalf("registration: %s", out)
			}
			eventually(t, func() bool { return served(host) })
			call("proxy", "stop")
			eventually(t, stopped)
			start()
			eventually(t, func() bool { return served(host) })
			call("unregister", row.ID)
			if got := call("routes", "--json"); string(bytes.TrimSpace(got)) != "[]" {
				t.Fatalf("remaining routes: %s", got)
			}
		})
	}
}
