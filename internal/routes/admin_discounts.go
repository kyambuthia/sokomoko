package routes

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/money"
	adminsvc "github.com/kyambuthia/sokomoko/internal/service/admin"
	"github.com/kyambuthia/sokomoko/internal/ui"
)

// AdminDiscountForm keeps the raw values an admin typed so a validation
// error can be corrected without retyping the whole form.
type AdminDiscountForm struct {
	Code        string
	Kind        string
	Amount      string
	MinSubtotal string
	MaxUses     string
	ExpiresAt   string
}

// AdminDiscountCodeView carries display-ready values for the discount table.
type AdminDiscountCodeView struct {
	ID                 int
	Code               string
	Kind               string
	AmountValue        int64
	MinSubtotalCents   money.Cents
	MaxUses            int
	HasMaxUses         bool
	UsesCount          int
	Active             bool
	Expired            bool
	ExpiresAt          *time.Time
	DiscountDisplay    string
	MinSubtotalDisplay string
	UsesDisplay        string
	ExpiresDisplay     string
}

type discountFormError struct{ message string }

func (e *discountFormError) Error() string { return e.message }

// AdminDiscounts lists promotion codes and handles create and active toggles.
func AdminDiscounts(a *app.App) http.HandlerFunc {
	svc := a.Admin

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodGet, http.MethodHead, http.MethodPost)
			return
		}
		metrics, err := loadAdminMetrics(r.Context(), svc)
		if err != nil {
			serverError(w, r)
			return
		}
		page := newAdminPage(metrics, adminRoleFromContext(r), "Discount Codes", "Create promotional codes and control their usage limits")
		page.DiscountForm.Kind = "percent"
		status := http.StatusOK

		if r.Method == http.MethodPost {
			actor := adminActorFromContext(r)
			switch r.FormValue("action") {
			case "create":
				page.DiscountForm = AdminDiscountForm{
					Code:        strings.TrimSpace(r.FormValue("code")),
					Kind:        strings.ToLower(strings.TrimSpace(r.FormValue("kind"))),
					Amount:      strings.TrimSpace(r.FormValue("amount")),
					MinSubtotal: strings.TrimSpace(r.FormValue("min_subtotal")),
					MaxUses:     strings.TrimSpace(r.FormValue("max_uses")),
					ExpiresAt:   strings.TrimSpace(r.FormValue("expires_at")),
				}
				input, parseErr := parseAdminDiscountForm(page.DiscountForm)
				if parseErr == nil {
					_, err = svc.CreateDiscountCode(r.Context(), actor, input)
				} else {
					err = parseErr
				}
				if err == nil {
					redirectWithFlash(w, r, "/discounts", "success", "Discount code created")
					return
				}
				switch {
				case errors.Is(err, adminsvc.ErrForbiddenUserAction):
					http.Error(w, "Forbidden", http.StatusForbidden)
					return
				case errors.Is(err, adminsvc.ErrDuplicateDiscountCode):
					page.FormError = "A discount code with that code already exists."
				case errors.Is(err, adminsvc.ErrDiscountInvalid):
					page.FormError = "Check the code (2–40 letters, numbers, dashes, or underscores) and that the amount is valid."
				case isDiscountFormError(err):
					page.FormError = err.Error()
				default:
					slog.ErrorContext(r.Context(), "admin discounts create", "error", err)
					page.FormError = "Unable to save the discount code."
				}
				status = http.StatusUnprocessableEntity
			case "toggle":
				id, idErr := strconv.Atoi(strings.TrimSpace(r.FormValue("discount_id")))
				active, activeErr := strconv.ParseBool(strings.TrimSpace(r.FormValue("active")))
				switch {
				case idErr != nil || id <= 0:
					err = adminsvc.ErrDiscountNotFound
				case activeErr != nil:
					err = &discountFormError{message: "Choose whether to activate or deactivate the code."}
				default:
					err = svc.SetDiscountCodeActive(r.Context(), actor, id, active)
				}
				if err == nil {
					message := "Discount code activated"
					if !active {
						message = "Discount code deactivated"
					}
					redirectWithFlash(w, r, "/discounts", "success", message)
					return
				}
				switch {
				case errors.Is(err, adminsvc.ErrForbiddenUserAction):
					http.Error(w, "Forbidden", http.StatusForbidden)
					return
				case errors.Is(err, adminsvc.ErrDiscountNotFound):
					page.FormError = "That discount code no longer exists."
				case isDiscountFormError(err):
					page.FormError = err.Error()
				default:
					slog.ErrorContext(r.Context(), "admin discounts toggle", "error", err)
					page.FormError = "Unable to update the discount code."
				}
				status = http.StatusUnprocessableEntity
			default:
				page.FormError = "Choose a discount action."
				status = http.StatusUnprocessableEntity
			}
		} else if flash := popFlash(w, r); flash.Message != "" {
			page.FormMessage = flash.Message
		}

		if page.DiscountCodes, err = discountCodeViews(r.Context(), svc); err != nil {
			serverError(w, r)
			return
		}
		renderAdminPage(a, w, r, status, a.Templates.AdminDiscounts, page)
	}
}

func parseAdminDiscountForm(form AdminDiscountForm) (adminsvc.CreateDiscountCodeInput, error) {
	input := adminsvc.CreateDiscountCodeInput{
		Code:   strings.TrimSpace(form.Code),
		Kind:   strings.ToLower(strings.TrimSpace(form.Kind)),
		Active: true,
	}
	switch input.Kind {
	case "percent":
		amount, err := strconv.Atoi(strings.TrimSpace(form.Amount))
		if err != nil || amount < 1 || amount > 100 {
			return input, &discountFormError{message: "Percent discounts must be a whole number from 1 to 100."}
		}
		input.AmountValue = int64(amount)
	case "fixed":
		amount, err := money.Parse(strings.TrimSpace(form.Amount))
		if err != nil || amount <= 0 {
			return input, &discountFormError{message: "Enter a fixed discount amount, such as 5 or 5.00."}
		}
		input.AmountValue = int64(amount)
	default:
		return input, &discountFormError{message: "Choose a percent or fixed discount."}
	}

	if raw := strings.TrimSpace(form.MinSubtotal); raw != "" {
		minSubtotal, err := money.Parse(raw)
		if err != nil {
			return input, &discountFormError{message: "Enter a minimum subtotal such as 25 or 25.00, or leave it blank."}
		}
		input.MinSubtotalCents = minSubtotal
	}

	if raw := strings.TrimSpace(form.MaxUses); raw != "" {
		maxUses, err := strconv.Atoi(raw)
		if err != nil || maxUses <= 0 {
			return input, &discountFormError{message: "Maximum uses must be a positive whole number, or left blank."}
		}
		input.HasMaxUses = true
		input.MaxUses = maxUses
	}

	if raw := strings.TrimSpace(form.ExpiresAt); raw != "" {
		date, err := time.Parse("2006-01-02", raw)
		if err != nil {
			return input, &discountFormError{message: "Use an expiration date in YYYY-MM-DD format."}
		}
		expiresAt := time.Date(date.Year(), date.Month(), date.Day(), 23, 59, 59, 0, time.UTC)
		input.ExpiresAt = &expiresAt
	}
	return input, nil
}

func discountCodeViews(ctx context.Context, svc app.AdminService) ([]AdminDiscountCodeView, error) {
	codes, err := svc.DiscountCodes(ctx)
	if err != nil {
		return nil, err
	}
	currency := ui.Currency()
	now := time.Now()
	views := make([]AdminDiscountCodeView, 0, len(codes))
	for _, code := range codes {
		view := AdminDiscountCodeView{
			ID:                 code.ID,
			Code:               code.Code,
			Kind:               code.Kind,
			AmountValue:        code.AmountValue,
			MinSubtotalCents:   code.MinSubtotalCents,
			MaxUses:            code.MaxUses,
			HasMaxUses:         code.HasMaxUses,
			UsesCount:          code.UsesCount,
			Active:             code.Active,
			Expired:            code.ExpiresAt != nil && !code.ExpiresAt.After(now),
			ExpiresAt:          code.ExpiresAt,
			MinSubtotalDisplay: money.Format(code.MinSubtotalCents, currency),
			ExpiresDisplay:     "Never",
		}
		switch code.Kind {
		case "percent":
			view.DiscountDisplay = fmt.Sprintf("%d%%", code.AmountValue)
		case "fixed":
			view.DiscountDisplay = money.Format(money.Cents(code.AmountValue), currency)
		default:
			view.DiscountDisplay = money.Format(money.Cents(code.AmountValue), currency)
		}
		if code.HasMaxUses {
			view.UsesDisplay = fmt.Sprintf("%d / %d", code.UsesCount, code.MaxUses)
		} else {
			view.UsesDisplay = fmt.Sprintf("%d / ∞", code.UsesCount)
		}
		if code.ExpiresAt != nil {
			view.ExpiresDisplay = code.ExpiresAt.UTC().Format("2 Jan 2006")
		}
		views = append(views, view)
	}
	return views, nil
}

func isDiscountFormError(err error) bool {
	var formErr *discountFormError
	return errors.As(err, &formErr)
}
