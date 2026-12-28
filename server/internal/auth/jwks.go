package auth

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math/big"
	"slices"
)

type verificationKey struct {
	id, alg string
	rsa     *rsa.PublicKey
	ec      *ecdsa.PublicKey
}

type jwk struct {
	Type  string      `json:"kty"`
	ID    string      `json:"kid"`
	Alg   *string     `json:"alg"`
	Use   *string     `json:"use"`
	Ops   *stringList `json:"key_ops"`
	N     string      `json:"n"`
	E     string      `json:"e"`
	Curve string      `json:"crv"`
	X     string      `json:"x"`
	Y     string      `json:"y"`
}

type stringList []string

func (l *stringList) UnmarshalJSON(data []byte) error {
	var values []*string
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}
	for _, v := range values {
		if v == nil {
			return errors.New("invalid type: null, expected a string")
		}
		*l = append(*l, *v)
	}
	return nil
}

func parseKeys(data []byte) ([]verificationKey, error) {
	var set struct {
		Keys []jsontext.Value `json:"keys"`
	}
	if err := parseObject(data, &set, "keys"); err != nil {
		return nil, fmt.Errorf("the key set cannot be read: %w", err)
	}
	var keys []verificationKey
	for _, entry := range set.Keys[:min(64, len(set.Keys))] {
		var object map[string]jsontext.Value
		if entry.Kind() != '{' || json.Unmarshal(entry, &object, jsontext.AllowDuplicateNames(true)) != nil {
			continue
		}
		raw, err := json.Marshal(object)
		var v jwk
		if err != nil || json.Unmarshal(raw, &v) != nil {
			continue
		}
		if key, ok := v.usable(); ok {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

func usableID(id string) bool { return len(id) > 0 && len(id) <= 256 }

func (k jwk) rsaKey() (*rsa.PublicKey, bool) {
	n, ne := decode64(k.N)
	e, ee := decode64(k.E)
	modulus, exponent := new(big.Int).SetBytes(n), new(big.Int).SetBytes(e)
	size := (modulus.BitLen() + 7) / 8
	if ne != nil || ee != nil || size < 256 || size > 1024 || exponent.Sign() == 0 {
		return nil, false
	}
	if exponent.BitLen() > 31 {
		return nil, true
	}
	return &rsa.PublicKey{N: modulus, E: int(exponent.Int64())}, true
}

func (k jwk) ecKey() (*ecdsa.PublicKey, bool) {
	x, xe := decode64(k.X)
	y, ye := decode64(k.Y)
	if xe != nil || ye != nil || len(x) != 32 || len(y) != 32 {
		return nil, false
	}
	point := append(append([]byte{4}, x...), y...)
	pub, _ := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point)
	return pub, true
}

func (k jwk) forVerification() bool {
	return (k.Use == nil || *k.Use == "sig") && (k.Ops == nil || slices.Contains(*k.Ops, "verify"))
}

func (k jwk) usable() (verificationKey, bool) {
	if !usableID(k.ID) || !k.forVerification() {
		return verificationKey{}, false
	}
	key := verificationKey{id: k.ID}
	var ok bool
	switch {
	case k.Type == "RSA":
		key.alg = "RS256"
		key.rsa, ok = k.rsaKey()
	case k.Type == "EC" && k.Curve == "P-256":
		key.alg = "ES256"
		key.ec, ok = k.ecKey()
	default:
		return verificationKey{}, false
	}
	if k.Alg != nil && *k.Alg != key.alg {
		return verificationKey{}, false
	}
	return key, ok
}

func (k verificationKey) verifies(signed string, signature []byte) bool {
	h := sha256.Sum256([]byte(signed))
	if k.rsa != nil {
		return k.rsa.N.Bit(0) == 1 && k.rsa.E%2 == 1 &&
			rsa.VerifyPKCS1v15(k.rsa, crypto.SHA256, h[:], signature) == nil
	}
	if k.ec == nil || len(signature) != 64 {
		return false
	}
	return ecdsa.Verify(
		k.ec,
		h[:],
		new(big.Int).SetBytes(signature[:32]),
		new(big.Int).SetBytes(signature[32:]),
	)
}
