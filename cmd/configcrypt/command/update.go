package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/Ak-Army/cli"

	"github.com/Ak-Army/config/crypto"
)

// errKIDLine refuses a kid that its own keyring line would not give back.
var errKIDLine = errors.New("the keyring would not read it back as a key id")

func init() {
	cli.RootCommand().AddCommand("update", &update{})
}

type update struct {
	Base
	KID string `flag:"kid, key Id"`
}

func (c *update) Help() string {
	return `Usage: configcrypt update -key {path} [-kid {kid}]`
}

func (c *update) Synopsis() string {
	return "Update keyring file with a newly created key"
}

func (c *update) Run(_ context.Context) error {
	if c.KID == "" {
		c.KID = defaultKID()
	}
	if !readsAsKID(c.KID) {
		return c.refuse(errKIDLine)
	}
	current, mode, err := c.readKeyring()
	if err != nil {
		return err
	}
	entry, err := newKeyEntry(c.KID)
	if err != nil {
		return err
	}
	data := appendLine(current, entry)
	if err := c.validate(data); err != nil {
		return err
	}
	if err := writeFileAtomic(c.Key, data, mode); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "kid %s appended as inactive; move its line to the top to activate it\n", c.KID)
	return nil
}

// readsAsKID reports whether the keyring parser reads kid back unchanged from
// its line: it holds no '#' that starts a comment, no ':' that ends the kid and
// no whitespace that the parser trims or splits lines on.
func readsAsKID(kid string) bool {
	return !strings.ContainsFunc(kid, func(r rune) bool {
		return r == '#' || r == ':' || unicode.IsSpace(r)
	})
}

// refuse returns the error of a kid the keyring cannot take, wrapping its cause.
func (c *update) refuse(cause error) error {
	return fmt.Errorf("kid %q already exists or is invalid, pass -kid: %w", c.KID, cause)
}

// readKeyring returns the content and the permission bits of the keyring, those
// of the symlink target when the keyring is a link.
func (c *update) readKeyring() ([]byte, os.FileMode, error) {
	info, err := os.Stat(c.Key)
	if err != nil {
		return nil, 0, err
	}
	content, err := os.ReadFile(c.Key)
	if err != nil {
		return nil, 0, err
	}
	return content, info.Mode().Perm(), nil
}

// appendLine appends line to content on a line of its own, also when the last
// line of content has no line break.
func appendLine(content, line []byte) []byte {
	if len(content) > 0 && !bytes.HasSuffix(content, []byte("\n")) {
		content = append(content, '\n')
	}
	return append(content, line...)
}

// validate loads data as a keyring from a temp file next to the keyring (the
// symlink target), so a key the keyring could not load (a duplicate or invalid
// kid) is refused before the keyring itself is touched.
func (c *update) validate(data []byte) error {
	target, err := filepath.EvalSymlinks(c.Key)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), tempPattern)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := writeAndClose(tmp, data, keyringMode); err != nil {
		return err
	}
	if _, err := crypto.New(tmp.Name(), keyParser); err != nil {
		return c.refuse(err)
	}
	return nil
}
