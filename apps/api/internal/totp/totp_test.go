package totp

import (
	"net/url"
	"testing"
	"time"
)

// rfcSecret is the SHA-1 seed of the RFC 6238 appendix B test vectors.
var rfcSecret = []byte("12345678901234567890")

// TestRFC6238Vectors checks the SHA-1 vectors; six-digit codes are the last six of the
// published eight-digit ones.
func TestRFC6238Vectors(t *testing.T) {
	vectors := map[int64]string{
		59:          "94287082",
		1111111109:  "07081804",
		1111111111:  "14050471",
		1234567890:  "89005924",
		2000000000:  "69279037",
		20000000000: "65353130",
	}
	for unix, full := range vectors {
		if got, want := Code(rfcSecret, Step(time.Unix(unix, 0))), full[2:]; got != want {
			t.Errorf("code at %d = %s, want %s", unix, got, want)
		}
	}
}

func TestMatchAcceptsOneStepEitherSide(t *testing.T) {
	now := time.Unix(1234567890, 0)
	for offset := int64(-3); offset <= 3; offset++ {
		step := Step(now) + offset
		got, ok := Match(rfcSecret, Code(rfcSecret, step), now)
		want := offset >= -1 && offset <= 1
		if ok != want || (ok && got != step) {
			t.Errorf("offset %d: step %d ok %v, want ok %v", offset, got, ok, want)
		}
	}
	for _, bad := range []string{"", "00592", "0059240", "abcdef", "005924 "} {
		if _, ok := Match(rfcSecret, bad, now); ok {
			t.Errorf("%q matched", bad)
		}
	}
}

func TestSecretAndURI(t *testing.T) {
	a, err := GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := GenerateSecret()
	if len(a) != 20 || Encode(a) == Encode(b) || len(Encode(a)) != 32 {
		t.Fatalf("unexpected secrets %q %q", Encode(a), Encode(b))
	}

	u, err := url.Parse(URI("Vault Console", "a+b@example.test", rfcSecret))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Scheme != "otpauth" || u.Host != "totp" || u.Path != "/Vault Console:a+b@example.test" ||
		q.Get("secret") != "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" || q.Get("issuer") != "Vault Console" ||
		q.Get("algorithm") != "SHA1" || q.Get("digits") != "6" || q.Get("period") != "30" {
		t.Fatalf("unexpected URI %s", u)
	}
}
