"""Generate CI, security and release workflows (port of internal/pipeline).
Placeholders are [[.Name]] so GitHub Actions ${{ }} stays literal."""
import re
from dataclasses import dataclass
from importlib import resources
from pathlib import Path

KINDS = ["ci", "security", "release"]
DIR = ".github/workflows"


@dataclass
class File:
    kind: str
    path: str
    purpose: str
    content: str
    skip: str = ""


def _setup(kind: str) -> str:
    java = '      - uses: actions/setup-java@v4\n        with:\n          distribution: temurin\n          java-version: "21"\n'

    def node(cache, install):
        return ('      - uses: actions/setup-node@v4\n        with:\n          node-version: "20"\n'
                f"          cache: {cache}\n      - run: {install}\n")
    return {
        "maven": java + "          cache: maven\n",
        "gradle": java + "      - uses: gradle/actions/setup-gradle@v4\n",
        "go": "      - uses: actions/setup-go@v5\n        with:\n          go-version-file: go.mod\n",
        "npm": node("npm", "npm ci"),
        "yarn": node("yarn", "yarn install --frozen-lockfile"),
        "pnpm": "      - uses: pnpm/action-setup@v4\n" + node("pnpm", "pnpm install --frozen-lockfile"),
        "python": ('      - uses: actions/setup-python@v5\n        with:\n          python-version: "3.12"\n'
                   "      - run: |\n          python -m pip install --upgrade pip\n"
                   "          if [ -f requirements.txt ]; then pip install -r requirements.txt; fi\n"
                   "          if [ -f pyproject.toml ]; then pip install -e .; fi\n          pip install pytest\n"),
        "rust": "      - uses: dtolnay/rust-toolchain@stable\n",
    }.get(kind, "")


def _codeql(kind: str) -> tuple:
    return {"maven": ("java-kotlin", "none"), "gradle": ("java-kotlin", "none"), "go": ("go", "autobuild"),
            "npm": ("javascript-typescript", "none"), "yarn": ("javascript-typescript", "none"),
            "pnpm": ("javascript-typescript", "none"), "python": ("python", "none")}.get(kind, ("", ""))


def _render(text: str, d: dict) -> str:
    # [[- if .CodeQL]] ... [[- end]]: trim the space before each tag, keep the block when set.
    def block(m):
        return m.group(1) if d["CodeQL"] else ""
    text = re.sub(r"\s*\[\[- if \.CodeQL\]\](.*?)\s*\[\[- end\]\]", lambda m: ("\n" + m.group(1).lstrip("\n")) if d["CodeQL"] else "", text, flags=re.S)
    return re.sub(r"\[\[\.(\w+)\]\]", lambda m: d[m.group(1)], text)


def _does_job(kind, lang, body) -> bool:
    has = lambda *ws: any(w in body for w in ws)
    if kind == "ci":
        return {"maven": has("mvn ", "mvnw "), "gradle": has("gradle ", "gradlew ", "setup-gradle"),
                "go": has("go test"), "npm": has("npm test", "npm run test"), "yarn": has("yarn test", "yarn run test"),
                "pnpm": has("pnpm test", "pnpm run test"), "python": has("pytest", "tox"),
                "rust": has("cargo test"), "make": has("make test")}.get(lang, False)
    if kind == "security":
        return has("codeql-action", "dependency-review-action")
    if kind == "release":
        return has("docker/build-push-action", "docker push")
    return False


def _existing(d) -> dict:
    out = {}
    w = Path(d) / DIR
    if w.is_dir():
        for p in sorted(w.iterdir()):
            if p.is_file() and p.suffix in (".yml", ".yaml"):
                out[p.name] = p.read_text(errors="ignore")
    return out


def generate(directory, project, base="main", only=None, force=False) -> list:
    """project is (kind, test_command) from project.detect."""
    kind, test = project
    base = base or "main"
    cq, cqb = _codeql(kind)
    d = {"Base": base, "Test": " ".join(test), "Setup": _setup(kind), "CodeQL": cq, "CodeQLBuild": cqb}
    existing = _existing(directory)
    files = []
    for k in KINDS:
        if only is not None and k not in only:
            continue
        purpose = {"ci": f"build and test ({d['Test']}) on every PR and push to {base}",
                   "security": "dependency review on PRs" + (f" and CodeQL code scanning ({cq})" if cq else "") + ", weekly too; public repos only",
                   "release": f"build the Docker image and push it to ghcr.io on {base} and v* tags"}[k]
        tmpl = resources.files("tak").joinpath("workflows", f"taksha-{k}.yml.tmpl").read_text(encoding="utf-8")
        f = File(k, f"{DIR}/taksha-{k}.yml", purpose, _render(tmpl, d))
        if not force:
            f.skip = _skip(directory, f, kind, existing)
        files.append(f)
    return files


def _skip(directory, f, lang, existing) -> str:
    if (Path(directory) / f.path).exists():
        return f"{f.path} already exists (use --force to replace it)"
    if f.kind == "release" and not (Path(directory) / "Dockerfile").exists():
        return "no Dockerfile in the repo root, so there is no image to release"
    for name in sorted(existing):
        if name.startswith("taksha-"):
            continue
        if _does_job(f.kind, lang, existing[name]):
            return f"{DIR}/{name} already does this (use --force to add Taksha's anyway)"
    return ""


def parse_only(s: str):
    if not s.strip():
        return None
    out = set()
    for k in (x.strip() for x in s.split(",")):
        if k not in KINDS:
            raise ValueError(f"unknown pipeline part \"{k}\"; use {', '.join(KINDS)}")
        out.add(k)
    return out
