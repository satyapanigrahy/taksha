package loop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// DefaultTools are the read-only tools of step 1.
func DefaultTools() []Tool {
	return []Tool{
		{Name: "ask_user", Desc: `ask the person a question. args: {"question":"..."}`, Run: askUser},
		{Name: "choose_cloud", Desc: `ask the person which cloud to use (AWS, Azure or GCP). No args. Required before any cloud tool.`, Run: chooseCloud},
		{Name: "list_files", Desc: `list files in a folder of the project. args: {"path":"."}`, Run: listFiles},
		{Name: "read_file", Desc: `read a project file (not secrets). args: {"path":"src/app.yaml"}`, Run: readFile},
		{Name: "aws_read", Cloud: "aws", Run: awsRead,
			Desc: `run a read-only AWS CLI call. args: {"service":"rds","command":"describe-db-instances","args":"--region ap-south-1"}. Allowed: ` + awsAllowedText()},
	}
}

func askUser(s *Session, a map[string]string) (string, error) {
	q := a["question"]
	if q == "" {
		return "", errors.New("question is empty")
	}
	return s.Asker.Ask(q, nil)
}

var clouds = []string{"AWS", "Azure", "GCP"}

func chooseCloud(s *Session, _ map[string]string) (string, error) {
	for {
		ans, err := s.Asker.Ask("Which cloud is this on?", clouds)
		if err != nil {
			return "", err
		}
		c := strings.ToLower(strings.TrimSpace(ans))
		if c != "aws" && c != "azure" && c != "gcp" {
			continue
		}
		ok, err := s.Asker.Confirm("Use " + strings.ToUpper(c) + " for this run?")
		if err != nil {
			return "", err
		}
		if !ok {
			continue
		}
		s.Cloud = c
		if c != "aws" {
			return "The person chose " + c + ". Only AWS is supported so far; say so and finish.", nil
		}
		return "The person chose aws.", nil
	}
}

// inside resolves p under root and refuses anything outside it or secret.
func inside(root, p string) (string, error) {
	if p == "" {
		p = "."
	}
	if filepath.IsAbs(p) {
		return "", errors.New("use a path inside the project")
	}
	full := filepath.Join(root, p)
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("path is outside the project")
	}
	if r, err := filepath.EvalSymlinks(full); err == nil {
		if root2, err := filepath.EvalSymlinks(root); err == nil {
			if rr, err := filepath.Rel(root2, r); err != nil || rr == ".." || strings.HasPrefix(rr, ".."+string(filepath.Separator)) {
				return "", errors.New("path is outside the project")
			}
		}
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		l := strings.ToLower(part)
		if part == ".git" || part == ".taksha" || strings.HasPrefix(l, ".env") ||
			strings.HasSuffix(l, ".pem") || strings.HasSuffix(l, ".key") || strings.Contains(l, "secret") || strings.Contains(l, "credential") || l == "id_rsa" {
			return "", errors.New("that file may hold secrets and is off limits")
		}
	}
	return full, nil
}

func listFiles(s *Session, a map[string]string) (string, error) {
	full, err := inside(s.Root, a["path"])
	if err != nil {
		return "", err
	}
	es, err := os.ReadDir(full)
	if err != nil {
		return "", err
	}
	var names []string
	for _, e := range es {
		n := e.Name()
		if n == ".git" || n == ".taksha" {
			continue
		}
		if e.IsDir() {
			n += "/"
		}
		names = append(names, n)
	}
	return strings.Join(names, "\n"), nil
}

func readFile(s *Session, a map[string]string) (string, error) {
	full, err := inside(s.Root, a["path"])
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	if len(b) > 20000 {
		b = b[:20000]
	}
	return string(b), nil
}

// awsAllowed lists the only AWS CLI calls the agent may make. All are reads;
// get-secret-value is deliberately absent.
var awsAllowed = map[string][]string{
	"sts":              {"get-caller-identity"},
	"rds":              {"describe-db-instances", "describe-db-clusters"},
	"sqs":              {"list-queues", "get-queue-url", "get-queue-attributes"},
	"sns":              {"list-topics", "get-topic-attributes"},
	"elasticache":      {"describe-cache-clusters", "describe-replication-groups"},
	"secretsmanager":   {"list-secrets", "describe-secret"},
	"s3api":            {"list-buckets"},
	"ecs":              {"list-clusters", "list-services", "describe-services", "describe-task-definition"},
	"elasticbeanstalk": {"describe-environments", "describe-applications"},
	"ec2":              {"describe-vpcs", "describe-subnets", "describe-security-groups"},
}

func awsAllowedText() string {
	var out []string
	for svc, cmds := range awsAllowed {
		out = append(out, svc+" ("+strings.Join(cmds, ", ")+")")
	}
	sort.Strings(out)
	return strings.Join(out, "; ")
}

// RunAWS runs the aws CLI; tests replace it.
var RunAWS = func(args []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "aws", args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("aws failed: %w", err)
	}
	return string(out), nil
}

func awsRead(_ *Session, a map[string]string) (string, error) {
	cmds, ok := awsAllowed[a["service"]]
	if !ok {
		return "", fmt.Errorf("service %q is not allowed", a["service"])
	}
	allowed := false
	for _, c := range cmds {
		allowed = allowed || c == a["command"]
	}
	if !allowed {
		return "", fmt.Errorf("%s %s is not allowed (read-only calls only)", a["service"], a["command"])
	}
	args := []string{a["service"], a["command"]}
	for _, f := range strings.Fields(a["args"]) {
		l := strings.ToLower(f)
		if strings.HasPrefix(l, "--endpoint-url") || strings.HasPrefix(l, "--cli-input") || strings.HasPrefix(l, "--profile") || strings.Contains(l, "://") {
			return "", fmt.Errorf("argument %q is not allowed", f)
		}
		args = append(args, f)
	}
	args = append(args, "--output", "json", "--no-cli-pager")
	out, err := RunAWS(args)
	if len(out) > 20000 {
		out = out[:20000]
	}
	return out, err
}
