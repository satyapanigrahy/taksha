"""Render the Spring Boot template into a new folder (port of internal/scaffold).
Placeholders are [[.Name]] so GitHub Actions ${{ }} stays literal. Files ending
.tmpl are rendered; paths always are."""
import re
from dataclasses import dataclass
from importlib import resources
from pathlib import Path

_NAME = re.compile(r"^[a-z][a-z0-9-]{1,38}[a-z0-9]$")
_GROUP = re.compile(r"^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$")
_PLACE = re.compile(r"\[\[\s*\.(\w+)\s*\]\]")


@dataclass
class Options:
    name: str
    group: str = "com.example"
    port: int = 8080

    def values(self) -> dict:
        if not _NAME.match(self.name):
            raise ValueError(f"service name \"{self.name}\" must be 3-40 chars of lowercase letters, digits and hyphens")
        if not _GROUP.match(self.group):
            raise ValueError(f"group \"{self.group}\" is not a valid Java package")
        pkg = self.group + "." + self.name.replace("-", "")
        return {"Name": self.name, "Group": self.group, "Port": str(self.port), "Package": pkg,
                "PackagePath": pkg.replace(".", "/"),
                "ClassPrefix": "".join(p[:1].upper() + p[1:] for p in self.name.split("-"))}


def _render(text: str, v: dict) -> str:
    def sub(m):
        if m.group(1) not in v:
            raise ValueError(f"unknown template field {m.group(1)}")
        return v[m.group(1)]
    return _PLACE.sub(sub, text)


def render(tmpl: str, dest, o: Options) -> list:
    v = o.values()
    dest = Path(dest)
    if dest.exists():
        raise FileExistsError(f"{dest} already exists; pick another directory")
    root = resources.files("tak").joinpath("templates", tmpl)
    written = []

    def walk(node, rel):
        for c in sorted(node.iterdir(), key=lambda x: x.name):
            r = f"{rel}/{c.name}" if rel else c.name
            if c.is_dir():
                walk(c, r)
                continue
            out = _render(r, v)
            data = c.read_bytes()
            if out.endswith(".tmpl"):
                out, data = out[:-5], _render(data.decode("utf-8"), v).encode("utf-8")
            p = dest / out
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_bytes(data)
            if p.name == "mvnw":
                p.chmod(0o755)
            written.append(out)
    walk(root, "")
    return written
