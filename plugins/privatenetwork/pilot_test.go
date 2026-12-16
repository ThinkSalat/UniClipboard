package privatenetwork

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

// TestPilot runs only with explicit test inputs. The private control channel
// replaces stdin on the second host. Neither Engine can use it for sync.
type pilot struct {
	t               *testing.T
	home, exe, role string
	addr            netip.AddrPort
	e               *engine.Engine
	op              api.OperationID
}

type reply struct {
	ID          string
	Ticket      string
	Fingerprint string
}

func (p *pilot) check(ok bool, stage string) {
	p.t.Helper()
	if !ok {
		p.t.Fatal(p.role, stage)
	}
}

// Substitute only the OS address visible inside the test child. Changing
// plugin configuration would revoke the binding by design.
type offlinePeer struct{ Peer }

func (p *offlinePeer) Init(ctx context.Context, h plugin.Host, cfg plugin.Config) error {
	if err := p.Peer.Init(ctx, h, cfg); err != nil {
		return err
	}
	p.local.endpoint = netip.AddrPort{}
	return nil
}

func TestOfflineChild(t *testing.T) {
	if os.Getenv("UNIC_PILOT_OFFLINE") != "1" {
		t.Skip("child process only")
	}
	if plugin.Serve(new(offlinePeer)) != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func (p *pilot) start(offline bool) reply {
	ctx := p.t.Context()
	cfg := engine.DefaultSettings()
	cfg.Sync.Introductions = false
	cfg.Sync.LanDirect.Enabled = false
	cfg.Sync.Relay.Enabled = false
	cfg.Sync.TransportPolicy = api.TransportPolicy{Enabled: true, P2P: true}
	cfg.RendezvousURL = "http://127.0.0.1:1"
	proc := &api.PluginProcess{Path: p.exe, Spec: new(Peer).Spec()}
	if offline {
		path, err := os.Executable()
		p.check(err == nil, "test executable")
		proc.Path = path
		proc.Env = []string{"UNIC_PILOT_OFFLINE=1"}
		proc.Args = []string{"-test.run=^TestOfflineChild$"}
	}
	exe, err := os.ReadFile(proc.Path)
	p.check(err == nil, "read executable")
	sum := sha256.Sum256(exe)
	proc.SHA256 = hex.EncodeToString(sum[:])
	instance := api.PluginInstance{Process: proc, Config: plugin.Config{"listen": p.addr.String()}}
	p.e, err = engine.New(ctx, engine.Options{DataDir: p.home, Settings: cfg, Plugins: []api.PluginInstance{instance}})
	if err != nil {
		p.t.Fatal(p.role, "engine init", err)
	}
	p.check(p.e.Start(ctx) == nil, "engine start")
	backends, err := p.e.ListSyncBackends(ctx)
	p.check(err == nil && len(backends) == 1 && backends[0].ID == ID && backends[0].Pairing, "private backend only")
	st, err := p.e.GetState(ctx)
	p.check(err == nil && !st.Settings.Value.Sync.Relay.Enabled && !st.Settings.Value.Sync.LanDirect.Enabled && !st.Settings.Value.Sync.Introductions, "isolation")
	if offline {
		_, err := p.e.ExportPairingTicketVia(ctx, ID)
		p.check(err != nil, "offline ticket refused")
	}
	return reply{ID: string(st.Self.ID)}
}

func sample(key string) (api.ContentInput, []byte) {
	data := []byte(key)
	mime := engine.MimeText
	if strings.HasPrefix(key, "png") {
		var b bytes.Buffer
		im := image.NewRGBA(image.Rect(0, 0, 4, 4))
		im.Set(1, 1, color.RGBA{R: key[len(key)-1], A: 255})
		if png.Encode(&b, im) != nil {
			panic("PNG fixture")
		}
		data = b.Bytes()
		mime = engine.MimePNG
	}
	if strings.HasPrefix(key, "file") {
		data = bytes.Repeat(data, 32768)
		return api.ContentInput{Files: []api.FileInput{{Name: "fixture.bin", Size: int64(len(data)), Reader: bytes.NewReader(data)}}}, data
	}
	return api.ContentInput{Representations: []api.RepresentationInput{{MIME: mime, Size: int64(len(data)), Reader: bytes.NewReader(data)}}}, data
}

func (p *pilot) run(action string, in reply) reply {
	ctx := p.t.Context()
	switch action {
	case "start", "offline":
		return p.start(action == "offline")
	case "stop":
		p.check(p.e.Close(ctx) == nil, "close")
		p.e = nil
	case "export":
		_, err := p.e.CreatePairingCodeVia(ctx, ID)
		p.check(err != nil, "public codes refused")
		tk, err := p.e.ExportPairingTicketVia(ctx, ID)
		p.check(err == nil && tk.Ticket != "", "export")
		return reply{Ticket: tk.Ticket}
	case "join", "replay":
		var err error
		p.op, err = p.e.JoinByTicket(ctx, api.JoinTicketRequest{RequestID: api.RequestID(action), Ticket: in.Ticket})
		p.check(err == nil, "submit ticket")
	case "pending", "approve", "connected", "revoke":
		d, err := p.e.GetDevice(ctx, in.ID)
		p.check(err == nil && len(d.Bindings) == 1 && d.Bindings[0].InstanceID == ID, "binding")
		b := d.Bindings[0]
		switch action {
		case "pending":
			p.check(d.Trust == api.DeviceTrustPending && b.State == api.BindingPending, "approval required")
			return reply{Fingerprint: d.Fingerprint}
		case "approve":
			_, err = p.e.ApproveDevice(ctx, api.ApproveDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision, ExpectedFingerprint: in.Fingerprint, Bindings: []api.BindingRequest{{ID: b.ID, ExpectedRevision: b.Revision}}})
			p.check(err == nil, "approve")
		case "connected":
			if b.Connection != api.Connected {
				p.t.Fatalf("%s connection %s (previously connected %t)", p.role, b.Connection, b.LastActiveMs > 0)
			}
		case "revoke":
			p.check(p.e.UnpairDevice(ctx, api.UnpairDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision}) == nil, "revoke")
		}
	case "joined", "rejected", "receipt":
		op, err := p.e.GetOperation(ctx, p.op)
		p.check(err == nil && op.Done(), "operation final")
		switch action {
		case "joined":
			p.check(op.Phase == api.PhaseSucceeded && op.Pairing != nil && op.Pairing.AwaitingLocalApproval && op.Pairing.AwaitingRemoteApproval, "pending join")
		case "rejected":
			p.check(op.Phase == api.PhaseFailed, "replayed ticket refused")
		case "receipt":
			p.check(len(op.Targets) == 1 && op.Targets[0].BackendID == ID && op.Targets[0].State == api.TargetSent && op.Targets[0].ReceiptStage == api.ReceiptStageRemoteReceived, "remote receipt")
		}
	case "send", "blocked":
		input, _ := sample(in.ID)
		h, err := p.e.ImportContent(ctx, input)
		p.check(err == nil, "import")
		res, err := p.e.CommitContent(ctx, api.CommitRequest{RequestID: api.RequestID(in.ID), LeaseID: h.LeaseID})
		_ = p.e.ReleaseContent(ctx, h.LeaseID)
		p.check(err == nil && res.Phase == api.SubmissionCommitted, "commit")
		if action == "blocked" {
			p.check(res.SyncDisposition != api.SyncQueued, "no fallback")
			break
		}
		p.check(res.SyncDisposition == api.SyncQueued && res.OperationID != "", "send queued")
		p.op = res.OperationID
	case "received":
		st, err := p.e.GetState(ctx)
		p.check(err == nil, "state")
		_, want := sample(in.ID)
		for _, item := range st.Received {
			h, err := p.e.RetainContent(ctx, item.Content.ID)
			p.check(err == nil && len(h.Content.Parts) == 1, "retain")
			r, err := p.e.ReadContent(ctx, h.LeaseID, h.Content.Parts[0].ID)
			p.check(err == nil, "read")
			got, err := io.ReadAll(r)
			_ = r.Close()
			_ = p.e.ReleaseContent(ctx, h.LeaseID)
			if err == nil && bytes.Equal(got, want) {
				return reply{}
			}
		}
		p.t.Fatal(p.role, "missing received content")
	default:
		p.t.Fatal("unknown action")
	}
	return reply{}
}

func newPilot(t *testing.T, role string, port uint16) *pilot {
	exe, err := filepath.Abs(os.Getenv("UNIC_PILOT_PLUGIN"))
	if err != nil {
		t.Fatal("plugin path")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("private profile path")
	}
	p := &pilot{t: t, home: home, exe: exe, role: role, addr: netip.AddrPortFrom(pilotIP(t), port)}
	t.Cleanup(func() {
		if p.e != nil {
			_ = p.e.Close(context.Background())
		}
	})
	return p
}

func pilotIP(t *testing.T) netip.Addr {
	ip, err := netip.ParseAddr(os.Getenv("UNIC_PILOT_IP"))
	if err != nil || !private(ip) || tunnel(ip) == 0 {
		t.Fatal("selected tunnel unavailable")
	}
	return ip
}

type command struct {
	Action string
	Input  reply
}

func TestPilot(t *testing.T) {
	role := os.Getenv("UNIC_PILOT_ROLE")
	if role == "" {
		t.Skip("explicit pilot only")
	}
	var conn net.Conn
	var a, b func(string, reply) reply
	if role != "local" {
		conn = control(t, role)
		defer func() { _ = conn.Close() }()
	}
	if role == "client" {
		p := newPilot(t, "B", 49183)
		for {
			var cmd command
			if readFrame(conn, &cmd) != nil {
				t.Fatal("control request")
			}
			if cmd.Action == "end" {
				return
			}
			if writeFrame(conn, p.run(cmd.Action, cmd.Input)) != nil {
				t.Fatal("control response")
			}
		}
	}
	a = newPilot(t, "A", 49182).run
	if role == "local" {
		b = newPilot(t, "B", 49183).run
	} else {
		b = func(action string, in reply) reply {
			var r reply
			if writeFrame(conn, command{action, in}) != nil || readFrame(conn, &r) != nil {
				t.Fatal("remote action", action)
			}
			return r
		}
	}
	var first, second, ticket reply
	var key string
	fmt.Println("ready")
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		step := strings.TrimSpace(input.Text())
		switch step {
		case "pair":
			first = a("start", reply{})
			second = b("start", reply{})
			ticket = a("export", reply{})
			b("join", ticket)
		case "review":
			b("joined", reply{})
			left := a("pending", second)
			right := b("pending", first)
			if left.Fingerprint == "" || left.Fingerprint != right.Fingerprint {
				t.Fatal("fingerprint mismatch")
			}
			first.Fingerprint = left.Fingerprint
			second.Fingerprint = right.Fingerprint
			a("blocked", reply{ID: "pending-a"})
			b("blocked", reply{ID: "pending-b"})
			b("replay", ticket)
		case "approve":
			b("rejected", reply{})
			a("approve", second)
			b("approve", first)
		case "restart", "offline", "restore":
			a("stop", reply{})
			b("stop", reply{})
			if step == "offline" {
				a("offline", reply{})
				b("offline", reply{})
			} else {
				a("start", reply{})
				b("start", reply{})
			}
		case "revoke":
			a("revoke", second)
		case "blocked":
			a("blocked", reply{ID: "blocked-a"})
			b("blocked", reply{ID: "blocked-b"})
		case "verify":
			a("receipt", reply{})
			b("receipt", reply{})
			a("received", reply{ID: key + "B"})
			b("received", reply{ID: key + "A"})
		case "end":
			if conn != nil {
				_ = writeFrame(conn, command{Action: "end"})
			}
			return
		default:
			if !strings.HasPrefix(step, "send ") {
				t.Fatal("unknown step")
			}
			key = strings.TrimPrefix(step, "send ")
			b("connected", first)
			a("connected", second)
			a("send", reply{ID: key + "A"})
			b("send", reply{ID: key + "B"})
		}
		fmt.Println("passed", strings.Fields(step)[0])
	}
	t.Fatal("incomplete pilot")
}

// One disposable test key, transferred privately outside the app, authenticates
// a single command stream. Tickets and responses never go to the terminal.
func control(t *testing.T, role string) net.Conn {
	cfg := os.Getenv("UNIC_PILOT_CONTROL")
	cert, err := loadKey(filepath.Join(cfg, "test.key"))
	if err != nil {
		t.Fatal("test key")
	}
	local := pilotIP(t)
	r := route{netip.AddrPortFrom(local, 49184), tunnel(local)}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	pin := fingerprint(cert.Leaf)
	var raw net.Conn
	var target netip.AddrPort
	if role == "server" {
		ln, e := r.listen(ctx)
		if e != nil {
			t.Fatal("control bind")
		}
		defer func() { _ = ln.Close() }()
		_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(4 * time.Minute))
		raw, err = ln.Accept()
	} else {
		data, e := os.ReadFile(filepath.Join(cfg, "target"))
		if e != nil {
			t.Fatal("control endpoint")
		}
		target, e = endpoint(strings.TrimSpace(string(data)))
		if e != nil {
			t.Fatal("control target")
		}
		raw, err = r.dial(ctx, target)
	}
	if err != nil || !r.check(raw, target) {
		t.Fatal("control connection")
	}
	_ = raw.SetDeadline(time.Now().Add(6 * time.Minute))
	serverPin := pin
	if role == "server" {
		serverPin = ""
	}
	conn := encrypted(raw, cert, serverPin)
	if conn.HandshakeContext(ctx) != nil || fingerprint(conn.ConnectionState().PeerCertificates[0]) != pin {
		t.Fatal("control TLS")
	}
	return conn
}
