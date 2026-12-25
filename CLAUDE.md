# Taksha: notes for Claude

- Python 3.12+ package `tak/` (CLI entry `tak.cli:main`). Standard library only; do not add dependencies without asking. There is no Go any more.
- Templates live in `tak/templates/<name>/` and ship as package data (see `pyproject.toml`). Template delimiters are `[[ ]]` (not `{{ }}`) so GitHub Actions `${{ }}` stays literal. Files ending `.tmpl` are rendered; paths are always rendered.
- Before committing: `bash test/run-all.sh --quick` must pass (compile, unit, end-to-end, hook, install and plugin checks). Add an end-to-end test in `test/e2e/` for every new command or gate.
- Gates: any new step that changes a repo or cloud resources must call `gate.Gate.ask` (`tak/gate.py`) (it stops and waits for `tak approve`) and be added to the `approval-gates` skill table. Give each request a `Ref` so an approval covers only that step.
- Work on feature branches and open PRs; never push to `main`.
