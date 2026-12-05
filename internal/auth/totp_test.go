package auth

import (
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"regexp"
	"strings"
	"testing"
	"time"
)

const rfcTOTPSecret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

func TestGenerateTOTPSecret(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 20; i++ {
		secret, err := GenerateTOTPSecret()
		if err != nil {
			t.Fatalf("GenerateTOTPSecret() error = %v", err)
		}
		if len(secret) != 32 {
			t.Fatalf("GenerateTOTPSecret() length = %d, want 32", len(secret))
		}
		if strings.Contains(secret, "=") {
			t.Fatalf("GenerateTOTPSecret() = %q, want no padding", secret)
		}
		if secret != strings.ToUpper(secret) {
			t.Fatalf("GenerateTOTPSecret() = %q, want uppercase base32", secret)
		}
		decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
		if err != nil {
			t.Fatalf("GenerateTOTPSecret() returned invalid base32 %q: %v", secret, err)
		}
		if len(decoded) != 20 {
			t.Fatalf("GenerateTOTPSecret() decoded %d bytes, want 20", len(decoded))
		}
		if seen[secret] {
			t.Fatalf("GenerateTOTPSecret() repeated secret %q", secret)
		}
		seen[secret] = true
	}
}

func TestTOTPKeyURI(t *testing.T) {
	got := TOTPKeyURI("Sokomoko", "alice@example.com", rfcTOTPSecret)
	want := "otpauth://totp/Sokomoko:alice@example.com?secret=" + rfcTOTPSecret +
		"&issuer=Sokomoko&algorithm=SHA1&digits=6&period=30"
	if got != want {
		t.Fatalf("TOTPKeyURI() = %q, want %q", got, want)
	}

	got = TOTPKeyURI("Acme Co/Dev", "alice+totp@example.com", "ABC=+/")
	want = "otpauth://totp/Acme%20Co%2FDev:alice+totp@example.com" +
		"?secret=ABC%3D%2B%2F&issuer=Acme+Co%2FDev&algorithm=SHA1&digits=6&period=30"
	if got != want {
		t.Fatalf("TOTPKeyURI() with escaped values = %q, want %q", got, want)
	}
}

func TestGenerateTOTPCodeRFC6238Vectors(t *testing.T) {
	tests := []struct {
		unix int64
		want string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	}
	for _, tt := range tests {
		got, err := GenerateTOTPCode(rfcTOTPSecret, time.Unix(tt.unix, 0))
		if err != nil {
			t.Fatalf("GenerateTOTPCode(%d) error = %v", tt.unix, err)
		}
		if got != tt.want {
			t.Errorf("GenerateTOTPCode(%d) = %q, want %q", tt.unix, got, tt.want)
		}
		if len(got) != 6 {
			t.Errorf("GenerateTOTPCode(%d) = %q, want six digits", tt.unix, got)
		}
	}
}

func TestGenerateTOTPCodeNormalizesSecret(t *testing.T) {
	at := time.Unix(1_700_000_000, 0)
	want, err := GenerateTOTPCode(rfcTOTPSecret, at)
	if err != nil {
		t.Fatalf("GenerateTOTPCode() error = %v", err)
	}
	variants := []string{
		" " + strings.ToLower(rfcTOTPSecret) + " ",
		rfcTOTPSecret + "====",
		"\t" + strings.ToLower(rfcTOTPSecret) + "=\n",
	}
	for _, secret := range variants {
		got, err := GenerateTOTPCode(secret, at)
		if err != nil {
			t.Errorf("GenerateTOTPCode(%q) error = %v", secret, err)
			continue
		}
		if got != want {
			t.Errorf("GenerateTOTPCode(%q) = %q, want %q", secret, got, want)
		}
	}
}

func TestGenerateTOTPCodeRejectsInvalidSecrets(t *testing.T) {
	tests := []string{"", "   ", "====", "not valid base32!", "MZXW6Y"}
	for _, secret := range tests {
		if _, err := GenerateTOTPCode(secret, time.Now()); err == nil {
			t.Errorf("GenerateTOTPCode(%q) error = nil, want error", secret)
		}
	}
}

func TestVerifyTOTPCode(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	step := now.Unix() / 30
	code, err := GenerateTOTPCode(rfcTOTPSecret, now)
	if err != nil {
		t.Fatalf("GenerateTOTPCode() error = %v", err)
	}

	gotStep, ok := VerifyTOTPCode(rfcTOTPSecret, code, now, -1)
	if !ok {
		t.Fatal("VerifyTOTPCode() = false, want true")
	}
	if gotStep != step {
		t.Fatalf("VerifyTOTPCode() step = %d, want %d", gotStep, step)
	}

	normalized := code[:3] + "-" + code[3:]
	if _, ok := VerifyTOTPCode(rfcTOTPSecret, normalized, now, -1); !ok {
		t.Error("VerifyTOTPCode() rejected a hyphenated code")
	}
	if _, ok := VerifyTOTPCode(rfcTOTPSecret, " "+code[:3]+" "+code[3:]+" ", now, -1); !ok {
		t.Error("VerifyTOTPCode() rejected a space-separated code")
	}
	if _, ok := VerifyTOTPCode(" "+strings.ToLower(rfcTOTPSecret)+"====", code, now, -1); !ok {
		t.Error("VerifyTOTPCode() rejected a padded, lowercase secret")
	}
}

func TestVerifyTOTPCodeSkew(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	currentStep := now.Unix() / 30

	tests := []struct {
		name     string
		codeAt   time.Time
		wantStep int64
	}{
		{"previous step", now.Add(-30 * time.Second), currentStep - 1},
		{"current step", now, currentStep},
		{"next step", now.Add(30 * time.Second), currentStep + 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, err := GenerateTOTPCode(rfcTOTPSecret, tt.codeAt)
			if err != nil {
				t.Fatalf("GenerateTOTPCode() error = %v", err)
			}
			step, ok := VerifyTOTPCode(rfcTOTPSecret, code, now, -1)
			if !ok {
				t.Fatal("VerifyTOTPCode() = false, want true")
			}
			if step != tt.wantStep {
				t.Fatalf("VerifyTOTPCode() step = %d, want %d", step, tt.wantStep)
			}
		})
	}

	for _, delta := range []time.Duration{-60 * time.Second, 60 * time.Second} {
		code, err := GenerateTOTPCode(rfcTOTPSecret, now.Add(delta))
		if err != nil {
			t.Fatalf("GenerateTOTPCode() error = %v", err)
		}
		if _, ok := VerifyTOTPCode(rfcTOTPSecret, code, now, -1); ok {
			t.Errorf("VerifyTOTPCode() accepted code from %v, want rejected", delta)
		}
	}
}

func TestVerifyTOTPCodeRejectsReplay(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	step := now.Unix() / 30
	code, err := GenerateTOTPCode(rfcTOTPSecret, now)
	if err != nil {
		t.Fatalf("GenerateTOTPCode() error = %v", err)
	}

	matched, ok := VerifyTOTPCode(rfcTOTPSecret, code, now, -1)
	if !ok {
		t.Fatal("VerifyTOTPCode() = false, want true")
	}
	if _, ok := VerifyTOTPCode(rfcTOTPSecret, code, now, matched); ok {
		t.Error("VerifyTOTPCode() accepted a replayed step equal to lastStep")
	}
	if _, ok := VerifyTOTPCode(rfcTOTPSecret, code, now, matched-1); !ok {
		t.Error("VerifyTOTPCode() rejected a step newer than lastStep")
	}
	if _, ok := VerifyTOTPCode(rfcTOTPSecret, code, now, step+5); ok {
		t.Error("VerifyTOTPCode() accepted a step older than lastStep")
	}

	// The code still matches the previous step when verification happens one
	// step later, but its step is not newer than lastStep, so it is a replay.
	later := now.Add(30 * time.Second)
	if _, ok := VerifyTOTPCode(rfcTOTPSecret, code, later, step); ok {
		t.Error("VerifyTOTPCode() accepted a code whose matched step is lastStep")
	}
}

func TestVerifyTOTPCodeRejectsInvalidInput(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	code, err := GenerateTOTPCode(rfcTOTPSecret, now)
	if err != nil {
		t.Fatalf("GenerateTOTPCode() error = %v", err)
	}

	invalidCodes := []string{
		"",
		"12345",
		"1234567",
		"abcdef",
		"12 345",
		"12-34-5",
		"１２３４５６",
		code + "0",
	}
	for _, invalid := range invalidCodes {
		if _, ok := VerifyTOTPCode(rfcTOTPSecret, invalid, now, -1); ok {
			t.Errorf("VerifyTOTPCode() accepted invalid code %q", invalid)
		}
	}

	invalidSecrets := []string{"", "   ", "====", "not valid base32!"}
	for _, secret := range invalidSecrets {
		if _, ok := VerifyTOTPCode(secret, code, now, -1); ok {
			t.Errorf("VerifyTOTPCode(%q) accepted a code with an invalid secret", secret)
		}
	}

	wrongCode := "000000"
	if wrongCode == code {
		wrongCode = "111111"
	}
	if _, ok := VerifyTOTPCode(rfcTOTPSecret, wrongCode, now, -1); ok {
		t.Errorf("VerifyTOTPCode() accepted wrong code %q", wrongCode)
	}
}

func TestGenerateRecoveryCodes(t *testing.T) {
	plain, hashes, err := GenerateRecoveryCodes(10)
	if err != nil {
		t.Fatalf("GenerateRecoveryCodes() error = %v", err)
	}
	if len(plain) != 10 || len(hashes) != 10 {
		t.Fatalf("GenerateRecoveryCodes() returned %d plain and %d hashes, want 10 each", len(plain), len(hashes))
	}

	format := regexp.MustCompile(`^[A-Z0-9]{4}-[A-Z0-9]{4}$`)
	hashFormat := regexp.MustCompile(`^[0-9a-f]{64}$`)
	seenPlain := make(map[string]bool)
	seenHashes := make(map[string]bool)
	for i := range plain {
		if !format.MatchString(plain[i]) {
			t.Errorf("recovery code %q does not match XXXX-XXXX", plain[i])
		}
		if seenPlain[plain[i]] {
			t.Errorf("recovery code %q was generated twice", plain[i])
		}
		seenPlain[plain[i]] = true

		if !hashFormat.MatchString(hashes[i]) {
			t.Errorf("recovery hash %q is not 64 lowercase hex characters", hashes[i])
		}
		if seenHashes[hashes[i]] {
			t.Errorf("recovery hash %q was generated twice", hashes[i])
		}
		seenHashes[hashes[i]] = true

		if hashes[i] != HashRecoveryCode(plain[i]) {
			t.Errorf("HashRecoveryCode(%q) = %q, want %q", plain[i], HashRecoveryCode(plain[i]), hashes[i])
		}
		if hashes[i] == plain[i] {
			t.Errorf("recovery hash equals plain code %q", plain[i])
		}
	}
}

func TestGenerateRecoveryCodesRejectsInvalidCount(t *testing.T) {
	for _, count := range []int{0, -1} {
		plain, hashes, err := GenerateRecoveryCodes(count)
		if err == nil {
			t.Errorf("GenerateRecoveryCodes(%d) error = nil, want error", count)
		}
		if plain != nil || hashes != nil {
			t.Errorf("GenerateRecoveryCodes(%d) returned data on error", count)
		}
	}
}

func TestHashRecoveryCodeNormalizesInput(t *testing.T) {
	sum := sha256.Sum256([]byte("ABCDEF12"))
	want := hex.EncodeToString(sum[:])

	inputs := []string{
		"ABCD-EF12",
		"abcd-ef12",
		" ABCD EF12 ",
		"\tabcd-ef12\n",
	}
	for _, input := range inputs {
		if got := HashRecoveryCode(input); got != want {
			t.Errorf("HashRecoveryCode(%q) = %q, want %q", input, got, want)
		}
	}

	if HashRecoveryCode("ABCD-EF12") == HashRecoveryCode("ABCD-EF13") {
		t.Error("HashRecoveryCode() returned the same hash for different codes")
	}
}
