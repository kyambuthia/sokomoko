package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	totpSecretBytes   = 20
	totpPeriodSeconds = 30
	totpDigits        = 6

	recoveryCodeAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	recoveryCodeChars    = 8
)

var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateTOTPSecret returns a random 20-byte TOTP secret encoded as unpadded
// base32, which is the shared-key size recommended by RFC 4226.
func GenerateTOTPSecret() (string, error) {
	secret := make([]byte, totpSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", err
	}
	return totpEncoding.EncodeToString(secret), nil
}

// TOTPKeyURI returns an otpauth:// URI for provisioning the secret into an
// authenticator app.
func TOTPKeyURI(issuer, accountName, secret string) string {
	return "otpauth://totp/" +
		url.PathEscape(issuer) + ":" + url.PathEscape(accountName) +
		"?secret=" + url.QueryEscape(secret) +
		"&issuer=" + url.QueryEscape(issuer) +
		"&algorithm=SHA1" +
		"&digits=" + fmt.Sprint(totpDigits) +
		"&period=" + fmt.Sprint(totpPeriodSeconds)
}

// GenerateTOTPCode returns the six-digit TOTP code for secret at at.
func GenerateTOTPCode(secret string, at time.Time) (string, error) {
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		return "", err
	}
	return hotpCode(key, uint64(at.Unix()/totpPeriodSeconds)), nil
}

// VerifyTOTPCode checks code against the TOTP steps around now. It returns the
// matched step and true when the code is valid and its step is newer than
// lastStep. TOTP codes are accepted with one step (30 seconds) of clock skew.
func VerifyTOTPCode(secret, code string, now time.Time, lastStep int64) (int64, bool) {
	normalizedCode, ok := normalizeTOTPCode(code)
	if !ok {
		return 0, false
	}
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		return 0, false
	}

	currentStep := now.Unix() / totpPeriodSeconds
	for _, offset := range []int64{-1, 0, 1} {
		step := currentStep + offset
		if step < 0 || step <= lastStep {
			continue
		}
		if hmac.Equal([]byte(hotpCode(key, uint64(step))), []byte(normalizedCode)) {
			return step, true
		}
	}
	return 0, false
}

// GenerateRecoveryCodes returns count plain recovery codes and their SHA-256
// hashes. Each plain code has the form XXXX-XXXX and uses uppercase letters
// and digits.
func GenerateRecoveryCodes(count int) (plain []string, hashes []string, err error) {
	if count <= 0 {
		return nil, nil, fmt.Errorf("recovery code count must be positive")
	}

	plain = make([]string, count)
	hashes = make([]string, count)
	for i := 0; i < count; i++ {
		code, err := generateRecoveryCode()
		if err != nil {
			return nil, nil, err
		}
		plain[i] = code
		hashes[i] = HashRecoveryCode(code)
	}
	return plain, hashes, nil
}

// HashRecoveryCode normalizes a recovery code and returns its SHA-256 hash as
// lowercase hex. Normalization trims surrounding space, ignores hyphens and
// spaces, and uppercases the remaining characters.
func HashRecoveryCode(code string) string {
	normalized := strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(code))
	normalized = strings.ToUpper(normalized)
	hash := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(hash[:])
}

func decodeTOTPSecret(secret string) ([]byte, error) {
	normalized := strings.TrimRight(strings.ToUpper(strings.TrimSpace(secret)), "=")
	if normalized == "" {
		return nil, fmt.Errorf("TOTP secret is empty")
	}
	key, err := totpEncoding.DecodeString(normalized)
	if err != nil {
		return nil, fmt.Errorf("invalid TOTP secret: %w", err)
	}
	if len(key) == 0 {
		return nil, fmt.Errorf("TOTP secret is empty")
	}
	return key, nil
}

func normalizeTOTPCode(code string) (string, bool) {
	normalized := strings.NewReplacer(" ", "", "-", "").Replace(code)
	if len(normalized) != totpDigits {
		return "", false
	}
	for i := 0; i < len(normalized); i++ {
		if normalized[i] < '0' || normalized[i] > '9' {
			return "", false
		}
	}
	return normalized, true
}

func hotpCode(key []byte, counter uint64) string {
	var counterBytes [8]byte
	binary.BigEndian.PutUint64(counterBytes[:], counter)

	mac := hmac.New(sha1.New, key)
	mac.Write(counterBytes[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	value := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	return fmt.Sprintf("%0*d", totpDigits, value%1_000_000)
}

func generateRecoveryCode() (string, error) {
	chars := make([]byte, recoveryCodeChars)
	random := make([]byte, recoveryCodeChars*2)
	limit := 256 - (256 % len(recoveryCodeAlphabet))

	for written := 0; written < len(chars); {
		if _, err := rand.Read(random); err != nil {
			return "", err
		}
		for _, b := range random {
			if int(b) >= limit {
				continue
			}
			chars[written] = recoveryCodeAlphabet[int(b)%len(recoveryCodeAlphabet)]
			written++
			if written == len(chars) {
				break
			}
		}
	}

	return string(chars[:4]) + "-" + string(chars[4:]), nil
}
