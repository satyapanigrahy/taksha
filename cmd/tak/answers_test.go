package main

import (
	"bufio"
	"strings"
	"testing"
)

func askerFor(input string) (asker, *strings.Builder) {
	var out strings.Builder
	return asker{in: bufio.NewReader(strings.NewReader(input)), out: &out}, &out
}

func TestYesNoNeverGuessesFromATypo(t *testing.T) {
	for in, want := range map[string]bool{"y\n": true, "YES\n": true, "n\n": false, "No\n": false, "ys\nn\n": false, "\nyes\n": true, "maybe\ny\n": true} {
		a, out := askerFor(in)
		got, err := a.yesNo("Approve this step? (y/n)", "")
		if err != nil || got != want {
			t.Errorf("%q: got %v %v\n%s", in, got, err, out)
		}
	}
	a, _ := askerFor("a\nb\nc\nd\ne\n")
	if ok, err := a.yesNo("Approve? (y/n)", ""); ok || err == nil {
		t.Fatal("five unclear answers must stop, not approve")
	}
}

func TestTypeToConfirm(t *testing.T) {
	for in, want := range map[string]bool{"calc\n": true, "clac\ncalc\n": true, "n\n": false, "Calc\nno\n": false} {
		a, _ := askerFor(in)
		if got, err := a.typeToConfirm("calc"); err != nil || got != want {
			t.Errorf("%q: got %v %v", in, got, err)
		}
	}
}

func TestChecks(t *testing.T) {
	for _, bad := range []string{"", "my service", "9lives", "a/b", "x.y"} {
		if checkServiceName(bad) == nil {
			t.Errorf("service name %q accepted", bad)
		}
	}
	for _, ok := range []string{"orders-api", "Employee_Service"} {
		if err := checkServiceName(ok); err != nil {
			t.Errorf("service name %q refused: %v", ok, err)
		}
	}
	for v, ok := range map[string]bool{"com.example": true, "io.satya.app": true, "Com.Example": false, "com..x": false, "": false} {
		if (checkGroup(v) == nil) != ok {
			t.Errorf("group %q", v)
		}
	}
	for v, ok := range map[string]bool{"8080": true, "1": true, "65535": true, "0": false, "65536": false, "http": false} {
		if (checkPort(v) == nil) != ok {
			t.Errorf("port %q", v)
		}
	}
	for v, ok := range map[string]bool{"": true, "-": true, "octo-cat": true, "bad owner": false, "a_b": false} {
		if (checkOwner(v) == nil) != ok {
			t.Errorf("owner %q", v)
		}
	}
	for v, ok := range map[string]bool{"": true, "PAY-42": true, "1234": true, "https://x.atlassian.net/browse/PAY-1": true, "add a search endpoint": false} {
		if (checkTicket(v) == nil) != ok {
			t.Errorf("ticket %q", v)
		}
	}
}
