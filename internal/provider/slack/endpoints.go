package slack

import "github.com/hassaankhalid225/evidence-mesh/internal/provider"

// Endpoints is the Slack Web API allow-list of this provider (PRD FR-REC-02): every method the
// collector, the seeder and the seed verifier may call, each with the reference page it is taken from. Web API paths
// are "/" + the method name, relative to the configured API root (DefaultBaseURL, base path
// "/api"). File paths are relative to an allow-listed file host (FileHosts, checked separately):
// their shape is whatever url_private or files.getUploadURLExternal returned, so any path is
// accepted there, for the one HTTP method each role needs. Every request is checked against it
// before it is sent; endpoints_test.go checks every method name the source uses.
func Endpoints() provider.AllowList {
	entry := func(role provider.Role, method, name, doc string) provider.Endpoint {
		return provider.Endpoint{Role: role, Origin: provider.OriginAPI, Method: method, Path: "/" + name, Doc: doc}
	}
	return provider.AllowList{
		Provider: Name,
		Origins:  map[string]string{provider.OriginAPI: DefaultBaseURL, provider.OriginFiles: "https://" + DefaultFileHost},
		Endpoints: []provider.Endpoint{
			// Collection: channel history and thread replies; file bytes from url_private.
			entry(provider.RoleCollect, "GET", "conversations.history", DocHistory),
			entry(provider.RoleCollect, "GET", "conversations.replies", DocReplies),
			{Role: provider.RoleCollect, Origin: provider.OriginFiles, Method: "GET", Path: "/{urlPrivate...}", Doc: DocWorkingWithFiles},
			// Seeding, file upload and the seeder's read-back.
			entry(provider.RoleSeed, "GET", "conversations.info", DocConversationInfo),
			entry(provider.RoleSeed, "POST", "chat.postMessage", DocPostMessage),
			entry(provider.RoleSeed, "POST", "chat.update", DocUpdate),
			entry(provider.RoleSeed, "POST", "chat.delete", DocDelete),
			entry(provider.RoleSeed, "POST", "reactions.add", DocReactionsAdd),
			entry(provider.RoleSeed, "POST", "reactions.remove", DocReactionsRemove),
			entry(provider.RoleSeed, "POST", "files.getUploadURLExternal", DocGetUploadURL),
			entry(provider.RoleSeed, "POST", "files.completeUploadExternal", DocCompleteUpload),
			entry(provider.RoleSeed, "GET", "files.info", DocFilesInfo),
			entry(provider.RoleSeed, "GET", "conversations.history", DocHistory),
			entry(provider.RoleSeed, "GET", "conversations.replies", DocReplies),
			{Role: provider.RoleSeed, Origin: provider.OriginFiles, Method: "POST", Path: "/{uploadURL...}", Doc: DocWorkingWithFiles},
			// Seed verification and the stability re-read (verify.go): one message by channel and ts.
			entry(provider.RoleVerify, "GET", "conversations.history", DocHistory),
			entry(provider.RoleVerify, "GET", "conversations.replies", DocReplies),
		},
	}
}
