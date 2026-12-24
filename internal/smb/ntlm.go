package smb

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/rc4"
	"crypto/subtle"
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/md4" //lint:ignore SA1019 NTLM is defined with it
)

// The server side of NTLM ([MS-NLMP]), version 2 of it alone.

const ntlmSignature = "NTLMSSP\x00"

// The flags of an NTLM negotiation this server knows.
const (
	ntlmUnicode         = 0x00000001
	ntlmRequestTarget   = 0x00000004
	ntlmSign            = 0x00000010
	ntlmSeal            = 0x00000020
	ntlmNTLM            = 0x00000200
	ntlmAlwaysSign      = 0x00008000
	ntlmTargetServer    = 0x00020000
	ntlmExtendedSession = 0x00080000
	ntlmTargetInfo      = 0x00800000
	ntlmVersion         = 0x02000000
	ntlm128             = 0x20000000
	ntlmKeyExchange     = 0x40000000
	ntlm56              = 0x80000000

	ntlmAccepted = ntlmUnicode | ntlmSign | ntlmSeal | ntlmNTLM | ntlmAlwaysSign |
		ntlmExtendedSession | ntlmVersion | ntlm128 | ntlmKeyExchange | ntlm56
)

// The attributes of the target information.
const (
	avEOL         = 0
	avNbComputer  = 1
	avNbDomain    = 2
	avDNSComputer = 3
	avDNSDomain   = 4
	avFlags       = 6
	avTimestamp   = 7
)

var (
	errNTLMMessage = errors.New("malformed NTLM message")
	errNTLMLogin   = errors.New("wrong username or password")
)

// ntlmLogin is one login in progress.
type ntlmLogin struct {
	negotiate []byte
	challenge []byte
}

// ntlmSession is what a login that succeeded leaves.
type ntlmSession struct {
	user  string
	key   []byte
	flags uint32
}

// begin answers the first message of a client with a challenge.
func (l *ntlmLogin) begin(message []byte, server string) ([]byte, error) {
	if len(message) < 16 || string(message[:8]) != ntlmSignature || le.Uint32(message[8:]) != 1 {
		return nil, errNTLMMessage
	}
	asked := le.Uint32(message[12:])
	if asked&ntlmUnicode == 0 {
		return nil, errors.New("the client does not speak Unicode")
	}
	flags := asked&ntlmAccepted | ntlmRequestTarget | ntlmTargetServer | ntlmTargetInfo | ntlmNTLM

	var nonce [8]byte
	rand.Read(nonce[:])
	computer := netbiosName(server)
	name := encodeText(nil, computer)

	var info []byte
	pair := func(id uint16, value []byte) {
		info = u16(u16(info, id), uint16(len(value)))
		info = append(info, value...)
	}
	// a server that belongs to no domain is one of its own
	pair(avNbDomain, name)
	pair(avNbComputer, name)
	pair(avDNSDomain, nil)
	pair(avDNSComputer, encodeText(nil, server))
	// with the time in it, a client signs the three messages of the login
	pair(avTimestamp, u64(nil, filetime(time.Now())))
	pair(avEOL, nil)

	const fixed = 56
	b := append(make([]byte, 0, fixed+len(name)+len(info)), ntlmSignature...)
	b = u32(b, 2)
	b = u32(u16(u16(b, uint16(len(name))), uint16(len(name))), fixed)
	b = u32(b, flags)
	b = append(b, nonce[:]...)
	b = zeros(b, 8)
	b = u32(u16(u16(b, uint16(len(info))), uint16(len(info))), uint32(fixed+len(name)))
	b = append(b, 10, 0, 0, 0, 0, 0, 0, 15) // a version, which nothing reads
	b = append(append(b, name...), info...)

	l.negotiate = append([]byte(nil), message...)
	l.challenge = b
	return b, nil
}

// finish checks the answer of a client. password looks an account up by the
// name the client gave and returns the name it has in the configuration, or
// false when there is none; the answer is worked out either way, so that it
// takes as long.
func (l *ntlmLogin) finish(message []byte, password func(user string) (name, password string, ok bool)) (*ntlmSession, string, error) {
	if l.challenge == nil || len(message) < 64 || string(message[:8]) != ntlmSignature || le.Uint32(message[8:]) != 3 {
		return nil, "", errNTLMMessage
	}
	field := func(at int) ([]byte, bool) {
		return part(message, le.Uint32(message[at+4:]), uint32(le.Uint16(message[at:])))
	}
	response, ok1 := field(20)
	domain, ok2 := field(28)
	user, ok3 := field(36)
	sentKey, ok4 := field(52)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return nil, "", errNTLMMessage
	}
	username := decodeText(user)
	// a proof of 16 bytes, and what the client hashed: 28 bytes and the
	// target information. A response of 24 bytes is NTLM version 1
	if len(response) < 16+28+4 {
		return nil, username, errNTLMLogin
	}
	proof, blob := response[:16], response[16:]

	name, secret, known := password(username)
	hash := md4.New()
	hash.Write(encodeText(nil, secret))
	ntHash := hash.Sum(nil)

	var key []byte
	matched := 0
	// some clients work the answer out without the domain they send
	for _, realm := range [][]byte{domain, nil} {
		owner := hmacMD5(ntHash, encodeText(nil, strings.ToUpper(username)), realm)
		equal := subtle.ConstantTimeCompare(hmacMD5(owner, l.challenge[24:32], blob), proof)
		if equal == 1 && matched == 0 {
			matched = 1
			key = hmacMD5(owner, proof)
		}
	}
	if matched != 1 || !known || secret == "" {
		return nil, username, errNTLMLogin
	}

	flags := le.Uint32(message[60:]) & le.Uint32(l.challenge[20:])
	if flags&ntlmKeyExchange != 0 {
		if len(sentKey) != 16 {
			return nil, username, errNTLMMessage
		}
		stream, err := rc4.NewCipher(key)
		if err != nil {
			return nil, username, err
		}
		key = make([]byte, 16)
		stream.XORKeyStream(key, sentKey)
	}
	if signedLogin(blob[28:]) {
		if len(message) < 88 {
			return nil, username, errNTLMMessage
		}
		unsigned := append([]byte(nil), message...)
		clear(unsigned[72:88])
		if subtle.ConstantTimeCompare(hmacMD5(key, l.negotiate, l.challenge, unsigned), message[72:88]) != 1 {
			return nil, username, errors.New("the login was tampered with")
		}
	}
	return &ntlmSession{user: name, key: key, flags: flags}, username, nil
}

// signedLogin reports whether the target information of an answer says that
// the message carries a signature.
func signedLogin(info []byte) bool {
	for len(info) >= 4 {
		id, length := le.Uint16(info), int(le.Uint16(info[2:]))
		info = info[4:]
		if id == avEOL || length > len(info) {
			return false
		}
		if id == avFlags && length == 4 {
			return le.Uint32(info)&2 != 0
		}
		info = info[length:]
	}
	return false
}

// The signature of a list of mechanisms, by which both ends make sure that
// nobody took a better one out of it.
func (s *ntlmSession) mic(message []byte, fromClient bool) []byte {
	direction := "server-to-client"
	if fromClient {
		direction = "client-to-server"
	}
	signKey := md5Of(s.key, []byte("session key to "+direction+" signing key magic constant\x00"))
	sum := hmacMD5(signKey, make([]byte, 4), message)[:8]
	if s.flags&ntlmKeyExchange != 0 {
		sealed := s.key
		switch {
		case s.flags&ntlm128 != 0:
		case s.flags&ntlm56 != 0:
			sealed = sealed[:7]
		default:
			sealed = sealed[:5]
		}
		stream, err := rc4.NewCipher(md5Of(sealed, []byte("session key to "+direction+" sealing key magic constant\x00")))
		if err != nil {
			return nil
		}
		stream.XORKeyStream(sum, sum)
	}
	return append(append([]byte{1, 0, 0, 0}, sum...), 0, 0, 0, 0)
}

func hmacMD5(key []byte, parts ...[]byte) []byte {
	h := hmac.New(md5.New, key)
	for _, part := range parts {
		h.Write(part)
	}
	return h.Sum(nil)
}

func md5Of(parts ...[]byte) []byte {
	h := md5.New()
	for _, part := range parts {
		h.Write(part)
	}
	return h.Sum(nil)
}

// netbiosName is the name of a host in the form of NetBIOS: its first label,
// upper case, at most 15 characters.
func netbiosName(host string) string {
	host, _, _ = strings.Cut(host, ".")
	name := []rune(strings.ToUpper(host))
	return string(name[:min(len(name), 15)])
}
