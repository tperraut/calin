package push

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"

	"calin/internal/proto"
	"calin/internal/secret"
	"calin/internal/text"
)

type VapidKeys struct {
	key       *ecdsa.PrivateKey
	public    string
	generated bool
}

func (k VapidKeys) PushKey() proto.PushKey     { return proto.PushKey{PublicKey: k.public} }
func (k VapidKeys) WasGenerated() bool         { return k.generated }
func (k VapidKeys) Format(f fmt.State, _ rune) { fmt.Fprintf(f, "VapidKeys(%s, REDACTED)", k.public) }

type keyFileJSON struct {
	Version uint32 `json:"version"`
	PKCS8   string `json:"pkcs8"`
	Public  string `json:"public_key"`
}

func (keyFileJSON) Format(f fmt.State, _ rune) { fmt.Fprint(f, "REDACTED") }
func pretty(v any) ([]byte, error) {
	b, err := json.Marshal(v, json.Deterministic(true), jsontext.WithIndent("  "))
	return append(b, '\n'), err
}

func LoadOrGenerate(path string) (*VapidKeys, error) {
	ioError := func(err error) error {
		return fmt.Errorf("cannot access the VAPID key file %s: %s", path, text.OSError(err))
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		keys, err := generate(path)
		if err != nil {
			return nil, ioError(err)
		}
		if keys != nil {
			return keys, err
		}
		data, err = os.ReadFile(path)
		if err != nil {
			return nil, ioError(err)
		}
	} else if err != nil {
		return nil, ioError(err)
	}
	if _, err = secret.Tighten(path); err != nil {
		return nil, ioError(err)
	}
	keys, err := parseKey(data)
	if err != nil {
		return nil, fmt.Errorf("the VAPID key file %s is corrupt (%s); restore it from a backup, or delete it to create a new key, after which every device must subscribe again", path, err)
	}
	return keys, nil
}

func generate(path string) (*VapidKeys, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	pub, err := key.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	file := keyFileJSON{1, raw.EncodeToString(der), raw.EncodeToString(pub)}
	b, err := pretty(file)
	if err != nil {
		return nil, err
	}
	ok, err := secret.CreateAtomically(path, b)
	if !ok {
		return nil, err
	}
	return &VapidKeys{key, file.Public, true}, nil
}

func parseKey(b []byte) (*VapidKeys, error) {
	var file keyFileJSON
	if json.Unmarshal(b, &file, json.RejectUnknownMembers(true)) != nil {
		return nil, errors.New("invalid JSON")
	}
	if file.Version != 1 {
		return nil, fmt.Errorf("unsupported version %d", file.Version)
	}
	der := decode(file.PKCS8, false)
	if der == nil {
		return nil, errors.New("the key is not base64url")
	}
	return parsePair(der, file.Public)
}

func parsePair(der []byte, public string) (*VapidKeys, error) {
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	k, ok := parsed.(*ecdsa.PrivateKey)
	if err != nil || !ok || k.Curve != elliptic.P256() {
		return nil, errors.New("not a P-256 key pair")
	}
	canonical, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil || !bytes.Equal(der, canonical) {
		return nil, errors.New("not a P-256 key pair: InconsistentComponents")
	}
	pub, err := k.PublicKey.Bytes()
	if err != nil || public != raw.EncodeToString(pub) {
		return nil, errors.New("the public key does not match the private key")
	}
	return &VapidKeys{k, public, false}, nil
}

func (k *VapidKeys) authorization(aud, subject string, now uint64) (string, error) {
	header := raw.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, err := json.Marshal(map[string]any{"aud": aud, "exp": now + min(math.MaxUint64-now, 12*3600), "sub": subject}, json.Deterministic(true))
	if err != nil {
		return "", err
	}
	input := header + "." + raw.EncodeToString(claims)
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, k.key, digest[:])
	if err != nil {
		return "", err
	}
	return "vapid t=" + input + "." + encodeSignature(r, s) + ", k=" + k.public, nil
}

func encodeSignature(r, s *big.Int) string {
	var sig [64]byte
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return raw.EncodeToString(sig[:])
}
