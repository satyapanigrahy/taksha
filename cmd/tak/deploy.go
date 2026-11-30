package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/satyapanigrahy/taksha/internal/audit"
	"github.com/satyapanigrahy/taksha/internal/deploy"
	"github.com/satyapanigrahy/taksha/internal/gate"
	"github.com/satyapanigrahy/taksha/internal/project"
	"github.com/satyapanigrahy/taksha/internal/run"
)

const awsHelp = "install the AWS CLI (https://aws.amazon.com/cli/) and sign in with `aws configure` or `aws sso login`"

// cloudSetup checks the tools and sign-in for cloud and returns the account.
func cloudSetup(cloud string, r *run.Runner) (string, error) {
	if cloud != "aws" {
		return "", fmt.Errorf("cloud %q is not supported yet; today tak deploys to aws (Azure and GCP are next)", cloud)
	}
	if err := run.Need("terraform"); err != nil {
		return "", errors.New("terraform is not installed: https://developer.hashicorp.com/terraform/install")
	}
	if err := run.Need("aws"); err != nil {
		return "", errors.New("the AWS CLI is not installed: " + awsHelp)
	}
	acct, err := r.Output("aws", "sts", "get-caller-identity", "--query", "Account", "--output", "text")
	if err != nil || acct == "" {
		return "", errors.New("the AWS CLI is not signed in: " + awsHelp)
	}
	return acct, nil
}

func fileHash(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])[:16], nil
}

// planned returns the summary of a saved plan file.
func planned(tf *run.Runner, planPath string) (deploy.Summary, error) {
	js, err := tf.Output("terraform", "show", "-json", planPath)
	if err != nil {
		return deploy.Summary{}, err
	}
	return deploy.ParsePlan([]byte(js))
}

// cmdDeploy plans the service's cloud resources with Terraform, stops at the
// apply gate with the plan summary and cost, and applies exactly the approved
// plan. Then it finds the running task and checks it answers.
func cmdDeploy(args []string, out io.Writer) error {
	full := append([]string{"deploy"}, args...)
	fs := flag.NewFlagSet("deploy", flag.ContinueOnError)
	fs.SetOutput(out)
	var c common
	c.register(fs)
	cloud := fs.String("cloud", "aws", "where to deploy: aws (azure and gcp are next)")
	name := fs.String("name", "", "service name (default: this folder's name)")
	image := fs.String("image", "", "container image (default: ghcr.io/<owner>/<repo>:latest from the GitHub remote)")
	region := fs.String("region", "us-east-1", "cloud region")
	port := fs.Int("port", 0, "port the container listens on (default: Dockerfile EXPOSE, else 8080)")
	cpu := fs.Int("cpu", 256, "Fargate CPU units (256 = 0.25 vCPU)")
	memory := fs.Int("memory", 512, "Fargate memory in MiB")
	budget := fs.String("budget-email", "", "email for a monthly AWS budget alert at $10 (optional)")
	health := fs.String("health-path", "", "path to check after deploy (default /actuator/health for Java, else /)")
	noSmoke := fs.Bool("no-smoke", false, "skip the check that the service answers")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return errors.New("usage: tak deploy [--cloud aws] [--name <service>] [--image <image>] [--region us-east-1]")
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	r := &run.Runner{Dir: dir, Out: out}
	acct, err := cloudSetup(*cloud, r)
	if err != nil {
		return err
	}

	o := deploy.Options{Region: *region, CPU: *cpu, Memory: *memory, BudgetEmail: *budget, Port: *port}
	o.Service = deploy.ServiceName(*name)
	if o.Service == "" {
		o.Service = deploy.ServiceName(filepath.Base(dir))
	}
	o.Image = *image
	if o.Image == "" {
		remote, _ := r.Output("git", "remote", "get-url", "origin")
		if o.Image = deploy.ImageFromRemote(remote); o.Image == "" {
			return errors.New("could not work out the image from the git remote; pass --image <registry/name:tag>")
		}
	}
	if o.Port == 0 {
		if o.Port = deploy.PortFromDockerfile(filepath.Join(dir, "Dockerfile")); o.Port == 0 {
			o.Port = 8080
		}
	}
	if *health == "" {
		*health = "/"
		if p, ok := project.Detect(dir); ok && (p.Kind == "maven" || p.Kind == "gradle") {
			*health = "/actuator/health"
		}
	}

	tfDir := deploy.Dir(dir, *cloud)
	wrote, err := deploy.Write(tfDir, *cloud)
	if err != nil {
		return err
	}
	if wrote {
		fmt.Fprintf(out, "Wrote Terraform to deploy/%s/. Commit it on a feature branch with `tak change pr` so it is reviewed like code.\n", *cloud)
	} else {
		fmt.Fprintf(out, "Using the Terraform in deploy/%s/.\n", *cloud)
	}

	g, err := c.gate(out, full)
	if err != nil {
		return err
	}
	tf := &run.Runner{Dir: tfDir, Out: out, DryRun: c.dryRun}
	planDir := filepath.Join(dir, audit.Dir)
	if err := os.MkdirAll(planDir, 0o755); err != nil {
		return err
	}
	planPath := filepath.Join(planDir, *cloud+".tfplan")

	// After `tak approve`, apply the plan that was approved, not a new one.
	var sum deploy.Summary
	ref := ""
	if want := g.ApprovedRef("apply"); want != "" {
		if h, err := fileHash(planPath); err == nil && h == want {
			ref = h
			if sum, err = planned(tf, planPath); err != nil {
				return err
			}
			fmt.Fprintln(out, "Applying the plan you approved.")
		} else {
			fmt.Fprintln(out, "The saved plan changed since you approved it, so Taksha plans again and asks again.")
		}
	}
	if ref == "" {
		if err := tf.Run("terraform", "init", "-input=false"); err != nil {
			return err
		}
		planArgs := append([]string{"plan", "-input=false", "-out=" + planPath}, o.Vars()...)
		if err := tf.Run("terraform", planArgs...); err != nil {
			return err
		}
		if c.dryRun {
			return nil
		}
		if sum, err = planned(tf, planPath); err != nil {
			return err
		}
		if ref, err = fileHash(planPath); err != nil {
			return err
		}
	}

	if sum.None() {
		fmt.Fprintln(out, "Nothing to change: the cloud already matches.")
		_ = os.Remove(planPath)
	} else {
		details := []string{
			fmt.Sprintf("AWS account %s, region %s", acct, o.Region),
			fmt.Sprintf("image %s on port %d, %d CPU units / %d MiB", o.Image, o.Port, o.CPU, o.Memory),
			fmt.Sprintf("about $%.0f a month while it runs (Fargate + public IP, us-east-1 prices; logs extra)", deploy.MonthlyCostUSD(o.CPU, o.Memory)),
			"plan: " + sum.String(),
		}
		for i, res := range sum.Resources {
			if i == 15 {
				details = append(details, fmt.Sprintf("... and %d more", len(sum.Resources)-15))
				break
			}
			details = append(details, "  "+res)
		}
		details = append(details, "stop paying any time with `tak destroy`")
		if err := g.Ask(gate.Request{
			Step:    "apply",
			Title:   fmt.Sprintf("Deploy %s to AWS (%s): %s", o.Service, o.Region, sum.String()),
			Ref:     ref,
			Details: details,
		}); err != nil {
			return err
		}
		if err := tf.Run("terraform", "apply", "-input=false", planPath); err != nil {
			return err
		}
		_ = os.Remove(planPath)
		fmt.Fprintf(out, "\nDeployed %s.\n", o.Service)
	}
	if *noSmoke {
		return nil
	}
	return smokeAWS(tf, out, *health)
}

// tfOutputs reads `terraform output -json` as plain strings.
func tfOutputs(tf *run.Runner) (map[string]string, error) {
	js, err := tf.Output("terraform", "output", "-json")
	if err != nil {
		return nil, err
	}
	var raw map[string]struct {
		Value any `json:"value"`
	}
	if err := json.Unmarshal([]byte(js), &raw); err != nil {
		return nil, fmt.Errorf("reading terraform outputs: %w", err)
	}
	m := map[string]string{}
	for k, v := range raw {
		m[k] = fmt.Sprint(v.Value)
	}
	return m, nil
}

// waitBudget is how long the smoke test waits for the task and the app.
func waitBudget() (time.Duration, time.Duration) {
	total, step := 180*time.Second, 5*time.Second
	if v, err := strconv.Atoi(os.Getenv("TAKSHA_DEPLOY_WAIT")); err == nil && v >= 0 {
		total = time.Duration(v) * time.Second
		if total < step {
			step = total / 4
		}
	}
	return total, step
}

// smokeAWS finds the running task's public IP and checks the app answers.
func smokeAWS(tf *run.Runner, out io.Writer, path string) error {
	o, err := tfOutputs(tf)
	if err != nil {
		return err
	}
	cluster, service, region, logs := o["cluster_name"], o["service_name"], o["region"], o["log_group"]
	if cluster == "" || service == "" {
		return errors.New("terraform outputs lack cluster_name or service_name; was the deploy applied?")
	}
	aws := &run.Runner{Out: out}
	total, step := waitBudget()
	deadline := time.Now().Add(total)
	var ip string
	for {
		task, _ := aws.Output("aws", "ecs", "list-tasks", "--cluster", cluster, "--service-name", service,
			"--desired-status", "RUNNING", "--region", region, "--query", "taskArns[0]", "--output", "text")
		if task != "" && task != "None" {
			eni, _ := aws.Output("aws", "ecs", "describe-tasks", "--cluster", cluster, "--tasks", task, "--region", region,
				"--query", "tasks[0].attachments[0].details[?name=='networkInterfaceId'].value | [0]", "--output", "text")
			if eni != "" && eni != "None" {
				ip, _ = aws.Output("aws", "ec2", "describe-network-interfaces", "--network-interface-ids", eni, "--region", region,
					"--query", "NetworkInterfaces[0].Association.PublicIp", "--output", "text")
				if ip == "None" {
					ip = ""
				}
			}
		}
		if ip != "" || time.Now().After(deadline) {
			break
		}
		time.Sleep(step)
	}
	if ip == "" {
		return fmt.Errorf("the task has no public IP yet; see its logs: aws logs tail %s --since 10m --region %s", logs, region)
	}
	port := o["port"]
	if port == "" {
		port = "8080"
	}
	url := "http://" + ip + ":" + port + path
	fmt.Fprintf(out, "Checking %s ...\n", url)
	client := &http.Client{Timeout: 5 * time.Second}
	for {
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode < 400 {
				fmt.Fprintf(out, "Live: %s answered %d.\n", url, resp.StatusCode)
				fmt.Fprintln(out, "The IP changes when the task restarts. Stop paying with `tak destroy`.")
				return nil
			}
		}
		if time.Now().After(deadline) {
			status := "no answer"
			if err == nil {
				status = resp.Status
			}
			return fmt.Errorf("%s gave %s; see the logs: aws logs tail %s --since 10m --region %s", url, status, logs, region)
		}
		time.Sleep(step)
	}
}

// cmdDestroy removes everything tak deploy created, after the destroy gate,
// which asks for the service name to be typed.
func cmdDestroy(args []string, out io.Writer) error {
	full := append([]string{"destroy"}, args...)
	fs := flag.NewFlagSet("destroy", flag.ContinueOnError)
	fs.SetOutput(out)
	var c common
	c.register(fs)
	cloud := fs.String("cloud", "aws", "which deployment to remove")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	r := &run.Runner{Dir: dir, Out: out}
	acct, err := cloudSetup(*cloud, r)
	if err != nil {
		return err
	}
	tfDir := deploy.Dir(dir, *cloud)
	tf := &run.Runner{Dir: tfDir, Out: out, DryRun: c.dryRun}
	o, err := tfOutputs(&run.Runner{Dir: tfDir, Out: out})
	if err != nil || o["service_name"] == "" {
		fmt.Fprintf(out, "Nothing deployed to %s from this folder (no Terraform state in deploy/%s/).\n", *cloud, *cloud)
		return nil
	}
	g, err := c.gate(out, full)
	if err != nil {
		return err
	}
	planPath := filepath.Join(dir, audit.Dir, *cloud+"-destroy.tfplan")
	var sum deploy.Summary
	ref := ""
	if want := g.ApprovedRef("destroy"); want != "" {
		if h, err := fileHash(planPath); err == nil && h == want {
			ref = h
			if sum, err = planned(tf, planPath); err != nil {
				return err
			}
		}
	}
	if ref == "" {
		vars := deploy.Options{Service: o["service_name"], Image: o["image"], Region: o["region"]}
		vars.Port, _ = strconv.Atoi(o["port"])
		vars.CPU, vars.Memory = 256, 512
		planArgs := append([]string{"plan", "-destroy", "-input=false", "-out=" + planPath}, vars.Vars()...)
		if err := tf.Run("terraform", planArgs...); err != nil {
			return err
		}
		if c.dryRun {
			return nil
		}
		if sum, err = planned(tf, planPath); err != nil {
			return err
		}
		if ref, err = fileHash(planPath); err != nil {
			return err
		}
	}
	details := []string{fmt.Sprintf("AWS account %s, region %s", acct, o["region"]), "plan: " + sum.String()}
	for _, res := range sum.Resources {
		details = append(details, "  "+res)
	}
	details = append(details, "type the service name at `tak approve` to confirm")
	if err := g.Ask(gate.Request{
		Step:    "destroy",
		Title:   fmt.Sprintf("Destroy %s on AWS (%s): %d resource(s)", o["service_name"], o["region"], sum.Destroy),
		Ref:     ref,
		Details: details,
		Confirm: o["service_name"],
	}); err != nil {
		return err
	}
	if err := tf.Run("terraform", "apply", "-input=false", planPath); err != nil {
		return err
	}
	_ = os.Remove(planPath)
	fmt.Fprintf(out, "\nDestroyed %s. Nothing is left running for it on AWS.\n", o["service_name"])
	return nil
}
