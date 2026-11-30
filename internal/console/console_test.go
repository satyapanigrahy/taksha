package console

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/satyapanigrahy/taksha/internal/audit"
	"github.com/satyapanigrahy/taksha/internal/gate"
)

type call struct {
	dir   string
	args  []string
	stdin string
}

type fixture struct {
	t     *testing.T
	root  string
	s     *Server
	mu    sync.Mutex
	calls []call
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t, root: t.TempDir()}
	f.s = &Server{Root: f.root, Token: "secret123", Addr: "127.0.0.1:7777"}
	f.s.Run = func(dir string, args []string, stdin string, out io.Writer) error {
		f.mu.Lock()
		f.calls = append(f.calls, call{dir, args, stdin})
		f.mu.Unlock()
		io.WriteString(out, "Applying the plan you approved.\nDeployed calc.\n")
		return nil
	}
	return f
}

// pend saves a pending request in root/<sub> the way a gated tak command does.
func (f *fixture) pend(sub string, r gate.Request) *gate.Pending {
	f.t.Helper()
	dir := filepath.Join(f.root, sub)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	g := &gate.Gate{Out: io.Discard, Root: dir, Args: []string{"deploy"}}
	if err := g.Ask(r); err != gate.ErrPending {
		f.t.Fatalf("ask: %v", err)
	}
	p, err := gate.Load(dir)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *fixture) do(method, target string, form url.Values, hdr map[string]string) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, target, body)
	req.Host = "127.0.0.1:7777"
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.AddCookie(&http.Cookie{Name: cookieName, Value: "secret123"})
	for k, v := range hdr {
		if k == "Host" {
			req.Host = v
		} else if k == "Cookie" {
			req.Header.Del("Cookie")
			if v != "" {
				req.Header.Set("Cookie", v)
			}
		} else {
			req.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	f.s.ServeHTTP(w, req)
	return w
}

func TestOnlyThisComputerWithTheSecret(t *testing.T) {
	f := newFixture(t)
	if w := f.do("GET", "/", nil, map[string]string{"Host": "evil.example:7777"}); w.Code != http.StatusForbidden {
		t.Fatalf("other host: %d", w.Code)
	}
	if w := f.do("GET", "/", nil, map[string]string{"Cookie": ""}); w.Code != http.StatusForbidden {
		t.Fatalf("no cookie: %d", w.Code)
	}
	if w := f.do("GET", "/?t=wrong", nil, map[string]string{"Cookie": ""}); w.Code != http.StatusForbidden {
		t.Fatalf("wrong secret: %d", w.Code)
	}
	w := f.do("GET", "/?t=secret123", nil, map[string]string{"Cookie": "", "Host": "localhost:7777"})
	if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Set-Cookie"), "SameSite=Strict") || !strings.Contains(w.Header().Get("Set-Cookie"), "HttpOnly") {
		t.Fatalf("link: %d %q", w.Code, w.Header().Get("Set-Cookie"))
	}
	if w := f.do("GET", "/", nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Nothing is waiting") {
		t.Fatalf("index: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("POST", "/decide", url.Values{"action": {"reject"}}, map[string]string{"Origin": "http://evil.example"}); w.Code != http.StatusForbidden {
		t.Fatalf("cross-site post: %d", w.Code)
	}
	for addr, want := range map[string]bool{"127.0.0.1:7777": true, "localhost:1": true, "[::1]:80": true, "0.0.0.0:7777": false, "192.168.1.5:7777": false, ":7777": false} {
		if Loopback(addr) != want {
			t.Errorf("Loopback(%q) != %v", addr, want)
		}
	}
}

func TestShowsWaitingGatesAndDecisionsFromServiceFolders(t *testing.T) {
	f := newFixture(t)
	f.pend("orders-api", gate.Request{Step: "apply", Title: "Deploy orders-api to AWS (us-east-1): 5 to add", Details: []string{"about $13 a month"}, Ref: "abc"})
	if err := audit.Write(filepath.Join(f.root, "orders-api"), audit.Entry{Step: "merge", Summary: "Merge PR #7", Approved: true, By: "satya", Time: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(f.root, "orders-api", ".git"), 0o755)
	os.WriteFile(filepath.Join(f.root, "orders-api", ".git", "HEAD"), []byte("ref: refs/heads/feature/x\n"), 0o644)
	body := f.do("GET", "/", nil, nil).Body.String()
	for _, want := range []string{"apply gate", "orders-api", "feature/x", "Deploy orders-api to AWS", "about $13 a month", ">Approve<", ">Reject<", "Merge PR #7", "satya", "expires in"} {
		if !strings.Contains(body, want) {
			t.Fatalf("page lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `http-equiv="refresh"`) {
		t.Fatal("must not reload while a gate is waiting")
	}
}

func TestApproveRunsTakApproveForThatRequestOnly(t *testing.T) {
	f := newFixture(t)
	p := f.pend("calc", gate.Request{Step: "destroy", Title: "Destroy calc", Ref: "r1", Confirm: "calc"})

	// A click for an older request that was replaced changes nothing.
	w := f.do("POST", "/decide", url.Values{"folder": {"calc"}, "id": {"old"}, "action": {"approve"}, "confirm": {"calc"}}, nil)
	if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "no+longer+waiting") {
		t.Fatalf("stale id: %d %s", w.Code, w.Header().Get("Location"))
	}
	// The confirmation must be typed.
	w = f.do("POST", "/decide", url.Values{"folder": {"calc"}, "id": {p.ID}, "action": {"approve"}, "confirm": {"oops"}}, nil)
	if !strings.Contains(w.Header().Get("Location"), "exactly") {
		t.Fatalf("wrong confirm: %s", w.Header().Get("Location"))
	}
	// Folders outside the console's root are refused.
	if w := f.do("POST", "/decide", url.Values{"folder": {"../x"}, "id": {p.ID}, "action": {"approve"}}, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("outside folder: %d", w.Code)
	}
	if len(f.calls) != 0 {
		t.Fatalf("nothing may run yet: %+v", f.calls)
	}

	w = f.do("POST", "/decide", url.Values{"folder": {"calc"}, "id": {p.ID}, "action": {"approve"}, "confirm": {"calc"}}, map[string]string{"Origin": "http://127.0.0.1:7777"})
	loc := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/job?id=") {
		t.Fatalf("approve: %d %s", w.Code, loc)
	}
	deadline := time.Now().Add(2 * time.Second)
	var body string
	for time.Now().Before(deadline) {
		body = f.do("GET", loc, nil, nil).Body.String()
		if strings.Contains(body, "Finished.") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(body, "Deployed calc.") || !strings.Contains(body, "Finished.") {
		t.Fatalf("job page:\n%s", body)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 1 || f.calls[0].args[0] != "approve" || f.calls[0].stdin != "calc\n" || f.calls[0].dir != filepath.Join(f.root, "calc") {
		t.Fatalf("calls: %+v", f.calls)
	}
}

func TestReject(t *testing.T) {
	f := newFixture(t)
	p := f.pend(".", gate.Request{Step: "merge", Title: "Merge PR #3", Ref: "3"})
	w := f.do("POST", "/decide", url.Values{"folder": {"."}, "id": {p.ID}, "action": {"reject"}}, nil)
	if !strings.HasPrefix(w.Header().Get("Location"), "/job?id=") {
		t.Fatalf("reject: %s", w.Header().Get("Location"))
	}
	time.Sleep(50 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 1 || f.calls[0].args[0] != "reject" || f.calls[0].dir != f.root {
		t.Fatalf("calls: %+v", f.calls)
	}
}
