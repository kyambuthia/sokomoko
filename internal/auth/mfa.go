package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"
)

const (
	mfaChallengeDuration   = 5 * time.Minute
	mfaChallengeVersion    = 1
	mfaChallengeTokenLimit = 2048
)

// mfaFallbackKey keeps development and test setups working when no service key
// is configured. Deployments should set AuthAbuseKey so challenges stay valid
// across processes and restarts.
var mfaFallbackKey = func() []byte {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic("generate MFA challenge fallback key: " + err.Error())
	}
	return key
}()

type mfaChallengeClaims struct {
	Version    int    `json:"v"`
	UserID     int    `json:"uid"`
	AbuseScope string `json:"scope"`
	ExpiresAt  int64  `json:"exp"`
}

// signMFAChallenge creates a short-lived, stateless proof that the password
// step succeeded for a user in an authentication scope.
func (s *Service) signMFAChallenge(userID int, abuseScope string) (string, error) {
	return s.signMFAChallengeAt(userID, abuseScope, time.Now())
}

func (s *Service) signMFAChallengeAt(userID int, abuseScope string, now time.Time) (string, error) {
	payload, err := json.Marshal(mfaChallengeClaims{
		Version:    mfaChallengeVersion,
		UserID:     userID,
		AbuseScope: abuseScope,
		ExpiresAt:  now.Add(mfaChallengeDuration).Unix(),
	})
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, s.mfaChallengeKey())
	_, _ = mac.Write([]byte(encoded))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// verifyMFAChallenge returns the user ID carried by a valid, unexpired token
// for the expected abuse scope.
func (s *Service) verifyMFAChallenge(token, abuseScope string) (int, bool) {
	return s.verifyMFAChallengeAt(token, abuseScope, time.Now())
}

func (s *Service) verifyMFAChallengeAt(token, abuseScope string, now time.Time) (int, bool) {
	token = strings.TrimSpace(token)
	if token == "" || len(token) > mfaChallengeTokenLimit {
		return 0, false
	}
	encoded, signature, ok := strings.Cut(token, ".")
	if !ok || encoded == "" || signature == "" || strings.Contains(signature, ".") {
		return 0, false
	}
	providedSignature, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil {
		return 0, false
	}
	mac := hmac.New(sha256.New, s.mfaChallengeKey())
	_, _ = mac.Write([]byte(encoded))
	if !hmac.Equal(providedSignature, mac.Sum(nil)) {
		return 0, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return 0, false
	}
	var claims mfaChallengeClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return 0, false
	}
	if claims.Version != mfaChallengeVersion || claims.UserID <= 0 ||
		claims.AbuseScope != abuseScope || claims.ExpiresAt <= now.Unix() {
		return 0, false
	}
	return claims.UserID, true
}

func (s *Service) mfaChallengeKey() []byte {
	if len(s.abuseKey) == 0 {
		return mfaFallbackKey
	}
	mac := hmac.New(sha256.New, s.abuseKey)
	_, _ = mac.Write([]byte("sokomoko:auth-mfa-challenge:v1\x00"))
	return mac.Sum(nil)
}
