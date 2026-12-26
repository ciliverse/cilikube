package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/casbin/casbin/v2"
	"github.com/gin-gonic/gin"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/internal/handlers"
	"github.com/ciliverse/cilikube/internal/initialization"
	"github.com/ciliverse/cilikube/internal/logger"
	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/database"
	"github.com/ciliverse/cilikube/pkg/k8s"
)

type Application struct {
	availability *service.AvailabilityService
	timeline     *service.TimelineService
	audit        *service.AuditMaintenance
	provision    *service.ProvisionService
	monitoring   *service.MonitoringService
	Config       *configs.Config
	Logger       *slog.Logger
	Router       *gin.Engine
	Server       *http.Server
}

func New(configPath string) (*Application, error) {
	// --- 1. Load configuration ---
	cfg, err := configs.Load(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load configuration: %w", err)
	}

	// --- 2. Initialize logger ---
	var logLevel slog.Level
	if cfg.Server.Mode == "debug" {
		logLevel = slog.LevelDebug
	} else {
		logLevel = slog.LevelInfo
	}

	appLogger := logger.New(logLevel)
	slog.SetDefault(appLogger)

	// --- 3. Configuration loaded ---
	slog.Info("configuration loaded successfully", "path", configPath)

	// --- 4. Database and Store initialization ---
	slog.Info("initializing storage system...")

	// Initialize database if enabled
	if cfg.Database.Enabled {
		slog.Info("database enabled, initializing...")
		if err := database.InitDatabase(); err != nil {
			return nil, fmt.Errorf("failed to connect to database: %w", err)
		}
		release, err := database.StartupLock(database.DB)
		if err != nil {
			return nil, fmt.Errorf("lock migrations: %w", err)
		}
		defer release()
		if err := database.AutoMigrate(); err != nil {
			return nil, fmt.Errorf("failed to auto-migrate database: %w", err)
		}
		// Default admin user will be created by store.Initialize() using RBAC system
		slog.Info("database initialized successfully")
	}

	// Create unified store
	mainStore, err := store.NewStore(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize store: %w", err)
	}

	audit, err := service.NewAuditMaintenance(mainStore, cfg, os.Getenv("CILIKUBE_AUDIT_WEBHOOK_URL"), os.Getenv("CILIKUBE_AUDIT_WEBHOOK_TOKEN"))
	if err != nil {
		return nil, err
	}
	// Initialize store (create default data)
	if err := mainStore.Initialize(); err != nil {
		return nil, fmt.Errorf("failed to initialize store data: %w", err)
	}

	slog.Info("storage system initialized successfully", "type", cfg.GetStorageType())

	// Showcase: pin public demo usernames/passwords (no-op unless CILIKUBE_SHOWCASE=1)
	if err := service.EnsureShowcaseAccounts(mainStore); err != nil {
		return nil, fmt.Errorf("failed to ensure showcase accounts: %w", err)
	}

	// Redact CILIKUBE_PRIVACY_IPS from historical audit/session rows (env-only; no IPs in source)
	if cfg.Database.Enabled && database.DB != nil {
		if err := auth.ScrubPrivacyIPs(database.DB); err != nil {
			slog.Warn("failed to scrub privacy IPs from audit history", "error", err)
		}
	}

	// --- 5. Initialize ClusterManager ---
	k8sManager, err := k8s.NewClusterManager(mainStore, cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize Kubernetes cluster manager: %w", err)
	}
	slog.Info("Kubernetes cluster manager initialized successfully")

	// --- 6. Initialize application services ---
	services := initialization.InitializeServices(k8sManager, mainStore, cfg)
	services.AuditService.Maintenance = audit

	// Initialize default roles
	if err := services.RoleService.InitializeDefaultRoles(); err != nil {
		return nil, fmt.Errorf("failed to initialize default roles: %w", err)
	}
	slog.Info("default roles initialized successfully")

	// --- 7. Casbin initialization ---
	var e casbin.IEnforcer
	if cfg.Database.Enabled {
		var casbinErr error
		e, casbinErr = auth.InitCasbin(database.DB)
		if casbinErr != nil {
			return nil, fmt.Errorf("failed to initialize Casbin: %w", casbinErr)
		}
		slog.Info("Casbin initialized successfully")
	}

	// Initialize permission service
	services.PermissionService = service.NewPermissionService(mainStore, e)
	if services.AuthService != nil {
		services.AuthService.SetRoleSync(services.PermissionService.SyncUserRoles)
	}

	// Set permission service reference in role service for synchronization
	services.RoleService.SetPermissionService(services.PermissionService)

	if err := services.Availability.Configure(services); err != nil {
		return nil, fmt.Errorf("configure replicas: %w", err)
	}
	initialized := false
	defer func() {
		if !initialized {
			services.Availability.Close()
		}
	}()
	if services.OIDC != nil {
		if err := services.OIDC.Bootstrap(); err != nil {
			return nil, fmt.Errorf("initialize OIDC bindings: %w", err)
		}
	}
	// Initialize default policies
	if err := services.PermissionService.InitializeDefaultPolicies(); err != nil {
		return nil, fmt.Errorf("failed to initialize default policies: %w", err)
	}
	slog.Info("default policies initialized successfully")

	// Showcase: sync Casbin groupings so admin/guest match DB roles (JWT primary ≠ Casbin)
	if err := service.SyncShowcaseAccountPermissions(mainStore, services.PermissionService); err != nil {
		return nil, fmt.Errorf("failed to sync showcase casbin roles: %w", err)
	}

	// --- 8. Gin router setup ---
	webhook := os.Getenv("CILIKUBE_ALERT_WEBHOOK_URL")
	if cfg.GetStorageType() == "database" {
		if err := services.MonitoringService.ConfigureAlerts(database.DB, webhook); err != nil {
			return nil, fmt.Errorf("initialize alerts: %w", err)
		}
	} else if webhook != "" {
		return nil, service.ErrAlertDisabled
	}
	receiver, err := handlers.NewAlertReceiver(os.Getenv("CILIKUBE_ALERTMANAGER_TOKENS"), services.MonitoringService, func(id string) bool {
		_, ok := k8sManager.GetStatusFromCache(id)
		return ok
	})
	if err != nil {
		return nil, err
	}
	router := initialization.SetupRouter(cfg, services, k8sManager, e)
	if receiver != nil {
		router.POST("/api/v1/integrations/alertmanager/:clusterId", receiver)
	}
	slog.Info("Gin router setup completed")

	initialized = true
	return &Application{
		availability: services.Availability, timeline: services.TimelineService,
		audit:      audit,
		provision:  services.ProvisionService,
		monitoring: services.MonitoringService,
		Config:     cfg,
		Logger:     appLogger,
		Router:     router,
	}, nil
}

func (app *Application) Run() {
	app.timeline.Start()
	serverAddr := ":" + app.Config.Server.Port
	if host := strings.TrimSpace(app.Config.Server.Host); host != "" {
		serverAddr = net.JoinHostPort(host, app.Config.Server.Port)
	}
	initialization.DisplayServerInfo(serverAddr, app.Config.Server.Mode)
	app.Server = &http.Server{
		Addr:         serverAddr,
		Handler:      app.Router,
		ReadTimeout:  time.Duration(app.Config.Server.ReadTimeout) * time.Second,
		WriteTimeout: time.Duration(app.Config.Server.WriteTimeout) * time.Second,
	}
	go func() {
		app.Logger.Info("server is listening...", "address", app.Server.Addr)
		if err := app.Server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			app.Logger.Error("server closed unexpectedly", "error", err)
			os.Exit(1)
		}
	}()
	if err := app.monitoring.Start(); err != nil {
		app.Logger.Error("monitoring failed to start", "error", err)
	}
	scheduleCtx, stopSchedules := context.WithCancel(context.Background())
	replicaDone := make(chan struct{})
	go func() { defer close(replicaDone); app.availability.Run(scheduleCtx) }()
	auditDone := make(chan struct{})
	go func() { defer close(auditDone); app.audit.Run(scheduleCtx) }()
	schedulesDone := make(chan struct{})
	go func() {
		defer close(schedulesDone)
		app.provision.RunSchedules(scheduleCtx)
	}()
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	stopSchedules()
	drain, endDrain := context.WithTimeout(context.Background(), 20*time.Second)
	if err := app.provision.Drain(drain); err != nil {
		app.Logger.Warn("provision shutdown timed out; interrupted work will need inspection")
	}
	endDrain()
	<-schedulesDone
	<-auditDone
	<-replicaDone
	app.timeline.Stop()
	app.Logger.Info("received shutdown signal, shutting down server...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := app.Server.Shutdown(ctx); err != nil {
		app.Logger.Error("failed to shutdown server", "error", err)
		os.Exit(1)
	}
	_ = app.monitoring.Stop()
	app.availability.Close()
	if app.Config.Database.Enabled {
		database.CloseDatabase()
		app.Logger.Info("database connection closed")
	}
	app.Logger.Info("server shutdown gracefully")
}

// GetConfigPath returns the configuration file path based on command line flags,
// environment variables, or default value
func GetConfigPath() string {
	config := flag.String("config", "", "config file path")
	flag.Parse()

	if *config != "" {
		return *config
	}

	if env := os.Getenv("CILIKUBE_CONFIG"); env != "" {
		return env
	}
	if env := os.Getenv("CILIKUBE_CONFIG_PATH"); env != "" {
		return env
	}

	return "configs/config.yaml"
}
