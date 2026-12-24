package smb

import (
	"slices"
	"strings"
)

// The list of shares is asked for by a remote procedure call ([MS-SRVS]) over
// the pipe srvsvc of the share IPC$. This is as much of DCE/RPC as that takes.

const (
	rpcRequest  = 0
	rpcResponse = 2
	rpcFault    = 3
	rpcBind     = 11
	rpcBindAck  = 12

	rpcFirst = 1
	rpcLast  = 2

	// rpcFragment is the longest part an answer is sent in.
	rpcFragment = 4280

	callShareEnum     = 15
	callShareGetInfo  = 16
	callServerGetInfo = 21

	errorAccessLevel = 124
	errorNoShare     = 2310
)

var (
	// the interface srvsvc, version 3.0, and NDR, version 2.0, as they are
	// in a bind
	interfaceSrvsvc = []byte{0xc8, 0x4f, 0x32, 0x4b, 0x70, 0x16, 0xd3, 0x01, 0x12, 0x78, 0x5a, 0x47, 0xbf, 0x6e, 0xe1, 0x88, 3, 0, 0, 0}
	syntaxNDR       = []byte{0x04, 0x5d, 0x88, 0x8a, 0xeb, 0x1c, 0xc9, 0x11, 0x9f, 0xe8, 0x08, 0x00, 0x2b, 0x10, 0x48, 0x60, 2, 0, 0, 0}
)

// pipe is srvsvc, open.
type pipe struct {
	bound bool
	// out are the answers that wait to be read, a fragment each.
	out [][]byte
}

func (r *request) createPipe(name string) (status, []byte) {
	name = strings.ToLower(strings.TrimPrefix(name, `\`))
	if name != "srvsvc" {
		return statusObjectNameNotFound, nil
	}
	o := &open{sess: r.sess, tree: r.tree, access: accessPipe, pipe: &pipe{}, id: r.sess.nextFile}
	r.sess.nextFile++
	r.sess.files[o.id] = o
	r.chain.file, r.chain.has = fileID{o.id, o.id}, true
	b := append(u16(nil, 89), 0, 0)
	b = u32(b, actionOpened)
	b = zeros(b, 32)
	b = u64(u64(b, 4096), 0)
	b = u32(u32(b, 0x80), 0)
	b = u64(u64(b, o.id), o.id)
	return statusSuccess, u64(b, 0)
}

// next takes up to room bytes of the answer that waits, and reports whether
// there is more of the same fragment.
func (p *pipe) next(room int) ([]byte, bool) {
	if len(p.out) == 0 {
		return nil, false
	}
	first := p.out[0]
	if len(first) > room {
		p.out[0] = first[room:]
		return first[:room], true
	}
	p.out = p.out[1:]
	return first, false
}

// call takes a message of the client. It returns false for one that is not
// whole.
func (p *pipe) call(r *request, message []byte) bool {
	if len(message) < 16 || message[0] != 5 || message[4] != 0x10 || int(le.Uint16(message[8:])) != len(message) || len(p.out) > 64 {
		return false
	}
	callID := le.Uint32(message[12:])
	switch message[2] {
	case rpcBind:
		ack, ok := p.bind(message[16:])
		if !ok {
			return false
		}
		p.out = append(p.out, rpcMessage(rpcBindAck, rpcFirst|rpcLast, callID, ack))
		return true
	case rpcRequest:
		if len(message) < 24 || !p.bound || message[3]&(rpcFirst|rpcLast) != rpcFirst|rpcLast {
			return false
		}
		stub := message[24:]
		context, operation := le.Uint16(message[20:]), le.Uint16(message[22:])
		var answer []byte
		switch operation {
		case callShareEnum:
			answer = shareEnum(stub, r.c.server.offered(r.sess.user))
		case callShareGetInfo:
			answer = shareGetInfo(stub, r.c.server.offered(r.sess.user))
		case callServerGetInfo:
			answer = serverGetInfo(stub, r.c.server.name)
		}
		if answer == nil {
			// no such operation, or one with a request that makes no sense
			fault := u16(u32(nil, 32), context)
			fault = u32(u32(append(fault, 0, 0), 0x1C010002), 0)
			p.out = append(p.out, rpcMessage(rpcFault, rpcFirst|rpcLast, callID, fault))
			return true
		}
		for first := true; first || len(answer) > 0; first = false {
			n := min(len(answer), rpcFragment-24)
			flags := byte(0)
			if first {
				flags |= rpcFirst
			}
			if n == len(answer) {
				flags |= rpcLast
			}
			body := append(u16(u32(nil, uint32(len(answer))), context), 0, 0)
			p.out = append(p.out, rpcMessage(rpcResponse, flags, callID, append(body, answer[:n]...)))
			answer = answer[n:]
		}
		return true
	}
	return false
}

func rpcMessage(kind, flags byte, callID uint32, body []byte) []byte {
	b := []byte{5, 0, kind, flags, 0x10, 0, 0, 0}
	b = u16(u16(b, uint16(16+len(body))), 0)
	return append(u32(b, callID), body...)
}

// bind agrees on what is spoken: srvsvc, in NDR.
func (p *pipe) bind(body []byte) ([]byte, bool) {
	if len(body) < 12 {
		return nil, false
	}
	count := int(body[8])
	rest := body[12:]
	const name = "\\PIPE\\srvsvc\x00"
	b := u32(u16(u16(nil, rpcFragment), rpcFragment), 1)
	b = append(u16(b, uint16(len(name))), name...)
	b = pad(b, 4)
	b = append(b, byte(count), 0, 0, 0)
	for range count {
		if len(rest) < 24 || len(rest) < 24+20*int(rest[2]) {
			return nil, false
		}
		transfers := int(rest[2])
		accepted := false
		for i := range transfers {
			accepted = accepted || slices.Equal(rest[24+20*i:44+20*i], syntaxNDR)
		}
		if accepted && slices.Equal(rest[4:24], interfaceSrvsvc) {
			p.bound = true
			b = append(u32(b, 0), syntaxNDR...)
		} else {
			// rejected, since the transfer syntax is not spoken
			b = zeros(u16(u16(b, 2), 2), 20)
		}
		rest = rest[24+20*transfers:]
	}
	return b, true
}

// shareEntry is a line of the list of shares.
type shareEntry struct {
	name, comment string
	kind          uint32
}

// offered are the shares an account sees, and IPC$, which is always there.
func (s *Server) offered(username string) []shareEntry {
	set := s.settings()
	user := set.users[strings.ToLower(username)]
	if user == nil {
		return nil
	}
	var entries []shareEntry
	for _, name := range set.visible(user) {
		if g := s.grant(username, name); g != nil {
			if _, err := g.root(); err == nil {
				entries = append(entries, shareEntry{name: name})
			}
		}
	}
	return append(entries, shareEntry{name: "IPC$", comment: "IPC Service", kind: 0x80000003})
}

// ndr reads the arguments of a call.
type ndr struct {
	data []byte
	at   int
	bad  bool
}

func (n *ndr) u32() uint32 {
	n.at = (n.at + 3) &^ 3
	if n.at+4 > len(n.data) {
		n.bad = true
		return 0
	}
	n.at += 4
	return le.Uint32(n.data[n.at-4:])
}

// text reads a string that ends with a zero.
func (n *ndr) text() string {
	n.u32()
	n.u32()
	count := uint64(n.u32())
	if n.bad || uint64(n.at)+2*count > uint64(len(n.data)) {
		n.bad = true
		return ""
	}
	n.at += 2 * int(count)
	return strings.TrimRight(decodeText(n.data[n.at-2*int(count):n.at]), "\x00")
}

// pointedText reads a string that may be missing.
func (n *ndr) pointedText() string {
	if n.u32() == 0 {
		return ""
	}
	return n.text()
}

func appendNDRText(b []byte, s string) []byte {
	text := encodeText(nil, s+"\x00")
	count := uint32(len(text) / 2)
	b = u32(u32(u32(b, count), 0), count)
	return pad(append(b, text...), 4)
}

const pointer = 0x00020000

func shareEnum(stub []byte, shares []shareEntry) []byte {
	args := ndr{data: stub}
	args.pointedText()
	level := args.u32()
	if args.bad {
		return nil
	}
	b := u32(u32(nil, level), level)
	if level > 1 {
		return u32(u32(u32(u32(b, 0), 0), 0), errorAccessLevel)
	}
	b = u32(b, pointer)
	b = u32(b, uint32(len(shares)))
	if len(shares) == 0 {
		b = u32(b, 0)
	} else {
		b = u32(b, pointer+4)
		b = u32(b, uint32(len(shares)))
	}
	for i, share := range shares {
		b = u32(b, uint32(pointer+8+8*i))
		if level == 1 {
			b = u32(u32(b, share.kind), uint32(pointer+12+8*i))
		}
	}
	for _, share := range shares {
		b = appendNDRText(b, share.name)
		if level == 1 {
			b = appendNDRText(b, share.comment)
		}
	}
	// how many there are, where to go on, and that all went well
	return u32(u32(u32(b, uint32(len(shares))), 0), 0)
}

func shareGetInfo(stub []byte, shares []shareEntry) []byte {
	args := ndr{data: stub}
	args.pointedText()
	name := args.text()
	level := args.u32()
	if args.bad {
		return nil
	}
	b := u32(nil, level)
	if level > 1 {
		return u32(u32(b, 0), errorAccessLevel)
	}
	at := slices.IndexFunc(shares, func(s shareEntry) bool { return strings.EqualFold(s.name, name) })
	if at < 0 {
		return u32(u32(b, 0), errorNoShare)
	}
	b = u32(u32(b, pointer), pointer+4)
	if level == 1 {
		b = u32(u32(b, shares[at].kind), pointer+8)
	}
	b = appendNDRText(b, shares[at].name)
	if level == 1 {
		b = appendNDRText(b, shares[at].comment)
	}
	return u32(b, 0)
}

func serverGetInfo(stub []byte, name string) []byte {
	args := ndr{data: stub}
	args.pointedText()
	level := args.u32()
	if args.bad {
		return nil
	}
	b := u32(nil, level)
	if level != 100 && level != 101 {
		return u32(u32(b, 0), errorAccessLevel)
	}
	b = u32(b, pointer)
	b = u32(u32(b, 500), pointer+4)
	if level == 101 {
		// version 10.0, a workstation and a server that is none of Windows
		b = u32(u32(u32(b, 10), 0), 0x00000803)
		b = u32(b, pointer+8)
	}
	b = appendNDRText(b, name)
	if level == 101 {
		b = appendNDRText(b, "go-fs")
	}
	return u32(b, 0)
}
