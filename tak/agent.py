"""Run an AI coding agent on a feature branch (port of internal/agent).
tak does not write code itself: it hands the prompt to an agent the person
already has, limited to editing files in one folder. Pushing, PRs and merges
stay behind gates."""
import hashlib
import os
import shutil
import subprocess
from dataclasses import dataclass

ENV = "TAKSHA_AGENT"
TRAILER = "Taksha-Prompt"

CLAUDE_TOOLS = ["Read", "Edit", "Write", "Glob", "Grep", "Bash(mvn:*)", "Bash(./mvnw:*)", "Bash(gradle:*)",
                "Bash(./gradlew:*)", "Bash(go build:*)", "Bash(go test:*)", "Bash(go vet:*)", "Bash(gofmt:*)",
                "Bash(npm test:*)", "Bash(npm run:*)", "Bash(python3 -m pytest:*)", "Bash(cargo test:*)",
                "Bash(ls:*)", "Bash(cat:*)"]


@dataclass
class Preset:
    name: str
    label: str
    bin: str
    spec: str
    install: str


PRESETS = [
    Preset("claude", "Claude Code (Anthropic)", "claude", "",
           "npm install -g @anthropic-ai/claude-code (or on Windows: irm https://claude.ai/install.ps1 | iex), then run `claude` once to sign in"),
    Preset("gemini", "Gemini CLI (Google)", "gemini", "gemini --approval-mode auto_edit -p {prompt}",
           "npm install -g @google/gemini-cli, then run `gemini` once to sign in"),
    Preset("codex", "Codex CLI (OpenAI, ChatGPT)", "codex", "codex exec --full-auto {prompt}",
           "npm install -g @openai/codex, then run `codex` once to sign in"),
    Preset("copilot", "GitHub Copilot CLI", "copilot",
           "copilot --allow-all-tools --deny-tool shell(git) --deny-tool shell(gh) -p {prompt}",
           "npm install -g @github/copilot, then run `copilot` once to sign in"),
]

_selected = ""


def select(s: str) -> None:
    global _selected
    _selected = s.strip()


def _spec() -> str:
    return _selected or os.environ.get(ENV, "").strip()


def _preset(name):
    return next((p for p in PRESETS if p.name == name), None)


def current() -> str:
    s = _spec()
    return s.split()[0] if s else "claude"


def installed(which=shutil.which) -> list:
    return [p.name for p in PRESETS if which(p.bin)]


def command(prompt: str) -> tuple:
    s = _spec()
    if s in ("", "claude"):
        return "claude", ["-p", prompt, "--permission-mode", "acceptEdits", "--allowedTools", ",".join(CLAUDE_TOOLS)]
    p = _preset(s)
    if p:
        s = p.spec
    f = s.split()
    args, replaced = f[1:], False
    for i, a in enumerate(args):
        if "{prompt}" in a:
            args[i], replaced = a.replace("{prompt}", prompt), True
    if not replaced:
        args.append(prompt)
    return f[0], args


def name() -> str:
    return command("")[0]


def check() -> None:
    b = name()
    if shutil.which(b):
        return
    p = _preset(current())
    msg = (f"{p.label} is not installed. To install it: {p.install}." if p
           else f"{b} (your custom agent) is not installed or not on PATH.")
    msg += f"\nOr pick another AI coding agent with --agent <name> (or set {ENV}):"
    msg += "".join(f"\n  {q.name:<8} {q.label}" for q in PRESETS)
    raise RuntimeError(msg + "\nOr leave out --prompt to use the starter template without AI.")


def instructions(prompt, kind, branch, test_cmd="", new_service=False) -> str:
    head = (f"This folder holds a freshly scaffolded {kind} service on git branch {branch}. Build the service the user describes below on top of it.\n\n"
            if new_service else
            f"This folder is an existing {kind} service on git branch {branch}. Make the change the user describes below.\n\n")
    rules = ["Only change files inside this folder.",
             "Do not run git commit, git push, gh, terraform or any cloud CLI. Taksha commits your work and a person approves every push, PR and merge.",
             "Add or update tests for what you build, and keep existing tests passing."]
    if test_cmd:
        rules.append(f"Run `{test_cmd}` before you finish and fix any failures.")
    rules += ["Never put secrets, keys or passwords in the code; read them from environment variables.",
              "Finish with a short summary of what you changed."]
    return head + "User's request:\n" + prompt + "\n\nRules:\n" + "".join(f"- {r}\n" for r in rules)


def one_line(s: str) -> str:
    return " ".join(s.split())


def prompt_id(prompt: str) -> str:
    return hashlib.sha256(prompt.strip().encode()).hexdigest()[:12]


def subject(prompt: str) -> str:
    s = one_line(prompt)
    return s[:57].strip() + "..." if len(s) > 60 else s


_SIGNED_OUT = ("not logged in", "please run /login", "not authenticated", "please log in", "please login",
               "login required", "authentication required", "no api key", "invalid api key", "unauthorized")


def signed_out(s: str) -> bool:
    s = s.lower()
    return any(m in s for m in _SIGNED_OUT)


def _detail(s: str) -> str:
    s = s.strip()
    if not s:
        return " (it printed nothing)"
    return "\nIt said: " + ("..." + s[-400:] if len(s) > 400 else s)


def _via_stdin(bin_, args, prompt):
    """Move the prompt of `claude -p <prompt>` to stdin: Windows cmd.exe mangles quotes in argv."""
    if bin_ == "claude":
        for i in range(len(args) - 1):
            if args[i] == "-p" and args[i + 1] == prompt:
                return args[:i + 1] + args[i + 2:], prompt
    return args, None


def _run(bin_, args, prompt, cwd=None, stream=None):
    args, stdin = _via_stdin(bin_, args, prompt)
    env = dict(os.environ, TAKSHA_AGENT_RUN="1")  # a tak the agent runs never asks gates at a terminal
    try:
        p = subprocess.run([bin_, *args], input=stdin, text=True, cwd=cwd, env=env,
                           stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    except OSError as e:
        raise RuntimeError(f"the coding agent ({bin_}) could not start: {e}")
    if stream:
        stream(p.stdout)
    if p.returncode:
        if signed_out(p.stdout):
            raise RuntimeError(f"the coding agent ({bin_}) is not signed in. Run `{bin_}` once in a terminal and sign in "
                               f"(in Claude Code, type /login), then run the same tak command again; nothing was committed")
        raise RuntimeError(f"the coding agent ({bin_}) failed: exit {p.returncode}{_detail(p.stdout)}")
    return p.stdout


def run(directory, instr: str, stream=None) -> None:
    b, a = command(one_line(instr))
    _run(b, a, one_line(instr), cwd=directory, stream=stream)


def query(prompt: str) -> str:
    """Ask a question; Claude gets read-only tools."""
    if _spec() in ("", "claude"):
        return _run("claude", ["-p", one_line(prompt), "--allowedTools", "Read,Glob,Grep"], one_line(prompt))
    b, a = command(one_line(prompt))
    return _run(b, a, one_line(prompt))


def think(prompt: str) -> str:
    """Ask for a decision with no tools at all: only text comes back."""
    if _spec() in ("", "claude"):
        return _run("claude", ["-p", one_line(prompt), "--disallowedTools",
                               "Bash,Edit,Write,Read,Glob,Grep,WebFetch,WebSearch,NotebookEdit"], one_line(prompt))
    b, a = command(one_line(prompt))
    return _run(b, a, one_line(prompt))
