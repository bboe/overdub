package device

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var testAESKey = []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}

func useV2DB(t *testing.T, fixture string) {
	t.Helper()
	old, oldUnwrap := accountDBVar, unwrapKey
	t.Cleanup(func() { accountDBVar, unwrapKey = old, oldUnwrap })
	db, err := os.ReadFile(filepath.Join("testdata", fixture))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "map_data_storage_v2.db")
	if err := os.WriteFile(path, db, 0o600); err != nil {
		t.Fatal(err)
	}
	accountDBVar = path
}

func TestTheAndroidTokenIsDecryptedWithTheKeystoreKey(t *testing.T) {
	useV2DB(t, "token-v2.db")
	var gotWrapped []byte
	unwrapKey = func(raw []byte) ([]byte, error) {
		gotWrapped = raw
		return testAESKey, nil
	}
	token, err := androidAlexaToken()
	if err != nil {
		t.Fatal(err)
	}
	if want := "Atnr|" + repeat("0123456789abcdef", 22)[:348]; token != want {
		t.Errorf("token = %q, want the stored refresh token", token)
	}
	if want := base64.StdEncoding.EncodeToString([]byte(repeat("opaque-wrapped-key", 14))); string(gotWrapped) != mustDecode(t, want) {
		t.Errorf("the keystore helper was handed the wrong wrapped-key bytes")
	}
}

func TestAnUnwrappedDataKeyNeedsNoKeystore(t *testing.T) {
	old := unwrapKey
	t.Cleanup(func() { unwrapKey = old })
	unwrapKey = func([]byte) ([]byte, error) {
		t.Error("the keystore was asked for a key that is not wrapped")
		return nil, nil
	}
	key, err := dataKey(base64.StdEncoding.EncodeToString(testAESKey) + "\n")
	if err != nil || !bytes.Equal(key, testAESKey) {
		t.Errorf("dataKey = %v, %v, want the stored key", key, err)
	}
	if _, err := dataKey("AES-GCM+AAAA"); err == nil {
		t.Error("a marker nobody knows was read as a key")
	}
}

func TestTheHelperIsStagedOnlyWhenItDiffers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keyunwrap.jar")
	if err := os.WriteFile(path, []byte("older"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := stageOnce(path, []byte("jar")); err != nil || !Trusted(path, []byte("jar")) {
		t.Fatalf("an older helper was not replaced: %v", err)
	}
	past := time.Unix(1_000_000_000, 0)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	if err := stageOnce(path, []byte("jar")); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(past) {
		t.Error("a helper already in place was written again, on every command")
	}
}

func TestAWrongKeyIsCaughtByThePadding(t *testing.T) {
	useV2DB(t, "token-v2.db")
	unwrapKey = func([]byte) ([]byte, error) { return bytes.Repeat([]byte{9}, 16), nil }
	if _, err := androidAlexaToken(); err == nil {
		t.Error("a wrong key decrypted to garbage and was returned as a token")
	}
}

func TestABlobThatIsNotAPaddedTokenIsAnError(t *testing.T) {
	block, err := aes.NewCipher(testAESKey)
	if err != nil {
		t.Fatal(err)
	}
	seal := func(last ...byte) []byte {
		plain := bytes.Repeat([]byte{'t'}, 16)
		copy(plain[16-len(last):], last)
		blob := make([]byte, 32)
		cipher.NewCBCEncrypter(block, blob[:16]).CryptBlocks(blob[16:], plain)
		return blob
	}
	if token, err := aesUnpad(testAESKey, seal(2, 2)); err != nil || token != "tttttttttttttt" {
		t.Fatalf("a good blob read as %q, %v", token, err)
	}
	for name, blob := range map[string][]byte{
		"empty":            nil,
		"only an IV":       make([]byte, 16),
		"not whole blocks": make([]byte, 33),
		"a pad of 0":       seal(0),
		"a pad of 17":      seal(17),
		"a mixed pad":      seal(1, 2),
	} {
		if token, err := aesUnpad(testAESKey, blob); err == nil {
			t.Errorf("%s: read as the token %q", name, token)
		}
	}
}

func TestTheTokenIsTheOnlyListedAccounts(t *testing.T) {
	for _, tt := range []struct {
		accounts []string
		want     string
	}{
		{[]string{"A"}, "a"},
		{[]string{"NONE", "A"}, "a"},
		{[]string{"A", "B"}, ""},
		{[]string{"NONE"}, ""},
		{nil, ""},
	} {
		got, err := onlyToken(tt.accounts, func(id string) ([]byte, bool, error) {
			blob, ok := map[string]string{"A": "a", "B": "b"}[id]
			return []byte(blob), ok, nil
		})
		if string(got) != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("%q: %q, %v; want %q", tt.accounts, got, err, tt.want)
		}
	}
}

func TestAStoreWithoutTheTokenIsUnregistered(t *testing.T) {
	useV2DB(t, "gateway-amazon.db")
	unwrapKey = func([]byte) ([]byte, error) { return testAESKey, nil }
	if _, err := androidAlexaToken(); err == nil {
		t.Error("a store with no account_data read as a token")
	}
}

func repeat(s string, n int) string {
	out := ""
	for range n {
		out += s
	}
	return out
}

func mustDecode(t *testing.T, s string) string {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
