package main

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	dbWords    = regexp.MustCompile(`(?i)\b(database|db|postgres(ql)?|mysql|mariadb|sql ?server|mssql|oracle|mongo(db)?|dynamo(db)?|cosmos|rds|aurora|jdbc|datasource|data source)\b`)
	queueWords = regexp.MustCompile(`(?i)\b(queue|sqs|sns|kafka|service ?bus|pub ?sub|rabbit(mq)?|topic|event ?hub|kinesis)\b`)
	cacheWords = regexp.MustCompile(`(?i)\b(cache|redis|elasticache|memcached)\b`)
)

// clarify asks what the coding agent cannot guess, before it starts: which
// cloud and which resource when the work is about connecting to one, and a
// pointer to the right files. Nothing here reads or changes a cloud; the
// answers are added to the prompt, and the agent is told to read the service's
// own code and config first and never to write real secrets. Enter skips a
// question. A prompt that names nothing to connect to is left alone.
func clarify(a asker, desc string) (string, error) {
	kind := ""
	switch {
	case dbWords.MatchString(desc):
		kind = "database"
	case queueWords.MatchString(desc):
		kind = "queue or topic"
	case cacheWords.MatchString(desc):
		kind = "cache"
	default:
		return desc, nil
	}
	fmt.Fprintf(a.out, "This looks like connecting the service to a %s. A few questions so the agent does not have to guess (Enter skips one):\n", kind)
	var facts []string
	add := func(label, v string) {
		if v != "" {
			facts = append(facts, label+": "+v)
		}
	}
	cloudDef := "aws"
	for _, c := range []struct{ re, name string }{{`(?i)\bazure\b|\bservice ?bus\b|\bcosmos\b`, "azure"}, {`(?i)\bgcp\b|google|pub ?sub`, "gcp"}} {
		if regexp.MustCompile(c.re).MatchString(desc) {
			cloudDef = c.name
		}
	}
	cloud, err := a.pick("Which cloud is it on? (aws, azure, gcp)", cloudDef, "aws", "azure", "gcp")
	if err != nil {
		return "", err
	}
	add("Cloud", cloud)
	secrets := map[string]string{"aws": "AWS Secrets Manager", "azure": "Azure Key Vault", "gcp": "GCP Secret Manager"}[cloud]
	switch kind {
	case "database":
		engines := map[string]string{"aws": "postgres, mysql, aurora, sqlserver, other", "azure": "postgres, mysql, sqlserver, cosmos, other", "gcp": "postgres, mysql, sqlserver, other"}[cloud]
		def := ""
		for _, e := range []string{"postgres", "mysql", "sqlserver", "mongo", "cosmos", "oracle"} {
			if strings.Contains(strings.ToLower(strings.ReplaceAll(desc, " ", "")), e) {
				def = e
				break
			}
		}
		eng, err := a.ask("Which database engine? ("+engines+")", def)
		if err != nil {
			return "", err
		}
		add("Engine", eng)
		for _, q := range [][2]string{
			{"Endpoint (host name) of the database, if you have it", "Endpoint"},
			{"Database name", "Database name"},
			{"Port (Enter for the engine's default)", "Port"},
			{"Username (not the password), if you have it", "Username"},
		} {
			v, err := a.ask(q[0], "")
			if err != nil {
				return "", err
			}
			add(q[1], v)
		}
		how, err := a.ask("How should the service get the password? ("+secrets+", IAM or managed identity, environment variable)", secrets)
		if err != nil {
			return "", err
		}
		add("Credentials come from", how)
	default:
		name, err := a.ask("Name or endpoint of the "+kind+", if you have it", "")
		if err != nil {
			return "", err
		}
		add("Resource", name)
		how, err := a.ask("How should the service authenticate? ("+secrets+", IAM or managed identity, environment variable)", "")
		if err != nil {
			return "", err
		}
		add("Authentication", how)
	}
	where, err := a.ask("Which file or module holds the service's config (for example application.yaml)? Enter lets the agent find it", "")
	if err != nil {
		return "", err
	}
	add("Config lives in", where)
	out := desc
	if len(facts) > 0 {
		out += ". Details from the person: " + strings.Join(facts, "; ")
	}
	out += ". First read the service's existing code and config (application.yaml or properties, build file, existing clients) and follow its conventions. Put anything not given above in configuration as an environment variable or placeholder, and never write real passwords or keys into files."
	return out, nil
}
