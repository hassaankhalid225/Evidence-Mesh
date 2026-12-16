package gmail

import (
	"context"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// DocTokenResponseScope is the OAuth 2.0 definition of the token response's scope field: "OPTIONAL,
// if identical to the scope requested by the client; otherwise, REQUIRED. The scope of the access
// token" (RFC 6749 §5.1).
const DocTokenResponseScope = "https://www.rfc-editor.org/rfc/rfc6749#section-5.1" //nolint:gosec // G101: a documentation URL, not a credential

// ScopeManifestVersion names this provider's scope manifest.
// Version 2 adds the verify role (seed verification, verify.go).
const ScopeManifestVersion = "gmail-messages-scopes-2"

// ScopeManifest is the provider's declared least-privilege OAuth scopes per role (PRD FR-SEED-04;
// docs/providers/gmail-messages.md §3): SeederScopes and CollectorScopes.
func ScopeManifest() provider.ScopeManifest {
	return provider.ScopeManifest{
		Provider: Name, Version: ScopeManifestVersion,
		Roles: []provider.RoleScopes{
			{Role: provider.RoleSeed, Identity: "seeder service account with domain-wide delegation, impersonating the test mailbox",
				Scopes: []provider.DeclaredScope{{
					Name: ScopeModify,
					Why: "insert, labels.create, trash, untrash, modify, get and getProfile; the only scope on the scopes page " +
						"accepted by all of them, and it does not allow permanent deletion",
					Doc: DocScopes, Accessed: "2026-12-15",
				}}},
			{Role: provider.RoleCollect, Identity: "collector service account with domain-wide delegation, impersonating the test mailbox",
				Scopes: []provider.DeclaredScope{{
					Name: ScopeReadonly,
					Why:  "list, get, attachments.get, labels.get, getProfile and history.list all accept it; read-only",
					Doc:  DocScopes, Accessed: "2026-12-15",
				}}},
			// The campaign verifies with the provider instance it collects with, so the verify role
			// uses the collection identity: it declares that identity's scope and adds none.
			{Role: provider.RoleVerify, Identity: "the collector service account: the campaign verifies with the provider instance it collects with, so verification adds no identity and no scope",
				Scopes: []provider.DeclaredScope{{
					Name: ScopeReadonly,
					Why: "messages.get (format=minimal) of each seeded message; gmail.metadata would also be accepted by " +
						"messages.get but would need a third service account, so the collection identity's scope is reused",
					Doc: DocGet, Accessed: "2026-12-16",
				}}},
		},
		Observation: "the token response field scope of the collection identity (" + DocServiceAccount + ", accessed 2026-12-16, " +
			"shows the field in its example without describing it; " + DocTokenResponseScope + " defines it as the scope of the " +
			"access token and allows leaving it out when it equals the requested scope). UNVERIFIED: whether Google ever lists " +
			"scopes delegated to the service account beyond those requested, so excess is seen when the identity is " +
			"configured to request more than it declares",
	}
}

// ScopeGranter is implemented by token sources that know the scopes of the token they issued
// (ServiceAccount). Granted reports false when no token has been fetched.
type ScopeGranter interface {
	Granted() (scopes []string, source string, ok bool)
}

// ScopeManifest implements provider.ScopeReporter.
func (p *Provider) ScopeManifest() provider.ScopeManifest { return ScopeManifest() }

// GrantedScopes implements provider.ScopeReporter. A campaign collects and verifies with this
// provider instance, so its token source is the collection identity; its granted scopes are
// reported for the collect and verify roles when the token source can say what they are
// (ScopeGranter).
func (p *Provider) GrantedScopes(ctx context.Context) ([]provider.GrantedScopes, error) {
	g, ok := p.Tokens.(ScopeGranter)
	if !ok {
		return []provider.GrantedScopes{}, nil
	}
	if _, err := p.Tokens.Token(ctx); err != nil {
		return nil, err
	}
	scopes, source, ok := g.Granted()
	if !ok {
		return []provider.GrantedScopes{}, nil
	}
	return []provider.GrantedScopes{
		{Role: provider.RoleCollect, Scopes: provider.NormalizeScopes(scopes), Source: source},
		{Role: provider.RoleVerify, Scopes: provider.NormalizeScopes(scopes), Source: source},
	}, nil
}

// Granted implements ScopeGranter: the scope field of the last token response, or the requested
// scopes when the response left it out (RFC 6749 §5.1: then it is identical to the request).
func (s *ServiceAccount) Granted() ([]string, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token == "" {
		return nil, "", false
	}
	if s.grantedFromResponse {
		return append([]string(nil), s.granted...), "token response field scope", true
	}
	return append([]string(nil), s.Scopes...), "requested scopes (the token response omitted scope; RFC 6749 §5.1)", true
}

// splitGranted splits the token response's space-delimited scope field.
func splitGranted(s string) []string { return provider.SplitScopes(strings.TrimSpace(s)) }
