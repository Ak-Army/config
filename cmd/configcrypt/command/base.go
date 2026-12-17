package command

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Ak-Army/config/crypto"
	"github.com/Ak-Army/config/crypto/aesgcm"
)

const (
	// tempPattern names the temp files a command writes next to its target.
	tempPattern = ".configcrypt-*"
	// keyringMode is the mode of a keyring file the commands write.
	keyringMode os.FileMode = 0o600
	// defaultKIDPrefix and defaultKIDLayout build the default key id, kid-<YYYYMMDD>.
	defaultKIDPrefix = "kid-"
	defaultKIDLayout = "20060102"
)

// errInvalidKID refuses a kid that crypto.ValidKeyID rejects: the keyring could not load it.
var errInvalidKID = errors.New("a key id holds only letters, digits, '.', '_' and '-'")

type Base struct {
	Key string `flag:"key, required, key to the keyring file"`
}

// lineOf returns the 1-based number of the line of content that offset falls on.
func lineOf(content []byte, offset int) int {
	return bytes.Count(content[:offset], []byte("\n")) + 1
}

// keyParser turns the raw key material of a keyring entry into its AES-256-GCM cipher.
func keyParser(key []byte) (crypto.Decrypter, error) {
	return aesgcm.New(key)
}

// defaultKID is the key id of a new key when -kid is not given.
func defaultKID() string {
	return defaultKIDPrefix + time.Now().Format(defaultKIDLayout)
}

// newKeyEntry generates a fresh random key and returns its keyring line.
func newKeyEntry(kid string) ([]byte, error) {
	key := make([]byte, aesgcm.KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return fmt.Appendf(nil, "%s: %s\n", kid, base64.StdEncoding.EncodeToString(key)), nil
}

// writeFileAtomic replaces the existing file at path with data and mode
// through a temp file renamed over it, so a reader never sees a half-written
// file. A symlink at path stays a link: the file it points to is replaced.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), tempPattern)
	if err != nil {
		return err
	}
	if err := writeAndClose(tmp, data, mode); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), target); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// writeAndClose writes data to f, sets its mode, flushes it to disk and closes it.
func writeAndClose(f *os.File, data []byte, mode os.FileMode) error {
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
