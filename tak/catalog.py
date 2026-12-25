"""Integration catalog (port of internal/catalog): which existing cloud
resources a Spring Boot service can connect to, and what tak asks for each.
The hook for step 2 is `detect`: anything not in the catalog stops the run."""
from __future__ import annotations

import json
import re
from dataclasses import dataclass, field
from importlib import resources


def _data(name: str) -> dict:
    return json.loads(resources.files("tak").joinpath("data", name).read_text(encoding="utf-8"))


@dataclass
class Detection:
    clouds: list = field(default_factory=list)
    candidates: list = field(default_factory=list)
    specific: set = field(default_factory=set)
    unsupported: list = field(default_factory=list)


class Catalog:
    def __init__(self, data: dict, match: dict):
        self.data, self.match = data, match
        self.integrations = data["integrations"]
        self.questions = {q["id"]: q for q in data["questions"]}
        self.validate()

    @classmethod
    def load(cls) -> "Catalog":
        return cls(_data("catalog.json"), _data("match.json"))

    def validate(self) -> None:
        clouds = {c["id"] for c in self.data["clouds"]}
        seen = set()
        for i in self.integrations:
            if not i["id"] or i["id"] in seen:
                raise ValueError(f"bad or duplicate integration \"{i['id']}\"")
            seen.add(i["id"])
            if i["cloud"] not in clouds:
                raise ValueError(f"{i['id']}: unknown cloud \"{i['cloud']}\"")
            for q in i["questions"]:
                if q not in self.questions:
                    raise ValueError(f"{i['id']}: unknown question \"{q}\"")
                if not self.help_for(q, i):
                    raise ValueError(f"{i['id']}: no help for question \"{q}\"")

    def cloud_ids(self) -> list:
        return [c["id"] for c in self.data["clouds"]]

    def help_for(self, question: str, i: dict) -> str:
        h = self.data["help"].get(question, {})
        for k in (i["id"], f"{i['cloud']}/{i['category']}", i["cloud"], "any"):
            if h.get(k):
                return h[k]
        return ""

    def questions_for(self, i: dict) -> list:
        return [self.questions[q] for q in i["questions"]]

    def for_cloud(self, cloud: str) -> list:
        return sorted((i for i in self.integrations if i["cloud"] == cloud),
                      key=lambda i: (i["category"], i["name"]))

    def detect(self, text: str) -> Detection:
        t = " " + re.sub(r"[^a-z0-9]+", " ", text.lower()).strip() + " "
        has = lambda w: f" {w} " in t
        d = Detection()
        for cloud, ws in self.match["clouds"].items():
            if any(has(w) for w in ws):
                d.clouds.append(cloud)
        d.clouds.sort()
        cats = {cat for w, cat in self.match["generic"].items() if has(w) or has(w + "s")}
        d.unsupported = [u for u in self.match["unsupported"] if has(u)]
        for i in self.integrations:
            if any(has(k) for k in self.match["keywords"].get(i["id"], [])):
                d.specific.add(i["id"])
            if i["id"] in d.specific or i["category"] in cats:
                d.candidates.append(i)
        return d
