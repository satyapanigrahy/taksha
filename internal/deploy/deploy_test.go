package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteOnceAndKeepsUserEdits(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "deploy", "aws")
	wrote, err := Write(dir, "aws")
	if err != nil || !wrote {
		t.Fatalf("first write: %v %v", wrote, err)
	}
	for _, f := range []string{"main.tf", "variables.tf", "outputs.tf", ".gitignore"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("%s missing", f)
		}
	}
	gi, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if !strings.Contains(string(gi), "*.tfstate") {
		t.Fatalf("state must be git-ignored: %s", gi)
	}
	os.WriteFile(filepath.Join(dir, "main.tf"), []byte("# mine\n"), 0o644)
	if wrote, _ := Write(dir, "aws"); wrote {
		t.Fatal("existing Terraform must be kept")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "main.tf")); string(b) != "# mine\n" {
		t.Fatal("user edit was overwritten")
	}
	if _, err := Write(t.TempDir(), "oracle"); err == nil {
		t.Fatal("unknown cloud must fail")
	}
}

func TestTerraformIsSafeAndCheap(t *testing.T) {
	b, _ := terraform.ReadFile("terraform/aws/main.tf")
	main := string(b)
	for _, want := range []string{"FARGATE", "assign_public_ip = true", "retention_in_days = 7", `"managed-by" = "taksha"`, "wait_for_steady_state = true"} {
		if !strings.Contains(main, want) {
			t.Errorf("main.tf lacks %q", want)
		}
	}
	for _, costly := range []string{"aws_nat_gateway", "aws_lb\"", "aws_db_instance"} {
		if strings.Contains(main, costly) {
			t.Errorf("main.tf must not create %s", costly)
		}
	}
}

func TestEveryCloudHasTerraformAndScalesToZero(t *testing.T) {
	for _, name := range Clouds {
		c, ok := Lookup(name)
		if !ok || c.Region == "" || c.Label == "" {
			t.Fatalf("cloud %s: %+v %v", name, c, ok)
		}
		dir := t.TempDir()
		if wrote, err := Write(dir, name); err != nil || !wrote {
			t.Fatalf("%s write: %v", name, err)
		}
		out, _ := os.ReadFile(filepath.Join(dir, "outputs.tf"))
		for _, want := range []string{`"service_name"`, `"region"`, `"image"`, `"port"`} {
			if !strings.Contains(string(out), want) {
				t.Errorf("%s outputs.tf lacks %s", name, want)
			}
		}
	}
	az, _ := terraform.ReadFile("terraform/azure/main.tf")
	gc, _ := terraform.ReadFile("terraform/gcp/main.tf")
	for f, wants := range map[string][]string{
		string(az): {"min_replicas = 0", "max_replicas = 1", "external_enabled = true", `"managed-by" = "taksha"`},
		string(gc): {"min_instance_count = 0", "max_instance_count = 1", "cpu_idle = true", "deletion_protection = false"},
	} {
		for _, w := range wants {
			if !strings.Contains(f, w) {
				t.Errorf("Terraform lacks %q", w)
			}
		}
	}
	if _, ok := Lookup("oracle"); ok {
		t.Fatal("unknown cloud")
	}
	aws, _ := Lookup("AWS")
	gcp, _ := Lookup("gcp")
	if !strings.Contains(aws.CostNote(256, 512), "$13") || !strings.Contains(gcp.CostNote(256, 512), "scales to zero") {
		t.Fatalf("%q / %q", aws.CostNote(256, 512), gcp.CostNote(256, 512))
	}
}

func TestNamesImagesPorts(t *testing.T) {
	if got := ServiceName("Employee_Service.API"); got != "employee-service-api" {
		t.Fatalf("name %q", got)
	}
	if got := ServiceName(strings.Repeat("a", 40)); len(got) != 32 {
		t.Fatalf("long name %q", got)
	}
	cases := map[string]string{
		"https://github.com/SatyaPanigrahy/Employee-Service.git": "ghcr.io/satyapanigrahy/employee-service:latest",
		"git@github.com:acme/orders.git":                         "ghcr.io/acme/orders:latest",
		"https://github.com/acme/orders":                         "ghcr.io/acme/orders:latest",
		"https://gitlab.com/acme/orders.git":                     "",
	}
	for in, want := range cases {
		if got := ImageFromRemote(in); got != want {
			t.Errorf("ImageFromRemote(%q) = %q, want %q", in, got, want)
		}
	}
	df := filepath.Join(t.TempDir(), "Dockerfile")
	os.WriteFile(df, []byte("FROM x\nexpose 9090/tcp\n"), 0o644)
	if p := PortFromDockerfile(df); p != 9090 {
		t.Fatalf("port %d", p)
	}
	if p := PortFromDockerfile(filepath.Join(t.TempDir(), "none")); p != 0 {
		t.Fatalf("missing Dockerfile port %d", p)
	}
}

func TestParsePlanAndVars(t *testing.T) {
	s, err := ParsePlan([]byte(`{"resource_changes":[
		{"address":"aws_ecs_service.app","change":{"actions":["create"]}},
		{"address":"aws_ecs_task_definition.app","change":{"actions":["delete","create"]}},
		{"address":"aws_security_group.app","change":{"actions":["update"]}},
		{"address":"data.aws_vpc.default","change":{"actions":["read"]}},
		{"address":"aws_ecs_cluster.this","change":{"actions":["no-op"]}}]}`))
	if err != nil || s.String() != "2 to add, 1 to change, 1 to destroy" || len(s.Resources) != 3 || s.None() {
		t.Fatalf("%v %+v", err, s)
	}
	if _, err := ParsePlan([]byte("not json")); err == nil {
		t.Fatal("bad JSON must fail")
	}
	v := strings.Join(Options{Service: "orders", Image: "img", Region: "eu-west-1", Port: 8080, CPU: 256, Memory: 512, BudgetEmail: "a@b.c", Extra: []string{"project=p1"}}.Vars(), " ")
	for _, want := range []string{"-var service=orders", "-var region=eu-west-1", "-var port=8080", "-var budget_email=a@b.c", "-var project=p1"} {
		if !strings.Contains(v, want) {
			t.Fatalf("vars %q lack %q", v, want)
		}
	}
	if c := MonthlyCostUSD(256, 512); c < 12 || c > 14 {
		t.Fatalf("cost %.2f", c)
	}
}
