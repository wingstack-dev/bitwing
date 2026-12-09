package sandboxproxy

import (
	"errors"
	"io"
	"net"
	"sync"
	"testing"
)

// socks5NoAcceptableMethods is what makes nc print "authentication method negotiation failed".
const socks5NoAcceptableMethods = 0xFF

const socks5NoAuthRequired = 0x00

// socks5Handler answers one probe connection. The handlers speak just enough of
// RFC 1928's method negotiation to answer either way; the real proxy's behavior
// past that point never reaches the probe.
type socks5Handler func(net.Conn)

func socks5RejectAuth(c net.Conn) {
	if !readMethodOffer(c) {
		return
	}
	_, _ = c.Write([]byte{0x05, socks5NoAcceptableMethods})
}

func socks5AcceptAuth(c net.Conn) {
	if !readMethodOffer(c) {
		return
	}
	if _, err := c.Write([]byte{0x05, socks5NoAuthRequired}); err != nil {
		return
	}
	// safety: the reply is all the probe can observe, so the variable-length
	// CONNECT request is drained only far enough to stay in step.
	buf := make([]byte, 512)
	if _, err := c.Read(buf); err != nil {
		return
	}
	_, _ = c.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
}

func readMethodOffer(c net.Conn) bool {
	head := make([]byte, 2)
	if _, err := io.ReadFull(c, head); err != nil {
		return false
	}
	if head[0] != 0x05 {
		return false
	}
	if n := int(head[1]); n > 0 {
		if _, err := io.ReadFull(c, make([]byte, n)); err != nil {
			return false
		}
	}
	return true
}

// startSocks5 closes the listener when the test ends.
func startSocks5(t *testing.T, handler socks5Handler) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var wg sync.WaitGroup
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				if !errors.Is(err, net.ErrClosed) {
					t.Logf("accept: %v", err)
				}
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer conn.Close()
				handler(conn)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	return ln.Addr().String()
}
