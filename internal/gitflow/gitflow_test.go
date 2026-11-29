package gitflow

import "testing"

func TestValidBranch(t *testing.T) {
	ok := []string{"feature/abc-1", "fix/login", "chore/deps"}
	bad := []string{"", "main", "develop", "-x", "a..b", "has space"}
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
	if got := SuggestBranch("PAY-42", "Add retry to Fiserv client!"); got != "feature/pay-42-add-retry-to-fiserv-client" {
		t.Fatalf("got %q", got)
	}
	if got := SuggestBranch("", "Health check"); got != "feature/health-check" {
		t.Fatalf("got %q", got)
	}
}
