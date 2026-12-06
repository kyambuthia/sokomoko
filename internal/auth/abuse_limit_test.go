package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNewAuthAbuseLimiter_DisabledWhenNotConfigured(t *testing.T) {
	if limiter := newAuthAbuseLimiter(0, time.Second, 10*time.Second); limiter != nil {
		t.Fatal("expected nil limiter when max failures is disabled")
	}
	if limiter := newAuthAbuseLimiter(3, 0, 10*time.Second); limiter != nil {
		t.Fatal("expected nil limiter when base backoff is invalid")
	}
	if limiter := newAuthAbuseLimiter(3, time.Second, 0); limiter != nil {
		t.Fatal("expected nil limiter when max backoff is invalid")
	}
}

func TestAuthAbuseLimiter_ExponentialBackoffAndReset(t *testing.T) {
	limiter := newAuthAbuseLimiter(2, time.Second, 4*time.Second)
	if limiter == nil {
		t.Fatal("expected limiter")
	}

	key := "scope|127.0.0.1|identifier"
	now := time.Unix(100, 0)

	limiter.RecordFailure(key, now)
	locked, _ := limiter.IsLocked(key, now)
	if locked {
		t.Fatal("expected first failure not to lock")
	}

	limiter.RecordFailure(key, now)
	locked, retry := limiter.IsLocked(key, now)
	if !locked {
		t.Fatal("expected lock at threshold")
	}
	if retry < time.Second || retry > time.Second+50*time.Millisecond {
		t.Fatalf("retry=%v want close to 1s", retry)
	}

	next := now.Add(time.Second + 10*time.Millisecond)
	limiter.RecordFailure(key, next)
	locked, retry = limiter.IsLocked(key, next)
	if !locked {
		t.Fatal("expected lock after subsequent failure")
	}
	if retry < 2*time.Second || retry > 2*time.Second+50*time.Millisecond {
		t.Fatalf("retry=%v want close to 2s", retry)
	}

	third := next.Add(2*time.Second + 10*time.Millisecond)
	limiter.RecordFailure(key, third)
	locked, retry = limiter.IsLocked(key, third)
	if !locked {
		t.Fatal("expected lock after another failure")
	}
	if retry < 4*time.Second || retry > 4*time.Second+50*time.Millisecond {
		t.Fatalf("retry=%v want close to 4s", retry)
	}

	limiter.RecordSuccess(key)
	locked, _ = limiter.IsLocked(key, third)
	if locked {
		t.Fatal("expected success to clear lock")
	}
}

func TestAuthAbuseLimiter_SaturatedMapFailsClosed(t *testing.T) {
	limiter := newAuthAbuseLimiter(1, time.Minute, 5*time.Minute)
	if limiter == nil {
		t.Fatal("expected limiter")
	}

	now := time.Unix(1000, 0)
	for i := 0; i < maxAuthAbuseEntries; i++ {
		limiter.observeLock(string(rune('a'+i%26))+":"+time.Duration(i).String(), time.Minute, now)
	}
	if len(limiter.entries) != maxAuthAbuseEntries {
		t.Fatalf("entries=%d, want %d", len(limiter.entries), maxAuthAbuseEntries)
	}

	locked, retryAfter := limiter.IsLocked("brand-new-untracked-key", now)
	if !locked {
		t.Fatal("expected saturated limiter to fail closed for untracked key")
	}
	if retryAfter <= 0 {
		t.Fatalf("retryAfter=%v, want > 0", retryAfter)
	}

	afterExpiry := now.Add(time.Minute + time.Second)
	locked, _ = limiter.IsLocked("brand-new-untracked-key", afterExpiry)
	if locked {
		t.Fatal("expected untracked key to be allowed after expired entry is evicted")
	}
}

func TestPasswordVerificationAbuseHelpersLockAndClear(t *testing.T) {
	svc := NewService(nil, Config{
		AuthAbuseMaxFailures: 2,
		AuthAbuseBackoffBase: time.Minute,
		AuthAbuseBackoffMax:  time.Minute,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/me/mfa/totp/disable", nil)

	rec := httptest.NewRecorder()
	locked, generation := svc.CheckPasswordVerificationLock(rec, req, "mfa:password", 7)
	if locked {
		t.Fatal("expected unlocked before failures")
	}

	svc.RecordPasswordVerificationFailure(req, "mfa:password", 7, generation)
	svc.RecordPasswordVerificationFailure(req, "mfa:password", 7, generation)

	rec = httptest.NewRecorder()
	locked, _ = svc.CheckPasswordVerificationLock(rec, req, "mfa:password", 7)
	if !locked {
		t.Fatal("expected locked after repeated failures")
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header when locked")
	}

	svc.ClearPasswordVerificationFailures(req, "mfa:password", 7)
	rec = httptest.NewRecorder()
	locked, _ = svc.CheckPasswordVerificationLock(rec, req, "mfa:password", 7)
	if locked {
		t.Fatal("expected success to clear the lock")
	}
}
