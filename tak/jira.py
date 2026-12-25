"""Read a Jira ticket with the person's own token (port of internal/jira)."""
import base64
import json
import os
import re
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass

_KEY = re.compile(r"^[A-Z][A-Z0-9_]+-[0-9]+$")
NO_ACCESS = ("tak cannot read Jira yet: set JIRA_URL (e.g. https://yourcompany.atlassian.net), JIRA_EMAIL and "
             "JIRA_API_TOKEN (create one at https://id.atlassian.com/manage-profile/security/api-tokens), "
             "or JIRA_PAT for Jira Server/Data Center")


class JiraError(Exception):
    pass


@dataclass
class Issue:
    key: str
    summary: str = ""
    description: str = ""
    url: str = ""

    def prompt(self) -> str:
        p = f"Implement Jira {self.key}: {self.summary}"
        if self.description.strip():
            p += ". Details from the ticket: " + self.description.strip()
        return p


def key(ref: str) -> tuple:
    """Return (issue key, base url) from a key or a link; ('', '') if neither."""
    ref = ref.strip()
    u = urllib.parse.urlparse(ref)
    if u.scheme and u.netloc:
        base = f"{u.scheme}://{u.netloc}"
        for part in reversed(u.path.strip("/").split("/")):
            if _KEY.match(part.upper()):
                return part.upper(), base
        q = urllib.parse.parse_qs(u.query).get("selectedIssue", [""])[0].upper()
        return (q, base) if _KEY.match(q) else ("", "")
    return (ref.upper(), "") if _KEY.match(ref.upper()) else ("", "")


def fetch(ref: str) -> Issue:
    k, base = key(ref)
    if not k:
        raise JiraError(f"\"{ref}\" is not a Jira issue key or link")
    base = base or os.environ.get("JIRA_URL", "").rstrip("/")
    email, token, pat = (os.environ.get(n, "") for n in ("JIRA_EMAIL", "JIRA_API_TOKEN", "JIRA_PAT"))
    if not base or not (pat or (email and token)):
        raise JiraError(NO_ACCESS)
    req = urllib.request.Request(f"{base}/rest/api/2/issue/{urllib.parse.quote(k)}?fields=summary,description",
                                 headers={"Accept": "application/json"})
    req.add_header("Authorization", f"Bearer {pat}" if pat else
                   "Basic " + base64.b64encode(f"{email}:{token}".encode()).decode())
    try:
        with urllib.request.urlopen(req, timeout=15) as r:
            f = json.load(r)["fields"]
    except urllib.error.HTTPError as e:
        if e.code in (401, 403):
            raise JiraError(f"Jira refused access to {k} (HTTP {e.code}); check JIRA_EMAIL and JIRA_API_TOKEN")
        if e.code == 404:
            raise JiraError(f"Jira has no issue {k} you can see")
        raise JiraError(f"Jira answered HTTP {e.code} for {k}")
    except (urllib.error.URLError, OSError) as e:
        raise JiraError(f"could not reach Jira: {e}")
    return Issue(k, f.get("summary") or "", f.get("description") or "", f"{base}/browse/{k}")
