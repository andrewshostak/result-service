package crypto_test

import (
	"strings"
	"testing"

	"github.com/andrewshostak/result-service/internal/infra/crypto"
	"github.com/stretchr/testify/assert"
)

func TestCipher_Encrypt(t *testing.T) {
	c := crypto.NewCipher("test-key")

	t.Run("it returns no error for various plaintexts", func(t *testing.T) {
		tests := []struct {
			name      string
			plaintext string
		}{
			{name: "empty string", plaintext: ""},
			{name: "short string", plaintext: "abc"},
			{name: "exactly one aes block", plaintext: strings.Repeat("a", 16)},
			{name: "long string", plaintext: strings.Repeat("secret-key-value", 10)},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				encrypted, err := c.Encrypt(tt.plaintext)
				assert.NoError(t, err)
				assert.NotEmpty(t, encrypted)
			})
		}
	})

	t.Run("it is deterministic for the same plaintext", func(t *testing.T) {
		first, err := c.Encrypt("same-value")
		assert.NoError(t, err)

		second, err := c.Encrypt("same-value")
		assert.NoError(t, err)

		assert.Equal(t, first, second)
	})

	t.Run("it produces different ciphertext for different plaintexts", func(t *testing.T) {
		first, err := c.Encrypt("value-one")
		assert.NoError(t, err)

		second, err := c.Encrypt("value-two")
		assert.NoError(t, err)

		assert.NotEqual(t, first, second)
	})
}

func TestCipher_Decrypt(t *testing.T) {
	c := crypto.NewCipher("test-key")

	t.Run("it returns the original plaintext for valid ciphertext", func(t *testing.T) {
		tests := []struct {
			name      string
			plaintext string
		}{
			{name: "empty string", plaintext: ""},
			{name: "short string", plaintext: "abc"},
			{name: "exactly one aes block", plaintext: strings.Repeat("a", 16)},
			{name: "long string", plaintext: strings.Repeat("secret-key-value", 10)},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				encrypted, err := c.Encrypt(tt.plaintext)
				assert.NoError(t, err)

				decrypted, err := c.Decrypt(encrypted)
				assert.NoError(t, err)
				assert.Equal(t, tt.plaintext, decrypted)
			})
		}
	})

	t.Run("it returns an error for invalid ciphertext", func(t *testing.T) {
		tests := []struct {
			name       string
			ciphertext string
		}{
			{name: "invalid base64", ciphertext: "not-valid-base64!!!"},
			{name: "too short", ciphertext: "YWJj"},
			{name: "wrong key", ciphertext: mustEncryptWithKey(t, "a-different-key", "some-secret")},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				_, err := c.Decrypt(tt.ciphertext)
				assert.Error(t, err)
			})
		}
	})
}

func mustEncryptWithKey(t *testing.T, key, plaintext string) string {
	encrypted, err := crypto.NewCipher(key).Encrypt(plaintext)
	assert.NoError(t, err)
	return encrypted
}
