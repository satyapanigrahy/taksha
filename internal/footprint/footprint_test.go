package footprint

import "testing"

func TestParseIsConservative(t *testing.T) {
	f, err := Parse(`Here you go: {"intent":"WEIRD","items":[{"group":"cloud","kind":"","name":"x"},{"group":"repo","kind":"files"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if f.Intent != "other" || f.Items[0].Group != AWS || f.Items[0].Kind != "resource" || f.Items[0].Status != Pending {
		t.Fatalf("%+v", f)
	}
	if got := f.AWSItems(); len(got) != 1 || got[0] != 0 {
		t.Fatalf("aws items = %v", got)
	}
	for _, bad := range []string{"", "no json", "{broken"} {
		if _, err := Parse(bad); err == nil {
			t.Fatalf("%q must fail", bad)
		}
	}
}

func TestRunSaveWaitClear(t *testing.T) {
	dir := t.TempDir()
	r := Run{Prompt: "p", Footprint: Footprint{Items: []Item{{Kind: "a", Status: You}, {Kind: "b", Status: Done}}}}
	if err := Save(dir, r); err != nil {
		t.Fatal(err)
	}
	got, ok := Load(dir)
	if !ok || len(got.Waiting()) != 1 {
		t.Fatalf("%+v %v", got, ok)
	}
	Clear(dir)
	if _, ok := Load(dir); ok {
		t.Fatal("cleared run still loads")
	}
}

func TestTakCanCreateOnlyWhatIsBuilt(t *testing.T) {
	if !TakCanCreate("ECS-service") || TakCanCreate("postgres") {
		t.Fatal("only the service host is built")
	}
}
