package command

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/Ak-Army/config/crypto"
)

// commandSuite holds the setup shared by every command test: an isolated
// working directory plus helpers to build key rings and capture stdout.
type commandSuite struct {
	suite.Suite
	dir string
}

func (s *commandSuite) SetupTest() {
	s.dir = s.T().TempDir()
}

// writeKeyring writes a key ring file with one entry per key id, the first one
// becoming the active key.
func (s *commandSuite) writeKeyring(name string, kids ...string) string {
	s.T().Helper()
	lines := make([]string, 0, len(kids))
	for _, kid := range kids {
		lines = append(lines, kid+": "+testKeyMaterial(kid))
	}
	return s.writeFile(name, strings.Join(lines, "\n")+"\n", 0o600)
}

func (s *commandSuite) writeFile(name, content string, mode os.FileMode) string {
	s.T().Helper()
	path := filepath.Join(s.dir, name)
	s.Require().NoError(os.WriteFile(path, []byte(content), mode))
	return path
}

func (s *commandSuite) readFile(path string) string {
	s.T().Helper()
	content, err := os.ReadFile(path)
	s.Require().NoError(err)
	return string(content)
}

func (s *commandSuite) filePerm(path string) os.FileMode {
	s.T().Helper()
	info, err := os.Stat(path)
	s.Require().NoError(err)
	return info.Mode().Perm()
}

// captureStdout collects everything fn prints to os.Stdout.
func (s *commandSuite) captureStdout(fn func()) string {
	s.T().Helper()
	return s.capture(&os.Stdout, fn)
}

// captureStderr collects everything fn prints to os.Stderr.
func (s *commandSuite) captureStderr(fn func()) string {
	s.T().Helper()
	return s.capture(&os.Stderr, fn)
}

// capture collects everything fn writes to the standard stream *std.
func (s *commandSuite) capture(std **os.File, fn func()) string {
	s.T().Helper()
	r, w, err := os.Pipe()
	s.Require().NoError(err)
	collected := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		_ = r.Close()
		collected <- buf.String()
	}()

	redirect(std, w, fn)

	return <-collected
}

// withStdin runs fn with os.Stdin reading input.
func (s *commandSuite) withStdin(input string, fn func()) {
	s.T().Helper()
	r, w, err := os.Pipe()
	s.Require().NoError(err)
	_, err = w.WriteString(input)
	s.Require().NoError(err)
	s.Require().NoError(w.Close())

	redirect(&os.Stdin, r, fn)
}

// redirect runs fn with *std pointing at w, then restores *std and closes w,
// also when fn stops the test, so the reader of the pipe always ends.
func redirect(std **os.File, w *os.File, fn func()) {
	orig := *std
	*std = w
	defer func() {
		*std = orig
		_ = w.Close()
	}()
	fn()
}

// encryptWith encrypts plaintext with the active key of the given key ring.
func (s *commandSuite) encryptWith(keyring, plaintext string) string {
	s.T().Helper()
	c, err := crypto.New(keyring, keyParser)
	s.Require().NoError(err)
	encoded, err := c.EncryptValue(plaintext)
	s.Require().NoError(err)
	return encoded
}

func (s *commandSuite) decryptWith(keyring, value string) string {
	s.T().Helper()
	c, err := crypto.New(keyring, keyParser)
	s.Require().NoError(err)
	plain, err := c.DecryptValue(value)
	s.Require().NoError(err)
	return plain
}

// encryptFileForTest runs the encrypt command on file and returns its new
// content, keeping the summary line out of the test output.
func (s *commandSuite) encryptFileForTest(ring, file string) string {
	s.T().Helper()
	c := &encrypt{Base: Base{Key: ring}, File: file}
	s.captureStdout(func() {
		s.Require().NoError(c.Run(context.Background()))
	})
	return s.readFile(file)
}

// requireNoTempFiles asserts that writeFileAtomic left no half-written file behind.
func (s *commandSuite) requireNoTempFiles(dir string) {
	s.T().Helper()
	matches, err := filepath.Glob(filepath.Join(dir, ".configcrypt-*"))
	s.Require().NoError(err)
	s.Empty(matches)
}

// testKeyMaterial derives a deterministic 32 byte key from the key id, so the
// same kid yields the same key in every key ring file of a test.
func testKeyMaterial(kid string) string {
	sum := sha256.Sum256([]byte(kid))
	return base64.StdEncoding.EncodeToString(sum[:])
}

type BaseTestSuite struct {
	commandSuite
}

func TestBase(t *testing.T) {
	suite.Run(t, new(BaseTestSuite))
}

// TestLineOfLineBreak: a line break belongs to the line it ends.
func (s *BaseTestSuite) TestLineOfLineBreak() {
	s.Equal(1, lineOf([]byte("a: 1\nb: 2\n"), 4))
}

func (s *BaseTestSuite) TestLineOfLaterLine() {
	s.Equal(2, lineOf([]byte("a: 1\nb: 2\n"), 5))
}

func (s *BaseTestSuite) TestWriteFileAtomicReplacesContent() {
	path := s.writeFile("config.yml", "old content", 0o640)

	s.Require().NoError(writeFileAtomic(path, []byte("new content"), 0o640))

	s.Equal("new content", s.readFile(path))
	s.Equal(os.FileMode(0o640), s.filePerm(path))
}

func (s *BaseTestSuite) TestWriteFileAtomicAppliesMode() {
	path := s.writeFile("config.yml", "old content", 0o644)

	s.Require().NoError(writeFileAtomic(path, []byte("new content"), 0o600))

	s.Equal(os.FileMode(0o600), s.filePerm(path))
}

func (s *BaseTestSuite) TestWriteFileAtomicKeepsSymlink() {
	s.Require().NoError(os.Mkdir(filepath.Join(s.dir, "data"), 0o700))
	target := s.writeFile(filepath.Join("data", "real.yml"), "old content", 0o600)
	link := filepath.Join(s.dir, "config.yml")
	s.Require().NoError(os.Symlink(filepath.Join("data", "real.yml"), link))

	s.Require().NoError(writeFileAtomic(link, []byte("new content"), 0o600))

	info, err := os.Lstat(link)
	s.Require().NoError(err)
	s.Equal(os.ModeSymlink, info.Mode().Type())
	dest, err := os.Readlink(link)
	s.Require().NoError(err)
	s.Equal(filepath.Join("data", "real.yml"), dest)
	s.Equal("new content", s.readFile(target))
	s.requireNoTempFiles(s.dir)
	s.requireNoTempFiles(filepath.Join(s.dir, "data"))
}

func (s *BaseTestSuite) TestWriteFileAtomicKeepsNoTempFile() {
	path := s.writeFile("config.yml", "old content", 0o600)

	s.Require().NoError(writeFileAtomic(path, []byte("new content"), 0o600))

	s.requireNoTempFiles(s.dir)
}

func (s *BaseTestSuite) TestWriteFileAtomicMissingFile() {
	path := filepath.Join(s.dir, "missing.yml")

	err := writeFileAtomic(path, []byte("new content"), 0o600)

	s.Require().Error(err)
	s.True(os.IsNotExist(err))
	s.NoFileExists(path)
}

func (s *BaseTestSuite) TestWriteFileAtomicReadOnlyDir() {
	if os.Geteuid() == 0 {
		s.T().Skip("root ignores directory permissions")
	}
	dir := filepath.Join(s.dir, "readonly")
	s.Require().NoError(os.Mkdir(dir, 0o700))
	path := filepath.Join(dir, "config.yml")
	s.Require().NoError(os.WriteFile(path, []byte("old content"), 0o600))
	s.Require().NoError(os.Chmod(dir, 0o500))
	defer func() { s.Require().NoError(os.Chmod(dir, 0o700)) }()

	err := writeFileAtomic(path, []byte("new content"), 0o600)

	s.Require().Error(err)
	s.Equal("old content", s.readFile(path))
}

func (s *BaseTestSuite) TestWriteFileAtomicRenameError() {
	target := filepath.Join(s.dir, "a-directory")
	s.Require().NoError(os.Mkdir(target, 0o755))

	err := writeFileAtomic(target, []byte("new content"), 0o600)

	s.Require().Error(err)
	s.requireNoTempFiles(s.dir)
	s.DirExists(target)
}
