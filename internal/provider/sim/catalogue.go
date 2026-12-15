package sim

import "github.com/hassaankhalid225/evidence-mesh/internal/model"

// Catalogue is the kind catalogue of the simulated provider. It deliberately covers the three
// evidence domains EvidenceMesh supports (mail, chat, files) so the engine is exercised end to end
// offline. Real providers declare their own catalogues from documented API behaviour.
func Catalogue() model.Catalogue {
	str := func(name string, mode model.ExpectMode) model.FieldSpec {
		return model.FieldSpec{Name: name, Type: model.String, Mode: mode, Settable: true}
	}
	return model.Catalogue{
		"mail.folder":  {Kind: "mail.folder"},
		"chat.channel": {Kind: "chat.channel"},
		"file.folder":  {Kind: "file.folder"},

		"mail.message": {
			Kind: "mail.message",
			Fields: []model.FieldSpec{
				{Name: "subject", Type: model.String, Mode: model.Exact, Marker: true, Settable: true},
				{Name: "body", Type: model.String, Mode: model.Normalized, Normalizer: "text/v1", Settable: true},
				str("from", model.Exact),
				{Name: "to", Type: model.StringList, Mode: model.Exact, Settable: true},
				{Name: "sentAt", Type: model.Time, Mode: model.Tolerance, ToleranceSeconds: 0, PrecisionMillis: 1, Settable: true},
				{Name: "receivedAt", Type: model.Time, Mode: model.Captured},
				{Name: "messageId", Type: model.String, Mode: model.Captured},
			},
			ChildKinds:    []string{"mail.attachment"},
			Lifecycle:     []string{"delete", "restore", "move"},
			Observability: model.Observability{DeletedVisible: true},
		},
		"mail.attachment": {
			Kind: "mail.attachment",
			Fields: []model.FieldSpec{
				{Name: "name", Type: model.String, Mode: model.Exact, Marker: true, Settable: true},
				str("contentType", model.Exact),
				{Name: "sha256", Type: model.String, Mode: model.Exact, Settable: true},
				{Name: "size", Type: model.Int, Mode: model.Exact, Settable: true},
			},
		},

		"chat.message": {
			Kind: "chat.message",
			Fields: []model.FieldSpec{
				{Name: "text", Type: model.String, Mode: model.Exact, Marker: true, Settable: true},
				str("author", model.Exact),
				{Name: "postedAt", Type: model.Time, Mode: model.Captured},
			},
			ChildKinds:    []string{"chat.reaction"},
			Lifecycle:     []string{"edit", "delete", "react", "unreact"},
			Observability: model.Observability{EditFlag: true, EditHistory: true, DeletedVisible: true},
			Ordered:       true,
		},
		"chat.reaction": {
			Kind: "chat.reaction",
			Fields: []model.FieldSpec{
				{Name: "emoji", Type: model.String, Mode: model.Exact, Marker: true, Settable: true},
				str("user", model.Exact),
			},
		},

		"file.document": {
			Kind: "file.document",
			Fields: []model.FieldSpec{
				{Name: "name", Type: model.String, Mode: model.Exact, Marker: true, Settable: true},
				{Name: "sha256", Type: model.String, Mode: model.Exact, Settable: true},
				{Name: "size", Type: model.Int, Mode: model.Exact, Settable: true},
				{Name: "modifiedAt", Type: model.Time, Mode: model.Presence},
			},
			ChildKinds:    []string{"file.version"},
			Lifecycle:     []string{"addVersion", "delete", "restore", "move"},
			Observability: model.Observability{DeletedVisible: true},
		},
		"file.version": {
			Kind: "file.version",
			Fields: []model.FieldSpec{
				{Name: "sha256", Type: model.String, Mode: model.Exact, Marker: true, Settable: true},
				{Name: "size", Type: model.Int, Mode: model.Exact, Settable: true},
			},
		},
	}
}
