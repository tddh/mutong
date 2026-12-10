// @title           重明 (Mutong) API
// @version         1.0
// @description     面向 Kubernetes 集群的资源可视化与智能运维（AIOps）平台
// @host            localhost:8888
// @BasePath        /
// @securityDefinitions.apikey ApiKeyAuth
// @in              header
// @name            Authorization

// cmd/myapp/main.go
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gitee.com/tddh/mutong/config"
	"gitee.com/tddh/mutong/controllers"
	oauth2ctrl "gitee.com/tddh/mutong/controllers/oauth2"
	"gitee.com/tddh/mutong/interfaces"
	alert_interfaces "gitee.com/tddh/mutong/interfaces/alert"
	alert_models "gitee.com/tddh/mutong/models/alert"
	oauth2model "gitee.com/tddh/mutong/models/oauth2"
	retro_model "gitee.com/tddh/mutong/models/retrospective"
	"gitee.com/tddh/mutong/services"
	alert "gitee.com/tddh/mutong/services/alert"
	audstore "gitee.com/tddh/mutong/services/audit"
	authsvc "gitee.com/tddh/mutong/services/auth"
	diagnosis_svc "gitee.com/tddh/mutong/services/diagnosis"
	execService "gitee.com/tddh/mutong/services/executor"
	logsearch "gitee.com/tddh/mutong/services/logsearch"
	prometheus_svc "gitee.com/tddh/mutong/services/prometheus"
	"gitee.com/tddh/mutong/services/prompt"
	retrospective_svc "gitee.com/tddh/mutong/services/retrospective"
	"gitee.com/tddh/mutong/services/search"
	"gitee.com/tddh/mutong/services/terminal"
	"gitee.com/tddh/mutong/services/trace"
	_ "github.com/apache/skywalking-go"
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/google/gops/agent"
	"github.com/google/uuid"
	"github.com/grafana/pyroscope-go"
	"github.com/ory/fosite"
	"github.com/redis/go-redis/v9"
	"github.com/spf13/cobra"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"go.uber.org/zap"
	kubernetes "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

var rootCmd = &cobra.Command{
	Use:   "mutong.ink",
	Short: "mutong",
	Run:   runApp,
}

var (
	configPath      string
	logLevel        string
	scopeServerAddr string
	gopsEnabled     bool
)

func init() {
	rootCmd.Flags().StringVarP(&configPath, "config", "c", "configs/", "config directory path")
	rootCmd.Flags().StringVarP(&logLevel, "log-level", "", "info", "error info warning debug ")
	rootCmd.Flags().StringVarP(&scopeServerAddr, "scope-server-addr", "", "", "pyroscope server address; empty disables continuous profiling")
	rootCmd.Flags().BoolVar(&gopsEnabled, "gops", false, "enable the gops diagnostics agent")
}

func runApp(cmd *cobra.Command, args []string) {
	maxProcs := runtime.NumCPU()
	if envProcs := os.Getenv("MUTONG_MAX_PROCS"); envProcs != "" {
		if parsed, err := strconv.Atoi(envProcs); err == nil && parsed > 0 {
			maxProcs = parsed
		}
	}
	runtime.GOMAXPROCS(maxProcs)

	cfg, cfgErr := initializeConfig(configPath)
	if cfgErr != nil {
		fmt.Fprintf(os.Stderr, "failed to initialize configuration: %v\n", cfgErr)
		os.Exit(1)
	}
	logger := cfg.Logger
	authsvc.SetSessionLogger(cfg.GetLogger())
	startDiagnostics(logger)

	// 确保资源在退出时关闭
	defer func() {
		if err := cfg.Close(); err != nil {
			logger.Error("Error closing resources", zap.Error(err))
		}
		logger.Info("All resources closed successfully")
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logger.Error("Signal handler goroutine panic recovered", zap.Any("panic", r))
			}
		}()
		sig := <-sigCh
		logger.Info("Received signal, initiating graceful shutdown...", zap.Any("signal", sig))
		cancel()
	}()

	oauth2Provider, rdb := initOAuth2(cfg)

	// Create session manager for middleware and OIDC flows.
	sessionKey, sessionErr := resolveSessionSecret(cfg, logger)
	if sessionErr != nil {
		logger.Error("Failed to initialize session secret", zap.Error(sessionErr))
		os.Exit(1)
	}
	sessions := authsvc.NewSessionManager(sessionKey, 24*time.Hour)

	// Create OIDC client for access token validation and route registration
	var oidcClient *authsvc.ZitadelOIDCClient
	if cfg.Auth.Mode == "hybrid" || cfg.Auth.Mode == "zitadel" {
		c, err := authsvc.NewZitadelOIDCClient(context.Background(), cfg.Auth.Zitadel)
		if err != nil {
			logger.Warn("Failed to initialize Zitadel OIDC client", zap.Error(err))
		} else {
			oidcClient = c
		}
	}

	roleSvc, userSvc, k8sresourceSvc, alertProcessor, graphDB, labelSyncer, traceSyncer, flowSyncer := initializeServices(cfg)
	ctrls := initializeControllers(roleSvc, userSvc, k8sresourceSvc, cfg)
	ctrls.InitCollectWithContext(ctx)

	var inspectionProcessor interfaces.InspectionProcessor
	var err error
	inspectionProcessor, err = cfg.InitInspectionService(cfg.GetLogger(), cfg.GetGraphDB())
	if err != nil {
		logger.Warn("Failed to initialize inspection service", zap.Error(err))
	} else if inspectionProcessor != nil {
		if err := inspectionProcessor.Start(); err != nil {
			logger.Warn("Failed to start inspection service", zap.Error(err))
		}
	}

	defer func() {
		if inspectionProcessor != nil {
			inspectionProcessor.Stop()
		}
	}()
	engine, k8sExec, diagEngine, chatManager, autoDiag, termMgr := initializeGin(ctx, ctrls, userSvc, cfg.Logger, alertProcessor, inspectionProcessor, graphDB, k8sresourceSvc, cfg, oauth2Provider, rdb, sessions, oidcClient)

	addr := os.Getenv("MUTONG_ADDR")
	if addr == "" {
		addr = cfg.Server.Address
	}
	port := os.Getenv("MUTONG_PORT")
	if port == "" {
		port = fmt.Sprintf("%d", cfg.Server.Port)
	}

	srv := &http.Server{
		Addr:         addr + ":" + port,
		Handler:      engine,
		ReadTimeout:  time.Duration(cfg.Server.ReadTimeoutSec) * time.Second,
		WriteTimeout: time.Duration(cfg.Server.WriteTimeoutSec) * time.Second,
		IdleTimeout:  time.Duration(cfg.Server.IdleTimeoutSec) * time.Second,
	}

	go func() {
		defer func() {
			if r := recover(); r != nil {
				logger.Error("HTTP server goroutine panic recovered", zap.Any("panic", r))
			}
		}()
		logger.Info("HTTP server starting", zap.String("port", port))
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("Server error", zap.Error(err))
		}
	}()

	go func() {
		defer func() {
			if r := recover(); r != nil {
				logger.Error("Shutdown handler goroutine panic recovered", zap.Any("panic", r))
			}
		}()
		<-ctx.Done()
		logger.Info("Context cancelled, shutting down server...")
		k8sresourceSvc.Stop()
		if aSvc, ok := alertProcessor.(*alert.AlertService); ok {
			aSvc.Stop()
		}
		if k8sExec != nil {
			k8sExec.Stop()
		}
		if diagEngine != nil {
			diagEngine.Stop()
		}
		if chatManager != nil {
			chatManager.Stop()
		}
		if autoDiag != nil {
			autoDiag.Stop()
		}
		if termMgr != nil {
			termMgr.StopCleanup()
		}
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), time.Duration(cfg.Server.ShutdownTimeoutSec)*time.Second)
		defer shutdownCancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Error("Server forced to shutdown", zap.Error(err))
		}
	}()

	if cfg.BusinessTopology.Enabled && labelSyncer != nil {
		go func() {
			defer func() {
				if r := recover(); r != nil {
					logger.Error("BusinessLabelSyncer goroutine panic recovered", zap.Any("panic", r))
				}
			}()
			labelSyncer.Start()
		}()
		defer labelSyncer.Stop()
	}

	if cfg.NebulaCleanup.Enabled {
		retentionDays := cfg.NebulaCleanup.RetentionDays
		if retentionDays <= 0 {
			retentionDays = 7
		}
		cleanupInterval := cfg.NebulaCleanup.CleanupInterval
		if cleanupInterval <= 0 {
			cleanupInterval = 24
		}
		batchSize := cfg.NebulaCleanup.BatchSize
		if batchSize <= 0 {
			batchSize = 1000
		}
		k8sresourceSvc.StartPeriodicCleanup(time.Duration(cleanupInterval)*time.Hour, retentionDays, batchSize)
	}

	if traceSyncer != nil {
		go func() {
			defer func() {
				if r := recover(); r != nil {
					logger.Error("TraceTopologySyncer goroutine panic recovered", zap.Any("panic", r))
				}
			}()
			traceSyncer.Start()
		}()
		defer traceSyncer.Stop()
	}

	if flowSyncer != nil {
		go func() {
			defer func() {
				if r := recover(); r != nil {
					logger.Error("FlowTopologySyncer goroutine panic recovered", zap.Any("panic", r))
				}
			}()
			flowSyncer.Start()
		}()
		defer flowSyncer.Stop()
	}

	<-ctx.Done()
}

// startDiagnostics enables optional profiling/diagnostics tooling. Both are
// opt-in and neither may abort startup: a missing profiler backend must not
// take the platform down.
func startDiagnostics(logger *zap.Logger) {
	if scopeServerAddr != "" {
		if _, err := pyroscope.Start(pyroscope.Config{
			ApplicationName: "mutong.ink",
			ServerAddress:   scopeServerAddr,
		}); err != nil {
			logger.Error("Failed to start pyroscope profiler, continuing without profiling",
				zap.String("server", scopeServerAddr), zap.Error(err))
		}
	}

	if gopsEnabled {
		if err := agent.Listen(agent.Options{ShutdownCleanup: true}); err != nil {
			logger.Error("Failed to start gops agent", zap.Error(err))
		}
	}
}

func initializeConfig(path string) (*config.Config, error) {
	return config.NewConfig(path)
}

func initializeServices(cfg *config.Config) (interfaces.RoleInterface, interfaces.UserInterface, *services.K8sResoureService, alert_interfaces.AlertProcessor, interfaces.GraphDB, *services.BusinessLabelSyncer, *services.TraceTopologySyncer, *services.FlowTopologySyncer) {
	roleSvc := services.NewRoleService()
	userSvc := services.NewUserService(cfg.DB)

	k8sresourceSvc := services.NewK8sResourceService(
		cfg.GetLogger(),
		cfg.GetGraphDB(),
		cfg.GetCache(),
		cfg.Cluster,
		cfg.GetMessageQueue(),
		cfg.Kafka.Topic,
		roleSvc,
		userSvc,
		cfg.Kafka.MaxRetries,
		cfg.Kafka.RetryBackoffMs,
		&cfg.Cache,
		cfg,
		cfg.Kafka.BusinessWorkloadClient,
		cfg.Kafka.BusinessWorkloadTopic,
		cfg.Kafka.WorkloadKinds,
	)

	// 初始化告警服务
	bizTopoSvc := services.NewBusinessTopologyService(cfg.GetLogger(), cfg.GetGraphDB())
	alertProcessor, err := cfg.InitAlertService(bizTopoSvc)
	if err != nil {
		cfg.Logger.Warn("Failed to initialize alert service", zap.Error(err))
		// 告警服务初始化失败不阻止主程序启动
		alertProcessor = nil
	}

	var labelSyncer *services.BusinessLabelSyncer
	if cfg.BusinessTopology.Enabled {
		nsMapper := services.NewNamespaceMapper(cfg.BusinessTopology)
		businessWorkloadMQ := cfg.GetBusinessWorkloadMessageQueue()

		labelSyncer = services.NewBusinessLabelSyncer(
			cfg.GetLogger(),
			cfg.GetGraphDB(),
			nsMapper,
			cfg.GetCache(),
			cfg.Cluster,
			businessWorkloadMQ,
			cfg.BusinessTopology.AppNameNormalization,
		)
	}

	var traceSyncer *services.TraceTopologySyncer
	if cfg.BusinessTopology.Enabled {
		traceMQ := cfg.GetTraceMessageQueue()
		if traceMQ == nil {
			cfg.Logger.Warn("Trace Kafka client not configured, TraceTopologySyncer disabled")
		} else {
			clusterName := ""
			if cfg.Cluster != nil && len(cfg.Cluster.K8sClusterClient) > 0 {
				for name := range cfg.Cluster.K8sClusterClient {
					clusterName = name
					break
				}
			}
			var err error
			traceSyncer, err = services.NewTraceTopologySyncer(
				cfg.GetLogger(),
				cfg.GetGraphDB(),
				traceMQ,
				clusterName,
				cfg.BusinessTopology.KnownServices,
			)
			if err != nil {
				cfg.Logger.Warn("Failed to initialize TraceTopologySyncer", zap.Error(err))
			}
		}
	}

	// BLS 与 TraceTopologySyncer 共享 relationCache 做 BusinessApp 去重
	if labelSyncer != nil && traceSyncer != nil {
		labelSyncer.SetRelationCache(traceSyncer.RelationCache())
	}

	var flowSyncer *services.FlowTopologySyncer
	if cfg.BusinessTopology.Enabled && traceSyncer != nil {
		flowMQ := cfg.GetFlowMessageQueue()
		if flowMQ == nil {
			cfg.Logger.Warn("Flow Kafka client not configured, FlowTopologySyncer disabled")
		} else {
			flowSyncer = services.NewFlowTopologySyncer(
				cfg.GetLogger(),
				flowMQ,
				traceSyncer,
			)
		}
	}

	return roleSvc, userSvc, k8sresourceSvc.(*services.K8sResoureService), alertProcessor, cfg.GetGraphDB(), labelSyncer, traceSyncer, flowSyncer
}

func initializeControllers(roleSvc interfaces.RoleInterface, userSvc interfaces.UserInterface, k8sresourceSvc interfaces.K8sResourceInterface, cfg *config.Config) *controllers.Controllers {
	ctrls := controllers.NewControllers(roleSvc, userSvc, k8sresourceSvc)
	ctrls.K8sResourceCtrl.AllowSecretReveal = cfg.Kubernetes.AllowSecretReveal
	return ctrls
}

func TraceIDMiddleware() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		if ctx.GetHeader("X-Trace-ID") == "" {
			traceID := uuid.NewString()
			ctx.Request.Header.Set("X-Trace-ID", traceID)
			ctx.Header("X-Trace-ID", traceID)
		}
		ctx.Next()
	}
}

func initOAuth2(cfg *config.Config) (fosite.OAuth2Provider, *redis.Client) {
	if cfg.DB == nil {
		return nil, nil
	}
	var rdb *redis.Client
	if redisAddr := os.Getenv("MUTONG_REDIS_ADDR"); redisAddr != "" {
		redisOpts := &redis.Options{Addr: redisAddr}
		if redisPassword := os.Getenv("MUTONG_REDIS_PASSWORD"); redisPassword != "" {
			redisOpts.Password = redisPassword
		}
		if redisDB := os.Getenv("MUTONG_REDIS_DB"); redisDB != "" {
			if db, err := strconv.Atoi(redisDB); err == nil {
				redisOpts.DB = db
			} else {
				cfg.Logger.Warn("Invalid MUTONG_REDIS_DB value, using default DB 0",
					zap.String("value", redisDB), zap.Error(err))
			}
		}
		rdb = redis.NewClient(redisOpts)
		if redisOpts.Password == "" {
			cfg.Logger.Warn("MUTONG_REDIS_PASSWORD not set, Redis connection will use no authentication",
				zap.String("hint", "Set MUTONG_REDIS_PASSWORD to enable Redis AUTH"))
		}
	} else if cfg.Diagnosis.Session.Redis != "" {
		rdb = redis.NewClient(&redis.Options{
			Addr:     cfg.Diagnosis.Session.Redis,
			Password: cfg.Diagnosis.Session.Password,
			DB:       cfg.Diagnosis.Session.DB,
		})
		if cfg.Diagnosis.Session.Password == "" {
			cfg.Logger.Warn("diagnosis.session.password is empty, Redis connection will use no authentication",
				zap.String("hint", "Set a password in config.diagnosis.yaml session.password field"))
		}
	}
	oauth2Cfg := &authsvc.OAuth2Config{
		IssuerURL:            os.Getenv("MUTONG_ISSUER_URL"),
		AccessTokenLifespan:  1 * time.Hour,
		RefreshTokenLifespan: 168 * time.Hour,
		AuthCodeLifespan:     10 * time.Minute,
	}
	if oauth2Cfg.IssuerURL == "" {
		oauth2Cfg.IssuerURL = "http://localhost:8888"
	}
	return authsvc.NewOAuth2Provider(cfg.DB, oauth2Cfg), rdb
}

func allowedOrigins() []string {
	raw := os.Getenv("MUTONG_ALLOWED_ORIGINS")
	if raw == "" {
		// Deny cross-origin requests by default. Deployments that need CORS
		// must list explicit origins.
		return []string{}
	}
	var origins []string
	for _, o := range strings.Split(raw, ",") {
		o = strings.TrimSpace(o)
		if o == "" || o == "*" {
			// A wildcard is incompatible with credentialed requests and is
			// therefore refused rather than silently weakened.
			continue
		}
		origins = append(origins, o)
	}
	return origins
}

// resolveSessionSecret returns the key used to sign session cookies.
//
// Priority:
//  1. MUTONG_SESSION_SECRET
//  2. auth.global_secret from configuration
//  3. an existing key at MUTONG_SESSION_SECRET_FILE (default data/session_secret)
//  4. a newly generated 32-byte key persisted with 0600 permissions
//
// Multi-replica deployments must provide the same secret via environment
// variable or a shared volume; otherwise sessions are only valid on the
// replica that issued them.
func resolveSessionSecret(cfg *config.Config, logger *zap.Logger) ([]byte, error) {
	if s := os.Getenv("MUTONG_SESSION_SECRET"); s != "" {
		return []byte(s), nil
	}
	if cfg.Auth.GlobalSecret != "" {
		return []byte(cfg.Auth.GlobalSecret), nil
	}

	path := os.Getenv("MUTONG_SESSION_SECRET_FILE")
	if path == "" {
		path = filepath.Join("data", "session_secret")
	}

	if b, err := os.ReadFile(path); err == nil && len(b) >= 32 { //nolint:gosec // path is operator-controlled
		return b, nil
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("generate session secret: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil { //nolint:gosec // path is operator-controlled
		logger.Warn("Could not create session secret directory; sessions will not survive restart",
			zap.String("path", path), zap.Error(err))
		return buf, nil
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil { //nolint:gosec // path is operator-controlled
		logger.Warn("Could not persist session secret; sessions will not survive restart",
			zap.String("path", path), zap.Error(err))
		return buf, nil
	}

	logger.Warn("MUTONG_SESSION_SECRET not set; generated a new session secret",
		zap.String("path", path),
		zap.String("note", "multi-replica deployments must share the secret via environment variable"))
	return buf, nil
}

// setupMiddleware installs the cross-cutting middleware chain. Order matters:
// alert intake verification runs before authentication, and authorization
// runs after identity is established.
func setupMiddleware(engine *gin.Engine, cfg *config.Config, sessions *authsvc.SessionManager, oauth2Provider fosite.OAuth2Provider, oidcClient *authsvc.ZitadelOIDCClient, logger *zap.Logger) {
	engine.Use(gin.Logger())
	engine.Use(gin.Recovery())
	engine.Use(TraceIDMiddleware())

	// Trust X-Forwarded-* only from local loopback by default (the common
	// nginx/sidecar layout). Deployments behind a non-local proxy must list its
	// CIDRs in MUTONG_TRUSTED_PROXIES.
	proxies := os.Getenv("MUTONG_TRUSTED_PROXIES")
	if proxies == "" {
		proxies = "127.0.0.1/32,::1/128"
	}
	_ = engine.SetTrustedProxies(strings.Split(proxies, ","))

	// 未配置显式 origin 时不挂 CORS 中间件：浏览器同源策略默认拒绝跨域，
	// 而 cors.New 对空 AllowOrigins 会 panic，导致默认配置无法启动。
	if origins := allowedOrigins(); len(origins) > 0 {
		engine.Use(cors.New(cors.Config{
			AllowOrigins:     origins,
			AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
			AllowHeaders:     []string{"Content-Type", "Accept", "Authorization", "X-Trace-ID", "X-Role", "X-Admin-Key", "X-Alert-Token", "X-Alertmanager-Signature", "X-Alertmanager-Timestamp"},
			AllowCredentials: true,
		}))
	}
	engine.Use(controllers.AuthMiddleware(logger))
	engine.Use(controllers.WebhookSignatureMiddleware(logger))
	engine.Use(controllers.RateLimitMiddleware(cfg.Server.RateLimitPerSec, time.Second))
	engine.Use(controllers.BearerTokenMiddleware(cfg.DB, sessions, func() authsvc.AccessTokenValidator {
		if oidcClient == nil {
			return nil
		}
		return oidcClient
	}(), oauth2Provider))

	// Redirect legacy unauthenticated paths to their protected /api/v1
	// equivalents. The redirect itself exposes no data.
	engine.Use(func(ctx *gin.Context) {
		p := ctx.Request.URL.Path
		// 重定向必须保留 query string，否则 graph/search 等接口的必填参数
		// （resourceId）会在 308 跳转后丢失，导致 400。
		redirect := func(target string) {
			if ctx.Request.URL.RawQuery != "" {
				target += "?" + ctx.Request.URL.RawQuery
			}
			ctx.Redirect(http.StatusPermanentRedirect, target)
			ctx.Abort()
		}
		switch {
		case strings.HasPrefix(p, "/k8s/"):
			redirect("/api/v1" + p)
			return
		case p == "/users":
			redirect("/api/v1/users")
			return
		case p == "/roles":
			redirect("/api/v1/roles")
			return
		}
		ctx.Next()
	})

	engine.Use(controllers.RequireAuthMiddleware())
	engine.Use(controllers.CasbinMiddleware(logger))
}

// registerHealthz installs the unauthenticated liveness probe. It must be
// called before setupMiddleware so the auth chain never applies to it.
func registerHealthz(engine *gin.Engine) {
	engine.GET("/healthz", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})
}

// resolveViewDir 定位前端构建产物：二进制在哪，前端就在它旁边的 view/dist。
// 候选目录必须含 index.html，避免把空目录或外壳目录当 web root。
// 支持 MUTONG_VIEW_DIR 显式覆盖；不依赖 artifacts 目录。
func resolveViewDir() (string, []string) {
	var candidates []string
	if d := os.Getenv("MUTONG_VIEW_DIR"); d != "" {
		candidates = append(candidates, d)
	}
	candidates = append(candidates, "./view/dist")
	if exe, err := os.Executable(); err == nil {
		base := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(base, "view", "dist"),
			filepath.Join(base, "..", "view", "dist"),
		)
	}
	for _, dir := range candidates {
		if info, err := os.Stat(filepath.Join(dir, "index.html")); err == nil && !info.IsDir() {
			if abs, err := filepath.Abs(dir); err == nil {
				return abs, candidates
			}
			return dir, candidates
		}
	}
	return "", candidates
}

// registerStaticRoutes serves the built frontend and the pre-login pages.
func registerStaticRoutes(engine *gin.Engine, logger *zap.Logger) {
	// Only serve build output. Serving the ./view source tree would expose
	// frontend source files to unauthenticated static-asset requests.
	dir, candidates := resolveViewDir()
	if dir == "" {
		cwd, _ := os.Getwd()
		logger.Warn("No frontend build found, /view/* will return 404",
			zap.String("cwd", cwd), zap.Strings("searched", candidates))
		return
	}
	fs := http.FileServer(http.Dir(dir))
	handler := http.StripPrefix("/view", fs)
	engine.GET("/view/*filepath", func(c *gin.Context) {
		path := c.Request.URL.Path
		// HTML 入口必须每次回源：FileServer 只发 Last-Modified，浏览器会启发式缓存
		// HTML（新鲜期≈文件年龄的10%），导致前端发版后刷新仍拿旧入口引用旧 chunk。
		// 哈希命名的 js/css 内容不可变，可长缓存。
		if strings.HasSuffix(path, ".html") || strings.HasSuffix(path, "/") {
			c.Header("Cache-Control", "no-store")
		} else if strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".css") {
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
		}
		// Public pages and static assets bypass the redirect.
		if path == "/view/login.html" || path == "/view/consent.html" ||
			strings.HasSuffix(path, ".css") || strings.HasSuffix(path, ".js") ||
			strings.HasSuffix(path, ".png") || strings.HasSuffix(path, ".svg") ||
			strings.HasSuffix(path, ".ico") || strings.HasSuffix(path, ".woff2") ||
			strings.HasPrefix(path, "/view/src/") {
			handler.ServeHTTP(c.Writer, c.Request)
			return
		}
		_, hasUser := c.Get("user_id")
		if !hasUser {
			c.Redirect(http.StatusFound, "/view/login.html")
			c.Abort()
			return
		}
		handler.ServeHTTP(c.Writer, c.Request)
	})
	logger.Info("Serving frontend from", zap.String("dir", dir))
}
func initializeGin(ctx context.Context, ctrls *controllers.Controllers, userSvc interfaces.UserInterface, logger *zap.Logger, alertProcessor alert_interfaces.AlertProcessor, inspectionProcessor interfaces.InspectionProcessor, db interfaces.GraphDB, k8sSvc *services.K8sResoureService, cfg *config.Config, oauth2Provider fosite.OAuth2Provider, rdb *redis.Client, sessions *authsvc.SessionManager, oidcClient *authsvc.ZitadelOIDCClient) (*gin.Engine, *execService.K8sExecutor, *diagnosis_svc.Engine, *diagnosis_svc.ChatSessionManager, *execService.AutoDiagnosisPipeline, *terminal.TerminalSessionManager) {
	var execCtrl *controllers.ExecutorController
	var k8sExec *execService.K8sExecutor
	var diagEngine *diagnosis_svc.Engine
	var chatManager *diagnosis_svc.ChatSessionManager
	var autoDiag *execService.AutoDiagnosisPipeline

	engine := gin.New()

	// Liveness probe for the container HEALTHCHECK. Registered before the
	// middleware chain so it stays reachable without credentials.
	registerHealthz(engine)

	setupMiddleware(engine, cfg, sessions, oauth2Provider, oidcClient, logger)

	// Redirect legacy topology URL before static files take over
	engine.Use(func(ctx *gin.Context) {
		if ctx.Request.URL.Path == "/view/topology/resource_graph.html" {
			ctx.Redirect(http.StatusMovedPermanently, "/view/topology")
			ctx.Abort()
			return
		}
		ctx.Next()
	})

	// Serve frontend static files with auth guard for browser access.
	registerStaticRoutes(engine, logger)
	registerGrafanaProxy(engine, cfg, logger)

	engine.GET("/", func(ctx *gin.Context) {
		ctx.Redirect(http.StatusMovedPermanently, "/view/index.html")
	})

	// Legacy path compatibility — redirect to new auth routes
	engine.GET("/login", func(ctx *gin.Context) {
		ctx.Redirect(http.StatusMovedPermanently, "/view/login.html")
	})
	engine.GET("/oidc/login", func(ctx *gin.Context) {
		ctx.Redirect(http.StatusMovedPermanently, "/api/auth/oidc/login")
	})
	engine.POST("/oidc/login", func(ctx *gin.Context) {
		ctx.Redirect(http.StatusMovedPermanently, "/api/auth/oidc/login")
	})

	// Swagger UI is disabled by default; it exposes the full API surface.
	if cfg.Server.EnableSwagger {
		engine.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
	}

	// Register OAuth 2.0 endpoints (public)
	deviceH := oauth2ctrl.NewDeviceHandler(cfg.DB)
	oauth2ctrl.RegisterOAuth2Routes(engine, oauth2Provider, os.Getenv("MUTONG_ISSUER_URL"), deviceH)
	deviceH.RegisterDeviceRoutes(engine)

	var loginLimit *authsvc.LoginLimiter
	if rdb != nil {
		loginLimit = authsvc.NewLoginLimiter(rdb)
	}

	// Register auth endpoints (login, me, logout)
	authCtrl := controllers.NewAuthController(cfg.DB, sessions, loginLimit)
	authCtrl.Logger = logger
	authCtrl.OIDCAvailable = oidcClient != nil
	authCtrl.AuthMode = cfg.Auth.Mode
	authCtrl.RegisterRoutes(engine)

	if oidcClient != nil {
		oidcCtrl := controllers.NewOIDCController(userSvc, oidcClient, sessions)
		oidcCtrl.RegisterRoutes(engine)
	} else if cfg.Auth.Mode == "hybrid" || cfg.Auth.Mode == "zitadel" {
		oidcCtrl := controllers.NewOIDCController(userSvc, nil, sessions)
		oidcCtrl.RegisterRoutes(engine)
	}

	// Seed OAuth2 clients and initial admin
	oauth2model.SeedClients(cfg.DB)
	initPass := os.Getenv("MUTONG_INIT_ADMIN_PASSWORD")
	if initPass == "" {
		logger.Warn("MUTONG_INIT_ADMIN_PASSWORD not set, admin account will NOT be created")
	} else {
		if err := authCtrl.CreateInitialAdmin("admin", initPass); err != nil {
			logger.Error("Failed to create initial admin", zap.Error(err))
		}
	}

	// Initialize Casbin RBAC
	mode := cfg.Auth.RBACMode
	if mode == "" {
		mode = os.Getenv("MUTONG_RBAC_MODE")
	}
	if mode == "" {
		mode = authsvc.RBACEnforce
	}
	authsvc.SetRBACMode(mode)
	if cfg.DB != nil {
		if err := authsvc.InitCasbin(cfg.DB); err != nil {
			logger.Error("Failed to initialize Casbin RBAC; requests will be denied until it is fixed", zap.Error(err))
		}
	}
	logger.Info("RBAC mode configured", zap.String("mode", authsvc.GetRBACMode()))

	ctrls.RegisterRoutes(engine)

	// Executor controller wiring (if enabled and available K8s client)
	if cfg != nil && cfg.GetExecutorConf().Enabled {
		// try to grab first k8s client
		var k8sClient *kubernetes.Clientset
		if cfg.Cluster != nil {
			for _, cluster := range cfg.Cluster.K8sClusterClient {
				k8sClient = cluster.RootKubeClientSet
				break
			}
		}
		if k8sClient != nil {
			k8sExec = execService.NewK8sExecutor(logger, k8sClient, cfg)
			// 注入告警状态读取器：执行后验证回查触发告警是否仍 firing（就绪≠根因消除）
			if alertProcessor != nil {
				k8sExec.SetAlertStatusReader(execService.AlertReaderFunc(func(ctx context.Context, fp string) bool {
					a, err := alertProcessor.GetAlertByFingerprint(ctx, fp)
					return err == nil && a != nil && a.Status == "firing"
				}))
			}
			execCtrl = controllers.NewExecutorController(logger, k8sExec, cfg, nil)
			execCtrl.RegisterRoutes(engine)
		}
	}

	// Initialize Elasticsearch service once — reuse for both log controller and diagnosis engine
	esQuerySvc := initializeElasticsearch(cfg, logger)

	if esQuerySvc != nil {
		logCtrl := controllers.NewLogController(logger, esQuerySvc.AsLogQuerier())
		logCtrl.RegisterRoutes(engine)
	}

	// Prometheus metrics controller
	promSvcGlobal := initializePrometheus(cfg, logger)
	if promSvcGlobal != nil {
		metricsCtrl := controllers.NewMetricsController(logger, promSvcGlobal.AsMetricsQuerier())
		metricsCtrl.RegisterRoutes(engine)
		monitoringCtrl := controllers.NewMonitoringController(logger, promSvcGlobal.AsMetricsQuerier(), cfg.Server.GrafanaURL, cfg.Server.GrafanaUser, cfg.Server.GrafanaPassword)
		monitoringCtrl.RegisterRoutes(engine)
		logger.Info("Prometheus metrics API configured")
	} else {
		metricsCtrl := controllers.NewMetricsController(logger, nil)
		metricsCtrl.RegisterRoutes(engine)
		monitoringCtrl := controllers.NewMonitoringController(logger, nil, cfg.Server.GrafanaURL, cfg.Server.GrafanaUser, cfg.Server.GrafanaPassword)
		monitoringCtrl.RegisterRoutes(engine)
		logger.Info("Prometheus not configured, metrics API returns 503")
	}

	// OpenTelemetry tracing controller
	if cfg.OpenTelemetry.Enabled && cfg.OpenTelemetry.CollectorURL != "" {
		otelSvc := trace.NewOTelQueryService(cfg.OpenTelemetry.CollectorURL)
		traceCtrl := controllers.NewTraceController(otelSvc)
		traceCtrl.RegisterRoutes(engine)
		logger.Info("OpenTelemetry tracing API configured", zap.String("collector_url", cfg.OpenTelemetry.CollectorURL))
	} else {
		logger.Info("OpenTelemetry not configured, tracing API disabled")
	}

	if alertProcessor != nil {
		alertSources := make(map[string]*alert_models.AlertSource)
		for i := range cfg.AlertSources.Sources {
			alertSources[cfg.AlertSources.Sources[i].Name] = &cfg.AlertSources.Sources[i]
		}
		alertCtrl := controllers.NewAlertController(logger, alertProcessor, alertSources)
		alertCtrl.RegisterRoutes(engine)
	}

	if inspectionProcessor != nil {
		inspCtrl := controllers.NewInspectionController(logger, inspectionProcessor)
		inspCtrl.RegisterRoutes(engine)
	}

	statsCtrl := controllers.NewStatsController(logger, db, k8sSvc)
	if aSvc, ok := alertProcessor.(*alert.AlertService); ok {
		statsCtrl.WithAlertStats(aSvc.GetAlertCounts)
	}
	if inspectionProcessor != nil {
		statsCtrl.WithInspectionStats(func() int64 {
			report, err := inspectionProcessor.GetLatestReport()
			if err != nil || report == nil {
				return 0
			}
			return int64(report.Summary.Critical + report.Summary.Warning)
		})
	}
	statsCtrl.RegisterRoutes(engine)

	clusterCtrl := controllers.NewClusterController(logger, cfg.Cluster, db)
	clusterCtrl.RegisterRoutes(engine)

	// Terminal controller (requires K8s client)
	var k8sClientForTerminal *kubernetes.Clientset
	var restConfigForTerminal *rest.Config
	if cfg.Cluster != nil {
		for _, cluster := range cfg.Cluster.K8sClusterClient {
			k8sClientForTerminal = cluster.RootKubeClientSet
			restConfigForTerminal = cluster.RootRestConfig
			break
		}
	}
	terminalCtrl := controllers.NewTerminalController(logger, k8sClientForTerminal, restConfigForTerminal)
	terminalCtrl.SetAllowedNamespaces(cfg.GetTerminalConf().AllowedNamespaces)
	if db := cfg.GetConfigGormDB(); db != nil {
		table := cfg.GetExecutorConf().AuditLog.OperationTable
		if table == "" {
			table = config.DefaultOperationAuditTable
		}
		if opStore, err := audstore.NewPostgresOperationAuditStore(db, table); err == nil {
			terminalCtrl.SetAuditStore(opStore)
		} else {
			logger.Warn("Failed to initialize terminal audit store", zap.Error(err))
		}
	}
	terminalCtrl.RegisterRoutes(engine)
	// Start periodic cleanup of expired terminal sessions (30 minutes max age)
	termMgr := terminalCtrl.Manager
	termMgr.StartCleanup(5*time.Minute, 30*time.Minute)

	if alertProcessor != nil {
		diagEngine = diagnosis_svc.NewEngine(logger, db, alertProcessor)

		llmProvider := cfg.GetLLMProvider()
		if llmProvider != nil {
			if einoP, ok := llmProvider.(*diagnosis_svc.EinoLLMProvider); ok {
				if mgr, err := prompt.NewManager(authsvc.ResolveConfigPath("configs/prompts")); err == nil {
					einoP.SetPromptManager(mgr)
				}
			}
			diagEngine.WithLLMProvider(llmProvider)
			logger.Info("LLM provider configured", zap.String("provider", cfg.Diagnosis.LLM.Provider), zap.String("model", cfg.Diagnosis.LLM.Model))
		} else {
			logger.Info("LLM provider not configured, diagnosis will use rule-based path only")
		}

		// 检索精排（可选）：配置启用且 key 可解析时注入，失败自动退化融合排序
		if rc := cfg.Diagnosis.LLM.Rerank; rc.Enabled && rc.Model != "" {
			rerankKey := rc.APIKey
			if rerankKey == "" {
				rerankKey = os.Getenv("MUTONG_EMBEDDING_API_KEY")
			}
			if rerankKey == "" {
				rerankKey = os.Getenv("MUTONG_LLM_API_KEY")
			}
			rerankBase := rc.BaseURL
			if rerankBase == "" {
				// DashScope 原生端点根（非 compatible-mode）；embedding 的兼容模式
				// baseURL 不适用于原生 rerank 路径，不做回退以免拼出错误 URL
				rerankBase = "https://dashscope.aliyuncs.com"
			}
			if rerankKey != "" && rerankBase != "" {
				diagEngine.WithReranker(diagnosis_svc.NewRerankClient(rc.Model, rerankKey, rerankBase, 15*time.Second), rc.TopN)
				logger.Info("Retrieval rerank enabled", zap.String("model", rc.Model))
			} else {
				logger.Warn("Rerank enabled but API key/baseURL missing, keeping fused ranking")
			}
		}

		// 存量复盘向量回填：历史上 embedding 断链导致 82 条记录无向量，
		// 启动后异步补齐（不影响启动速度，单条失败跳过）
		if llmProvider != nil && cfg.DB != nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
				defer cancel()
				diagEngine.GetVectorRetriever().BackfillEmbeddings(ctx, llmProvider, logger)
			}()
		}

		if promSvcGlobal != nil {
			diagEngine.WithMetricsQuerier(promSvcGlobal.AsMetricsQuerier())
		}

		if esQuerySvc != nil {
			diagEngine.WithLogQuerier(esQuerySvc.AsLogQuerier())
		}

		if cfg.DB != nil {
			diagEngine.WithDB(cfg.DB)
		}

		diagEngine.WithMetrics(&diagnosis_svc.DiagnosisMetrics{})

		diagStatsInterval := 5 * time.Minute
		if cfg.Diagnosis.StatsSyncInterval > 0 {
			diagStatsInterval = time.Duration(cfg.Diagnosis.StatsSyncInterval) * time.Second
		}
		diagEngine.StartStatsSync(diagStatsInterval)
		logger.Info("Diagnosis stats persistence enabled", zap.Duration("sync_interval", diagStatsInterval))

		var redisStorage *diagnosis_svc.RedisStorage
		var pgStorage *diagnosis_svc.PostgresStorage

		if cfg.DB != nil {
			pgStorage = diagnosis_svc.NewPostgresStorage(cfg.DB, logger)
		}

		sessionConf := cfg.Diagnosis.Session
		if sessionConf.Enabled && sessionConf.Redis != "" {
			redisTTL := 30 * time.Minute
			if sessionConf.TTL > 0 {
				redisTTL = time.Duration(sessionConf.TTL) * time.Second
			}
			redisStorage = diagnosis_svc.NewRedisStorage(sessionConf.Redis, sessionConf.Password, sessionConf.DB, redisTTL, logger)
			logger.Info("Diagnosis session Redis enabled", zap.String("addr", sessionConf.Redis), zap.Int("db", sessionConf.DB))
		} else {
			logger.Info("Diagnosis session Redis not configured, using memory-only mode")
		}

		chatManager = diagnosis_svc.NewChatSessionManager(logger, llmProvider, diagEngine, redisStorage, pgStorage)

		cacheTTL := 15 * time.Minute
		if cfg.Diagnosis.CacheTTL > 0 {
			cacheTTL = time.Duration(cfg.Diagnosis.CacheTTL) * time.Second
		}

		var logQ interfaces.LogQuerier
		if esQuerySvc != nil {
			logQ = esQuerySvc.AsLogQuerier()
		}
		var k8sC *kubernetes.Clientset
		if cfg.Cluster != nil {
			for _, cluster := range cfg.Cluster.K8sClusterClient {
				k8sC = cluster.RootKubeClientSet
				break
			}
		}

		// 创建 ContextCollector（诊断数据预收集并行管道）
		diagCollector := diagnosis_svc.NewContextCollector(
			logger,
			alertProcessor,
			promSvcGlobal.AsMetricsQuerier(),
			logQ,
			k8sC,
			diagEngine.GetTopologyQuerier(),
			diagEngine.GetImpactAssessor(),
			diagEngine.GetKnowledgeBase(),
			diagEngine.GetHybridRetriever(),
			4,
		)
		diagEngine.WithCollector(diagCollector)
		logger.Info(
			"ContextCollector configured for diagnosis pipeline",
			zap.Int("max_concurrent", 4),
		)

		diagCtrl := controllers.NewDiagnosisController(logger, diagEngine, promSvcGlobal.AsMetricsQuerier(), chatManager, cacheTTL, k8sC, logQ, cfg.GetCache(), inspectionProcessor, k8sSvc.GetInformerFactory, time.Duration(cfg.Server.SSEWriteTimeoutSec)*time.Second)
		diagCtrl.SetDynamicClient(restConfigForTerminal)

		if cfg.ExternalSearch.Enabled {
			cfg.Sanitizer.ApplyDefaults()
			sanitCfg := diagnosis_svc.SanitizerConfig{
				Enabled:                 cfg.Sanitizer.Enabled,
				HighPIIBlockThreshold:   cfg.Sanitizer.HighPIIBlockThreshold,
				BannedTerms:             cfg.Sanitizer.BannedTerms,
				MaxQueryLength:          cfg.Sanitizer.MaxQueryLength,
				PromptInjectionPatterns: cfg.Sanitizer.PromptInjectionPatterns,
			}
			for _, r := range cfg.Sanitizer.Rules {
				sanitCfg.Rules = append(sanitCfg.Rules, diagnosis_svc.SanitizerRule{
					Name:    r.Name,
					Pattern: r.Pattern,
					Enabled: r.Enabled,
				})
			}

			sanitizer, serr := diagnosis_svc.NewSanitizer("main-app", sanitCfg)
			if serr != nil {
				logger.Warn("Failed to create sanitizer", zap.Error(serr))
			} else {
				var tavilyClient *search.TavilyClient
				if cfg.ExternalSearch.Tavily.APIKey != "" {
					tavilyClient = search.NewTavilyClient(logger, cfg.ExternalSearch.Tavily)
					logger.Info("External knowledge base search enabled", zap.String("engine", "tavily"))
				}
				githubClient := search.NewGitHubClient(logger, cfg.ExternalSearch.GitHub)
				if cfg.ExternalSearch.GitHub.Token == "" {
					logger.Warn("GitHub search enabled without token (rate limit 60 req/hr applies)")
				} else {
					logger.Info("GitHub Issues search enabled (authenticated)")
				}
				if tavilyClient != nil || githubClient != nil {
					diagCtrl.SetExternalSearch(tavilyClient, githubClient, sanitizer, func(ctx context.Context, toolName, engine string, query string, redactions, returned int, blocked bool, reason string) {
						logger.Info("external search audit",
							zap.String("tool", toolName),
							zap.String("engine", engine),
							zap.String("query", query),
							zap.Int("redactions", redactions),
							zap.Int("returned", returned),
							zap.Bool("blocked", blocked),
							zap.String("reason", reason),
						)
					})
				}
			}
		}

		diagCtrl.RegisterRoutes(engine)
		// Attach diagnosis engine to executor controller if available
		if execCtrl != nil {
			execCtrl.SetDiagnosisEngine(diagEngine)
		}

		// Wire self-healing execution tools (safe group) into the MCP server
		if k8sExec != nil && redisStorage != nil {
			diagCtrl.SetSelfHealing(k8sExec, redisStorage)
			logger.Info("Self-healing execution tools enabled",
				zap.Bool("autoMode", k8sExec.IsAutoMode()))
		}

		// Wire auto-diagnosis pipeline if executor is enabled and we have an AlertService
		deepDiagAvailable := false
		if aSvc, ok := alertProcessor.(*alert.AlertService); ok {
			if redisStorage != nil {
				aSvc.WithDiagnosisCacheInvalidator(redisStorage)
			}
			if cfg.DB != nil {
				aSvc.WithDB(cfg.DB)
			}

			alertStatsInterval := 5 * time.Minute
			if cfg.Alert.StatsSyncInterval > 0 {
				alertStatsInterval = time.Duration(cfg.Alert.StatsSyncInterval) * time.Second
			}
			aSvc.StartStatsSync(alertStatsInterval)
			logger.Info("Alert stats persistence enabled", zap.Duration("sync_interval", alertStatsInterval))

			if k8sExec != nil {
				br := execService.NewRemediationBridge()
				autoDiag = execService.NewAutoDiagnosisPipeline(logger, diagEngine, br, k8sExec, cfg.GetExecutorConf().Enabled)
				logger.Info("Auto-diagnosis pipeline configured", zap.Bool("enabled", cfg.GetExecutorConf().Enabled))
			}
			if autoDiag != nil {
				aSvc.SetAutoDiagnosisPipeline(autoDiag)
				autoDiag.SetDiagnosisResultStore(chatManager.GetRedisStorage(), chatManager.GetPostgresStorage(), cacheTTL)
				if deepFn := diagCtrl.NewDeepDiagnoseFunc(); deepFn != nil {
					autoDiag.SetDeepDiagnoser(deepFn)
					deepDiagAvailable = true
					logger.Info("Deep tool-based diagnosis enabled for auto-diagnosis pipeline")
				}
				go autoDiag.Start(ctx)
			}
		}

		// Register status endpoint if we have a concrete AlertService
		if aSvc, ok := alertProcessor.(*alert.AlertService); ok && diagEngine != nil {
			statusCtrl := controllers.NewStatusController(logger, diagEngine, aSvc, db)
			statusCtrl.SetDeepDiagnosisStatus(deepDiagAvailable)
			statusCtrl.RegisterRoutes(engine)
		}

		retroSvc := retrospective_svc.NewService(logger, db, alertProcessor, cfg.DB, llmProvider, redisStorage)
		if diagEngine != nil {
			retroSvc.WithHybridRetriever(diagEngine.GetHybridRetriever())
		}
		if k8sExec != nil {
			retroSvc.WithExecutor(k8sExec)
		}
		// N8：resolved 收尾——周期内有诊断/处置记录且尚无报告时生成复盘草稿（不发布通知）。
		if autoDiag != nil && retroSvc != nil {
			autoDiag.SetResolvedRetroHook(func(fingerprint string) {
				rctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
				defer cancel()
				if existing, err := retroSvc.GetPostmortemByFingerprint(rctx, fingerprint); err == nil && existing != nil {
					return
				}
				hasRecords := false
				if k8sExec != nil {
					if logs, err := k8sExec.GetAuditLogs(rctx, map[string]string{"fingerprint": fingerprint}); err == nil && len(logs) > 0 {
						hasRecords = true
					}
				}
				if !hasRecords && redisStorage != nil {
					if res, err := redisStorage.GetCachedDiagnosisResult(rctx, fingerprint); err == nil && res != nil {
						hasRecords = true
					}
				}
				if !hasRecords {
					return
				}
				if _, err := retroSvc.GeneratePostmortem(rctx, fingerprint); err != nil {
					logger.Warn("Resolved retro draft generation failed", zap.String("fingerprint", fingerprint), zap.Error(err))
					return
				}
				logger.Info("Resolved retro draft generated", zap.String("fingerprint", fingerprint))
			})
		}
		// Wire retrospective generator to MCP server
		if diagCtrl != nil && retroSvc != nil {
			diagCtrl.SetRetrospectiveGenerator(func(ctx context.Context, fingerprint string) (string, error) {
				report, err := retroSvc.GeneratePostmortem(ctx, fingerprint)
				if err != nil {
					return "", err
				}
				summary := map[string]interface{}{
					"report_id":             report.ID,
					"incident_title":        report.IncidentTitle,
					"severity":              report.Severity,
					"duration":              report.Duration,
					"root_cause":            report.RootCause.Final,
					"resolution":            report.Resolution.Final,
					"lessons_learned_count": len(report.LessonsLearned),
					"action_items_count":    len(report.ActionItems),
					"generated_at":          report.GeneratedAt.Format(time.RFC3339),
				}
				b, _ := json.Marshal(summary)
				return string(b), nil
			})
			diagCtrl.SetRetrospectiveUpdater(
				func(ctx context.Context, fingerprint string, req retrospective_svc.UpdatePostmortemRequest) (string, error) {
					report, err := retroSvc.UpdatePostmortem(ctx, fingerprint, req)
					if err != nil {
						return "", err
					}
					summary := map[string]interface{}{
						"report_id":  report.ID,
						"root_cause": report.RootCause.Final,
						"resolution": report.Resolution.Final,
						"updated_by": req.UpdatedBy,
						"reason":     req.Reason,
						"message":    "复盘报告已修正（AI 原始输出保留，修正已留痕）",
					}
					b, _ := json.Marshal(summary)
					return string(b), nil
				},
				func(ctx context.Context, fingerprint string) (*retro_model.PostmortemModel, error) {
					model, err := retroSvc.GetPostmortemByFingerprint(ctx, fingerprint)
					if err != nil {
						return nil, nil
					}
					return model, nil
				},
			)
		}
		retroCtrl := controllers.NewRetrospectiveController(logger, retroSvc)
		retroCtrl.RegisterRoutes(engine)
	}

	bizTopoSvc := services.NewBusinessTopologyService(logger, db)
	bizTopoCtrl := controllers.NewBusinessTopologyController(bizTopoSvc)
	bizTopoCtrl.RegisterRoutes(engine)

	return engine, k8sExec, diagEngine, chatManager, autoDiag, termMgr
}

func initializePrometheus(cfg *config.Config, logger *zap.Logger) *prometheus_svc.QueryService {
	promCfg := prometheus_svc.PrometheusConfig{
		Enabled:       cfg.Prometheus.Enabled,
		URL:           cfg.Prometheus.URL,
		Timeout:       cfg.Prometheus.Timeout,
		MetricMapping: convertMetricMapping(cfg.ResourceProfiles),
		// Cache configuration is optional and loaded from config file
		CacheEnabled: cfg.Prometheus.Cache.Enabled,
		CacheTTL:     cfg.Prometheus.Cache.TTL,
		CacheMaxSize: cfg.Prometheus.Cache.MaxSize,
	}
	if !promCfg.Enabled || promCfg.URL == "" {
		logger.Info("Prometheus not configured, metrics queries disabled")
		return nil
	}
	return prometheus_svc.NewQueryService(logger, promCfg)
}

func initializeElasticsearch(cfg *config.Config, logger *zap.Logger) *logsearch.ESQueryService {
	esCfg := cfg.Elasticsearch
	if len(esCfg.Addresses) == 0 {
		logger.Info("Elasticsearch not configured, log queries disabled")
		return nil
	}
	svc, err := logsearch.NewESQueryService(logger, esCfg.Addresses, esCfg.IndexPattern, esCfg.ServiceToIndex, esCfg.Username, esCfg.Password, esCfg.Timeout)
	if err != nil {
		logger.Warn("Failed to initialize Elasticsearch client", zap.Error(err))
		return nil
	}
	return svc
}

func main() {
	_ = rootCmd.Execute()
}

func convertMetricMapping(resourceProfiles map[string]config.ResourceProfile) map[string][]prometheus_svc.MetricQueryConfig {
	mapping := make(map[string][]prometheus_svc.MetricQueryConfig)
	labelKeys := map[string]string{"Pod": "pod", "Node": "instance", "Deployment": "deployment", "Service": "service", "StatefulSet": "statefulset", "DaemonSet": "daemonset", "PVC": "persistentvolumeclaim", "Ingress": "ingress"}

	for kind, profile := range resourceProfiles {
		if len(profile.Metrics) == 0 {
			continue
		}
		lk := labelKeys[kind]
		if lk == "" {
			lk = "name"
		}
		var configs []prometheus_svc.MetricQueryConfig
		for _, m := range profile.Metrics {
			tmpl := strings.NewReplacer("{{namespace}}", "%[1]s", "{{name}}", "%[2]s").Replace(m.PromQL)
			configs = append(configs, prometheus_svc.MetricQueryConfig{
				ResourceKind:  kind,
				MetricName:    m.Name,
				QueryTemplate: tmpl,
				LabelKey:      lk,
				Unit:          m.Unit,
				Description:   m.Name,
				Category:      "custom",
				ForUI:         true,
				ForLLM:        true,
			})
		}
		mapping[kind] = configs
	}
	return mapping
}
