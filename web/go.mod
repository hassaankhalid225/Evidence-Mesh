// This file only keeps Go tooling (go test ./..., go vet, golangci-lint, govulncheck) out of
// web/: some npm packages in web/node_modules ship Go files. web/ holds no Go code.
module github.com/hassaankhalid225/evidence-mesh/web

go 1.24
