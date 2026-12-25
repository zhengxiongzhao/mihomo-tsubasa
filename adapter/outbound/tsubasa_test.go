package outbound

import "testing"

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
