package webserver

import (
	"bufio"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"
)

// tlsRecordHandshake is the first byte of every TLS ClientHello.
const tlsRecordHandshake = 0x16

// sniffListener splits one port between TLS and plain HTTP. Its own accept
// loop hands each new connection to a goroutine that peeks the first byte
// (bounded by sniffTimeout), so a slow client never holds up the next
// Accept. A TLS connection comes out as *tls.Conn, which net/http
// handshakes and marks with r.TLS; a plain one comes out as is, and the
// handler sees r.TLS == nil.
type sniffListener struct {
	ln        net.Listener
	plainOnly func() bool
	cfg       *tls.Config

	conns chan net.Conn
	errc  chan error
	done  chan struct{}
	once  sync.Once
}

func newSniffListener(ln net.Listener, plainOnly func() bool, cfg *tls.Config) *sniffListener {
	l := &sniffListener{
		ln: ln, plainOnly: plainOnly, cfg: cfg,
		conns: make(chan net.Conn),
		errc:  make(chan error, 1),
		done:  make(chan struct{}),
	}
	go l.loop()
	return l
}

func (l *sniffListener) loop() {
	for {
		c, err := l.ln.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			select {
			case l.errc <- err:
			case <-l.done:
			}
			return
		}
		go l.classify(c)
	}
}

func (l *sniffListener) classify(c net.Conn) {
	if l.plainOnly() {
		l.hand(c)
		return
	}
	_ = c.SetReadDeadline(time.Now().Add(sniffTimeout))
	br := bufio.NewReader(c)
	first, err := br.Peek(1)
	if err != nil {
		c.Close()
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	pc := &peekedConn{Conn: c, r: br}
	if first[0] == tlsRecordHandshake {
		l.hand(tls.Server(pc, l.cfg))
		return
	}
	l.hand(pc)
}

func (l *sniffListener) hand(c net.Conn) {
	select {
	case l.conns <- c:
	case <-l.done:
		c.Close()
	}
}

func (l *sniffListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case err := <-l.errc:
		return nil, err
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *sniffListener) Close() error {
	err := net.ErrClosed
	l.once.Do(func() {
		close(l.done)
		err = l.ln.Close()
	})
	return err
}

func (l *sniffListener) Addr() net.Addr { return l.ln.Addr() }

// peekedConn reads through the buffer that holds the sniffed byte.
type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekedConn) Read(p []byte) (int, error) { return c.r.Read(p) }
