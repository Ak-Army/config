package command

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/Ak-Army/config"
	filebackend "github.com/Ak-Army/config/backend/file"
	"github.com/Ak-Army/config/crypto"
)

type DecryptTestSuite struct {
	commandSuite
}

func TestDecrypt(t *testing.T) {
	suite.Run(t, new(DecryptTestSuite))
}

func (s *DecryptTestSuite) TestRunString() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &decrypt{Base: Base{Key: ring}, In: s.encryptWith(ring, "secret")}

	out := s.captureStdout(func() {
		s.Require().NoError(c.Run(context.Background()))
	})

	s.Equal("secret", strings.TrimSpace(out))
}

func (s *DecryptTestSuite) TestRunStringNotEncrypted() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &decrypt{Base: Base{Key: ring}, In: "plain"}

	err := c.Run(context.Background())

	s.Require().Error(err)
	s.Contains(err.Error(), "value is not in ENC(...) format")
}

func (s *DecryptTestSuite) TestRunFileToStdout() {
	ring := s.writeKeyring("config.keyring", "v1")
	original := "password: " + s.encryptWith(ring, "secret") + "\nuser: admin\n"
	file := s.writeFile("config.yml", original, 0o600)

	c := &decrypt{Base: Base{Key: ring}, File: file}
	out := s.captureStdout(func() {
		s.Require().NoError(c.Run(context.Background()))
	})

	s.Contains(out, "password: secret")
	s.Contains(out, "user: admin")
	s.Equal(original, s.readFile(file), "without -write the file stays encrypted")
}

func (s *DecryptTestSuite) TestRunFileInPlace() {
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config.yml",
		"password: "+s.encryptWith(ring, "secret")+"\nuser: admin\n", 0o600)

	c := &decrypt{Base: Base{Key: ring}, File: file, Write: true}
	s.Require().NoError(c.Run(context.Background()))

	s.Equal("password: PLAIN(secret)\nuser: admin\n", s.readFile(file))
	s.requireNoTempFiles(s.dir)
}

func (s *DecryptTestSuite) TestRunFileInPlaceIsPrivate() {
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config.yml", "password: "+s.encryptWith(ring, "secret")+"\n", 0o644)

	c := &decrypt{Base: Base{Key: ring}, File: file, Write: true}
	s.Require().NoError(c.Run(context.Background()))

	s.Equal(os.FileMode(0o600), s.filePerm(file))
}

func (s *DecryptTestSuite) TestRunFileInPlaceKeepsSymlink() {
	ring := s.writeKeyring("config.keyring", "v1")
	s.Require().NoError(os.Mkdir(filepath.Join(s.dir, "data"), 0o700))
	target := s.writeFile(filepath.Join("data", "config.yml"), "password: "+s.encryptWith(ring, "secret")+"\n", 0o644)
	link := filepath.Join(s.dir, "config.yml")
	s.Require().NoError(os.Symlink(target, link))

	c := &decrypt{Base: Base{Key: ring}, File: link, Write: true}
	s.Require().NoError(c.Run(context.Background()))

	info, err := os.Lstat(link)
	s.Require().NoError(err)
	s.Equal(os.ModeSymlink, info.Mode().Type())
	s.Equal("password: PLAIN(secret)\n", s.readFile(target))
	s.Equal(os.FileMode(0o600), s.filePerm(target))
}

// TestRunFileInPlaceRoundTrip: what decrypt -write leaves, encrypt -file
// encrypts again to the value the loader then reads.
func (s *DecryptTestSuite) TestRunFileInPlaceRoundTrip() {
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config.json", `{"password": "PLAIN(s3cr3t)", "user": "admin"}`+"\n", 0o600)
	s.encryptFileForTest(ring, file)

	c := &decrypt{Base: Base{Key: ring}, File: file, Write: true}
	s.Require().NoError(c.Run(context.Background()))
	s.Equal(`{"password": "PLAIN(s3cr3t)", "user": "admin"}`+"\n", s.readFile(file))
	s.encryptFileForTest(ring, file)

	s.Equal(secretConfig{Password: "s3cr3t", User: "admin"}, s.load(ring, file))
}

// secretConfig is the config the round trip test loads.
type secretConfig struct {
	Password string `config:"password,encrypted"`
	User     string `config:"user"`
}

// load loads path with the loader, decrypting with the keyring ring.
func (s *DecryptTestSuite) load(ring, path string) secretConfig {
	s.T().Helper()
	cr, err := crypto.New(ring, keyParser)
	s.Require().NoError(err)
	loader, err := config.NewLoader(context.Background(), filebackend.New(filebackend.WithPath(path)))
	s.Require().NoError(err)
	loader.SetCrypto(cr)
	store := config.NewStore[secretConfig](nil)
	s.Require().NoError(config.Load(loader, store))
	cfg, err := store.Config()
	s.Require().NoError(err)
	return cfg
}

// unmarkableError is the error of decrypt -write on a value it cannot write as
// a marker, after its line number and kid.
const unmarkableError = `encrypt -file could not encrypt its PLAIN(...) marker again: the plaintext holds ` +
	`\, ", ', ), PLAIN(, ENC( or a line break, or the text after the marker on its line holds a ')' ` +
	`or does not start with a quote, ',', '}', ']', whitespace or the line end`

// requireUnmarkable asserts that decrypt -write refuses a config whose second
// line holds the envelope of plaintext followed by after, naming its line and
// kid but not its value, and leaves the file as it was.
func (s *DecryptTestSuite) requireUnmarkable(plaintext, after string) {
	s.T().Helper()
	ring := s.writeKeyring("config.keyring", "v1")
	original := "user: admin\npassword: " + s.encryptWith(ring, plaintext) + after + "\n"
	file := s.writeFile("config.yml", original, 0o644)

	err := (&decrypt{Base: Base{Key: ring}, File: file, Write: true}).Run(context.Background())

	s.Require().EqualError(err, "line 2: kid v1: "+unmarkableError)
	s.Equal(original, s.readFile(file))
	s.Equal(os.FileMode(0o644), s.filePerm(file))
}

func (s *DecryptTestSuite) TestRunFileInPlaceQuoteRefused() {
	s.requireUnmarkable(`s3"cr3t`, "")
}

func (s *DecryptTestSuite) TestRunFileInPlaceSingleQuoteRefused() {
	s.requireUnmarkable(`it's`, "")
}

func (s *DecryptTestSuite) TestRunFileInPlaceBackslashRefused() {
	s.requireUnmarkable(`C:\secrets`, "")
}

func (s *DecryptTestSuite) TestRunFileInPlaceParenthesisRefused() {
	s.requireUnmarkable("p@ss(w0rd)", "")
}

func (s *DecryptTestSuite) TestRunFileInPlaceLineBreakRefused() {
	s.requireUnmarkable("first\nsecond", "")
}

func (s *DecryptTestSuite) TestRunFileInPlaceCarriageReturnRefused() {
	s.requireUnmarkable("first\rsecond", "")
}

// TestRunFileInPlaceSplitValueRefused: written as is, the marker would look
// well formed on its line, and encrypt -file would encrypt only "a".
func (s *DecryptTestSuite) TestRunFileInPlaceSplitValueRefused() {
	s.requireUnmarkable("a) \nb", "")
}

func (s *DecryptTestSuite) TestRunFileInPlaceMarkerPlaintextRefused() {
	s.requireUnmarkable("PLAIN(x", "")
}

// TestRunFileInPlaceEnvelopePlaintextRefused: encrypt -file would take
// PLAIN(ENC(abc) for a marker holding a malformed envelope.
func (s *DecryptTestSuite) TestRunFileInPlaceEnvelopePlaintextRefused() {
	s.requireUnmarkable("ENC(abc", "")
}

// TestRunFileInPlaceCloseFollowedRefused: a ')' later on the line would make
// the written marker ambiguous to encrypt -file.
func (s *DecryptTestSuite) TestRunFileInPlaceCloseFollowedRefused() {
	s.requireUnmarkable("s3cr3t", " # rotated (2026)")
}

// TestRunFileInPlaceUnclosedFollowedRefused: encrypt -file would not find the
// end of a marker that no character closing a config value follows.
func (s *DecryptTestSuite) TestRunFileInPlaceUnclosedFollowedRefused() {
	s.requireUnmarkable("s3cr3t", "x")
}

// TestRunFileInPlaceAmbiguousMarkerInFileRefused: an ambiguous marker already in
// the file would stop encrypt -file too; it is named by its line alone.
func (s *DecryptTestSuite) TestRunFileInPlaceAmbiguousMarkerInFileRefused() {
	ring := s.writeKeyring("config.keyring", "v1")
	original := "# PLAIN( marks a value\npassword: " + s.encryptWith(ring, "s3cr3t") + "\n"
	file := s.writeFile("config.yml", original, 0o600)

	err := (&decrypt{Base: Base{Key: ring}, File: file, Write: true}).Run(context.Background())

	s.Require().EqualError(err, "line 1: "+ambiguousMarkerError)
	s.Equal(original, s.readFile(file))
}

func (s *DecryptTestSuite) TestRunFileUnknownKeyID() {
	ring := s.writeKeyring("config.keyring", "v1")
	original := "password: ENC(nope:AAAA)\n"
	file := s.writeFile("config.yml", original, 0o600)

	c := &decrypt{Base: Base{Key: ring}, File: file, Write: true}
	err := c.Run(context.Background())

	s.Require().EqualError(err, "line 1: unknown key id 'nope'")
	s.Equal(original, s.readFile(file), "a failed run must not rewrite the file")
}

func (s *DecryptTestSuite) TestRunFileReportsFirstError() {
	ring := s.writeKeyring("config.keyring", "v1")
	file := s.writeFile("config.yml", "a: ENC(nope:AAAA)\nb: ENC(other:BBBB)\n", 0o600)

	c := &decrypt{Base: Base{Key: ring}, File: file, Write: true}
	err := c.Run(context.Background())

	s.Require().EqualError(err, "line 1: unknown key id 'nope'")
}

func (s *DecryptTestSuite) TestRunMissingKeyring() {
	c := &decrypt{Base: Base{Key: filepath.Join(s.dir, "missing.keyring")}, In: "ENC(v1:AAAA)"}

	err := c.Run(context.Background())

	s.Require().Error(err)
	s.True(os.IsNotExist(err))
}

func (s *DecryptTestSuite) TestRunMissingFile() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &decrypt{Base: Base{Key: ring}, File: filepath.Join(s.dir, "missing.yml")}

	err := c.Run(context.Background())

	s.Require().Error(err)
	s.True(os.IsNotExist(err))
}

func (s *DecryptTestSuite) TestHelp() {
	c := &decrypt{}

	s.Contains(c.Help(), "configcrypt decrypt -key {path} (-in {ENC(...)} | -file {path} [-write])")
	s.NotEmpty(c.Synopsis())
}
