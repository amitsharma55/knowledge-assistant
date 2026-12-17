package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	// The distroless image has no /usr/share/zoneinfo; embed it so the usage
	// tab's Central-time days load in the container as they do on a laptop.
	_ "time/tzdata"

	"github.com/example/knowledge-assistant/internal/awsx"
	"github.com/example/knowledge-assistant/internal/chunker"
	"github.com/example/knowledge-assistant/internal/classify"
	"github.com/example/knowledge-assistant/internal/embed"
	"github.com/example/knowledge-assistant/internal/github"
	"github.com/example/knowledge-assistant/internal/index"
	"github.com/example/knowledge-assistant/internal/osclient"
	"github.com/example/knowledge-assistant/internal/pii"
	"github.com/example/knowledge-assistant/internal/rag"
	"github.com/example/knowledge-assistant/internal/rerank"
	"github.com/example/knowledge-assistant/internal/review"
	"github.com/example/knowledge-assistant/internal/rewrite"
	"github.com/example/knowledge-assistant/internal/servicenow"
	"github.com/example/knowledge-assistant/internal/team"
	"github.com/example/knowledge-assistant/internal/usage"
	"github.com/example/knowledge-assistant/services/chat-api/internal/anthropic"
	"github.com/example/knowledge-assistant/services/chat-api/internal/bedrock"
	"github.com/example/knowledge-assistant/services/chat-api/internal/config"
	"github.com/example/knowledge-assistant/services/chat-api/internal/handler"
	"github.com/example/knowledge-assistant/services/chat-api/internal/middleware"
	"github.com/example/knowledge-assistant/services/chat-api/internal/opensearch"
	"github.com/example/knowledge-assistant/services/chat-api/internal/querylog"
	"github.com/example/knowledge-assistant/services/chat-api/internal/repo"
	"github.com/example/knowledge-assistant/services/chat-api/internal/secrets"
	"github.com/example/knowledge-assistant/services/chat-api/internal/session"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
)

func main() {
	cfg := config.Load()
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	// Token metering. Prices and limits always parse (bad JSON stops startup);
	// the store, and so any metering at all, exists only with KA_USAGE_TABLE.
	usageCfg, err := usageFromConfig(context.Background(), cfg)
	if err != nil {
		log.Error("token usage config invalid", "err", err)
		os.Exit(2)
	}

	// Built from the shared constructor so this and the indexer cannot end
	// up on different models; mismatched vectors return results that look
	// fine and mean nothing.
	embedOpts := embed.OptionsFromEnv()
	embedOpts.Prices = usageCfg.Prices
	embedder, embedDim, err := embed.New(embedOpts)
	if err != nil {
		log.Error("embedder config invalid", "err", err)
		os.Exit(1)
	}
	log.Info("using embedder", "mode", embedOpts.Mode, "model", embedOpts.Model, "dim", embedDim)

	var retriever rag.Retriever
	switch {
	case cfg.FixturesDir != "":
		memStore := opensearch.NewMemoryStore(embedder)
		n, err := preloadFixtures(context.Background(), memStore, cfg.FixturesDir)
		if err != nil {
			log.Error("preload fixtures failed", "err", err)
			os.Exit(1)
		}
		log.Info("preloaded fixtures", "chunks", n, "dir", cfg.FixturesDir)
		retriever = memStore
	default:
		osHTTP, err := osclient.New(context.Background(), cfg.OpenSearchURL, 10*time.Second)
		if err != nil {
			log.Error("opensearch client init failed", "err", err)
			os.Exit(1)
		}
		retriever = &opensearch.Client{
			BaseURL:  cfg.OpenSearchURL,
			Index:    cfg.OpenSearchIdx,
			HTTP:     osHTTP,
			Embedder: embedder,
		}
		log.Info("using opensearch", "url", cfg.OpenSearchURL, "index", cfg.OpenSearchIdx)
	}

	// The Claude key may live in Secrets Manager rather than the environment:
	// the EKS pod may read the secret but never carries the key on disk. Fail
	// fast if it is configured but unreadable -- a broken key must stop the
	// process, not silently degrade the answer path.
	if cfg.AnthropicSecretID != "" {
		sm, err := secrets.Client(context.Background())
		if err != nil {
			log.Error("secrets client", "err", err)
			os.Exit(1)
		}
		key, err := secrets.FetchAPIKey(context.Background(), sm, cfg.AnthropicSecretID)
		if err != nil {
			log.Error("read anthropic key from secrets manager", "err", err)
			os.Exit(1)
		}
		cfg.AnthropicAPIKey = key
	}

	var llm rag.LLM
	switch cfg.LLMMode {
	case "anthropic":
		if cfg.AnthropicAPIKey == "" {
			log.Error("KA_LLM_MODE=anthropic but no key; set ANTHROPIC_API_KEY or KA_ANTHROPIC_SECRET_ID")
			os.Exit(1)
		}
		llm = &anthropic.Client{
			APIKey:    cfg.AnthropicAPIKey,
			Model:     cfg.AnthropicModel,
			MaxTokens: 1024,
			HTTP:      &http.Client{Timeout: 120 * time.Second},
			Prices:    usageCfg.Prices,
			Log:       log,
		}
		log.Info("using anthropic", "model", cfg.AnthropicModel)
	case "bedrock":
		if cfg.BedrockClaudeModel == "" {
			log.Error("KA_LLM_MODE=bedrock but KA_BEDROCK_CLAUDE_MODEL is unset; set it to the Bedrock model or inference-profile id")
			os.Exit(2)
		}
		client, err := awsx.BedrockRuntime(context.Background())
		if err != nil {
			log.Error("bedrock answer model", "err", err)
			os.Exit(1)
		}
		llm = bedrock.NewClaude(client, bedrock.Claude{
			Model:             cfg.BedrockClaudeModel,
			MaxTokens:         1024,
			ContextLimit:      cfg.ClaudeContextLimit,
			NearLimitFraction: cfg.NearLimitFraction,
			Prices:            usageCfg.Prices,
			Log:               log,
		})
		log.Info("using bedrock claude", "model", cfg.BedrockClaudeModel)
	default:
		llm = bedrock.MockLLM{}
		log.Info("using mock LLM")
	}

	orch := &rag.Orchestrator{
		Retriever:      retriever,
		LLM:            llm,
		TopK:           cfg.TopK,
		RerankN:        cfg.RerankTopN,
		MaxContext:     cfg.MaxContext,
		RelevanceFloor: cfg.RelevanceFloor,
		Log:            log,
		Trace:          cfg.Trace,
	}
	if c, ok := retriever.(rag.Counter); ok {
		orch.Counter = c
	}
	// Query capture is opt-in via KA_QUERYLOG_BUCKET and needs AWS creds, so it
	// stays off for local/fixtures runs. The chat-api role must allow
	// s3:PutObject on the bucket for this to succeed (captures that fail are
	// logged, never fatal -- see querylog.S3.Record).
	if cfg.QueryLogBucket != "" {
		s3c, err := awsx.S3(context.Background())
		if err != nil {
			log.Error("query capture: s3 client", "err", err)
			os.Exit(1)
		}
		orch.QueryLog = &querylog.S3{Client: s3c, Bucket: cfg.QueryLogBucket, Prefix: "querylog", Log: log}
		log.Info("query capture enabled", "bucket", cfg.QueryLogBucket)
	}
	switch cfg.RerankMode {
	case "ollama":
		orch.Reranker = rerank.Ollama{
			BaseURL: cfg.RerankURL,
			Model:   cfg.RerankModel,
			HTTP:    &http.Client{Timeout: cfg.RerankTimeout, Transport: usage.OllamaTransport{Caller: "rerank"}},
		}
		log.Info("using reranker", "mode", "ollama", "model", cfg.RerankModel,
			"url", cfg.RerankURL, "timeout", cfg.RerankTimeout)
	case "bedrock":
		client, err := awsx.BedrockRuntime(context.Background())
		if err != nil {
			log.Error("bedrock reranker", "err", err)
			os.Exit(1)
		}
		orch.Reranker = rerank.NewBedrock(cfg.RerankModel, metered("rerank", client, usageCfg, log))
		log.Info("using reranker", "mode", "bedrock", "model", cfg.RerankModel)
	case "", "off":
		log.Info("reranker disabled; chunks stay in vector-search order")
	default:
		log.Error("unknown KA_RERANK_MODE; want \"ollama\", \"bedrock\" or \"off\"", "mode", cfg.RerankMode)
		os.Exit(2)
	}

	switch cfg.RewriteMode {
	case "ollama":
		orch.Rewriter = rewrite.Ollama{
			BaseURL: cfg.RewriteURL,
			Model:   cfg.RewriteModel,
			HTTP:    &http.Client{Timeout: cfg.RewriteTimeout, Transport: usage.OllamaTransport{Caller: "rewrite"}},
		}
		log.Info("using query rewriter", "mode", "ollama", "model", cfg.RewriteModel,
			"url", cfg.RewriteURL, "timeout", cfg.RewriteTimeout)
	case "bedrock":
		client, err := awsx.BedrockRuntime(context.Background())
		if err != nil {
			log.Error("bedrock rewriter", "err", err)
			os.Exit(1)
		}
		orch.Rewriter = rewrite.NewBedrock(cfg.RewriteModel, 0, metered("rewrite", client, usageCfg, log))
		log.Info("using query rewriter", "mode", "bedrock", "model", cfg.RewriteModel)
	case "", "off":
		log.Info("query rewriter disabled; follow-ups retrieve on their literal words")
	default:
		log.Error("unknown KA_REWRITE_MODE; want \"ollama\", \"bedrock\" or \"off\"", "mode", cfg.RewriteMode)
		os.Exit(2)
	}

	switch cfg.RetrieveMode {
	case "dual":
		orch.DualRetrieval = true
		log.Info("using dual retrieval; searching the question and its rewrite, then merging")
	case "", "single":
	default:
		log.Error("unknown KA_RETRIEVE_MODE; want \"single\" or \"dual\"", "mode", cfg.RetrieveMode)
		os.Exit(2)
	}
	if orch.DualRetrieval && orch.Rewriter == nil {
		// Dual retrieval merges a question with its rewrite. With no
		// rewriter there is no second query, so this is a configuration
		// that silently does nothing.
		log.Warn("KA_RETRIEVE_MODE=dual has no effect while KA_REWRITE_MODE is off")
	}

	meta, err := team.ParseMetadata(cfg.TeamMetadata)
	if err != nil {
		log.Error("team metadata", "err", err)
		os.Exit(2)
	}
	metaRegistry := team.NewRegistry(team.ApplyMetadata(team.DefaultInfos(), meta))

	// GitHub commit lookup is on when any team names a githubRepo in
	// KA_TEAM_METADATA; otherwise commit phrasing is a normal document question.
	for _, in := range metaRegistry.All() {
		if in.GitHubRepo != "" {
			orch.Commits = commitSource{reg: metaRegistry, cli: github.Client{Token: os.Getenv("KA_GITHUB_TOKEN"), HTTP: &http.Client{Timeout: 15 * time.Second}}}
			log.Info("github commit lookup enabled")
			break
		}
	}

	// Live ServiceNow ticket lookup. Off by default: Tickets stays nil and
	// ticket phrasing is answered as a normal document question. When on, the
	// password resolves from Secrets Manager (AWS) or the env (local dev), and
	// per-team workgroups come from KA_TEAM_METADATA.
	switch cfg.ServiceNowMode {
	case "on":
		pw := cfg.ServiceNowPassword
		if cfg.ServiceNowSecretID != "" {
			sm, err := secrets.Client(context.Background())
			if err != nil {
				log.Error("servicenow secrets client", "err", err)
				os.Exit(1)
			}
			pw, err = secrets.FetchAPIKey(context.Background(), sm, cfg.ServiceNowSecretID)
			if err != nil {
				log.Error("servicenow password from secrets manager", "err", err)
				os.Exit(1)
			}
		}
		if cfg.ServiceNowURL == "" || cfg.ServiceNowUser == "" || pw == "" {
			log.Error("KA_SERVICENOW_MODE=on but URL, user, or password is missing")
			os.Exit(2)
		}
		snCli := servicenow.Client{
			BaseURL:  cfg.ServiceNowURL,
			User:     cfg.ServiceNowUser,
			Password: pw,
			HTTP:     &http.Client{Timeout: cfg.ServiceNowTimeout},
		}
		orch.Tickets = ticketSource{reg: metaRegistry, cli: snCli}
		orch.Vulns = vulnSource{reg: metaRegistry, cli: snCli}
		orch.TicketLimit = cfg.ServiceNowLimit
		log.Info("servicenow ticket lookup enabled", "url", cfg.ServiceNowURL, "user", cfg.ServiceNowUser)

		// Optional LLM intent fallback, only when tickets are on. Reuses the
		// rewrite model/endpoint config.
		switch cfg.ServiceNowClassify {
		case "ollama":
			orch.Classifier = classify.Ollama{BaseURL: cfg.RewriteURL, Model: cfg.RewriteModel, HTTP: &http.Client{Timeout: cfg.RewriteTimeout, Transport: usage.OllamaTransport{Caller: "classify"}}}
			log.Info("ticket intent classifier enabled", "mode", "ollama", "model", cfg.RewriteModel)
		case "bedrock":
			bc, err := awsx.BedrockRuntime(context.Background())
			if err != nil {
				log.Error("bedrock classifier", "err", err)
				os.Exit(1)
			}
			orch.Classifier = classify.NewBedrock(cfg.RewriteModel, metered("classify", bc, usageCfg, log))
			log.Info("ticket intent classifier enabled", "mode", "bedrock", "model", cfg.RewriteModel)
		case "", "off":
			log.Info("ticket intent classifier disabled; heuristic only")
		default:
			log.Error("unknown KA_SERVICENOW_CLASSIFY; want \"ollama\", \"bedrock\" or \"off\"", "mode", cfg.ServiceNowClassify)
			os.Exit(2)
		}
	case "", "off":
		log.Info("servicenow ticket lookup disabled")
	default:
		log.Error("unknown KA_SERVICENOW_MODE; want \"on\" or \"off\"", "mode", cfg.ServiceNowMode)
		os.Exit(2)
	}

	r := chi.NewRouter()
	r.Use(chimw.RequestID, chimw.RealIP, chimw.Recoverer, chimw.Timeout(180*time.Second))
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })

	sessions := session.NewStore(embedder, 30*time.Minute)
	detector := pii.NewRegexDetector()
	var reviewStore review.Store
	var publish, unpublish func(context.Context, review.Item) error
	var sourceH *handler.SourceHandler
	if cfg.ReviewBucket != "" {
		s3c, err := awsx.S3(context.Background())
		if err != nil {
			log.Error("review: S3 client failed; set AWS_REGION and credentials, or unset KA_REVIEW_BUCKET", "err", err)
			os.Exit(1)
		}
		s3Store := review.NewS3Store(s3c, cfg.ReviewBucket)
		reviewStore, publish, unpublish = s3Store, s3Store.Publish, s3Store.Unpublish
		// The review bucket is the docs bucket the reseed indexes, so it holds
		// every document a citation can point at.
		sourceH = &handler.SourceHandler{S3: s3c, Bucket: cfg.ReviewBucket, Review: s3Store, Log: log}
		log.Info("review queue: s3", "bucket", cfg.ReviewBucket)
	} else {
		reviewStore = review.NewMemoryStore()
		log.Warn("review queue in memory; pending uploads are lost on restart and approved uploads on reseed; set KA_REVIEW_BUCKET")
	}

	var uploadIndexer *index.Indexer
	if cfg.FixturesDir == "" { // real OpenSearch mode
		osHTTP, err := osclient.New(context.Background(), cfg.OpenSearchURL, 30*time.Second)
		if err != nil {
			log.Error("opensearch client init failed", "err", err)
			os.Exit(1)
		}
		uploadIndexer = &index.Indexer{
			BaseURL: cfg.OpenSearchURL, Index: cfg.OpenSearchIdx,
			HTTP: osHTTP,
		}
	}

	var repository *repo.Repo
	if cfg.PostgresDSN != "" {
		var err error
		repository, err = repo.New(context.Background(), cfg.PostgresDSN)
		if err != nil {
			log.Warn("postgres unavailable; chats will not persist", "err", err)
		} else {
			log.Info("postgres connected")
			defer repository.Close()
		}
	}

	registry := team.NewRegistry(team.DefaultInfos())
	resolver := middleware.StaticResolver{Registry: registry, Members: middleware.DemoMembers()}

	authed := r.With(middleware.Auth(true /* dev */), middleware.WithScope(registry, resolver))
	authed.Method(http.MethodGet, "/v1/teams", &handler.TeamsHandler{Registry: registry})
	chatH := &handler.ChatHandler{
		Orchestrator: orch, Sessions: sessions, Repo: repository, Log: log, Trace: cfg.Trace,
	}
	// Only a real store: a nil *Store in the interface would read as non-nil
	// and start tallies with nowhere to write them.
	if usageCfg.Store != nil {
		usageCfg.Store.Log = log
		chatH.Usage = usageCfg.Store
		log.Info("token metering enabled", "table", cfg.UsageTable, "teamsWithLimits", len(usageCfg.Limits))
	}
	authed.Method(http.MethodPost, "/v1/chat/messages", chatH)
	uploadH := &handler.UploadHandler{
		Sessions: sessions, Detector: detector, Review: reviewStore, Log: log,
	}
	authed.Method(http.MethodPost, "/v1/uploads", uploadH)
	authed.Get("/v1/uploads/mine", uploadH.Mine)
	if sourceH != nil {
		authed.Method(http.MethodGet, "/v1/source", sourceH)
	}

	// Admin review queue: uploads land here (not the index) and only an admin's
	// approval promotes them. Gated by the KA_ADMIN_USERS allowlist.
	adminH := &handler.AdminHandler{
		Review: reviewStore, Indexer: uploadIndexer, Embedder: embedder, Publish: publish, Unpublish: unpublish, Log: log,
	}
	adminAuthed := authed.With(middleware.RequireAdmin(cfg.AdminUsers))
	adminAuthed.Get("/v1/admin/pending", adminH.List)
	adminAuthed.Get("/v1/admin/pending/{id}/text", adminH.Text)
	adminAuthed.Get("/v1/admin/pending/{id}/original", adminH.Original)
	adminAuthed.Post("/v1/admin/pending/{id}/approve", adminH.Approve)
	adminAuthed.Post("/v1/admin/pending/{id}/reject", adminH.Reject)

	// Token usage for the Admin Usage tab. With metering off the handler answers
	// {"enabled": false} and the UI hides the tab. Same nil-interface guard as
	// the chat handler.
	// Days are Central time, where the teams work; see UsageHandler on limits.
	central, err := time.LoadLocation("America/Chicago")
	if err != nil {
		log.Error("usage: load America/Chicago, falling back to UTC days", "err", err)
	}
	usageH := &handler.UsageHandler{Limits: usageCfg.Limits, AlarmFraction: cfg.UsageAlarmFraction,
		Prices: usageCfg.Prices, PricesAsOf: cfg.ModelPricesAsOf, Loc: central, Log: log}
	if usageCfg.Store != nil {
		usageH.Store = usageCfg.Store
	}
	adminAuthed.Method(http.MethodGet, "/v1/admin/usage", usageH)
	adminAuthed.Put("/v1/admin/usage/limits/{team}", usageH.SetLimit)
	if repository != nil {
		ch := &handler.ChatsHandler{Repo: repository, Log: log}
		authed.Get("/v1/chats", ch.List)
		authed.Post("/v1/chats", ch.Create)
		authed.Get("/v1/chats/{id}/messages", ch.Messages)
		authed.Patch("/v1/chats/{id}", ch.Rename)
		authed.Delete("/v1/chats/{id}", ch.Delete)
	}

	srv := &http.Server{Addr: cfg.Addr, Handler: r, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		log.Info("chat-api listening", "addr", cfg.Addr, "llm", cfg.LLMMode)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("server failed", "err", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

// preloadFixtures walks one subdirectory per team under dir (e.g.
// fixtures/coupa, fixtures/star, fixtures/hr), deriving the team from the
// directory name and stamping it on every chunk. The directory name is
// validated against team.Registry before it is trusted as a team: an
// unregistered directory (stray dir, typo, a macOS ".DS_Store"-as-dir
// artifact, etc.) must never become a phantom team that gets served
// through rag.Scope filtering. On such a directory this fails startup
// outright rather than silently skipping it, so a misnamed or bogus
// fixtures directory is caught immediately instead of quietly serving an
// incomplete (or, worse, differently-scoped) corpus.
func preloadFixtures(ctx context.Context, store *opensearch.MemoryStore, dir string) (int, error) {
	registry := team.NewRegistry(team.DefaultInfos())
	teamDirs, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, td := range teamDirs {
		if !td.IsDir() {
			continue
		}
		teamSlug := td.Name()
		if _, err := registry.Parse(teamSlug); err != nil {
			return total, fmt.Errorf("preload fixtures: %q under %q is not a registered team: %w", teamSlug, dir, err)
		}
		teamPath := filepath.Join(dir, teamSlug)
		entries, err := os.ReadDir(teamPath)
		if err != nil {
			return total, err
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			body, err := os.ReadFile(filepath.Join(teamPath, e.Name()))
			if err != nil {
				return total, err
			}
			pageID := strings.TrimSuffix(e.Name(), ".md")
			title := strings.ReplaceAll(pageID, "-", " ")
			for i, c := range chunker.Split(string(body), 800, 100) {
				err := store.Upsert(ctx, rag.Chunk{
					ID:          teamSlug + ":" + pageID + ":" + itoa(i),
					Team:        teamSlug,
					SpaceKey:    "DEMO",
					PageID:      pageID,
					PageTitle:   title,
					SectionPath: c.SectionPath,
					URL:         "file://" + filepath.Join(teamPath, e.Name()),
					Text:        c.Text,
				})
				if err != nil {
					return total, err
				}
				total++
			}
		}
	}
	return total, nil
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [8]byte
	p := len(b)
	for i > 0 {
		p--
		b[p] = byte('0' + i%10)
		i /= 10
	}
	return string(b[p:])
}
