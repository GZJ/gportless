package tlslocal

import (
	"os/exec"
	"testing"
)

func TestTrustFindsDebianUpdaterWithoutSbinOnPath(t *testing.T) {
	const updater = "/usr/sbin/update-ca-certificates"
	if _, err := exec.LookPath(updater); err != nil {
		t.Skip("Debian CA updater unavailable")
	}
	t.Setenv("PATH", t.TempDir())
	path, anchors := linuxTrustStore()
	if path != updater || anchors != "/usr/local/share/ca-certificates" {
		t.Fatalf("unexpected trust store: %q %q", path, anchors)
	}
}
