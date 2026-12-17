package command

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Ak-Army/cli"

	"github.com/Ak-Army/config/crypto"
)

// keyringDirMode is the mode of the directories create makes for a keyring.
const keyringDirMode os.FileMode = 0o700

func init() {
	cli.RootCommand().AddCommand("create", &create{})
}

type create struct {
	Base
	KID   string `flag:"kid, key Id"`
	Force bool   `flag:"force, overwrite an existing keyring file"`
}

func (c *create) Help() string {
	return `Usage: configcrypt create -key {path} [-kid {kid}] [-force]`
}

func (c *create) Synopsis() string {
	return "Create a new keyring file"
}

func (c *create) Run(_ context.Context) error {
	if c.KID == "" {
		c.KID = defaultKID()
	}
	if !crypto.ValidKeyID(c.KID) {
		return fmt.Errorf("kid %q is invalid, pass -kid: %w", c.KID, errInvalidKID)
	}
	if err := os.MkdirAll(filepath.Dir(c.Key), keyringDirMode); err != nil {
		return err
	}
	entry, err := newKeyEntry(c.KID)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(c.Key, c.openFlags(), keyringMode)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("keyring %s already exists, pass -force to overwrite it", c.Key)
	}
	if err != nil {
		return err
	}
	return writeAndClose(f, entry, keyringMode)
}

// openFlags opens the keyring for writing: a new file only, or with -force
// an existing one truncated.
func (c *create) openFlags() int {
	if c.Force {
		return os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	return os.O_WRONLY | os.O_CREATE | os.O_EXCL
}
