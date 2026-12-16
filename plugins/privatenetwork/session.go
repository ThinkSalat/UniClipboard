package privatenetwork

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"io"
	"sync"
	"time"

	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	maxHeader = 1 << 20
	ioTimeout = 30 * time.Second
)

func writeFrame(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil || len(b) > maxHeader {
		return errRoute
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(b)))
	if _, err = w.Write(header[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

func readFrame(r io.Reader, v any) error {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > maxHeader {
		return errRoute
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

type message struct {
	Clip    *rpc.Clip `json:"clip,omitempty"`
	Ack     string    `json:"ack,omitempty"`
	Receipt string    `json:"receipt,omitempty"`
	Reason  string    `json:"reason,omitempty"`
}

// One reader, one writer and at most one unacknowledged send per direction.
// The writer lock is released before waiting for the remote commit.
type session struct {
	c             *tls.Conn
	ctx           context.Context
	cancel        context.CancelFunc
	connID, token string
	peer          rpc.StatePeer
	outgoing      bool
	write         sync.Mutex
	sending       chan struct{}
	receipts      chan message
	acks          chan message
	route         route
}

func newSession(l *link, c *tls.Conn, connID, token string, peer rpc.StatePeer, outgoing bool) *session {
	ctx, cancel := context.WithCancel(l.ctx)
	return &session{c: c, ctx: ctx, cancel: cancel, connID: connID, token: token, peer: peer, outgoing: outgoing,
		sending: make(chan struct{}, 1), receipts: make(chan message, 1), acks: make(chan message, 1), route: l.route}
}

func (s *session) close() {
	s.cancel()
	_ = s.c.NetConn().Close()
}

func (p *Peer) publish(ctx context.Context, l *link, s *session) error {
	id := s.peer.ID
	p.mu.Lock()
	peer, ok := p.peers[id]
	old := p.sessions[id]
	// Match Engine's tie-break when simultaneous dials cross.
	if l != p.link || !ok || peer.Address != s.peer.Address || peer.TrustRevision != s.peer.TrustRevision ||
		(old != nil && (old.outgoing == s.outgoing || old.outgoing == (p.self < id))) {
		p.mu.Unlock()
		return errRoute
	}
	if old != nil {
		old.close()
	}
	p.sessions[id] = s
	p.mu.Unlock()
	event := rpc.PeerEvent{ConnectionID: s.connID, SessionToken: s.token, Sequence: 1, State: "connected", RemoteAccepted: true}
	if err := p.host.PeerEvent(ctx, event); err != nil {
		p.remove(s)
		return errRoute
	}
	go func() {
		s.serve(p.host)
		s.close()
		p.remove(s)
		end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = p.host.PeerEvent(end, rpc.PeerEvent{ConnectionID: s.connID, SessionToken: s.token, Sequence: 2, State: "disconnected"})
	}()
	return nil
}

func (p *Peer) remove(s *session) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sessions[s.peer.ID] == s {
		delete(p.sessions, s.peer.ID)
	}
}

func (s *session) serve(host plugin.PeerHost) {
	go s.writeReceipts()
	for {
		var m message
		if readFrame(s.c, &m) != nil || s.ctx.Err() != nil || tunnel(s.route.local.Addr()) != s.route.index {
			return
		}
		if m.Ack != "" {
			if m.Clip != nil {
				return
			}
			select {
			case s.receipts <- m:
			default:
				return
			}
			continue
		}
		if m.Clip == nil || m.Receipt != "" || m.Reason != "" {
			return
		}
		ack, err := s.receive(host, *m.Clip)
		if err != nil {
			return
		}
		// Never block the reader on a simultaneous outbound body.
		select {
		case s.acks <- ack:
		default:
			return
		}
	}
}

func (s *session) writeReceipts() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case ack := <-s.acks:
			s.write.Lock()
			err := writeFrame(s, ack)
			s.write.Unlock()
			if err != nil {
				s.close()
				return
			}
		}
	}
}

func (s *session) Read(b []byte) (int, error) {
	_ = s.c.SetReadDeadline(time.Now().Add(ioTimeout))
	return s.c.Read(b)
}

func (s *session) Write(b []byte) (int, error) {
	_ = s.c.SetWriteDeadline(time.Now().Add(ioTimeout))
	return s.c.Write(b)
}

func (s *session) receive(host plugin.PeerHost, clip rpc.Clip) (message, error) {
	req := rpc.ReceiveOpen{ConnectionID: s.connID, SessionToken: s.token, Clip: clip}
	if req.Validate() != nil {
		return message{}, errRoute
	}
	grant, err := host.ReceiveOpen(s.ctx, req)
	if err != nil {
		return message{}, errRoute
	}
	defer func() { _ = s.c.SetReadDeadline(time.Time{}) }()
	ack := message{Ack: clip.WireID, Receipt: rpc.ReceiptRemoteDiscarded, Reason: grant.Reason}
	if grant.Decision == rpc.DecisionDiscard {
		for _, part := range clip.Parts {
			if _, err := io.CopyN(io.Discard, s, int64(part.Size)); err != nil {
				return message{}, err
			}
		}
		return ack, nil
	}
	parts := make([]plugin.ReceiveBody, len(clip.Parts))
	for i, part := range clip.Parts {
		parts[i] = plugin.ReceiveBody{Size: uint64(part.Size), R: io.LimitReader(s, int64(part.Size))}
	}
	outcome, err := host.Receive(s.ctx, *grant.ReceiveID, parts)
	if err != nil {
		return message{}, errRoute
	}
	if outcome == rpc.OutcomeCommit {
		ack.Receipt = rpc.ReceiptRemoteReceived
	}
	return ack, nil
}

func (p *Peer) Send(ctx context.Context, req rpc.Send, h plugin.SendHost) (rpc.SendResult, error) {
	p.mu.Lock()
	s := p.sessions[req.PeerID]
	l := p.link
	p.mu.Unlock()
	if s == nil || s.connID != req.ConnectionID || s.token != req.SessionToken || s.ctx.Err() != nil {
		return rpc.SendResult{}, rpc.NewError(rpc.CodeUnavailable)
	}
	if (rpc.ReceiveOpen{ConnectionID: s.connID, SessionToken: s.token, Clip: req.Clip}).Validate() != nil {
		return rpc.SendResult{}, rpc.NewError(rpc.CodeLimitExceeded)
	}
	select {
	case s.sending <- struct{}{}:
		defer func() { <-s.sending }()
	case <-ctx.Done():
		return rpc.SendResult{}, rpc.NewError(rpc.CodeCancelled)
	case <-s.ctx.Done():
		return rpc.SendResult{}, rpc.NewError(rpc.CodeUnavailable)
	}
	if tunnel(l.local.Addr()) != l.index {
		s.close()
		return rpc.SendResult{}, rpc.NewError(rpc.CodeUnavailable)
	}
	stop := context.AfterFunc(ctx, s.close)
	defer stop()
	if err := s.send(ctx, req.Clip, h); err != nil {
		return rpc.SendResult{}, err
	}
	timer := time.NewTimer(ioTimeout)
	defer timer.Stop()
	select {
	case m := <-s.receipts:
		res := rpc.SendResult{State: rpc.SendSent, ReceiptStage: m.Receipt, Reason: m.Reason}
		if m.Ack == req.Clip.WireID && (m.Receipt == rpc.ReceiptRemoteReceived || m.Receipt == rpc.ReceiptRemoteDiscarded) && res.Validate() == nil {
			return res, nil
		}
	case <-timer.C:
	case <-ctx.Done():
	case <-s.ctx.Done():
	}
	s.close()
	return rpc.SendResult{}, rpc.NewError(rpc.CodeUnavailable)
}

func (s *session) send(ctx context.Context, clip rpc.Clip, h plugin.SendHost) error {
	s.write.Lock()
	defer s.write.Unlock()
	grant, err := h.Authorize(ctx)
	if err != nil {
		return err
	}
	if writeFrame(s, message{Clip: &clip}) != nil {
		s.close()
		return rpc.NewError(rpc.CodeUnavailable)
	}
	for i, part := range clip.Parts {
		r, err := h.OpenPart(ctx, grant.GrantID, i)
		if err != nil {
			s.close()
			return err
		}
		_, err = io.CopyN(s, r, int64(part.Size))
		_ = r.Close()
		if err != nil {
			s.close()
			return rpc.NewError(rpc.CodeUnavailable)
		}
	}
	return nil
}
