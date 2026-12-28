package twofactor

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"html/template"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	totpPeriod       = 30
	totpDigits       = 6
	totpSkew         = 1
	totpSecretBytes  = 20
	recoveryAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	recoveryCodeLen  = 8
	recoveryCodeCnt  = 8
)

var (
	b32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

	ErrInvalidSecret = errors.New("twofactor: invalid TOTP secret")
	ErrDecryptFailed = errors.New("twofactor: failed to decrypt secret")
)

// GenerateSecret creates a 160-bit cryptographically random Base32-encoded TOTP secret.
func GenerateSecret() (string, error) {
	var raw = make([]byte, totpSecretBytes)
	if _, err := io.ReadFull(rand.Reader, raw); err != nil {
		return "", err
	}
	return b32NoPad.EncodeToString(raw), nil
}

// FormatSecret formats a Base32 secret in space-separated 4-character groups for manual entry.
func FormatSecret(secret string) string {
	var clean = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	if len(clean) <= 4 {
		return clean
	}
	var b strings.Builder
	for i := 0; i < len(clean); i += 4 {
		if i > 0 {
			b.WriteByte(' ')
		}
		var end = i + 4
		if end > len(clean) {
			end = len(clean)
		}
		b.WriteString(clean[i:end])
	}
	return b.String()
}

// ProvisioningURI returns an otpauth://totp URI compatible with standard authenticator apps.
func ProvisioningURI(issuer, account, secret string) string {
	var label = url.PathEscape(account)
	if issuer != "" {
		label = url.PathEscape(issuer) + ":" + label
	}
	var q = url.Values{}
	q.Set("secret", secret)
	if issuer != "" {
		q.Set("issuer", issuer)
	}
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// RenderQRCodeSVG renders an inline SVG QR code for the given otpauth:// URI.
func RenderQRCodeSVG(uri string) (template.HTML, error) {
	var q, err = qrcode.New(uri, qrcode.Medium)
	if err != nil {
		return "", err
	}
	var bitmap = q.Bitmap()
	var n = len(bitmap)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="220" height="220" role="img" aria-label="QR Code" shape-rendering="crispEdges"><rect width="100%%" height="100%%" fill="#fff"/><path fill="#000" d="`, n, n)
	for y, row := range bitmap {
		for x, dark := range row {
			if dark {
				fmt.Fprintf(&b, "M%d,%dh1v1h-1z", x, y)
			}
		}
	}
	b.WriteString(`"/></svg>`)
	return template.HTML(b.String()), nil
}

// TOTPCode computes the 6-digit RFC 6238 SHA-1 TOTP code for secret at the given timestamp.
func TOTPCode(secret string, at time.Time) (string, error) {
	return hotpCode(secret, at.Unix()/totpPeriod)
}

func hotpCode(secret string, counter int64) (string, error) {
	var normalized = strings.ToUpper(strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""), "="))
	var key, err = b32NoPad.DecodeString(normalized)
	if err != nil || len(key) == 0 {
		return "", ErrInvalidSecret
	}

	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(counter))

	var mac = hmac.New(sha1.New, key)
	mac.Write(buf[:])
	var sum = mac.Sum(nil)

	var offset = sum[len(sum)-1] & 0x0f
	var binCode = (int(sum[offset]&0x7f) << 24) |
		(int(sum[offset+1]) << 16) |
		(int(sum[offset+2]) << 8) |
		int(sum[offset+3])

	return fmt.Sprintf("%0*d", totpDigits, binCode%1_000_000), nil
}

// VerifyTOTP validates a 6-digit TOTP code within +/-1 time step, rejecting steps <= lastUsedStep.
func VerifyTOTP(secret, code string, at time.Time, lastUsedStep int64) (int64, bool) {
	var clean = normalizeCode(code)
	if len(clean) != totpDigits {
		return 0, false
	}

	var baseStep = at.Unix() / totpPeriod
	for delta := int64(-totpSkew); delta <= totpSkew; delta++ {
		var step = baseStep + delta
		if step <= lastUsedStep {
			continue
		}
		var expected, err = hotpCode(secret, step)
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(clean), []byte(expected)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// GenerateRecoveryCodes generates n single-use recovery codes formatted as XXXX-XXXX.
func GenerateRecoveryCodes(n int) ([]string, error) {
	if n <= 0 {
		n = recoveryCodeCnt
	}
	var codes = make([]string, n)
	var buf = make([]byte, recoveryCodeLen)
	for i := range n {
		if _, err := io.ReadFull(rand.Reader, buf); err != nil {
			return nil, err
		}
		var b strings.Builder
		b.Grow(recoveryCodeLen + 1)
		for j, v := range buf {
			if j == recoveryCodeLen/2 {
				b.WriteByte('-')
			}
			b.WriteByte(recoveryAlphabet[int(v)%len(recoveryAlphabet)])
		}
		codes[i] = b.String()
	}
	return codes, nil
}

// HashRecoveryCode hashes a recovery code with HMAC-SHA256 bound to the secret key and userKey.
func HashRecoveryCode(key []byte, userKey, code string) string {
	var mac = hmac.New(sha256.New, key)
	mac.Write([]byte("twofactor:recovery:"))
	mac.Write([]byte(userKey))
	mac.Write([]byte{0})
	mac.Write([]byte(normalizeCode(code)))
	return hex.EncodeToString(mac.Sum(nil))
}

// RedeemRecoveryCode checks code against hashed codes using key (and optional fallbacks).
// On match, it returns the remaining hashed codes slice with the redeemed entry removed.
func RedeemRecoveryCode(key []byte, fallbacks [][]byte, userKey string, hashes []string, code string) ([]string, bool) {
	if len(hashes) == 0 || normalizeCode(code) == "" {
		return hashes, false
	}
	var matchIdx = -1
	for _, k := range append([][]byte{key}, fallbacks...) {
		if len(k) == 0 {
			continue
		}
		var candidate = []byte(HashRecoveryCode(k, userKey, code))
		for i, stored := range hashes {
			if subtle.ConstantTimeCompare(candidate, []byte(stored)) == 1 && matchIdx < 0 {
				matchIdx = i
			}
		}
	}
	if matchIdx < 0 {
		return hashes, false
	}
	var remaining = make([]string, 0, len(hashes)-1)
	remaining = append(remaining, hashes[:matchIdx]...)
	remaining = append(remaining, hashes[matchIdx+1:]...)
	return remaining, true
}

// EncryptSecret encrypts plaintext with AES-256-GCM derived from key, binding AAD to userKey.
func EncryptSecret(key []byte, userKey, plaintext string) (string, error) {
	var derived = sha256.Sum256(key)
	var block, err = aes.NewCipher(derived[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	var nonce = make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	var sealed = gcm.Seal(nonce, nonce, []byte(plaintext), []byte("twofactor:"+userKey))
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptSecret decrypts an AES-256-GCM encrypted secret, trying primary key then fallback keys.
func DecryptSecret(key []byte, fallbacks [][]byte, userKey, encoded string) (string, error) {
	var raw, err = base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", ErrDecryptFailed
	}
	var aad = []byte("twofactor:" + userKey)
	for _, k := range append([][]byte{key}, fallbacks...) {
		if len(k) == 0 {
			continue
		}
		var derived = sha256.Sum256(k)
		var block, bErr = aes.NewCipher(derived[:])
		if bErr != nil {
			continue
		}
		var gcm, gErr = cipher.NewGCM(block)
		if gErr != nil || len(raw) < gcm.NonceSize() {
			continue
		}
		var nonce, ct = raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
		if plain, oErr := gcm.Open(nil, nonce, ct, aad); oErr == nil {
			return string(plain), nil
		}
	}
	return "", ErrDecryptFailed
}

func normalizeCode(code string) string {
	var r = strings.NewReplacer(" ", "", "-", "", "\t", "", "\n", "", "\r", "")
	return strings.ToUpper(r.Replace(code))
}
