package evidence

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"time"

	"github.com/digitorus/pkcs7"
	"github.com/digitorus/timestamp"
)

// Timestamper obtains an RFC 3161 timestamp token over a SHA-256 digest.
type Timestamper interface {
	// Timestamp returns the DER TimeStampToken (CMS SignedData) for digest.
	Timestamp(ctx context.Context, digest []byte) ([]byte, error)
	// Name identifies the TSA in manifests (e.g. its URL).
	Name() string
}

// HTTPTSA talks to an RFC 3161 Time-Stamp Authority over HTTP (RFC 3161 §3.4).
type HTTPTSA struct {
	URL    string
	Client *http.Client
}

// Name implements Timestamper.
func (t *HTTPTSA) Name() string { return t.URL }

// Timestamp implements Timestamper. The request asks for the TSA certificate to be included so the
// token is verifiable offline.
func (t *HTTPTSA) Timestamp(ctx context.Context, digest []byte) ([]byte, error) {
	req := timestamp.Request{HashAlgorithm: crypto.SHA256, HashedMessage: digest, Certificates: true}
	nonce, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	if err != nil {
		return nil, err
	}
	req.Nonce = nonce
	der, err := req.Marshal()
	if err != nil {
		return nil, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, t.URL, bytes.NewReader(der))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/timestamp-query")
	c := t.Client
	if c == nil {
		c = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := c.Do(hreq)
	if err != nil {
		return nil, fmt.Errorf("evidence: TSA request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("evidence: TSA HTTP %d", resp.StatusCode)
	}
	ts, err := timestamp.ParseResponse(body)
	if err != nil {
		return nil, fmt.Errorf("evidence: TSA response: %w", err)
	}
	if ts.Nonce == nil || ts.Nonce.Cmp(nonce) != 0 {
		return nil, errors.New("evidence: TSA nonce mismatch")
	}
	if !bytes.Equal(ts.HashedMessage, digest) {
		return nil, errors.New("evidence: TSA imprint mismatch")
	}
	return ts.RawToken, nil
}

// LocalTSA is an in-process RFC 3161 TSA with its own self-signed root, for offline development,
// tests and demos. Its tokens are structurally real RFC 3161 tokens, but they prove nothing about
// time to a third party: packs stamped by a LocalTSA are labelled "development timestamp" by the
// verifier unless the verifier is explicitly told to trust its root.
type LocalTSA struct {
	RootPEM []byte
	cert    *x509.Certificate
	key     *ecdsa.PrivateKey
	clock   func() time.Time
}

// NewLocalTSA creates a TSA whose root and signing certificate are generated now and are valid
// from one hour before now for 30 years.
func NewLocalTSA(clock func() time.Time) (*LocalTSA, error) {
	if clock == nil {
		clock = time.Now
	}
	now := clock()
	return NewLocalTSAValidBetween(clock, now.Add(-time.Hour), now.Add(30*365*24*time.Hour))
}

// NewLocalTSAValidBetween is NewLocalTSA with certificates valid from notBefore to notAfter. Tests
// of archive timestamp renewal (ADR-0022) use it to make a TSA certificate expire. The CMS
// signature of every token also carries the real signing time (pkcs7 adds time.Now()), and
// parsing a token checks that time against the certificate, so the window must include the
// real time of the test as well as the times the clock gives.
func NewLocalTSAValidBetween(clock func() time.Time, notBefore, notAfter time.Time) (*LocalTSA, error) {
	if clock == nil {
		clock = time.Now
	}
	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	root := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "EvidenceMesh DEVELOPMENT TSA Root (untrusted)"},
		NotBefore: notBefore, NotAfter: notAfter,
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, root, root, &rootKey.PublicKey, rootKey)
	if err != nil {
		return nil, err
	}
	rootCert, _ := x509.ParseCertificate(rootDER)
	tsaKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "EvidenceMesh DEVELOPMENT TSA (untrusted)"},
		NotBefore: notBefore, NotAfter: notAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageTimeStamping},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, rootCert, &tsaKey.PublicKey, rootKey)
	if err != nil {
		return nil, err
	}
	leafCert, _ := x509.ParseCertificate(leafDER)
	return &LocalTSA{
		RootPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootDER}),
		cert:    leafCert, key: tsaKey, clock: clock,
	}, nil
}

// Name implements Timestamper.
func (t *LocalTSA) Name() string { return "local-development-tsa" }

// Timestamp implements Timestamper.
func (t *LocalTSA) Timestamp(_ context.Context, digest []byte) ([]byte, error) {
	ts := timestamp.Timestamp{
		HashAlgorithm: crypto.SHA256, HashedMessage: digest, Time: t.clock().UTC(),
		Policy: []int{1, 3, 6, 1, 4, 1, 99999, 1}, AddTSACertificate: true,
	}
	resp, err := ts.CreateResponseWithOpts(t.cert, t.key, crypto.SHA256)
	if err != nil {
		return nil, err
	}
	parsed, err := timestamp.ParseResponse(resp)
	if err != nil {
		return nil, err
	}
	return parsed.RawToken, nil
}

// ServeHTTP answers RFC 3161 time-stamp requests over HTTP (RFC 3161 §3.4: a DER TimeStampReq in
// the body of a POST, a DER TimeStampResp back), echoing the request's nonce. It lets tests and
// local development exercise HTTPTSA, and so `emctl archive renew --tsa-url`, without calling a
// public TSA. Like every LocalTSA token, the answers prove nothing about time to a third party.
func (t *LocalTSA) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST a DER TimeStampReq", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		http.Error(w, "read request", http.StatusBadRequest)
		return
	}
	req, err := timestamp.ParseRequest(body)
	if err != nil || req.HashAlgorithm != crypto.SHA256 {
		http.Error(w, "want a DER TimeStampReq with a SHA-256 imprint", http.StatusBadRequest)
		return
	}
	ts := timestamp.Timestamp{
		HashAlgorithm: crypto.SHA256, HashedMessage: req.HashedMessage, Time: t.clock().UTC(), Nonce: req.Nonce,
		Policy: []int{1, 3, 6, 1, 4, 1, 99999, 1}, AddTSACertificate: req.Certificates,
	}
	resp, err := ts.CreateResponseWithOpts(t.cert, t.key, crypto.SHA256)
	if err != nil {
		http.Error(w, "sign", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/timestamp-reply")
	_, _ = w.Write(resp)
}

// TokenInfo is what verification learned from a timestamp token.
type TokenInfo struct {
	Time          time.Time `json:"time"`
	SignerSubject string    `json:"signerSubject"`
	SignerSHA256  string    `json:"signerSha256"` // fingerprint of the TSA signing certificate
	Trusted       bool      `json:"trusted"`      // chained to a supplied root
}

// VerifyToken checks an RFC 3161 token: CMS signature (by the embedded TSA certificate), message
// imprint equals SHA-256(data), and — if roots is non-nil — that the TSA certificate chains to a
// trusted root and is authorised for time-stamping.
func VerifyToken(token, data []byte, roots *x509.CertPool) (*TokenInfo, error) {
	ts, err := timestamp.Parse(token)
	if err != nil {
		return nil, fmt.Errorf("evidence: timestamp token: %w", err)
	}
	if len(ts.Certificates) == 0 {
		return nil, errors.New("evidence: timestamp token carries no TSA certificate; cannot verify offline")
	}
	if ts.HashAlgorithm != crypto.SHA256 {
		return nil, fmt.Errorf("evidence: timestamp uses %v, want SHA-256", ts.HashAlgorithm)
	}
	want := sha256.Sum256(data)
	if !bytes.Equal(ts.HashedMessage, want[:]) {
		return nil, errors.New("evidence: timestamp imprint does not match the signed data")
	}
	// The certificate we chain-check MUST be the one that actually signed the CMS structure
	// (identified by issuer+serial in SignerInfo), not merely any certificate in the bag.
	p7, err := pkcs7.Parse(token)
	if err != nil {
		return nil, fmt.Errorf("evidence: timestamp token: %w", err)
	}
	signer := p7.GetOnlySigner()
	if signer == nil {
		return nil, errors.New("evidence: timestamp token must have exactly one signer whose certificate is embedded")
	}
	if !hasTimeStampingEKU(signer) {
		return nil, errors.New("evidence: timestamp signer certificate lacks the time-stamping extended key usage")
	}
	fp := sha256.Sum256(signer.Raw)
	info := &TokenInfo{Time: ts.Time, SignerSubject: signer.Subject.String(), SignerSHA256: hex.EncodeToString(fp[:])}
	if roots != nil {
		inter := x509.NewCertPool()
		for _, c := range ts.Certificates {
			if !c.Equal(signer) {
				inter.AddCert(c)
			}
		}
		_, err := signer.Verify(x509.VerifyOptions{
			Roots: roots, Intermediates: inter, CurrentTime: ts.Time,
			KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageTimeStamping},
		})
		if err != nil {
			return info, fmt.Errorf("evidence: TSA certificate not trusted: %w", err)
		}
		info.Trusted = true
	}
	return info, nil
}

func hasTimeStampingEKU(c *x509.Certificate) bool {
	for _, u := range c.ExtKeyUsage {
		if u == x509.ExtKeyUsageTimeStamping {
			return true
		}
	}
	return false
}

// PoolFromPEM builds a cert pool from PEM bytes.
func PoolFromPEM(b []byte) (*x509.CertPool, error) {
	p := x509.NewCertPool()
	if !p.AppendCertsFromPEM(b) {
		return nil, errors.New("evidence: no certificates in PEM")
	}
	return p, nil
}
