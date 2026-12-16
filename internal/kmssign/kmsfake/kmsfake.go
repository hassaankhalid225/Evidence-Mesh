// Package kmsfake is a local contract fake of the two AWS KMS operations the EvidenceMesh signer
// uses, Sign and GetPublicKey, for tests only (there is no AWS account; STATUS "Next steps" 2).
// It is an httptest server that speaks the AWS JSON 1.1 protocol with a locally generated key,
// so the real AWS SDK client, request signing included, runs end to end against it.
//
// What the fake follows, and where it comes from (accessed 2026-12-16):
//
//   - Protocol: POST to "/", Content-Type application/x-amz-json-1.1, X-Amz-Target
//     {service}.{operation}; errors carry the error's shape name in a "__type" body field
//     (https://smithy.io/2.0/aws/protocols/aws-json-1_1-protocol.html). The service shape name
//     TrentService is the one the official SDK sends (aws-sdk-go-v2 service/kms v1.65.1,
//     api_client.go: awsjson.New11(schemas.TrentService)); no AWS documentation page states it.
//   - Request and response fields of Sign and GetPublicKey, blobs as base64 in JSON ("When you
//     use the HTTP API ... the value is Base64-encoded"), the key reference forms (key ID, key
//     ARN, alias name, alias ARN), ED25519_SHA_512 requiring MessageType RAW, the 1–4096-byte
//     message limit, and the operations' error names and HTTP status codes
//     (https://docs.aws.amazon.com/kms/latest/APIReference/API_Sign.html,
//     https://docs.aws.amazon.com/kms/latest/APIReference/API_GetPublicKey.html).
//   - ThrottlingException (HTTP 400) and AccessDeniedException (HTTP 403)
//     (https://docs.aws.amazon.com/kms/latest/APIReference/CommonErrors.html).
//
// Where AWS states no behaviour, the fake picks one and says so (UNVERIFIED): the error name for
// a DIGEST message with ED25519_SHA_512 and for a message over 4096 bytes (ValidationException),
// and the Ed25519 signature encoding (the 64-byte RFC 8032 form). The signer never relies on
// these: it sends only RAW messages of at most 4096 bytes and checks every signature locally.
package kmsfake

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/kms"
)

// Account, region and key identifiers of the fake key. They are invented, in the documented
// formats (API_Sign "KeyId" examples).
const (
	Region   = "eu-west-2"
	Account  = "111122223333"
	KeyUUID  = "1234abcd-12ab-34cd-56ef-1234567890ab"
	AliasRef = "alias/evidencemesh-test-signing"
)

// Dummy credentials for clients of the fake. They are not AWS credentials. Tests check that the
// secret never appears in a request, an error or a recorded header.
const (
	TestAccessKeyID     = "AKIDEXAMPLEEMTEST"
	TestSecretAccessKey = "em-test-secret-never-logged-0123456789"
)

// KeyARN is the fake key's ARN; AliasARN the ARN of its alias.
var (
	KeyARN   = "arn:aws:kms:" + Region + ":" + Account + ":key/" + KeyUUID
	AliasARN = "arn:aws:kms:" + Region + ":" + Account + ":" + AliasRef
)

// APIError is an error the fake answers with.
type APIError struct {
	Type    string // the "__type" value, the error's shape name
	Status  int    // HTTP status code
	Message string
}

// Documented KMS errors (status codes from API_Sign, API_GetPublicKey and CommonErrors).
var (
	ErrThrottling    = APIError{"ThrottlingException", http.StatusBadRequest, "You have exceeded the rate at which you may call KMS. Reduce the frequency of your calls."}
	ErrAccessDenied  = APIError{"AccessDeniedException", http.StatusForbidden, "not authorized to perform kms:Sign"}
	ErrNotFound      = APIError{"NotFoundException", http.StatusBadRequest, "key does not exist"}
	ErrDisabled      = APIError{"DisabledException", http.StatusBadRequest, "key is disabled"}
	ErrInvalidState  = APIError{"KMSInvalidStateException", http.StatusBadRequest, "key is pending deletion"}
	ErrInternal      = APIError{"KMSInternalException", http.StatusInternalServerError, "internal error"}
	ErrInvalidUsage  = APIError{"InvalidKeyUsageException", http.StatusBadRequest, "signing algorithm is not compatible with the key"}
	errValidation    = APIError{"ValidationException", http.StatusBadRequest, ""} // UNVERIFIED name, see package doc
	errUnknownOp     = APIError{"UnknownOperationException", http.StatusNotFound, "unknown operation"}
	errIncompleteSig = APIError{"IncompleteSignature", http.StatusForbidden, "request is not signed with AWS Signature Version 4"}
)

// Request is what the fake recorded of one request.
type Request struct {
	Operation        string // "Sign" or "GetPublicKey"
	KeyID            string
	MessageType      string
	SigningAlgorithm string
	MessageLen       int
	Authorization    string // the Authorization header (SigV4; names the access key ID, never the secret)
	Body             string // the raw JSON body
}

// Fake is a running contract fake. Change its behaviour with the Set… methods; read what it
// received with Requests.
type Fake struct {
	URL string

	mu        sync.Mutex
	priv      ed25519.PrivateKey // the key that signs
	pubDER    []byte             // the public key GetPublicKey reports (SPKI DER)
	keySpec   string
	algs      []string
	fault     func(op string, n int) *APIError
	mutateSig func([]byte) []byte
	respAlg   string
	respKeyID string
	delay     time.Duration
	calls     map[string]int
	requests  []Request
}

// New starts a fake with a fresh Ed25519 key (ECC_NIST_EDWARDS25519, SIGN_VERIFY). It is closed
// when the test ends.
func New(t testing.TB) *Fake {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &Fake{calls: map[string]int{}}
	f.SetKey(t, priv)
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

// Client is an AWS SDK KMS client for the fake, with the dummy credentials and the SDK's
// default retryer. (The production client, kmssign.NewClient, reads the standard credential
// chain and bounds retries; its own tests cover that.)
func (f *Fake) Client() *kms.Client {
	return kms.New(kms.Options{
		Region:       Region,
		BaseEndpoint: aws.String(f.URL),
		Credentials:  credentials.NewStaticCredentialsProvider(TestAccessKeyID, TestSecretAccessKey, ""),
	})
}

// SetKey makes priv the fake KMS key: it signs with it and GetPublicKey reports its public key,
// as an Ed25519 KMS key. Used to simulate a different key behind the same alias.
func (f *Fake) SetKey(t testing.TB, priv ed25519.PrivateKey) {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(priv.Public())
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.priv, f.pubDER = priv, der
	f.keySpec = "ECC_NIST_EDWARDS25519"
	f.algs = []string{"ED25519_SHA_512", "ED25519_PH_SHA_512"}
}

// Public is the public key of the key the fake signs with.
func (f *Fake) Public() ed25519.PublicKey {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.priv.Public().(ed25519.PublicKey)
}

// SetP256 turns the fake key into an ECC_NIST_P256 key (ECDSA_SHA_256 only), the key spec the
// signer must refuse.
func (f *Fake) SetP256(t testing.TB) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pubDER, f.keySpec, f.algs = der, "ECC_NIST_P256", []string{"ECDSA_SHA_256"}
}

// SetReported overrides what GetPublicKey reports: key spec, signing algorithms and the public
// key DER (nil leaves a field unchanged).
func (f *Fake) SetReported(keySpec string, algs []string, pubDER []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if keySpec != "" {
		f.keySpec = keySpec
	}
	if algs != nil {
		f.algs = algs
	}
	if pubDER != nil {
		f.pubDER = pubDER
	}
}

// SetFault makes request n (1-based, counted per operation) of op fail with the returned error;
// nil answers normally.
func (f *Fake) SetFault(fn func(op string, n int) *APIError) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fault = fn
}

// SetSignResponse tampers with successful Sign responses: mutate changes the signature bytes;
// alg and keyID, when not empty, replace the SigningAlgorithm and KeyId fields.
func (f *Fake) SetSignResponse(mutate func([]byte) []byte, alg, keyID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mutateSig, f.respAlg, f.respKeyID = mutate, alg, keyID
}

// SetDelay delays every answer by d.
func (f *Fake) SetDelay(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delay = d
}

// Requests returns a copy of the requests received so far.
func (f *Fake) Requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Request(nil), f.requests...)
}

// Count is the number of requests received for op.
func (f *Fake) Count(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[op]
}

type request struct {
	KeyID            string `json:"KeyId"`
	Message          []byte `json:"Message"` // base64 in JSON, decoded by encoding/json
	MessageType      string `json:"MessageType"`
	SigningAlgorithm string `json:"SigningAlgorithm"`
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	delay := f.delay
	f.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}
	op, ok := strings.CutPrefix(r.Header.Get("X-Amz-Target"), "TrentService.")
	if r.Method != http.MethodPost || r.URL.Path != "/" || r.Header.Get("Content-Type") != "application/x-amz-json-1.1" || !ok ||
		(op != "Sign" && op != "GetPublicKey") {
		writeError(w, errUnknownOp)
		return
	}
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=") || !strings.Contains(auth, "/"+Region+"/kms/aws4_request") {
		writeError(w, errIncompleteSig)
		return
	}
	var body strings.Builder
	var in request
	if err := json.NewDecoder(io.TeeReader(http.MaxBytesReader(w, r.Body, 1<<20), &body)).Decode(&in); err != nil {
		writeError(w, withMessage(errValidation, "malformed request body"))
		return
	}

	f.mu.Lock()
	f.calls[op]++
	n := f.calls[op]
	f.requests = append(f.requests, Request{Operation: op, KeyID: in.KeyID, MessageType: in.MessageType,
		SigningAlgorithm: in.SigningAlgorithm, MessageLen: len(in.Message), Authorization: auth, Body: body.String()})
	fault := f.fault
	priv, pubDER, keySpec, algs := f.priv, f.pubDER, f.keySpec, append([]string(nil), f.algs...)
	mutate, respAlg, respKeyID := f.mutateSig, f.respAlg, f.respKeyID
	f.mu.Unlock()

	if fault != nil {
		if e := fault(op, n); e != nil {
			writeError(w, *e)
			return
		}
	}
	if !knownKey(in.KeyID) {
		writeError(w, ErrNotFound)
		return
	}
	switch op {
	case "GetPublicKey":
		writeJSON(w, map[string]any{"KeyId": KeyARN, "KeySpec": keySpec, "KeyUsage": "SIGN_VERIFY", "PublicKey": pubDER, "SigningAlgorithms": algs})
	case "Sign":
		if !contains(algs, in.SigningAlgorithm) || keySpec != "ECC_NIST_EDWARDS25519" {
			writeError(w, ErrInvalidUsage)
			return
		}
		// "ED25519_SHA_512 signing algorithm requires AWS KMS MessageType:RAW"; an omitted
		// MessageType means RAW (API_Sign).
		if in.SigningAlgorithm == "ED25519_SHA_512" && in.MessageType != "" && in.MessageType != "RAW" {
			writeError(w, withMessage(errValidation, "ED25519_SHA_512 requires MessageType RAW"))
			return
		}
		if in.SigningAlgorithm != "ED25519_SHA_512" {
			writeError(w, withMessage(errValidation, "the fake signs only ED25519_SHA_512"))
			return
		}
		if len(in.Message) < 1 || len(in.Message) > 4096 {
			writeError(w, withMessage(errValidation, fmt.Sprintf("message length %d is outside 1-4096", len(in.Message))))
			return
		}
		sig := ed25519.Sign(priv, in.Message)
		alg, kid := in.SigningAlgorithm, KeyARN
		if mutate != nil {
			sig = mutate(sig)
		}
		if respAlg != "" {
			alg = respAlg
		}
		if respKeyID != "" {
			kid = respKeyID
		}
		writeJSON(w, map[string]any{"KeyId": kid, "Signature": sig, "SigningAlgorithm": alg})
	}
}

// knownKey accepts the four documented forms of a key reference for the one fake key.
func knownKey(ref string) bool {
	return ref == KeyUUID || ref == KeyARN || ref == AliasRef || ref == AliasARN
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/x-amz-json-1.1")
	w.Header().Set("X-Amzn-Requestid", "00000000-0000-0000-0000-000000000000")
	_ = json.NewEncoder(w).Encode(v) // []byte fields are base64, as the protocol requires
}

func writeError(w http.ResponseWriter, e APIError) {
	w.Header().Set("Content-Type", "application/x-amz-json-1.1")
	w.Header().Set("X-Amzn-Requestid", "00000000-0000-0000-0000-000000000000")
	w.WriteHeader(e.Status)
	_ = json.NewEncoder(w).Encode(map[string]string{"__type": e.Type, "message": e.Message})
}

func withMessage(e APIError, msg string) APIError { e.Message = msg; return e }

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
