package client

// P22 F (docs/terraform-v2.md §3.F): the sealing behind provider::unrent::seal. Terraform requires a provider
// function to return the same result for the same arguments, within a run and between plan and apply (it records a
// hash of every result in the plan and fails apply on a difference), and a stored ciphertext must not change on every
// plan either. age's own Encrypt draws a fresh file key and ephemeral key each time, so it cannot be used as is.
//
// SealKeyed is the standard age format (X25519 recipient stanza, header MAC, one STREAM chunk, ASCII armor; any age
// implementation opens it) with its three random values derived instead from a caller's secret key, the recipient and
// the value: HMAC-SHA-256 under the key, one label per value. Without the key the result is as unpredictable as
// age's: equal values do not give equal ciphertexts to someone who does not hold the key, and nobody can test
// guesses of the value against a ciphertext. With the key, the same value sealed to the same recipient gives the same
// ciphertext, so a plan stays empty. A key shorter than 32 bytes is refused: derived from a value alone, a low-entropy
// secret could be brute-forced by anyone who sees the ciphertext (the control plane among them).

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"

	"filippo.io/age"
	"filippo.io/age/armor"
	"golang.org/x/crypto/chacha20poly1305"
)

// SealKeyedMinKey is the shortest key SealKeyed accepts, in bytes.
const SealKeyedMinKey = 32

// sealKeyedMaxValue keeps the payload to one STREAM chunk (64 KiB); secrets are far smaller.
const sealKeyedMaxValue = 64 * 1024

var sealKeyedB64 = base64.RawStdEncoding

// sealKeyedDerive is HMAC-SHA-256(key, label || 0 || recipient || 0 || value), truncated to n bytes.
func sealKeyedDerive(key []byte, label, recipient, value string, n int) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("unrent.dev/seal/v1/" + label))
	h.Write([]byte{0})
	h.Write([]byte(recipient))
	h.Write([]byte{0})
	h.Write([]byte(value))
	return h.Sum(nil)[:n]
}

// SealKeyed encrypts value to an age X25519 recipient, deterministically under key (see above), ASCII-armored.
func SealKeyed(recipient, value string, key []byte) (string, error) {
	if !recipientRe.MatchString(recipient) {
		return "", fmt.Errorf("%q is not an age X25519 recipient (age1…)", recipient)
	}
	if len(key) < SealKeyedMinKey {
		return "", fmt.Errorf("the key must be at least %d bytes of secret random data (e.g. random_bytes with length = 32), got %d", SealKeyedMinKey, len(key))
	}
	if len(value) >= sealKeyedMaxValue {
		return "", fmt.Errorf("the value is %d bytes; at most %d can be sealed", len(value), sealKeyedMaxValue-1)
	}
	r, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		return "", fmt.Errorf("recipient: %w", err)
	}
	theirs, err := sealKeyedRecipientKey(r)
	if err != nil {
		return "", err
	}
	fileKey := sealKeyedDerive(key, "file-key", recipient, value, 16)
	ephemeralScalar := sealKeyedDerive(key, "ephemeral", recipient, value, 32)
	nonce := sealKeyedDerive(key, "nonce", recipient, value, 16)

	// The X25519 recipient stanza (age spec, "X25519 recipient type").
	eph, err := ecdh.X25519().NewPrivateKey(ephemeralScalar)
	if err != nil {
		return "", err
	}
	peer, err := ecdh.X25519().NewPublicKey(theirs)
	if err != nil {
		return "", err
	}
	shared, err := eph.ECDH(peer)
	if err != nil {
		return "", err
	}
	ours := eph.PublicKey().Bytes()
	salt := append(append([]byte{}, ours...), theirs...)
	wrapKey, err := hkdf.Key(sha256.New, shared, salt, "age-encryption.org/v1/X25519", chacha20poly1305.KeySize)
	if err != nil {
		return "", err
	}
	wrapped, err := sealKeyedAEAD(wrapKey, make([]byte, chacha20poly1305.NonceSize), fileKey)
	if err != nil {
		return "", err
	}

	// The header and its MAC.
	var bin bytes.Buffer
	bin.WriteString("age-encryption.org/v1\n")
	bin.WriteString("-> X25519 " + sealKeyedB64.EncodeToString(ours) + "\n")
	bin.WriteString(sealKeyedB64.EncodeToString(wrapped) + "\n") // 32 bytes: 43 columns, one line (age wraps at 64)
	bin.WriteString("---")
	macKey, err := hkdf.Key(sha256.New, fileKey, nil, "header", 32)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, macKey)
	mac.Write(bin.Bytes())
	bin.WriteString(" " + sealKeyedB64.EncodeToString(mac.Sum(nil)) + "\n")

	// The payload: its nonce, then one STREAM chunk, the last (counter 0, last-chunk flag set).
	bin.Write(nonce)
	streamKey, err := hkdf.Key(sha256.New, fileKey, nonce, "payload", chacha20poly1305.KeySize)
	if err != nil {
		return "", err
	}
	chunkNonce := make([]byte, chacha20poly1305.NonceSize)
	chunkNonce[len(chunkNonce)-1] = 0x01
	chunk, err := sealKeyedAEAD(streamKey, chunkNonce, []byte(value))
	if err != nil {
		return "", err
	}
	bin.Write(chunk)

	var out bytes.Buffer
	aw := armor.NewWriter(&out)
	if _, err := aw.Write(bin.Bytes()); err != nil {
		return "", err
	}
	if err := aw.Close(); err != nil {
		return "", err
	}
	return out.String(), nil
}

func sealKeyedAEAD(key, nonce, plaintext []byte) ([]byte, error) {
	a, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, err
	}
	return a.Seal(nil, nonce, plaintext, nil), nil
}

// sealKeyedRecipientKey is the recipient's raw X25519 public key (the Bech32 payload of age1…).
func sealKeyedRecipientKey(r *age.X25519Recipient) ([]byte, error) {
	b, err := sealKeyedBech32Data(r.String())
	if err != nil {
		return nil, err
	}
	if len(b) != 32 {
		return nil, errors.New("recipient: not a 32-byte X25519 key")
	}
	return b, nil
}

// sealKeyedBech32Data decodes the data part of a Bech32 string whose checksum age.ParseX25519Recipient has already
// verified (the 5-bit groups regrouped into bytes).
func sealKeyedBech32Data(s string) ([]byte, error) {
	const charset = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"
	i := bytes.LastIndexByte([]byte(s), '1')
	if i < 1 || len(s)-i-1 < 6 {
		return nil, errors.New("recipient: malformed Bech32")
	}
	data := s[i+1 : len(s)-6]
	var acc, bits uint
	var out []byte
	for _, c := range []byte(data) {
		v := bytes.IndexByte([]byte(charset), c)
		if v < 0 {
			return nil, errors.New("recipient: malformed Bech32")
		}
		acc = acc<<5 | uint(v)
		bits += 5
		for bits >= 8 {
			bits -= 8
			out = append(out, byte(acc>>bits))
		}
	}
	if bits >= 5 || acc&((1<<bits)-1) != 0 {
		return nil, errors.New("recipient: malformed Bech32 padding")
	}
	return out, nil
}
