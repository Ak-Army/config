package command

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

// ambiguousMarkerError is the error of encrypt -file on an ambiguous marker, after its line number.
const ambiguousMarkerError = `ambiguous PLAIN(...) marker: it is not closed on its line, its value holds ` +
	`\, ", ', ), PLAIN(, ENC( or a line break, or another ')' follows it on its line; ` +
	`encrypt the value with 'configcrypt encrypt -in -' and paste the envelope in`

type EncryptTestSuite struct {
	commandSuite
}

func TestEncrypt(t *testing.T) {
	suite.Run(t, new(EncryptTestSuite))
}

// run runs the encrypt command and returns what it printed to stdout and to stderr.
func (s *EncryptTestSuite) run(c *encrypt) (string, string, error) {
	s.T().Helper()
	var stdout string
	var err error
	stderr := s.captureStderr(func() {
		stdout = s.captureStdout(func() {
			err = c.Run(context.Background())
		})
	})
	return stdout, stderr, err
}

// runWithStdin runs the encrypt command with input on stdin.
func (s *EncryptTestSuite) runWithStdin(c *encrypt, input string) (string, string, error) {
	s.T().Helper()
	var stdout, stderr string
	var err error
	s.withStdin(input, func() {
		stdout, stderr, err = s.run(c)
	})
	return stdout, stderr, err
}

func (s *EncryptTestSuite) TestRunLiteralValue() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &encrypt{Base: Base{Key: ring}, In: "secret"}

	stdout, _, err := s.run(c)

	s.Require().NoError(err)
	encoded := strings.TrimSpace(stdout)
	s.True(strings.HasPrefix(encoded, "ENC(v1:"))
	s.Equal("secret", s.decryptWith(ring, encoded))
}

func (s *EncryptTestSuite) TestRunLiteralValueWarns() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &encrypt{Base: Base{Key: ring}, In: "s3cr3t"}

	_, stderr, err := s.run(c)

	s.Require().NoError(err)
	s.Equal("warning: other users can read -in <value> in the process list; pipe the value in with -in - instead\n", stderr)
}

func (s *EncryptTestSuite) TestRunStdin() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &encrypt{Base: Base{Key: ring}, In: "-"}

	stdout, stderr, err := s.runWithStdin(c, "s3cr3t\n")

	s.Require().NoError(err)
	encoded := strings.TrimSpace(stdout)
	s.True(strings.HasPrefix(encoded, "ENC(v1:"))
	s.Equal("s3cr3t", s.decryptWith(ring, encoded))
	s.Empty(stderr, "a value read from stdin needs no warning")
}

func (s *EncryptTestSuite) TestRunStdinWithoutLineBreak() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &encrypt{Base: Base{Key: ring}, In: "-"}

	stdout, _, err := s.runWithStdin(c, "s3cr3t")

	s.Require().NoError(err)
	s.Equal("s3cr3t", s.decryptWith(ring, strings.TrimSpace(stdout)))
}

// TestRunStdinTrimsOneLineBreak: only the line break echo or a here-string
// adds is dropped, the value itself may end with one.
func (s *EncryptTestSuite) TestRunStdinTrimsOneLineBreak() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &encrypt{Base: Base{Key: ring}, In: "-"}

	stdout, _, err := s.runWithStdin(c, " s3cr3t \n\n")

	s.Require().NoError(err)
	s.Equal(" s3cr3t \n", s.decryptWith(ring, strings.TrimSpace(stdout)))
}

// TestRunStdinTrimsOneCRLF: a value piped from a Windows tool ends with "\r\n".
func (s *EncryptTestSuite) TestRunStdinTrimsOneCRLF() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &encrypt{Base: Base{Key: ring}, In: "-"}

	stdout, _, err := s.runWithStdin(c, "s3cr3t\r\n\r\n")

	s.Require().NoError(err)
	s.Equal("s3cr3t\r\n", s.decryptWith(ring, strings.TrimSpace(stdout)))
}

func (s *EncryptTestSuite) TestRunStdinKeepsLoneCarriageReturn() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &encrypt{Base: Base{Key: ring}, In: "-"}

	stdout, _, err := s.runWithStdin(c, "s3cr3t\r")

	s.Require().NoError(err)
	s.Equal("s3cr3t\r", s.decryptWith(ring, strings.TrimSpace(stdout)))
}

func (s *EncryptTestSuite) TestRunStdinReadError() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &encrypt{Base: Base{Key: ring}, In: "-"}
	r, w, err := os.Pipe()
	s.Require().NoError(err)
	s.Require().NoError(w.Close())
	s.Require().NoError(r.Close())

	redirect(&os.Stdin, r, func() {
		err = c.Run(context.Background())
	})

	s.Require().ErrorIs(err, os.ErrClosed)
}

func (s *EncryptTestSuite) TestRunFileRekey() {
	oldRing := s.writeKeyring("old.keyring", "v1")
	ring := s.writeKeyring("config.keyring", "v2", "v1")
	file := s.writeFile("config.yml",
		"password: "+s.encryptWith(oldRing, "secret")+"\nuser: admin\n", 0o640)

	c := &encrypt{Base: Base{Key: ring}, File: file}
	s.Require().NoError(c.Run(context.Background()))

	content := s.readFile(file)
	matches := encPattern.FindAllString(content, -1)
	s.Require().Len(matches, 1)
	s.True(strings.HasPrefix(matches[0], "ENC(v2:"))
	s.Equal("secret", s.decryptWith(ring, matches[0]))
	s.Contains(content, "user: admin")
	s.Equal(os.FileMode(0o640), s.filePerm(file))
}

func (s *EncryptTestSuite) TestRunFileAlreadyActive() {
	ring := s.writeKeyring("config.keyring", "v1")
	original := "password: " + s.encryptWith(ring, "secret") + "\n"
	file := s.writeFile("config.yml", original, 0o600)

	c := &encrypt{Base: Base{Key: ring}, File: file}
	s.Require().NoError(c.Run(context.Background()))

	s.Equal(original, s.readFile(file))
}

func (s *EncryptTestSuite) TestRunFileUnknownKeyID() {
	ring := s.writeKeyring("config.keyring", "v1")
	original := "password: ENC(nope:AAAA)\n"
	file := s.writeFile("config.yml", original, 0o600)

	c := &encrypt{Base: Base{Key: ring}, File: file}
	err := c.Run(context.Background())

	s.Require().EqualError(err, "line 1: unknown key id 'nope'")
	s.Equal(original, s.readFile(file), "a failed run must not rewrite the file")
}

func (s *EncryptTestSuite) TestRunFileReportsFirstError() {
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config.yml", "a: ENC(nope:AAAA)\nb: ENC(other:BBBB)\n", 0o600)

	c := &encrypt{Base: Base{Key: ring}, File: file}
	err := c.Run(context.Background())

	s.Require().EqualError(err, "line 1: unknown key id 'nope'")
}

// TestRunFileUnclosedEnvelope: an envelope never spans lines, so an "ENC(" left
// open in a comment stays as it is and the marker on the next line is encrypted.
func (s *EncryptTestSuite) TestRunFileUnclosedEnvelope() {
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config.yml", "# ENC(\npassword: PLAIN(s3cr3t)\n", 0o600)

	stdout, stderr, err := s.run(&encrypt{Base: Base{Key: ring}, File: file})

	s.Require().NoError(err)
	s.Equal("encrypted 1, re-keyed 0, unchanged 0\n", stdout)
	s.Empty(stderr)
	content := s.readFile(file)
	s.True(strings.HasPrefix(content, "# ENC(\npassword: ENC(v1:"))
	s.requireEncrypted(ring, content, "s3cr3t")
}

// TestRunFileCRLF: a config with Windows line ends keeps them.
func (s *EncryptTestSuite) TestRunFileCRLF() {
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config.yml", "a: PLAIN(s1)\r\nb: plain\r\n", 0o600)

	content := s.encryptFileForTest(ring, file)

	envelope := encPattern.FindString(content)
	s.Require().NotEmpty(envelope)
	s.Equal("a: "+envelope+"\r\nb: plain\r\n", content)
	s.Equal("s1", s.decryptWith(ring, envelope))
}

// requireEncrypted asserts that content holds exactly one envelope, built with
// the ring's active key, and that it decrypts back to plaintext.
func (s *EncryptTestSuite) requireEncrypted(ring, content, plaintext string) {
	s.T().Helper()
	matches := encPattern.FindAllString(content, -1)
	s.Require().Len(matches, 1)
	s.Equal(plaintext, s.decryptWith(ring, matches[0]))
	s.NotContains(content, "PLAIN(")
}

func (s *EncryptTestSuite) TestRunFileMarkedJSON() {
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config.json",
		"{\n  \"api-key\": \"PLAIN(s3cr3t)\",\n  \"user\": \"admin\"\n}\n", 0o600)

	content := s.encryptFileForTest(ring, file)

	s.requireEncrypted(ring, content, "s3cr3t")
	s.Contains(content, `"user": "admin"`)
}

func (s *EncryptTestSuite) TestRunFileMarkedYaml() {
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config.yml",
		"# comment\npassword: PLAIN(s3cr3t)   # inline comment\nuser: admin\n", 0o600)

	content := s.encryptFileForTest(ring, file)

	s.requireEncrypted(ring, content, "s3cr3t")
	s.Contains(content, "# comment\n")
	s.Contains(content, "   # inline comment")
	s.Contains(content, "user: admin")
}

func (s *EncryptTestSuite) TestRunFileMarkedToml() {
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config.toml",
		"[db]\npassword = \"PLAIN(s3cr3t)\"\nuser = \"admin\"\n", 0o600)

	content := s.encryptFileForTest(ring, file)

	s.requireEncrypted(ring, content, "s3cr3t")
	s.Contains(content, "[db]\n")
	s.Contains(content, `user = "admin"`)
}

// TestRunFileMarkedMinified: several markers on one line, as in a minified
// JSON document, are encrypted one by one.
func (s *EncryptTestSuite) TestRunFileMarkedMinified() {
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config.json",
		`{"a":"PLAIN(first)","b":"PLAIN(second)","c":"plain"}`, 0o600)

	content := s.encryptFileForTest(ring, file)

	matches := encPattern.FindAllString(content, -1)
	s.Require().Len(matches, 2)
	s.Equal("first", s.decryptWith(ring, matches[0]))
	s.Equal("second", s.decryptWith(ring, matches[1]))
	s.Contains(content, `"c":"plain"`)
}

// requireAmbiguous asserts that encrypt -file refuses the config original,
// naming the line of its ambiguous marker but not its value, and leaves the
// file as it was.
func (s *EncryptTestSuite) requireAmbiguous(original, wantErr string) {
	s.T().Helper()
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config", original, 0o600)

	_, _, err := s.run(&encrypt{Base: Base{Key: ring}, File: file})

	s.Require().EqualError(err, wantErr)
	s.Equal(original, s.readFile(file))
	s.requireNoTempFiles(s.dir)
}

func (s *EncryptTestSuite) TestRunFileMarkedEscapedQuoteRefused() {
	s.requireAmbiguous("{\n  \"password\": \"PLAIN(s3\\\"cr3t)\"\n}\n", "line 2: "+ambiguousMarkerError)
}

func (s *EncryptTestSuite) TestRunFileMarkedCloseFollowedRefused() {
	s.requireAmbiguous("user: admin\npassword: \"PLAIN(a) b)\"\n", "line 2: "+ambiguousMarkerError)
}

func (s *EncryptTestSuite) TestRunFileMarkedYamlDoubledQuoteRefused() {
	s.requireAmbiguous("password: 'PLAIN(it''s)'\n", "line 1: "+ambiguousMarkerError)
}

func (s *EncryptTestSuite) TestRunFileMarkedParenthesesRefused() {
	s.requireAmbiguous("password: \"PLAIN(p@ss(w0rd))\"\n", "line 1: "+ambiguousMarkerError)
}

// TestRunFileMarkedEnvelopeFollowed: the ')' of an ENC(...) value later on the
// line does not make the marker ambiguous.
func (s *EncryptTestSuite) TestRunFileMarkedEnvelopeFollowed() {
	ring := s.writeKeyring("config.keyring", "v1")
	envelope := s.encryptWith(ring, "second")
	file := s.writeFile("config.json", `{"a":"PLAIN(first)","b":"`+envelope+`"}`, 0o600)

	content := s.encryptFileForTest(ring, file)

	matches := encPattern.FindAllString(content, -1)
	s.Require().Len(matches, 2)
	s.Equal("first", s.decryptWith(ring, matches[0]))
	s.Equal(envelope, matches[1], "the existing envelope stays as it was")
	s.NotContains(content, "PLAIN(")
}

// TestRunFileMarkedOtherCloseFollowedRefused: a ')' that belongs to no
// envelope still makes the marker ambiguous.
func (s *EncryptTestSuite) TestRunFileMarkedOtherCloseFollowedRefused() {
	s.requireAmbiguous(`{"a":"PLAIN(first)","b":"(note)"}`, "line 1: "+ambiguousMarkerError)
}

func (s *EncryptTestSuite) TestRunFileUnclosedMarkerRefused() {
	s.requireAmbiguous("user: admin\na: PLAIN(abc\n", "line 2: "+ambiguousMarkerError)
}

// TestRunFileMarkerSwallowingNextRefused: the first marker would take the
// second one into its value.
func (s *EncryptTestSuite) TestRunFileMarkerSwallowingNextRefused() {
	s.requireAmbiguous("{a: PLAIN(x, b: PLAIN(y)}\n", "line 1: "+ambiguousMarkerError)
}

// TestRunFileMarkedEnvelopeOpeningRefused: the re-key pass takes the envelope
// inside the marker and finds it malformed.
func (s *EncryptTestSuite) TestRunFileMarkedEnvelopeOpeningRefused() {
	s.requireAmbiguous("password: \"PLAIN(ENC(abc)\"\n", "line 1: missing key id, expected ENC(<kid>:<base64>) format")
}

// TestRunFileMarkedEnvelopeLikeValueRefused: an ENC( the re-key pass does not
// take as an envelope still makes the marker ambiguous.
func (s *EncryptTestSuite) TestRunFileMarkedEnvelopeLikeValueRefused() {
	s.requireAmbiguous("password: \"PLAIN(ENC(a b)\"\n", "line 1: "+ambiguousMarkerError)
}

func (s *EncryptTestSuite) TestRunFileNestedMarkerRefused() {
	s.requireAmbiguous("a: PLAIN(PLAIN(x)\n", "line 1: "+ambiguousMarkerError)
}

// TestRunFileMarkerClosedOnLaterLineRefused: a marker ends on its own line.
func (s *EncryptTestSuite) TestRunFileMarkerClosedOnLaterLineRefused() {
	s.requireAmbiguous("user: admin\npassword: \"PLAIN(line1\nline2)\"\n", "line 2: "+ambiguousMarkerError)
}

// TestRunFileUnclosedMarkerBeforeMarkerRefused: an unclosed marker is refused
// also when a good marker follows it.
func (s *EncryptTestSuite) TestRunFileUnclosedMarkerBeforeMarkerRefused() {
	s.requireAmbiguous("a: PLAIN(open\nb: PLAIN(good)\n", "line 1: "+ambiguousMarkerError)
}

// TestRunFileAmbiguousMarkerKeepsFile: one ambiguous marker fails the whole
// run, the unambiguous markers before it stay as they were too.
func (s *EncryptTestSuite) TestRunFileAmbiguousMarkerKeepsFile() {
	s.requireAmbiguous("a: PLAIN(good)\nb: \"PLAIN(x) y)\"\n", "line 2: "+ambiguousMarkerError)
}

// TestRunFileMarkedBeforeNextMarker: a ')' after the next marker on the line
// belongs to that marker, not to the one before it.
func (s *EncryptTestSuite) TestRunFileMarkedBeforeNextMarker() {
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config.toml", "creds = [\"PLAIN(first)\", \"PLAIN(second)\"]\n", 0o600)

	content := s.encryptFileForTest(ring, file)

	matches := encPattern.FindAllString(content, -1)
	s.Require().Len(matches, 2)
	s.Equal("first", s.decryptWith(ring, matches[0]))
	s.Equal("second", s.decryptWith(ring, matches[1]))
}

func (s *EncryptTestSuite) TestRunFileMarkedEmptyValue() {
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config.yml", "password: PLAIN()\n", 0o600)

	content := s.encryptFileForTest(ring, file)

	s.requireEncrypted(ring, content, "")
}

// TestRunFileMarkedAndRekeyed: one run both encrypts the marked values and
// re-keys the ones encrypted with an older key.
func (s *EncryptTestSuite) TestRunFileMarkedAndRekeyed() {
	oldRing := s.writeKeyring("old.keyring", "v1")
	ring := s.writeKeyring("config.keyring", "v2", "v1")
	file := s.writeFile("config.yml",
		"old: "+s.encryptWith(oldRing, "old secret")+"\nnew: PLAIN(new secret)\n", 0o600)

	content := s.encryptFileForTest(ring, file)

	matches := encPattern.FindAllString(content, -1)
	s.Require().Len(matches, 2)
	for _, match := range matches {
		s.True(strings.HasPrefix(match, "ENC(v2:"), "every value uses the active key")
	}
	s.Equal("old secret", s.decryptWith(ring, matches[0]))
	s.Equal("new secret", s.decryptWith(ring, matches[1]))
}

func (s *EncryptTestSuite) TestRunFileMarkedIdempotent() {
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config.yml", "password: PLAIN(s3cr3t)\n", 0o640)

	first := s.encryptFileForTest(ring, file)
	second := s.encryptFileForTest(ring, file)

	s.Equal(first, second, "a second run must not change the file")
	s.Equal(os.FileMode(0o640), s.filePerm(file))
	s.requireNoTempFiles(s.dir)
}

func (s *EncryptTestSuite) TestRunFileReportsCounts() {
	oldRing := s.writeKeyring("old.keyring", "v1")
	ring := s.writeKeyring("config.keyring", "v2", "v1")
	file := s.writeFile("config.yml",
		"a: PLAIN(one)\nb: PLAIN(two)\n"+
			"c: "+s.encryptWith(oldRing, "old")+"\n"+
			"d: "+s.encryptWith(ring, "current")+"\n", 0o600)

	c := &encrypt{Base: Base{Key: ring}, File: file}
	out := s.captureStdout(func() {
		s.Require().NoError(c.Run(context.Background()))
	})

	s.Equal("encrypted 2, re-keyed 1, unchanged 1\n", out)
}

// TestRunFileMarkedFailureKeepsFile: the file is only rewritten when both
// passes succeed.
func (s *EncryptTestSuite) TestRunFileMarkedFailureKeepsFile() {
	ring := s.writeKeyring("config.keyring", "v1")
	original := "a: PLAIN(s3cr3t)\nb: ENC(nope:AAAA)\n"
	file := s.writeFile("config.yml", original, 0o600)

	c := &encrypt{Base: Base{Key: ring}, File: file}
	err := c.Run(context.Background())

	s.Require().Error(err)
	s.Contains(err.Error(), "unknown key id")
	s.Equal(original, s.readFile(file))
	s.requireNoTempFiles(s.dir)
}

func (s *EncryptTestSuite) TestRunMissingKeyring() {
	c := &encrypt{Base: Base{Key: filepath.Join(s.dir, "missing.keyring")}, In: "secret"}

	err := c.Run(context.Background())

	s.Require().Error(err)
	s.True(os.IsNotExist(err))
}

func (s *EncryptTestSuite) TestRunMissingFile() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &encrypt{Base: Base{Key: ring}, File: filepath.Join(s.dir, "missing.yml")}

	err := c.Run(context.Background())

	s.Require().Error(err)
	s.True(os.IsNotExist(err))
}

func (s *EncryptTestSuite) TestHelp() {
	c := &encrypt{}

	s.Contains(c.Help(), "configcrypt encrypt")
	s.NotEmpty(c.Synopsis())
}
