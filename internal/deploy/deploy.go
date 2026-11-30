// Package deploy holds the Terraform Taksha generates for each cloud and the
// helpers around it: naming, image and port detection, plan summaries and a
// rough monthly cost. Running Terraform and the apply gate live in the CLI.
package deploy

import (
	"bufio"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

//go:embed terraform
var terraform embed.FS

// Clouds that tak deploy supports today.
var Clouds = []string{"aws", "azure", "gcp"}

// Cloud describes where a cloud's service runs and its defaults.
type Cloud struct {
	Name, Label, Runtime, Region string
}

var clouds = map[string]Cloud{
	"aws":   {"aws", "AWS", "ECS Fargate", "us-east-1"},
	"azure": {"azure", "Azure", "Container Apps", "eastus"},
	"gcp":   {"gcp", "GCP", "Cloud Run", "us-central1"},
}

// Lookup returns the cloud named name, or false if tak cannot deploy there.
func Lookup(name string) (Cloud, bool) {
	c, ok := clouds[strings.ToLower(name)]
	return c, ok
}

// CostNote is the rough monthly cost shown at the apply gate.
func (c Cloud) CostNote(cpuUnits, memoryMiB int) string {
	if c.Name == "aws" {
		return fmt.Sprintf("about $%.0f a month while it runs (Fargate + public IP, us-east-1 prices; logs extra)", MonthlyCostUSD(cpuUnits, memoryMiB))
	}
	return fmt.Sprintf("scales to zero when idle: about $0-5 a month for light use, mostly inside the %s free grant", c.Runtime)
}

// Dir is where a cloud's Terraform lives in the service repo.
func Dir(repo, cloud string) string { return filepath.Join(repo, "deploy", cloud) }

// Write copies the Terraform for cloud into dir unless dir already has .tf
// files (the user may have edited them). It reports whether it wrote them.
func Write(dir, cloud string) (bool, error) {
	if m, _ := filepath.Glob(filepath.Join(dir, "*.tf")); len(m) > 0 {
		return false, nil
	}
	root := "terraform/" + cloud
	entries, err := fs.ReadDir(terraform, root)
	if err != nil {
		return false, fmt.Errorf("no Terraform for cloud %q", cloud)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	for _, e := range entries {
		b, err := fs.ReadFile(terraform, root+"/"+e.Name())
		if err != nil {
			return false, err
		}
		name := e.Name()
		if name == "gitignore.txt" {
			name = ".gitignore" // embed skips dotfiles, so it is stored under another name
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			return false, err
		}
	}
	return true, nil
}

// Options are the values passed to Terraform as -var flags.
type Options struct {
	Service     string
	Image       string
	Region      string
	Port        int
	CPU         int
	Memory      int
	BudgetEmail string   // AWS only
	Extra       []string // cloud-specific "name=value" pairs, such as subscription_id or project
}

// Vars returns the -var arguments for terraform plan.
func (o Options) Vars() []string {
	v := []string{
		"-var", "service=" + o.Service,
		"-var", "image=" + o.Image,
		"-var", "region=" + o.Region,
		"-var", "port=" + strconv.Itoa(o.Port),
		"-var", "cpu=" + strconv.Itoa(o.CPU),
		"-var", "memory=" + strconv.Itoa(o.Memory),
	}
	if o.BudgetEmail != "" {
		v = append(v, "-var", "budget_email="+o.BudgetEmail)
	}
	for _, kv := range o.Extra {
		v = append(v, "-var", kv)
	}
	return v
}

var nonName = regexp.MustCompile(`[^a-z0-9-]+`)

// ServiceName turns a folder name into a name AWS accepts everywhere Taksha
// uses it (cluster, IAM role with a suffix, log group): lowercase letters,
// digits and hyphens, at most 32 characters.
func ServiceName(s string) string {
	s = strings.Trim(nonName.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 32 {
		s = strings.Trim(s[:32], "-")
	}
	return s
}

var ghRemote = regexp.MustCompile(`github\.com[:/]([^/]+)/([^/]+?)(\.git)?/?$`)

// ImageFromRemote maps a GitHub remote URL to the image taksha-release.yml
// pushes: ghcr.io/<owner>/<repo>:latest. It returns "" for other hosts.
func ImageFromRemote(url string) string {
	m := ghRemote.FindStringSubmatch(strings.TrimSpace(url))
	if m == nil {
		return ""
	}
	return "ghcr.io/" + strings.ToLower(m[1]) + "/" + strings.ToLower(m[2]) + ":latest"
}

// PortFromDockerfile returns the first EXPOSE port in the Dockerfile, or 0.
func PortFromDockerfile(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && strings.EqualFold(fields[0], "EXPOSE") {
			p := strings.SplitN(fields[1], "/", 2)[0]
			if n, err := strconv.Atoi(p); err == nil {
				return n
			}
		}
	}
	return 0
}

// Summary counts what a Terraform plan will do.
type Summary struct {
	Add, Change, Destroy int
	Resources            []string // "+ aws_ecs_service.app", "- ...", "~ ..."
}

// None reports whether the plan changes nothing.
func (s Summary) None() bool { return s.Add+s.Change+s.Destroy == 0 }

func (s Summary) String() string {
	return fmt.Sprintf("%d to add, %d to change, %d to destroy", s.Add, s.Change, s.Destroy)
}

// ParsePlan reads `terraform show -json <plan>` output.
func ParsePlan(b []byte) (Summary, error) {
	var p struct {
		ResourceChanges []struct {
			Address string `json:"address"`
			Change  struct {
				Actions []string `json:"actions"`
			} `json:"change"`
		} `json:"resource_changes"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return Summary{}, fmt.Errorf("reading the Terraform plan: %w", err)
	}
	var s Summary
	for _, rc := range p.ResourceChanges {
		create, del, upd := false, false, false
		for _, a := range rc.Change.Actions {
			switch a {
			case "create":
				create = true
			case "delete":
				del = true
			case "update":
				upd = true
			}
		}
		switch {
		case create && del:
			s.Add++
			s.Destroy++
			s.Resources = append(s.Resources, "-/+ "+rc.Address+" (replace)")
		case create:
			s.Add++
			s.Resources = append(s.Resources, "+ "+rc.Address)
		case del:
			s.Destroy++
			s.Resources = append(s.Resources, "- "+rc.Address)
		case upd:
			s.Change++
			s.Resources = append(s.Resources, "~ "+rc.Address)
		}
	}
	sort.Strings(s.Resources)
	return s, nil
}

// MonthlyCostUSD estimates one always-on Fargate task with a public IPv4
// address at us-east-1 list prices (logs and data transfer extra).
func MonthlyCostUSD(cpuUnits, memoryMiB int) float64 {
	const hours = 730
	vcpu := float64(cpuUnits) / 1024
	gb := float64(memoryMiB) / 1024
	return hours * (vcpu*0.04048 + gb*0.004445 + 0.005)
}
