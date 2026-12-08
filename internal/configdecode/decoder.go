// Package configdecode implements the transport-layer decoding of TV
// subscription bodies, mirroring catvod/utils/Decoder.java.
//
// A subscription body arrives as one of:
//
//	plain JSON object      -> use as is (after reference fixing)
//	"XXXXXXXX**<base64>"   -> 8 alnum chars, two stars, then base64 JSON
//	"2423...$#key#$...iv"  -> AES-128-CBC, parameters embedded in the body
//	anything else          -> use as is
package configdecode

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// ErrEmpty is returned for an empty body.
var ErrEmpty = errors.New("configdecode: empty body")

// ErrDecode is returned when an obfuscated body cannot be decoded.
var ErrDecode = errors.New("configdecode: decode failed")

var (
	// base64Prefix matches the eight-character prefix before "**", the
	// same expression Decoder.BASE64_PREFIX uses.
	base64Prefix = regexp.MustCompile(`[A-Za-z0-9]{8}\*\*`)

	// jsURI matches a quoted "./x.js?..." or "../x.js?..." reference, the
	// same expression Decoder.JS_URI uses.
	jsURI = regexp.MustCompile(`"(\.|\.\.)/(.?|.+?)\.js\?(.?|.+?)"`)
)

// Verify decodes a subscription body. base is the URL the body came from,
// used to resolve relative references. The returned body is always
// reference-fixed.
func Verify(base string, data string) (string, error) {
	if strings.TrimSpace(data) == "" {
		return "", ErrEmpty
	}
	if isJSONObject(data) {
		return Fix(base, data), nil
	}
	if strings.Contains(data, "**") {
		decoded, err := decodeBase64(data)
		if err != nil {
			return "", err
		}
		data = decoded
	}
	if strings.HasPrefix(data, "2423") {
		decoded, err := decodeCBC(removeSpace(data))
		if err != nil {
			return "", err
		}
		data = decoded
	}
	return Fix(base, stripPreamble(data)), nil
}

// stripPreamble drops the lines before the opening brace.
//
// Subscriptions routinely open with a "//" banner crediting the author, and
// Gson's lenient parser — what Android hands these bodies to — reads a
// comment there. encoding/json does not, so the line is dropped here
// instead of making every caller parse leniently. A body that already
// starts with '{' is returned untouched.
func stripPreamble(data string) string {
	trimmed := strings.TrimPrefix(data, "\uFEFF")
	first := strings.IndexByte(trimmed, '{')
	if first < 0 {
		return data
	}
	// Only text that holds no brace before it can be preamble, so a body
	// with an early brace keeps its whitespace exactly as it came.
	if strings.TrimSpace(trimmed[:first]) == "" {
		return data
	}
	return trimmed[first:]
}

// isJSONObject reports whether data is a JSON object literal: its first
// non-space byte is '{'. A leading UTF-8 BOM is skipped.
func isJSONObject(data string) bool {
	t := strings.TrimPrefix(data, "\uFEFF")
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case ' ', '\t', '\r', '\n':
			continue
		default:
			return t[i] == '{'
		}
	}
	return false
}

func removeSpace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\r', '\n':
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// decodeBase64 drops the "<8 alnum>**" prefix and decodes the rest as
// standard base64, ignoring characters outside the alphabet.
func decodeBase64(data string) (string, error) {
	loc := base64Prefix.FindStringIndex(data)
	if loc == nil || loc[1] == len(data) {
		return data, nil
	}
	raw, err := base64Loose(data[loc[1]:])
	if err != nil {
		return "", fmt.Errorf("%w: base64: %v", ErrDecode, err)
	}
	return string(raw), nil
}

// base64Loose decodes standard base64 while ignoring any character that
// is not part of the alphabet, as Android's Base64.DEFAULT does with
// whitespace, and tolerating missing padding.
func base64Loose(s string) ([]byte, error) {
	var clean strings.Builder
	clean.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isAlnum(c) || c == '+' || c == '/' || c == '=' || c == '-' || c == '_' {
			clean.WriteByte(c)
		}
	}
	out := clean.String()
	// URL-safe alphabet to standard.
	out = strings.NewReplacer("-", "+", "_", "/").Replace(out)
	if m := len(out) % 4; m != 0 {
		out += strings.Repeat("=", 4-m)
	}
	return base64.StdEncoding.DecodeString(out)
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// decodeCBC decodes the "2423..." AES-CBC form.
//
// The body is the hex encoding of an ASCII string laid out as
//
//	"$#" + key + "#$" + hex(ciphertext) + iv(13 chars)
//
// so hexDecoding the body gives that ASCII string, and the ciphertext is
// the hex run between "#$" and the trailing 13-character IV.
func decodeCBC(body string) (string, error) {
	outer, err := hexDecode(body)
	if err != nil {
		return "", fmt.Errorf("%w: cbc hex: %v", ErrDecode, err)
	}
	decoded := strings.ToLower(string(outer))

	ks := strings.Index(decoded, "$#")
	ke := strings.Index(decoded, "#$")
	if ks < 0 || ke < 0 || ke <= ks+2 {
		return "", fmt.Errorf("%w: cbc: missing delimiters", ErrDecode)
	}
	if len(decoded) <= 13 {
		return "", fmt.Errorf("%w: cbc: body too short", ErrDecode)
	}

	key := padEnd(decoded[ks+2 : ke])
	iv := padEnd(decoded[len(decoded)-13:])

	// The ciphertext is sliced from the hex body, not from the bytes it
	// decodes to: Decoder.cbc does
	//
	//	data.substring(data.indexOf("2324") + 4, data.length() - 26)
	//
	// where data is still the hex string. "2324" is the hex of "#$", so
	// the slice starts right after the key and stops 13 bytes (26 hex
	// characters) before the end, leaving the IV out. Slicing the decoded
	// bytes instead only works when the body was hex-encoded twice, which
	// real subscriptions do not do.
	lowered := strings.ToLower(removeSpace(body))
	start := strings.Index(lowered, "2324")
	if start < 0 || len(lowered) <= start+4+26 {
		return "", fmt.Errorf("%w: cbc: body too short", ErrDecode)
	}
	ctHex := lowered[start+4 : len(lowered)-26]
	ct, err := hexDecode(ctHex)
	if err != nil {
		return "", fmt.Errorf("%w: cbc ciphertext: %v", ErrDecode, err)
	}
	plain, err := aesCBCDecrypt(ct, []byte(key), []byte(iv))
	if err != nil {
		return "", fmt.Errorf("%w: cbc: %v", ErrDecode, err)
	}
	return string(plain), nil
}

// hexDecode decodes hex, tolerating odd length by ignoring the last
// nibble, and accepting both cases.
func hexDecode(s string) ([]byte, error) {
	if len(s)%2 != 0 {
		s = s[:len(s)-1]
	}
	return hex.DecodeString(s)
}

// padEnd pads s with '0' to 16 bytes, as Decoder.padEnd does. Longer
// values are kept as they are so a 24- or 32-byte key still yields
// AES-192/256.
func padEnd(s string) string {
	if len(s) >= 16 {
		return s
	}
	return s + strings.Repeat("0", 16-len(s))
}

func aesCBCDecrypt(data, key, iv []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	if len(iv) != block.BlockSize() {
		return nil, fmt.Errorf("iv length %d, want %d", len(iv), block.BlockSize())
	}
	if len(data) == 0 || len(data)%block.BlockSize() != 0 {
		return nil, fmt.Errorf("ciphertext length %d not a multiple of %d", len(data), block.BlockSize())
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	return pkcs7Unpad(out, block.BlockSize())
}

// pkcs7Unpad removes PKCS#5/#7 padding. A buffer whose padding is
// malformed is returned whole, which is what Java's doFinal would have
// rejected; being lenient keeps partial bodies usable.
func pkcs7Unpad(b []byte, blockSize int) ([]byte, error) {
	if len(b) == 0 {
		return nil, errors.New("empty plaintext")
	}
	n := int(b[len(b)-1])
	if n == 0 || n > blockSize || n > len(b) {
		return b, nil
	}
	for _, c := range b[len(b)-n:] {
		if int(c) != n {
			return b, nil
		}
	}
	return b[:len(b)-n], nil
}

// Fix rewrites relative script references in a configuration body so
// they become absolute against base. It mirrors Decoder.fix:
//
//	"./x.js?..."  -> absolute
//	"../x.js?..." -> absolute
//	remaining "../" -> resolved
//	remaining "./"  -> resolved
//	__JS1__ / __JS2__ -> literal "./" / "../"
//
// The Android version does this on the raw text, which can also rewrite
// prose containing "./". We keep the same order so behaviour matches,
// but only the quoted-script pass uses a pattern, and the two loose
// passes are applied to the whole body exactly as Android does.
func Fix(base, data string) string {
	if base == "" {
		return data
	}
	data = jsURI.ReplaceAllStringFunc(data, func(m string) string {
		t := strings.Replace(m, `"./`, `"`+resolve(base, "./"), 1)
		t = strings.Replace(t, `"../`, `"`+resolve(base, "../"), 1)
		t = strings.Replace(t, "./", "__JS1__", -1)
		t = strings.Replace(t, "../", "__JS2__", -1)
		return t
	})
	if strings.Contains(data, "../") {
		data = strings.Replace(data, "../", resolve(base, "../"), -1)
	}
	if strings.Contains(data, "./") {
		data = strings.Replace(data, "./", resolve(base, "./"), -1)
	}
	if strings.Contains(data, "__JS1__") {
		data = strings.Replace(data, "__JS1__", "./", -1)
	}
	if strings.Contains(data, "__JS2__") {
		data = strings.Replace(data, "__JS2__", "../", -1)
	}
	return data
}

// resolve joins reference onto base following RFC 3986, as
// UriUtil.resolve does. For "./" and "../" this yields the base
// directory, with and without its parent segment.
func resolve(base, reference string) string {
	b, err := url.Parse(base)
	if err != nil {
		return reference
	}
	r, err := url.Parse(reference)
	if err != nil {
		return reference
	}
	out := b.ResolveReference(r).String()
	// Android keeps "./" and "../" as directory prefixes rather than
	// collapsing to the directory itself; JS loaders concatenate the
	// remaining filename, so both forms work. Trailing-slash form is the
	// one that concatenates correctly.
	if strings.HasPrefix(reference, ".") && !strings.HasSuffix(out, "/") {
		out += "/"
	}
	return out
}

// IsObfuscated reports whether a body needs decoding, for callers that
// want to decide before fetching more.
func IsObfuscated(data string) bool {
	if isJSONObject(data) {
		return false
	}
	return strings.Contains(data, "**") || strings.HasPrefix(removeSpace(data), "2423")
}

// Equal reports whether two bodies are byte-identical after normalising
// whitespace, handy in tests.
func Equal(a, b string) bool {
	return bytes.Equal([]byte(removeSpace(a)), []byte(removeSpace(b)))
}
