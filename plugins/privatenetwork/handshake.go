package privatenetwork

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base32"
	"encoding/hex"
	"net"
	"strings"
	"time"

	"github.com/uniclipboard/unic/plugin/rpc"
)

type greeting struct {
	Hello   string
	Address string
	Name    string
}

type proof struct {
	Proof string
	Pair  *string
}

// Read only the lookup key from the versioned Hello (identity-protocol
// sections 3 and 4). This unverified ID can only reject a route. The host
// verifies the transcript and derives the authoritative ID in CheckPeer.
func claimedDevice(hello string) string {
	b, err := encoding.DecodeString(hello)
	if err != nil || len(b) < rpc.MinIdentityHello || len(b) != 65+int(b[0]) {
		return ""
	}
	pk := b[len(b)-64 : len(b)-32]
	sum := sha256.Sum256(append([]byte("unic/device-id/v1\x00"), pk...))
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:16]))
}

func (p *Peer) permitted(l *link, id, addr string, pair bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if id == "" || p.link != l {
		return false
	}
	if peer, ok := p.peers[id]; ok {
		return peer.Address == addr
	}
	return pair
}

// Confirm the announced route against the socket and proof of possession
// before the Engine can persist it. A dial must also match the exact ticket
// or authorized endpoint, including its listening port.
func (g greeting) checkRoute(c *tls.Conn, target address, expected string) (string, error) {
	a, err := parseAddress(g.Address)
	if err != nil || a.pin != fingerprint(c.ConnectionState().PeerCertificates[0]) ||
		a.endpoint.Addr() != c.RemoteAddr().(*net.TCPAddr).AddrPort().Addr() {
		return "", errRoute
	}
	id := claimedDevice(g.Hello)
	if id == "" || (target.pin != "" && (a != target || id != expected)) {
		return "", errRoute
	}
	return id, nil
}

func (p *Peer) handshake(parent context.Context, l *link, raw net.Conn, target address, expected string, attempt *string) (rpc.ConnectResult, error) {
	var result rpc.ConnectResult
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	closeRaw := func() { _ = raw.Close() }
	stop := context.AfterFunc(ctx, closeRaw)
	defer func() {
		if !stop() || result.PeerID == "" || result.AwaitingRemoteApproval {
			closeRaw()
		}
	}()
	if !l.check(raw, target.endpoint) {
		return result, errRoute
	}
	c := encrypted(raw, p.cert, target.pin)
	if c.HandshakeContext(ctx) != nil {
		return result, errRoute
	}
	state := c.ConnectionState()
	binding, err := state.ExportKeyingMaterial("EXPORTER-unic-private-v1", nil, 32)
	if err != nil {
		return result, errRoute
	}
	// Connection IDs stay local. The exporter itself never crosses the wire.
	digest := sha256.Sum256(binding)
	connID := hex.EncodeToString(digest[:])
	direction := "incoming"
	outgoing := target.pin != ""
	if outgoing {
		direction = "outgoing"
	}
	hello, err := p.host.IdentityHello(ctx, rpc.IdentityHello{ConnectionID: connID, Direction: direction, AttemptID: attempt, ContextBinding: encoding.EncodeToString(binding)})
	if err != nil {
		return result, errRoute
	}
	p.mu.Lock()
	name := p.state.DeviceName
	p.mu.Unlock()
	var remote greeting
	if writeFrame(c, greeting{hello.Hello, p.local.String(), name}) != nil || readFrame(c, &remote) != nil {
		return result, errRoute
	}
	id, err := remote.checkRoute(c, target, expected)
	if err != nil {
		return result, errRoute
	}
	mine, err := p.host.IdentityProve(ctx, rpc.IdentityProve{ConnectionID: connID, PeerHello: remote.Hello})
	if err != nil || (attempt != nil && mine.PairProof == nil) {
		return result, errRoute
	}
	localProof := proof{mine.Proof, mine.PairProof}
	if outgoing && writeFrame(c, localProof) != nil {
		return result, errRoute
	}
	var theirProof proof
	if readFrame(c, &theirProof) != nil || (outgoing && theirProof.Pair != nil) {
		return result, errRoute
	}
	if !p.permitted(l, id, remote.Address, attempt != nil || theirProof.Pair != nil) {
		return result, errRoute
	}
	decision, err := p.host.CheckPeer(ctx, rpc.CheckPeer{ConnectionID: connID, Direction: direction, AttemptID: attempt,
		Hello: rpc.PeerWire{WireVersion: rpc.WireVersion, Name: remote.Name, Address: remote.Address}, PeerProof: theirProof.Proof, PeerPairProof: theirProof.Pair})
	if err != nil || decision.PeerID != id || decision.Decision == "reject" {
		return result, errRoute
	}
	// Invalid or replayed invitations cannot create a pending binding at the joining end.
	if !outgoing && writeFrame(c, localProof) != nil {
		return result, errRoute
	}
	allow := decision.Decision == "allow"
	var accepted bool
	if writeFrame(c, allow) != nil || readFrame(c, &accepted) != nil {
		return result, errRoute
	}
	if !allow || !accepted {
		result = rpc.ConnectResult{PeerID: id, AwaitingRemoteApproval: true}
		return result, nil
	}
	peer := rpc.StatePeer{ID: id, Address: remote.Address, TrustRevision: decision.TrustRevision}
	s := newSession(l, c, connID, *decision.SessionToken, peer, outgoing)
	if err := p.publish(ctx, l, s); err != nil {
		s.close()
		return result, errRoute
	}
	result.PeerID = id
	return result, nil
}
