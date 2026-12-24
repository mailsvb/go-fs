package smb

import (
	"bytes"
	"encoding/asn1"
	"errors"

	"golang.org/x/crypto/cryptobyte"
	cbasn1 "golang.org/x/crypto/cryptobyte/asn1"
)

// SPNEGO (RFC 4178) is what the messages of a login are wrapped in. NTLM is
// the one mechanism offered, and a client may also send its messages bare.

var (
	oidSPNEGO = asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 2}
	oidNTLM   = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 311, 2, 2, 10}

	errSPNEGO = errors.New("malformed login token")
)

const (
	spnegoAccepted   = 0
	spnegoIncomplete = 1
	spnegoRejected   = 2
)

func contextTag(n uint8) cbasn1.Tag { return cbasn1.Tag(n).ContextSpecific().Constructed() }

// spnegoOffer is the token of the answer to a negotiation, which names the
// mechanisms there are.
func spnegoOffer() []byte {
	var b cryptobyte.Builder
	b.AddASN1(cbasn1.Tag(0).Constructed()|0x40, func(b *cryptobyte.Builder) {
		b.AddASN1ObjectIdentifier(oidSPNEGO)
		b.AddASN1(contextTag(0), func(b *cryptobyte.Builder) {
			b.AddASN1(cbasn1.SEQUENCE, func(b *cryptobyte.Builder) {
				b.AddASN1(contextTag(0), func(b *cryptobyte.Builder) {
					b.AddASN1(cbasn1.SEQUENCE, func(b *cryptobyte.Builder) { b.AddASN1ObjectIdentifier(oidNTLM) })
				})
			})
		})
	})
	return b.BytesOrPanic()
}

// spnegoToken is what a client sent.
type spnegoToken struct {
	// mechanisms is the encoded list of those the client speaks, in its first
	// token, and ntlmFirst whether the token is for NTLM.
	mechanisms []byte
	ntlm       bool
	ntlmFirst  bool
	token      []byte
	mic        []byte
}

// parseSPNEGO reads a token of a client, either form of it.
func parseSPNEGO(data []byte) (spnegoToken, error) {
	input := cryptobyte.String(data)
	var out spnegoToken
	var body cryptobyte.String
	if input.PeekASN1Tag(contextTag(1)) {
		// NegTokenResp, every token after the first
		var response cryptobyte.String
		if !input.ReadASN1(&body, contextTag(1)) || !body.ReadASN1(&response, cbasn1.SEQUENCE) {
			return out, errSPNEGO
		}
		if !response.SkipOptionalASN1(contextTag(0)) || !response.SkipOptionalASN1(contextTag(1)) ||
			!readOctets(&response, 2, &out.token) || !readOctets(&response, 3, &out.mic) {
			return out, errSPNEGO
		}
		out.ntlm = true
		return out, nil
	}

	var oid asn1.ObjectIdentifier
	var choice, init, list cryptobyte.String
	if !input.ReadASN1(&body, cbasn1.Tag(0).Constructed()|0x40) || !body.ReadASN1ObjectIdentifier(&oid) ||
		!oid.Equal(oidSPNEGO) || !body.ReadASN1(&choice, contextTag(0)) || !choice.ReadASN1(&init, cbasn1.SEQUENCE) ||
		!init.ReadASN1(&list, contextTag(0)) {
		return out, errSPNEGO
	}
	out.mechanisms = append([]byte(nil), list...)
	var mechanisms cryptobyte.String
	if !list.ReadASN1(&mechanisms, cbasn1.SEQUENCE) {
		return out, errSPNEGO
	}
	for i := 0; !mechanisms.Empty(); i++ {
		var mechanism asn1.ObjectIdentifier
		if !mechanisms.ReadASN1ObjectIdentifier(&mechanism) {
			return out, errSPNEGO
		}
		if mechanism.Equal(oidNTLM) {
			out.ntlm = true
			out.ntlmFirst = out.ntlmFirst || i == 0
		}
	}
	if !init.SkipOptionalASN1(contextTag(1)) || !readOctets(&init, 2, &out.token) {
		return out, errSPNEGO
	}
	return out, nil
}

// readOctets reads an optional octet string with an explicit tag.
func readOctets(from *cryptobyte.String, tag uint8, out *[]byte) bool {
	var inner, octets cryptobyte.String
	var present bool
	if !from.ReadOptionalASN1(&inner, &present, contextTag(tag)) {
		return false
	}
	if !present {
		return true
	}
	if !inner.ReadASN1(&octets, cbasn1.OCTET_STRING) {
		return false
	}
	*out = octets
	return true
}

// spnegoAnswer is a token of the server: the state the login is in, the
// mechanism in the first of them, the message of NTLM and the signature of the
// mechanisms.
func spnegoAnswer(state int64, mechanism bool, token, mic []byte) []byte {
	var b cryptobyte.Builder
	b.AddASN1(contextTag(1), func(b *cryptobyte.Builder) {
		b.AddASN1(cbasn1.SEQUENCE, func(b *cryptobyte.Builder) {
			b.AddASN1(contextTag(0), func(b *cryptobyte.Builder) { b.AddASN1Enum(state) })
			if mechanism {
				b.AddASN1(contextTag(1), func(b *cryptobyte.Builder) { b.AddASN1ObjectIdentifier(oidNTLM) })
			}
			if token != nil {
				b.AddASN1(contextTag(2), func(b *cryptobyte.Builder) { b.AddASN1OctetString(token) })
			}
			if mic != nil {
				b.AddASN1(contextTag(3), func(b *cryptobyte.Builder) { b.AddASN1OctetString(mic) })
			}
		})
	})
	return b.BytesOrPanic()
}

// login is a login in progress, over the messages it takes.
type login struct {
	ntlm       ntlmLogin
	bare       bool
	mechanisms []byte
}

// step takes the next token of a client. It returns the token to answer with,
// and the session once the login has succeeded; user is the name the client
// gave, once it did.
func (l *login) step(data []byte, server string, password func(string) (string, string, bool)) (answer []byte, done *ntlmSession, user string, err error) {
	message := data
	var token spnegoToken
	if bytes.HasPrefix(data, []byte(ntlmSignature)) {
		l.bare = true
	} else {
		if token, err = parseSPNEGO(data); err != nil {
			return nil, nil, "", err
		}
		if !token.ntlm {
			return nil, nil, "", errors.New("the client does not offer NTLM")
		}
		if token.mechanisms != nil {
			l.mechanisms = token.mechanisms
			if !token.ntlmFirst || token.token == nil {
				// its message is for a mechanism there is not: name NTLM and
				// let it begin again
				return spnegoAnswer(spnegoIncomplete, true, nil, nil), nil, "", nil
			}
		}
		message = token.token
	}
	if len(message) < 12 {
		return nil, nil, "", errNTLMMessage
	}

	if le.Uint32(message[8:]) == 1 {
		challenge, err := l.ntlm.begin(message, server)
		if err != nil {
			return nil, nil, "", err
		}
		if l.bare {
			return challenge, nil, "", nil
		}
		return spnegoAnswer(spnegoIncomplete, true, challenge, nil), nil, "", nil
	}

	done, user, err = l.ntlm.finish(message, password)
	if err != nil {
		return nil, nil, user, err
	}
	if l.bare {
		return nil, done, user, nil
	}
	var mic []byte
	if token.mic != nil && l.mechanisms != nil {
		if !bytes.Equal(done.mic(l.mechanisms, true), token.mic) {
			return nil, nil, user, errors.New("the list of mechanisms was tampered with")
		}
		mic = done.mic(l.mechanisms, false)
	}
	return spnegoAnswer(spnegoAccepted, false, nil, mic), done, user, nil
}
