"""What a described change touches (port of internal/footprint): the agent's
read-only plan of existing resources to connect to, and the saved run."""
import json
import time
from dataclasses import asdict, dataclass, field
from pathlib import Path

AWS, REPO, GITHUB = "aws", "repo", "github"
PENDING, EXISTING, TAK, YOU, DONE = "pending", "existing", "tak", "you", "done"


@dataclass
class Item:
    group: str = AWS
    kind: str = "resource"
    name: str = ""
    detail: str = ""
    status: str = PENDING
    existing: str = ""

    def guide(self) -> str:
        s = f"Create {self.kind}"
        if self.name:
            s += f" named {self.name}"
        if self.detail:
            s += f" ({self.detail})"
        return s


@dataclass
class Footprint:
    intent: str = "other"
    items: list = field(default_factory=list)
    unsure: bool = False
    note: str = ""
    needs: list = field(default_factory=list)

    def aws_items(self) -> list:
        return [i for i, it in enumerate(self.items) if it.group == AWS]


def instruction(prompt: str) -> str:
    return ("You are the planning step of a tool that connects an existing service to EXISTING cloud resources. "
            "The tool never creates or changes cloud resources: a company's cloud team does that. "
            "Do not change any files and do not run commands. Be brief. "
            "Read the user's request below and answer with one JSON object and nothing else, in this shape: "
            '{"intent":"new|change|publish|deploy|other","unsure":false,"note":"one short sentence","items":[{"group":"aws|repo|github","kind":"postgres","name":"suggested-name","detail":""}],"needs":["short access someone must grant"]}. '
            '"items" with group "aws" are ONLY the existing resources the service must connect to (a database, queue, bucket, secret, cache, topic), at most 5, with no detail. '
            'Never list IAM roles, security groups, networking, log groups or anything that would be created or changed in the cloud as items: put the access the service needs in "needs" (at most 4 short phrases, for example "read access to the database secret", "network access from the service to the database"). '
            'Group "repo" items are the code and config changes in the service\'s repo, at most 4, short names only (for example "database driver", "connection code", "config"). '
            'Set "unsure" to true only if the request is too vague to tell what to connect to. '
            "intent: new = build a new service, change = change an existing service, publish = push existing code to GitHub, deploy = run or deploy it in the cloud, other = anything else.\n\nUser's request:\n" + prompt)


def parse(out: str) -> Footprint:
    i, j = out.find("{"), out.rfind("}")
    if i < 0 or j <= i:
        raise ValueError("the agent did not answer with a plan")
    try:
        d = json.loads(out[i:j + 1])
    except ValueError as e:
        raise ValueError(f"could not read the agent's plan: {e}")
    intent = str(d.get("intent", "")).strip().lower()
    f = Footprint(intent if intent in ("new", "change", "publish", "deploy", "other") else "other",
                  unsure=bool(d.get("unsure")), note=d.get("note") or "", needs=list(d.get("needs") or [])[:6])
    for x in d.get("items") or []:
        g = str(x.get("group", "")).strip().lower()
        f.items.append(Item(g if g in (AWS, REPO, GITHUB) else AWS, str(x.get("kind", "")).strip() or "resource",
                            x.get("name", ""), x.get("detail", ""), PENDING))
    return f


def classify(prompt: str, ask) -> Footprint:
    return parse(ask(instruction(prompt)))


def tak_can_create(kind: str) -> bool:
    return kind.lower() in ("ecs-service", "ecs", "container-service", "app-runner")


@dataclass
class Run:
    prompt: str = ""
    footprint: Footprint = field(default_factory=Footprint)
    saved: float = 0.0

    def waiting(self) -> list:
        return [i for i, it in enumerate(self.footprint.items) if it.status == YOU]


def _file(root) -> Path:
    return Path(root) / ".taksha" / "run.json"


def save(root, r: Run) -> None:
    r.saved = time.time()
    p = _file(root)
    p.parent.mkdir(parents=True, exist_ok=True)
    p.write_text(json.dumps(asdict(r), indent=2), encoding="utf-8")
    p.chmod(0o600)


def load(root):
    try:
        d = json.loads(_file(root).read_text(encoding="utf-8"))
        fp = d["footprint"]
        r = Run(d["prompt"], Footprint(fp["intent"], [Item(**i) for i in fp["items"]], fp["unsure"], fp["note"], fp["needs"]), d["saved"])
    except (OSError, ValueError, KeyError, TypeError):
        return None
    return r if r.prompt else None


def clear(root) -> None:
    _file(root).unlink(missing_ok=True)
