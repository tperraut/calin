package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"calin/internal/secret"
)

const (
	maxPlaintext = 4096 - 86 - 1 - 16
	cekInfo      = "Content-Encoding: aes128gcm\x00"
	nonceInfo    = "Content-Encoding: nonce\x00"
)

var (
	raw       = base64.RawURLEncoding.Strict()
	ErrP256dh = errors.New("p256dh must be a base64url uncompressed P-256 public key")
	ErrAuth   = errors.New("auth must be 16 bytes, base64url")
)

func decode(s string, browser bool) []byte {
	if browser {
		unpadded := strings.TrimRight(s, "=")
		if len(s)-len(unpadded) > (4-len(unpadded)%4)%4 {
			return nil
		}
		s = unpadded
	}
	if strings.ContainsAny(s, "\r\n") {
		return nil
	}
	v, err := raw.DecodeString(s)
	if err != nil {
		return nil
	}
	return v
}

type subscriberKeys struct {
	public *ecdh.PublicKey
	auth   secret.Secret
}

func (subscriberKeys) Format(f fmt.State, _ rune) { fmt.Fprint(f, "SubscriberKeys(REDACTED)") }
func subscriber(p, a string, browser bool) (subscriberKeys, error) {
	pub, err := ecdh.P256().NewPublicKey(decode(p, browser))
	if err != nil {
		return subscriberKeys{}, ErrP256dh
	}
	auth := decode(a, browser)
	if len(auth) != 16 {
		return subscriberKeys{}, ErrAuth
	}
	return subscriberKeys{pub, secret.New(string(auth))}, nil
}

func derive(key, salt []byte, info string, size int) []byte {
	b, err := hkdf.Key(sha256.New, key, salt, info, size)
	if err != nil {
		panic(err)
	}
	return b
}

func encrypt(plaintext []byte, k subscriberKeys) ([]byte, error) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	var salt [16]byte
	rand.Read(salt[:])
	return encryptWith(plaintext, k.public, []byte(k.auth.Reveal()), key, salt[:])
}

type PayloadTooLarge int

func (n PayloadTooLarge) Error() string {
	return fmt.Sprintf("the payload is %d bytes; at most %d fit in one push message", int(n), maxPlaintext)
}

func encryptWith(plain []byte, ua *ecdh.PublicKey, auth []byte, key *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(plain) > maxPlaintext {
		return nil, PayloadTooLarge(len(plain))
	}
	shared, err := key.ECDH(ua)
	if err != nil {
		return nil, err
	}
	pub := key.PublicKey().Bytes()
	ikm := derive(shared, auth, "WebPush: info\x00"+string(ua.Bytes())+string(pub), 32)
	block, err := aes.NewCipher(derive(ikm, salt, cekInfo, 16))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, 86+len(plain)+1+gcm.Overhead())
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, 4096)
	out = append(out, byte(len(pub)))
	out = append(out, pub...)
	return gcm.Seal(out, derive(ikm, salt, nonceInfo, 12), append(plain[:len(plain):len(plain)], 2), nil), nil
}
