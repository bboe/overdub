package device

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

//go:embed keyunwrap.jar
var keyUnwrapJar []byte

const (
	accountDir    = "/data/data/com.amazon.imp"
	encTable      = "encryption_data"
	encKeyName    = "key_encryption_secret"
	accountsTable = "accounts"
	accountTable  = "account_data"
	refreshKey    = "com.amazon.dcp.sso.token.oauth.amazon.refresh_token"
	wrapMarker    = "AES-ECB+"
	keyUnwrapPath = "/data/local/.overdub-keyunwrap.jar"
	keyUnwrapMain = "KeyUnwrap"
)

var (
	accountDBVar = "/data/data/com.amazon.imp/databases/map_data_storage_v2.db"
	keystoreWait = 20 * time.Second
	keystoreEnd  = time.Second
	unwrapKey    = keystoreUnwrap
)

func androidAlexaToken() (string, error) {
	db, err := readSettled(accountDBVar)
	if err != nil {
		return "", err
	}
	wrapped, ok, err := lookupRow(db, encTable, 2, map[int]string{1: encKeyName})
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("%s holds no %s", accountDBVar, encKeyName)
	}
	var accounts []string
	err = eachRow(db, accountsTable, 1, nil, func(id []byte) bool {
		accounts = append(accounts, string(id))
		return false
	})
	if err != nil {
		return "", err
	}
	blob, err := onlyToken(accounts, func(id string) ([]byte, bool, error) {
		return lookupRow(db, accountTable, 3, map[int]string{1: id, 2: refreshKey})
	})
	if err != nil {
		return "", fmt.Errorf("%s: %w", accountDBVar, err)
	}
	aesKey, err := dataKey(string(wrapped))
	if err != nil {
		return "", err
	}
	return aesUnpad(aesKey, blob)
}

const dataKeyLen = 16

func dataKey(stored string) ([]byte, error) {
	body, wrapped := strings.CutPrefix(stored, wrapMarker)
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body))
	if err != nil {
		return nil, fmt.Errorf("the encryption key is neither %s-wrapped nor base64: %w", wrapMarker, err)
	}
	if wrapped {
		return unwrapKey(raw)
	}
	if len(raw) != dataKeyLen {
		return nil, fmt.Errorf("the encryption key is %d bytes, want %d", len(raw), dataKeyLen)
	}
	return raw, nil
}

func onlyToken(accounts []string, token func(id string) ([]byte, bool, error)) ([]byte, error) {
	var blob []byte
	found := 0
	for _, id := range accounts {
		got, ok, err := token(id)
		if err != nil {
			return nil, err
		}
		if ok {
			blob = got
			found++
		}
	}
	switch found {
	case 0:
		return nil, fmt.Errorf("none of %d accounts holds a %s: this Echo is registered to none", len(accounts), refreshKey)
	case 1:
		return blob, nil
	}
	return nil, fmt.Errorf("%d accounts hold a %s, and nothing says which is this Echo's", found, refreshKey)
}

func aesUnpad(key, blob []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("the unwrapped key is not an AES key: %w", err)
	}
	bs := block.BlockSize()
	if len(blob) < 2*bs || len(blob)%bs != 0 {
		return "", fmt.Errorf("the token blob is %d bytes, not whole AES blocks over an IV", len(blob))
	}
	iv, ct := blob[:bs], blob[bs:]
	pt := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(pt, ct)
	pad := int(pt[len(pt)-1])
	if pad < 1 || pad > bs || pad > len(pt) {
		return "", errors.New("the decrypted token has no valid padding; the key is wrong")
	}
	for _, b := range pt[len(pt)-pad:] {
		if int(b) != pad {
			return "", errors.New("the decrypted token has no valid padding; the key is wrong")
		}
	}
	return string(pt[:len(pt)-pad]), nil
}

func stageOnce(path string, body []byte) error {
	if Trusted(path, body) {
		return nil
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		return err
	}
	return os.Chmod(path, 0o644)
}

func keystoreUnwrap(rawWrapped []byte) ([]byte, error) {
	info, err := os.Stat(accountDir)
	if err != nil {
		return nil, fmt.Errorf("the account app is not installed: %w", err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, errors.New("cannot read the account app's uid")
	}
	if err := stageOnce(keyUnwrapPath, keyUnwrapJar); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), keystoreWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, appProcessPath, "/data/local/tmp", keyUnwrapMain)
	cmd.Env = append(os.Environ(), "CLASSPATH="+keyUnwrapPath)
	cmd.Stdin = bytes.NewReader(rawWrapped)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	cmd.WaitDelay = keystoreEnd
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL, Credential: &syscall.Credential{
		Uid: st.Uid, Gid: st.Gid,
		Groups: []uint32{st.Gid, 3003},
	}}
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("the keystore helper failed: %w: %s", err, bytes.TrimSpace(errOut.Bytes()))
	}
	key := out.Bytes()
	if len(key) != 16 && len(key) != 32 {
		return nil, fmt.Errorf("the keystore helper returned %d bytes, not an AES key", len(key))
	}
	return key, nil
}
