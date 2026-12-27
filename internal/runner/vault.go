package runner

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

// Ansible Vault format 1.1, so that secrets are only ever on disk encrypted
// and Ansible can read them itself.

const vaultHeader = "$ANSIBLE_VAULT;1.1;AES256"

// ErrVault means the password is wrong or the file is damaged.
var ErrVault = errors.New("the saved secrets can't be unlocked")

func vaultKeys(password string, salt []byte) (cipherKey, macKey, iv []byte, err error) {
	k, err := pbkdf2.Key(sha256.New, password, salt, 10000, 80)
	if err != nil {
		return nil, nil, nil, err
	}
	return k[:32], k[32:64], k[64:], nil
}

// EncryptVault encrypts plain as an Ansible Vault file.
func EncryptVault(plain []byte, password string) ([]byte, error) {
	salt := make([]byte, 32)
	rand.Read(salt)
	key, macKey, iv, err := vaultKeys(password, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	data := append(bytes.Clone(plain), bytes.Repeat([]byte{byte(pad)}, pad)...)
	cipher.NewCTR(block, iv).XORKeyStream(data, data)
	mac := hmac.New(sha256.New, macKey)
	mac.Write(data)

	inner := hex.EncodeToString(salt) + "\n" + hex.EncodeToString(mac.Sum(nil)) + "\n" + hex.EncodeToString(data)
	body := hex.EncodeToString([]byte(inner))
	var out bytes.Buffer
	out.WriteString(vaultHeader + "\n")
	for len(body) > 80 {
		out.WriteString(body[:80] + "\n")
		body = body[80:]
	}
	out.WriteString(body + "\n")
	return out.Bytes(), nil
}

// DecryptVault reverses EncryptVault.
func DecryptVault(file []byte, password string) ([]byte, error) {
	header, body, ok := strings.Cut(string(file), "\n")
	if !ok || strings.TrimSpace(header) != vaultHeader {
		return nil, ErrVault
	}
	inner, err := hex.DecodeString(strings.Join(strings.Fields(body), ""))
	if err != nil {
		return nil, ErrVault
	}
	parts := strings.Split(string(inner), "\n")
	if len(parts) != 3 {
		return nil, ErrVault
	}
	var raw [3][]byte
	for i, p := range parts {
		if raw[i], err = hex.DecodeString(p); err != nil {
			return nil, ErrVault
		}
	}
	salt, sum, data := raw[0], raw[1], raw[2]
	key, macKey, iv, err := vaultKeys(password, salt)
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, macKey)
	mac.Write(data)
	if !hmac.Equal(mac.Sum(nil), sum) || len(data) == 0 {
		return nil, ErrVault
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	cipher.NewCTR(block, iv).XORKeyStream(data, data)
	pad := int(data[len(data)-1])
	if pad == 0 || pad > aes.BlockSize || pad > len(data) {
		return nil, ErrVault
	}
	return data[:len(data)-pad], nil
}
