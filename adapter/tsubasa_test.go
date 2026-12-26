package adapter

import "testing"

func TestParseTsubasa(t *testing.T) {
	node := map[string]any{
		"name": "test", "type": "tsubasa", "server": "192.0.2.1", "port": 15300, "password": "test",
	}
	if _, err := ParseProxy(node); err != nil {
		t.Fatal(err)
	}
	node["max-rate"], node["hop"] = "100M", "15m"
	if _, err := ParseProxy(node); err != nil {
		t.Fatal(err)
	}
}
