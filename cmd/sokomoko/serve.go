package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/kyambuthia/sokomoko/internal/api"
	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/blob"
	"github.com/kyambuthia/sokomoko/internal/bootstrap"
	"github.com/kyambuthia/sokomoko/internal/config"
	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/lifecycle"
	"github.com/kyambuthia/sokomoko/internal/notify"
	"github.com/kyambuthia/sokomoko/internal/payments"
	"github.com/kyambuthia/sokomoko/internal/routes"
	"github.com/kyambuthia/sokomoko/internal/secret"
	paymentsvc "github.com/kyambuthia/sokomoko/internal/service/payment"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

var runHTTPServerFunc = runHTTPServer

// openStore connects to PostgreSQL with the configured pool settings.
func openStore(cfg config.Config) (*db.Store, error) {
	return db.Open(context.Background(), cfg.DatabaseURL, db.PoolOptions{
		MaxOpenConns:    cfg.DBMaxOpenConns,
		MaxIdleConns:    cfg.DBMaxIdleConns,
		ConnMaxLifetime: time.Duration(cfg.DBConnMaxLifetime) * time.Second,
		QueryTimeout:    time.Duration(cfg.DBQueryTimeout) * time.Second,
	})
}

func runServe(cfg config.Config, seedOnServe bool) error {
	if err := cfg.Validate(); err != nil {
		return wrapCommandError(commandServe, "validate config", err)
	}
	if cfg.IsProduction() && seedOnServe {
		return wrapCommandError(commandServe, "prepare store", fmt.Errorf("demo seeding is disabled in production"))
	}
	smtpSender, err := buildSMTPSender(cfg)
	if err != nil {
		return wrapCommandError(commandServe, "configure SMTP email", err)
	}
	var resetEmailSender auth.PasswordResetEmailSender
	var emailVerificationSender app.EmailVerificationSender
	if smtpSender != nil {
		resetEmailSender = smtpSender.SendPasswordResetEmail
		emailVerificationSender = smtpSender
	}

	templates, err := ui.ParseTemplatesWithDemo(cfg.DemoMode)
	if err != nil {
		return wrapCommandError(commandServe, "parse templates", fmt.Errorf("parse templates: %w", err))
	}

	blobStore, err := buildBlobStore(cfg)
	if err != nil {
		return wrapCommandError(commandServe, "configure media storage", err)
	}

	store, err := openStore(cfg)
	if err != nil {
		return wrapCommandError(commandServe, "open store", err)
	}
	defer store.Close()
	store.SetBlobStore(blobStore)

	if err := prepareStore(cfg, store, seedOnServe); err != nil {
		return wrapCommandError(commandServe, "prepare store", err)
	}

	secrets, err := secretsBox(cfg)
	if err != nil {
		return wrapCommandError(commandServe, "configure secrets", err)
	}
	if cfg.IsProduction() {
		paymentService := paymentsvc.New(store, payments.NewRegistry(payments.Options{}), secrets)
		if err := paymentService.ValidateProduction(context.Background(), cfg.PublicBaseURL); err != nil {
			return wrapCommandError(commandServe, "validate payment providers", err)
		}
	}
	if commerce, err := store.GetCommerceSettings(context.Background()); err == nil {
		ui.SetCurrency(commerce.Currency)
	} else {
		return wrapCommandError(commandServe, "load commerce settings", err)
	}

	application := app.Compose(app.ComposeOptions{
		Store:                   store,
		Templates:               templates,
		StaticFS:                ui.StaticFS,
		Secrets:                 secrets,
		PublicBaseURL:           cfg.PublicBaseURL,
		Production:              cfg.IsProduction(),
		PasswordResetDisabled:   cfg.PasswordResetDisabled,
		DemoMode:                cfg.DemoMode,
		EmailVerificationSender: emailVerificationSender,
		Auth: auth.Config{
			Environment:              cfg.Environment,
			AdminSetupToken:          cfg.AdminSetupToken,
			SessionCookieDomain:      cfg.SessionCookieDomain,
			AuthAbuseMaxFailures:     cfg.AuthAbuseMaxFailures,
			AuthAbuseBackoffBase:     time.Duration(cfg.AuthAbuseBackoffBase) * time.Second,
			AuthAbuseBackoffMax:      time.Duration(cfg.AuthAbuseBackoffMax) * time.Second,
			AuthAbuseStore:           store,
			AuthAbuseKey:             cfg.RateLimitHMACKeyMaterial(),
			PasswordResetBaseURL:     cfg.PasswordResetBaseURL,
			PasswordResetDisabled:    cfg.PasswordResetDisabled,
			PasswordResetEmailSender: resetEmailSender,
			PasswordResetOutboxBox:   secrets,
			TrustProxyHeaders:        cfg.TrustProxyHeaders,
		},
	})
	application.Version = version
	traffic := app.NewTrafficCollector(store)
	server, allowedHosts := buildServer(cfg, application, traffic)
	server.Background = append(server.Background, traffic.Run)
	if resetEmailSender != nil && !cfg.PasswordResetDisabled {
		if worker, ok := application.Auth.(interface {
			MaintainPasswordResetEmailOutbox(context.Context)
		}); ok {
			server.Background = append(server.Background, worker.MaintainPasswordResetEmailOutbox)
		}
	}
	printStartupSummary(cfg, server, allowedHosts, seedOnServe)

	return wrapCommandError(commandServe, "serve http", runHTTPServerFunc(server, store))
}

// secretsBox seals provider credentials and password-reset email payloads.
// Outside production a fixed development key is used when SECRETS_KEY is unset.
func secretsBox(cfg config.Config) (*secret.Box, error) {
	box, err := secret.NewWithPrevious(cfg.SecretsKey, cfg.SecretsKeyPrevious)
	if err != nil || box != nil {
		return box, err
	}
	if cfg.IsProduction() {
		slog.Warn("[startup] SECRETS_KEY unset: payment provider credentials cannot be saved")
		return nil, nil
	}
	slog.Info("[startup] SECRETS_KEY unset: using the development secrets key")
	return secret.Development(), nil
}

func prepareStore(cfg config.Config, store *db.Store, seed bool) error {
	if cfg.IsProduction() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return store.CheckSchema(ctx)
	}
	return bootstrap.New(store).Prepare(seed)
}

func runMigrate(cfg config.Config) error {
	if err := cfg.ValidateDatabase(); err != nil {
		return wrapCommandError(commandMigrate, "validate database config", err)
	}
	store, err := openStore(cfg)
	if err != nil {
		return wrapCommandError(commandMigrate, "open store", err)
	}
	defer store.Close()

	if err := bootstrap.New(store).Migrate(); err != nil {
		return wrapCommandError(commandMigrate, "apply schema", err)
	}

	slog.Info("[startup] schema applied", "version", db.LatestSchemaVersion())
	return nil
}

func runSeed(cfg config.Config) error {
	if cfg.IsProduction() {
		return wrapCommandError(commandSeed, "prepare store", fmt.Errorf("demo seeding is disabled in production; provision the administrator through /setup"))
	}
	if err := cfg.ValidateDatabase(); err != nil {
		return wrapCommandError(commandSeed, "validate database config", err)
	}
	store, err := openStore(cfg)
	if err != nil {
		return wrapCommandError(commandSeed, "open store", err)
	}
	defer store.Close()

	if err := bootstrap.New(store).Prepare(true); err != nil {
		return wrapCommandError(commandSeed, "prepare store", err)
	}

	slog.Info("[startup] seed completed")
	return nil
}

func buildBlobStore(cfg config.Config) (blob.Store, error) {
	switch cfg.MediaBackend {
	case "", "disk":
		dir := cfg.MediaDiskDir
		if dir == "" {
			dir = "var/media"
		}
		slog.Info("[startup] media storage configured", "backend", "disk", "dir", dir)
		return blob.NewDiskStore(dir)
	case "memory":
		slog.Info("[startup] media storage configured", "backend", "memory")
		return blob.NewMemoryStore(), nil
	default:
		return nil, fmt.Errorf("unsupported media backend %q", cfg.MediaBackend)
	}
}

func buildSMTPSender(cfg config.Config) (*notify.SMTPSender, error) {
	if cfg.SMTPHost == "" && cfg.SMTPFrom == "" {
		return nil, nil
	}

	emailSender, err := notify.NewSMTPSender(notify.SMTPConfig{
		Host:       cfg.SMTPHost,
		Port:       cfg.SMTPPort,
		Username:   cfg.SMTPUsername,
		Password:   cfg.SMTPPassword,
		From:       cfg.SMTPFrom,
		AppName:    "Sokomoko",
		RequireTLS: cfg.IsProduction(),
	})
	if err != nil {
		return nil, fmt.Errorf("invalid SMTP configuration: %w", err)
	}

	slog.Info("[startup] SMTP email enabled", "host", cfg.SMTPHost, "port", cfg.SMTPPort, "from", cfg.SMTPFrom)
	return emailSender, nil
}

func buildPasswordResetEmailSender(cfg config.Config) (auth.PasswordResetEmailSender, error) {
	emailSender, err := buildSMTPSender(cfg)
	if err != nil || emailSender == nil {
		return nil, err
	}
	resetEmailSender := emailSender.SendPasswordResetEmail
	return resetEmailSender, nil
}

func buildServer(cfg config.Config, application *app.App, traffic *app.TrafficCollector) (*httpServer, map[string]struct{}) {
	readiness := &lifecycle.Readiness{Check: application.Readiness.PingContext}
	application.Readiness = readiness
	mainMux := http.NewServeMux()
	adminMux := http.NewServeMux()
	partnerMux := http.NewServeMux()
	courierMux := http.NewServeMux()
	docsMux := http.NewServeMux()
	apiMux := http.NewServeMux()
	metrics := app.NewHTTPMetrics()

	routes.RegisterPublic(application, mainMux)
	routes.RegisterAdmin(application, adminMux, cfg.TrustProxyHeaders)
	routes.RegisterPartner(application, partnerMux, cfg.TrustProxyHeaders)
	routes.RegisterCourier(application, courierMux, cfg.TrustProxyHeaders)
	routes.RegisterDocs(application, docsMux)
	api.Register(application, apiMux)

	allowedHosts := parseAllowedHosts(cfg.AllowedHostsRaw)
	if len(allowedHosts) == 0 {
		allowedHosts = map[string]struct{}{
			"localhost":         {},
			"127.0.0.1":         {},
			"admin.localhost":   {},
			"partner.localhost": {},
			"courier.localhost": {},
			"docs.localhost":    {},
			"api.localhost":     {},
		}
	}
	slog.Info("trusted hosts configured", "hosts", sortedHostList(allowedHosts))

	handler := app.Chain(
		buildHostRouter(allowedHosts, mainMux, adminMux, partnerMux, courierMux, docsMux, apiMux, metrics.Handler(cfg.MetricsToken), !cfg.IsProduction()),
		buildMiddlewares(cfg, application, metrics, traffic)...,
	)

	return &httpServer{
		Drain: readiness.Drain,
		Server: &http.Server{
			Addr:              net.JoinHostPort(cfg.BindHost, cfg.Port),
			Handler:           handler,
			IdleTimeout:       60 * time.Second,
			ReadTimeout:       15 * time.Second,
			ReadHeaderTimeout: 10 * time.Second,
			MaxHeaderBytes:    64 << 10,
			WriteTimeout:      15 * time.Second,
		},
	}, allowedHosts
}
