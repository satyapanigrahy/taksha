"""Detect a project's test command and read its coverage (port of internal/project)."""
import csv
import re
from pathlib import Path


def detect(d) -> tuple | None:
    d = Path(d)
    has = lambda n: (d / n).exists()
    if has("pom.xml"):
        return ("maven", ["./mvnw" if has("mvnw") else "mvn", "-B", "verify"])
    if has("build.gradle") or has("build.gradle.kts"):
        return ("gradle", ["./gradlew" if has("gradlew") else "gradle", "test"])
    if has("go.mod"):
        return ("go", ["go", "test", "-cover", "./..."])
    if has("package.json"):
        if has("pnpm-lock.yaml"):
            return ("pnpm", ["pnpm", "test"])
        if has("yarn.lock"):
            return ("yarn", ["yarn", "test"])
        return ("npm", ["npm", "test"])
    if has("pyproject.toml") or has("setup.py") or has("requirements.txt"):
        return ("python", ["python3", "-m", "pytest"])
    if has("Cargo.toml"):
        return ("rust", ["cargo", "test"])
    mk = d / "Makefile"
    if mk.exists() and any(l.startswith("test:") for l in mk.read_text(errors="ignore").splitlines()):
        return ("make", ["make", "test"])
    return None


def coverage(d, kind: str, output: str) -> str:
    d = Path(d)
    if kind in ("maven", "gradle"):
        for f in ("target/site/jacoco/jacoco.csv", "build/reports/jacoco/test/jacocoTestReport.csv"):
            p = d / f
            if p.exists():
                rows = list(csv.DictReader(p.open(encoding="utf-8")))
                miss = sum(int(r["LINE_MISSED"]) for r in rows)
                cov = sum(int(r["LINE_COVERED"]) for r in rows)
                if miss + cov:
                    return f"{100 * cov / (miss + cov):.1f}% of lines (JaCoCo)"
    if kind == "go":
        v = [float(x) for x in re.findall(r"coverage: ([0-9.]+)% of statements", output)]
        if v:
            return f"{sum(v) / len(v):.1f}% of statements"
    return ""
