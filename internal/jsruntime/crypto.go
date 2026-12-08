package jsruntime

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"math/big"
	"strings"
)

// The helpers below mirror catvod's Crypto class, which is what a JavaScript
// source reaches through host.md5X/aesX/desX/rsaX. Android swallows every
// failure and returns an empty string; sources rely on that, so the same
// contract is kept here instead of surfacing errors.
//
// Java: catvod/src/main/java/com/github/catvod/utils/Crypto.java

const (
	gcmTagSize       = 16
	aesBlockSize     = 16
	desBlockSize     = 8
	desEdeTwoKeySize = 16
	desEdeThreeKey   = 24
)

// hashHex returns the lowercase hex digest of text.
func hashHex(algorithm, text string) string {
	switch algorithm {
	case "md5":
		sum := md5.Sum([]byte(text))
		return hex.EncodeToString(sum[:])
	case "sha256":
		sum := sha256.Sum256([]byte(text))
		return hex.EncodeToString(sum[:])
	}
	return ""
}

// randomURLSafe returns size random bytes as unpadded url-safe base64.
func randomURLSafe(size int) string {
	if size <= 0 || size > 1024 {
		return ""
	}
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

// aesCipher runs one AES operation described by the source.
//
// mode is the Android transformation name ("AES/CBC/PKCS5Padding",
// "AES/ECB/...", "AES/GCM/NoPadding"); GCM selects the streaming branch that
// always treats key and iv as hex.
func aesCipher(mode string, encrypt bool, input string, inputBase64 bool, key, iv string, outputBase64 bool) (out string) {
	defer func() {
		if recover() != nil {
			out = ""
		}
	}()
	if strings.Contains(mode, "GCM") {
		return aesGCM(encrypt, input, inputBase64, key, iv, outputBase64)
	}
	keyBytes := padBytes([]byte(key), aesBlockSize)
	ivBytes := ivBytes(iv, aesBlockSize)
	if ivBytes == nil && strings.Contains(aesTransformation(mode), "/CBC/") {
		return ""
	}
	block, err := aes.NewCipher(keyBytes)
	if err != nil {
		return ""
	}
	payload, ok := cryptoInput(input, inputBase64)
	if !ok {
		return ""
	}
	return cryptoRun(block, aesTransformation(mode), encrypt, ivBytes, payload, outputBase64)
}

// desCipher runs one DESede operation, expanding a 16 byte key to 24.
func desCipher(mode string, encrypt bool, input string, inputBase64 bool, key, iv string, outputBase64 bool) (out string) {
	defer func() {
		if recover() != nil {
			out = ""
		}
	}()
	keyBytes := desEdeKey(key)
	ivBytes := ivBytes(iv, desBlockSize)
	transformation := desTransformation(mode)
	if ivBytes == nil && strings.Contains(transformation, "/CBC/") {
		return ""
	}
	block, err := des.NewTripleDESCipher(keyBytes)
	if err != nil {
		return ""
	}
	payload, ok := cryptoInput(input, inputBase64)
	if !ok {
		return ""
	}
	return cryptoRun(block, transformation, encrypt, ivBytes, payload, outputBase64)
}

// rsaMode is one of the three modes Android accepts.
type rsaMode struct {
	transformation string
	// overhead is the number of bytes the padding consumes per block.
	overhead int
}

var (
	rsaPKCS1     = rsaMode{transformation: "RSA/ECB/PKCS1Padding", overhead: 11}
	rsaNoPadding = rsaMode{transformation: "RSA/ECB/NoPadding", overhead: 0}
	rsaOAEP      = rsaMode{transformation: "RSA/ECB/OAEPWithSHA-1AndMGF1Padding", overhead: 42}
)

// rsaCipher encrypts or decrypts with a PEM body key, block by block.
func rsaCipher(mode string, publicKey, encrypt bool, input string, inputBase64 bool, key string, outputBase64 bool) (out string) {
	defer func() {
		if recover() != nil {
			out = ""
		}
	}()
	parsed, ok := parseRSAKey(publicKey, key)
	if !ok {
		return ""
	}
	var selected rsaMode
	switch mode {
	case "RSA/PKCS1":
		selected = rsaPKCS1
	case "RSA/None/NoPadding":
		selected = rsaNoPadding
	case "RSA/None/OAEPPadding":
		selected = rsaOAEP
	default:
		return ""
	}
	payload, ok := cryptoInput(input, inputBase64)
	if !ok {
		return ""
	}
	if len(payload) == 0 {
		return ""
	}
	public := &parsed.PublicKey
	size := (parsed.N.BitLen() + 7) / 8
	step := size
	if encrypt {
		step = size - selected.overhead
	}
	if step <= 0 {
		return ""
	}
	output := make([]byte, 0, len(payload))
	for offset := 0; offset < len(payload); offset += step {
		length := step
		if remaining := len(payload) - offset; remaining < length {
			length = remaining
		}
		block := payload[offset : offset+length]
		if !encrypt && selected == rsaNoPadding && length != size {
			padded := make([]byte, size)
			copy(padded[size-length:], block)
			block = padded
		}
		var result []byte
		var err error
		switch {
		case encrypt && selected == rsaPKCS1:
			result, err = rsa.EncryptPKCS1v15(rand.Reader, public, block)
		case encrypt && selected == rsaOAEP:
			result, err = rsa.EncryptOAEP(sha1.New(), rand.Reader, public, block, nil)
		case encrypt:
			result, err = rsaNoPaddingEncrypt(public, block, size)
		case selected == rsaPKCS1:
			result, err = rsa.DecryptPKCS1v15(nil, parsed, block)
		case selected == rsaOAEP:
			result, err = rsa.DecryptOAEP(sha1.New(), nil, parsed, block, nil)
		default:
			result, err = rsaNoPaddingDecrypt(parsed, block, size)
		}
		if err != nil {
			return ""
		}
		output = append(output, result...)
	}
	if outputBase64 {
		return base64.StdEncoding.EncodeToString(output)
	}
	return string(output)
}

// rsaNoPaddingEncrypt is the unchecked RSA operation Android performs for
// NoPadding: the block has to be exactly the modulus size.
func rsaNoPaddingEncrypt(key *rsa.PublicKey, block []byte, size int) ([]byte, error) {
	if len(block) != size {
		padded := make([]byte, size)
		copy(padded[size-len(block):], block)
		block = padded
	}
	out := make([]byte, size)
	c := new(big.Int).SetBytes(block)
	if c.Cmp(key.N) >= 0 {
		return nil, errRSAOverflow
	}
	c.Exp(c, big.NewInt(int64(key.E)), key.N)
	c.FillBytes(out)
	return out, nil
}

func rsaNoPaddingDecrypt(key *rsa.PrivateKey, block []byte, size int) ([]byte, error) {
	out := make([]byte, size)
	c := new(big.Int).SetBytes(block)
	if c.Cmp(key.N) >= 0 {
		return nil, errRSAOverflow
	}
	c.Exp(c, key.D, key.N)
	c.FillBytes(out)
	return out, nil
}

type rsaError string

func (e rsaError) Error() string { return string(e) }

const errRSAOverflow = rsaError("rsa: input is larger than the modulus")

// parseRSAKey decodes a PEM body key into the key type Android expects:
// X509 for public keys, PKCS8 for private ones.
func parseRSAKey(publicKey bool, value string) (key *rsa.PrivateKey, ok bool) {
	begin := "-----BEGIN PUBLIC KEY-----"
	end := "-----END PUBLIC KEY-----"
	if !publicKey {
		begin = "-----BEGIN PRIVATE KEY-----"
		end = "-----END PRIVATE KEY-----"
	}
	body := strings.NewReplacer("\r", "", "\n", "", begin, "", end, "").Replace(value)
	raw, err := decodeBase64(body)
	if err != nil {
		return nil, false
	}
	if !publicKey {
		private, err := x509.ParsePKCS8PrivateKey(raw)
		if err != nil {
			return nil, false
		}
		typed, ok := private.(*rsa.PrivateKey)
		if !ok {
			return nil, false
		}
		return typed, true
	}
	pub, err := x509.ParsePKIXPublicKey(raw)
	if err != nil {
		return nil, false
	}
	typed, ok := pub.(*rsa.PublicKey)
	if !ok {
		return nil, false
	}
	// Only the public half is used; the private key keeps the same shape.
	return &rsa.PrivateKey{PublicKey: *typed}, true
}

// aesGCM implements the GCM branch, whose key and iv are always hex.
//
// The awkward part is the input side: when decrypting and the caller did not
// flag base64, Android reads the input as hex. The output uses base64 only
// when asked, except while encrypting, where hex is the fallback.
func aesGCM(encrypt bool, input string, inputBase64 bool, keyHex, ivHex string, outputBase64 bool) string {
	var data []byte
	if !encrypt && !inputBase64 {
		decoded, err := hex.DecodeString(keySafeHex(input))
		if err != nil {
			return ""
		}
		data = decoded
	} else {
		decoded, ok := cryptoInput(input, inputBase64)
		if !ok {
			return ""
		}
		data = decoded
	}
	if !encrypt && len(data) < gcmTagSize {
		return ""
	}
	key, err := hex.DecodeString(keySafeHex(keyHex))
	if err != nil {
		return ""
	}
	iv, err := hex.DecodeString(keySafeHex(ivHex))
	if err != nil {
		return ""
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return ""
	}
	aead, err := cipher.NewGCMWithTagSize(block, gcmTagSize)
	if err != nil || len(iv) != aead.NonceSize() {
		return ""
	}
	if encrypt {
		output := aead.Seal(nil, iv, data, nil)
		if !outputBase64 {
			return hex.EncodeToString(output)
		}
		return base64.StdEncoding.EncodeToString(output)
	}
	output, err := aead.Open(nil, iv, data, nil)
	if err != nil {
		return ""
	}
	if outputBase64 {
		return base64.StdEncoding.EncodeToString(output)
	}
	return string(output)
}

// cryptoRun applies one block cipher mode to payload.
func cryptoRun(block cipher.Block, transformation string, encrypt bool, iv, payload []byte, outputBase64 bool) string {
	mode := strings.ToUpper(transformation)
	var output []byte
	switch {
	case strings.Contains(mode, "/ECB/"):
		output = ecb(block, encrypt, payload)
	case strings.Contains(mode, "/CBC/"):
		if iv == nil {
			return ""
		}
		output = cbc(block, encrypt, iv, payload)
	default:
		return ""
	}
	if outputBase64 {
		return base64.StdEncoding.EncodeToString(output)
	}
	return string(output)
}

// ecb applies PKCS5/PKCS7 padding around the raw block cipher.
func ecb(block cipher.Block, encrypt bool, payload []byte) []byte {
	size := block.BlockSize()
	if encrypt {
		payload = pkcs5Pad(payload, size)
	}
	output := make([]byte, len(payload))
	for offset := 0; offset+size <= len(payload); offset += size {
		block.Encrypt(output[offset:offset+size], payload[offset:offset+size])
	}
	if encrypt {
		return output
	}
	return pkcs5Unpad(output)
}

func cbc(block cipher.Block, encrypt bool, iv, payload []byte) []byte {
	size := block.BlockSize()
	if encrypt {
		payload = pkcs5Pad(payload, size)
	} else if len(payload)%size != 0 || len(payload) == 0 {
		return nil
	}
	output := make([]byte, len(payload))
	previous := append([]byte(nil), iv...)
	for offset := 0; offset+size <= len(payload); offset += size {
		chunk := payload[offset : offset+size]
		if encrypt {
			encrypted := make([]byte, size)
			for i := range encrypted {
				encrypted[i] = chunk[i] ^ previous[i]
			}
			block.Encrypt(output[offset:offset+size], encrypted)
			previous = output[offset : offset+size]
			continue
		}
		decrypted := make([]byte, size)
		block.Decrypt(decrypted, chunk)
		for i := range decrypted {
			decrypted[i] ^= previous[i]
		}
		copy(output[offset:offset+size], decrypted)
		previous = chunk
	}
	if encrypt {
		return output
	}
	return pkcs5Unpad(output)
}

// pkcs5Pad pads to the next block boundary; a full block is added when the
// payload already lines up, which is what PKCS5Padding does.
func pkcs5Pad(payload []byte, size int) []byte {
	padding := size - len(payload)%size
	out := make([]byte, len(payload)+padding)
	copy(out, payload)
	for i := len(payload); i < len(out); i++ {
		out[i] = byte(padding)
	}
	return out
}

// pkcs5Unpad removes the padding; a malformed tail is returned unchanged so a
// source that mixed modes still gets its bytes.
func pkcs5Unpad(payload []byte) []byte {
	if len(payload) == 0 {
		return payload
	}
	padding := int(payload[len(payload)-1])
	if padding == 0 || padding > len(payload) {
		return payload
	}
	for _, b := range payload[len(payload)-padding:] {
		if int(b) != padding {
			return payload
		}
	}
	return payload[:len(payload)-padding]
}

// aesTransformation maps a source mode onto a concrete padding.
func aesTransformation(mode string) string {
	switch {
	case strings.HasPrefix(mode, "AES/CBC"):
		return "AES/CBC/PKCS5Padding"
	case strings.HasPrefix(mode, "AES/ECB"):
		return "AES/ECB/PKCS5Padding"
	}
	return mode + "Padding"
}

func desTransformation(mode string) string {
	if strings.HasPrefix(mode, "DESede/CBC") {
		return "DESede/CBC/PKCS5Padding"
	}
	return mode + "Padding"
}

// desEdeKey pads the key to 16 bytes and then expands it to 24, which is what
// Android does for a "two key" triple DES key.
func desEdeKey(key string) []byte {
	bytes := padBytes([]byte(key), desEdeTwoKeySize)
	if len(bytes) != desEdeTwoKeySize {
		return bytes
	}
	expanded := make([]byte, desEdeThreeKey)
	copy(expanded, bytes)
	copy(expanded[desEdeTwoKeySize:], bytes[:desBlockSize])
	return expanded
}

// padBytes zero-fills a value shorter than minLength.
func padBytes(value []byte, minLength int) []byte {
	if len(value) >= minLength {
		return value
	}
	out := make([]byte, minLength)
	copy(out, value)
	return out
}

// ivBytes returns nil for an empty iv, matching getIv.
func ivBytes(iv string, blockSize int) []byte {
	if iv == "" {
		return nil
	}
	return padBytes([]byte(iv), blockSize)
}

// cryptoInput decodes the input according to the base64 flag.
func cryptoInput(input string, base64Input bool) ([]byte, bool) {
	if !base64Input {
		return []byte(input), true
	}
	// Android's Base64.DEFAULT swaps url-safe characters first.
	cleaned := strings.NewReplacer("_", "/", "-", "+").Replace(input)
	data, err := decodeBase64(cleaned)
	if err != nil {
		return nil, false
	}
	return data, true
}

// keySafeHex strips characters that would make hex decoding fail, so a source
// passing a padded key still gets a chance.
func keySafeHex(value string) string {
	trimmed := strings.TrimSpace(value)
	if len(trimmed)%2 != 0 {
		trimmed = trimmed[:len(trimmed)-1]
	}
	return trimmed
}
