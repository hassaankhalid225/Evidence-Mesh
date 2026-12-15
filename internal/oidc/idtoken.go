package oidc

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"time"
)

// Accepted ID token signature algorithms. Everything else is refused, including "none" and every
// HMAC algorithm (a public key must never be usable as an HMAC secret).
const (
	AlgRS256 = "RS256"
	AlgES256 = "ES256"
)

// MinRSABits is the smallest RSA modulus accepted for ID token signatures.
const MinRSABits = 2048

// maxIDTokenBytes bounds the compact serialisation before any decoding.
const maxIDTokenBytes = 64 << 10

// ErrInvalidIDToken wraps every ID token validation failure.
var ErrInvalidIDToken = errors.New("oidc: invalid ID token")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidIDToken, fmt.Sprintf(format, a...))
}

// Claims are the validated claims the server uses.
type Claims struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	IssuedAt      time.Time
	Expiry        time.Time
}

// jwk is one key from the JWKS: a usable public key, or the reason it was rejected.
type jwk struct {
	alg string // the only JWS alg this key may verify: RS256 for RSA, ES256 for EC P-256
	rsa *rsa.PublicKey
	ec  *ecdsa.PublicKey
	err error
}

type rawJWK struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

// parseJWK turns one JWK into a key. Keys for encryption are skipped (nil, nil); keys of other
// types or with weak parameters are returned with err set so the caller can say why.
func parseJWK(r rawJWK) *jwk {
	if r.Use != "" && r.Use != "sig" {
		return nil
	}
	switch r.Kty {
	case "RSA":
		k := &jwk{alg: AlgRS256}
		if r.Alg != "" && r.Alg != AlgRS256 {
			k.err = fmt.Errorf("RSA key declares alg %q; only RS256 is accepted", r.Alg)
			return k
		}
		n, err1 := b64(r.N)
		e, err2 := b64(r.E)
		if err1 != nil || err2 != nil || len(n) == 0 || len(e) == 0 || len(e) > 4 {
			k.err = errors.New("malformed RSA key")
			return k
		}
		exp := 0
		for _, c := range e { // at most 4 bytes, so it fits an int
			exp = exp<<8 | int(c)
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: exp}
		if pub.N.BitLen() < MinRSABits {
			k.err = fmt.Errorf("RSA key of %d bits is below the %d-bit minimum", pub.N.BitLen(), MinRSABits)
			return k
		}
		if pub.E < 3 || pub.E%2 == 0 {
			k.err = errors.New("RSA key has an invalid public exponent")
			return k
		}
		k.rsa = pub
		return k
	case "EC":
		k := &jwk{alg: AlgES256}
		if r.Crv != "P-256" || (r.Alg != "" && r.Alg != AlgES256) {
			k.err = fmt.Errorf("EC key on curve %q with alg %q; only P-256 with ES256 is accepted", r.Crv, r.Alg)
			return k
		}
		x, err1 := b64(r.X)
		y, err2 := b64(r.Y)
		if err1 != nil || err2 != nil || len(x) != 32 || len(y) != 32 {
			k.err = errors.New("malformed EC key")
			return k
		}
		// crypto/ecdh checks that the point is on the curve.
		if _, err := ecdh.P256().NewPublicKey(append(append([]byte{4}, x...), y...)); err != nil {
			k.err = errors.New("EC key is not a valid P-256 point")
			return k
		}
		k.ec = &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		return k
	default:
		return &jwk{err: fmt.Errorf("key type %q is not accepted", r.Kty)}
	}
}

func b64(s string) ([]byte, error) { return base64.RawURLEncoding.Strict().DecodeString(s) }

// fetchKeys loads the JWKS; the caller holds p.mu.
func (p *Provider) fetchKeys(ctx context.Context, jwksURI string) error {
	p.keysAt = p.cfg.Now()
	p.keysFetched++
	b, err := p.get(ctx, jwksURI)
	if err != nil {
		return fmt.Errorf("oidc: JWKS: %w", err)
	}
	var set struct {
		Keys []rawJWK `json:"keys"`
	}
	if err := json.Unmarshal(b, &set); err != nil {
		return fmt.Errorf("oidc: JWKS: malformed: %w", err)
	}
	keys := map[string]*jwk{}
	for _, r := range set.Keys {
		k := parseJWK(r)
		if k == nil {
			continue
		}
		if _, dup := keys[r.Kid]; dup {
			k = &jwk{err: fmt.Errorf("key ID %q appears more than once in the JWKS", r.Kid)}
		}
		keys[r.Kid] = k
	}
	p.keys = keys
	return nil
}

// JWKSFetches returns how many times the JWKS was fetched (for tests and diagnostics).
func (p *Provider) JWKSFetches() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.keysFetched
}

// key returns the key for kid, refetching the JWKS when kid is unknown and the last fetch is at
// least JWKSRefetchMinimum old. An empty kid is accepted only when the JWKS has exactly one key.
func (p *Provider) key(ctx context.Context, jwksURI, kid string) (*jwk, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.keys == nil {
		if err := p.fetchKeys(ctx, jwksURI); err != nil {
			return nil, err
		}
	}
	k, ok := lookupKey(p.keys, kid)
	if !ok && p.cfg.Now().Sub(p.keysAt) >= JWKSRefetchMinimum {
		if err := p.fetchKeys(ctx, jwksURI); err != nil {
			return nil, err
		}
		k, ok = lookupKey(p.keys, kid)
	}
	if !ok {
		if kid == "" {
			return nil, invalid("the header has no kid and the JWKS does not have exactly one key")
		}
		return nil, invalid("unknown key ID %q", kid)
	}
	if k.err != nil {
		return nil, invalid("key %q: %v", kid, k.err)
	}
	return k, nil
}

func lookupKey(keys map[string]*jwk, kid string) (*jwk, bool) {
	if kid == "" {
		if len(keys) != 1 {
			return nil, false
		}
		for _, k := range keys {
			return k, true
		}
	}
	k, ok := keys[kid]
	return k, ok
}

// audience is the aud claim: one string or an array of strings.
type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*a = audience{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return errors.New("aud is neither a string nor an array of strings")
	}
	*a = many
	return nil
}

type rawClaims struct {
	Iss           string       `json:"iss"`
	Sub           string       `json:"sub"`
	Aud           audience     `json:"aud"`
	Azp           string       `json:"azp"`
	Exp           *json.Number `json:"exp"`
	Iat           *json.Number `json:"iat"`
	Nonce         string       `json:"nonce"`
	Email         string       `json:"email"`
	EmailVerified any          `json:"email_verified"`
	Name          string       `json:"name"`
}

func numericDate(n *json.Number, name string) (time.Time, error) {
	if n == nil {
		return time.Time{}, invalid("%s is missing", name)
	}
	f, err := n.Float64()
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 1e11 {
		return time.Time{}, invalid("%s is not a valid NumericDate", name)
	}
	return time.Unix(int64(f), 0), nil
}

// VerifyIDToken validates a compact-serialised ID token per OpenID Connect Core 1.0 §3.1.3.7:
//   - header alg is RS256 or ES256 (never "none" or HS*), the header has no "crit", and the alg
//     matches the key: RSA keys of at least 2048 bits verify RS256 only, P-256 keys ES256 only;
//   - the signature verifies (crypto/rsa PKCS #1 v1.5 with SHA-256, or crypto/ecdsa with SHA-256
//     over the JWS signing input, signature as R||S);
//   - iss equals the configured issuer exactly; aud contains the client ID; with more than one
//     audience azp is required, and any azp must equal the client ID;
//   - exp is in the future and iat is not in the future, both with ClockSkew;
//   - sub is present, and nonce equals the one sent in the authorization request.
//
// email_verified counts as true only when it is the JSON boolean true.
func (p *Provider) VerifyIDToken(ctx context.Context, raw, nonce string) (*Claims, error) {
	if len(raw) > maxIDTokenBytes {
		return nil, invalid("token is larger than %d bytes", maxIDTokenBytes)
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return nil, invalid("not a JWS compact serialisation (%d parts)", len(parts))
	}
	hb, err := b64(parts[0])
	if err != nil {
		return nil, invalid("header is not base64url")
	}
	var hdr struct {
		Alg  string          `json:"alg"`
		Kid  string          `json:"kid"`
		Crit json.RawMessage `json:"crit"`
	}
	if err := json.Unmarshal(hb, &hdr); err != nil {
		return nil, invalid("header is not JSON")
	}
	if hdr.Alg != AlgRS256 && hdr.Alg != AlgES256 {
		return nil, invalid("alg %q is not accepted (RS256 or ES256 only)", hdr.Alg)
	}
	if hdr.Crit != nil {
		return nil, invalid("crit header parameters are not supported")
	}
	sig, err := b64(parts[2])
	if err != nil {
		return nil, invalid("signature is not base64url")
	}
	m, err := p.Discover(ctx)
	if err != nil {
		return nil, err
	}
	k, err := p.key(ctx, m.JWKSURI, hdr.Kid)
	if err != nil {
		return nil, err
	}
	if k.alg != hdr.Alg {
		return nil, invalid("header alg %s does not match the key (which verifies %s only)", hdr.Alg, k.alg)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	switch {
	case k.rsa != nil:
		if len(sig) != k.rsa.Size() {
			return nil, invalid("signature has the wrong length")
		}
		if err := rsa.VerifyPKCS1v15(k.rsa, crypto.SHA256, digest[:], sig); err != nil {
			return nil, invalid("signature does not verify")
		}
	default:
		if len(sig) != 64 {
			return nil, invalid("signature has the wrong length")
		}
		r, s := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
		if !ecdsa.Verify(k.ec, digest[:], r, s) {
			return nil, invalid("signature does not verify")
		}
	}
	// Only now, with a verified signature, are the claims parsed.
	pb, err := b64(parts[1])
	if err != nil {
		return nil, invalid("payload is not base64url")
	}
	var c rawClaims
	dec := json.NewDecoder(bytes.NewReader(pb))
	dec.UseNumber()
	if err := dec.Decode(&c); err != nil {
		return nil, invalid("payload is not a JSON object of the expected shape")
	}
	if c.Iss != p.cfg.Issuer {
		return nil, invalid("iss %q is not the configured issuer", c.Iss)
	}
	if c.Sub == "" {
		return nil, invalid("sub is missing")
	}
	if !contains(c.Aud, p.cfg.ClientID) {
		return nil, invalid("aud does not contain the client ID")
	}
	if len(c.Aud) > 1 && c.Azp == "" {
		return nil, invalid("aud has several audiences and azp is missing")
	}
	if c.Azp != "" && c.Azp != p.cfg.ClientID {
		return nil, invalid("azp is not the client ID")
	}
	exp, err := numericDate(c.Exp, "exp")
	if err != nil {
		return nil, err
	}
	iat, err := numericDate(c.Iat, "iat")
	if err != nil {
		return nil, err
	}
	now := p.cfg.Now()
	if !now.Before(exp.Add(ClockSkew)) {
		return nil, invalid("expired at %s", exp.UTC().Format(time.RFC3339))
	}
	if iat.After(now.Add(ClockSkew)) {
		return nil, invalid("issued in the future (%s)", iat.UTC().Format(time.RFC3339))
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(c.Nonce), []byte(nonce)) != 1 {
		return nil, invalid("nonce does not match")
	}
	verified, _ := c.EmailVerified.(bool)
	return &Claims{Subject: c.Sub, Email: c.Email, EmailVerified: verified, Name: c.Name, IssuedAt: iat, Expiry: exp}, nil
}
