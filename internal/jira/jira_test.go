package jira

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestKey(t *testing.T) {
	for ref, want := range map[string][2]string{
		"PAY-42": {"PAY-42", ""},
		"pay-42": {"PAY-42", ""},
		"https://acme.atlassian.net/browse/EMP-7":                                            {"EMP-7", "https://acme.atlassian.net"},
		"https://acme.atlassian.net/jira/software/projects/EMP/boards/1?selectedIssue=EMP-9": {"EMP-9", "https://acme.atlassian.net"},
		"add retry": {"", ""},
	} {
		k, b := Key(ref)
		if k != want[0] || b != want[1] {
			t.Errorf("Key(%q) = %q %q", ref, k, b)
		}
	}
}

func TestFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "me@example.com" || p != "tok" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path != "/rest/api/2/issue/EMP-7" {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(`{"fields":{"summary":"Add search by department","description":"GET /employees?department=x"}}`))
	}))
	defer srv.Close()
	t.Setenv("JIRA_URL", "")
	t.Setenv("JIRA_PAT", "")
	if _, err := Fetch("EMP-7"); err != ErrNoAccess {
		t.Fatalf("no creds: %v", err)
	}
	t.Setenv("JIRA_URL", srv.URL)
	t.Setenv("JIRA_EMAIL", "me@example.com")
	t.Setenv("JIRA_API_TOKEN", "tok")
	i, err := Fetch("emp-7")
	if err != nil || i.Summary != "Add search by department" || !strings.Contains(i.Prompt(), "Implement Jira EMP-7: Add search by department. Details from the ticket: GET /employees") {
		t.Fatalf("%+v %v", i, err)
	}
	if _, err := Fetch("EMP-8"); err == nil || !strings.Contains(err.Error(), "no issue EMP-8") {
		t.Fatalf("missing: %v", err)
	}
	t.Setenv("JIRA_API_TOKEN", "bad")
	if _, err := Fetch("EMP-7"); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("bad token: %v", err)
	}
}
