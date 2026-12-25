"""Deploy helpers: Terraform folder, cost note, plan summary (port of internal/deploy)."""
import json
import re
from dataclasses import dataclass, field
from importlib import resources
from pathlib import Path

CLOUDS = ["aws", "azure", "gcp"]


@dataclass
class Cloud:
    name: str
    label: str
    runtime: str
    region: str

    def cost_note(self, cpu_units: int, memory_mib: int) -> str:
        if self.name == "aws":
            return (f"about ${monthly_cost_usd(cpu_units, memory_mib):.0f} a month while it runs "
                    "(Fargate + public IP, us-east-1 prices; logs extra)")
        return (f"scales to zero when idle: about $0-5 a month for light use, mostly inside the "
                f"{self.runtime} free grant")


_CLOUDS = {"aws": Cloud("aws", "AWS", "ECS Fargate", "us-east-1"),
           "azure": Cloud("azure", "Azure", "Container Apps", "eastus"),
           "gcp": Cloud("gcp", "GCP", "Cloud Run", "us-central1")}


def lookup(name: str):
    return _CLOUDS.get(name.lower())


def dir_for(repo, cloud: str) -> Path:
    return Path(repo) / "deploy" / cloud


def write(dest, cloud: str) -> bool:
    """Copy the cloud's Terraform into dest. False when .tf files are already there."""
    dest = Path(dest)
    if list(dest.glob("*.tf")):
        return False
    src = resources.files("tak").joinpath("terraform", cloud)
    if not src.is_dir():
        raise ValueError(f"no Terraform for cloud \"{cloud}\"")
    dest.mkdir(parents=True, exist_ok=True)
    for f in src.iterdir():
        name = ".gitignore" if f.name == "gitignore.txt" else f.name
        (dest / name).write_bytes(f.read_bytes())
    return True


@dataclass
class Options:
    service: str
    image: str
    region: str
    port: int = 8080
    cpu: int = 256
    memory: int = 512
    budget_email: str = ""
    extra: list = field(default_factory=list)

    def vars(self) -> list:
        v = ["-var", f"service={self.service}", "-var", f"image={self.image}", "-var", f"region={self.region}",
             "-var", f"port={self.port}", "-var", f"cpu={self.cpu}", "-var", f"memory={self.memory}"]
        if self.budget_email:
            v += ["-var", "budget_email=" + self.budget_email]
        for kv in self.extra:
            v += ["-var", kv]
        return v


def service_name(s: str) -> str:
    s = re.sub(r"[^a-z0-9-]+", "-", s.lower()).strip("-")
    return s[:32].strip("-") if len(s) > 32 else s


_GH = re.compile(r"github\.com[:/]([^/]+)/([^/]+?)(\.git)?/?$")


def image_from_remote(url: str) -> str:
    m = _GH.search(url.strip())
    return f"ghcr.io/{m.group(1).lower()}/{m.group(2).lower()}:latest" if m else ""


def port_from_dockerfile(path) -> int:
    try:
        lines = Path(path).read_text(errors="ignore").splitlines()
    except OSError:
        return 0
    for line in lines:
        f = line.split()
        if len(f) >= 2 and f[0].upper() == "EXPOSE":
            try:
                return int(f[1].split("/")[0])
            except ValueError:
                continue
    return 0


@dataclass
class Summary:
    add: int = 0
    change: int = 0
    destroy: int = 0
    resources: list = field(default_factory=list)

    def none(self) -> bool:
        return self.add + self.change + self.destroy == 0

    def __str__(self) -> str:
        return f"{self.add} to add, {self.change} to change, {self.destroy} to destroy"


def parse_plan(b) -> Summary:
    try:
        p = json.loads(b)
    except ValueError as e:
        raise ValueError(f"reading the Terraform plan: {e}")
    s = Summary()
    for rc in p.get("resource_changes") or []:
        acts = set(rc.get("change", {}).get("actions") or [])
        a = rc["address"]
        if {"create", "delete"} <= acts:
            s.add += 1; s.destroy += 1; s.resources.append(f"-/+ {a} (replace)")
        elif "create" in acts:
            s.add += 1; s.resources.append(f"+ {a}")
        elif "delete" in acts:
            s.destroy += 1; s.resources.append(f"- {a}")
        elif "update" in acts:
            s.change += 1; s.resources.append(f"~ {a}")
    s.resources.sort()
    return s


def monthly_cost_usd(cpu_units: int, memory_mib: int) -> float:
    return 730 * (cpu_units / 1024 * 0.04048 + memory_mib / 1024 * 0.004445 + 0.005)
