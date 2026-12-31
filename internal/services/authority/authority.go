// Package authority is an instance's own certificate authority.
//
// The guest trusts it, and it issues the certificates with which the service proxies end the
// guest's TLS connections to service hosts. A new authority is made at every start of the instance.
//
// Key responsibilities:
//
//   - Limits: X.509 name constraints limit it to the services' hosts, so even a leaked authority
//     could not vouch for any other name, and its private key never leaves the host process's
//     memory.
//   - Certificates: [Authority.Certificate] issues a host's certificate on first use, for
//     tls.Config.GetCertificate; [Authority.CertificatePEM] is what the guest adds to its trust
//     store.
package authority

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"
)

// lifetime is how long the authority and its certificates are valid. A new
// authority is made at every start of the instance, so this only needs to
// outlast one run.
const lifetime = 30 * 24 * time.Hour

// Authority issues certificates for a fixed set of host names.
type Authority struct {
	key   crypto.Signer
	cert  *x509.Certificate
	hosts map[string]bool

	mu     sync.Mutex
	issued map[string]*tls.Certificate
}

// New creates an authority that may only vouch for hosts.
func New(hosts []string) (*Authority, error) {
	if len(hosts) == 0 {
		return nil, fmt.Errorf("an authority needs at least one host")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	for _, h := range hosts {
		allowed[strings.ToLower(h)] = true
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:                serialNumber(),
		Subject:                     pkix.Name{CommonName: "Caspian instance authority"},
		NotBefore:                   now.Add(-time.Hour),
		NotAfter:                    now.Add(lifetime),
		IsCA:                        true,
		BasicConstraintsValid:       true,
		MaxPathLenZero:              true,
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         hosts,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &Authority{key: key, cert: cert, hosts: allowed, issued: map[string]*tls.Certificate{}}, nil
}

// CertificatePEM returns the authority's certificate, which the guest adds to
// its trust store.
func (a *Authority) CertificatePEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: a.cert.Raw})
}

// Certificate returns the TLS certificate for a host the authority may vouch
// for, creating it on first use. It fits tls.Config.GetCertificate.
func (a *Authority) Certificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	host := strings.ToLower(hello.ServerName)
	if !a.hosts[host] {
		return nil, fmt.Errorf("the instance authority does not vouch for %q", hello.ServerName)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if cert := a.issued[host]; cert != nil {
		return cert, nil
	}
	cert, err := a.issue(host)
	if err != nil {
		return nil, err
	}
	a.issued[host] = cert
	return cert, nil
}

// issue creates a server certificate for host, signed by the authority.
func (a *Authority) issue(host string) (*tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber: serialNumber(),
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    a.cert.NotBefore,
		NotAfter:     a.cert.NotAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, a.cert, key.Public(), a.key)
	if err != nil {
		return nil, err
	}
	return &tls.Certificate{Certificate: [][]byte{der, a.cert.Raw}, PrivateKey: key}, nil
}

// serialNumber returns a random 128-bit certificate serial number.
func serialNumber() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		panic(err) // the system's random source failing is not recoverable
	}
	return n
}
