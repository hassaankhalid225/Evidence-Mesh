package m365

import "github.com/hassaankhalid225/evidence-mesh/internal/provider"

// DocClientCredentials is the token request of the client-credentials flow (accessed 2026-12-15;
// token.go cites it in detail).
const DocClientCredentials = "https://learn.microsoft.com/en-us/entra/identity-platform/v2-oauth2-client-creds-grant-flow" //nolint:gosec // G101: a documentation URL, not a credential

// Endpoints is the Microsoft Graph allow-list of this provider (PRD FR-REC-02): every endpoint the
// collector, the seeder and the token source may call, each with the Graph v1.0 page it is taken
// from. Paths are relative to the configured Graph root (DefaultBaseURL, whose "/v1.0" is the
// base path) or to the token authority. Every request is checked against it before it is sent;
// endpoints_test.go checks every path the source builds.
func Endpoints() provider.AllowList {
	entry := func(role provider.Role, method, path, doc string) provider.Endpoint {
		return provider.Endpoint{Role: role, Origin: provider.OriginAPI, Method: method, Path: path, Doc: doc}
	}
	const user = "/users/{mailbox}"
	return provider.AllowList{
		Provider: Name,
		Origins:  map[string]string{provider.OriginAPI: DefaultBaseURL, provider.OriginAuth: DefaultAuthority},
		Endpoints: []provider.Endpoint{
			// Collection (recipe "list"): folder total, folder listing with nextLink paging,
			// attachment listing and attachment bytes.
			entry(provider.RoleCollect, "GET", user+"/mailFolders/{folderId}", DocGetFolder),
			entry(provider.RoleCollect, "GET", user+"/mailFolders/{folderId}/messages", DocListMessages),
			entry(provider.RoleCollect, "GET", user+"/messages/{messageId}/attachments", DocListAttachments),
			entry(provider.RoleCollect, "GET", user+"/messages/{messageId}/attachments/{attachmentId}/$value", DocGetAttachment),
			// Seeding and the seeder's read-back by ID.
			entry(provider.RoleSeed, "POST", user+"/mailFolders", DocCreateFolder),
			entry(provider.RoleSeed, "POST", user+"/mailFolders/{folderId}/messages", DocCreateMessage),
			entry(provider.RoleSeed, "PATCH", user+"/messages/{messageId}", DocUpdateMessage),
			entry(provider.RoleSeed, "DELETE", user+"/messages/{messageId}", DocDeleteMessage),
			entry(provider.RoleSeed, "POST", user+"/messages/{messageId}/move", DocMoveMessage),
			entry(provider.RoleSeed, "POST", user+"/messages/{messageId}/attachments", DocAddAttachment),
			entry(provider.RoleSeed, "GET", user+"/messages/{messageId}", DocGetMessage),
			// Seed verification and the stability re-read (VerifySeed): one message by ID.
			entry(provider.RoleVerify, "GET", user+"/messages/{messageId}", DocGetMessage),
			// Token request (client credentials with a certificate assertion).
			{Role: provider.RoleAuth, Origin: provider.OriginAuth, Method: "POST", Path: "/{tenant}/oauth2/v2.0/token", Doc: DocClientCredentials},
		},
	}
}
