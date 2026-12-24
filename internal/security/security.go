// Package security: JWT (HS256), password hashing (bcrypt, NFR-2.1), TOTP 2FA (RFC 6238),
// AES-GCM encryption for secrets at rest, HMAC-signed file URLs and random tokens.
package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// ---------- passwords ----------

var bcryptCost = 12

// SetBcryptCost lowers the cost in tests only.
func SetBcryptCost(c int) { bcryptCost = c }

func HashPassword(pw string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
	return string(b), err
}

func CheckPassword(hash, pw string) bool {
	if hash == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

// dummyHash keeps timing similar when the email doesn't exist.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("timing-equalizer"), bcryptCost)

func BurnPasswordCheck(pw string) { _ = bcrypt.CompareHashAndPassword(dummyHash, []byte(pw)) }

// ---------- random tokens ----------

// RandomToken returns n random bytes, URL-safe base64.
func RandomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// HashToken is used to store refresh/reset tokens (never stored in plain text).
func HashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// ---------- JWT ----------

type Claims struct {
	Sub   string   `json:"sub"`
	Roles []string `json:"roles"`
	// TV is the user's token version; a bump revokes all tokens (FR-1.10).
	TV int `json:"tv"`
	// MFA is true for admin tokens issued after 2FA.
	MFA bool   `json:"mfa,omitempty"`
	Typ string `json:"typ"` // access | challenge
	Iat int64  `json:"iat"`
	Exp int64  `json:"exp"`
	Jti string `json:"jti"`
}

var (
	ErrTokenInvalid = errors.New("token invalid")
	ErrTokenExpired = errors.New("token expired")
)

type JWT struct{ secret []byte }

func NewJWT(secret string) *JWT { return &JWT{secret: []byte(secret)} }

var jwtHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

func (j *JWT) sign(data string) string {
	m := hmac.New(sha256.New, j.secret)
	m.Write([]byte(data))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (j *JWT) Issue(c Claims, ttl time.Duration) (string, time.Time) {
	now := time.Now()
	c.Iat = now.Unix()
	exp := now.Add(ttl)
	c.Exp = exp.Unix()
	if c.Jti == "" {
		c.Jti = RandomToken(9)
	}
	body, _ := json.Marshal(c)
	data := jwtHeader + "." + base64.RawURLEncoding.EncodeToString(body)
	return data + "." + j.sign(data), exp
}

func (j *JWT) Parse(tok string) (*Claims, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || parts[0] != jwtHeader {
		return nil, ErrTokenInvalid
	}
	want := j.sign(parts[0] + "." + parts[1])
	if !hmac.Equal([]byte(want), []byte(parts[2])) {
		return nil, ErrTokenInvalid
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrTokenInvalid
	}
	var c Claims
	if err := json.Unmarshal(body, &c); err != nil {
		return nil, ErrTokenInvalid
	}
	if time.Now().Unix() >= c.Exp {
		return nil, ErrTokenExpired
	}
	return &c, nil
}

// ---------- TOTP (RFC 6238, 30s, 6 digits, SHA-1 for authenticator compatibility) ----------

func NewTOTPSecret() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return strings.TrimRight(base32.StdEncoding.EncodeToString(b), "=")
}

func totpAt(secret string, counter int64) (string, error) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secret))
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(counter))
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := (binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff) % 1000000
	return fmt.Sprintf("%06d", code), nil
}

// TOTPCode returns the current code (used by tests and the dev seed).
func TOTPCode(secret string, t time.Time) string {
	c, _ := totpAt(secret, t.Unix()/30)
	return c
}

// VerifyTOTP accepts the current code and one step of clock drift either way.
func VerifyTOTP(secret, code string, t time.Time) bool {
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return false
	}
	for d := int64(-1); d <= 1; d++ {
		want, err := totpAt(secret, t.Unix()/30+d)
		if err == nil && hmac.Equal([]byte(want), []byte(code)) {
			return true
		}
	}
	return false
}

// OTPAuthURL is shown as a QR code when an admin sets up the authenticator.
func OTPAuthURL(issuer, account, secret string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// ---------- AES-GCM ----------

type Cipher struct{ aead cipher.AEAD }

func NewCipher(key string) (*Cipher, error) {
	k := sha256.Sum256([]byte(key))
	block, err := aes.NewCipher(k[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Cipher{aead: aead}, nil
}

func (c *Cipher) Encrypt(plain string) string {
	nonce := make([]byte, c.aead.NonceSize())
	_, _ = rand.Read(nonce)
	return base64.StdEncoding.EncodeToString(c.aead.Seal(nonce, nonce, []byte(plain), nil))
}

func (c *Cipher) Decrypt(enc string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil || len(raw) < c.aead.NonceSize() {
		return "", errors.New("bad ciphertext")
	}
	out, err := c.aead.Open(nil, raw[:c.aead.NonceSize()], raw[c.aead.NonceSize():], nil)
	return string(out), err
}

// ---------- signed URLs ----------

type URLSigner struct{ key []byte }

func NewURLSigner(key string) *URLSigner { return &URLSigner{key: []byte(key)} }

func (s *URLSigner) mac(path string, exp int64) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(path + "|" + strconv.FormatInt(exp, 10)))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Sign returns query parameters "exp" and "sig" for a path valid for ttl.
func (s *URLSigner) Sign(path string, ttl time.Duration) string {
	exp := time.Now().Add(ttl).Unix()
	return fmt.Sprintf("exp=%d&sig=%s", exp, s.mac(path, exp))
}

func (s *URLSigner) Verify(path, expStr, sig string) bool {
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	return hmac.Equal([]byte(s.mac(path, exp)), []byte(sig))
}

// HMACHex signs webhook payloads.
func HMACHex(key string, body []byte) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}
