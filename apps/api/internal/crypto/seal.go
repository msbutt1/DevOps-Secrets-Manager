package crypto

import (
	"crypto/rand"
	"fmt"
)

// Seal encrypts a small server-side secret (such as a two-factor secret) with the current master
// key, using AES-256-GCM with the nonce prepended. The context is authenticated but not stored:
// Open succeeds only with the same context, so a sealed value cannot be moved to another row.
func (k *Keyring) Seal(plaintext, context []byte) (sealed []byte, version int, err error) {
	gcm, err := newGCM(k.keys[k.current])
	if err != nil {
		return nil, 0, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, 0, fmt.Errorf("failed to generate nonce: %w", err)
	}
	return gcm.Seal(nonce, nonce, plaintext, context), k.current, nil
}

// Open decrypts a value sealed with the given master key version and context.
func (k *Keyring) Open(sealed []byte, version int, context []byte) ([]byte, error) {
	key, ok := k.keys[version]
	if !ok {
		return nil, fmt.Errorf("%w: version %d (add it to MASTER_KEK_PREVIOUS)", ErrUnknownKEKVersion, version)
	}
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize() {
		return nil, fmt.Errorf("sealed value is too short")
	}
	plaintext, err := gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], context)
	if err != nil {
		return nil, fmt.Errorf("failed to open sealed value: %w", err)
	}
	return plaintext, nil
}
