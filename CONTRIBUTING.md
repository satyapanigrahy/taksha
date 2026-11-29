# Contributing

Thanks for helping build Taksha.

1. Open an issue first for anything larger than a small fix.
2. Fork, create a feature branch, and keep the change focused.
3. Run `gofmt -l .`, `go vet ./...`, `go test ./...` and `bash hooks/guard_test.sh`.
4. Sign off every commit (see below).
5. Open a PR describing what changed and why.

## Sign your commits (DCO)

Every commit must carry a `Signed-off-by` line. This certifies the
[Developer Certificate of Origin](https://developercertificate.org/): that you
wrote the change, or have the right to submit it, under the project's licence.

```bash
git commit -s -m "Fix retry in tak change pr"
# adds: Signed-off-by: Your Name <you@example.com>
```

By contributing you agree your work is licensed under Apache 2.0. The names
"Taksha" and "tak" are not part of that licence; see [TRADEMARKS.md](TRADEMARKS.md).

Good first issues: a Node or Python service template, GitLab CI detection, more guardrail patterns.
