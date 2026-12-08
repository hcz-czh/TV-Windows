package configdecode

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

func TestPlainJSON(t *testing.T) {
	body := `{"sites":[{"key":"a","api":"https://a.test/api.php/provide/vod"}]}`
	got, err := Verify("https://sub.test/config.json", body)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got != body {
		t.Fatalf("got %q, want unchanged", got)
	}
}

func TestPlainJSONWithLeadingSpace(t *testing.T) {
	body := "\n\t {\"sites\":[]}"
	got, err := Verify("", body)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got != body {
		t.Fatalf("got %q, want unchanged", got)
	}
}

func TestEmpty(t *testing.T) {
	if _, err := Verify("", "   \n\t "); err != ErrEmpty {
		t.Fatalf("got %v, want ErrEmpty", err)
	}
}

func TestBase64(t *testing.T) {
	inner := `{"sites":[{"key":"b64"}]}`
	body := "AbCd1234**" + base64.StdEncoding.EncodeToString([]byte(inner))
	got, err := Verify("https://sub.test/x.json", body)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got != inner {
		t.Fatalf("got %q, want %q", got, inner)
	}
}

func TestBase64WithWhitespaceAndMissingPadding(t *testing.T) {
	inner := `{"sites":[]}`
	enc := base64.StdEncoding.EncodeToString([]byte(inner))
	enc = strings.TrimRight(enc, "=")
	// splice newlines in, as some servers wrap long lines
	body := "ZZZZ9999**" + enc[:4] + "\r\n" + enc[4:]
	got, err := Verify("", body)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got != inner {
		t.Fatalf("got %q, want %q", got, inner)
	}
}

func TestBase64NoPrefixMatch(t *testing.T) {
	// "**" present but no eight alnum characters before it: the body is
	// left as it is, matching the Java version's behaviour of returning
	// the input when the pattern does not match.
	body := "**abcdef"
	got, err := Verify("", body)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got != body {
		t.Fatalf("got %q, want unchanged", got)
	}
}

// buildCBC builds the same layout Android's Decoder accepts:
//
//	hex("$#" + key + "#$" + raw ciphertext + iv13)
//
// The ciphertext is raw bytes inside the payload, and the whole payload is
// hex-encoded once. Decoder.cbc slices the ciphertext out of the hex body
// by character position, which is only equivalent to slicing the decoded
// bytes when the payload is laid out this way. An earlier version of this
// fixture hex-encoded the ciphertext too, which hid that bug.
//
// The IV is literally 13 characters in the body; Decoder.padEnd appends
// three '0' to reach a 16-byte AES block, so the cipher must be built with
// that padded value.
//
// Decoder.cbc lowercases the whole hex-decoded string before slicing out
// the key, so the cipher must be built from the lowercased key.
func buildCBC(t *testing.T, key, iv13, plain string) string {
	t.Helper()
	if len(iv13) != 13 {
		t.Fatalf("test iv must be 13 bytes, got %d", len(iv13))
	}
	block, err := aes.NewCipher([]byte(padEnd(strings.ToLower(key))))
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	pad := block.BlockSize() - len(plain)%block.BlockSize()
	buf := []byte(plain + strings.Repeat(string(rune(pad)), pad))
	out := make([]byte, len(buf))
	cipher.NewCBCEncrypter(block, []byte(padEnd(iv13))).CryptBlocks(out, buf)
	payload := append([]byte("$#"+key+"#$"), out...)
	payload = append(payload, []byte(iv13)...)
	return hex.EncodeToString(payload)
}

func TestCBC(t *testing.T) {
	plain := `{"sites":[{"key":"cbc","name":"加密源"}]}`
	body := buildCBC(t, "mykey", "0102030405060", plain)

	// The real bodies start with "2423" because they are the hex encoding
	// of an ASCII string beginning "$#"; assert that property so the
	// fixture matches production traffic.
	if !strings.HasPrefix(body, "2423") {
		t.Fatalf("fixture does not start with 2423: %q", body[:8])
	}

	got, err := Verify("", body)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got != plain {
		t.Fatalf("got %q, want %q", got, plain)
	}
}

func TestCBCUpperHexKey(t *testing.T) {
	// Decoder.cbc lowercases the decoded body, so an upper-case key on the
	// wire is decrypted with its lower-case form. Assert that quirk.
	plain := `{"sites":[]}`
	body := buildCBC(t, "ABCDEF", "1112131415161", plain)
	got, err := Verify("", body)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got != plain {
		t.Fatalf("got %q, want %q", got, plain)
	}
}

func TestCBCUpperHexCiphertext(t *testing.T) {
	// Ciphertext hex in upper case must still decode.
	plain := `{"sites":[{"key":"up"}]}`
	body := buildCBC(t, "k", "0102030405060", plain)
	got, err := Verify("", strings.ToUpper(body))
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got != plain {
		t.Fatalf("got %q, want %q", got, plain)
	}
}

func TestCBCBroken(t *testing.T) {
	// Too short to hold delimiters plus a 13-character IV.
	body := hex.EncodeToString([]byte("$##$abcd"))
	if _, err := Verify("", body); err == nil {
		t.Fatal("want error for malformed CBC body")
	}
}

func TestFixRelativeScript(t *testing.T) {
	body := `{"spider":"./spider.js?md5=abc"}`
	got, err := Verify("https://cdn.test/tv/config.json", body)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	want := `{"spider":"https://cdn.test/tv/spider.js?md5=abc"}`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestFixParentRelativeScript(t *testing.T) {
	body := `{"spider":"../lib/spider.js?md5=abc"}`
	got, err := Verify("https://cdn.test/tv/sub/config.json", body)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	// "../" resolves to "https://cdn.test/tv/" because the base directory
	// is /tv/sub/; the filename is appended to that directory.
	want := `{"spider":"https://cdn.test/tv/lib/spider.js?md5=abc"}`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestFixKeepsAbsolute(t *testing.T) {
	body := `{"spider":"https://other.test/spider.js?md5=abc"}`
	got, err := Verify("https://cdn.test/tv/config.json", body)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got != body {
		t.Fatalf("got %q, want unchanged", got)
	}
}

func TestFixLooseRelative(t *testing.T) {
	// Matches Android: a bare "./" anywhere in the body is rewritten,
	// because the loose passes run over the whole text.
	body := `{"js":"./a.js"}`
	got := Fix("https://cdn.test/tv/config.json", body)
	want := `{"js":"https://cdn.test/tv/a.js"}`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestIsObfuscated(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{`{"a":1}`, false},
		{"  {\"a\":1}", false},
		{"AbCd1234**eyJ9", true},
		{"2423aabbcc", true},
		{"random text", false},
	}
	for _, c := range cases {
		if got := IsObfuscated(c.in); got != c.want {
			t.Errorf("IsObfuscated(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestPadEnd(t *testing.T) {
	if got := padEnd("abc"); got != "abc0000000000000" {
		t.Errorf("padEnd short = %q", got)
	}
	if got := padEnd("0123456789abcdef"); got != "0123456789abcdef" {
		t.Errorf("padEnd exact = %q", got)
	}
	long := "0123456789abcdef01234567"
	if got := padEnd(long); got != long {
		t.Errorf("padEnd long = %q", got)
	}
}

func TestCBCWithBanner(t *testing.T) {
	// Real subscriptions open with a "//" banner, which Gson's lenient
	// parser on Android reads as a comment. The banner must not stop the
	// body from being parsed.
	plain := "//作者：某某\n//仅供学习\n\n{\"sites\":[{\"key\":\"a\"}]}"
	body := buildCBC(t, "k", "0102030405060", plain)
	got, err := Verify("", body)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	want := "{\"sites\":[{\"key\":\"a\"}]}"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestStripPreambleLeavesAJSONObjectAlone(t *testing.T) {
	body := "\n\n  {\"sites\":[]}"
	if got := stripPreamble(body); got != body {
		t.Fatalf("preamble pass changed a clean body: %q", got)
	}
}
