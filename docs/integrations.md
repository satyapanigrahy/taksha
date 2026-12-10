# Integration catalog

What tak offers when someone says "connect my Spring Boot service to a resource". Data: `internal/catalog/catalog.json` (loaded by `internal/catalog`). Not wired into `tak` yet.

## Flow
1. Ask the cloud (AWS first; Azure and Google Cloud are listed but marked `later`).
2. Show that cloud's list, grouped by category (database, queue, storage...).
3. Person picks one.
4. Ask that integration's questions (`questions` ids, in order; a question with `when` is skipped unless the earlier answer matches).
5. Then: show the plan (dependency, properties, env vars, permissions), change code on a feature branch, gate before anything touches the repo or cloud.

## Helping the person answer
Every question has a "where to find it" text (`help` in the catalog), shown with the question. For example the database endpoint says: RDS console > Databases > your DB > Connectivity & security > Endpoint. The most specific text wins: integration id, then `cloud/category`, then cloud, then `any`. A test fails if a question has no help for an integration.

## Rules
- Tak asks where a secret is kept (name or ARN), never the value.
- The recommended sign-in is the service's own cloud identity (no keys). Keys are listed but not recommended.
- Existing resources only. Creating new ones stays under the cloud resources plan.
- Spring Boot 3.x; Spring Cloud AWS 3, Spring Cloud Azure 5, Spring Cloud GCP. Versions come from each project's BOM, so tak adds the BOM too (to do when wired). Check property names against the current docs before release.

## Shared questions
| id | asks |
|---|---|
| name | What is the resource called? |
| region | Which region is it in? |
| profile | Which environment should get this? |
| wire | How should the app learn the settings? |
| access | What does the app need to do? |
| private | Can the app reach it over a private network? |
| secret_ref | Where is the password kept? (give the name, never the password) |
| db_name | Database name? |
| db_user | Database user the app should use? |
| port | Port? |
| endpoint | Endpoint (host name) of the resource? |
| test_first | Try a connection check before changing code? |
| existing_code | Does the app already have code for this? |
| topic_name | Queue / topic / stream name? |
| dlq | Is there a dead-letter queue for failed messages? |
| group | Consumer group / subscription name? |
| serialization | What format are messages in? |
| container | Bucket / container name? |
| prefix | Only a folder (prefix) inside it? |
| ttl | Should entries expire? |
| ttl_seconds | How many seconds? |
| tls | Does it require an encrypted (TLS) connection? |
| issuer | Token issuer URL? |
| audience | Expected audience / client id? |
| project | Which project / subscription / account holds it? |
| partition_key | Primary (partition) key field? |

## AWS (first)
| id | name | category | sign-in (recommended first) |
|---|---|---|---|
| aws-rds-postgres | RDS PostgreSQL | database | password-secret, iam-db |
| aws-rds-mysql | RDS MySQL / MariaDB | database | password-secret, iam-db |
| aws-aurora-postgres | Aurora PostgreSQL | database | password-secret, iam-db |
| aws-dynamodb | DynamoDB | nosql | iam-role, access-key |
| aws-elasticache-redis | ElastiCache (Redis / Valkey) | cache | auth-token, none |
| aws-s3 | S3 bucket | storage | iam-role, access-key |
| aws-sqs | SQS queue | queue | iam-role, access-key |
| aws-sns | SNS topic | topic | iam-role, access-key |
| aws-kinesis | Kinesis stream | stream | iam-role |
| aws-msk-kafka | MSK / Kafka | stream | iam-role, scram, none |
| aws-secrets-manager | Secrets Manager | secrets | iam-role |
| aws-parameter-store | Systems Manager Parameter Store | config | iam-role |
| aws-opensearch | OpenSearch | search | iam-role, basic |
| aws-documentdb | DocumentDB (MongoDB) | nosql | password-secret |
| aws-eventbridge | EventBridge bus | events | iam-role |
| aws-ses | SES email | email | iam-role |
| aws-lambda | Lambda function call | compute | iam-role |
| aws-cognito | Cognito sign-in (verify tokens) | identity | jwt |
| aws-kms | KMS key | encryption | iam-role |

## Azure (later)
| id | name | category | sign-in (recommended first) |
|---|---|---|---|
| azure-sql | Azure SQL Database | database | managed-identity, sql-login |
| azure-postgres | Azure Database for PostgreSQL | database | managed-identity, password-secret |
| azure-mysql | Azure Database for MySQL | database | managed-identity, password-secret |
| azure-cosmos | Cosmos DB | nosql | managed-identity, key |
| azure-redis | Azure Cache for Redis | cache | managed-identity, access-key |
| azure-blob | Blob Storage | storage | managed-identity, connection-string |
| azure-servicebus-queue | Service Bus queue | queue | managed-identity, connection-string |
| azure-servicebus-topic | Service Bus topic | topic | managed-identity, connection-string |
| azure-eventhubs | Event Hubs | stream | managed-identity, connection-string |
| azure-eventhubs-kafka | Event Hubs (Kafka way) | stream | connection-string |
| azure-keyvault | Key Vault | secrets | managed-identity |
| azure-appconfig | App Configuration | config | managed-identity |
| azure-entra | Microsoft Entra ID (verify tokens) | identity | jwt |
| azure-ai-search | Azure AI Search | search | managed-identity, key |

## Google Cloud (later)
| id | name | category | sign-in (recommended first) |
|---|---|---|---|
| gcp-cloudsql-postgres | Cloud SQL PostgreSQL | database | password-secret, iam-db |
| gcp-cloudsql-mysql | Cloud SQL MySQL | database | password-secret, iam-db |
| gcp-spanner | Cloud Spanner | database | workload-identity, key-file |
| gcp-firestore | Firestore | nosql | workload-identity, key-file |
| gcp-memorystore | Memorystore (Redis) | cache | none, auth-string |
| gcp-gcs | Cloud Storage bucket | storage | workload-identity, key-file |
| gcp-pubsub | Pub/Sub topic and subscription | topic | workload-identity, key-file |
| gcp-kafka | Managed Kafka | stream | workload-identity, sasl-plain |
| gcp-secret-manager | Secret Manager | secrets | workload-identity, key-file |
| gcp-bigquery | BigQuery | analytics | workload-identity, key-file |
| gcp-cloud-tasks | Cloud Tasks queue | queue | workload-identity |
| gcp-identity | Google sign-in / Identity Platform (verify tokens) | identity | jwt |
