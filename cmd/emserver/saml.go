package main

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/api"
	"github.com/hassaankhalid225/evidence-mesh/internal/oidc"
)

// SAML 2.0 sign-in (ADR-0025): the --saml-* flags.

// samlFlags are the --saml-* flag values.
type samlFlags struct {
	metadata, acsURL, entityID, keyFile, certFile, emailAttr, nameAttr string
}

func (f *samlFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&f.metadata, "saml-idp-metadata", "", "SAML identity provider metadata: a file, or an https URL fetched once at start; enables SAML sign-in (ADR-0025). Needs --roles")
	fs.StringVar(&f.acsURL, "saml-acs-url", "", "this server's SAML assertion consumer service URL as the identity provider reaches it; must end in /auth/saml/acs (https unless loopback)")
	fs.StringVar(&f.entityID, "saml-entity-id", "", "this server's SAML SP entity ID. Default: the SP metadata URL (the ACS URL's origin and /auth/saml/metadata)")
	fs.StringVar(&f.keyFile, "saml-sp-key", "", "PEM file of the RSA key (2048 bits or more) that signs SAML AuthnRequests; never logged")
	fs.StringVar(&f.certFile, "saml-sp-cert", "", "PEM file of the certificate of --saml-sp-key, published in the SP metadata")
	fs.StringVar(&f.emailAttr, "saml-email-attribute", "", "SAML attribute holding the person's email, for email entries of the roles file (e.g. http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress for Entra ID)")
	fs.StringVar(&f.nameAttr, "saml-name-attribute", "", "SAML attribute holding the person's display name (optional)")
}

// samlMetadataTimeout bounds fetching the identity provider's metadata from a URL at start.
const samlMetadataTimeout = 15 * time.Second

// options builds the SAML configuration, or nil when --saml-idp-metadata is not given. Only the
// paths and the key's size are logged, never the key.
func (f *samlFlags) options(ctx context.Context, fs *flag.FlagSet, logger *slog.Logger) (*api.SAMLOptions, error) {
	if f.metadata == "" {
		var stray []string
		fs.Visit(func(fl *flag.Flag) {
			if strings.HasPrefix(fl.Name, "saml-") {
				stray = append(stray, "--"+fl.Name)
			}
		})
		if len(stray) > 0 {
			return nil, fmt.Errorf("%s given without --saml-idp-metadata", strings.Join(stray, ", "))
		}
		return nil, nil
	}
	if f.acsURL == "" || f.keyFile == "" || f.certFile == "" {
		return nil, errors.New("--saml-idp-metadata needs --saml-acs-url, --saml-sp-key and --saml-sp-cert")
	}
	if !strings.HasSuffix(f.acsURL, api.PathSAMLACS) {
		return nil, fmt.Errorf("--saml-acs-url must end in %s", api.PathSAMLACS)
	}
	md, err := readSAMLMetadata(ctx, f.metadata)
	if err != nil {
		return nil, err
	}
	key, err := readRSAKey(f.keyFile, logger)
	if err != nil {
		return nil, err
	}
	cert, err := readCert(f.certFile)
	if err != nil {
		return nil, err
	}
	return &api.SAMLOptions{IdPMetadata: md, ACSURL: f.acsURL, EntityID: f.entityID, Key: key, Cert: cert,
		EmailAttribute: f.emailAttr, NameAttribute: f.nameAttr}, nil
}

// readSAMLMetadata reads the metadata from a file, or from an https URL (http on loopback hosts
// only): at most 1 MiB, within samlMetadataTimeout, following no redirect to another origin.
func readSAMLMetadata(ctx context.Context, src string) ([]byte, error) {
	if !strings.HasPrefix(src, "https://") && !strings.HasPrefix(src, "http://") {
		b, err := os.ReadFile(filepath.Clean(src))
		if err != nil {
			return nil, fmt.Errorf("--saml-idp-metadata: %w", err)
		}
		return b, nil
	}
	u, err := oidc.CheckURL(src)
	if err != nil {
		return nil, fmt.Errorf("--saml-idp-metadata: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, samlMetadataTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("--saml-idp-metadata: %w", err)
	}
	client := &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 3 || r.URL.Scheme != u.Scheme || r.URL.Host != u.Host {
			return errors.New("redirect to another origin refused")
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("--saml-idp-metadata: fetching %s: %w", u.Redacted(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("--saml-idp-metadata: fetching %s: HTTP %d", u.Redacted(), resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, oidc.MaxBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("--saml-idp-metadata: reading %s: %w", u.Redacted(), err)
	}
	if len(b) > oidc.MaxBodyBytes {
		return nil, fmt.Errorf("--saml-idp-metadata: %s is larger than %d bytes", u.Redacted(), oidc.MaxBodyBytes)
	}
	return b, nil
}

// readRSAKey reads an RSA private key from a PEM file (PKCS #1 or PKCS #8). A key file others can
// read is reported (not refused: the operator may have reasons, e.g. a group-readable secret mount).
func readRSAKey(path string, logger *slog.Logger) (*rsa.PrivateKey, error) {
	path = filepath.Clean(path)
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("--saml-sp-key: %w", err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		logger.Warn("the SAML SP key file can be read by other users; restrict it (chmod 600)", "file", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("--saml-sp-key: %w", err)
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, errors.New("--saml-sp-key: not a PEM file")
	}
	switch blk.Type {
	case "RSA PRIVATE KEY":
		k, err := x509.ParsePKCS1PrivateKey(blk.Bytes)
		if err != nil {
			return nil, errors.New("--saml-sp-key: the PKCS #1 key does not parse")
		}
		return k, nil
	case "PRIVATE KEY":
		k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
		if err != nil {
			return nil, errors.New("--saml-sp-key: the PKCS #8 key does not parse")
		}
		rk, ok := k.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("--saml-sp-key: the key is not RSA")
		}
		return rk, nil
	}
	return nil, fmt.Errorf("--saml-sp-key: PEM block %q is not a private key (want RSA PRIVATE KEY or PRIVATE KEY)", blk.Type)
}

func readCert(path string) (*x509.Certificate, error) {
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("--saml-sp-cert: %w", err)
	}
	blk, _ := pem.Decode(b)
	if blk == nil || blk.Type != "CERTIFICATE" {
		return nil, errors.New("--saml-sp-cert: not a PEM CERTIFICATE file")
	}
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return nil, fmt.Errorf("--saml-sp-cert: %w", err)
	}
	return c, nil
}
