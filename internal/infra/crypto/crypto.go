package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"unicode/utf8"
)

type Cipher struct {
	key []byte
}

func NewCipher(key string) *Cipher {
	sum := sha256.Sum256([]byte(key))
	return &Cipher{key: sum[:]}
}

// Encrypt derives the IV from the plaintext so equal plaintexts always produce equal ciphertext.
func (c *Cipher) Encrypt(plaintext string) (string, error) {
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return "", fmt.Errorf("failed to create aes cipher: %w", err)
	}

	ivSum := sha256.Sum256([]byte(plaintext))
	iv := ivSum[:aes.BlockSize]

	encrypted := make([]byte, len(plaintext))
	cipher.NewCTR(block, iv).XORKeyStream(encrypted, []byte(plaintext))

	return base64.StdEncoding.EncodeToString(append(iv, encrypted...)), nil
}

func (c *Cipher) Decrypt(ciphertext string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", fmt.Errorf("failed to decode base64: %w", err)
	}

	if len(data) < aes.BlockSize {
		return "", errors.New("ciphertext is too short")
	}

	iv, encrypted := data[:aes.BlockSize], data[aes.BlockSize:]

	block, err := aes.NewCipher(c.key)
	if err != nil {
		return "", fmt.Errorf("failed to create aes cipher: %w", err)
	}

	decrypted := make([]byte, len(encrypted))
	cipher.NewCTR(block, iv).XORKeyStream(decrypted, encrypted)

	if !utf8.Valid(decrypted) {
		return "", errors.New("decrypted value is not valid utf8")
	}

	return string(decrypted), nil
}
