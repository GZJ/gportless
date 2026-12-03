// Package browser opens a managed app after its HTTP listener is ready.
package browser

import (
	"context"
	"github.com/GZJ/gportless/internal/protocol"
	"github.com/GZJ/gportless/internal/upstream"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"time"
)

func OpenWhenReady(ctx context.Context, target protocol.Target, publicURL, caFile string) error {
	opener := os.Getenv("BROWSER")
	if opener == "none" || os.Getenv("OPEN") == "0" {
		return nil
	}
	u, err := url.Parse(publicURL)
	if err != nil {
		return err
	}
	ready, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	tr, err := upstream.New(caFile)
	if err != nil {
		return err
	}
	defer tr.CloseIdleConnections()
	if err := waitHTTP(ready, target, u.Host, tr); err != nil {
		return err
	}
	args := []string{publicURL}
	if opener == "" {
		switch runtime.GOOS {
		case "darwin":
			opener = "open"
		case "windows":
			opener = "rundll32.exe"
			args = append([]string{"url.dll,FileProtocolHandler"}, args...)
		default:
			opener = "xdg-open"
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A custom browser can stay running after the application exits.
	return exec.Command(opener, args...).Run()
}

func waitHTTP(ctx context.Context, target protocol.Target, host string, tr http.RoundTripper) error {
	client := &http.Client{
		Transport:     tr,
		Timeout:       time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/", nil)
	if err != nil {
		return err
	}
	req = upstream.Direct(req, target)
	req.Host = host
	for {
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode < 500 {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}
