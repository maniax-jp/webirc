package title

import (
	"errors"
	"net"
	"net/netip"
	"syscall"
)

var errInside = errors.New("サーバの内部や LAN にはつながない")

// guarded は、名前からアドレスを調べ終えて、実際につなぐ直前に、相手を確かめる。
// 調べるたびに違うアドレスを返す名前を使っても、転送を使っても、この検査は避けられない。
func guarded(names *net.Resolver, allowed func(netip.AddrPort) bool) dialFunc {
	dialer := &net.Dialer{Resolver: names, Control: func(_, address string, _ syscall.RawConn) error {
		if to, err := netip.ParseAddrPort(address); err != nil || !allowed(to) {
			return errInside
		}
		return nil
	}}
	return dialer.DialContext
}

// reachable は、つないでよい相手かを返す。ポートも限る。同じサーバで動いているほかのサービスには、
// 公開された IP アドレスの側からも、内部のものとしてつながってしまうことがあるため。
func reachable(to netip.AddrPort) bool {
	return (to.Port() == 80 || to.Port() == 443) && public(to.Addr())
}

// IPv4 のうち、インターネットで使われない範囲。netip が見分けてくれるもの(LAN など)は除く。
var reserved4 = prefixes(
	"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
	"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
)

// IPv6 のうち、インターネットで使われる範囲と、その中の例外(IPv4 のアドレスを埋め込めるもの、例示用)。
var (
	global6   = netip.MustParsePrefix("2000::/3")
	reserved6 = prefixes("2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20")
)

func prefixes(list ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, p := range list {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}

// public は、インターネットで公開されているアドレスかを返す。
func public(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	reserved := reserved4
	if a.Is6() {
		if !global6.Contains(a) {
			return false
		}
		reserved = reserved6
	}
	for _, p := range reserved {
		if p.Contains(a) {
			return false
		}
	}
	return true
}
