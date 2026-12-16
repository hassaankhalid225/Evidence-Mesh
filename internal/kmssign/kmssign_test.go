package kmssign

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/kms"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/kmssign/kmsfake"
)

const (
	testAccessKey = kmsfake.TestAccessKeyID
	testSecret    = kmsfake.TestSecretAccessKey
)

type noDelay struct{}

func (noDelay) BackoffDelay(int, error) (time.Duration, error) { return 0, nil }

// newClient is a real SDK KMS client pointed at the fake, with the production client options
// (bounded retryer, no wire logging) and no delay between retries.
func newClient(f *kmsfake.Fake) *kms.Client {
	return kms.New(kms.Options{
		Region:       kmsfake.Region,
		BaseEndpoint: aws.String(f.URL),
		Credentials:  credentials.NewStaticCredentialsProvider(testAccessKey, testSecret, ""),
	}, func(o *kms.Options) { clientOptions(o, noDelay{}) })
}

func openFake(t *testing.T, f *kmsfake.Fake, ref string) *Signer {
	t.Helper()
	s, err := Open(context.Background(), newClient(f), ref)
	if err != nil {
		t.Fatalf("Open(%s): %v", ref, err)
	}
	return s
}

func TestSignAndVerifyThroughTheSDK(t *testing.T) {
	f := kmsfake.New(t)
	for _, ref := range []string{kmsfake.AliasRef, kmsfake.AliasARN, kmsfake.KeyARN, kmsfake.KeyUUID} {
		t.Run(ref, func(t *testing.T) {
			s := openFake(t, f, ref)
			if !bytes.Equal(s.Public(), f.Public()) || s.KeyID() != evidence.KeyID(f.Public()) || s.KeyARN() != kmsfake.KeyARN {
				t.Fatalf("signer key: id %s arn %s", s.KeyID(), s.KeyARN())
			}
			msg := []byte("DSSEv1 4 test 2 hi")
			sig, err := s.Sign(msg)
			if err != nil {
				t.Fatal(err)
			}
			if !ed25519.Verify(f.Public(), msg, sig) {
				t.Fatal("KMS signature does not verify with plain Ed25519")
			}
		})
	}
	// Every Sign request named the pinned key ARN (never the alias), RAW and ED25519_SHA_512, and
	// was signed with SigV4; the secret never left the client.
	for _, r := range f.Requests() {
		if r.Operation == "Sign" && (r.KeyID != kmsfake.KeyARN || r.MessageType != "RAW" || r.SigningAlgorithm != "ED25519_SHA_512") {
			t.Errorf("Sign request %+v", r)
		}
		if !strings.Contains(r.Authorization, "Credential="+testAccessKey+"/") {
			t.Errorf("request not signed with the configured access key: %q", r.Authorization)
		}
		if strings.Contains(r.Authorization+r.Body, testSecret) {
			t.Error("the secret access key was sent")
		}
	}
	if s := openFake(t, f, kmsfake.AliasRef); s.MaxMessageSize() != 4096 {
		t.Errorf("MaxMessageSize %d", s.MaxMessageSize())
	}
}

// The KMS signer plugs into the existing DSSE code: a payload whose PAE is over 4096 bytes is
// signed as a digest statement, a small one inline, and both verify with the KMS public key;
// a key history can be started and extended by the KMS key like by a file key (FR-EVD-11).
func TestEnvelopesAndKeyHistory(t *testing.T) {
	f := kmsfake.New(t)
	s := openFake(t, f, kmsfake.AliasRef)
	trusted := map[string]ed25519.PublicKey{s.KeyID(): s.Public()}

	big, err := canon.Marshal(map[string]string{"x": strings.Repeat("a", 6000)})
	if err != nil {
		t.Fatal(err)
	}
	env, err := evidence.SignEnvelopeFile(evidence.PayloadTypeManifest, big, evidence.FileManifest, s)
	if err != nil {
		t.Fatal(err)
	}
	if env.PayloadType != evidence.PayloadTypeDigestStatement {
		t.Fatalf("large payload signed as %q, want a digest statement", env.PayloadType)
	}
	resolve := func(file string) ([]byte, error) {
		if file == evidence.FileManifest {
			return big, nil
		}
		return nil, os.ErrNotExist
	}
	got, kid, err := evidence.VerifyEnvelopeResolved(env, evidence.PayloadTypeManifest, trusted, resolve)
	if err != nil || !bytes.Equal(got, big) || kid != s.KeyID() {
		t.Fatalf("digest statement: %v", err)
	}
	for _, r := range f.Requests() {
		if r.Operation == "Sign" && (r.MessageLen > MaxMessageSize || r.MessageLen == 0) {
			t.Errorf("Sign request with a %d-byte message", r.MessageLen)
		}
	}
	small := []byte(`{"a":1}`)
	env, err = evidence.SignEnvelopeFile(evidence.PayloadTypeManifest, small, evidence.FileManifest, s)
	if err != nil || env.PayloadType != evidence.PayloadTypeManifest {
		t.Fatalf("small payload: %v %v", env, err)
	}
	if _, _, err := evidence.VerifyEnvelope(env, evidence.PayloadTypeManifest, trusted); err != nil {
		t.Fatal(err)
	}

	// Key history: the KMS key as root, then a file key added by it, then the KMS key retired by
	// the file key. Every event verifies; the KMS key is valid from its add event to its retirement.
	tsa, err := evidence.NewLocalTSA(nil)
	if err != nil {
		t.Fatal(err)
	}
	roots, err := evidence.PoolFromPEM(tsa.RootPEM)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "history.jsonl")
	ctx := context.Background()
	if err := evidence.AppendKeyEvent(ctx, path, evidence.AddKeyEvent(s.Public(), "KMS root"), s, tsa, roots); err != nil {
		t.Fatal(err)
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	fileKey, err := evidence.NewFileSignerFromSeed(seed)
	if err != nil {
		t.Fatal(err)
	}
	if err := evidence.AppendKeyEvent(ctx, path, evidence.AddKeyEvent(fileKey.Public(), "file key"), s, tsa, roots); err != nil {
		t.Fatal(err)
	}
	retire := evidence.KeyEvent{Type: evidence.KeyRetire, KeyID: s.KeyID(), Reason: "test"}
	if err := evidence.AppendKeyEvent(ctx, path, retire, fileKey, tsa, roots); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	h, err := evidence.EvaluateKeyHistory(data, map[string]ed25519.PublicKey{s.KeyID(): s.Public()}, roots)
	if err != nil {
		t.Fatal(err)
	}
	if h.Root != s.KeyID() || len(h.Ignored) != 0 || h.Keys[s.KeyID()].RetiredAt == nil {
		t.Fatalf("history: root %s ignored %v", h.Root, h.Ignored)
	}
	if err := h.ValidAt(s.KeyID(), time.Now().Add(time.Hour)); err == nil {
		t.Error("retired KMS key still valid")
	}
}

func TestOpenRefusesKeysThatAreNotEd25519SigningKeys(t *testing.T) {
	cases := map[string]struct {
		setup func(t *testing.T, f *kmsfake.Fake)
		ref   string
		want  string
	}{
		"P-256 key spec": {func(t *testing.T, f *kmsfake.Fake) { f.SetP256(t) }, kmsfake.AliasRef, `key spec "ECC_NIST_P256"`},
		"RSA key spec":   {func(_ *testing.T, f *kmsfake.Fake) { f.SetReported("RSA_2048", []string{"RSASSA_PSS_SHA_256"}, nil) }, kmsfake.AliasRef, `key spec "RSA_2048"`},
		"no ED25519_SHA_512": {func(_ *testing.T, f *kmsfake.Fake) {
			f.SetReported("", []string{"ED25519_PH_SHA_512"}, nil)
		}, kmsfake.AliasRef, "does not offer signing algorithm ED25519_SHA_512"},
		"Edwards spec, P-256 public key": {func(t *testing.T, f *kmsfake.Fake) {
			f.SetP256(t)
			f.SetReported("ECC_NIST_EDWARDS25519", []string{"ED25519_SHA_512"}, nil)
		}, kmsfake.AliasRef, "not Ed25519"},
		"public key not DER": {func(_ *testing.T, f *kmsfake.Fake) { f.SetReported("", nil, []byte("not der")) }, kmsfake.AliasRef, "SubjectPublicKeyInfo"},
		"unknown key":        {nil, "alias/nope", "NotFoundException"},
		"key ARN of another key": {nil, "arn:aws:kms:" + kmsfake.Region + ":" + kmsfake.Account + ":key/00000000-0000-0000-0000-000000000000",
			"NotFoundException"},
		"empty reference":    {nil, "", "1 to 2048"},
		"space in reference": {nil, "alias/a b", "space"},
		"access denied": {func(_ *testing.T, f *kmsfake.Fake) {
			f.SetFault(func(string, int) *kmsfake.APIError { e := kmsfake.ErrAccessDenied; return &e })
		}, kmsfake.AliasRef, "AccessDeniedException"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := kmsfake.New(t)
			if tc.setup != nil {
				tc.setup(t, f)
			}
			s, err := Open(context.Background(), newClient(f), tc.ref)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Open = %v, %v; want an error mentioning %q", s, err, tc.want)
			}
			if f.Count("Sign") != 0 {
				t.Error("a refused key was asked to sign")
			}
		})
	}
}

// A key ID or key ARN must come back as that key; an answer for another key is refused.
func TestOpenRefusesAnAnswerForAnotherKey(t *testing.T) {
	f := kmsfake.New(t)
	api := &rewriteARN{API: newClient(f), arn: "arn:aws:kms:eu-west-2:111122223333:key/ffffffff-0000-0000-0000-000000000000"}
	for _, ref := range []string{kmsfake.KeyARN, kmsfake.KeyUUID} {
		if _, err := Open(context.Background(), api, ref); err == nil || !strings.Contains(err.Error(), "another key") {
			t.Errorf("Open(%s) = %v", ref, err)
		}
	}
	// An alias may point anywhere: the ARN returned is pinned instead.
	if s, err := Open(context.Background(), api, kmsfake.AliasRef); err != nil || s.KeyARN() != api.arn {
		t.Errorf("alias: %v", err)
	}
}

type rewriteARN struct {
	API
	arn string
}

func (r *rewriteARN) GetPublicKey(ctx context.Context, in *kms.GetPublicKeyInput, o ...func(*kms.Options)) (*kms.GetPublicKeyOutput, error) {
	out, err := r.API.GetPublicKey(ctx, in, o...)
	if out != nil {
		out.KeyId = aws.String(r.arn)
	}
	return out, err
}

func TestSignRefusesBadAnswers(t *testing.T) {
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		setup func(f *kmsfake.Fake)
		want  string
	}{
		"signature bit flipped": {func(f *kmsfake.Fake) {
			f.SetSignResponse(func(b []byte) []byte { b[0] ^= 1; return b }, "", "")
		}, "does not verify"},
		"signature by another key (public key mismatch)": {func(f *kmsfake.Fake) {
			f.SetSignResponse(func(b []byte) []byte { return ed25519.Sign(other, []byte("x")) }, "", "")
		}, "does not verify"},
		"DER-wrapped signature": {func(f *kmsfake.Fake) {
			f.SetSignResponse(func(b []byte) []byte { return append([]byte{0x30, 0x44}, b...) }, "", "")
		}, "66-byte signature"},
		"wrong algorithm label":  {func(f *kmsfake.Fake) { f.SetSignResponse(nil, "ED25519_PH_SHA_512", "") }, `algorithm "ED25519_PH_SHA_512"`},
		"ECDSA algorithm label":  {func(f *kmsfake.Fake) { f.SetSignResponse(nil, "ECDSA_SHA_256", "") }, `algorithm "ECDSA_SHA_256"`},
		"answer for another key": {func(f *kmsfake.Fake) { f.SetSignResponse(nil, "", kmsfake.KeyARN+"x") }, "not the pinned key"},
		"key disabled": {func(f *kmsfake.Fake) {
			f.SetFault(func(op string, _ int) *kmsfake.APIError {
				if op == "Sign" {
					e := kmsfake.ErrDisabled
					return &e
				}
				return nil
			})
		}, "DisabledException"},
		"key pending deletion": {func(f *kmsfake.Fake) {
			f.SetFault(func(op string, _ int) *kmsfake.APIError {
				if op == "Sign" {
					e := kmsfake.ErrInvalidState
					return &e
				}
				return nil
			})
		}, "KMSInvalidStateException"},
		"key spec changed under the alias": {func(f *kmsfake.Fake) {
			f.SetReported("ECC_NIST_P256", []string{"ECDSA_SHA_256"}, nil)
		}, "InvalidKeyUsageException"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := kmsfake.New(t)
			s := openFake(t, f, kmsfake.AliasRef)
			tc.setup(f)
			sig, err := s.Sign([]byte("message"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Sign = %x, %v; want an error mentioning %q", sig, err, tc.want)
			}
			if strings.Contains(err.Error(), testSecret) {
				t.Error("error contains the secret")
			}
		})
	}
}

func TestSignRefusesMessagesKMSWouldRefuse(t *testing.T) {
	f := kmsfake.New(t)
	s := openFake(t, f, kmsfake.AliasRef)
	for _, n := range []int{0, MaxMessageSize + 1} {
		if _, err := s.Sign(make([]byte, n)); err == nil {
			t.Errorf("%d-byte message signed", n)
		}
	}
	if _, err := s.Sign(make([]byte, MaxMessageSize)); err != nil {
		t.Errorf("4096-byte message: %v", err)
	}
	if got := f.Count("Sign"); got != 1 {
		t.Errorf("%d Sign requests, want 1 (refused messages must not be sent)", got)
	}
}

// Throttling and server errors are retried a bounded number of times and then surface as
// errors; client errors are not retried at all.
func TestRetriesAreBounded(t *testing.T) {
	cases := map[string]struct {
		err      kmsfake.APIError
		failures int // requests that fail before the fake answers normally (0 = all fail)
		requests int
		ok       bool
	}{
		"throttled throughout":       {kmsfake.ErrThrottling, 0, MaxAttempts, false},
		"internal error throughout":  {kmsfake.ErrInternal, 0, MaxAttempts, false},
		"throttled once, then signs": {kmsfake.ErrThrottling, 1, 2, true},
		"access denied":              {kmsfake.ErrAccessDenied, 0, 1, false},
		"not found":                  {kmsfake.ErrNotFound, 0, 1, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := kmsfake.New(t)
			s := openFake(t, f, kmsfake.AliasRef)
			f.SetFault(func(op string, n int) *kmsfake.APIError {
				if op != "Sign" || (tc.failures > 0 && n > tc.failures) {
					return nil
				}
				e := tc.err
				return &e
			})
			_, err := s.Sign([]byte("message"))
			if (err == nil) != tc.ok {
				t.Fatalf("Sign error %v, want ok=%v", err, tc.ok)
			}
			if err != nil && !strings.Contains(err.Error(), tc.err.Type) {
				t.Errorf("error %q does not name %s", err, tc.err.Type)
			}
			if got := f.Count("Sign"); got != tc.requests {
				t.Errorf("%d Sign requests, want %d", got, tc.requests)
			}
		})
	}
}

func TestSignTimesOut(t *testing.T) {
	f := kmsfake.New(t)
	s := openFake(t, f, kmsfake.AliasRef)
	s.timeout = 200 * time.Millisecond
	f.SetDelay(time.Second)
	start := time.Now()
	_, err := s.Sign([]byte("message"))
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Sign = %v, want a deadline error", err)
	}
	if time.Since(start) > 900*time.Millisecond {
		t.Errorf("timeout took %v", time.Since(start))
	}
}

// NewClient takes credentials from the standard chain (here: the environment variables) and
// the endpoint from AWS_ENDPOINT_URL_KMS, so the production path runs against the fake.
func TestNewClientUsesTheStandardChain(t *testing.T) {
	f := kmsfake.New(t)
	isolateAWSEnv(t)
	t.Setenv("AWS_ACCESS_KEY_ID", testAccessKey)
	t.Setenv("AWS_SECRET_ACCESS_KEY", testSecret)
	t.Setenv("AWS_ENDPOINT_URL_KMS", f.URL)

	// No region anywhere and an alias: refused.
	if _, err := NewClient(context.Background(), kmsfake.AliasRef); err == nil || !strings.Contains(err.Error(), "no AWS region") {
		t.Fatalf("NewClient without a region: %v", err)
	}
	// The region of a key ARN is used.
	c, err := NewClient(context.Background(), kmsfake.KeyARN)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(context.Background(), c, kmsfake.KeyARN)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Sign([]byte("message")); err != nil {
		t.Fatal(err)
	}
	// AWS_MAX_ATTEMPTS cannot raise the bound.
	t.Setenv("AWS_REGION", kmsfake.Region)
	t.Setenv("AWS_MAX_ATTEMPTS", "50")
	c, err = NewClient(context.Background(), kmsfake.AliasRef)
	if err != nil {
		t.Fatal(err)
	}
	if s, err = Open(context.Background(), c, kmsfake.AliasRef); err != nil {
		t.Fatal(err)
	}
	f.SetFault(func(op string, _ int) *kmsfake.APIError { e := kmsfake.ErrInternal; return &e })
	before := f.Count("Sign")
	if _, err := s.Sign([]byte("message")); err == nil {
		t.Fatal("signed through a failing KMS")
	}
	if got := f.Count("Sign") - before; got != MaxAttempts {
		t.Errorf("%d attempts with AWS_MAX_ATTEMPTS=50, want %d", got, MaxAttempts)
	}
	for _, r := range f.Requests() {
		if strings.Contains(r.Authorization+r.Body, testSecret) {
			t.Error("the secret access key was sent")
		}
	}
}

// isolateAWSEnv keeps the developer's own AWS configuration out of the test.
func isolateAWSEnv(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for k, v := range map[string]string{
		"AWS_CONFIG_FILE": filepath.Join(dir, "config"), "AWS_SHARED_CREDENTIALS_FILE": filepath.Join(dir, "credentials"),
		"AWS_PROFILE": "", "AWS_REGION": "", "AWS_DEFAULT_REGION": "", "AWS_SESSION_TOKEN": "", "AWS_ENDPOINT_URL": "",
		"AWS_EC2_METADATA_DISABLED": "true", "AWS_WEB_IDENTITY_TOKEN_FILE": "", "AWS_ROLE_ARN": "", "AWS_MAX_ATTEMPTS": "",
		"AWS_RETRY_MODE": "", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI": "", "AWS_CONTAINER_CREDENTIALS_FULL_URI": "",
	} {
		t.Setenv(k, v)
	}
}

func TestRegionFromARN(t *testing.T) {
	for in, want := range map[string]string{
		kmsfake.KeyARN:            kmsfake.Region,
		kmsfake.AliasARN:          kmsfake.Region,
		kmsfake.KeyUUID:           "",
		kmsfake.AliasRef:          "",
		"arn:aws:s3:::bucket/key": "",
		"arn:aws:kms":             "",
	} {
		if got := RegionFromARN(in); got != want {
			t.Errorf("RegionFromARN(%q) = %q, want %q", in, got, want)
		}
	}
}
