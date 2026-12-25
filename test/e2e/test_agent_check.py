"""tak agent loop and tak check (end to end). Push gate is covered in test_core."""
import json
import os
import subprocess
import sys
import unittest

from harness import E2E


class AgentLoop(E2E):
    def test_asks_cloud_and_changes_nothing(self):
        self.mkdir("svc")
        self.git("svc", "init", "-q", "-b", "main")
        self.write("svc/app.yaml", "db: none\n")
        replies = os.path.join(self.root, "replies.txt")
        self.write("replies.txt", "\n".join([
            '{"plan":["ask cloud","look at files"],"tools":["choose_cloud","list_files"]}',
            '{"tool":"list_files","args":{"path":"."}}',
            '{"tool":"choose_cloud"}',
            '{"tool":"list_files","args":{"path":"."}}',
            '{"done":"Cloud is aws; create the db first."}',
        ]) + "\n")
        r = self.tak("svc", "agent", "connect svc to postgres", stdin="y\nAWS\ny\n", extra={"FAKE_AGENT_REPLIES": replies})
        self.want_code(r, 0)
        self.want_out(r, "Approve this plan?", "Which cloud is this on?", "Cloud is aws", "Nothing was changed")
        self.assertNotIn("AGENT_NOTES", self.git("svc", "status", "--porcelain"))
        self.assertIn('"kind":"done"', self.read("svc/.taksha/agent-log.jsonl"))


class Check(E2E):
    def test_runs_the_connection_check_only_after_approval(self):
        self.mkdir("svc")
        self.git("svc", "init", "-q", "-b", "main")
        self.write("svc/Makefile", "test:\n\t@echo db_check=[$$TAKSHA_DB_CHECK]\n")
        r = self.tak("svc", "check")
        self.want_code(r, 3)
        self.want_out(r, "== Gate: check ==", "reads one row", "tak never sees them")
        self.not_out(r, "db_check=")
        r = self.tak("svc", "approve")
        self.want_code(r, 0)
        self.want_out(r, "db_check=[1]", "The connection check passed.")
        self.want_out(self.tak("svc", "test"), "db_check=[]")

    def test_failure_is_reported(self):
        self.mkdir("svc")
        self.git("svc", "init", "-q", "-b", "main")
        self.write("svc/Makefile", "test:\n\t@echo cannot reach db; exit 1\n")
        self.tak("svc", "check")
        r = self.tak("svc", "approve")
        self.want_code(r, 1)
        self.want_out(r, "the connection check failed")


if __name__ == "__main__":
    unittest.main()
