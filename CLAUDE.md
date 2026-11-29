# Taksha: notes for Claude

- Go module `github.com/satyapanigrahy/taksha`, CLI in `cmd/tak`, logic in `internal/`. Standard library only; do not add dependencies without asking.
- Templates live in `templates/<name>/` and are embedded via `assets.go`. Template delimiters are `[[ ]]` (not `{{ }}`) so GitHub Actions `${{ }}` stays literal. Files ending `.tmpl` are rendered; paths are always rendered.
- Before committing: `bash test/run-all.sh --quick` must pass (format, vet, unit, end-to-end, hook, install and plugin checks). Add an end-to-end test in `test/e2e/` for every new command or gate.
- Gates: any new step that changes a repo or cloud resources must call `gate.Ask` (it stops and waits for `tak approve`) and be added to the `approval-gates` skill table. Give each request a `Ref` so an approval covers only that step.
- Work on feature branches and open PRs; never push to `main`.
