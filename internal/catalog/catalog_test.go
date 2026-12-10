package catalog

import (
	"strings"
	"testing"
)

func TestEmbeddedCatalogIsValid(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, cloud := range []string{"aws", "azure", "gcp"} {
		if len(c.For(cloud)) < 10 {
			t.Errorf("%s has too few integrations", cloud)
		}
	}
	for _, in := range c.Integrations {
		if !strings.HasPrefix(in.ID, in.Cloud+"-") {
			t.Errorf("%s should start with %s-", in.ID, in.Cloud)
		}
		rec := 0
		for _, a := range in.Auth {
			if a.Recommended {
				rec++
			}
		}
		if rec > 1 {
			t.Errorf("%s has %d recommended sign-ins", in.ID, rec)
		}
	}
}

func TestNeverAsksForSecretValues(t *testing.T) {
	c, _ := Load()
	for _, q := range c.Questions {
		l := strings.ToLower(q.Ask)
		if strings.Contains(l, "password?") || strings.Contains(l, "enter the password") {
			t.Errorf("question %q asks for a secret value", q.ID)
		}
	}
}

func TestValidateCatches(t *testing.T) {
	bad := `{"clouds":[{"id":"aws"}],"questions":[],"integrations":[{"id":"aws-x","cloud":"aws","spring":{"dependencies":["d"]},"auth":[{"id":"a"}],"questions":["nope"]}]}`
	if _, err := parse([]byte(bad)); err == nil {
		t.Fatal("expected error for unknown question")
	}
}

func TestQuestionsFor(t *testing.T) {
	c, _ := Load()
	in, ok := c.Find("aws-sqs")
	if !ok || len(c.QuestionsFor(in)) == 0 {
		t.Fatal("aws-sqs missing questions")
	}
}

func TestHelpIsSpecific(t *testing.T) {
	c, _ := Load()
	pg, _ := c.Find("aws-rds-postgres")
	if h := c.HelpFor("endpoint", pg); !strings.Contains(h, "RDS") {
		t.Errorf("endpoint help for RDS should name the RDS console, got %q", h)
	}
	kv, _ := c.Find("azure-keyvault")
	if h := c.HelpFor("endpoint", kv); !strings.Contains(h, "Vault URI") {
		t.Errorf("endpoint help for Key Vault should name Vault URI, got %q", h)
	}
}

func TestEveryIntegrationHasKeywords(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range c.Integrations {
		if len(keywords[in.ID]) == 0 {
			t.Errorf("%s has no keywords", in.ID)
		}
	}
	for id := range keywords {
		if _, ok := c.Find(id); !ok {
			t.Errorf("keywords for unknown integration %s", id)
		}
	}
}

func TestDetect(t *testing.T) {
	c, _ := Load()
	d := c.Detect("connect employee service to postgres in aws")
	if len(d.Clouds) != 1 || d.Clouds[0] != "aws" || !d.Specific["aws-rds-postgres"] || d.Specific["aws-aurora-postgres"] {
		t.Fatalf("%+v", d)
	}
	if d := c.Detect("send events to a queue"); len(d.Candidates) < 2 || len(d.Specific) != 0 {
		t.Fatalf("generic queue: %+v", d)
	}
	if d := c.Detect("add a cache in front of it"); len(d.Candidates) == 0 {
		t.Fatal("cache is a category word and should be offered for confirmation")
	}
	if d := c.Detect("read from Oracle and RabbitMQ"); len(d.Unsupported) != 2 {
		t.Fatalf("%+v", d)
	}
	if d := c.Detect("fix the null pointer in the controller"); len(d.Candidates) != 0 || len(d.Unsupported) != 0 {
		t.Fatalf("%+v", d)
	}
}
