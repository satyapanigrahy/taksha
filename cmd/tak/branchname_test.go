package main

import "testing"

func TestSuggestBranch(t *testing.T) {
	cases := []struct {
		in       string
		existing []string
		want     string
	}{
		{"db-connection", nil, "feature/db-connection"},
		{"DB_Connection", nil, "feature/db-connection"},
		{"my branch!", nil, "feature/my-branch"},
		{"feat/Add Retry", nil, "feature/add-retry"},
		{"bug/fix login", nil, "bugfix/fix-login"},
		{"feature/ABC-123 db connection", nil, "feature/ABC-123-db-connection"},
		{"hotfix/urgent", nil, "hotfix/urgent"},
		{"db-connection", []string{"main", "feat/a", "feat/b"}, "feat/db-connection"},
		{"feat/x", []string{"feat/a"}, "feat/x"},
		{"!!!", nil, ""},
	}
	for _, c := range cases {
		if got := suggestBranch(c.in, c.existing); got != c.want {
			t.Errorf("suggestBranch(%q, %v) = %q, want %q", c.in, c.existing, got, c.want)
		}
	}
	long := suggestBranch("feature/"+"word-"+"word-word-word-word-word-word-word-word-word-word-word", nil)
	if len(long) > len("feature/")+maxBranchSlug {
		t.Errorf("not shortened: %q", long)
	}
}
