package audit

import (
	"encoding/hex"
	"testing"
)

// The encoding is part of the stored data: if this vector changes, existing logs stop verifying.
func TestRowMACVector(t *testing.T) {
	key := make([]byte, keySize)
	for i := range key {
		key[i] = byte(i)
	}
	text := func(s string) *string { return &s }
	fields := []*string{
		text("0b6f6a9e-1111-4222-8333-944445555666"), text("1700000000.123456"), text("9a1d2c3b-aaaa-4bbb-8ccc-dddddddddddd"),
		nil, nil, nil, text("secret.revealed"), text("secret"), nil, text(""), text("10.0.0.1/32"), nil,
		text(`{"version": 2}`), nil, text("1"), text("abababababababababababababababababababababababababababababababab"),
	}
	if len(fields) != len(hashedColumns) {
		t.Fatalf("vector has %d fields, %d columns are hashed", len(fields), len(hashedColumns))
	}
	const want = "208154bc19972b03289d3b726e01fd8ee72c728764f6dac30df0d8fa689a7bdd"
	if got := hex.EncodeToString(rowMAC(key, fields)); got != want {
		t.Fatalf("row MAC = %s, want %s", got, want)
	}

	// NULL differs from empty, and text cannot move from one column to the next
	sum := func(a, b *string) string { return hex.EncodeToString(rowMAC(key, []*string{a, b})) }
	if sum(nil, text("x")) == sum(text(""), text("x")) || sum(text("ab"), text("c")) == sum(text("a"), text("bc")) {
		t.Fatal("encoding is ambiguous")
	}
}
