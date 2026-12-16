package slack

import (
	"context"
	"net/http"
	"sync"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// DocInstallingOAuth documents the x-oauth-scopes response header: "a x-oauth-scopes HTTP header
// will be returned with every response", listing the calling token's scopes, comma-separated in
// its example (section "Appending scopes"; accessed 2026-12-16).
const DocInstallingOAuth = "https://docs.slack.dev/authentication/installing-with-oauth"

// Slack scopes this provider declares (PRD FR-SEED-04; docs/providers/slack-messages.md §2-§3).
const (
	ScopeChannelsHistory = "channels:history"
	ScopeChannelsRead    = "channels:read"
	ScopeChatWrite       = "chat:write"
	ScopeFilesRead       = "files:read"
	ScopeFilesWrite      = "files:write"
	ScopeReactionsWrite  = "reactions:write"
)

// ScopeManifestVersion names this provider's scope manifest.
// Version 2 adds the verify role (seed verification, verify.go).
const ScopeManifestVersion = "slack-messages-scopes-2"

// ScopeManifest is the provider's declared least-privilege scopes per role: one scope per Web API
// method on the allow-list (Endpoints), each from the method's reference page ("Scopes").
func ScopeManifest() provider.ScopeManifest {
	sc := func(name, why, doc string) provider.DeclaredScope {
		return provider.DeclaredScope{Name: name, Why: why, Doc: doc, Accessed: "2026-12-15"}
	}
	sc16 := func(name, why, doc string) provider.DeclaredScope {
		return provider.DeclaredScope{Name: name, Why: why, Doc: doc, Accessed: "2026-12-16"}
	}
	return provider.ScopeManifest{
		Provider: Name, Version: ScopeManifestVersion,
		Roles: []provider.RoleScopes{
			{Role: provider.RoleSeed, Identity: "user token (xoxp-) of a dedicated test user of the internal app", Scopes: []provider.DeclaredScope{
				sc(ScopeChannelsHistory, "conversations.history and conversations.replies: read-back of server values", DocHistory),
				sc(ScopeChannelsRead, "conversations.info: check the test channel", DocConversationInfo),
				sc(ScopeChatWrite, "chat.postMessage, chat.update, chat.delete", DocPostMessage),
				sc(ScopeFilesRead, "files.info: share lookup when files.completeUploadExternal returned no message ts (ShareLookups > 0)", DocFilesInfo),
				sc(ScopeFilesWrite, "files.getUploadURLExternal, files.completeUploadExternal", DocGetUploadURL),
				sc(ScopeReactionsWrite, "reactions.add, reactions.remove", DocReactionsAdd),
			}},
			{Role: provider.RoleCollect, Identity: "bot token (xoxb-) of the internal app, invited to the test channel", Scopes: []provider.DeclaredScope{
				sc(ScopeChannelsHistory, "conversations.history and conversations.replies", DocHistory),
				sc(ScopeFilesRead, "file bytes from url_private with the bearer token", DocWorkingWithFiles),
			}},
			// The campaign verifies with the provider instance it collects with, so the verify role
			// uses the collection bot token: it declares that token's scopes and adds none.
			{Role: provider.RoleVerify, Identity: "the collection bot token (xoxb-): the campaign verifies with the provider instance it collects with, so verification adds no token and no scope", Scopes: []provider.DeclaredScope{
				sc16(ScopeChannelsHistory, "conversations.history and conversations.replies: read each seeded message back by channel and ts", DocHistory),
				sc16(ScopeFilesRead, "not used by verification: held by the shared collection token for file downloads (collect role); declared so the verify role's token matches its declaration", DocWorkingWithFiles),
			}},
		},
		Observation: "the x-oauth-scopes response header of the Web API calls each token made in this process (" +
			DocInstallingOAuth + ", accessed 2026-12-16); a role that made no Web API call is not observed. UNVERIFIED " +
			"against a live workspace: the header on every method and token type",
	}
}

// scopeObservations holds the last x-oauth-scopes value seen per role.
type scopeObservations struct {
	mu   sync.Mutex
	seen map[provider.Role]string
}

func (o *scopeObservations) observe(role provider.Role, h http.Header) {
	vals, ok := h[http.CanonicalHeaderKey("x-oauth-scopes")]
	if !ok || len(vals) == 0 {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.seen == nil {
		o.seen = map[provider.Role]string{}
	}
	o.seen[role] = vals[0]
}

// scopeInit guards the lazy creation of Provider.scopes.
var scopeInit sync.Mutex

func (p *Provider) scopeObs() *scopeObservations {
	scopeInit.Lock()
	defer scopeInit.Unlock()
	if p.scopes == nil {
		p.scopes = &scopeObservations{}
	}
	return p.scopes
}

// ScopeManifest implements provider.ScopeReporter.
func (p *Provider) ScopeManifest() provider.ScopeManifest { return ScopeManifest() }

// GrantedScopes implements provider.ScopeReporter: the scopes the x-oauth-scopes header reported
// for each role's token during the Web API calls this provider instance made.
func (p *Provider) GrantedScopes(context.Context) ([]provider.GrantedScopes, error) {
	o := p.scopeObs()
	o.mu.Lock()
	defer o.mu.Unlock()
	out := []provider.GrantedScopes{}
	for _, r := range provider.ScopeRoles {
		if v, ok := o.seen[r]; ok {
			out = append(out, provider.GrantedScopes{Role: r, Scopes: provider.SplitScopes(v), Source: "x-oauth-scopes response header"})
		}
	}
	return out, nil
}
