package smb

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
)

// The ciphers of [MS-SMB2] 2.2.3.1.2.
const (
	cipherAES128CCM uint16 = 1
	cipherAES128GCM uint16 = 2
	cipherAES256CCM uint16 = 3
	cipherAES256GCM uint16 = 4
)

// preferredCiphers are the ciphers a client is given, the first it offers.
// GCM is several times as fast as CCM.
var preferredCiphers = []uint16{cipherAES128GCM, cipherAES256GCM, cipherAES128CCM, cipherAES256CCM}

func cipherName(id uint16) string {
	switch id {
	case cipherAES128CCM:
		return "AES-128-CCM"
	case cipherAES128GCM:
		return "AES-128-GCM"
	case cipherAES256CCM:
		return "AES-256-CCM"
	case cipherAES256GCM:
		return "AES-256-GCM"
	}
	return "none"
}

// newAEAD is the cipher id with key, which has to have the length keyBits
// says.
func newAEAD(id uint16, key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	switch id {
	case cipherAES128CCM, cipherAES256CCM:
		return ccm{block}, nil
	case cipherAES128GCM, cipherAES256GCM:
		return cipher.NewGCM(block)
	}
	return nil, errors.New("unknown cipher")
}

func keyBits(id uint16) int {
	if id == cipherAES256CCM || id == cipherAES256GCM {
		return 256
	}
	return 128
}

// deriveKey is the key derivation of [MS-SMB2] 3.1.4.2: SP 800-108 in counter
// mode with HMAC-SHA256, for a key of at most 256 bits. label and context
// carry their terminating zero themselves where they have one.
func deriveKey(key []byte, label string, context []byte, bits int) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte{0, 0, 0, 1})
	h.Write([]byte(label))
	h.Write([]byte{0})
	h.Write(context)
	h.Write(binary.BigEndian.AppendUint32(nil, uint32(bits)))
	return h.Sum(nil)[:bits/8]
}

// signer makes the 16 byte signature of a message.
type signer interface {
	sum(message ...[]byte) [16]byte
}

// hmacSigner signs as SMB 2 does.
type hmacSigner struct{ key []byte }

func (s hmacSigner) sum(message ...[]byte) (tag [16]byte) {
	h := hmac.New(sha256.New, s.key)
	for _, part := range message {
		h.Write(part)
	}
	copy(tag[:], h.Sum(nil))
	return tag
}

// cmacSigner signs as SMB 3 does, with AES-CMAC (RFC 4493).
type cmacSigner struct {
	block  cipher.Block
	k1, k2 [16]byte
}

func newCMAC(key []byte) (*cmacSigner, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	s := &cmacSigner{block: block}
	var l [16]byte
	block.Encrypt(l[:], l[:])
	s.k1 = double(l)
	s.k2 = double(s.k1)
	return s, nil
}

// double is the multiplication by x in GF(2^128) the subkeys are made with.
func double(in [16]byte) (out [16]byte) {
	var carry byte
	for i := 15; i >= 0; i-- {
		out[i] = in[i]<<1 | carry
		carry = in[i] >> 7
	}
	out[15] ^= carry * 0x87
	return out
}

func (s *cmacSigner) sum(message ...[]byte) (tag [16]byte) {
	mac := newCBCMAC(s.block)
	// the last block is kept back, since it is changed before it goes in
	var last [16]byte
	held := 0
	for _, part := range message {
		for len(part) > 0 {
			if held == 16 {
				mac.write(last[:])
				held = 0
			}
			if held == 0 && len(part) > 16 {
				n := (len(part) - 1) &^ 15
				mac.write(part[:n])
				part = part[n:]
			}
			n := copy(last[held:], part)
			held += n
			part = part[n:]
		}
	}
	if held == 16 {
		subtle.XORBytes(last[:], last[:], s.k1[:])
	} else {
		last[held] = 0x80
		clear(last[held+1:])
		subtle.XORBytes(last[:], last[:], s.k2[:])
	}
	mac.write(last[:])
	return mac.tag
}

// cbcMAC is the last block of the CBC encryption of what is written to it,
// whole blocks at a time. It goes through crypto/cipher, which encrypts many
// blocks in one call into the processor's AES.
type cbcMAC struct {
	mode    cipher.BlockMode
	tag     [16]byte
	scratch []byte
}

func newCBCMAC(block cipher.Block) *cbcMAC {
	return &cbcMAC{mode: cipher.NewCBCEncrypter(block, make([]byte, 16))}
}

func (m *cbcMAC) write(blocks []byte) {
	for len(blocks) > 0 {
		n := min(len(blocks), 4096)
		if len(m.scratch) < n {
			m.scratch = make([]byte, n)
		}
		m.mode.CryptBlocks(m.scratch[:n], blocks[:n])
		copy(m.tag[:], m.scratch[n-16:n])
		blocks = blocks[n:]
	}
}

// writePadded writes b followed by zeros up to a whole block.
func (m *cbcMAC) writePadded(b []byte) {
	whole := len(b) &^ 15
	m.write(b[:whole])
	if rest := b[whole:]; len(rest) > 0 {
		var last [16]byte
		copy(last[:], rest)
		m.write(last[:])
	}
}

// ccm is AES-CCM (RFC 3610) with the nonce of 11 bytes and the tag of 16 that
// SMB 3 uses, which leaves 4 bytes for the length of the message.
type ccm struct{ block cipher.Block }

const ccmNonce = 11

var errOpen = errors.New("message authentication failed")

func (c ccm) NonceSize() int { return ccmNonce }
func (c ccm) Overhead() int  { return 16 }

// tag is the tag over the plaintext, encrypted, and stream the key stream for
// the message itself.
func (c ccm) stream(nonce []byte) (cipher.Stream, [16]byte) {
	var counter, first [16]byte
	counter[0] = 3 // the length of the counter less one
	copy(counter[1:], nonce)
	stream := cipher.NewCTR(c.block, counter[:])
	stream.XORKeyStream(first[:], first[:])
	return stream, first
}

func (c ccm) mac(nonce, plaintext, additional []byte) [16]byte {
	mac := newCBCMAC(c.block)
	var b0 [16]byte
	b0[0] = 7<<3 | 3 // a tag of 16 bytes, a length of 4
	if len(additional) > 0 {
		b0[0] |= 1 << 6
	}
	copy(b0[1:], nonce)
	binary.BigEndian.PutUint32(b0[12:], uint32(len(plaintext)))
	mac.write(b0[:])
	if len(additional) > 0 {
		// the additional data of SMB is a header, far below the 65280 bytes
		// from which its length is written another way
		mac.writePadded(append(binary.BigEndian.AppendUint16(nil, uint16(len(additional))), additional...))
	}
	mac.writePadded(plaintext)
	return mac.tag
}

func (c ccm) Seal(dst, nonce, plaintext, additional []byte) []byte {
	tag := c.mac(nonce, plaintext, additional)
	stream, first := c.stream(nonce)
	subtle.XORBytes(tag[:], tag[:], first[:])
	start := len(dst)
	dst = append(dst, plaintext...)
	stream.XORKeyStream(dst[start:], dst[start:])
	return append(dst, tag[:]...)
}

func (c ccm) Open(dst, nonce, ciphertext, additional []byte) ([]byte, error) {
	if len(ciphertext) < 16 {
		return nil, errOpen
	}
	body, sent := ciphertext[:len(ciphertext)-16], ciphertext[len(ciphertext)-16:]
	stream, first := c.stream(nonce)
	start := len(dst)
	dst = append(dst, body...)
	stream.XORKeyStream(dst[start:], dst[start:])
	tag := c.mac(nonce, dst[start:], additional)
	subtle.XORBytes(tag[:], tag[:], first[:])
	if subtle.ConstantTimeCompare(tag[:], sent) != 1 {
		clear(dst[start:])
		return nil, errOpen
	}
	return dst, nil
}
