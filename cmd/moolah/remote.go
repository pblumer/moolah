package main

import (
	"flag"
	"fmt"
	"net"
	"strconv"

	"github.com/pblumer/moolah/internal/transport/httpserver"
)

// Other devices get in only with --public-url (ADR-0016): through a proxy on
// this computer that provides HTTPS, or directly with a certificate.
const (
	defaultProxyPort = 7443

	publicOption = "--public-url"
	proxyOption  = "--proxy-port"
	listenOption = "--listen"
	certOption   = "--tls-cert"
	keyOption    = "--tls-key"
)

type remoteOptions struct {
	public, listen, cert, key *string
	proxyPort                 *int
}

func (o *options) remote() remoteOptions {
	return remoteOptions{
		public:    o.String(publicOption[2:], "", "let other devices in, only under this address, such as https://moolah.example.net"),
		proxyPort: o.Int(proxyOption[2:], defaultProxyPort, "loopback port for the program that provides HTTPS; needs "+publicOption),
		listen:    o.String(listenOption[2:], "", "provide HTTPS without another program on this ADDRESS:PORT; needs "+publicOption+", "+certOption+" and "+keyOption),
		cert:      o.String(certOption[2:], "", "certificate file (PEM) with its chain, for "+listenOption),
		key:       o.String(keyOption[2:], "", "key file (PEM) of the certificate, for "+listenOption),
	}
}

// open returns nil twice if other devices stay outside.
func (r remoteOptions) open(a app, o *options) (net.Listener, *httpserver.Remote, error) {
	given := map[string]bool{}
	o.Visit(func(f *flag.Flag) { given["--"+f.Name] = true })
	if !given[publicOption] {
		for _, option := range []string{proxyOption, listenOption, certOption, keyOption} {
			if given[option] {
				return nil, nil, a.required("", publicOption)
			}
		}
		return nil, nil, nil
	}
	direct := given[listenOption] || given[certOption] || given[keyOption]
	if direct {
		for _, needed := range [][2]string{{*r.listen, listenOption}, {*r.cert, certOption}, {*r.key, keyOption}} {
			if err := a.required(needed[0], needed[1]); err != nil {
				return nil, nil, err
			}
		}
		if given[proxyOption] {
			_, _ = fmt.Fprintf(a.stderr, "%s and %s exclude each other\n", proxyOption, listenOption)
			return nil, nil, errUsage
		}
	}
	address, err := httpserver.ParsePublicAddress(*r.public)
	if err != nil {
		_, _ = fmt.Fprintln(a.stderr, err)
		return nil, nil, errUsage
	}
	remote := &httpserver.Remote{Address: address}
	at := net.JoinHostPort("127.0.0.1", strconv.Itoa(*r.proxyPort))
	if direct {
		at = *r.listen
		if remote.Certificate, err = httpserver.LoadCertificate(*r.cert, *r.key, address); err != nil {
			return nil, nil, err
		}
	}
	ln, err := httpserver.ListenRemote(at, remote.Certificate)
	if err != nil {
		return nil, nil, err
	}
	return ln, remote, nil
}

// notice says where other devices get in, and how.
func (r remoteOptions) notice(ln net.Listener, remote *httpserver.Remote) string {
	if remote == nil {
		return ""
	}
	if remote.Certificate == nil {
		return fmt.Sprintf("Other devices: %s/ through the HTTPS proxy, which has to forward to http://%s\n", remote.Address, ln.Addr())
	}
	return fmt.Sprintf("Other devices: %s/ (listening on %s)\n", remote.Address, ln.Addr())
}
