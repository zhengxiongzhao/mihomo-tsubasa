package outbound

import (
	"context"
	"errors"
	"fmt"
	"net"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	N "github.com/metacubex/mihomo/common/net"
	"github.com/metacubex/mihomo/component/dialer"
	C "github.com/metacubex/mihomo/constant"

	"github.com/AFK-in-RL/tsubasa/crypto"
	"github.com/AFK-in-RL/tsubasa/relay"
	"github.com/AFK-in-RL/tsubasa/sizing"
	"github.com/AFK-in-RL/tsubasa/subscribe"
)

type Tsubasa struct {
	*Base
	option   *TsubasaOption
	mu       sync.Mutex
	ctx      context.Context
	cancel   context.CancelFunc
	client   *relay.Client
	startErr error
}

type TsubasaOption struct {
	BasicOption
	Name       string `proxy:"name"`
	Server     string `proxy:"server,omitempty"`
	Port       int    `proxy:"port,omitempty"`
	Password   string `proxy:"password,omitempty"`
	URI        string `proxy:"uri,omitempty"`
	UDP        bool   `proxy:"udp,omitempty"`
	FEC        *bool  `proxy:"fec,omitempty"`
	Obfs       *bool  `proxy:"obfs,omitempty"`
	ObfsPrefix string `proxy:"obfs-prefix,omitempty"`
	Look       string `proxy:"look,omitempty"`
	LookName   string `proxy:"look-name,omitempty"`
	Paths      int    `proxy:"paths,omitempty"`
	Calibrate  *bool  `proxy:"calibrate,omitempty"`
	MaxRate    string `proxy:"max-rate,omitempty"`
	CC         bool   `proxy:"cc,omitempty"`
	Hop        string `proxy:"hop,omitempty"`
	Transport  string `proxy:"transport,omitempty"`
	BlockIPv6  bool   `proxy:"block-ipv6,omitempty"`

	maxRate int64         `proxy:"-"`
	hop     time.Duration `proxy:"-"`
}

type tsubasaNoopPacketIO struct {
	wake chan struct{}
}

// streamSendBufferFor / connWindowFor scale what a stream may hold ahead of its
// writer with the Go memory limit (0 = the stream layer's own 8 MB / 32 MB).
func streamSendBufferFor(limit int64) int {
	const own = 8 << 20
	if limit/32 >= own {
		return 0
	}
	return int(max(limit/32, 64<<10))
}

func connWindowFor(limit int64) uint64 {
	const own = 32 << 20
	if limit/4 >= own {
		return 0
	}
	return uint64(max(limit/4, 256<<10))
}

func (p *tsubasaNoopPacketIO) WakeRead() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *tsubasaNoopPacketIO) ReadPacket() ([]byte, error) {
	select {
	case <-p.wake:
		return nil, relay.ErrNoPacket
	case <-time.After(time.Second):
		return nil, relay.ErrNoPacket
	}
}

func (p *tsubasaNoopPacketIO) WritePacket([]byte) error { return nil }
func (p *tsubasaNoopPacketIO) Close() error             { return nil }

type tsubasaPacketConn struct {
	f      relay.DatagramFlow
	raddr  net.Addr
	closed sync.Once
}

func (c *tsubasaPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	b, err := c.f.ReadDatagram()
	if err != nil {
		return 0, nil, err
	}
	return copy(p, b), c.raddr, nil
}

func (c *tsubasaPacketConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	if err := c.f.SendDatagram(p); err != nil && !errors.Is(err, relay.ErrDatagramTooLarge) {
		return 0, err
	}
	return len(p), nil
}

func (c *tsubasaPacketConn) Close() error {
	var err error
	c.closed.Do(func() { err = c.f.Close() })
	return err
}

func (c *tsubasaPacketConn) LocalAddr() net.Addr                { return &net.UDPAddr{} }
func (c *tsubasaPacketConn) SetDeadline(t time.Time) error      { return c.f.SetReadDeadline(t) }
func (c *tsubasaPacketConn) SetReadDeadline(t time.Time) error  { return c.f.SetReadDeadline(t) }
func (c *tsubasaPacketConn) SetWriteDeadline(t time.Time) error { return nil }

func NewTsubasa(option TsubasaOption) (*Tsubasa, error) {
	if option.URI != "" {
		parsed, err := subscribe.ParseURI(option.URI)
		if err != nil {
			return nil, fmt.Errorf("invalid tsubasa uri: %w", err)
		}
		if option.Server == "" {
			host, portStr, splitErr := net.SplitHostPort(parsed.Server)
			if splitErr != nil {
				return nil, fmt.Errorf("invalid tsubasa server %q: %w", parsed.Server, splitErr)
			}
			option.Server = host
			if p, convErr := strconv.Atoi(portStr); convErr == nil {
				option.Port = p
			}
		}
		if option.Password == "" {
			option.Password = parsed.Password
		}
		if option.Obfs == nil && parsed.Obfs {
			obfs := true
			option.Obfs = &obfs
		}
		if option.ObfsPrefix == "" && parsed.ObfsPrefix != "" {
			option.ObfsPrefix = parsed.ObfsPrefix
		}
		if option.Look == "" && parsed.Look != "" {
			option.Look = parsed.Look
		}
		if option.LookName == "" && parsed.SNI != "" {
			option.LookName = parsed.SNI
		}
	}
	if option.Server == "" || option.Port <= 0 {
		return nil, errors.New("tsubasa: server and port are required")
	}
	if option.Password == "" {
		return nil, errors.New("tsubasa: password is required")
	}
	maxRate, err := relay.ParseRate(option.MaxRate)
	if err != nil {
		return nil, fmt.Errorf("tsubasa node %s: %w", option.Name, err)
	}
	option.maxRate = maxRate
	hop, err := relay.ParseHop(option.Hop)
	if err != nil {
		return nil, fmt.Errorf("tsubasa node %s: %w", option.Name, err)
	}
	option.hop = hop
	switch option.Transport {
	case "", "udp", "faketcp", "auto":
	default:
		return nil, fmt.Errorf("tsubasa node %s: invalid transport %q (want udp, faketcp, or auto)", option.Name, option.Transport)
	}
	addr := net.JoinHostPort(option.Server, strconv.Itoa(option.Port))
	return &Tsubasa{
		Base: NewBase(BaseOption{
			Name:         option.Name,
			Addr:         addr,
			Type:         C.Tsubasa,
			ProviderName: option.ProviderName,
			UDP:          option.UDP,
			Interface:    option.Interface,
			RoutingMark:  option.RoutingMark,
			Prefer:       option.IPVersion,
		}),
		option: &option,
	}, nil
}

func (t *Tsubasa) ensureClient(ctx context.Context) (*relay.Client, error) {
	t.mu.Lock()
	c := t.client
	if c == nil {
		udpAddr, err := net.ResolveUDPAddr("udp", t.addr)
		if err != nil {
			t.mu.Unlock()
			return nil, fmt.Errorf("resolve tsubasa server %s: %w", t.addr, err)
		}
		fecEnabled := true
		if t.option.FEC != nil {
			fecEnabled = *t.option.FEC
		}
		obfsEnabled := true
		if t.option.Obfs != nil {
			obfsEnabled = *t.option.Obfs
		}
		calibrate := true
		if t.option.Calibrate != nil {
			calibrate = *t.option.Calibrate
		}
		paths := t.option.Paths
		if paths <= 0 {
			paths = 1
		}
		obfsPrefix := t.option.ObfsPrefix
		if obfsPrefix == "" {
			obfsPrefix = "none"
		}
		cfg := relay.Config{
			PSK:        crypto.DerivePSK(t.option.Password),
			MaxWire:    1452,
			Policy:     sizing.Auto,
			Calibrate:  calibrate,
			FEC:        relay.FECConfig{Enabled: fecEnabled, MaxGen: 16, HARQ: true},
			Obfs:       obfsEnabled,
			ObfsPrefix: obfsPrefix,
			Look:       t.option.Look,
			LookName:   t.option.LookName,
			Reorder:    true,
			Paths:      paths,
			MaxRate:    t.option.maxRate,
			CC:         t.option.CC,
			Measure:    t.option.CC,
			Hop:        t.option.hop,
			Transport:  t.option.Transport,
			BlockIPv6:  t.option.BlockIPv6,
			// Hold less per stream where the process is told to keep within a memory limit (as yamabiko does).
			StreamSendBuffer: streamSendBufferFor(debug.SetMemoryLimit(-1)),
			ConnWindow:       connWindowFor(debug.SetMemoryLimit(-1)),
			// Bind the wire to the physical interface under TUN, or its own packets are routed back into the tunnel.
			Control: dialer.ICMPControl(udpAddr.AddrPort().Addr()),
		}
		c = relay.NewPacketClient(&tsubasaNoopPacketIO{wake: make(chan struct{}, 1)}, []*net.UDPAddr{udpAddr}, cfg, 15*time.Second)
		cctx, cancel := context.WithCancel(context.Background())
		t.startErr = nil
		go func() {
			if err := c.Start(cctx); err != nil && cctx.Err() == nil {
				t.mu.Lock()
				t.startErr = err
				t.mu.Unlock()
			}
		}()
		t.ctx = cctx
		t.cancel = cancel
		t.client = c
	}
	t.mu.Unlock()

	if c.StreamsAvailable() {
		return c, nil
	}
	waitCtx, waitCancel := context.WithTimeout(ctx, 20*time.Second)
	defer waitCancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for !c.StreamsAvailable() {
		t.mu.Lock()
		serr := t.startErr
		t.mu.Unlock()
		if serr != nil {
			return nil, fmt.Errorf("tsubasa client start failed: %w", serr)
		}
		select {
		case <-waitCtx.Done():
			return nil, fmt.Errorf("tsubasa handshake timeout to %s: %w", t.addr, waitCtx.Err())
		case <-ticker.C:
		}
	}
	return c, nil
}

func (t *Tsubasa) DialContext(ctx context.Context, metadata *C.Metadata) (C.Conn, error) {
	c, err := t.ensureClient(ctx)
	if err != nil {
		return nil, err
	}
	conn, err := c.OpenStream(metadata.RemoteAddress())
	if err != nil {
		return nil, fmt.Errorf("tsubasa open stream to %s: %w", metadata.RemoteAddress(), err)
	}
	return NewConn(conn, t), nil
}

func (t *Tsubasa) ListenPacketContext(ctx context.Context, metadata *C.Metadata) (C.PacketConn, error) {
	c, err := t.ensureClient(ctx)
	if err != nil {
		return nil, err
	}
	if !c.DatagramsAvailable() {
		return nil, errors.New("tsubasa server does not support datagrams")
	}
	// Fake-ip clears DstIP before dialing; ResolveUDP fills the real one back so the
	// reply address maps to the NAT table, otherwise UDP responses never reach the app.
	if err := t.ResolveUDP(ctx, metadata); err != nil {
		return nil, err
	}
	flow, err := c.OpenUDP(metadata.RemoteAddress())
	if err != nil {
		return nil, fmt.Errorf("tsubasa open udp to %s: %w", metadata.RemoteAddress(), err)
	}
	return NewPacketConn(N.NewThreadSafePacketConn(&tsubasaPacketConn{f: flow, raddr: metadata.UDPAddr()}), t), nil
}

func (t *Tsubasa) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cancel != nil {
		t.cancel()
	}
	if t.client != nil {
		t.client.Wait()
		t.client = nil
	}
	return nil
}
