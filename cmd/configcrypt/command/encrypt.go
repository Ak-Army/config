package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/Ak-Army/cli"

	"github.com/Ak-Army/config/crypto"
)

func init() {
	cli.RootCommand().AddCommand("encrypt", &encrypt{})
}

// encPattern matches an ENC(...) envelope. Neither a kid nor base64 holds
// whitespace, so a match never spans lines.
var encPattern = regexp.MustCompile(regexp.QuoteMeta(crypto.EncPrefix) + `[^)\s]*\)`)

// plainPattern matches a PLAIN(<value>) marker up to the first ')' that a
// character closing the config value follows (or the line end), so several
// markers may share a line, as in a minified JSON document.
var plainPattern = regexp.MustCompile(`(?m)` + regexp.QuoteMeta(crypto.PlainPrefix) + `(.*?)\)(["',\s}\]]|$)`)

const (
	// plainClose closes the value of a PLAIN(...) marker.
	plainClose = ")"
	// unmarkableChars may not occur in the value of a marker, and neither may
	// crypto.PlainPrefix or crypto.EncPrefix. The marker is replaced as text,
	// so an escape or a quote of the config format would be encrypted as it
	// stands in the file, a ')', a line break or another marker would end it
	// in the wrong place, and the re-key pass would take an envelope in it.
	unmarkableChars = "\\\"')\n\r"
	// stdinIn is the -in value that reads the value to encrypt from stdin.
	stdinIn = "-"
	// argvWarning goes to stderr when the value to encrypt is on the command line.
	argvWarning = "warning: other users can read -in <value> in the process list; pipe the value in with -in - instead"
)

// errAmbiguousMarker refuses a marker whose end the pattern cannot tell for sure.
var errAmbiguousMarker = errors.New(`ambiguous PLAIN(...) marker: it is not closed on its line, its value holds ` +
	`\, ", ', ), PLAIN(, ENC( or a line break, or another ')' follows it on its line; ` +
	`encrypt the value with 'configcrypt encrypt -in -' and paste the envelope in`)

// marker is a PLAIN(...) marker of a config.
type marker struct {
	start int    // offset of "PLAIN("
	end   int    // offset just past its closing ')'
	value []byte // the text between the parentheses
}

// envelopeReplacer returns what an ENC(...) envelope of a config turns into.
type envelopeReplacer func(envelope string) ([]byte, error)

// replacement is a value replaceEnvelopes put in place of an envelope.
type replacement struct {
	offset int    // where the value starts in the new content
	kid    string // the key id of the envelope it replaced
}

type encrypt struct {
	Base
	File string `flag:"file, file to encrypt"`
	In   string `flag:"in, value to encrypt, - reads it from stdin"`
}

func (c *encrypt) Help() string {
	return `Usage: configcrypt encrypt -key {path} (-in - | -file {path})

Encrypts a single value with the active key (-in - reads it from stdin and drops
one trailing line break; -in {value} works too, but other users can read it in
the process list), or rewrites a whole config in place (-file): every
PLAIN(<value>) marker becomes an encrypted envelope and every existing ENC(...)
value is re-keyed with the active key. An ambiguous marker fails the run with
its line number: encrypt that value with -in - and paste the envelope in.`
}

func (c *encrypt) Synopsis() string {
	return "Encrypt a file or string"
}

func (c *encrypt) Run(_ context.Context) error {
	cryp, err := crypto.New(c.Key, keyParser)
	if err != nil {
		return err
	}
	if c.In == "" {
		return c.encryptFile(cryp)
	}
	value, err := c.value()
	if err != nil {
		return err
	}
	encoded, err := cryp.EncryptValue(value)
	if err != nil {
		return err
	}
	fmt.Println(encoded)
	return nil
}

// value returns the value to encrypt: with -in - the one read from stdin, one
// trailing line break dropped, otherwise -in itself, with a warning that the
// command line shows it to other users.
func (c *encrypt) value() (string, error) {
	if c.In != stdinIn {
		fmt.Fprintln(os.Stderr, argvWarning)
		return c.In, nil
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", err
	}
	return trimLineBreak(string(data)), nil
}

// trimLineBreak drops one trailing "\r\n" or "\n" of s.
func trimLineBreak(s string) string {
	if trimmed, found := strings.CutSuffix(s, "\r\n"); found {
		return trimmed
	}
	return strings.TrimSuffix(s, "\n")
}

// encryptFile rewrites the config in place: the already encrypted values are
// re-keyed first, then the marked ones are encrypted — that order keeps the
// freshly built envelopes out of the re-key counters. The file is only written
// when both passes succeed, so a failure never leaves it half converted.
func (c *encrypt) encryptFile(cryp *crypto.Crypto) error {
	info, err := os.Stat(c.File)
	if err != nil {
		return err
	}
	content, err := os.ReadFile(c.File)
	if err != nil {
		return err
	}
	out, rekeyed, unchanged, err := rekeyEncrypted(cryp, content)
	if err != nil {
		return err
	}
	out, encrypted, err := encryptMarked(cryp, out)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(c.File, out, info.Mode().Perm()); err != nil {
		return err
	}
	fmt.Printf("encrypted %d, re-keyed %d, unchanged %d\n", encrypted, rekeyed, unchanged)
	return nil
}

// encryptMarked replaces every PLAIN(...) marker with an envelope encrypted
// with the active key. An ambiguous marker fails the whole run, named by its
// line and never by its value.
func encryptMarked(cryp *crypto.Crypto, content []byte) ([]byte, int, error) {
	markers := findMarkers(content)
	if bad, found := firstAmbiguous(content, markers); found {
		return nil, 0, fmt.Errorf("line %d: %w", lineOf(content, bad), errAmbiguousMarker)
	}
	out := make([]byte, 0, len(content))
	last := 0
	for _, m := range markers {
		encoded, err := cryp.EncryptValue(string(m.value))
		if err != nil {
			return nil, 0, fmt.Errorf("line %d: %w", lineOf(content, m.start), err)
		}
		out = append(append(out, content[last:m.start]...), encoded...)
		last = m.end
	}
	return append(out, content[last:]...), len(markers), nil
}

// findMarkers returns the PLAIN(...) markers of content in order.
func findMarkers(content []byte) []marker {
	matches := plainPattern.FindAllSubmatchIndex(content, -1)
	markers := make([]marker, 0, len(matches))
	for _, m := range matches {
		// m: start and end of the match, then start and end of the value.
		markers = append(markers, marker{start: m[0], end: m[3] + len(plainClose), value: content[m[2]:m[3]]})
	}
	return markers
}

// firstAmbiguous returns the offset of the first "PLAIN(" of content whose
// marker encrypt -file cannot be sure of: one that starts none of markers
// (it is not closed on its line), or a marker whose value a marker cannot
// carry or that another ')' follows on its line.
func firstAmbiguous(content []byte, markers []marker) (int, bool) {
	last := 0
	for _, m := range markers {
		if i := bytes.Index(content[last:m.start], []byte(crypto.PlainPrefix)); i >= 0 {
			return last + i, true
		}
		if !markable(string(m.value)) || closedAgain(content[m.end:]) {
			return m.start, true
		}
		last = m.end
	}
	if i := bytes.Index(content[last:], []byte(crypto.PlainPrefix)); i >= 0 {
		return last + i, true
	}
	return 0, false
}

// markable reports whether a PLAIN(...) marker can carry value unambiguously.
func markable(value string) bool {
	return !strings.ContainsAny(value, unmarkableChars) &&
		!strings.Contains(value, crypto.PlainPrefix) && !strings.Contains(value, crypto.EncPrefix)
}

// closedAgain reports whether rest, the text after a marker, holds another ')'
// on the marker's line before the next marker, not counting the ')' of the
// ENC(...) envelopes (re-keyed, so well formed, by the time markers are
// encrypted): the marker may end there too.
func closedAgain(rest []byte) bool {
	if i := bytes.IndexByte(rest, '\n'); i >= 0 {
		rest = rest[:i]
	}
	if i := bytes.Index(rest, []byte(crypto.PlainPrefix)); i >= 0 {
		rest = rest[:i]
	}
	return bytes.Contains(encPattern.ReplaceAll(rest, nil), []byte(plainClose))
}

// rekeyEncrypted re-encrypts every ENC(...) value with the active key. Values
// already encrypted with it are left untouched and counted as unchanged.
func rekeyEncrypted(cryp *crypto.Crypto, content []byte) ([]byte, int, int, error) {
	rekeyed, unchanged := 0, 0
	out, _, err := replaceEnvelopes(cryp, content, func(envelope string) ([]byte, error) {
		newValue, err := cryp.RekeyValue(envelope)
		if err != nil {
			return nil, err
		}
		if newValue == envelope {
			unchanged++
		} else {
			rekeyed++
		}
		return []byte(newValue), nil
	})
	if err != nil {
		return nil, 0, 0, err
	}
	return out, rekeyed, unchanged, nil
}

// replaceEnvelopes replaces every ENC(...) envelope of content with what
// replace returns for it, and tells where each replacement went. The first
// error stops it, named by its line and never by the envelope or its plaintext.
func replaceEnvelopes(cryp *crypto.Crypto, content []byte, replace envelopeReplacer) ([]byte, []replacement, error) {
	out := make([]byte, 0, len(content))
	var done []replacement
	last := 0
	for _, m := range encPattern.FindAllIndex(content, -1) {
		envelope := string(content[m[0]:m[1]])
		value, err := replace(envelope)
		if err != nil {
			return nil, nil, fmt.Errorf("line %d: %w", lineOf(content, m[0]), err)
		}
		kid, _, _ := cryp.DecodeValue(envelope) // replace has decoded it already
		out = append(out, content[last:m[0]]...)
		done = append(done, replacement{offset: len(out), kid: kid})
		out = append(out, value...)
		last = m[1]
	}
	return append(out, content[last:]...), done, nil
}
