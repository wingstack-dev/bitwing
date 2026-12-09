package config

import "testing"

func TestLoopbackOnly(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1:3201", true},
		{"localhost:3201", true},
		{"[::1]:3201", true},
		{"127.0.0.1", true},
		{":3201", false},
		{"0.0.0.0:3201", false},
		{"[::]:3201", false},
		{"192.168.1.10:3201", false},
		{"example.com:3201", false},
	}
	for _, c := range cases {
		if got := LoopbackOnly(c.addr); got != c.want {
			t.Errorf("LoopbackOnly(%q) = %v, want %v", c.addr, got, c.want)
		}
	}
}
