package pushtest

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

func mac(key []byte, pieces ...[]byte) []byte {
	h := hmac.New(sha256.New, key)
	for _, p := range pieces {
		h.Write(p)
	}
	return h.Sum(nil)
}

func Decrypt(body []byte, key *ecdh.PrivateKey, auth []byte) ([]byte, error) {
	if len(body) < 86 || body[20] != 65 || uint64(len(body)-86) > uint64(binary.BigEndian.Uint32(body[16:20])) {
		return nil, errors.New("invalid push header")
	}
	pub, err := ecdh.P256().NewPublicKey(body[21:86])
	if err != nil {
		return nil, err
	}
	shared, err := key.ECDH(pub)
	if err != nil {
		return nil, err
	}
	return decryptRecord(body, key, pub, auth, shared)
}

func decryptRecord(body []byte, key *ecdh.PrivateKey, pub *ecdh.PublicKey, auth, shared []byte) ([]byte, error) {
	ikm := mac(mac(auth, shared), []byte("WebPush: info\x00"), key.PublicKey().Bytes(), pub.Bytes(), []byte{1})
	prk := mac(body[:16], ikm)
	block, err := aes.NewCipher(mac(prk, []byte("Content-Encoding: aes128gcm\x00\x01"))[:16])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, mac(prk, []byte("Content-Encoding: nonce\x00\x01"))[:12], body[86:], nil)
	if err != nil {
		return nil, err
	}
	plain = bytes.TrimRight(plain, "\x00")
	if len(plain) == 0 || plain[len(plain)-1] != 2 {
		return nil, errors.New("missing last-record delimiter")
	}
	return plain[:len(plain)-1], nil
}
