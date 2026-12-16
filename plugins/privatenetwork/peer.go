// Package privatenetwork carries UniClipboard peer sessions over an existing OS tunnel.
package privatenetwork

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	_ "embed"
	"encoding/hex"
	"net"
	"sync"
	"time"

	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const ID = "private.network"

//go:embed settings.schema.json
var settings []byte

// Peer owns one transport identity per plugin instance. The Engine's
// authorized address is the only persistent peer endpoint and key pin.
type Peer struct {
	host  plugin.PeerHost
	cert  tls.Certificate
	local address
	self  string
	slots chan struct{}

	mu       sync.Mutex
	started  bool
	state    rpc.SyncState
	peers    map[string]rpc.StatePeer
	link     *link
	sessions map[string]*session
}

// A link lives for one active network generation.
type link struct {
	route
	ctx      context.Context
	cancel   context.CancelFunc
	listener net.Listener
	dialing  map[string]bool
}

func (*Peer) Spec() plugin.Spec {
	sum := sha256.Sum256(settings)
	return plugin.Spec{ID: ID, Version: "1.0.0", APIVersion: 1, Capabilities: []string{plugin.CapSyncBackend}, TransportKind: plugin.TransportPeerSessions, SettingsSHA256: hex.EncodeToString(sum[:])}
}

func (p *Peer) Init(_ context.Context, _ plugin.Host, cfg plugin.Config) error {
	raw, _ := cfg["listen"].(string)
	ap, err := endpoint(raw)
	if err != nil || len(cfg) != 1 {
		return plugin.ErrInvalidConfig
	}
	cert, err := loadKey("transport.key")
	if err != nil {
		return err
	}
	p.cert = cert
	p.local = address{ap, fingerprint(cert.Leaf)}
	p.slots = make(chan struct{}, 8)
	p.sessions = make(map[string]*session)
	return nil
}

func (p *Peer) SetPeerHost(h plugin.PeerHost)            { p.host = h }
func (p *Peer) Bind(_ context.Context, b rpc.Bind) error { p.self = b.SelfID; return nil }

func (p *Peer) Start(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.started = true
	p.resume()
	return nil
}

func (p *Peer) Close(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.started = false
	p.pause()
	return nil
}

func (p *Peer) ApplyState(_ context.Context, st rpc.SyncState) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !st.SyncEnabled || st.Runtime != "active" || p.state.NetworkGeneration != st.NetworkGeneration {
		p.pause()
	}
	p.state = st
	p.peers = make(map[string]rpc.StatePeer, len(st.Peers))
	for _, peer := range st.Peers {
		p.peers[peer.ID] = peer
	}
	for id, s := range p.sessions {
		next, ok := p.peers[id]
		if !ok || next.TrustRevision != s.peer.TrustRevision || next.Address != s.peer.Address {
			s.close()
			delete(p.sessions, id)
		}
	}
	p.resume()
	return nil
}

// Called under mu. Network wake, explicit refresh and changes in authorization
// come from the host. No periodic probes or idle discovery.
func (p *Peer) resume() {
	if !p.started || !p.state.SyncEnabled || p.state.Runtime != "active" {
		return
	}
	if p.link == nil {
		r := route{p.local.endpoint, tunnel(p.local.endpoint.Addr())}
		if r.index == 0 {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		ln, err := r.listen(ctx)
		if err != nil {
			cancel()
			return
		}
		p.link = &link{r, ctx, cancel, ln, make(map[string]bool)}
		go p.accept(p.link)
	}
	for _, peer := range p.peers {
		p.reconnect(p.link, peer)
	}
}

func (p *Peer) pause() {
	if p.link == nil {
		return
	}
	p.link.cancel()
	_ = p.link.listener.Close()
	p.link = nil
	for _, s := range p.sessions {
		s.close()
	}
	clear(p.sessions)
}

func (p *Peer) accept(l *link) {
	for {
		c, err := l.listener.Accept()
		if err != nil {
			return
		}
		select {
		case p.slots <- struct{}{}:
			go func() {
				defer func() { <-p.slots }()
				_, _ = p.handshake(l.ctx, l, c, address{}, "", nil)
			}()
		default:
			_ = c.Close()
		}
	}
}

func (p *Peer) reconnect(l *link, peer rpc.StatePeer) {
	if p.sessions[peer.ID] != nil || l.dialing[peer.ID] {
		return
	}
	a, err := parseAddress(peer.Address)
	if err != nil {
		return
	}
	l.dialing[peer.ID] = true
	go func() {
		_, _ = p.dial(l.ctx, l, a, peer.ID, nil)
		p.mu.Lock()
		delete(l.dialing, peer.ID)
		p.mu.Unlock()
	}()
}

func (p *Peer) PairingAddress(_ context.Context, purpose string) (string, error) {
	if purpose != rpc.AddressExport {
		return "", rpc.NewError(rpc.CodeUnsupported)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.link == nil || tunnel(p.local.endpoint.Addr()) != p.link.index {
		return "", rpc.NewError(rpc.CodeUnavailable)
	}
	return p.local.String(), nil
}

func (p *Peer) Connect(ctx context.Context, c rpc.Connect) (rpc.ConnectResult, error) {
	a, err := parseAddress(c.Address)
	if err != nil || c.ExpectedPeerID == "" {
		return rpc.ConnectResult{}, rpc.NewError(rpc.CodeInvalidArgument)
	}
	p.mu.Lock()
	l := p.link
	p.mu.Unlock()
	if l != nil {
		res, err := p.dial(ctx, l, a, c.ExpectedPeerID, &c.AttemptID)
		if err == nil {
			return res, nil
		}
	}
	return rpc.ConnectResult{}, rpc.NewError(rpc.CodeUnavailable)
}

func (p *Peer) dial(ctx context.Context, l *link, a address, id string, attempt *string) (rpc.ConnectResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	stop := context.AfterFunc(l.ctx, cancel)
	defer stop()
	c, err := l.dial(ctx, a.endpoint)
	if err != nil {
		return rpc.ConnectResult{}, errRoute
	}
	return p.handshake(ctx, l, c, a, id, attempt)
}
