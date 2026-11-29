# Taksha: notes for Claude

- Go module `github.com/satyapanigrahy/taksha`, CLI in `cmd/tak`, logic in `internal/`. Standard library only; do not add dependencies without asking.
- Templates live in `templates/<name>/` and are embedded via `assets.go`. Template delimiters are `[[ ]]` (not `{{ }}`) so GitHub Actions `${{ }}` stays literal. Files ending `.tmpl` are rendered; paths are always rendered.
- Before committing: `gofmt -l .` must be empty, `go vet ./...`, `go test ./...`, `bash hooks/guard_test.sh`.
- Gates: any new step that changes a repo or cloud resources must go through `internal/gate` and be added to the hook's `ask` pattern and the `approval-gates` skill table.
- Work on feature branches and open PRs; never push to `main`.
