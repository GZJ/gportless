package hosts

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSyncPreservesOtherEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts")
	original := []byte("\xef\xbb\xbf# Local entries\r\n127.0.0.1 localhost")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		names   []string
		changed bool
	}{{[]string{"b.test", "A.test"}, true}, {[]string{"a.test", "b.test"}, false}, {nil, true}} {
		changed, err := Sync(path, tc.names, false)
		if err != nil || changed != tc.changed {
			t.Fatal(i, changed, err)
		}
		b, _ := os.ReadFile(path)
		if i == 0 && !bytes.Contains(b, []byte("127.0.0.1 a.test\r\n127.0.0.1 b.test\r\n")) || i == 2 && !bytes.Equal(b, original) {
			t.Fatal(string(b))
		}
	}
	for _, s := range []string{begin + "\n", end + "\n", "10.0.1.1 a.test\n"} {
		if _, err := render([]byte(s), []string{"a.test"}); err == nil {
			t.Fatal(s)
		}
	}
}
