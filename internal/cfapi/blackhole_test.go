package cfapi

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
)

// blackholeProxy forwards in-memory connections until outage. Connections open
// at the outage stay open but silent, like a NAT reset behind a dropping
// firewall; new connections after restore are forwarded again. It is the
// net.Listener of the server behind it, and Dial is the client's side.
type blackholeProxy struct {
	accept chan net.Conn
	closed chan struct{}
	mu     sync.Mutex
	conns  []net.Conn
	epoch  int
	down   bool
}

func newBlackholeProxy(t *testing.T) *blackholeProxy {
	t.Helper()
	p := &blackholeProxy{accept: make(chan net.Conn), closed: make(chan struct{})}
	t.Cleanup(func() {
		_ = p.Close()
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, conn := range p.conns {
			_ = conn.Close()
		}
	})
	return p
}

func (p *blackholeProxy) pipeEnds() (net.Conn, net.Conn) {
	a, b := net.Pipe()
	p.mu.Lock()
	p.conns = append(p.conns, a, b)
	p.mu.Unlock()
	return a, b
}

func (p *blackholeProxy) Dial(context.Context, string, string) (net.Conn, error) {
	client, inbound := p.pipeEnds()
	p.mu.Lock()
	epoch, down := p.epoch, p.down
	p.mu.Unlock()
	if down {
		go func() { _, _ = io.Copy(io.Discard, inbound) }()
		return client, nil
	}
	upstream, served := p.pipeEnds()
	select {
	case p.accept <- served:
	case <-p.closed:
		return nil, net.ErrClosed
	}
	go p.pipe(upstream, inbound, epoch)
	go p.pipe(inbound, upstream, epoch)
	return client, nil
}

func (p *blackholeProxy) Accept() (net.Conn, error) {
	select {
	case conn := <-p.accept:
		return conn, nil
	case <-p.closed:
		return nil, net.ErrClosed
	}
}

// Close is called by both the server and the test cleanup.
func (p *blackholeProxy) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-p.closed:
	default:
		close(p.closed)
	}
	return nil
}

func (p *blackholeProxy) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 443} }

func (p *blackholeProxy) Outage() {
	p.mu.Lock()
	p.epoch++
	p.down = true
	p.mu.Unlock()
}

func (p *blackholeProxy) Restore() {
	p.mu.Lock()
	p.down = false
	p.mu.Unlock()
}

func (p *blackholeProxy) alive(epoch int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.epoch == epoch && !p.down
}

func (p *blackholeProxy) pipe(dst, src net.Conn, epoch int) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 && p.alive(epoch) {
			_, _ = dst.Write(buf[:n])
		}
		if err != nil {
			_ = dst.Close()
			return
		}
	}
}
