package gmail

import "github.com/hassaankhalid225/evidence-mesh/internal/provider"

// Endpoints is the Gmail API allow-list of this provider (PRD FR-REC-02): every endpoint the
// collector, the seeder, the seed verifier and the token source may call, each with the reference page it is taken
// from. API paths are relative to the configured origin (DefaultBaseURL, no base path); the token
// path is relative to the token service. Every request is checked against it before it is sent;
// endpoints_test.go checks every path the source builds.
func Endpoints() provider.AllowList {
	entry := func(role provider.Role, method, path, doc string) provider.Endpoint {
		return provider.Endpoint{Role: role, Origin: provider.OriginAPI, Method: method, Path: path, Doc: doc}
	}
	const user = "/gmail/v1/users/{userId}"
	return provider.AllowList{
		Provider: Name,
		Origins:  map[string]string{provider.OriginAPI: DefaultBaseURL, provider.OriginAuth: DefaultTokenURL},
		Endpoints: []provider.Endpoint{
			// Collection: mailbox profile (historyId), label totals, listing, message and
			// attachment bodies, history (recipe "history").
			entry(provider.RoleCollect, "GET", user+"/profile", DocGetProfile),
			entry(provider.RoleCollect, "GET", user+"/labels/{id}", DocLabelsGet),
			entry(provider.RoleCollect, "GET", user+"/messages", DocList),
			entry(provider.RoleCollect, "GET", user+"/messages/{id}", DocGet),
			entry(provider.RoleCollect, "GET", user+"/messages/{messageId}/attachments/{id}", DocAttachmentsGet),
			entry(provider.RoleCollect, "GET", user+"/history", DocHistoryList),
			// Seeding and the seeder's read-back by ID.
			entry(provider.RoleSeed, "POST", user+"/labels", DocLabelsCreate),
			entry(provider.RoleSeed, "POST", "/upload"+user+"/messages", DocInsert),
			entry(provider.RoleSeed, "POST", user+"/messages/{id}/trash", DocTrash),
			entry(provider.RoleSeed, "POST", user+"/messages/{id}/untrash", DocUntrash),
			entry(provider.RoleSeed, "POST", user+"/messages/{id}/modify", DocModify),
			entry(provider.RoleSeed, "GET", user+"/messages/{id}", DocGet),
			entry(provider.RoleSeed, "GET", user+"/profile", DocGetProfile),
			// Seed verification and the stability re-read (verify.go): one message by ID.
			entry(provider.RoleVerify, "GET", user+"/messages/{id}", DocGet),
			// Token request (service account JWT bearer grant).
			{Role: provider.RoleAuth, Origin: provider.OriginAuth, Method: "POST", Path: "/token", Doc: DocServiceAccount},
		},
	}
}
