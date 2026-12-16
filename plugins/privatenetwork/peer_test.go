package privatenetwork

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
	schema "github.com/uniclipboard/unic/plugin/settings"
)

func TestAddressPolicy(t *testing.T) {
	def, err := schema.Parse(settings)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := def.NormalizeDefaults([]byte("{}")); err != nil {
		t.Fatal(err)
	}
	if def.Validate([]byte(`{"listen":"100.70.0.1:5555"}`)) != nil {
		t.Fatal("valid configuration rejected")
	}
	pin := encoding.EncodeToString(make([]byte, 32))
	for _, s := range []string{"100.64.0.1:1024", "100.127.255.255:65535", "[fd7a:115c:a1e0::1]:3000"} {
		a, err := parseAddress(s + "#" + pin)
		if err != nil || a.String() != s+"#"+pin {
			t.Fatal("private endpoint rejected")
		}
	}
	for _, s := range []string{"", "localhost:3333", "example.net:3333", "192.168.0.1:3333", "100.128.0.1:3333", "100.63.0.1:3333", "127.0.0.1:3333", "0.0.0.0:3333", "100.64.0.1:0", "100.64.0.1:80", "[::]:3333", "[::ffff:100.64.1.2]:3333", "[fd7a:115c:a1e0::1%en0]:3000", "[fd00::1]:3000"} {
		if _, err := parseAddress(s + "#" + pin); !errors.Is(err, errRoute) {
			t.Fatal("unsafe endpoint accepted")
		}
	}
	for _, s := range []string{"", "#", "#abc", "#" + pin + "=", "#" + pin + "\n"} {
		if _, err := parseAddress("100.64.0.1:5555" + s); err == nil {
			t.Fatal("bad pin accepted")
		}
	}
}

func TestKeyAndAuthorization(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg := plugin.Config{"listen": "100.64.0.1:5555"}
	var p, q Peer
	if p.Init(t.Context(), nil, cfg) != nil || q.Init(t.Context(), nil, cfg) != nil || p.local != q.local {
		t.Fatal("unstable endpoint")
	}
	if _, err := p.PairingAddress(t.Context(), rpc.AddressPairingCode); err == nil {
		t.Fatal("public code permitted")
	}
	if _, err := p.PairingAddress(t.Context(), rpc.AddressExport); err == nil {
		t.Fatal("offered offline ticket")
	}
	if err := os.WriteFile("transport.key", []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if new(Peer).Init(t.Context(), nil, cfg) == nil {
		t.Fatal("replaced damaged identity")
	}
	l := new(link)
	p.link = l
	a := p.local.String()
	p.peers = map[string]rpc.StatePeer{"known": {ID: "known", Address: a}}
	if !p.permitted(l, "known", a, false) || p.permitted(l, "unknown", a, false) || p.permitted(new(link), "known", a, false) {
		t.Fatal("wrong authorization scope")
	}
	for _, changed := range []string{strings.Replace(a, ":5555", ":5556", 1), strings.Replace(a, p.local.pin, encoding.EncodeToString(make([]byte, 32)), 1)} {
		if p.permitted(l, "known", changed, false) || p.permitted(l, "known", changed, true) {
			t.Fatal("route silently changed")
		}
	}
}

func TestFrameLimit(t *testing.T) {
	var h [4]byte
	binary.BigEndian.PutUint32(h[:], maxHeader+1)
	if !errors.Is(readFrame(bytes.NewReader(h[:]), new(message)), errRoute) {
		t.Fatal("oversized header accepted")
	}
}

func transportPair(t testing.TB) (tls.Certificate, tls.Certificate) {
	t.Helper()
	t.Chdir(t.TempDir())
	a, err := loadKey("first.key")
	if err != nil {
		t.Fatal(err)
	}
	b, err := loadKey("second.key")
	if err != nil {
		t.Fatal(err)
	}
	return a, b
}

func exchange(ctx context.Context, server, client tls.Certificate, pin string) ([]byte, error) {
	a, b := net.Pipe()
	defer func() { _ = a.Close(); _ = b.Close() }()
	s, c := encrypted(a, server, ""), encrypted(b, client, pin)
	done := make(chan error, 1)
	go func() { done <- s.HandshakeContext(ctx) }()
	if err := c.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	if err := <-done; err != nil {
		return nil, err
	}
	ss, cs := s.ConnectionState(), c.ConnectionState()
	if ss.Version != tls.VersionTLS13 || fingerprint(ss.PeerCertificates[0]) != fingerprint(client.Leaf) {
		return nil, errRoute
	}
	x, e := ss.ExportKeyingMaterial("EXPORTER-unic-private-v1", nil, 32)
	y, f := cs.ExportKeyingMaterial("EXPORTER-unic-private-v1", nil, 32)
	if e != nil || f != nil || !bytes.Equal(x, y) {
		return nil, errRoute
	}
	return x, nil
}

func TestTLSBinding(t *testing.T) {
	a, b := transportPair(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	pin := fingerprint(a.Leaf)
	x, err := exchange(ctx, a, b, pin)
	if err != nil {
		t.Fatal(err)
	}
	y, err := exchange(ctx, a, b, pin)
	if err != nil || bytes.Equal(x, y) {
		t.Fatal("session binding reused")
	}
	if _, err := exchange(ctx, b, a, pin); err == nil || ctx.Err() != nil {
		t.Fatal("wrong-key handshake did not fail promptly")
	}
}

func BenchmarkTLSHandshake(b *testing.B) {
	a, c := transportPair(b)
	pin := fingerprint(a.Leaf)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := exchange(b.Context(), a, c, pin); err != nil {
			b.Fatal(err)
		}
	}
}
