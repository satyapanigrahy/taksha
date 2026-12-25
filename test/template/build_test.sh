#!/usr/bin/env bash
# Scaffolds a service with `tak new` and builds it with Maven: compiles,
# runs its tests (/health and /hello), and packages the jar.
# Needs Java 21 and Maven; the first run downloads dependencies (a few minutes).
# Exit 0 = pass, 1 = fail, 77 = skipped.
set -u
repo="$(cd "$(dirname "$0")/../.." && pwd)"
command -v mvn >/dev/null || { echo "skip: maven not installed"; exit 77; }
command -v java >/dev/null || { echo "skip: java not installed"; exit 77; }
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=test@example.com GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=test@example.com

(cd "$repo" && PYTHONPATH="$repo" python3 -m tak new sample-api --dir "$work" --group io.taksha) >/dev/null || { echo "FAIL: tak new"; exit 1; }
cd "$work/sample-api" || exit 1
if ! mvn -q -B verify > "$work/mvn.log" 2>&1; then
  echo "FAIL: mvn verify"; tail -40 "$work/mvn.log"; exit 1
fi
grep -h "Tests run" target/surefire-reports/*.txt
ls target/sample-api-*.jar >/dev/null || { echo "FAIL: no jar built"; exit 1; }
[ -s target/site/jacoco/jacoco.csv ] || { echo "FAIL: no JaCoCo coverage report"; exit 1; }
echo "template: generated service builds and its tests pass"
