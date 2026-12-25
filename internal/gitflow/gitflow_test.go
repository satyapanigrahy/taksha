package gitflow

import "testing"

func TestValidBranch(t *testing.T) {
	ok := []string{"feature/abc-1", "fix/login", "chore/deps"}
	bad := []string{"", "main", "develop", "dev", "-x", "a..b", "has space"}
	for _, b := range ok {
		if err := ValidBranch(b); err != nil {
			t.Errorf("%q should be valid: %v", b, err)
		}
	}
	for _, b := range bad {
		if ValidBranch(b) == nil {
			t.Errorf("%q should be rejected", b)
		}
	}
}

func TestSuggestBranch(t *testing.T) {
	if got := SuggestBranch("PAY-42", "Add retry to Fiserv client!"); got != "feature/pay-42-add-retry-fiserv-client" {
		t.Fatalf("got %q", got)
	}
	if got := SuggestBranch("", "Health check"); got != "feature/health-check" {
		t.Fatalf("got %q", got)
	}
}

func TestValidPR(t *testing.T) {
	if err := ValidPR("feature/a", "main"); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"main", "dev"}, {"feature/a", "feature/a"}, {"feature/a", ""}, {"feature/a", "-x"}, {"dev", "main"}} {
		if ValidPR(c[0], c[1]) == nil {
			t.Errorf("%v should be rejected", c)
		}
	}
}
