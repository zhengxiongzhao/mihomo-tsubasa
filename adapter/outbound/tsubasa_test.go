package outbound

import (
	"math"
	"testing"
	"time"
)

func TestNewTsubasa(t *testing.T) {
	p, err := NewTsubasa(TsubasaOption{
		Name:     "u1",
		Server:   "192.227.221.225",
		Port:     15300,
		Password: "secret",
	})
	if err != nil {
		t.Fatalf("NewTsubasa failed: %v", err)
	}
	if p.Addr() != "192.227.221.225:15300" {
		t.Fatalf("got addr %q, want 192.227.221.225:15300", p.Addr())
	}

	pURI, err := NewTsubasa(TsubasaOption{
		Name: "u1-uri",
		URI:  "tsubasa://secret@192.227.221.225:15300?obfs=tls#u1",
	})
	if err != nil {
		t.Fatalf("NewTsubasa with URI failed: %v", err)
	}
	if pURI.Addr() != "192.227.221.225:15300" || pURI.option.Password != "secret" || !*pURI.option.Obfs {
		t.Fatalf("unexpected parsed URI option: %+v", pURI.option)
	}

	if _, err := NewTsubasa(TsubasaOption{Name: "bad"}); err == nil {
		t.Fatal("expected error for missing server/port")
	}
}

func TestNewTsubasaTuning(t *testing.T) {
	p, err := NewTsubasa(TsubasaOption{
		Name: "tuned", Server: "192.0.2.1", Port: 15300, Password: "secret",
		MaxRate: "100M", CC: true, Hop: "15m", Transport: "faketcp", BlockIPv6: true,
	})
	if err != nil {
		t.Fatalf("NewTsubasa tuned failed: %v", err)
	}
	if p.option.maxRate != 100_000_000 || p.option.hop != 15*time.Minute || !p.option.CC || !p.option.BlockIPv6 {
		t.Fatalf("unexpected tuned option: %+v", p.option)
	}

	// "" and "0" are no rate bound; "0" hop means "never".
	p, err = NewTsubasa(TsubasaOption{Name: "d", Server: "192.0.2.1", Port: 1, Password: "x", MaxRate: "0", Hop: "0"})
	if err != nil || p.option.maxRate != 0 || p.option.hop != -1 {
		t.Fatalf("zero max-rate/hop: err=%v opt=%+v", err, p.option)
	}

	for name, opt := range map[string]TsubasaOption{
		"bad rate":      {Server: "192.0.2.1", Port: 1, Password: "x", MaxRate: "100"},
		"bad hop":       {Server: "192.0.2.1", Port: 1, Password: "x", Hop: "soon"},
		"bad transport": {Server: "192.0.2.1", Port: 1, Password: "x", Transport: "quic"},
	} {
		if _, err := NewTsubasa(opt); err == nil {
			t.Fatalf("%s: expected error", name)
		}
	}

	// Memory-limit scaling: an unlimited process leaves the stream layer's defaults.
	if streamSendBufferFor(math.MaxInt64) != 0 || connWindowFor(math.MaxInt64) != 0 {
		t.Fatal("unlimited process should keep library defaults")
	}
	// A tight limit floors at the least a configuration may set.
	if got := streamSendBufferFor(1 << 20); got != 64<<10 {
		t.Fatalf("streamSendBufferFor(1MiB) = %d, want %d", got, 64<<10)
	}
	if got := connWindowFor(1 << 20); got != 256<<10 {
		t.Fatalf("connWindowFor(1MiB) = %d, want %d", got, 256<<10)
	}
}
