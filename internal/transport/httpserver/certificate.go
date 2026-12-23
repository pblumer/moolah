package httpserver

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pblumer/moolah/internal/privatefile"
)

const (
	maxCertificateBytes = 1 << 20
	// certificateCheck is how long a renewed file can stay unnoticed.
	certificateCheck = time.Minute
)

// Certificate is read from two files, and again when they change, because a
// restart would lock the data.
type Certificate struct {
	certFile, keyFile string
	name              string
	now               func() time.Time

	mu      sync.Mutex
	current *tls.Certificate
	checked time.Time
	problem string // the last one that was logged
}

// LoadCertificate fails if other devices could not use the certificate for
// the address, or if other users can read the key.
func LoadCertificate(certFile, keyFile string, address PublicAddress) (*Certificate, error) {
	c := &Certificate{certFile: certFile, keyFile: keyFile, name: address.name, now: time.Now}
	loaded, err := c.load()
	if err != nil {
		return nil, err
	}
	c.current, c.checked = loaded, c.now()
	return c, nil
}

func (c *Certificate) load() (*tls.Certificate, error) {
	key, err := privatefile.Read(c.keyFile, maxCertificateBytes)
	if err != nil {
		return nil, fmt.Errorf("key of the certificate: %w", err)
	}
	info, err := os.Stat(c.certFile)
	if err != nil {
		return nil, fmt.Errorf("certificate: %w", err)
	}
	if info.Size() > maxCertificateBytes {
		return nil, fmt.Errorf("%s is too large for a certificate", c.certFile)
	}
	chain, err := os.ReadFile(c.certFile)
	if err != nil {
		return nil, fmt.Errorf("certificate: %w", err)
	}
	pair, err := tls.X509KeyPair(chain, key)
	if err != nil {
		return nil, fmt.Errorf("%s and %s: %w", c.certFile, c.keyFile, err)
	}
	return &pair, c.suits(pair.Leaf)
}

func (c *Certificate) suits(leaf *x509.Certificate) error {
	const day = "2006-01-02"
	now := c.now()
	switch {
	case !now.Before(leaf.NotAfter):
		return fmt.Errorf("the certificate in %s expired on %s", c.certFile, leaf.NotAfter.Format(day))
	case now.Before(leaf.NotBefore):
		return fmt.Errorf("the certificate in %s is valid only from %s", c.certFile, leaf.NotBefore.Format(day))
	}
	if err := leaf.VerifyHostname(c.name); err != nil {
		return fmt.Errorf("the certificate in %s is not for %s: %w", c.certFile, c.name, err)
	}
	usages := leaf.ExtKeyUsage
	if len(usages)+len(leaf.UnknownExtKeyUsage) > 0 && !slices.Contains(usages, x509.ExtKeyUsageServerAuth) && !slices.Contains(usages, x509.ExtKeyUsageAny) {
		return fmt.Errorf("the certificate in %s is not for a server", c.certFile)
	}
	return nil
}

var (
	errOtherName          = errors.New("unknown name")
	errCertificateExpired = errors.New("the certificate expired")
)

// get answers a handshake. Whoever asks for another name, or for none, does
// not even see the certificate.
func (c *Certificate) get(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if !strings.EqualFold(hello.ServerName, c.name) {
		return nil, errOtherName
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := c.now(); now.Sub(c.checked) >= certificateCheck {
		c.checked = now
		loaded, err := c.load()
		if err == nil {
			c.current, c.problem = loaded, ""
		} else if c.problem != err.Error() {
			// Renewing writes two files, one after the other, so this can be over
			// at the next check. Until then the former certificate stays.
			c.problem = err.Error()
			log.Printf("certificate not renewed: %v", err)
		}
	}
	if !c.now().Before(c.current.Leaf.NotAfter) {
		return nil, errCertificateExpired
	}
	return c.current, nil
}
