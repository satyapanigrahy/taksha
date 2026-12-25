# Agentic tak (`tak agent`), step 1

`tak agent "<goal>"` runs a loop: a model picks one read-only tool, tak runs it, the result goes back, repeat until done. Design: https://claude.ai/artifact/S1Nv1D1xLX21xG2rzjVM84

Guardrails are Python code in `tak/loop.py`, not prompt text:
- The model has no tools of its own (`agent.Think`); tak runs every tool.
- Step 1 tools are read-only: `ask_user`, `choose_cloud`, `list_files`, `read_file` (inside the project, no secrets), `aws_read` (allow-list of describe/list calls; no `get-secret-value`).
- Cloud tools refuse until `choose_cloud` has asked the person and they confirmed. Never assumed.
- The plan must be approved first; a tool outside it needs a new yes.
- 15 steps or about 200k prompt characters, then it asks to go on.
- Every decision is appended to `.taksha/agent-log.jsonl`.
- Changes (code, PR, deploy) are not tools yet. When added, each goes through `gate.Ask` with its own `Ref`.

The fixed guided flow (`tak`) is unchanged and stays the fallback.
