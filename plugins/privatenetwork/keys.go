package privatenetwork

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"math/big"
	"net"
	"net/netip"
	"os"
	"runtime"
	"strings"
	"time"
)

const protocol = "unic-private/1"

var (
	errRoute = errors.New("private network unavailable")
	encoding = base64.RawURLEncoding.Strict()
)

type address struct {
	endpoint netip.AddrPort
	pin      string
}

func (a address) String() string { return a.endpoint.String() + "#" + a.pin }

func parseAddress(s string) (address, error) {
	raw, pin, _ := strings.Cut(s, "#")
	ap, err := endpoint(raw)
	decoded, e := encoding.DecodeString(pin)
	if err != nil || e != nil || len(decoded) != sha256.Size || encoding.EncodeToString(decoded) != pin {
		return address{}, errRoute
	}
	return address{ap, pin}, nil
}

func fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return encoding.EncodeToString(sum[:])
}

// The SDK locks the private instance directory. Never replace a corrupt key.
func loadKey(path string) (tls.Certificate, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if err = createKey(path); err != nil {
			return tls.Certificate{}, errRoute
		}
		info, err = os.Lstat(path)
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() != ed25519.SeedSize || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return tls.Certificate{}, errRoute
	}
	seed, err := os.ReadFile(path)
	if err != nil || len(seed) != ed25519.SeedSize {
		return tls.Certificate{}, errRoute
	}
	key := ed25519.NewKeyFromSeed(seed)
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return tls.Certificate{}, errRoute
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, errRoute
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, nil
}

func createKey(path string) error {
	f, err := os.CreateTemp(".", ".transport-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	var seed [ed25519.SeedSize]byte
	_, _ = rand.Read(seed[:])
	_, err = f.Write(seed[:])
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errRoute
	}
	return os.Rename(f.Name(), path)
}

// TLS proves possession of both keys. The dialer authenticates the server
// from its ticket or authorized endpoint. The listener checks the client
// pin against the device's approved endpoint before calling CheckPeer.
func encrypted(raw net.Conn, cert tls.Certificate, pin string) *tls.Conn {
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{protocol}, Certificates: []tls.Certificate{cert}, SessionTicketsDisabled: true,
		VerifyConnection: func(s tls.ConnectionState) error {
			if s.NegotiatedProtocol != protocol || len(s.PeerCertificates) != 1 {
				return errRoute
			}
			peer := s.PeerCertificates[0]
			if _, ok := peer.PublicKey.(ed25519.PublicKey); !ok || (pin != "" && fingerprint(peer) != pin) {
				return errRoute
			}
			return nil
		}}
	if pin != "" {
		cfg.InsecureSkipVerify = true // exact SPKI pin above replaces public CA verification
		return tls.Client(raw, cfg)
	}
	cfg.ClientAuth = tls.RequireAnyClientCert
	return tls.Server(raw, cfg)
}
