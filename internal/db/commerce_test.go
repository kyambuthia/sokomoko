package db

import (
	"errors"
	"testing"
)

func TestSavePaymentProviderConfigAllowsProvidersForAllCurrencies(t *testing.T) {
	s := newTestStore(t)
	adminID := mustCreateUser(t, s, RoleAdmin)

	err := s.SavePaymentProviderConfigForActor(t.Context(), adminID, PaymentProviderConfig{
		Provider: "cash_on_delivery",
		Enabled:  true,
		Mode:     "live",
	}, nil)
	if err != nil {
		t.Fatalf("save all-currency provider = %v, want nil", err)
	}

	err = s.SavePaymentProviderConfigForActor(t.Context(), adminID, PaymentProviderConfig{
		Provider: "mpesa",
		Enabled:  true,
		Mode:     "test",
	}, []string{"KES"})
	if !errors.Is(err, ErrPaymentProviderCurrencyMismatch) {
		t.Fatalf("save currency-restricted provider with mismatched store currency = %v, want ErrPaymentProviderCurrencyMismatch", err)
	}
}
