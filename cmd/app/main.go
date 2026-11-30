package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"qlikrasen/internal/database"
	"qlikrasen/internal/db"
	"qlikrasen/internal/pkg/envutil"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"
	"qlikrasen/internal/pkg/vcs"

	"github.com/alexedwards/scs/v2"
	_ "github.com/joho/godotenv/autoload"
	"golang.org/x/oauth2"
)

// appConfig holds all configuration for the application
type appConfig struct {
	port        int
	env         string
	version     string
	domain      string
	maxFileSize int64
	limiter     struct {
		rps     float64
		burst   int
		enabled bool
	}
	mail struct {
		senderName  string
		senderEmail string
		token       string
		isSandbox   bool
		sandBoxID   int64
	}
	meet struct {
		apiKey     string
		apiSecret  string
		livekitURL string
	}
}

// application holds the dependencies for the HTTP handlers, helpers, and middleware.
type application struct {
	config         appConfig
	queries        *database.Queries
	logger         *slog.Logger
	sessionManager *scs.SessionManager
	googleOauth    *oauth2.Config
}

func main() {
	var logger *slog.Logger
	if envutil.GetEnvOrFile("ENV") == "testing" {
		logger = slog.New(slog.DiscardHandler)
	} else {
		logger = slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{AddSource: true}))
	}

	cfg, err := parseConfig()
	if err != nil {
		errutil.LogError(logger, errutil.LogDetails{
			Message: "failed to parse config",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		os.Exit(1)
	}

	envutil.ValidateEnvVars(logger)

	db, connStr, err := db.InitialiseDB(envutil.GetEnvOrFile("GOOSE_DRIVER"))
	if err != nil {
		logger.Error("failed to initialise database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	if err := runMigrations(db, logger); err != nil {
		logger.Error("failed to run migrations", "error", err)
		os.Exit(1)
	}

	scsManager := securityutils.ConfigureSessionManager(db, cfg.domain)
	googleAuth := securityutils.ConfigureGoogleOauth()
	queries := database.New(db)

	app := &application{
		queries:        queries,
		config:         cfg,
		logger:         logger,
		sessionManager: scsManager,
		googleOauth:    googleAuth,
	}

	if err := initCurrentPartitions(app.queries); err != nil {
		errutil.LogError(logger, errutil.LogDetails{
			Message: "failed to initialize current month partitions",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		os.Exit(1)
	}

	if err := app.serve(db, connStr); err != nil {
		errutil.LogError(app.logger, errutil.LogDetails{
			Message: "server terminated",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		os.Exit(1)
	}
}

func parseConfig() (appConfig, error) {
	var cfg appConfig

	flag.Float64Var(&cfg.limiter.rps, "limiter-rps", 10, "Rate limiter maximum requests per second")
	flag.IntVar(&cfg.limiter.burst, "limiter-burst", 15, "Rate limiter maximum burst")
	flag.BoolVar(&cfg.limiter.enabled, "limiter-enabled", true, "Enable rate limiter")

	appPort, err := stringutil.ConvertStringToInt(envutil.GetEnvOrFile("PORT"))
	if err != nil {
		return appConfig{}, err
	}

	sandBoxID, err := stringutil.ConvertStringToInt64(envutil.GetEnvOrFile("MAILTRAP_SANDBOXID"))
	if err != nil {
		return appConfig{}, err
	}

	maxSize, err := stringutil.ConvertStringToInt64(envutil.GetEnvOrFile("MAX_UPLOAD_SIZE"))
	if err != nil {
		// Set maximum default size to 100MB
		maxSize = 100 << 20
	}

	cfg.maxFileSize = maxSize
	cfg.env = envutil.GetEnvOrFile("ENV")
	cfg.domain = envutil.GetEnvOrFile("DOMAIN")
	cfg.version = vcs.Version()
	cfg.port = appPort
	cfg.mail.token = envutil.GetEnvOrFile("MAILTRAP_TOKEN")
	cfg.mail.isSandbox = envutil.GetEnvOrFile("MAILTRAP_USE_SANDBOX") == "true"
	cfg.mail.sandBoxID = sandBoxID
	cfg.mail.senderName = envutil.GetEnvOrFile("MAILTRAP_SENDER_NAME")
	cfg.mail.senderEmail = envutil.GetEnvOrFile("MAILTRAP_SENDER_EMAIL")

	cfg.meet.apiKey = envutil.GetEnvOrFile("LIVEKIT_API_KEY")
	cfg.meet.apiSecret = envutil.GetEnvOrFile("LIVEKIT_API_SECRET")
	cfg.meet.livekitURL = envutil.GetEnvOrFile("LIVEKIT_URL")

	if cfg.meet.apiKey == "" || strings.ToLower(cfg.meet.apiKey) == "changethis" {
		cfg.meet.apiKey = "devkey"
		cfg.meet.apiSecret = "secret"
		cfg.meet.livekitURL = "ws://localhost:7880"
	}

	flag.Parse()

	return cfg, nil
}

func runMigrations(conn *sql.DB, logger *slog.Logger) error {
	var err error
	for i := range 10 {
		errutil.LogInfo(logger, errutil.LogDetails{
			Message: "running database migration",
			Details: map[string]string{
				"attempt": fmt.Sprintf("%d", i+1),
			},
		})
		err = db.SetUpMigration(conn)
		if err == nil {
			return nil
		}
		time.Sleep(2 * time.Second)
	}
	return fmt.Errorf("migration failed after retries: %w", err)
}

func initCurrentPartitions(queries *database.Queries) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	tables := db.PartionedTables()

	for _, table := range tables {
		if err := queries.InitCurrentPartition(ctx, table); err != nil {
			return fmt.Errorf("failed to init partition for %s: %w", table, err)
		}
	}

	return nil
}
