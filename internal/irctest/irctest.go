// Package irctest は、テストで使う偽の IRC サーバ。仮想の時計(testing/synctest)の中で動く。
package irctest

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Server は、接続を受ける側。Dial を irc.Config に渡して使う。
type Server struct {
	tb    testing.TB
	conns chan *Conn

	mu     sync.Mutex
	refuse func(address string) bool
	silent bool
	dials  []Dial
}

// Dial は、接続を試みられた記録。
type Dial struct {
	Address string
	At      time.Time
}

// NewServer は、偽のサーバを作る。
func NewServer(tb testing.TB) *Server {
	return &Server{tb: tb, conns: make(chan *Conn, 100)}
}

// Refuse は、refuse が true を返す接続先への接続を拒否する。nil なら、すべて受け付ける。
func (s *Server) Refuse(refuse func(address string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuse = refuse
}

// KeepSilent は、PING に答えないようにする。
func (s *Server) KeepSilent() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.silent = true
}

func (s *Server) isSilent() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.silent
}

// Dials は、接続を試みられた記録を返す。
func (s *Server) Dials() []Dial {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.dials)
}

// Dial は、net.Dialer.DialContext の代わりに使う。
func (s *Server) Dial(_ context.Context, _, address string) (net.Conn, error) {
	s.mu.Lock()
	s.dials = append(s.dials, Dial{address, time.Now()})
	refused := s.refuse != nil && s.refuse(address)
	s.mu.Unlock()
	if refused {
		return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
	}
	client, server := net.Pipe()
	c := &Conn{Address: address, s: s, tb: s.tb, conn: server, lines: make(chan Line, 10000)}
	go c.read()
	s.conns <- c
	return client, nil
}

// Accept は、次の接続を待つ。
func (s *Server) Accept() *Conn {
	s.tb.Helper()
	select {
	case c := <-s.conns:
		return c
	case <-time.After(time.Hour):
		s.tb.Fatal("接続が来ない")
		return nil
	}
}

// Line は、webirc から届いた 1 行。
type Line struct {
	Text string
	At   time.Time
}

// Conn は、サーバから見た 1 つの接続。
type Conn struct {
	Address string

	s     *Server
	tb    testing.TB
	conn  net.Conn
	lines chan Line
}

func (c *Conn) read() {
	defer close(c.lines)
	r := bufio.NewReader(c.conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if token, ok := strings.CutPrefix(line, "PING "); ok && !c.s.isSilent() {
			fmt.Fprintf(c.conn, "PONG irc.test %s\r\n", token)
			continue
		}
		c.lines <- Line{line, time.Now()}
	}
}

// Next は、次の行を待つ。1 時間たっても届かなければ、テストを失敗させる。
func (c *Conn) Next() Line {
	c.tb.Helper()
	select {
	case line, ok := <-c.lines:
		if !ok {
			c.tb.Fatal("行を待っている間に切断された")
		}
		return line
	case <-time.After(time.Hour):
		c.tb.Fatal("行が届かない")
		return Line{}
	}
}

// Expect は、次に届く行が want と同じであることを確かめる。
func (c *Conn) Expect(want ...string) {
	c.tb.Helper()
	for _, w := range want {
		if got := c.Next().Text; got != w {
			c.tb.Fatalf("届いた行が違う\n got %q\nwant %q", got, w)
		}
	}
}

// Quiet は、d の間、何も届かないことを確かめる。
func (c *Conn) Quiet(d time.Duration) {
	c.tb.Helper()
	select {
	case line, ok := <-c.lines:
		if !ok {
			c.tb.Fatalf("%v の間に切断された", d)
		}
		c.tb.Fatalf("届かないはずの行が届いた: %q", line.Text)
	case <-time.After(d):
	}
}

// During は、d の間に届いた行を返す。
func (c *Conn) During(d time.Duration) []Line {
	end := time.After(d)
	var list []Line
	for {
		select {
		case line, ok := <-c.lines:
			if !ok {
				return list
			}
			list = append(list, line)
		case <-end:
			return list
		}
	}
}

// Closed は、webirc から切断されるのを待つ。それまでに届いた行を返す。
func (c *Conn) Closed() []Line {
	c.tb.Helper()
	var rest []Line
	for {
		select {
		case line, ok := <-c.lines:
			if !ok {
				return rest
			}
			rest = append(rest, line)
		case <-time.After(time.Hour):
			c.tb.Fatal("切断されない")
		}
	}
}

// Send は、行を送る。
func (c *Conn) Send(lines ...string) {
	c.tb.Helper()
	for _, line := range lines {
		if _, err := fmt.Fprintf(c.conn, "%s\r\n", line); err != nil {
			c.tb.Fatalf("%q を送れない: %v", line, err)
		}
	}
}

// Close は、サーバの側から切断する。
func (c *Conn) Close() { c.conn.Close() }

// Welcome は、名乗りを受け付けたときの行を送る。
func (c *Conn) Welcome(nick string) {
	c.tb.Helper()
	c.Send(
		":irc.test 001 "+nick+" :Welcome to the test network "+nick+"!~"+nick+"@client.test",
		":irc.test 005 "+nick+" CASEMAPPING=ascii PREFIX=(qaohv)~&@%+ CHANTYPES=#&+ CHANMODES=beI,k,l,imMnOPQRstVz NICKLEN=9 :are supported on this server",
		":irc.test 376 "+nick+" :End of MOTD command",
	)
}

// Login は、NICK と USER を受け取り、Welcome を返す。
func (c *Conn) Login(nick string) {
	c.tb.Helper()
	c.Expect("NICK " + nick)
	if got := c.Next().Text; !strings.HasPrefix(got, "USER ") {
		c.tb.Fatalf("USER ではない行が届いた: %q", got)
	}
	c.Welcome(nick)
}
