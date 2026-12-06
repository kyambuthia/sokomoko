package payment

import (
	"bytes"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/db/dbtest"
	"github.com/kyambuthia/sokomoko/internal/domain"
	"github.com/kyambuthia/sokomoko/internal/payments"
	"github.com/kyambuthia/sokomoko/internal/secret"
)

const (
	mpesaReversalSuccessBody = `{"ResponseCode":"0","ResponseDescription":"OK","ConversationID":"conv-1","Amount":100}`
	mpesaReversalFailureBody = `{"ResponseCode":"1","ResponseDescription":"Reversal failed"}`
)

func newTestService(t *testing.T) (*Service, *db.Store) {
	t.Helper()
	store, err := db.OpenStore(dbtest.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.ApplySchema(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateUser(t.Context(), db.User{
		Username: "payment-admin", Email: "payment-admin@example.com", PasswordHash: "hash", Role: domain.RoleAdmin,
	}); err != nil {
		t.Fatal(err)
	}
	return New(store, payments.NewRegistry(payments.Options{}), secret.Development()), store
}

type mpesaReversalStub struct {
	store       *db.Store
	exceptionID int

	mu             sync.Mutex
	calls          int
	statusAtCall   []string
	beforeResponse func()
	responseStatus int
	responseBody   string
}

func (s *mpesaReversalStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/oauth/v1/generate") {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"test-token","expires_in":"3600"}`))
		return
	}
	if !strings.HasSuffix(r.URL.Path, "/mpesa/reversal/v1/request") {
		http.NotFound(w, r)
		return
	}

	s.mu.Lock()
	s.calls++
	call := s.calls
	exceptionID := s.exceptionID
	s.mu.Unlock()

	if exceptionID > 0 {
		e, err := s.store.GetPaymentException(r.Context(), exceptionID)
		status := ""
		if err == nil && e != nil {
			status = e.Status
		}
		s.mu.Lock()
		s.statusAtCall = append(s.statusAtCall, status)
		s.mu.Unlock()
	}
	if call == 1 && s.beforeResponse != nil {
		s.beforeResponse()
	}

	status := s.responseStatus
	if status == 0 {
		status = http.StatusOK
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(s.responseBody))
}

func newMpesaRefundFixture(t *testing.T, stub *mpesaReversalStub, exceptionStatus string) (*Service, *db.Store, int) {
	t.Helper()
	svc, store := newTestService(t)
	stub.store = store
	if stub.responseBody == "" {
		stub.responseBody = mpesaReversalSuccessBody
	}
	server := httptest.NewServer(stub)
	t.Cleanup(server.Close)
	svc.registry = payments.NewRegistry(payments.Options{MpesaURL: server.URL, HTTPClient: server.Client()})

	if _, err := store.DB.ExecContext(t.Context(), `
		INSERT INTO payment_providers (provider, enabled, mode, settings)
		VALUES ('mpesa', true, 'test', $1::jsonb)
		ON CONFLICT (provider) DO UPDATE SET
		    enabled = EXCLUDED.enabled,
		    mode = EXCLUDED.mode,
		    settings = EXCLUDED.settings`,
		`{"consumer_key":"ck","consumer_secret":"cs","shortcode":"174379"}`,
	); err != nil {
		t.Fatalf("seed M-Pesa provider: %v", err)
	}

	buyerID, err := store.CreateUser(t.Context(), db.User{
		Username: "refund-buyer", Email: "refund-buyer@example.com", PasswordHash: "hash", Role: domain.RoleUser,
	})
	if err != nil {
		t.Fatalf("create refund buyer: %v", err)
	}
	var orderID int
	if err := store.DB.QueryRowContext(t.Context(), `
		INSERT INTO orders
		    (user_id, status, partner_status, delivery_status, inventory_state, currency,
		     subtotal_cents, shipping_cents, tax_cents, total_cents, delivery_address)
		VALUES ($1, 'shipped', 'dispatched', 'shipped', 'shipped', 'KES', 10000, 0, 0, 10000, '1 Refund Road')
		RETURNING id`,
		buyerID,
	).Scan(&orderID); err != nil {
		t.Fatalf("create refund order: %v", err)
	}
	var paymentID int
	if err := store.DB.QueryRowContext(t.Context(), `
		INSERT INTO payments
		    (order_id, user_id, method, provider, status, currency, amount_cents, external_reference)
		VALUES ($1, $2, 'mpesa', 'mpesa', 'captured', 'KES', 10000, 'refund-payment')
		RETURNING id`,
		orderID, buyerID,
	).Scan(&paymentID); err != nil {
		t.Fatalf("create refund payment: %v", err)
	}
	var attemptID int
	if err := store.DB.QueryRowContext(t.Context(), `
		INSERT INTO payment_attempts (payment_id, status, request_reference, external_reference)
		VALUES ($1, 'completed', 'refund-request', 'MPESA-RCPT')
		RETURNING id`,
		paymentID,
	).Scan(&attemptID); err != nil {
		t.Fatalf("create refund attempt: %v", err)
	}
	var exceptionID int
	if err := store.DB.QueryRowContext(t.Context(), `
		INSERT INTO payment_exceptions
		    (payment_id, attempt_id, reason, status, provider, currency, amount_cents,
		     request_reference, receipt)
		VALUES ($1, $2, 'amount_mismatch', $3, 'mpesa', 'KES', 10000, 'refund-request', 'MPESA-RCPT')
		RETURNING id`,
		paymentID, attemptID, exceptionStatus,
	).Scan(&exceptionID); err != nil {
		t.Fatalf("create refund exception: %v", err)
	}
	stub.exceptionID = exceptionID
	return svc, store, exceptionID
}

var admin = &Actor{ID: 1, Role: domain.RoleAdmin}

func mpesaInput(enabled bool) ProviderInput {
	return ProviderInput{Enabled: enabled, Mode: "test", Values: map[string]string{
		"consumer_key": "ck", "consumer_secret": "cs-very-secret", "passkey": "pk", "shortcode": "174379",
		"transaction_type": "CustomerPayBillOnline",
	}}
}

func TestBuildRecordUsesEnabledMethods(t *testing.T) {
	svc, _ := newTestService(t)
	record, err := svc.BuildRecord(t.Context(), MethodCashOnDelivery, 4250, "USD")
	if err != nil || record.Provider != "manual_cash_on_delivery" || record.Status != db.PaymentStatusPending || record.Amount != 4250 {
		t.Fatalf("cash record = %+v, %v", record, err)
	}
	if _, err := svc.BuildRecord(t.Context(), "mpesa", 4250, "KES"); !errors.Is(err, ErrInvalidMethod) {
		t.Fatalf("disabled mpesa = %v, want ErrInvalidMethod", err)
	}
	if _, err := svc.BuildRecord(t.Context(), "wire_transfer", 20, "USD"); !errors.Is(err, ErrInvalidMethod) {
		t.Fatalf("unknown method = %v", err)
	}
}

func TestSaveProviderValidatesAndSealsSecrets(t *testing.T) {
	svc, store := newTestService(t)

	if err := svc.SaveProvider(t.Context(), &Actor{ID: 2, Role: domain.RoleStaff}, "mpesa", mpesaInput(true)); !errors.Is(err, ErrForbidden) {
		t.Fatalf("staff save = %v", err)
	}
	if err := svc.SaveProvider(t.Context(), admin, "mpesa", mpesaInput(true)); !errors.Is(err, ErrCurrencyMismatch) {
		t.Fatalf("mpesa with USD store = %v, want ErrCurrencyMismatch", err)
	}
	if _, err := svc.SavePricing(t.Context(), admin, PricingInput{Currency: "KES", ShippingFlat: "200", FreeShippingThreshold: "0", TaxRatePercent: "16"}); err != nil {
		t.Fatal(err)
	}
	incomplete := mpesaInput(true)
	delete(incomplete.Values, "passkey")
	if err := svc.SaveProvider(t.Context(), admin, "mpesa", incomplete); !errors.Is(err, ErrMissingFields) {
		t.Fatalf("missing passkey = %v", err)
	}
	if err := svc.SaveProvider(t.Context(), admin, "mpesa", mpesaInput(true)); err != nil {
		t.Fatal(err)
	}
	record, err := store.GetPaymentProviderConfig(t.Context(), "mpesa")
	if err != nil || record == nil || len(record.Secrets) == 0 || bytes.Contains(record.Secrets, []byte("cs-very-secret")) {
		t.Fatalf("secrets not sealed: %+v %v", record, err)
	}
	if record.Settings["shortcode"] != "174379" || record.Settings["consumer_secret"] != "" {
		t.Fatalf("settings = %v", record.Settings)
	}

	// Saving with blank secret fields keeps the stored secrets.
	keep := mpesaInput(true)
	for _, k := range []string{"consumer_key", "consumer_secret", "passkey"} {
		keep.Values[k] = ""
	}
	keep.Values["shortcode"] = "600000"
	if err := svc.SaveProvider(t.Context(), admin, "mpesa", keep); err != nil {
		t.Fatalf("save without re-entering secrets = %v", err)
	}
	views, err := svc.Providers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range views {
		if v.ID != "mpesa" {
			continue
		}
		if !v.Enabled || !v.Ready || !v.SupportsCurrency {
			t.Fatalf("mpesa view = %+v", v)
		}
		for _, f := range v.Fields {
			if f.Secret && (f.Value != "" || !f.IsSet) {
				t.Fatalf("secret field %s leaked or lost: %+v", f.Key, f)
			}
			if f.Key == "shortcode" && f.Value != "600000" {
				t.Fatalf("shortcode = %q", f.Value)
			}
		}
	}
	if !svc.IsSupportedMethod(t.Context(), "mpesa", "") || svc.IsSupportedMethod(t.Context(), "mpesa", "USD") {
		t.Fatal("mpesa support should follow the store currency")
	}

	// Switching currency away from KES is refused while M-Pesa is on.
	if _, err := svc.SavePricing(t.Context(), admin, PricingInput{Currency: "USD", ShippingFlat: "1", TaxRatePercent: "0"}); !errors.Is(err, ErrCurrencyMismatch) {
		t.Fatalf("currency switch with mpesa on = %v", err)
	}
}

func TestSaveProviderKeepsOneMethod(t *testing.T) {
	svc, _ := newTestService(t)
	if err := svc.SaveProvider(t.Context(), admin, "cash_on_delivery", ProviderInput{Enabled: false}); !errors.Is(err, ErrLastMethod) {
		t.Fatalf("disabling the only method = %v, want ErrLastMethod", err)
	}
}

func TestSaveProviderNeedsSecretsKey(t *testing.T) {
	svc, _ := newTestService(t)
	svc.box = nil
	if _, err := svc.SavePricing(t.Context(), admin, PricingInput{Currency: "NGN", ShippingFlat: "0", TaxRatePercent: "7.5"}); err != nil {
		t.Fatal(err)
	}
	err := svc.SaveProvider(t.Context(), admin, "paystack", ProviderInput{Enabled: true, Mode: "test", Values: map[string]string{"secret_key": "sk_test_x"}})
	if !errors.Is(err, ErrSecretsKeyMissing) {
		t.Fatalf("save without key = %v", err)
	}
	if err := svc.SaveProvider(t.Context(), admin, "paystack", ProviderInput{Enabled: true, Mode: "live", Values: map[string]string{"secret_key": "sk_test_x"}}); !errors.Is(err, ErrMissingFields) {
		t.Fatalf("live mode with a test key = %v", err)
	}
}

func TestSavePricingParsesInput(t *testing.T) {
	svc, _ := newTestService(t)
	saved, err := svc.SavePricing(t.Context(), admin, PricingInput{Currency: "kes", ShippingFlat: "250", FreeShippingThreshold: "5000", TaxRatePercent: "16.5"})
	if err != nil || saved.Currency != "KES" || saved.ShippingFlat != 25000 || saved.FreeShippingThreshold != 500000 || saved.TaxRateBP != 1650 {
		t.Fatalf("SavePricing = %+v, %v", saved, err)
	}
	for _, bad := range []PricingInput{
		{Currency: "XXX", ShippingFlat: "1", TaxRatePercent: "1"},
		{Currency: "USD", ShippingFlat: "-1", TaxRatePercent: "1"},
		{Currency: "USD", ShippingFlat: "1", TaxRatePercent: "101"},
	} {
		if _, err := svc.SavePricing(t.Context(), admin, bad); !errors.Is(err, ErrInvalidPricing) {
			t.Errorf("SavePricing(%+v) = %v, want ErrInvalidPricing", bad, err)
		}
	}
}

func TestValidateProductionPaymentReadiness(t *testing.T) {
	svc, _ := newTestService(t)
	if err := svc.ValidateProduction(t.Context(), ""); err != nil {
		t.Fatalf("cash only startup = %v", err)
	}
	if _, err := svc.SavePricing(t.Context(), admin, PricingInput{Currency: "NGN", ShippingFlat: "0", TaxRatePercent: "0"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveProvider(t.Context(), admin, "paystack", ProviderInput{
		Enabled: true, Mode: "test", Values: map[string]string{"secret_key": "sk_test_ready"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ValidateProduction(t.Context(), ""); !errors.Is(err, ErrNoPublicURL) {
		t.Fatalf("missing public URL = %v", err)
	}
	if err := svc.ValidateProduction(t.Context(), "https://shop.example"); err != nil {
		t.Fatalf("ready provider = %v", err)
	}
	svc.box = nil
	if err := svc.ValidateProduction(t.Context(), "https://shop.example"); !errors.Is(err, ErrSecretsKeyMissing) {
		t.Fatalf("missing secrets key = %v", err)
	}
	wrong, err := secret.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	svc.box = wrong
	if err := svc.ValidateProduction(t.Context(), "https://shop.example"); !errors.Is(err, secret.ErrCorrupted) {
		t.Fatalf("wrong secrets key = %v", err)
	}
}

func TestMpesaReversalClaimsBeforeCallingProvider(t *testing.T) {
	stub := &mpesaReversalStub{}
	svc, _, id := newMpesaRefundFixture(t, stub, "open")

	e, err := svc.RequestRefund(t.Context(), admin, id, "MPESA-RCPT")
	if err != nil {
		t.Fatalf("RequestRefund: %v", err)
	}
	if e == nil || e.Status != "pending" || e.RefundReference != "conv-1" {
		t.Fatalf("refund exception = %+v, want pending with conv-1", e)
	}

	stub.mu.Lock()
	defer stub.mu.Unlock()
	if stub.calls != 1 {
		t.Fatalf("CreateRefund calls = %d, want 1", stub.calls)
	}
	if len(stub.statusAtCall) != 1 || stub.statusAtCall[0] != "requested" {
		t.Fatalf("exception status during CreateRefund = %v, want [requested]", stub.statusAtCall)
	}
}

func TestMpesaReversalConcurrentRequestsCallProviderOnce(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	stub := &mpesaReversalStub{
		beforeResponse: func() {
			close(entered)
			<-release
		},
	}
	svc, _, id := newMpesaRefundFixture(t, stub, "open")

	first := make(chan error, 1)
	go func() {
		_, err := svc.RequestRefund(t.Context(), admin, id, "MPESA-RCPT")
		first <- err
	}()

	<-entered
	unclaimed, err := svc.RequestRefund(t.Context(), admin, id, "MPESA-RCPT")
	if err != nil {
		t.Fatalf("concurrent RequestRefund: %v", err)
	}
	if unclaimed == nil || unclaimed.Status != "requested" {
		t.Fatalf("concurrent refund exception = %+v, want the in-progress claim", unclaimed)
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatalf("first RequestRefund: %v", err)
	}

	stub.mu.Lock()
	defer stub.mu.Unlock()
	if stub.calls != 1 {
		t.Fatalf("CreateRefund calls = %d, want 1", stub.calls)
	}
}

func TestMpesaReversalFailureMarksReviewAndDoesNotRetry(t *testing.T) {
	stub := &mpesaReversalStub{responseBody: mpesaReversalFailureBody}
	svc, store, id := newMpesaRefundFixture(t, stub, "open")

	if _, err := svc.RequestRefund(t.Context(), admin, id, "MPESA-RCPT"); !errors.Is(err, payments.ErrProviderFailure) {
		t.Fatalf("RequestRefund error = %v, want ErrProviderFailure", err)
	}
	e, err := store.GetPaymentException(t.Context(), id)
	if err != nil {
		t.Fatalf("GetPaymentException: %v", err)
	}
	if e == nil || e.Status != "review" || e.LastError == "" {
		t.Fatalf("failed reversal exception = %+v, want review with error detail", e)
	}

	again, err := svc.RequestRefund(t.Context(), admin, id, "MPESA-RCPT")
	if err != nil {
		t.Fatalf("retry RequestRefund: %v", err)
	}
	if again == nil || again.Status != "review" {
		t.Fatalf("retry refund exception = %+v, want review", again)
	}

	stub.mu.Lock()
	defer stub.mu.Unlock()
	if stub.calls != 1 {
		t.Fatalf("CreateRefund calls after retry = %d, want 1", stub.calls)
	}
}
