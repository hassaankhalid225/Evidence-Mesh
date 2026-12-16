package sim

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// DocSimulatorScopes is where the simulator's scopes are defined: this file. The simulator is not
// a real provider; its scope names are its own.
const DocSimulatorScopes = "internal/provider/sim/scopes.go (ScopeManifest) and server.go (token)"

// Simulator scopes. The simulator's token endpoint grants them; its API does not enforce them
// (it is a test double for the pipeline, not for authorisation).
const (
	ScopeContainersWrite = "sim.containers.write"
	ScopeItemsRead       = "sim.items.read"
	ScopeItemsWrite      = "sim.items.write"
)

// ScopeManifestVersion names the simulator's scope manifest.
const ScopeManifestVersion = "sim-scopes-1"

// ScopeManifest is the simulator's declared least-privilege scopes per role (PRD FR-SEED-04). It
// mirrors the allow-list (Endpoints): the seeder writes containers and items, the collector and
// the seed verifier only read.
func ScopeManifest() provider.ScopeManifest {
	sc := func(name, why string) provider.DeclaredScope {
		return provider.DeclaredScope{Name: name, Why: why, Doc: DocSimulatorScopes}
	}
	return provider.ScopeManifest{
		Provider: "sim", Version: ScopeManifestVersion,
		Roles: []provider.RoleScopes{
			{Role: provider.RoleSeed, Identity: "simulator seeding token", Scopes: []provider.DeclaredScope{
				sc(ScopeContainersWrite, "POST /api/containers"),
				sc(ScopeItemsWrite, "create, edit, delete, restore and move items; add and remove children"),
			}},
			{Role: provider.RoleCollect, Identity: "simulator collection token", Scopes: []provider.DeclaredScope{
				sc(ScopeItemsRead, "GET /api/containers/{containerId}/items and GET /api/blobs/{sha256}"),
			}},
			{Role: provider.RoleVerify, Identity: "simulator seed-verification token", Scopes: []provider.DeclaredScope{
				sc(ScopeItemsRead, "GET /api/items/{itemId} (seed read-back and stability re-read)"),
			}},
		},
		Observation: "the simulator's token response field scope (POST /oauth/token, " + DocSimulatorScopes + ")",
	}
}

// ScopeManifest implements provider.ScopeReporter.
func (p *Provider) ScopeManifest() provider.ScopeManifest { return ScopeManifest() }

// GrantedScopes implements provider.ScopeReporter: it asks the simulator's token endpoint for a
// token for every role and records the scopes the response says were granted.
func (p *Provider) GrantedScopes(ctx context.Context) ([]provider.GrantedScopes, error) {
	var out []provider.GrantedScopes
	for _, role := range provider.ScopeRoles {
		scopes, err := p.token(ctx, role)
		if err != nil {
			return nil, err
		}
		out = append(out, provider.GrantedScopes{Role: role, Scopes: scopes, Source: "token response field scope"})
	}
	return provider.NormalizeGranted(out)
}

const tokenPath = "/oauth/token" //nolint:gosec // G101: the simulator token endpoint path, not a credential

// token requests a token for role and returns the granted scopes. The token itself is discarded:
// the simulator's API needs none.
func (p *Provider) token(ctx context.Context, role provider.Role) ([]string, error) {
	if err := Endpoints().Check(provider.RoleAuth, provider.OriginAPI, http.MethodPost, tokenPath); err != nil {
		return nil, err
	}
	form := url.Values{"grant_type": {"client_credentials"}, "role": {string(role)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.BaseURL+tokenPath, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("sim auth: token request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, fmt.Errorf("sim auth: read token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sim auth: token endpoint answered HTTP %d", resp.StatusCode)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		Scope       string `json:"scope"`
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&tok); err != nil || tok.AccessToken == "" {
		return nil, fmt.Errorf("sim auth: token response is not a token")
	}
	return provider.SplitScopes(tok.Scope), nil
}

// grantedFor returns the scopes the simulator grants role under profile p: the declared ones,
// plus Profile.ExtraScopes, minus Profile.WithheldScopes.
func grantedFor(p Profile, role string) []string {
	var out []string
	withheld := map[string]bool{}
	for _, s := range p.WithheldScopes[role] {
		withheld[s] = true
	}
	for _, s := range append(ScopeManifest().Declared(provider.Role(role)), p.ExtraScopes[role]...) {
		if !withheld[s] {
			out = append(out, s)
		}
	}
	return provider.NormalizeScopes(out)
}

// serveToken answers POST /oauth/token (form: grant_type=client_credentials, role=seed|collect|
// verify) with {access_token, token_type, expires_in, scope}. It does not count as an API request
// (Profile.SettleOps) and changes no tenant state.
func (s *Server) serveToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpErr(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	if err := r.ParseForm(); err != nil || r.PostForm.Get("grant_type") != "client_credentials" {
		httpErr(w, http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	role := r.PostForm.Get("role")
	switch provider.Role(role) {
	case provider.RoleSeed, provider.RoleCollect, provider.RoleVerify:
	default:
		httpErr(w, http.StatusBadRequest, "invalid_role")
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": "sim-" + role + "-token", "token_type": "Bearer", "expires_in": 3600,
		"scope": strings.Join(grantedFor(s.profile, role), " "),
	})
}
