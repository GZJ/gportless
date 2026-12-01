package tlslocal

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/GZJ/gportless/internal/state"
	"github.com/gofrs/flock"
)

type Authority struct {
	cert   *x509.Certificate
	key    *ecdsa.PrivateKey
	mu     sync.Mutex
	leaves map[string]*tls.Certificate
}

func Load(dir string) (*Authority, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(dir, "pki.lock"))
	if err := lock.Lock(); err != nil {
		return nil, err
	}
	defer lock.Unlock()

	certPath := filepath.Join(dir, "ca.pem")
	keyPath := filepath.Join(dir, "ca-key.pem")
	certPEM, err := os.ReadFile(certPath)
	if errors.Is(err, os.ErrNotExist) {
		certPEM, err = initializeCA(certPath, keyPath)
	}
	if err != nil {
		return nil, err
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("load development CA: %w", err)
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, err
	}
	key, ok := pair.PrivateKey.(*ecdsa.PrivateKey)
	if !ok || cert.CheckSignatureFrom(cert) != nil || !cert.IsCA {
		return nil, errors.New("invalid development CA key or certificate")
	}
	return &Authority{cert: cert, key: key, leaves: make(map[string]*tls.Certificate)}, nil
}

// Keep a copy of the public certificate beside the private key so an
// interrupted first launch can finish publishing the matching public PEM.
func initializeCA(certPath, keyPath string) ([]byte, error) {
	keyPEM, err := os.ReadFile(keyPath)
	var certPEM []byte
	switch {
	case errors.Is(err, os.ErrNotExist):
		keyPEM, certPEM, err = generateCA()
		if err != nil {
			return nil, err
		}
		if err = state.Write(keyPath, append(keyPEM, certPEM...)); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		_, rest := pem.Decode(keyPEM)
		block, _ := pem.Decode(rest)
		if block == nil || block.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("missing %s for existing private key", certPath)
		}
		certPEM = pem.EncodeToMemory(block)
		if _, err := tls.X509KeyPair(certPEM, keyPEM); err != nil {
			return nil, err
		}
	}
	return certPEM, state.Write(certPath, certPEM)
}

func generateCA() ([]byte, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	template := &x509.Certificate{
		Subject:               pkix.Name{CommonName: "gportless local CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(5, 0, 0),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	raw, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}

func (a *Authority) Leaf(name string) (*tls.Certificate, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if now.Before(a.cert.NotBefore) || !now.Before(a.cert.NotAfter) {
		return nil, errors.New("development CA is outside its validity period")
	}
	if leaf := a.leaves[name]; leaf != nil && (leaf.Leaf.NotAfter.Sub(now) > 24*time.Hour || leaf.Leaf.NotAfter.Equal(a.cert.NotAfter)) {
		return leaf, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	expiry := now.AddDate(0, 1, 0)
	if expiry.After(a.cert.NotAfter) {
		expiry = a.cert.NotAfter
	}
	template := &x509.Certificate{
		DNSNames:    []string{name},
		NotBefore:   now.Add(-time.Minute),
		NotAfter:    expiry,
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, a.cert, &key.PublicKey, a.key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	pair := &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: cert}
	// Old development routes can disappear without notifying this cache.
	const cacheLimit = 256
	if a.leaves[name] == nil && len(a.leaves) >= cacheLimit {
		for old := range a.leaves {
			delete(a.leaves, old)
			break
		}
	}
	a.leaves[name] = pair
	return pair, nil
}
