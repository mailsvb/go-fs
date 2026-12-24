package smb

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func unhex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The examples of RFC 4493, section 4.
func TestCMAC(t *testing.T) {
	message := unhex(t, "6bc1bee22e409f96e93d7e117393172aae2d8a571e03ac9c9eb76fac45af8e5130c81c46a35ce411e5fbc1191a0a52eff69f2445df4f9b17ad2b417be66c3710")
	s, err := newCMAC(unhex(t, "2b7e151628aed2a6abf7158809cf4f3c"))
	if err != nil {
		t.Fatal(err)
	}
	for length, want := range map[int]string{
		0:  "bb1d6929e95937287fa37d129b756746",
		16: "070a16b46b4d4144f79bdd9dd04a287c",
		40: "dfa66747de9ae63030ca32611497c827",
		64: "51f0bebf7e3b9d92fc49741779363cfe",
	} {
		for split := 0; split <= length; split++ {
			if got := s.sum(message[:split], message[split:length]); hex.EncodeToString(got[:]) != want {
				t.Fatalf("%d bytes split at %d: %x", length, split, got)
			}
		}
	}
}

// The example Microsoft published for the keys of SMB 3.0.
func TestDeriveKey(t *testing.T) {
	key := unhex(t, "7cd451825d0450d235424e44ba6e78cc")
	if got := deriveKey(key, "SMB2AESCMAC\x00", []byte("SmbSign\x00"), 128); hex.EncodeToString(got) != "0b7e9c5cac36c0f6ea9ab275298cedce" {
		t.Fatalf("%x", got)
	}
}

func TestCiphersOpenWhatTheySeal(t *testing.T) {
	for _, id := range preferredCiphers {
		a, err := newAEAD(id, bytes.Repeat([]byte{7}, keyBits(id)/8))
		if err != nil {
			t.Fatal(err)
		}
		nonce, extra := make([]byte, a.NonceSize()), []byte("header")
		for size := range 70 {
			plain := bytes.Repeat([]byte{byte(size)}, size)
			sealed := a.Seal(nil, nonce, plain, extra)
			got, err := a.Open(sealed[:0:len(sealed)], nonce, bytes.Clone(sealed), extra)
			if err != nil || !bytes.Equal(got, plain) {
				t.Fatalf("%s, %d bytes: %v", cipherName(id), size, err)
			}
			sealed = a.Seal(nil, nonce, plain, extra)
			sealed[size/2] ^= 1
			if _, err := a.Open(nil, nonce, sealed, extra); err == nil {
				t.Fatalf("%s opened what was changed", cipherName(id))
			}
		}
	}
}

// What the cryptography package of Python makes of the same input, since no
// published vector has a nonce of 11 and a tag of 16 bytes.
func TestCCM(t *testing.T) {
	from := func(first, count int) []byte {
		b := make([]byte, count)
		for i := range b {
			b[i] = byte(first + i)
		}
		return b
	}
	for size, want := range map[int]string{
		16: "180718fbb1c838c8e52c8b114d14f08e4707a07925a8179f9960e975f88af29e61af54d622381640fc1ca67a3d4f5e5d6d236eab571feaa86352f8",
		32: "73368ab83eb37469045910d78d09bbbc45bcb75116e2c053d272e3673eb0b3c0cf72bd44eb645b401891be0830e7e318640d5208ba24493881b17d",
	} {
		id := cipherAES128CCM
		if size == 32 {
			id = cipherAES256CCM
		}
		a, err := newAEAD(id, from(0, size))
		if err != nil {
			t.Fatal(err)
		}
		got := a.Seal(nil, from(16, 11), []byte("The quick brown fox jumps over the lazy dog"), []byte("header of twenty bytes"))
		if hex.EncodeToString(got) != want {
			t.Errorf("%d bit key: %x", 8*size, got)
		}
	}
}
