package catalog

import (
	"regexp"
	"sort"
	"strings"
)

// keywords are the words a person types for each integration. A catalog entry
// with no keywords here is caught by TestEveryIntegrationHasKeywords.
var keywords = map[string][]string{
	"aws-rds-postgres": {"rds", "postgres", "postgresql"}, "aws-rds-mysql": {"rds", "mysql", "mariadb"},
	"aws-aurora-postgres": {"aurora"}, "aws-dynamodb": {"dynamodb", "dynamo"},
	"aws-elasticache-redis": {"elasticache", "redis", "valkey", "memcached"}, "aws-s3": {"s3"},
	"aws-sqs": {"sqs"}, "aws-sns": {"sns"}, "aws-kinesis": {"kinesis"}, "aws-msk-kafka": {"msk", "kafka"},
	"aws-secrets-manager": {"secrets manager"}, "aws-parameter-store": {"parameter store", "ssm"},
	"aws-opensearch": {"opensearch", "elasticsearch"}, "aws-documentdb": {"documentdb", "mongo", "mongodb"},
	"aws-eventbridge": {"eventbridge"}, "aws-ses": {"ses"}, "aws-lambda": {"lambda"},
	"aws-cognito": {"cognito"}, "aws-kms": {"kms"},
	"azure-sql": {"azure sql", "sql server", "sqlserver", "mssql"}, "azure-postgres": {"postgres", "postgresql"},
	"azure-mysql": {"mysql", "mariadb"}, "azure-cosmos": {"cosmos", "cosmosdb"}, "azure-redis": {"redis"},
	"azure-blob": {"blob"}, "azure-servicebus-queue": {"service bus", "servicebus"},
	"azure-servicebus-topic": {"service bus", "servicebus"}, "azure-eventhubs": {"event hub", "event hubs"},
	"azure-eventhubs-kafka": {"kafka"}, "azure-keyvault": {"key vault", "keyvault"},
	"azure-appconfig": {"app configuration", "app config"}, "azure-entra": {"entra"},
	"azure-ai-search":       {"ai search", "cognitive search"},
	"gcp-cloudsql-postgres": {"cloud sql", "cloudsql", "postgres", "postgresql"}, "gcp-cloudsql-mysql": {"cloud sql", "cloudsql", "mysql"},
	"gcp-spanner": {"spanner"}, "gcp-firestore": {"firestore"}, "gcp-memorystore": {"memorystore", "redis"},
	"gcp-gcs": {"gcs", "cloud storage"}, "gcp-pubsub": {"pubsub", "pub sub"}, "gcp-kafka": {"kafka"},
	"gcp-secret-manager": {"secret manager"}, "gcp-bigquery": {"bigquery"}, "gcp-cloud-tasks": {"cloud tasks"},
	"gcp-identity": {"identity platform", "firebase auth"},
}

// generic words name a whole category, so "a database" matches every database.
var generic = map[string]string{
	"database": "database", "db": "database", "datastore": "database",
	"nosql": "nosql", "cache": "cache", "queue": "queue", "topic": "topic",
	"bucket": "storage", "storage": "storage", "secret": "secrets", "secrets": "secrets",
	"bigquery": "analytics",
}

// unsupported are technologies and clouds tak has no integration for yet.
var unsupported = []string{
	"oracle", "rabbitmq", "rabbit", "snowflake", "cassandra", "couchbase", "redshift", "athena", "neo4j",
	"influxdb", "clickhouse", "db2", "teradata", "memcache", "activemq",
	"ibm cloud", "alibaba", "digitalocean", "heroku", "twilio", "stripe", "salesforce",
}

var cloudWords = map[string][]string{
	"aws": {"aws", "amazon"}, "azure": {"azure", "microsoft"}, "gcp": {"gcp", "google", "gcloud"},
}

// Detection is what Detect found in a person's words.
type Detection struct {
	Clouds      []string      // clouds named in the text
	Candidates  []Integration // integrations the words point at, all clouds
	Specific    map[string]bool
	Unsupported []string // technologies named that the catalog does not cover
}

var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

func norm(s string) string {
	return " " + strings.TrimSpace(nonWord.ReplaceAllString(strings.ToLower(s), " ")) + " "
}

func has(text, word string) bool { return strings.Contains(text, " "+word+" ") }

// Detect looks for integrations in free text. It reads nothing but the text.
func (c *Catalog) Detect(text string) Detection {
	t := norm(text)
	d := Detection{Specific: map[string]bool{}}
	for cloud, ws := range cloudWords {
		for _, w := range ws {
			if has(t, w) {
				d.Clouds = append(d.Clouds, cloud)
				break
			}
		}
	}
	sort.Strings(d.Clouds)
	cats := map[string]bool{}
	for w, cat := range generic {
		if has(t, w) || has(t, w+"s") {
			cats[cat] = true
		}
	}
	for _, u := range unsupported {
		if has(t, u) {
			d.Unsupported = append(d.Unsupported, u)
		}
	}
	for _, in := range c.Integrations {
		for _, k := range keywords[in.ID] {
			if has(t, k) {
				d.Specific[in.ID] = true
			}
		}
		if d.Specific[in.ID] || cats[in.Category] {
			d.Candidates = append(d.Candidates, in)
		}
	}
	return d
}

// Clouds that have integrations in the catalog, in a stable order.
func (c *Catalog) CloudIDs() []string {
	var out []string
	for _, cl := range c.Clouds {
		out = append(out, cl.ID)
	}
	return out
}
