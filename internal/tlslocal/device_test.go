package tlslocal

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestDeviceDownload(t *testing.T) {
	done := make(chan struct{})
	h := deviceDownload("/token/root.cer", []byte("DER"), netip.MustParsePrefix("192.168.1.0/24"), done)
	for _, tc := range []struct {
		path, remote string
		code         int
	}{{"/ca-key.pem", "192.168.1.1:2", 404}, {"/token/root.cer", "192.168.2.1:2", 404}, {"/token/root.cer", "192.168.1.1:2", 200}, {"/token/root.cer", "192.168.1.1:2", 410}} {
		r := httptest.NewRequest("GET", tc.path, nil)
		r.RemoteAddr = tc.remote
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code || tc.code == 200 && w.Body.String() != "DER" {
			t.Fatal(tc, w.Code)
		}
	}
}
