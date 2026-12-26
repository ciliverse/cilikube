package initialization

import "testing"

func TestLocalURL(t *testing.T) {
	cases := []struct {
		addr string
		want string
	}{
		{":8080", "http://127.0.0.1:8080"},
		{"127.0.0.1:18080", "http://127.0.0.1:18080"},
		{"0.0.0.0:8080", "http://127.0.0.1:8080"},
		{"192.168.1.8:8080", "http://192.168.1.8:8080"},
	}
	for _, tc := range cases {
		if got := localURL(tc.addr); got != tc.want {
			t.Fatalf("localURL(%q)=%q want %q", tc.addr, got, tc.want)
		}
	}
}

func TestNetworkURLLoopback(t *testing.T) {
	if got := networkURL("127.0.0.1:18080"); got != "loopback only" {
		t.Fatalf("networkURL=%q", got)
	}
	if got := networkURL(":8080"); got == "loopback only" || got == "" {
		t.Fatalf("networkURL=%q", got)
	}
}
