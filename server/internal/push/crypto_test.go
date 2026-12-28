package push

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"calin/internal/push/pushtest"
	"calin/internal/secret"
	"calin/internal/testkit"
)

func TestMain(m *testing.M) { testkit.Main(m) }
func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func equal[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	check(t, err)
	return string(b)
}

func write(t *testing.T, path, s string) { t.Helper(); check(t, os.WriteFile(path, []byte(s), 0600)) }
func private(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	check(t, err)
	equal(t, info.Mode().Perm(), os.FileMode(0600))
	_, err = os.Stat(path + ".tmp")
	equal(t, os.IsNotExist(err), true)
}

func un64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := raw.DecodeString(s)
	check(t, err)
	return b
}

const uaKey = "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"
const public = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
const authKey = "BTBZMqHH6r4Tts7J_aSIgg"

func decrypt(t *testing.T, b []byte) string {
	key, err := ecdh.P256().NewPrivateKey(un64(t, uaKey))
	check(t, err)
	p, err := pushtest.Decrypt(b, key, un64(t, authKey))
	check(t, err)
	return string(p)
}

func TestRFC8291AppendixA(t *testing.T) {
	const plain = "When I grow up, I want to be a watermelon"
	key, err := ecdh.P256().NewPrivateKey(un64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	check(t, err)
	as := key.PublicKey().Bytes()
	equal(t, raw.EncodeToString(as), "BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8")
	ua, err := ecdh.P256().NewPublicKey(un64(t, public))
	check(t, err)
	shared, err := key.ECDH(ua)
	check(t, err)
	equal(t, raw.EncodeToString(shared), "kyrL1jIIOHEzg3sM2ZWRHDRB62YACZhhSlknJ672kSs")
	salt := un64(t, "DGv6ra1nlYgDCS1FRnbzlw")
	ikm := derive(shared, un64(t, authKey), "WebPush: info\x00"+string(ua.Bytes())+string(as), 32)
	equal(t, raw.EncodeToString(ikm), "S4lYMb_L0FxCeq0WhDx813KgSYqU26kOyzWUdsXYyrg")
	equal(t, raw.EncodeToString(derive(ikm, salt, cekInfo, 16)), "oIhVW04MRdy2XN9CiKLxTg")
	equal(t, raw.EncodeToString(derive(ikm, salt, nonceInfo, 12)), "4h_95klXJ5E_qnoN")
	body, err := encryptWith([]byte(plain), ua, un64(t, authKey), key, salt)
	check(t, err)
	equal(t, len(body), 144)
	equal(t, raw.EncodeToString(body), "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN")
	equal(t, decrypt(t, body), plain)
}

func encryptTest(t *testing.T, plain string) []byte {
	t.Helper()
	k, err := subscriber(public, authKey, false)
	check(t, err)
	b, err := encrypt([]byte(plain), k)
	check(t, err)
	return b
}

func TestFreshEncryptions(t *testing.T) {
	const p = `{"hello":1}`
	a, b := encryptTest(t, p), encryptTest(t, p)
	equal(t, bytes.Equal(a[:16], b[:16]), false)
	equal(t, bytes.Equal(a[21:86], b[21:86]), false)
	equal(t, decrypt(t, a), p)
	equal(t, decrypt(t, b), p)
}

func TestLargestPlaintext(t *testing.T) {
	p := strings.Repeat("a", 3993)
	a := encryptTest(t, p)
	equal(t, len(a), 4096)
	equal(t, decrypt(t, a), p)
	k, err := subscriber(public, authKey, false)
	check(t, err)
	_, err = encrypt([]byte(p+"a"), k)
	equal(t, err != nil, true)
}

func TestPublicKeys(t *testing.T) {
	p := un64(t, public)
	off := bytes.Clone(p)
	off[64] ^= 1
	for _, b := range [][]byte{off, append([]byte{2}, p[1:]...), p[:64], make([]byte, 65), nil} {
		_, err := subscriber(raw.EncodeToString(b), authKey, false)
		equal(t, err, ErrP256dh)
	}
	k, err := subscriber(public, authKey, false)
	check(t, err)
	equal(t, fmt.Sprint(k), "SubscriberKeys(REDACTED)")
}

func TestAtomicReplace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	write(t, path, "old content")
	write(t, path+".tmp", "stale")
	check(t, secret.WriteAtomically(path, []byte("new")))
	private(t, path)
	equal(t, read(t, path), "new")
}

func TestCreateOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	ok, err := secret.CreateAtomically(path, []byte("first"))
	check(t, err)
	equal(t, ok, true)
	ok, err = secret.CreateAtomically(path, []byte("second"))
	check(t, err)
	equal(t, ok, false)
	private(t, path)
	equal(t, read(t, path), "first")
}

func TestTighten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	write(t, path, "x")
	check(t, os.Chmod(path, 0644))
	for _, want := range []bool{true, false} {
		ok, err := secret.Tighten(path)
		check(t, err)
		equal(t, ok, want)
		private(t, path)
	}
}

func keyFile(t *testing.T) (string, *VapidKeys) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "vapid.json")
	k, err := LoadOrGenerate(path)
	check(t, err)
	return path, k
}

func TestKeyCreatedOnce(t *testing.T) {
	path, k := keyFile(t)
	private(t, path)
	equal(t, k.WasGenerated(), true)
	equal(t, len(un64(t, k.PushKey().PublicKey)), 65)
	k2, err := LoadOrGenerate(path)
	check(t, err)
	equal(t, k2.WasGenerated(), false)
	equal(t, k2.PushKey(), k.PushKey())
}

func TestReadableKey(t *testing.T) {
	path, _ := keyFile(t)
	check(t, os.Chmod(path, 0644))
	_, err := LoadOrGenerate(path)
	check(t, err)
	private(t, path)
}

func TestCorruptKey(t *testing.T) {
	path, k := keyFile(t)
	good := read(t, path)
	var file keyFileJSON
	check(t, json.Unmarshal([]byte(good), &file))
	for _, bad := range []string{"", "not json", "{}", strings.Replace(good, "1,", "2,", 1), strings.ReplaceAll(good, k.PushKey().PublicKey, "C"), strings.ReplaceAll(good, file.PKCS8, file.PKCS8[:40]), strings.Replace(good, "{", `{"other":1,`, 1)} {
		write(t, path, bad)
		_, err := LoadOrGenerate(path)
		if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "corrupt") || strings.Contains(err.Error(), file.PKCS8) {
			t.Fatal("expected a safe corruption error naming the path")
		}
		equal(t, read(t, path), bad)
	}
}

func TestMissingKeyDirectory(t *testing.T) {
	_, err := LoadOrGenerate(filepath.Join(t.TempDir(), "missing", "key"))
	equal(t, err != nil, true)
}

func TestUnreadableKey(t *testing.T) {
	p := t.TempDir()
	_, err := LoadOrGenerate(p)
	equal(t, strings.Contains(err.Error(), p), true)
	fi, err := os.Stat(p)
	check(t, err)
	equal(t, fi.IsDir(), true)
}

const subject = "mailto:ops@example.com"

func verifyToken(t *testing.T, header, pub, aud string, exp uint64) {
	t.Helper()
	token, k, ok := strings.Cut(header, ", k=")
	equal(t, ok, true)
	equal(t, k, pub)
	equal(t, strings.HasPrefix(token, "vapid t="), true)
	parts := strings.Split(token[8:], ".")
	equal(t, len(parts), 3)
	equal(t, string(un64(t, parts[0])), `{"typ":"JWT","alg":"ES256"}`)
	equal(t, string(un64(t, parts[1])), fmt.Sprintf(`{"aud":%q,"exp":%d,"sub":%q}`, aud, exp, subject))
	sig := un64(t, parts[2])
	equal(t, len(sig), 64)
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), un64(t, k))
	check(t, err)
	r, s := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
	d := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	equal(t, ecdsa.Verify(key, d[:], r, s), true)
	equal(t, ecdsa.Verify(key, []byte("other"), r, s), false)
}

func TestES256(t *testing.T) {
	_, k := keyFile(t)
	const aud = "https://push.example.net"
	h, err := k.authorization(aud, subject, 1000)
	check(t, err)
	verifyToken(t, h, k.PushKey().PublicKey, aud, 44200)
}

func TestSignaturePadding(t *testing.T) {
	sig := un64(t, encodeSignature(big.NewInt(1), big.NewInt(2)))
	var want [64]byte
	want[31], want[63] = 1, 2
	equal(t, bytes.Equal(sig, want[:]), true)
}

func TestHidePrivateKey(t *testing.T) {
	path, k := keyFile(t)
	var f keyFileJSON
	check(t, json.Unmarshal([]byte(read(t, path)), &f))
	for _, v := range []any{k, *k, f} {
		s := fmt.Sprintf("%#v %v %x", v, v, v)
		equal(t, strings.Contains(s, f.PKCS8[len(f.PKCS8)-20:]), false)
		equal(t, strings.Contains(s, "REDACTED"), true)
	}
}

func TestRingPKCS8(t *testing.T) {
	prefix, err := hex.DecodeString("308187020100301306072a8648ce3d020106082a8648ce3d030107046d306b0201010420")
	check(t, err)
	mid, err := hex.DecodeString("a144034200")
	check(t, err)
	der := bytes.Join([][]byte{prefix, un64(t, uaKey), mid, un64(t, public)}, nil)
	path, k := keyFile(t)
	var file keyFileJSON
	check(t, json.Unmarshal([]byte(read(t, path)), &file))
	generated := un64(t, file.PKCS8)
	equal(t, bytes.Equal(generated[:36], prefix), true)
	equal(t, bytes.Equal(generated[68:73], mid), true)
	equal(t, raw.EncodeToString(generated[73:]), k.PushKey().PublicKey)
	for _, valid := range []bool{true, false} {
		b, err := pretty(keyFileJSON{1, raw.EncodeToString(der), public})
		check(t, err)
		write(t, path, string(b))
		keys, err := LoadOrGenerate(path)
		equal(t, err == nil, valid)
		if valid {
			equal(t, keys.PushKey().PublicKey, public)
		}
		der[len(der)-1] ^= 1
	}
}
