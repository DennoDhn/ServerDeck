// Package tlsca manages a small private certificate authority with the
// standard library, so that an iPhone can trust the local server.
package tlsca

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/fsutil"
)

const (
	caYears  = 10
	leafDays = 397 // Apple accepts at most 825 days for private authorities
)

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 126))
	return n
}

func split(hosts []string) (dns []string, ips []net.IP) {
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			ips = append(ips, ip)
		} else {
			dns = append(dns, h)
		}
	}
	return
}

// NewCA creates an authority restricted by name constraints: even if its key
// leaked, it could only sign for the given hosts.
func NewCA(hosts []string, label string) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	dns, ips := split(hosts)
	t := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "ServerDeck CA " + label, Organization: []string{"ServerDeck"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(caYears, 0, 0),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		PermittedDNSDomainsCritical: true, PermittedDNSDomains: dns}
	for _, ip := range ips {
		n := 128
		if ip.To4() != nil {
			ip, n = ip.To4(), 32
		}
		t.PermittedIPRanges = append(t.PermittedIPRanges, &net.IPNet{IP: ip, Mask: net.CIDRMask(n, n)})
	}
	// A name type without any permitted entry would be unrestricted.
	if len(dns) == 0 {
		t.PermittedDNSDomains = []string{"serverdeck.invalid"}
	}
	if len(ips) == 0 {
		t.PermittedIPRanges = []*net.IPNet{{IP: net.IPv4(192, 0, 2, 0).To4(), Mask: net.CIDRMask(32, 32)}}
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	return encode(der, key)
}

func encode(der []byte, key *ecdsa.PrivateKey) ([]byte, []byte, error) {
	k, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k}), nil
}

func NewLeaf(caCert, caKey []byte, hosts []string) (certPEM, keyPEM []byte, err error) {
	ca, err := tls.X509KeyPair(caCert, caKey)
	if err != nil {
		return nil, nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	dns, ips := split(hosts)
	t := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: hosts[0]},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(0, 0, leafDays),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, DNSNames: dns, IPAddresses: ips}
	der, err := x509.CreateCertificate(rand.Reader, t, ca.Leaf, &key.PublicKey, ca.PrivateKey)
	if err != nil {
		return nil, nil, err
	}
	leaf, k, err := encode(der, key)
	if err != nil {
		return nil, nil, err
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(ca.Leaf)
	for _, h := range hosts {
		if net.ParseIP(h) != nil && strings.Contains(h, ":") {
			h = "[" + h + "]"
		}
		if _, err := cert.Verify(x509.VerifyOptions{Roots: pool, DNSName: h}); err != nil {
			return nil, nil, fmt.Errorf("the authority does not cover %s, create a new one: %w", h, err)
		}
	}
	return append(leaf, caCert...), k, nil
}

func Parse(certPEM []byte) (*x509.Certificate, error) {
	b, _ := pem.Decode(certPEM)
	if b == nil || b.Type != "CERTIFICATE" {
		return nil, errors.New("no certificate found")
	}
	return x509.ParseCertificate(b.Bytes)
}

func Fingerprint(c *x509.Certificate) string {
	s := sha256.Sum256(c.Raw)
	var b strings.Builder
	for i, x := range s {
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%02X", x)
	}
	return b.String()
}

// Files groups the four files the installer manages.
type Files struct {
	CACert, CAKey, Cert, Key string
	GID                      int // group allowed to read the server key
}

// Issue writes a new server certificate, creating the authority on first use.
func (f Files) Issue(hosts []string, label string, newCA bool) error {
	_, err := os.Stat(f.CAKey)
	if newCA || os.IsNotExist(err) {
		c, k, err := NewCA(hosts, label)
		if err != nil {
			return err
		}
		if err := errors.Join(fsutil.WriteAtomic(f.CAKey, k, 0o600), fsutil.WriteAtomic(f.CACert, c, 0o644)); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	ca, err := os.ReadFile(f.CACert)
	if err != nil {
		return err
	}
	key, err := os.ReadFile(f.CAKey)
	if err != nil {
		return err
	}
	c, k, err := NewLeaf(ca, key, hosts)
	if err != nil {
		return err
	}
	// One file each, but the pair must match: the reloader checks that.
	if err := errors.Join(fsutil.WriteAtomic(f.Key, k, 0o600), os.Chown(f.Key, -1, f.GID), os.Chmod(f.Key, 0o640)); err != nil {
		return err
	}
	return fsutil.WriteAtomic(f.Cert, c, 0o644)
}

// Reloader serves the certificate and notices replaced files without restart.
type Reloader struct {
	Cert, Key string
	mu        sync.Mutex
	cur       *tls.Certificate
	mtime     time.Time
	checked   time.Time
}

func (r *Reloader) Get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cur != nil && time.Since(r.checked) < time.Minute {
		return r.cur, nil
	}
	r.checked = time.Now()
	st, err := os.Stat(r.Cert)
	if err == nil && (r.cur == nil || !st.ModTime().Equal(r.mtime)) {
		var c tls.Certificate
		if c, err = tls.LoadX509KeyPair(r.Cert, r.Key); err == nil {
			r.cur, r.mtime = &c, st.ModTime()
		}
	}
	if r.cur == nil {
		return nil, err
	}
	return r.cur, nil
}

func (r *Reloader) Expiry() (time.Time, error) {
	c, err := r.Get(nil)
	if err != nil {
		return time.Time{}, err
	}
	return c.Leaf.NotAfter, nil
}
