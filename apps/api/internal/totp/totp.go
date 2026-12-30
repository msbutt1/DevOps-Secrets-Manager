// Package totp implements RFC 6238 time-based one-time passwords with the parameters every
// authenticator app supports: HMAC-SHA-1, six digits and a 30 second step.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"time"
)

const (
	// Digits is the length of a code.
	Digits = 6
	// Period is how long each code is shown.
	Period = 30 * time.Second
	// SecretBytes is the length of a new shared secret (RFC 4226 recommends 160 bits).
	SecretBytes = 20
	// skew is how many steps either side of now are accepted, for clock drift and slow typing.
	skew = 1
)

// GenerateSecret returns a new random shared secret.
func GenerateSecret() ([]byte, error) {
	secret := make([]byte, SecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("generate TOTP secret: %w", err)
	}
	return secret, nil
}

// Encode writes a secret the way authenticator apps expect it: base32 without padding.
func Encode(secret []byte) string {
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
}

// Step is the number of the time step that contains t.
func Step(t time.Time) int64 {
	return t.Unix() / int64(Period/time.Second)
}

// Code returns the code for one time step.
func Code(secret []byte, step int64) string {
	mac := hmac.New(sha1.New, secret)
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	// Dynamic truncation (RFC 4226 section 5.3)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", Digits, value%1_000_000)
}

// Match reports which time step, among the current one and its neighbours, the code belongs to.
// Every candidate is compared in constant time, whether or not an earlier one matched. The caller
// must refuse a step that is not later than the last one it accepted.
func Match(secret []byte, code string, now time.Time) (step int64, ok bool) {
	current := Step(now)
	for candidate := current - skew; candidate <= current+skew; candidate++ {
		if subtle.ConstantTimeCompare([]byte(Code(secret, candidate)), []byte(code)) == 1 {
			step, ok = candidate, true
		}
	}
	return step, ok
}

// URI is the otpauth URI that an authenticator app reads from a QR code.
func URI(issuer, account string, secret []byte) string {
	// PathEscape writes spaces as %20; some apps show the "+" of form encoding literally
	return fmt.Sprintf("otpauth://totp/%s:%s?secret=%s&issuer=%s&algorithm=SHA1&digits=%d&period=%d",
		url.PathEscape(issuer), url.PathEscape(account), Encode(secret), url.PathEscape(issuer),
		Digits, int(Period/time.Second))
}
