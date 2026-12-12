package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// selfSigned writes a certificate and key for 127.0.0.1, and returns a pool that trusts it.
func selfSigned(t *testing.T) (certFile, keyFile string, pool *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "smologdb-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	dir := t.TempDir()
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	pool = x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	return certFile, keyFile, pool
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func setTLS(t *testing.T, cert, key string) {
	tlsCert, tlsKey = cert, key
	t.Cleanup(func() { tlsCert, tlsKey = "", "" })
}

func TestListenAndServeTLS(t *testing.T) {
	cert, key, pool := selfSigned(t)
	setTLS(t, cert, key)

	addr := freeAddr(t)
	srv := &http.Server{Addr: addr, Handler: withAdmin(http.NotFoundHandler())}
	done := make(chan error, 1)
	go func() { done <- listenAndServe(srv) }()
	defer func() {
		srv.Close()
		<-done
	}()

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}, Timeout: time.Second}
	var resp *http.Response
	var err error
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if resp, err = client.Get("https://" + addr + "/health"); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("no HTTPS answer: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("https /health answered %d", resp.StatusCode)
	}

	plain, err := client.Get("http://" + addr + "/health")
	if err != nil {
		t.Fatal(err)
	}
	plain.Body.Close()
	if plain.StatusCode != http.StatusBadRequest {
		t.Errorf("plain HTTP on a TLS port answered %d, want 400", plain.StatusCode)
	}
}

// Only one of -tls-cert and -tls-key must fail, never fall back to plain HTTP.
func TestListenAndServeHalfConfigured(t *testing.T) {
	cert, key, _ := selfSigned(t)
	for name, files := range map[string][2]string{"only the certificate": {cert, ""}, "only the key": {"", key}} {
		t.Run(name, func(t *testing.T) {
			setTLS(t, files[0], files[1])
			srv := &http.Server{Addr: freeAddr(t), Handler: http.NotFoundHandler()}
			done := make(chan error, 1)
			go func() { done <- listenAndServe(srv) }()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("want an error")
				}
			case <-time.After(2 * time.Second):
				srv.Close()
				<-done
				t.Fatal("the server started, so it is serving plain HTTP")
			}
		})
	}
}
