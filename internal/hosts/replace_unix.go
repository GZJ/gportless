//go:build !windows

package hosts

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

// Copy ownership, permissions and extended metadata before replacing the file.
func prepare(src, dest string) error {
	option := "-p"
	if runtime.GOOS == "linux" {
		option = "--preserve=all"
	}
	out, err := exec.Command("/bin/cp", option, src, dest).CombinedOutput()
	if err != nil {
		return fmt.Errorf("preserve hosts file metadata: %w: %s", err, out)
	}
	return nil
}
func replace(temp, path string) error { return os.Rename(temp, path) }
