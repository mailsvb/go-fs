package smb

import (
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

// Bonjour is multicast DNS ([RFC 6762]) with the records of a service ([RFC
// 6763]). The responder answers for the one service, and leaves the name of
// the machine to whoever has it: it is reached by a name of its own.

const (
	bonjourService  = "_smb._tcp.local."
	bonjourServices = "_services._dns-sd._udp.local."
	// bonjourTTL is how long an answer is good for, in seconds.
	bonjourTTL = 120
	// cacheFlush marks a record that nobody else answers for.
	cacheFlush = 1 << 15
	// bonjourRescan is how often the networks are looked at anew.
	bonjourRescan = 30 * time.Second
)

var bonjourGroup = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}

// responder announces the server on the networks the machine is on.
type responder struct {
	log      *slog.Logger
	instance string
	host     string
	port     uint16
	// only is the address the server listens on, invalid when it is all.
	only netip.Addr

	mu     sync.Mutex
	links  map[string]*link
	closed bool
	stop   chan struct{}
	wg     sync.WaitGroup
}

// link is a network the server is announced on.
type link struct {
	conn     net.PacketConn
	name     string
	prefixes []netip.Prefix
	// answered is when an answer was last sent to everyone.
	answered time.Time
}

// announce makes the server known on the network by name.
func announce(name, address string, port int, log *slog.Logger) (*responder, error) {
	r := &responder{log: log, port: uint16(port), links: make(map[string]*link), stop: make(chan struct{})}
	if ip, err := netip.ParseAddr(address); err == nil && !ip.IsUnspecified() {
		if ip.IsLoopback() {
			return nil, errors.New("it listens on this computer only")
		}
		r.only = ip.Unmap()
	}
	// a label has room for 63 bytes
	label := strings.ToValidUTF8(name[:min(len(name), 63)], "")
	r.instance = escapeLabel(label) + "." + bonjourService
	machine, _ := os.Hostname()
	h := fnv.New32a()
	fmt.Fprintf(h, "%s %d", machine, port)
	r.host = fmt.Sprintf("go-fs-%08x.local.", h.Sum32())

	if err := r.scan(); err != nil {
		return nil, err
	}
	log.Info("smb announced on the network", "name", label, "port", port)
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.keep()
	}()
	return r, nil
}

// escapeLabel makes a name one label: a dot in it would make it two, and there
// is no way to write one in a name of dnsmessage.
func escapeLabel(name string) string {
	return strings.ReplaceAll(name, ".", "-")
}

// keep says that the server is there, and goes on doing so on networks that
// come up later.
func (r *responder) keep() {
	again := time.NewTimer(time.Second)
	defer again.Stop()
	ticker := time.NewTicker(bonjourRescan)
	defer ticker.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-again.C:
			// twice, since the first may be lost
			r.tellAll(bonjourTTL)
		case <-ticker.C:
			if err := r.scan(); err != nil {
				r.log.Debug("smb announcement cannot look at the networks", "error", err)
			}
		}
	}
}

// scan opens a socket for each network there is now, and closes those of the
// networks that are gone.
func (r *responder) scan() error {
	interfaces, err := net.Interfaces()
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	found := make(map[string]bool)
	var failure error
	for _, each := range interfaces {
		const wanted = net.FlagUp | net.FlagMulticast
		if each.Flags&wanted != wanted || each.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		prefixes := prefixesOf(each)
		if r.only.IsValid() && !holds(prefixes, r.only) || !hasIPv4(prefixes) {
			continue
		}
		key := fmt.Sprint(each.Index, prefixes)
		found[key] = true
		if r.links[key] != nil {
			continue
		}
		conn, err := net.ListenMulticastUDP("udp4", &each, bonjourGroup)
		if err != nil {
			failure = fmt.Errorf("%s: %w", each.Name, err)
			continue
		}
		// so that others on this computer hear it as well, and as the RFC has
		// it
		packets := ipv4.NewPacketConn(conn)
		_ = packets.SetMulticastLoopback(true)
		_ = packets.SetMulticastTTL(255)
		l := &link{conn: conn, name: each.Name, prefixes: prefixes}
		r.links[key] = l
		r.tell(l, bonjourTTL)
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			r.listen(l)
		}()
	}
	for key, l := range r.links {
		if !found[key] {
			_ = l.conn.Close()
			delete(r.links, key)
		}
	}
	if len(r.links) == 0 && failure != nil {
		return failure
	}
	return nil
}

func prefixesOf(each net.Interface) []netip.Prefix {
	addresses, err := each.Addrs()
	if err != nil {
		return nil
	}
	var prefixes []netip.Prefix
	for _, address := range addresses {
		if prefix, err := netip.ParsePrefix(address.String()); err == nil {
			prefixes = append(prefixes, prefix)
		}
	}
	return prefixes
}

func holds(prefixes []netip.Prefix, address netip.Addr) bool {
	for _, prefix := range prefixes {
		if prefix.Addr() == address {
			return true
		}
	}
	return false
}

func hasIPv4(prefixes []netip.Prefix) bool {
	for _, prefix := range prefixes {
		if prefix.Addr().Is4() {
			return true
		}
	}
	return false
}

func (l *link) near(address netip.Addr) bool {
	for _, prefix := range l.prefixes {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

// listen answers the questions that come in on a network.
func (r *responder) listen(l *link) {
	buf := make([]byte, 9000)
	for {
		n, from, err := l.conn.ReadFrom(buf)
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				r.log.Debug("smb announcement stopped on a network", "interface", l.name, "error", err)
			}
			return
		}
		sender, ok := from.(*net.UDPAddr)
		// every socket hears what comes in on any network, and the one of the
		// network it came in on answers
		if !ok || !l.near(sender.AddrPort().Addr().Unmap()) {
			continue
		}
		var query dnsmessage.Message
		if err := query.Unpack(buf[:n]); err != nil || query.Response || !r.asked(query) {
			continue
		}
		if sender.Port != bonjourGroup.Port {
			// a simple resolver, which hears only what is sent to it
			answer := r.records(l, 10, 0)
			answer.ID = query.ID
			answer.Questions = query.Questions
			if packed, err := answer.Pack(); err == nil {
				_, _ = l.conn.WriteTo(packed, sender)
			}
			continue
		}
		r.mu.Lock()
		if time.Since(l.answered) > 100*time.Millisecond {
			r.tell(l, bonjourTTL)
		}
		r.mu.Unlock()
	}
}

// asked reports whether a question is about the service, and one that the
// asker does not have the answer to already.
func (r *responder) asked(query dnsmessage.Message) bool {
	for _, answer := range query.Answers {
		if pointer, ok := answer.Body.(*dnsmessage.PTRResource); ok && strings.EqualFold(pointer.PTR.String(), r.instance) &&
			answer.Header.TTL > bonjourTTL/2 {
			return false
		}
	}
	for _, question := range query.Questions {
		for _, name := range []string{bonjourService, bonjourServices, r.instance, r.host} {
			if strings.EqualFold(question.Name.String(), name) {
				return true
			}
		}
	}
	return false
}

func (r *responder) tellAll(ttl uint32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range r.links {
		r.tell(l, ttl)
	}
}

// tell sends the records to everyone on a network, with the responder locked.
func (r *responder) tell(l *link, ttl uint32) {
	message := r.records(l, ttl, cacheFlush)
	packed, err := message.Pack()
	if err != nil {
		r.log.Debug("smb announcement cannot be written", "error", err)
		return
	}
	l.answered = time.Now()
	if _, err := l.conn.WriteTo(packed, bonjourGroup); err != nil {
		r.log.Debug("smb announcement not sent", "interface", l.name, "error", err)
	}
}

// records is everything there is to say: that there is a server, what it is
// called, and where it is.
func (r *responder) records(l *link, ttl uint32, flush dnsmessage.Class) dnsmessage.Message {
	name := func(s string) dnsmessage.Name { n, _ := dnsmessage.NewName(s); return n }
	record := func(owner string, class dnsmessage.Class, body dnsmessage.ResourceBody) dnsmessage.Resource {
		return dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: name(owner), Class: class, TTL: ttl}, Body: body}
	}
	own := dnsmessage.ClassINET | flush
	m := dnsmessage.Message{Header: dnsmessage.Header{Response: true, Authoritative: true}}
	m.Answers = []dnsmessage.Resource{
		record(bonjourService, dnsmessage.ClassINET, &dnsmessage.PTRResource{PTR: name(r.instance)}),
		record(bonjourServices, dnsmessage.ClassINET, &dnsmessage.PTRResource{PTR: name(bonjourService)}),
		record(r.instance, own, &dnsmessage.SRVResource{Port: r.port, Target: name(r.host)}),
		record(r.instance, own, &dnsmessage.TXTResource{TXT: []string{""}}),
	}
	for _, prefix := range l.prefixes {
		address := prefix.Addr()
		if r.only.IsValid() && address != r.only {
			continue
		}
		if address.Is4() {
			m.Answers = append(m.Answers, record(r.host, own, &dnsmessage.AResource{A: address.As4()}))
		} else {
			m.Answers = append(m.Answers, record(r.host, own, &dnsmessage.AAAAResource{AAAA: address.As16()}))
		}
	}
	return m
}

// close takes the announcement back.
func (r *responder) close() {
	r.tellAll(0)
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		close(r.stop)
		for _, l := range r.links {
			_ = l.conn.Close()
		}
	}
	r.mu.Unlock()
	r.wg.Wait()
}
