package db

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestEmailVerificationLifecycle(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	userID := mustCreateUser(t, s, RoleUser)

	user, err := s.GetUserByID(ctx, userID)
	if err != nil || user == nil {
		t.Fatalf("GetUserByID: user=%v err=%v", user, err)
	}
	if user.EmailVerifiedAt.Valid || user.PendingEmail.Valid {
		t.Fatalf("new user verification fields = %+v", user)
	}

	tokenHash := hashOpaqueToken("verify-new-email")
	expiresAt := time.Now().Add(time.Hour)
	if err := s.CreateEmailVerificationToken(ctx, userID, "New@Example.com", tokenHash, expiresAt, true); err != nil {
		t.Fatalf("CreateEmailVerificationToken: %v", err)
	}
	user, err = s.GetUserByID(ctx, userID)
	if err != nil || !user.PendingEmail.Valid || user.PendingEmail.String != "new@example.com" {
		t.Fatalf("pending email = %+v, err=%v", user, err)
	}

	consumedUserID, verifiedEmail, err := s.ConsumeEmailVerificationToken(ctx, tokenHash, time.Now())
	if err != nil || consumedUserID != userID || verifiedEmail != "new@example.com" {
		t.Fatalf("ConsumeEmailVerificationToken = (%d, %q, %v)", consumedUserID, verifiedEmail, err)
	}
	user, err = s.GetUserByID(ctx, userID)
	if err != nil || user.Email != "new@example.com" || !user.EmailVerifiedAt.Valid || user.PendingEmail.Valid {
		t.Fatalf("verified user = %+v, err=%v", user, err)
	}

	if againUserID, againEmail, err := s.ConsumeEmailVerificationToken(ctx, tokenHash, time.Now()); err != nil || againUserID != 0 || againEmail != "" {
		t.Fatalf("second consume = (%d, %q, %v), want zero values", againUserID, againEmail, err)
	}

	// A duplicate token hash is a unique constraint violation.
	if err := s.CreateEmailVerificationToken(ctx, userID, "new@example.com", tokenHash, expiresAt, false); !errors.Is(err, ErrUniqueConstraint) {
		t.Fatalf("duplicate token error = %v, want ErrUniqueConstraint", err)
	}

	expiredHash := hashOpaqueToken("verify-expired")
	if err := s.CreateEmailVerificationToken(ctx, userID, "expired@example.com", expiredHash, time.Now().Add(-time.Minute), false); err != nil {
		t.Fatalf("create expired token: %v", err)
	}
	if expiredUserID, expiredEmail, err := s.ConsumeEmailVerificationToken(ctx, expiredHash, time.Now()); err != nil || expiredUserID != 0 || expiredEmail != "" {
		t.Fatalf("expired consume = (%d, %q, %v), want zero values", expiredUserID, expiredEmail, err)
	}
}

func TestUpdateUserEmailChangeClearsVerification(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	userID := mustCreateUser(t, s, RoleUser)

	user, err := s.GetUserByID(ctx, userID)
	if err != nil || user == nil {
		t.Fatalf("GetUserByID: user=%v err=%v", user, err)
	}

	// Verify the current address so email_verified_at is set.
	verifyHash := hashOpaqueToken("verify-current-email")
	if err := s.CreateEmailVerificationToken(ctx, userID, user.Email, verifyHash, time.Now().Add(time.Hour), false); err != nil {
		t.Fatalf("CreateEmailVerificationToken current: %v", err)
	}
	if _, _, err := s.ConsumeEmailVerificationToken(ctx, verifyHash, time.Now()); err != nil {
		t.Fatalf("ConsumeEmailVerificationToken current: %v", err)
	}
	// Queue an email change so pending_email is set.
	pendingHash := hashOpaqueToken("verify-pending-email")
	if err := s.CreateEmailVerificationToken(ctx, userID, "pending@example.com", pendingHash, time.Now().Add(time.Hour), true); err != nil {
		t.Fatalf("CreateEmailVerificationToken pending: %v", err)
	}

	user, err = s.GetUserByID(ctx, userID)
	if err != nil || user == nil {
		t.Fatalf("GetUserByID after verification: user=%v err=%v", user, err)
	}
	if !user.EmailVerifiedAt.Valid || !user.PendingEmail.Valid {
		t.Fatalf("setup verification fields = %+v", user)
	}

	// A case-only address change must preserve verified status and pending email.
	user.Email = strings.ToUpper(user.Email)
	if err := s.UpdateUser(ctx, *user); err != nil {
		t.Fatalf("UpdateUser case-only: %v", err)
	}
	user, err = s.GetUserByID(ctx, userID)
	if err != nil || user == nil {
		t.Fatalf("GetUserByID after case-only update: user=%v err=%v", user, err)
	}
	if !user.EmailVerifiedAt.Valid || !user.PendingEmail.Valid {
		t.Fatalf("case-only email change cleared verification fields: %+v", user)
	}

	// A real address change must clear verified status and any pending change.
	user.Email = "changed@example.com"
	if err := s.UpdateUser(ctx, *user); err != nil {
		t.Fatalf("UpdateUser changed email: %v", err)
	}
	user, err = s.GetUserByID(ctx, userID)
	if err != nil || user == nil {
		t.Fatalf("GetUserByID after change: user=%v err=%v", user, err)
	}
	if user.Email != "changed@example.com" {
		t.Fatalf("email = %q, want changed@example.com", user.Email)
	}
	if user.EmailVerifiedAt.Valid {
		t.Fatalf("email_verified_at = %v, want NULL after email change", user.EmailVerifiedAt)
	}
	if user.PendingEmail.Valid {
		t.Fatalf("pending_email = %v, want NULL after email change", user.PendingEmail)
	}
}

func TestConsumeEmailVerificationTokenForUserRejectsOtherUser(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	userID := mustCreateUser(t, s, RoleUser)
	otherUserID := mustCreateUser(t, s, RoleUser)

	tokenHash := hashOpaqueToken("cross-account-token")
	if err := s.CreateEmailVerificationToken(ctx, userID, "cross@example.com", tokenHash, time.Now().Add(time.Hour), true); err != nil {
		t.Fatalf("CreateEmailVerificationToken: %v", err)
	}

	// Another account must not be able to consume the token.
	if gotUserID, gotEmail, err := s.ConsumeEmailVerificationTokenForUser(ctx, otherUserID, tokenHash, time.Now()); err != nil || gotUserID != 0 || gotEmail != "" {
		t.Fatalf("cross-user consume = (%d, %q, %v), want zero values", gotUserID, gotEmail, err)
	}

	// The mismatch did not consume it, so the owning account can still use it.
	if gotUserID, gotEmail, err := s.ConsumeEmailVerificationTokenForUser(ctx, userID, tokenHash, time.Now()); err != nil || gotUserID != userID || gotEmail != "cross@example.com" {
		t.Fatalf("owner consume = (%d, %q, %v), want (%d, cross@example.com)", gotUserID, gotEmail, err, userID)
	}
}

func TestTOTPEnrollmentReplayProtectionAndDisable(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	userID := mustCreateUser(t, s, RoleUser)

	secret, enabled, lastStep, err := s.GetUserTOTP(ctx, userID)
	if err != nil || secret != "" || enabled || lastStep != -1 {
		t.Fatalf("initial GetUserTOTP = (%q, %v, %d, %v)", secret, enabled, lastStep, err)
	}

	if err := s.SetUserTOTP(ctx, userID, "JBSWY3DPEHPK3PXP", false); err != nil {
		t.Fatalf("SetUserTOTP pending: %v", err)
	}
	secret, enabled, lastStep, err = s.GetUserTOTP(ctx, userID)
	if err != nil || secret != "JBSWY3DPEHPK3PXP" || enabled || lastStep != -1 {
		t.Fatalf("pending GetUserTOTP = (%q, %v, %d, %v)", secret, enabled, lastStep, err)
	}

	if err := s.SetUserTOTP(ctx, userID, "JBSWY3DPEHPK3PXP", true); err != nil {
		t.Fatalf("SetUserTOTP enabled: %v", err)
	}
	_, enabled, _, err = s.GetUserTOTP(ctx, userID)
	if err != nil || !enabled {
		t.Fatalf("enabled GetUserTOTP = enabled=%v err=%v", enabled, err)
	}

	if advanced, err := s.AdvanceTOTPStep(ctx, userID, 10); err != nil || !advanced {
		t.Fatalf("AdvanceTOTPStep(10) = %v, %v", advanced, err)
	}
	if advanced, err := s.AdvanceTOTPStep(ctx, userID, 10); err != nil || advanced {
		t.Fatalf("replayed AdvanceTOTPStep(10) = %v, %v", advanced, err)
	}
	if advanced, err := s.AdvanceTOTPStep(ctx, userID, 11); err != nil || !advanced {
		t.Fatalf("AdvanceTOTPStep(11) = %v, %v", advanced, err)
	}
	_, _, lastStep, err = s.GetUserTOTP(ctx, userID)
	if err != nil || lastStep != 11 {
		t.Fatalf("last step = %d, err=%v", lastStep, err)
	}

	if err := s.DisableUserTOTP(ctx, userID); err != nil {
		t.Fatalf("DisableUserTOTP: %v", err)
	}
	secret, enabled, lastStep, err = s.GetUserTOTP(ctx, userID)
	if err != nil || secret != "" || enabled || lastStep != -1 {
		t.Fatalf("disabled GetUserTOTP = (%q, %v, %d, %v)", secret, enabled, lastStep, err)
	}
	if advanced, err := s.AdvanceTOTPStep(ctx, userID, 12); err != nil || advanced {
		t.Fatalf("AdvanceTOTPStep after disable = %v, %v", advanced, err)
	}
}

func TestEnableUserTOTPWithRecoveryCodes(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	userID := mustCreateUser(t, s, RoleUser)

	hashes := []string{"hash-one", "hash-two"}
	if err := s.EnableUserTOTPWithRecoveryCodes(ctx, userID, "JBSWY3DPEHPK3PXP", hashes); err != nil {
		t.Fatalf("EnableUserTOTPWithRecoveryCodes: %v", err)
	}
	secret, enabled, _, err := s.GetUserTOTP(ctx, userID)
	if err != nil || secret != "JBSWY3DPEHPK3PXP" || !enabled {
		t.Fatalf("GetUserTOTP = (%q, %v, %v), want enabled secret", secret, enabled, err)
	}
	var count int
	if err := s.DB.QueryRow("SELECT count(*) FROM user_recovery_codes WHERE user_id = $1", userID).Scan(&count); err != nil {
		t.Fatalf("count recovery codes: %v", err)
	}
	if count != len(hashes) {
		t.Fatalf("recovery code count = %d, want %d", count, len(hashes))
	}
}

func TestRecoveryCodesAreSingleUseAndReplaced(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	userID := mustCreateUser(t, s, RoleUser)
	otherUserID := mustCreateUser(t, s, RoleUser)

	if err := s.ReplaceRecoveryCodes(ctx, userID, []string{"code-a", "code-b"}); err != nil {
		t.Fatalf("ReplaceRecoveryCodes: %v", err)
	}
	if ok, err := s.ConsumeRecoveryCode(ctx, userID, "code-a"); err != nil || !ok {
		t.Fatalf("ConsumeRecoveryCode(code-a) = %v, %v", ok, err)
	}
	if ok, err := s.ConsumeRecoveryCode(ctx, userID, "code-a"); err != nil || ok {
		t.Fatalf("reused ConsumeRecoveryCode(code-a) = %v, %v", ok, err)
	}
	if ok, err := s.ConsumeRecoveryCode(ctx, otherUserID, "code-b"); err != nil || ok {
		t.Fatalf("other user ConsumeRecoveryCode(code-b) = %v, %v", ok, err)
	}
	if ok, err := s.ConsumeRecoveryCode(ctx, userID, "code-b"); err != nil || !ok {
		t.Fatalf("ConsumeRecoveryCode(code-b) = %v, %v", ok, err)
	}

	if err := s.ReplaceRecoveryCodes(ctx, userID, []string{"code-c"}); err != nil {
		t.Fatalf("ReplaceRecoveryCodes second: %v", err)
	}
	if ok, err := s.ConsumeRecoveryCode(ctx, userID, "code-b"); err != nil || ok {
		t.Fatalf("replaced ConsumeRecoveryCode(code-b) = %v, %v", ok, err)
	}
	if ok, err := s.ConsumeRecoveryCode(ctx, userID, "code-c"); err != nil || !ok {
		t.Fatalf("ConsumeRecoveryCode(code-c) = %v, %v", ok, err)
	}
}
