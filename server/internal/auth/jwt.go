package auth

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"calin/internal/secret"
)

var (
	errMalformed = errors.New("it is not a well-formed signed token")
	errNoKeyID   = errors.New("it does not name its signing key")
	errSignature = errors.New("its signature does not verify")
	errIssuer    = errors.New("its issuer is not the configured provider")
	errAudience  = errors.New("its audience does not include this client")
	errParty     = errors.New("its authorized party is missing or is not this client")
	errExpiredID = errors.New("it has expired")
	errFuture    = errors.New("it was issued in the future")
	errNotYet    = errors.New("it is not valid yet")
	errNonce     = errors.New("its nonce is missing or belongs to another login")
	errSubject   = errors.New("its subject is missing or unusable")
	errEmail     = errors.New("its verified email is not a plausible address")
)

type unverified struct {
	alg, id, signed    string
	payload, signature []byte
}

func parseToken(text string) (unverified, error) {
	if len(text) > 65536 || strings.Count(text, ".") != 2 {
		return unverified{}, errMalformed
	}
	first, rest, _ := strings.Cut(text, ".")
	body, sig, _ := strings.Cut(rest, ".")
	h, err := parseHeader(first)
	if err != nil {
		return unverified{}, err
	}
	signature, se := decode64(sig)
	payload, pe := decode64(body)
	if se != nil || pe != nil {
		return unverified{}, errMalformed
	}
	return unverified{h.Alg, h.ID, text[:len(text)-len(sig)-1], payload, signature}, nil
}

type tokenHeader struct {
	Alg  string `json:"alg"`
	ID   string `json:"kid"`
	Crit any    `json:"crit"`
}

func parseHeader(first string) (tokenHeader, error) {
	var h tokenHeader
	b, err := decode64(first)
	if err != nil || parseObject(b, &h, "alg") != nil {
		return h, errMalformed
	}
	if !supported(h.Alg) {
		return h, fmt.Errorf(
			"it is signed with the unsupported algorithm \"%s\"",
			logSafe(h.Alg),
		)
	}
	if h.Crit != nil {
		return h, errMalformed
	}
	if !usableID(h.ID) {
		return h, errNoKeyID
	}
	return h, nil
}

func supported(alg string) bool { return alg == "RS256" || alg == "ES256" }

func (t unverified) verify(keys []verificationKey) error {
	found := false
	for _, k := range keys {
		if k.id == t.id {
			found = true
			if k.alg == t.alg && k.verifies(t.signed, t.signature) {
				return nil
			}
		}
	}
	if !found {
		return fmt.Errorf(
			"it names the signing key \"%s\", which the provider does not publish",
			logSafe(t.id),
		)
	}
	return errSignature
}

type audience []string

func (a *audience) UnmarshalJSON(data []byte) error {
	if data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*a = audience{s}
		return nil
	}
	return (*stringList)(a).UnmarshalJSON(data)
}

type rawClaims struct {
	Issuer    string   `json:"iss"`
	Subject   string   `json:"sub"`
	Audience  audience `json:"aud"`
	Exp       float64  `json:"exp"`
	Issued    float64  `json:"iat"`
	NotBefore *float64 `json:"nbf"`
	Nonce     *string  `json:"nonce"`
	Party     *string  `json:"azp"`
	Email     any      `json:"email"`
	Verified  any      `json:"email_verified"`
}

func validateClaims(data []byte, issuer, client string, nonce secret.Secret, now uint64) (Identity, error) {
	var r rawClaims
	if err := parseObject(data, &r, "iss", "sub", "aud", "exp", "iat"); err != nil {
		return Identity{}, fmt.Errorf("its claims cannot be read: %w", err)
	}
	if r.Issuer != issuer {
		return Identity{}, errIssuer
	}
	if err := r.checkAudience(client); err != nil {
		return Identity{}, err
	}
	if err := r.checkTimes(now); err != nil {
		return Identity{}, err
	}
	if r.Nonce == nil || !nonce.Equal(secret.New(*r.Nonce)) {
		return Identity{}, errNonce
	}
	return r.identity()
}

func (r rawClaims) checkAudience(client string) error {
	if !slices.Contains(r.Audience, client) {
		return errAudience
	}
	if r.Party != nil && *r.Party != client || r.Party == nil && len(r.Audience) > 1 {
		return errParty
	}
	return nil
}

func (r rawClaims) identity() (Identity, error) {
	if r.Subject == "" {
		return Identity{}, errSubject
	}
	if mail, ok := r.Email.(string); ok && r.Verified == true {
		id, err := Email(mail)
		if err != nil {
			return Identity{}, errEmail
		}
		return id, nil
	}
	id, err := Subject(r.Subject)
	if err != nil {
		return Identity{}, errSubject
	}
	return id, nil
}

func seconds(v float64) uint64 {
	if v >= math.MaxUint64 {
		return math.MaxUint64
	}
	return uint64(v)
}

func (r rawClaims) checkTimes(now uint64) error {
	soon := plus(now, 60)
	switch {
	case r.Exp < 0:
		return errors.New("its claims cannot be read: exp is not a time")
	case now >= plus(seconds(r.Exp), 60):
		return errExpiredID
	case r.Issued < 0:
		return errors.New("its claims cannot be read: iat is not a time")
	case seconds(r.Issued) > soon:
		return errFuture
	case r.NotBefore == nil:
		return nil
	case *r.NotBefore < 0:
		return errors.New("its claims cannot be read: nbf is not a time")
	case seconds(*r.NotBefore) > soon:
		return errNotYet
	}
	return nil
}
