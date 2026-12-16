package m365

import (
	"context"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// Graph application permissions this provider declares (PRD FR-SEED-04).
const (
	ScopeMailRead      = "Mail.Read"
	ScopeMailReadWrite = "Mail.ReadWrite"
)

// ScopeManifestVersion names this provider's scope manifest.
const ScopeManifestVersion = "m365-mail-scopes-2"

// ScopeManifest is the provider's declared least-privilege Graph application permissions per role
// (PRD FR-SEED-04; docs/providers/m365-mail.md §3). Each permission is the least privileged one
// that the Graph v1.0 pages of every endpoint the role calls (Endpoints) list for application
// access.
func ScopeManifest() provider.ScopeManifest {
	return provider.ScopeManifest{
		Provider: Name, Version: ScopeManifestVersion,
		Roles: []provider.RoleScopes{
			{Role: provider.RoleSeed, Identity: "seeder app registration (application permission), scoped to the test mailbox with RBAC for Applications",
				Scopes: []provider.DeclaredScope{{
					Name: ScopeMailReadWrite,
					Why: "create folder, create, update, delete and move message, add attachment, read back by ID; " +
						"add attachment lists Mail.ReadWrite as least privileged with no alternative",
					Doc: DocAddAttachment, Accessed: "2026-12-16",
				}}},
			{Role: provider.RoleCollect, Identity: "collector app registration (application permission), scoped to the test mailbox with RBAC for Applications",
				Scopes: []provider.DeclaredScope{{
					Name: ScopeMailRead,
					Why: "list and get attachments (Mail.Read is the only application permission listed); folder listing " +
						"accepts Mail.ReadBasic.All, which excludes the body and attachments (" + DocAppRBAC + ")",
					Doc: DocListAttachments, Accessed: "2026-12-16",
				}}},
			{Role: provider.RoleVerify, Identity: "the collector app registration: the campaign verifies with the provider instance it collects with, so verification adds no identity and no permission",
				Scopes: []provider.DeclaredScope{{
					Name: ScopeMailRead,
					Why: "get message by ID ($select=id,parentFolderId) for the seed read-back and the stability re-read; the page lists " +
						"Mail.ReadBasic.All and Mail.Read for application access. Mail.ReadBasic.All would suffice for these two " +
						"properties but needs a third app registration; the collector's Mail.Read is reused instead",
					Doc: DocGetMessage, Accessed: "2026-12-16",
				}}},
		},
		Observation: "not observed: the client-credentials token response carries only token_type, expires_in and " +
			"access_token, and Microsoft says not to read tokens for an API you don't own (" + DocClientCredentials +
			", accessed 2026-12-16). An Exchange administrator checks the grants with Test-ServicePrincipalAuthorization (" +
			DocAppRBAC + "); the run records no granted permissions",
	}
}

// ScopeManifest implements provider.ScopeReporter.
func (p *Provider) ScopeManifest() provider.ScopeManifest { return ScopeManifest() }

// GrantedScopes implements provider.ScopeReporter. Granted application permissions are not
// observable without reading the access token (see ScopeManifest().Observation), so no role is
// reported and no SCOPE_EXCESS can be raised for this provider.
func (p *Provider) GrantedScopes(context.Context) ([]provider.GrantedScopes, error) {
	return []provider.GrantedScopes{}, nil
}
