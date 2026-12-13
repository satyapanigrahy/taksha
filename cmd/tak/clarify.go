package main

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/satyapanigrahy/taksha/internal/catalog"
)

// errUnsupported ends the run when the prompt asks for an integration the
// catalog does not have. Nothing has been created at that point.
var errUnsupported = errors.New("stopped: that integration is not supported yet")

// errNeedDetails ends the run when the person does not have the details yet.
var errNeedDetails = errors.New("stopped: get the details first, then run tak again")

// clarify finds the cloud integrations a prompt asks for in the catalog
// (internal/catalog), asks that integration's questions, and adds the answers
// and the catalog's Spring guidance to the prompt for the coding agent. It
// reads and changes nothing in any cloud. A prompt that names nothing to
// connect to is left alone; one that names something the catalog does not
// have ends the run with a message. Enter skips a question, ? shows where to
// find the answer, and the agent is told never to write real secrets.
func clarify(a asker, desc string) (string, error) {
	cat, err := catalog.Load()
	if err != nil {
		return "", err
	}
	d := cat.Detect(desc)
	if len(d.Unsupported) > 0 {
		return "", a.notSupported(cat, "tak has no integration for "+strings.Join(d.Unsupported, ", ")+" yet.")
	}
	if len(d.Candidates) == 0 {
		return desc, nil
	}
	cloud, err := pickCloud(a, cat, d)
	if err != nil {
		return "", err
	}
	byCat := map[string][]catalog.Integration{}
	var cats []string
	for _, in := range d.Candidates {
		if in.Cloud == cloud {
			if byCat[in.Category] == nil {
				cats = append(cats, in.Category)
			}
			byCat[in.Category] = append(byCat[in.Category], in)
		}
	}
	if len(cats) == 0 {
		return "", a.notSupported(cat, fmt.Sprintf("tak has nothing for that on %s yet.", cloud))
	}
	sort.Strings(cats)
	// One by one: every possibility is offered in turn. Where the words name
	// the exact service (say postgres), only that one is offered.
	var chosen []catalog.Integration
	for _, c := range cats {
		list := byCat[c]
		var narrow []catalog.Integration
		for _, in := range list {
			if d.Specific[in.ID] {
				narrow = append(narrow, in)
			}
		}
		if len(narrow) > 0 {
			list = narrow
		}
		for _, in := range list {
			ok, err := a.yesNo(fmt.Sprintf("This looks like connecting the service to %s on %s (%s). Include it? (n skips it)", in.Name, cloud, in.Plain), "y")
			if err != nil {
				return "", err
			}
			if ok {
				chosen = append(chosen, in)
			}
		}
	}
	if len(chosen) == 0 {
		return desc, nil
	}
	out := desc
	for _, in := range chosen {
		part, err := askIntegration(a, cat, in)
		if err != nil {
			return "", err
		}
		out += ". " + part
	}
	out += ". First read the service's existing code and config (application.yaml or properties, build file, existing clients) and follow its conventions. Put anything not given above in configuration as an environment variable or placeholder, and never write real passwords or keys into files. Also add a connection check test: it is skipped unless the environment variable TAKSHA_DB_CHECK=1 is set, and when set it connects using the app's normal configuration and reads one row (for example SELECT 1, then one row from a table), and it must never write, create or delete anything."
	return out, nil
}

func (a asker) notSupported(cat *catalog.Catalog, why string) error {
	fmt.Fprintf(a.out, "%s\nNothing has been created. tak can connect a Spring Boot service to %d integrations on AWS, Azure and Google Cloud\n(databases, caches, queues, topics, storage, secrets, search and sign-in).\nRun `tak integrations` to see them, or describe the change without that integration.\n", why, len(cat.Integrations))
	return errUnsupported
}

func pickCloud(a asker, cat *catalog.Catalog, d catalog.Detection) (string, error) {
	if len(d.Clouds) == 1 {
		return d.Clouds[0], nil
	}
	def := "aws"
	if len(d.Clouds) > 1 {
		def = d.Clouds[0]
	}
	return a.pick("Which cloud is it on? ("+strings.Join(cat.CloudIDs(), ", ")+")", def, cat.CloudIDs()...)
}

// askIntegration asks one integration's questions and returns the prompt text.
func askIntegration(a asker, cat *catalog.Catalog, in catalog.Integration) (string, error) {
	fmt.Fprintf(a.out, "\nTo connect to %s on %s I need: %s.\n", in.Name, in.Cloud, strings.Join(neededDetails(cat, in), ", "))
	have, err := a.yesNo("Do you have these? (y = I'll ask one by one, n = stop and get them first)", "y")
	if err != nil {
		return "", err
	}
	if !have {
		fmt.Fprintln(a.out, "Nothing was changed. Ask your cloud team for these, then run `tak` again.")
		return "", errNeedDetails
	}
	fmt.Fprintln(a.out, "One by one (Enter skips one, ? says where to find the answer).")
	answers := map[string]string{}
	var facts []string
	for _, q := range cat.QuestionsFor(in) {
		skip := false
		for k, v := range q.When {
			if answers[k] != v {
				skip = true
			}
		}
		if skip {
			continue
		}
		label := "[" + in.Name + "] " + q.Ask
		v, err := askCatalogQuestion(a, label, q, cat.HelpFor(q.ID, in))
		if err != nil {
			return "", err
		}
		answers[q.ID] = v
		if v != "" {
			facts = append(facts, q.ID+": "+v)
		}
	}
	authLabel := ""
	for _, au := range in.Auth {
		if au.Recommended {
			authLabel = au.Label
		}
	}
	if len(in.Auth) > 1 {
		var opts []string
		fmt.Fprintln(a.out, "How should the service sign in?")
		for i, au := range in.Auth {
			rec := ""
			if au.Recommended {
				rec = " (recommended)"
			}
			fmt.Fprintf(a.out, "  %d) %s%s\n", i+1, au.Label, rec)
			opts = append(opts, strconv.Itoa(i+1))
		}
		def := "1"
		for i, au := range in.Auth {
			if au.Recommended {
				def = strconv.Itoa(i + 1)
			}
		}
		n, err := a.pick("["+in.Name+"] Choose a number", def, opts...)
		if err != nil {
			return "", err
		}
		i, _ := strconv.Atoi(n)
		authLabel = in.Auth[i-1].Label
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Integration: %s on %s (%s)", in.Name, in.Cloud, in.Plain)
	if len(facts) > 0 {
		b.WriteString(". Details from the person: " + strings.Join(facts, "; "))
	}
	if authLabel != "" {
		b.WriteString(". Sign-in: " + authLabel)
	}
	if len(in.Spring.Dependencies) > 0 {
		b.WriteString(". Spring dependencies: " + strings.Join(in.Spring.Dependencies, ", "))
	}
	if len(in.Spring.Properties) > 0 {
		var ps []string
		for k, v := range in.Spring.Properties {
			ps = append(ps, k+"="+v)
		}
		sort.Strings(ps)
		b.WriteString(". Properties: " + strings.Join(ps, ", "))
	}
	if len(in.Env) > 0 {
		b.WriteString(". Environment variables: " + strings.Join(in.Env, ", "))
	}
	if len(in.Permissions) > 0 {
		b.WriteString(". Permissions the service needs (report them, do not grant them): " + strings.Join(in.Permissions, "; "))
	}
	if in.Note != "" {
		b.WriteString(". Note: " + in.Note)
	}
	return b.String(), nil
}

// short names for the details a person has to look up.
var detailNames = map[string]string{
	"name": "resource name", "region": "region", "endpoint": "endpoint (host)", "port": "port",
	"db_name": "database name", "db_user": "database user", "secret_ref": "name of the secret that holds the password",
	"topic_name": "queue or topic name", "group": "consumer group", "container": "bucket or container name",
	"issuer": "token issuer URL", "audience": "audience", "project": "project or account", "partition_key": "key field",
}

// neededDetails lists the facts this integration asks for that have no
// default: the ones the person must have to hand.
func neededDetails(cat *catalog.Catalog, in catalog.Integration) []string {
	var out []string
	for _, q := range cat.QuestionsFor(in) {
		if len(q.When) > 0 || q.Default != nil || (q.Type != "text" && q.Type != "number") {
			continue
		}
		if q.ID == "prefix" {
			continue
		}
		n := detailNames[q.ID]
		if n == "" {
			n = strings.ToLower(strings.TrimSuffix(q.Ask, "?"))
		}
		out = append(out, n)
	}
	return out
}

// askCatalogQuestion asks one catalog question by its type. "?" prints help.
func askCatalogQuestion(a asker, label string, q catalog.Question, help string) (string, error) {
	def := ""
	if q.Default != nil {
		def = fmt.Sprint(q.Default)
	}
	for try := 0; ; try++ {
		v, err := a.ask(label, def)
		if err != nil {
			return "", err
		}
		if v == "?" {
			h := help
			if q.Hint != "" {
				h = q.Hint + " " + h
			}
			fmt.Fprintf(a.out, "  %s\n", strings.TrimSpace(h))
			if try >= maxTries {
				return "", errors.New("too many help requests")
			}
			continue
		}
		var bad string
		switch q.Type {
		case "number":
			if _, e := strconv.Atoi(v); v != "" && e != nil {
				bad = "a number is needed"
			}
		case "choice":
			if v != "" && !containsFold(q.Options, v) {
				bad = "choose one of: " + strings.Join(q.Options, ", ")
			}
		case "yesno":
			switch strings.ToLower(v) {
			case "", "y", "yes":
				if v != "" {
					v = "yes"
				}
			case "n", "no":
				v = "no"
			default:
				bad = "answer yes or no"
			}
		}
		if bad == "" {
			return v, nil
		}
		if try >= maxTries {
			return "", errors.New(bad)
		}
		fmt.Fprintf(a.out, "  %s. Please try again.\n", bad)
	}
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// cmdIntegrations lists what the catalog can connect a service to.
func cmdIntegrations(args []string, out io.Writer) error {
	cat, err := catalog.Load()
	if err != nil {
		return err
	}
	for _, cl := range cat.Clouds {
		if len(args) > 0 && !strings.EqualFold(args[0], cl.ID) {
			continue
		}
		fmt.Fprintf(out, "%s:\n", cl.Name)
		for _, in := range cat.For(cl.ID) {
			fmt.Fprintf(out, "  %-9s %s\n", in.Category, in.Name)
		}
	}
	fmt.Fprintln(out, "Describe the work in the guided `tak` (for example \"connect to postgres on aws\") and tak asks the right questions.")
	return nil
}
