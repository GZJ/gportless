package tlslocal

import (
	"bytes"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCertificateAndRestart(t *testing.T) {
	dir := t.TempDir()
	a, e := Load(dir)
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	roots.AddCert(a.cert)
	a, e = Load(dir)
	if e != nil {
		t.Fatal(e)
	}
	const name = "admin.demo.localhost"
	p, e := a.Leaf(name)
	if e != nil {
		t.Fatal(e)
	}
	leaf, e := x509.ParseCertificate(p.Certificate[0])
	if e != nil {
		t.Fatal(e)
	}
	if _, e = leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name}); e != nil {
		t.Fatal(e)
	}
}

func TestRecoverMissingPublicPEM(t *testing.T) {
	dir := t.TempDir()
	original, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "ca.pem")); err != nil {
		t.Fatal(err)
	}
	recovered, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !original.cert.Equal(recovered.cert) {
		t.Fatal("recovery changed the CA identity")
	}
}

func TestLeafValidityBoundedByCA(t *testing.T) {
	a, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.cert.NotAfter = time.Now().Add(time.Hour).Truncate(time.Second)
	pair, err := a.Leaf("web.localhost")
	if err != nil {
		t.Fatal(err)
	}
	if !pair.Leaf.NotAfter.Equal(a.cert.NotAfter) || !bytes.Equal(pair.Leaf.Raw, pair.Certificate[0]) {
		t.Fatal("leaf metadata does not match issued certificate")
	}
	a.cert.NotAfter = time.Now().Add(-time.Hour)
	if _, err := a.Leaf("web.localhost"); err == nil {
		t.Fatal("expired CA returned a cached leaf")
	}
}
