package command

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/Ak-Army/cli"

	"github.com/Ak-Army/config/crypto"
)

// decryptedMode is the mode of a config decrypt -write rewrites: it then holds
// plaintext secrets.
const decryptedMode os.FileMode = 0o600

// errUnmarkable refuses a value that decrypt -write cannot write as a marker
// encrypt -file can encrypt again.
var errUnmarkable = errors.New(`encrypt -file could not encrypt its PLAIN(...) marker again: the plaintext holds ` +
	`\, ", ', ), PLAIN(, ENC( or a line break, or the text after the marker on its line holds a ')' ` +
	`or does not start with a quote, ',', '}', ']', whitespace or the line end`)

func init() {
	cli.RootCommand().AddCommand("decrypt", &decrypt{})
}

type decrypt struct {
	Base
	File  string `flag:"file, file to decrypt"`
	In    string `flag:"in, string to decrypt"`
	Write bool   `flag:"write, turn every ENC(...) value of the file back into a PLAIN(...) marker in place, mode 0600"`
}

func (c *decrypt) Help() string {
	return `Usage: configcrypt decrypt -key {path} (-in {ENC(...)} | -file {path} [-write])

Decrypts a single ENC(...) value (-in) and prints its plaintext, or prints a
whole config (-file) with every ENC(...) value decrypted. With -write the file
is rewritten in place instead: every ENC(...) value turns back into a
PLAIN(<value>) marker, which encrypt -file encrypts again, and the file gets
mode 0600. A value whose marker encrypt -file could not encrypt again fails the
run with its line and kid, and the file stays untouched.`
}

func (c *decrypt) Synopsis() string {
	return "Decrypt a file or string"
}

func (c *decrypt) Run(_ context.Context) error {
	cryp, err := crypto.New(c.Key, keyParser)
	if err != nil {
		return err
	}
	if c.In != "" {
		return printValue(cryp, c.In)
	}
	content, err := os.ReadFile(c.File)
	if err != nil {
		return err
	}
	if c.Write {
		return c.writeMarked(cryp, content)
	}
	return printFile(cryp, content)
}

// printValue prints the plaintext of a single ENC(...) value.
func printValue(cryp *crypto.Crypto, value string) error {
	if !cryp.IsEncrypted(value) {
		return errors.New("value is not in ENC(...) format")
	}
	plain, err := cryp.DecryptValue(value)
	if err != nil {
		return err
	}
	fmt.Println(plain)
	return nil
}

// printFile prints content with every ENC(...) value replaced by its plaintext.
func printFile(cryp *crypto.Crypto, content []byte) error {
	out, _, err := replaceEnvelopes(cryp, content, decrypted(cryp))
	if err != nil {
		return err
	}
	fmt.Println(string(out))
	return nil
}

// writeMarked rewrites the file with every ENC(...) value turned back into a
// PLAIN(...) marker, checked with the rule of encrypt -file, so that it can
// always encrypt the file again.
func (c *decrypt) writeMarked(cryp *crypto.Crypto, content []byte) error {
	out, done, err := replaceEnvelopes(cryp, content, marked(cryp))
	if err != nil {
		return err
	}
	if bad, found := firstAmbiguous(out, findMarkers(out)); found {
		return ambiguousWritten(out, bad, done)
	}
	return writeFileAtomic(c.File, out, decryptedMode)
}

// ambiguousWritten names the line of the ambiguous marker at offset of
// content, and the kid of the envelope it replaced when decrypt -write wrote it.
func ambiguousWritten(content []byte, offset int, done []replacement) error {
	line := lineOf(content, offset)
	for _, r := range done {
		if r.offset == offset {
			return fmt.Errorf("line %d: kid %s: %w", line, r.kid, errUnmarkable)
		}
	}
	return fmt.Errorf("line %d: %w", line, errAmbiguousMarker)
}

// decrypted turns an envelope into its plaintext.
func decrypted(cryp *crypto.Crypto) envelopeReplacer {
	return func(envelope string) ([]byte, error) {
		plain, err := cryp.DecryptValue(envelope)
		return []byte(plain), err
	}
}

// marked turns an envelope into its plaintext wrapped in the PLAIN(...)
// marker, unless a marker cannot carry the plaintext.
func marked(cryp *crypto.Crypto) envelopeReplacer {
	return func(envelope string) ([]byte, error) {
		plain, err := cryp.DecryptValue(envelope)
		if err != nil {
			return nil, err
		}
		if !markable(plain) {
			kid, _, _ := cryp.DecodeValue(envelope) // DecryptValue has decoded it already
			return nil, fmt.Errorf("kid %s: %w", kid, errUnmarkable)
		}
		return []byte(crypto.PlainPrefix + plain + plainClose), nil
	}
}
