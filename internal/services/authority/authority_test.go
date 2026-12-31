// Tests for the instance authority: what it vouches for, and what it refuses.
//
// These tests need no VM. They check that an issued certificate verifies for its host, that
// other hosts are refused, and that the name constraints hold even when the authority's key
// signs a certificate for another name, as an attacker holding the key could.
package authority

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"
)

// roots returns a pool that trusts only the authority.
func roots(t *testing.T, a *Authority) *x509.CertPool {
	t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(a.CertificatePEM()) {
		t.Fatal("the authority's PEM does not parse")
	}
	return pool
}

func TestIssuedCertificateVerifiesForItsHost(t *testing.T) {
	a, err := New([]string{"gitlab.com", "api.anthropic.com"})
	if err != nil {
		t.Fatal(err)
	}
	cert, err := a.Certificate(&tls.ClientHelloInfo{ServerName: "GitLab.com"})
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: "gitlab.com", Roots: roots(t, a)}); err != nil {
		t.Fatalf("verify: %v", err)
	}
	again, _ := a.Certificate(&tls.ClientHelloInfo{ServerName: "gitlab.com"})
	if again != cert {
		t.Error("the certificate of a host is not reused")
	}
}

func TestRefusesOtherHosts(t *testing.T) {
	a, err := New([]string{"gitlab.com"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Certificate(&tls.ClientHelloInfo{ServerName: "pypi.org"}); err == nil {
		t.Fatal("want an error for a host that is not a service")
	}
}

// TestNameConstraintsHoldEvenIfTheKeyLeaks signs a certificate for another
// name with the authority's own key, as an attacker holding the key could,
// and checks that verification still refuses it.
func TestNameConstraintsHoldEvenIfTheKeyLeaks(t *testing.T) {
	a, err := New([]string{"gitlab.com"})
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "pypi.org"},
		DNSNames:     []string{"pypi.org"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, a.cert, key.Public(), a.key)
	if err != nil {
		t.Fatal(err)
	}
	forged, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := forged.Verify(x509.VerifyOptions{DNSName: "pypi.org", Roots: roots(t, a)}); err == nil {
		t.Fatal("a certificate for a name outside the constraints verified")
	}
}
