package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/secret"
)

// TemplateRenderer renders a named template into a buffer, satisfied by *html/template.Template.
type TemplateRenderer interface {
	ExecuteTemplate(wr io.Writer, name string, data any) error
}

const (
	sessionCookieName             = "session_token"
	hostOnlySessionCookieName     = "__Host-session_token"
	sharedDomainSessionCookieName = "__Secure-session_token"
	sessionDuration               = 24 * time.Hour
	resetTokenDuration            = 45 * time.Minute
	resetEmailTimeout             = 5 * time.Second
)

type store interface {
	RequestPasswordResetToken(ctx context.Context, userID int, token string, expiresAt time.Time) (bool, error)
	CreateSession(ctx context.Context, sess db.Session) error
	CreateSessionForPasswordHash(ctx context.Context, sess db.Session, expectedPasswordHash string) error
	CreateUser(ctx context.Context, user db.User) (int64, error)
	DeleteSession(ctx context.Context, id string) error
	CountProducts(ctx context.Context) (int, error)
	GetSession(ctx context.Context, id string) (*db.Session, error)
	GetUserByEmail(ctx context.Context, email string) (*db.User, error)
	GetUserByID(ctx context.Context, id int) (*db.User, error)
	GetUserByUsername(ctx context.Context, username string) (*db.User, error)
	GetUserTOTP(ctx context.Context, userID int) (string, bool, int64, error)
	AdvanceTOTPStep(ctx context.Context, userID int, step int64) (bool, error)
	ConsumeRecoveryCode(ctx context.Context, userID int, codeHash string) (bool, error)
	GetValidPasswordResetToken(ctx context.Context, token string) (*db.PasswordResetToken, error)
	HasAdminUser(ctx context.Context) (bool, error)
	BootstrapAdmin(ctx context.Context, admin db.User, staffPasswordHashes []string, name db.StaffNamer) ([]db.User, error)
	UsePasswordResetToken(ctx context.Context, token, passwordHash string) (bool, error)
	PartnerIDForUser(ctx context.Context, userID int) (int, error)
	ChangeUserPassword(ctx context.Context, userID int, expectedPasswordHash, passwordHash string, session db.Session) error
	LookupActiveAPITokenUser(ctx context.Context, rawToken string) (*db.User, *db.APIToken, error)
	TouchAPITokenLastUsed(ctx context.Context, tokenID int64) error
	CreateAPIToken(ctx context.Context, userID int, name, tokenPrefix, rawToken, clientType string, expiresAt sql.NullTime) (*db.APIToken, error)
	ListAPITokensByUser(ctx context.Context, userID int) ([]db.APIToken, error)
	RevokeAPIToken(ctx context.Context, userID int, tokenID int64) (bool, error)
}

type Config struct {
	Environment              string
	AdminSetupToken          string
	SessionCookieDomain      string
	AuthAbuseMaxFailures     int
	AuthAbuseBackoffBase     time.Duration
	AuthAbuseBackoffMax      time.Duration
	AuthAbuseStore           SharedAuthAbuseStore
	AuthAbuseKey             []byte
	PasswordResetBaseURL     string
	PasswordResetDisabled    bool
	PasswordResetEmailSender PasswordResetEmailSender
	PasswordResetOutboxBox   *secret.Box
	// TrustProxyHeaders makes X-Forwarded-For and X-Forwarded-Proto authoritative.
	// Enable it only behind a reverse proxy that overwrites those headers.
	TrustProxyHeaders bool
}

type Service struct {
	store                    store
	environment              string
	adminSetupToken          string
	resetEmailBackoff        []time.Duration // nil means defaultResetEmailBackoff
	sessionCookieDomain      string
	abuseLimiter             *authAbuseLimiter
	sharedAbuseStore         SharedAuthAbuseStore
	abuseKey                 []byte
	passwordResetBaseURL     string
	passwordResetDisabled    bool
	passwordResetEmailSender PasswordResetEmailSender
	passwordResetOutboxBox   *secret.Box
	trustProxyHeaders        bool
}

func NewService(store store, cfg Config) *Service {
	environment := strings.TrimSpace(strings.ToLower(cfg.Environment))
	if environment == "" {
		environment = "development"
	}

	sharedAbuseStore := cfg.AuthAbuseStore
	if len(cfg.AuthAbuseKey) == 0 {
		sharedAbuseStore = nil
	}
	return &Service{
		store:                    store,
		environment:              environment,
		adminSetupToken:          strings.TrimSpace(cfg.AdminSetupToken),
		sessionCookieDomain:      strings.TrimSpace(strings.ToLower(cfg.SessionCookieDomain)),
		abuseLimiter:             newAuthAbuseLimiter(cfg.AuthAbuseMaxFailures, cfg.AuthAbuseBackoffBase, cfg.AuthAbuseBackoffMax),
		sharedAbuseStore:         sharedAbuseStore,
		abuseKey:                 append([]byte(nil), cfg.AuthAbuseKey...),
		passwordResetBaseURL:     strings.TrimSpace(cfg.PasswordResetBaseURL),
		passwordResetDisabled:    cfg.PasswordResetDisabled,
		passwordResetEmailSender: cfg.PasswordResetEmailSender,
		passwordResetOutboxBox:   cfg.PasswordResetOutboxBox,
		trustProxyHeaders:        cfg.TrustProxyHeaders,
	}
}

func normalizeEmail(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func generateOpaqueToken(lengthBytes int) (string, error) {
	buf := make([]byte, lengthBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func containsRole(roles []string, role string) bool {
	for _, r := range roles {
		if r == role {
			return true
		}
	}
	return false
}

func requestScheme(r *http.Request, trustProxy bool) string {
	if r != nil && (r.TLS != nil || (trustProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"))) {
		return "https"
	}
	return "http"
}

func isUniqueConstraintErr(err error) bool {
	return db.IsUniqueConstraintError(err)
}

func isTransientDBErr(err error) bool {
	return db.IsTransientError(err)
}

func methodNotAllowed(w http.ResponseWriter, allowedMethods ...string) {
	w.Header().Set("Allow", strings.Join(allowedMethods, ", "))
	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func mapAccountCreationError(err error, conflictMessage string) (int, string) {
	if isUniqueConstraintErr(err) {
		return http.StatusConflict, conflictMessage
	}
	if isTransientDBErr(err) {
		return http.StatusServiceUnavailable, "Service is temporarily busy. Please retry in a moment."
	}
	return http.StatusInternalServerError, "Unable to create account right now. Please retry."
}

func (s *Service) findUserByIdentifier(ctx context.Context, identifier string) (*db.User, error) {
	trimmed := strings.TrimSpace(identifier)
	if strings.Contains(trimmed, "@") {
		return s.store.GetUserByEmail(ctx, normalizeEmail(trimmed))
	}
	return s.store.GetUserByUsername(ctx, trimmed)
}

func renderWithStatus(w http.ResponseWriter, tmpl TemplateRenderer, statusCode int, data any) {
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "root_template", data); err != nil {
		slog.Error("template execution error", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if statusCode > 0 {
		w.WriteHeader(statusCode)
	}
	if _, err := w.Write(buf.Bytes()); err != nil {
		slog.Error("response write error", "error", err)
	}
}
