package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr            string
	FixturesDir     string // if set, preload MemoryStore from *.md files and skip OpenSearch
	OpenSearchURL   string
	OpenSearchIdx   string
	PostgresDSN     string // empty disables persistent chats
	LLMMode         string // "mock" | "anthropic" | "bedrock"
	AnthropicAPIKey string
	AnthropicModel  string
	// AnthropicSecretID, when set, names the Secrets Manager secret the Claude
	// key is read from at startup instead of ANTHROPIC_API_KEY. This is how the
	// EKS pod gets the key it may read but never has on disk.
	AnthropicSecretID string
	// BedrockClaudeModel is the Bedrock model or inference-profile id for
	// KA_LLM_MODE=bedrock, the AWS deploy's answer model. Its ids differ from
	// the direct API's, hence a separate setting. ClaudeContextLimit is that
	// model's input context in tokens; 0 turns the near-limit check off.
	// NearLimitFraction of it flags a query (never blocks it).
	BedrockClaudeModel string
	ClaudeContextLimit int
	NearLimitFraction  float64
	// Embedder settings are deliberately absent: they are read by
	// embed.OptionsFromEnv so that chat-api and the indexer cannot be
	// configured onto different models. See internal/embed/new.go.
	TopK       int
	RerankTopN int
	// MaxContext is a hard ceiling on how many chunks reach the prompt.
	// RerankTopN selects on relevance; sibling backfill may push past it to
	// finish a document, and this stops that from running to the size of the
	// retrieval pool. Left at 0 the pool itself is the only limit, which on
	// a RerankTopN=16 deployment meant 19-chunk prompts.
	MaxContext int
	// RerankMode selects the reranker: "ollama" or "off". Off leaves chunks
	// in vector-search order, which is what RerankTopN cut for as long as no
	// reranker existed.
	RerankMode    string
	RerankURL     string
	RerankModel   string
	RerankTimeout time.Duration
	// RewriteMode selects the follow-up query rewriter: "ollama" or "off".
	// It only ever runs on a turn that has history behind it.
	RewriteMode    string
	RewriteURL     string
	RewriteModel   string
	RewriteTimeout time.Duration
	// RetrieveMode: "single" searches on the rewritten query alone, "dual"
	// searches the question and its rewrite and merges. Dual costs a second
	// search and a bigger rerank prompt, and buys back the chunks a bad
	// rewrite would otherwise lose.
	RetrieveMode string
	// RelevanceFloor is a similarity cutoff on the (1+cos)/2 scale that both
	// retrievers report -- see opensearch.similarity. It gates only the
	// cross-team suggestion: chunks below it are still sent to the model, and
	// the "I don't have that information" refusal comes from the prompt, not
	// from this value.
	//
	// Calibrated against the 36-question set in fixtures/tests.jsonl over the
	// 23-document corpus, using nomic-embed-text:
	//
	//	30 answerable questions      lowest top score  0.8421
	//	6 not-answerable-here        highest top score 0.7739
	//
	// The default is the midpoint of that gap, rounded. The two populations
	// separate cleanly, so any value in (0.7739, 0.8421) is correct for this
	// corpus; the midpoint leaves the most room on both sides.
	//
	// Re-derive it with `python3 scripts/check_corpus.py --scores` after
	// changing KA_EMBED_MODEL or materially changing the corpus. Absolute
	// cosine thresholds do not transfer between embedding models.
	RelevanceFloor float64
	// QueryLogBucket, when set, turns on query capture: every answered query
	// (with its below-floor flag) is written to this S3 bucket for offline
	// golden-set mining. Empty disables it, so local/fixtures mode and any
	// deploy without the bucket are unaffected and need no AWS credentials.
	QueryLogBucket string
	// AdminUsers gates the /v1/admin review endpoints. Demo authz only: a
	// comma-separated X-Dev-User allowlist from KA_ADMIN_USERS. Set it to
	// dev@example.com to make the default dev user the reviewer. Prod replaces
	// this with a group claim check.
	AdminUsers []string
	// ReviewBucket, when set, keeps the KB upload review queue in this S3
	// bucket (review/<team>/) and publishes approved uploads under
	// <team>/uploads/ for the reseed. Empty keeps the queue in memory.
	ReviewBucket string
	// UsageTable, when set, turns on token metering: each query's model usage
	// is written to this DynamoDB table and published to CloudWatch. Only the
	// AWS deploy sets it, so local dev needs no AWS and records nothing.
	// UsageRetentionDays sets each record's DynamoDB TTL.
	UsageTable         string
	UsageRetentionDays int
	// ModelPrices is the raw KA_MODEL_PRICES JSON ({"<modelId>": {"in": usd
	// per 1M tokens, "out": ...}}); TeamUsageLimits is KA_TEAM_USAGE_LIMITS,
	// Terraform's encoding of usage_team_limits. Both are parsed at startup,
	// which exits on bad JSON. UsageAlarmFraction is the share of a limit that
	// counts as "approaching" on the Usage tab, matching the alarms.
	ModelPrices        string
	ModelPricesAsOf    string // KA_MODEL_PRICES_AS_OF: when the prices were read off the price list; shown on the Usage tab
	TeamUsageLimits    string
	UsageAlarmFraction float64
	// Trace turns on per-query pipeline detail in the log: every retrieved
	// chunk with its score and a text snippet, the order after reranking, and
	// the full system and user prompt sent to the model. Verbose by design --
	// one line per chunk plus the whole prompt -- so it is off unless an
	// operator is watching a query go through. KA_TRACE=1.
	Trace bool
	// ServiceNow* configure the live ticket-lookup feature (default off). The
	// password is read from Secrets Manager via ServiceNowSecretID in AWS, or
	// from ServiceNowPassword for local dev; never both on a given deploy.
	ServiceNowMode     string
	ServiceNowURL      string
	ServiceNowUser     string
	ServiceNowSecretID string
	ServiceNowPassword string
	ServiceNowLimit    int
	ServiceNowTimeout  time.Duration
	// ServiceNowClassify selects the optional LLM ticket-intent fallback:
	// "off" (heuristic only), "ollama", or "bedrock". It reuses the rewrite
	// model/endpoint config.
	ServiceNowClassify string
	// TeamMetadata is the raw KA_TEAM_METADATA JSON (slug -> {serviceNowGroup,
	// contact}); parsed at startup. Plain config in all environments, not a
	// secret.
	TeamMetadata string
}

func Load() Config {
	return Config{
		Addr:               envOr("KA_ADDR", ":8080"),
		FixturesDir:        os.Getenv("KA_FIXTURES_DIR"),
		OpenSearchURL:      envOr("KA_OPENSEARCH_URL", "http://localhost:9200"),
		OpenSearchIdx:      envOr("KA_OPENSEARCH_INDEX", "kb-chunks"),
		PostgresDSN:        envOr("KA_POSTGRES_DSN", "postgres://ka:ka@localhost:5432/ka?sslmode=disable"),
		LLMMode:            envOr("KA_LLM_MODE", "mock"),
		AnthropicAPIKey:    os.Getenv("ANTHROPIC_API_KEY"),
		AnthropicModel:     envOr("KA_ANTHROPIC_MODEL", "claude-sonnet-5-5"),
		AnthropicSecretID:  os.Getenv("KA_ANTHROPIC_SECRET_ID"),
		BedrockClaudeModel: os.Getenv("KA_BEDROCK_CLAUDE_MODEL"),
		ClaudeContextLimit: envInt("KA_CLAUDE_CONTEXT_LIMIT", 0),
		NearLimitFraction:  envFloat("KA_NEAR_LIMIT_FRACTION", 0.8),
		TopK:               envInt("KA_TOP_K", 8),
		RerankTopN:         envInt("KA_RERANK_TOP_N", 6),
		MaxContext:         envInt("KA_MAX_CONTEXT", 10),
		RerankMode:         envOr("KA_RERANK_MODE", "off"),
		RerankURL:          envOr("KA_RERANK_URL", envOr("KA_OLLAMA_URL", "http://localhost:11434")),
		RerankModel:        envOr("KA_RERANK_MODEL", "gpt-oss:20b"),
		// A local 20b takes ~12s to rank 20 chunks from cold, and this sits
		// in front of every answer. The ceiling is generous enough not to
		// trip on a model load, and the orchestrator falls back to
		// retrieval order when it does trip.
		RerankTimeout: envDuration("KA_RERANK_TIMEOUT", 45*time.Second),
		RewriteMode:   envOr("KA_REWRITE_MODE", "off"),
		RewriteURL:    envOr("KA_REWRITE_URL", envOr("KA_RERANK_URL", envOr("KA_OLLAMA_URL", "http://localhost:11434"))),
		RewriteModel:  envOr("KA_REWRITE_MODEL", "gpt-oss:20b"),
		// Rewriting one short question is far less work than ranking twenty
		// chunks, but it sits in front of retrieval, so it gets a tighter
		// ceiling than the reranker's.
		RewriteTimeout: envDuration("KA_REWRITE_TIMEOUT", 20*time.Second),
		RetrieveMode:   envOr("KA_RETRIEVE_MODE", "single"),
		RelevanceFloor: envFloat("KA_RELEVANCE_FLOOR", 0.81),
		QueryLogBucket: os.Getenv("KA_QUERYLOG_BUCKET"),
		AdminUsers:     envList("KA_ADMIN_USERS"),
		ReviewBucket:   os.Getenv("KA_REVIEW_BUCKET"),

		UsageTable:         os.Getenv("KA_USAGE_TABLE"),
		UsageRetentionDays: envInt("KA_USAGE_RETENTION_DAYS", 400),
		ModelPrices:        os.Getenv("KA_MODEL_PRICES"),
		ModelPricesAsOf:    os.Getenv("KA_MODEL_PRICES_AS_OF"),
		TeamUsageLimits:    os.Getenv("KA_TEAM_USAGE_LIMITS"),
		UsageAlarmFraction: envFloat("KA_USAGE_ALARM_FRACTION", 0.8),

		Trace: envBool("KA_TRACE", false),

		ServiceNowMode:     envOr("KA_SERVICENOW_MODE", "off"),
		ServiceNowURL:      os.Getenv("KA_SERVICENOW_URL"),
		ServiceNowUser:     os.Getenv("KA_SERVICENOW_USER"),
		ServiceNowSecretID: os.Getenv("KA_SERVICENOW_SECRET_ID"),
		ServiceNowPassword: os.Getenv("KA_SERVICENOW_PASSWORD"),
		ServiceNowLimit:    envInt("KA_SERVICENOW_LIMIT", 5),
		ServiceNowTimeout:  envDuration("KA_SERVICENOW_TIMEOUT", 15*time.Second),
		ServiceNowClassify: envOr("KA_SERVICENOW_CLASSIFY", "off"),
		TeamMetadata:       os.Getenv("KA_TEAM_METADATA"),
	}
}

func envBool(k string, d bool) bool {
	if v := os.Getenv(k); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return d
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func envFloat(k string, d float64) float64 {
	if v := os.Getenv(k); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return d
}

func envInt(k string, d int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return d
}

func envDuration(k string, d time.Duration) time.Duration {
	if v := os.Getenv(k); v != "" {
		if t, err := time.ParseDuration(v); err == nil {
			return t
		}
	}
	return d
}

// envList splits a comma-separated env var into a trimmed, non-empty slice.
func envList(k string) []string {
	var out []string
	for _, p := range strings.Split(os.Getenv(k), ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
