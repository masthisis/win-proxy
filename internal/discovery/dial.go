package discovery

import (
	"context"
	"net"
	"sync/atomic"
	"syscall"
	"time"
)

// dialFunc matches http.Transport.DialContext.
type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// boundDialer opens connections through one physical adapter, so probes do
// not enter this app's own TUN. When the OS refuses the binding the probe
// still goes out and unbound is set; the caller then scans less.
type boundDialer struct {
	net     Network
	unbound atomic.Bool
}

func (b *boundDialer) dial(timeout time.Duration) dialFunc {
	d := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: -1,
		Control: func(_, _ string, c syscall.RawConn) error {
			var bindErr error
			if err := c.Control(func(fd uintptr) { bindErr = bindToAdapter(fd, b.net) }); err != nil {
				return err
			}
			if bindErr != nil {
				b.unbound.Store(true)
			}
			return nil
		},
	}
	return d.DialContext
}
