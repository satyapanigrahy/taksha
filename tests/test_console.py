import http.client
import tempfile
import threading
import time
import unittest

from tak import console, gate


class ConsoleTests(unittest.TestCase):
    def setUp(self):
        self.d = tempfile.TemporaryDirectory()
        self.ran = []
        self.srv, self.c = console.serve(self.d.name, "tok123", "127.0.0.1", 0,
                                         lambda d, a, stdin, out: self.ran.append((d, a, stdin)) or out("done\n"))
        self.c.addr = f"127.0.0.1:{self.srv.server_address[1]}"
        threading.Thread(target=self.srv.serve_forever, daemon=True).start()

    def tearDown(self):
        self.srv.shutdown()
        self.d.cleanup()

    def req(self, method, path, body=None, cookie=True, host=None, headers=None):
        conn = http.client.HTTPConnection("127.0.0.1", self.srv.server_address[1])
        h = {"Host": host or self.c.addr, **(headers or {})}
        if cookie:
            h["Cookie"] = "taksha_console=tok123"
        if body:
            h["Content-Type"] = "application/x-www-form-urlencoded"
        conn.request(method, path, body, h)
        r = conn.getresponse()
        return r.status, r.read().decode(), r

    def pending(self):
        g = gate.Gate(self.d.name, out=lambda s: None)
        try:
            g.ask(gate.Request("merge", "Squash-merge PR 7", "7", ["gh pr merge 7"]))
        except gate.Pending:
            pass
        return gate.load(self.d.name)["id"]

    def test_needs_secret_link_cookie_and_right_host(self):
        self.assertEqual(self.req("GET", "/", cookie=False)[0], 403)
        self.assertEqual(self.req("GET", "/", host="evil.example")[0], 403)
        s, _, r = self.req("GET", "/?t=tok123", cookie=False)
        self.assertEqual(s, 303)
        self.assertIn("taksha_console=tok123", r.getheader("Set-Cookie"))
        self.assertEqual(self.req("GET", "/?t=wrong", cookie=False)[0], 403)

    def test_shows_pending_gate_and_approve_runs_it(self):
        pid = self.pending()
        s, body, _ = self.req("GET", "/")
        self.assertIn("Squash-merge PR 7", body)
        s, _, r = self.req("POST", "/decide", f"folder=.&id={pid}&action=approve")
        self.assertEqual(s, 303)
        for _ in range(50):
            if self.ran:
                break
            time.sleep(0.05)
        self.assertEqual(self.ran[0][1], ["approve"])

    def test_cross_site_post_and_stale_id_do_nothing(self):
        pid = self.pending()
        s, _, _ = self.req("POST", "/decide", f"folder=.&id={pid}&action=approve", headers={"Origin": "http://evil.example"})
        self.assertEqual(s, 403)
        s, _, r = self.req("POST", "/decide", "folder=.&id=nope&action=approve")
        self.assertIn("no%20longer%20waiting", r.getheader("Location"))
        self.assertEqual(self.ran, [])

    def test_loopback_only(self):
        self.assertTrue(console.loopback("127.0.0.1:1"))
        self.assertFalse(console.loopback("0.0.0.0:1"))
        with self.assertRaises(ValueError):
            console.serve(self.d.name, "t", "0.0.0.0", 0, None)


if __name__ == "__main__":
    unittest.main()
