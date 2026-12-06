package routes

import (
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
	accountsvc "github.com/kyambuthia/sokomoko/internal/service/account"
	bookingsvc "github.com/kyambuthia/sokomoko/internal/service/booking"
)

// accountOrdersPerPage is how many orders the account page shows at once.
const accountOrdersPerPage = 20

type AccountPageData struct {
	Title           string
	Flash           Flash
	Orders          []accountsvc.Order
	SavedProducts   []accountsvc.SavedProduct
	Bookings        []AccountBookingView
	APITokens       []AccountAPITokenView
	NewAPIToken     string
	Pager           Pager
	Viewer          Viewer
	ProfileUsername string
	ProfileEmail    string
	EmailVerified   bool
	PendingEmail    string
	TOTPEnabled     bool
	TOTPSetupSecret string
	TOTPSetupURI    string
	RecoveryCodes   []string
	CSRFToken       string
}

type AccountOrderDetailPageData struct {
	Viewer    Viewer
	Title     string
	Order     accountsvc.Order
	CSRFToken string
	Flash     Flash
}

type AccountAPITokenView struct {
	ID          int64
	Name        string
	TokenPrefix string
	ClientType  string
	LastUsedAt  *time.Time
	ExpiresAt   *time.Time
	RevokedAt   *time.Time
	CreatedAt   time.Time
	IsRevoked   bool
	IsExpired   bool
}

type AccountBookingView struct {
	Booking           bookingsvc.ServiceBooking
	StatusLabel       string
	StatusDescription string
	LocalStart        string
	LocalDeadline     string
	CanCancel         bool
}

type AccountServiceBookingsPage struct {
	Title     string
	Flash     Flash
	Bookings  []AccountBookingView
	Pager     Pager
	Viewer    Viewer
	CSRFToken string
}

func accountBookingView(booking bookingsvc.ServiceBooking) AccountBookingView {
	loc, err := time.LoadLocation(booking.Timezone)
	if err != nil {
		loc = time.UTC
	}
	return AccountBookingView{
		Booking: booking, StatusLabel: bookingStatusLabel(booking.Status),
		StatusDescription: serviceBookingStatusDescription(booking.Status),
		LocalStart:        booking.StartsAt.In(loc).Format("Mon 2 Jan 2006, 15:04 MST"),
		LocalDeadline:     booking.ResponseDeadline.In(loc).Format("Mon 2 Jan 2006, 15:04 MST"),
		CanCancel:         (booking.Status == "requested" || booking.Status == "confirmed") && booking.StartsAt.After(time.Now()),
	}
}

func serviceBookingStatusDescription(status string) string {
	switch status {
	case "rejected":
		return "This request was declined."
	case "expired":
		return "The response deadline passed before anyone responded."
	case "cancelled":
		return "This appointment was cancelled."
	case "in_progress":
		return "The appointment is in progress."
	case "completed":
		return "The appointment is complete."
	case "no_show":
		return "This appointment was marked as a no-show."
	default:
		return ""
	}
}

// Account serves the customer's order history.
func Account(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		data, ok := loadAccountPageData(a, w, r)
		if !ok {
			return
		}
		a.Render(w, a.Templates.Account, data)
	}
}

// AccountOrderDetail shows one of the customer's orders as a printable receipt.
func AccountOrderDetail(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		orderID, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || orderID <= 0 {
			http.NotFound(w, r)
			return
		}
		userID, _ := requestUserID(r)
		order, err := a.Account.OrderForUser(r.Context(), userID, orderID)
		if err != nil {
			slog.ErrorContext(r.Context(), "account order detail", "error", err)
			serverError(w, r)
			return
		}
		if order == nil {
			http.NotFound(w, r)
			return
		}
		a.Render(w, a.Templates.AccountOrderDetail, AccountOrderDetailPageData{
			Viewer:    viewerFromRequest(r),
			Title:     fmt.Sprintf("Order #%d", order.ID),
			Order:     *order,
			CSRFToken: a.Auth.CSRFToken(r),
			Flash:     popFlash(w, r),
		})
	}
}

// loadAccountPageData gathers everything the account page shows. It reports
// false when it has already written an error or redirect response.
func loadAccountPageData(a *app.App, w http.ResponseWriter, r *http.Request) (AccountPageData, bool) {
	userID, _ := requestUserID(r)
	page := pageParam(r)

	var bookingViews []AccountBookingView
	if user := requestUserFromContext(r); user != nil && user.Role == domain.RoleUser && a.Bookings != nil {
		bookings, _, bookingErr := a.Bookings.ForCustomer(r.Context(), &bookingsvc.Actor{ID: user.ID, Role: user.Role}, 1, 10)
		if bookingErr != nil {
			slog.ErrorContext(r.Context(), "account service bookings", "error", bookingErr)
			serverError(w, r)
			return AccountPageData{}, false
		}
		bookingViews = make([]AccountBookingView, 0, len(bookings))
		for _, booking := range bookings {
			bookingViews = append(bookingViews, accountBookingView(booking))
		}
	}

	orders, total, err := a.Account.OrdersForUserPage(r.Context(), userID, page, accountOrdersPerPage)
	if err != nil {
		slog.ErrorContext(r.Context(), "account orders", "error", err)
		serverError(w, r)
		return AccountPageData{}, false
	}
	if redirectPastLastPage(w, r, page, accountOrdersPerPage, total) {
		return AccountPageData{}, false
	}

	var savedProducts []accountsvc.SavedProduct
	if a.Account != nil {
		saved, savedErr := a.Account.SavedProducts(r.Context(), userID)
		if savedErr != nil {
			slog.ErrorContext(r.Context(), "account saved products", "error", savedErr)
			serverError(w, r)
			return AccountPageData{}, false
		}
		savedProducts = saved
	}

	profile := &accountsvc.Profile{}
	if a.Account != nil {
		loaded, profileErr := a.Account.GetProfile(r.Context(), userID)
		switch {
		case profileErr == nil:
			if loaded != nil {
				profile = loaded
			}
		case errors.Is(profileErr, accountsvc.ErrUserNotFound):
			http.NotFound(w, r)
			return AccountPageData{}, false
		default:
			slog.ErrorContext(r.Context(), "account profile", "error", profileErr)
			serverError(w, r)
			return AccountPageData{}, false
		}
	}
	profileUsername, profileEmail := profile.Username, profile.Email
	if user := requestUserFromContext(r); user != nil {
		if profileUsername == "" {
			profileUsername = user.Username
		}
		if profileEmail == "" {
			profileEmail = user.Email
		}
	}

	var apiTokenViews []AccountAPITokenView
	if a.Auth != nil && userID > 0 {
		tokens, tokenErr := a.Auth.ListAPITokens(r.Context(), userID)
		if tokenErr != nil {
			slog.ErrorContext(r.Context(), "account api tokens", "error", tokenErr)
			serverError(w, r)
			return AccountPageData{}, false
		}
		now := time.Now()
		apiTokenViews = make([]AccountAPITokenView, 0, len(tokens))
		for _, tok := range tokens {
			apiTokenViews = append(apiTokenViews, accountAPITokenView(tok, now))
		}
	}

	return AccountPageData{
		Title:           "Your Account",
		Flash:           popFlash(w, r),
		Orders:          orders,
		SavedProducts:   savedProducts,
		Bookings:        bookingViews,
		APITokens:       apiTokenViews,
		NewAPIToken:     popNewAPITokenFlash(w, r),
		Pager:           newPager(r, page, accountOrdersPerPage, total),
		Viewer:          viewerFromRequest(r),
		ProfileUsername: profileUsername,
		ProfileEmail:    profileEmail,
		EmailVerified:   profile.EmailVerified,
		PendingEmail:    profile.PendingEmail,
		TOTPEnabled:     profile.TOTPEnabled,
		CSRFToken:       a.Auth.CSRFToken(r),
	}, true
}

// AccountServiceBookings lists the customer's complete appointment history.
func AccountServiceBookings(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		user := requestUserFromContext(r)
		if user == nil || user.Role != domain.RoleUser {
			http.Error(w, "Customer sign-in required", http.StatusUnauthorized)
			return
		}
		page := pageParamBounded(r, 1000)
		bookings, total, err := a.Bookings.ForCustomer(
			r.Context(), &bookingsvc.Actor{ID: user.ID, Role: user.Role}, page, serviceBookingsPageSize,
		)
		if err != nil {
			slog.ErrorContext(r.Context(), "account service bookings", "error", err)
			serverError(w, r)
			return
		}
		if redirectPastLastPage(w, r, page, serviceBookingsPageSize, total) {
			return
		}
		views := make([]AccountBookingView, 0, len(bookings))
		for _, booking := range bookings {
			views = append(views, accountBookingView(booking))
		}
		a.Render(w, a.Templates.AccountBookings, AccountServiceBookingsPage{
			Title: "Your Appointments", Flash: popFlash(w, r), Bookings: views,
			Pager: newPager(r, page, serviceBookingsPageSize, total), Viewer: viewerFromRequest(r),
			CSRFToken: a.Auth.CSRFToken(r),
		})
	}
}

// AccountOrderCancel cancels one of the customer's orders before the vendor
// accepts it and before it is paid.
func AccountOrderCancel(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		userID, _ := requestUserID(r)
		orderID, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || orderID <= 0 {
			http.NotFound(w, r)
			return
		}
		err = a.Account.CancelOrder(r.Context(), userID, orderID)
		switch {
		case err == nil:
			redirectWithFlash(w, r, "/account", "success", fmt.Sprintf("Order #%d cancelled", orderID))
		case errors.Is(err, accountsvc.ErrOrderNotFound):
			http.NotFound(w, r)
		case errors.Is(err, accountsvc.ErrOrderNotCancellable):
			redirectWithFlash(w, r, "/account", "danger", fmt.Sprintf("Order #%d is already being prepared or paid. Contact the store to cancel it.", orderID))
		default:
			slog.ErrorContext(r.Context(), "cancel order", "error", err)
			serverError(w, r)
		}
	}
}

// safeSavedRedirectTarget only allows local paths after saving or removing a
// product, avoiding open redirects and header injection.
func safeSavedRedirectTarget(raw string) string {
	if strings.ContainsAny(raw, "\r\n") {
		return "/account#saved"
	}
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "/") &&
		!strings.HasPrefix(raw, "//") &&
		!strings.HasPrefix(raw, "/\\") {
		return raw
	}
	return "/account#saved"
}

// AccountSavedProductAdd saves a product to the signed-in customer's list.
func AccountSavedProductAdd(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		productID, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || productID <= 0 {
			http.NotFound(w, r)
			return
		}
		next := safeSavedRedirectTarget(r.FormValue("next"))
		userID, _ := requestUserID(r)
		err = a.Account.SaveProduct(r.Context(), userID, productID)
		switch {
		case err == nil:
			redirectWithFlash(w, r, next, "success", "Saved to your list")
		case errors.Is(err, accountsvc.ErrProductNotFound):
			http.NotFound(w, r)
		default:
			slog.ErrorContext(r.Context(), "save product", "product_id", productID, "error", err)
			serverError(w, r)
		}
	}
}

// AccountSavedProductRemove removes a product from the signed-in customer's list.
func AccountSavedProductRemove(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		productID, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || productID <= 0 {
			http.NotFound(w, r)
			return
		}
		next := safeSavedRedirectTarget(r.FormValue("next"))
		userID, _ := requestUserID(r)
		err = a.Account.UnsaveProduct(r.Context(), userID, productID)
		switch {
		case err == nil:
			redirectWithFlash(w, r, next, "success", "Removed from saved items")
		case errors.Is(err, accountsvc.ErrProductNotFound):
			http.NotFound(w, r)
		default:
			slog.ErrorContext(r.Context(), "remove saved product", "product_id", productID, "error", err)
			serverError(w, r)
		}
	}
}

// AccountBookingCancel cancels a customer's own future service appointment.
func AccountBookingCancel(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || id <= 0 {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid form", http.StatusBadRequest)
			return
		}
		next := safeBookingCancelRedirect(r.FormValue("next"))
		version, err := strconv.ParseInt(strings.TrimSpace(r.FormValue("version")), 10, 64)
		if err != nil || version <= 0 {
			redirectWithFlash(w, r, next, "danger", "Reload your account before cancelling the appointment.")
			return
		}
		user := requestUserFromContext(r)
		if user == nil {
			http.Error(w, "Authentication required", http.StatusUnauthorized)
			return
		}
		err = a.Bookings.Cancel(r.Context(), &bookingsvc.Actor{ID: user.ID, Role: user.Role}, id, version)
		switch {
		case err == nil:
			redirectWithFlash(w, r, next, "success", "Appointment request cancelled.")
		case errors.Is(err, bookingsvc.ErrNotFound):
			http.NotFound(w, r)
		case errors.Is(err, bookingsvc.ErrVersionConflict):
			redirectWithFlash(w, r, next, "danger", "This appointment changed. Reload the page before cancelling it.")
		case errors.Is(err, bookingsvc.ErrInvalidState):
			redirectWithFlash(w, r, next, "danger", "This appointment can no longer be cancelled here.")
		case errors.Is(err, bookingsvc.ErrForbidden):
			http.Error(w, "Forbidden", http.StatusForbidden)
		default:
			slog.ErrorContext(r.Context(), "cancel service booking", "error", err)
			serverError(w, r)
		}
	}
}

// safeBookingCancelRedirect keeps cancellation returns on known account pages.
func safeBookingCancelRedirect(raw string) string {
	switch strings.TrimSpace(raw) {
	case "/account/service-bookings", "/account":
		return strings.TrimSpace(raw)
	default:
		return "/account/service-bookings"
	}
}

// AccountProfileUpdate updates the signed-in user's username and email.
func AccountProfileUpdate(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		userID, ok := requestUserID(r)
		if !ok {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if err := r.ParseForm(); err != nil {
			redirectWithFlash(w, r, "/account", "danger", "Invalid form submission.")
			return
		}
		_, err := a.Account.UpdateProfile(r.Context(), userID, r.PostForm.Get("username"), r.PostForm.Get("email"))
		var validation *accountsvc.ValidationError
		switch {
		case err == nil:
			redirectWithFlash(w, r, "/account", "success", "Profile updated.")
		case errors.As(err, &validation):
			redirectWithFlash(w, r, "/account", "danger", validation.Message)
		case errors.Is(err, accountsvc.ErrProfileConflict):
			redirectWithFlash(w, r, "/account", "danger", "That username or email is already in use.")
		case errors.Is(err, accountsvc.ErrUserNotFound):
			http.NotFound(w, r)
		default:
			slog.ErrorContext(r.Context(), "update account profile", "error", err)
			serverError(w, r)
		}
	}
}

type EmailConfirmPageData struct {
	Title     string
	Flash     Flash
	Message   string
	Error     string
	Token     string
	ShowForm  bool
	CSRFToken string
}

// AccountEmailVerify creates a verification token for the signed-in user's
// current or pending email address.
func AccountEmailVerify(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		userID, ok := requestUserID(r)
		if !ok || userID <= 0 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if err := r.ParseForm(); err != nil {
			redirectWithFlash(w, r, "/account", "danger", "Invalid form submission.")
			return
		}
		targetEmail := strings.TrimSpace(r.PostForm.Get("email"))
		if targetEmail == "" {
			if user := requestUserFromContext(r); user != nil {
				targetEmail = user.Email
			}
		}
		token, expiresAt, err := a.Account.RequestEmailVerification(r.Context(), userID, targetEmail)
		var validation *accountsvc.ValidationError
		switch {
		case err == nil:
		case errors.As(err, &validation):
			redirectWithFlash(w, r, "/account", "danger", validation.Message)
			return
		case errors.Is(err, accountsvc.ErrUserNotFound):
			http.NotFound(w, r)
			return
		default:
			slog.ErrorContext(r.Context(), "request email verification", "error", err)
			serverError(w, r)
			return
		}

		link := emailVerificationLink(a, r, token)
		slog.InfoContext(r.Context(), "email verification requested", "user_id", userID, "expires_at", expiresAt)
		if a.EmailVerificationSender != nil {
			if err := a.EmailVerificationSender.SendEmailVerification(r.Context(), targetEmail, link); err != nil {
				slog.ErrorContext(r.Context(), "send email verification", "error", err)
				redirectWithFlash(w, r, "/account", "danger", "Unable to send the verification email. Please try again.")
				return
			}
			redirectWithFlash(w, r, "/account", "success", "Verification email sent. Check your inbox to confirm the address.")
			return
		}
		if a.Production {
			redirectWithFlash(w, r, "/account", "danger", "Email verification delivery is not configured. Contact support.")
			return
		}
		slog.InfoContext(r.Context(), "email verification link issued", "user_id", userID)
		redirectWithFlash(w, r, "/account", "success", "Verification link (development): "+link)
	}
}

func emailVerificationLink(a *app.App, r *http.Request, token string) string {
	path := "/account/email/confirm?token=" + url.QueryEscape(token)
	if base := a.PublicBase(r); base != "" {
		return base + path
	}
	return path
}

// AccountEmailConfirm consumes a verification token from the query string or
// form and renders the confirmation result.
func AccountEmailConfirm(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data := EmailConfirmPageData{
			Title:     "Confirm Email",
			Flash:     popFlash(w, r),
			CSRFToken: a.Auth.CSRFToken(r),
		}
		var token string
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			data.Token = strings.TrimSpace(r.URL.Query().Get("token"))
			data.ShowForm = true
			if data.Token == "" {
				data.Error = "Enter the verification token from your email."
			}
			a.Render(w, a.Templates.EmailConfirm, data)
			return
		case http.MethodPost:
			if err := r.ParseForm(); err != nil {
				data.Error = "Invalid form submission."
				data.ShowForm = true
				a.Render(w, a.Templates.EmailConfirm, data)
				return
			}
			token = strings.TrimSpace(r.PostForm.Get("token"))
			if token == "" {
				token = strings.TrimSpace(r.URL.Query().Get("token"))
			}
		default:
			methodNotAllowed(w, http.MethodGet, http.MethodHead, http.MethodPost)
			return
		}

		data.Token = token
		if token == "" {
			data.Error = "Enter the verification token from your email."
			data.ShowForm = true
			a.Render(w, a.Templates.EmailConfirm, data)
			return
		}

		signedInUserID, ok := requestUserID(r)
		if !ok || signedInUserID <= 0 {
			data.Error = "Sign in to confirm your email address."
			data.ShowForm = true
			a.Render(w, a.Templates.EmailConfirm, data)
			return
		}

		userID, verifiedEmail, err := a.Account.ConfirmEmailVerificationForUser(r.Context(), signedInUserID, token)
		if err != nil {
			slog.ErrorContext(r.Context(), "confirm email verification", "error", err)
			serverError(w, r)
			return
		}
		if userID == 0 {
			data.Error = "This verification link is invalid or has expired. Request a new one from your account."
			data.ShowForm = true
			a.Render(w, a.Templates.EmailConfirm, data)
			return
		}

		slog.InfoContext(r.Context(), "email verified", "user_id", userID)
		data.Message = "Your email address " + verifiedEmail + " is verified."
		a.Render(w, a.Templates.EmailConfirm, data)
	}
}

// AccountMFASetup starts TOTP enrolment and shows the pending secret and
// provisioning URI on the account page.
func AccountMFASetup(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		userID, ok := requestUserID(r)
		if !ok || userID <= 0 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		secret, uri, err := a.Account.BeginTOTPSetup(r.Context(), userID, "Sokomoko")
		switch {
		case err == nil:
		case errors.Is(err, accountsvc.ErrTOTPAlreadyEnabled):
			redirectWithFlash(w, r, "/account", "danger", "Two-factor authentication is already enabled. Disable it first to reconfigure.")
			return
		case errors.Is(err, accountsvc.ErrUserNotFound):
			http.NotFound(w, r)
			return
		default:
			slog.ErrorContext(r.Context(), "begin TOTP setup", "error", err)
			serverError(w, r)
			return
		}
		data, ok := loadAccountPageData(a, w, r)
		if !ok {
			return
		}
		data.Flash = Flash{Kind: "info", Message: "Add the secret to your authenticator app, then enter a code to finish setup."}
		data.TOTPSetupSecret = secret
		data.TOTPSetupURI = uri
		a.Render(w, a.Templates.Account, data)
	}
}

// AccountMFAConfirm verifies the pending TOTP secret, enables two-factor
// authentication, and shows the new recovery codes once.
func AccountMFAConfirm(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		userID, ok := requestUserID(r)
		if !ok || userID <= 0 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if err := r.ParseForm(); err != nil {
			redirectWithFlash(w, r, "/account", "danger", "Invalid form submission.")
			return
		}
		code := strings.TrimSpace(r.PostForm.Get("code"))
		if code == "" {
			code = strings.TrimSpace(r.PostForm.Get("totp_code"))
		}
		if code == "" {
			redirectWithFlash(w, r, "/account", "danger", "Enter the code from your authenticator app.")
			return
		}
		recoveryCodes, err := a.Account.ConfirmTOTPSetup(r.Context(), userID, code)
		switch {
		case err == nil:
		case errors.Is(err, accountsvc.ErrInvalidTOTPCode):
			redirectWithFlash(w, r, "/account", "danger", "That authentication code is invalid. Try the next code from your authenticator app.")
			return
		case errors.Is(err, accountsvc.ErrUserNotFound):
			http.NotFound(w, r)
			return
		default:
			slog.ErrorContext(r.Context(), "confirm TOTP setup", "error", err)
			serverError(w, r)
			return
		}
		data, ok := loadAccountPageData(a, w, r)
		if !ok {
			return
		}
		data.Flash = Flash{Kind: "success", Message: "Two-factor authentication is enabled. Save your recovery codes now; they will not be shown again."}
		data.RecoveryCodes = recoveryCodes
		a.Render(w, a.Templates.Account, data)
	}
}

// passwordAbuseLimiter throttles repeated password re-verification attempts.
// It is optional so existing auth stubs do not need to implement it.
type passwordAbuseLimiter interface {
	CheckPasswordVerificationLock(w http.ResponseWriter, r *http.Request, scope string, userID int) (bool, int64)
	RecordPasswordVerificationFailure(r *http.Request, scope string, userID int, generation int64)
	ClearPasswordVerificationFailures(r *http.Request, scope string, userID int)
}

// AccountMFADisable turns off TOTP and removes the user's recovery codes after
// re-verifying the user's current password.
func AccountMFADisable(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		userID, ok := requestUserID(r)
		if !ok || userID <= 0 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		limiter, _ := a.Auth.(passwordAbuseLimiter)
		generation := int64(-1)
		if limiter != nil {
			locked, gen := limiter.CheckPasswordVerificationLock(w, r, "mfa:password", userID)
			generation = gen
			if locked {
				data, ok := loadAccountPageData(a, w, r)
				if !ok {
					return
				}
				data.Flash = Flash{Kind: "danger", Message: "Too many attempts. Please wait and try again."}
				w.WriteHeader(http.StatusTooManyRequests)
				a.Render(w, a.Templates.Account, data)
				return
			}
		}
		if err := r.ParseForm(); err != nil {
			redirectWithFlash(w, r, "/account", "danger", "Invalid form submission.")
			return
		}
		currentPassword := r.PostForm.Get("current_password")
		err := a.Account.DisableTOTPWithPassword(r.Context(), userID, currentPassword)
		switch {
		case err == nil:
			if limiter != nil {
				limiter.ClearPasswordVerificationFailures(r, "mfa:password", userID)
			}
		case errors.Is(err, accountsvc.ErrInvalidPassword):
			if limiter != nil {
				limiter.RecordPasswordVerificationFailure(r, "mfa:password", userID, generation)
			}
			redirectWithFlash(w, r, "/account", "danger", "That current password is incorrect. Two-factor authentication was not disabled.")
			return
		case errors.Is(err, accountsvc.ErrUserNotFound):
			http.NotFound(w, r)
			return
		default:
			slog.ErrorContext(r.Context(), "disable TOTP", "error", err)
			serverError(w, r)
			return
		}
		redirectWithFlash(w, r, "/account", "success", "Two-factor authentication disabled.")
	}
}

// AccountMFARecoveryCodes rotates the user's recovery codes after re-verifying
// their current password. The fresh codes are shown once.
func AccountMFARecoveryCodes(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		userID, ok := requestUserID(r)
		if !ok || userID <= 0 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		limiter, _ := a.Auth.(passwordAbuseLimiter)
		generation := int64(-1)
		if limiter != nil {
			locked, gen := limiter.CheckPasswordVerificationLock(w, r, "mfa:password", userID)
			generation = gen
			if locked {
				data, ok := loadAccountPageData(a, w, r)
				if !ok {
					return
				}
				data.Flash = Flash{Kind: "danger", Message: "Too many attempts. Please wait and try again."}
				w.WriteHeader(http.StatusTooManyRequests)
				a.Render(w, a.Templates.Account, data)
				return
			}
		}
		if err := r.ParseForm(); err != nil {
			redirectWithFlash(w, r, "/account", "danger", "Invalid form submission.")
			return
		}
		currentPassword := r.PostForm.Get("current_password")
		recoveryCodes, err := a.Account.RegenerateRecoveryCodes(r.Context(), userID, currentPassword)
		switch {
		case err == nil:
			if limiter != nil {
				limiter.ClearPasswordVerificationFailures(r, "mfa:password", userID)
			}
		case errors.Is(err, accountsvc.ErrInvalidPassword):
			if limiter != nil {
				limiter.RecordPasswordVerificationFailure(r, "mfa:password", userID, generation)
			}
			redirectWithFlash(w, r, "/account", "danger", "That current password is incorrect. Your recovery codes were not changed.")
			return
		case errors.Is(err, accountsvc.ErrTOTPNotEnabled):
			redirectWithFlash(w, r, "/account", "danger", "Two-factor authentication is not enabled, so there are no recovery codes to regenerate.")
			return
		case errors.Is(err, accountsvc.ErrUserNotFound):
			http.NotFound(w, r)
			return
		default:
			slog.ErrorContext(r.Context(), "regenerate recovery codes", "error", err)
			serverError(w, r)
			return
		}
		data, ok := loadAccountPageData(a, w, r)
		if !ok {
			return
		}
		data.Flash = Flash{Kind: "success", Message: "New recovery codes generated. Save them now; they will not be shown again."}
		data.RecoveryCodes = recoveryCodes
		a.Render(w, a.Templates.Account, data)
	}
}

const newAPITokenCookieName = "new_api_token"

func accountAPITokenView(tok db.APIToken, now time.Time) AccountAPITokenView {
	view := AccountAPITokenView{
		ID:          tok.ID,
		Name:        tok.Name,
		TokenPrefix: tok.TokenPrefix,
		ClientType:  tok.ClientType,
		CreatedAt:   tok.CreatedAt,
		IsRevoked:   tok.RevokedAt.Valid,
		IsExpired:   tok.ExpiresAt.Valid && !tok.ExpiresAt.Time.After(now),
	}
	if tok.LastUsedAt.Valid {
		t := tok.LastUsedAt.Time
		view.LastUsedAt = &t
	}
	if tok.ExpiresAt.Valid {
		t := tok.ExpiresAt.Time
		view.ExpiresAt = &t
	}
	if tok.RevokedAt.Valid {
		t := tok.RevokedAt.Time
		view.RevokedAt = &t
	}
	return view
}

func setNewAPITokenFlash(w http.ResponseWriter, r *http.Request, rawToken string, production bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     newAPITokenCookieName,
		Value:    base64.RawURLEncoding.EncodeToString([]byte(rawToken)),
		Path:     "/account",
		MaxAge:   60,
		HttpOnly: true,
		Secure:   requestIsHTTPS(r) || production,
		SameSite: http.SameSiteLaxMode,
	})
}

func popNewAPITokenFlash(w http.ResponseWriter, r *http.Request) string {
	cookie, err := r.Cookie(newAPITokenCookieName)
	if err != nil || cookie.Value == "" {
		return ""
	}
	http.SetCookie(w, &http.Cookie{
		Name:     newAPITokenCookieName,
		Value:    "",
		Path:     "/account",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	raw, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil || len(raw) > 256 {
		return ""
	}
	tok := string(raw)
	if !strings.HasPrefix(tok, "smk_") {
		return ""
	}
	return tok
}

// AccountTokenCreate creates a new self-serve API token for the signed-in user.
func AccountTokenCreate(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		userID, ok := requestUserID(r)
		if !ok || userID <= 0 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if err := r.ParseForm(); err != nil {
			redirectWithFlash(w, r, "/account", "danger", "Invalid form submission.")
			return
		}
		name := strings.TrimSpace(r.PostForm.Get("name"))
		if len(name) == 0 || len(name) > 100 {
			redirectWithFlash(w, r, "/account", "danger", "Token name must be 1 to 100 characters.")
			return
		}
		clientType := strings.TrimSpace(r.PostForm.Get("client_type"))
		if clientType == "" {
			clientType = "agent"
		}
		if len(clientType) > 32 {
			redirectWithFlash(w, r, "/account", "danger", "Client type must be at most 32 characters.")
			return
		}
		var expiresAt sql.NullTime
		if rawDays := strings.TrimSpace(r.PostForm.Get("expires_in_days")); rawDays != "" {
			days, err := strconv.Atoi(rawDays)
			if err != nil || days <= 0 || days > 3650 {
				redirectWithFlash(w, r, "/account", "danger", "Expiration must be between 1 and 3650 days.")
				return
			}
			expiresAt = sql.NullTime{
				Time:  time.Now().Add(time.Duration(days) * 24 * time.Hour),
				Valid: true,
			}
		}
		_, rawToken, err := a.Auth.CreateAPIToken(r.Context(), userID, name, clientType, expiresAt)
		if err != nil {
			slog.ErrorContext(r.Context(), "create account api token", "error", err)
			serverError(w, r)
			return
		}
		setNewAPITokenFlash(w, r, rawToken, a.Production)
		redirectWithFlash(w, r, "/account", "success", "API token created. Copy it now; it will not be shown again.")
	}
}

// AccountTokenRevoke revokes an API token owned by the signed-in user.
func AccountTokenRevoke(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		userID, ok := requestUserID(r)
		if !ok || userID <= 0 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		tokenID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || tokenID <= 0 {
			http.NotFound(w, r)
			return
		}
		revoked, err := a.Auth.RevokeAPIToken(r.Context(), userID, tokenID)
		if err != nil {
			slog.ErrorContext(r.Context(), "revoke account api token", "error", err)
			serverError(w, r)
			return
		}
		if !revoked {
			redirectWithFlash(w, r, "/account", "danger", "API token not found or already revoked.")
			return
		}
		redirectWithFlash(w, r, "/account", "success", "API token revoked.")
	}
}
