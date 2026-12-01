package gamenet

import (
	"net"
	"testing"
)

// These tests never bind a wildcard socket. A wildcard bind in a test binary makes Windows Firewall ask whether to allow it, and every go test run builds
// the binary in a new folder, so the answer never sticks.

func TestBindIPChoice(t *testing.T) {
	loop := net.IPv4(127, 0, 0, 1)
	named := net.IPv4(192, 0, 2, 7)
	for _, c := range []struct {
		name string
		in   net.IP
		want net.IP
	}{
		{"nil means every interface", nil, net.IPv4zero},
		{"empty means every interface", net.IP{}, net.IPv4zero},
		{"0.0.0.0 means every interface", net.IPv4zero, net.IPv4zero},
		{"4-byte 0.0.0.0 means every interface", net.IPv4zero.To4(), net.IPv4zero},
		{"[::] means every interface", net.IPv6unspecified, net.IPv4zero},
		{"loopback stays loopback", loop, loop},
		{"4-byte loopback stays loopback", loop.To4(), loop},
		{"an explicit address stays itself", named, named},
	} {
		got := bindIP(c.in)
		if !got.Equal(c.want) {
			t.Errorf("%s: bindIP(%v) = %v, want %v", c.name, c.in, got, c.want)
		}
	}
}

// With BindIP set to loopback every socket New opens, the game port included, is bound to 127.0.0.1 and none to a wildcard address.
func TestNewBindsTheGameSocketToBindIP(t *testing.T) {
	loop := net.IPv4(127, 0, 0, 1)
	t.Setenv("FH2MP_TUNNEL_PORT", itoa(freePort(t)))
	t.Setenv("FH2MP_CONTROL_PORT", "0")
	t.Setenv("FH2MP_UDP_AUTH", "off")
	s, err := New(Config{Port: 0, BindIP: loop})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // what Run does on its way out, minus the loop that was never started
		s.shutdown()
		s.udp.Close()
		if s.ctl != nil {
			s.ctl.Close()
		}
		if s.tl != nil {
			s.tl.Close()
		}
	})
	gameAddr := s.udp.LocalAddr().(*net.UDPAddr)
	if !gameAddr.IP.Equal(loop) || gameAddr.IP.IsUnspecified() {
		t.Errorf("the game socket is bound to %v, want 127.0.0.1", gameAddr.IP)
	}
	if gameAddr.Port == 0 {
		t.Error("the game socket has no port")
	}
	if s.tl == nil {
		t.Fatal("the tunnel listener was not opened although FH2MP_TUNNEL_PORT is set")
	}
	if tun := s.tl.Addr().(*net.TCPAddr); !tun.IP.Equal(loop) || tun.IP.IsUnspecified() {
		t.Errorf("the tunnel listener is bound to %v, want 127.0.0.1", tun.IP)
	}
	if s.ctl != nil {
		if ctl := s.ctl.LocalAddr().(*net.UDPAddr); !ctl.IP.Equal(loop) {
			t.Errorf("the control socket is bound to %v, want 127.0.0.1", ctl.IP)
		}
	}
}
