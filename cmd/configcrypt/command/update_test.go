package command

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type UpdateTestSuite struct {
	commandSuite
}

func TestUpdate(t *testing.T) {
	suite.Run(t, new(UpdateTestSuite))
}

// run runs the update command and returns its error and what it printed to stderr.
func (s *UpdateTestSuite) run(c *update) (string, error) {
	s.T().Helper()
	var err error
	stderr := s.captureStderr(func() {
		err = c.Run(context.Background())
	})
	return stderr, err
}

func (s *UpdateTestSuite) TestRunAppendsKey() {
	ring := s.writeKeyring("config.keyring", "v1")
	original := s.readFile(ring)
	c := &update{Base: Base{Key: ring}, KID: "v2"}

	_, err := s.run(c)

	s.Require().NoError(err)
	content := s.readFile(ring)
	s.True(strings.HasPrefix(content, original), "the existing entries must stay untouched")
	lines := strings.Split(strings.TrimSpace(content), "\n")
	s.Require().Len(lines, 2)
	s.True(strings.HasPrefix(lines[1], "v2: "))
	s.Equal(os.FileMode(0o600), s.filePerm(ring))
	s.requireNoTempFiles(s.dir)
}

func (s *UpdateTestSuite) TestRunPrintsInactiveHint() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &update{Base: Base{Key: ring}, KID: "v2"}

	stderr, err := s.run(c)

	s.Require().NoError(err)
	s.Equal("kid v2 appended as inactive; move its line to the top to activate it\n", stderr)
}

func (s *UpdateTestSuite) TestRunKeepsActiveKey() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &update{Base: Base{Key: ring}, KID: "v2"}

	_, err := s.run(c)

	s.Require().NoError(err)
	encoded := s.encryptWith(ring, "secret")
	s.True(strings.HasPrefix(encoded, "ENC(v1:"), "the first entry stays the active key")
	s.Equal("secret", s.decryptWith(ring, encoded))
}

func (s *UpdateTestSuite) TestRunDefaultKID() {
	ring := s.writeKeyring("config.keyring", "v1")
	c := &update{Base: Base{Key: ring}}

	_, err := s.run(c)

	s.Require().NoError(err)
	s.Require().True(strings.HasPrefix(c.KID, "kid-"))
	_, err = time.Parse("20060102", strings.TrimPrefix(c.KID, "kid-"))
	s.Require().NoError(err)
	s.Contains(s.readFile(ring), "\n"+c.KID+": ")
}

func (s *UpdateTestSuite) TestRunKeepsPermissionBits() {
	ring := s.writeFile("config.keyring", "v1: "+testKeyMaterial("v1")+"\n", 0o640)
	c := &update{Base: Base{Key: ring}, KID: "v2"}

	_, err := s.run(c)

	s.Require().NoError(err)
	s.Equal(os.FileMode(0o640), s.filePerm(ring))
}

func (s *UpdateTestSuite) TestRunDuplicateKIDRefused() {
	kid := defaultKID()
	ring := filepath.Join(s.dir, "config.keyring")
	s.Require().NoError((&create{Base: Base{Key: ring}, KID: kid}).Run(context.Background()))
	original := s.readFile(ring)
	c := &update{Base: Base{Key: ring}, KID: kid}

	stderr, err := s.run(c)

	s.Require().EqualError(err, `kid "`+kid+`" already exists or is invalid, pass -kid: `+
		`line 2: duplicate key id '`+kid+`'`)
	s.Empty(stderr)
	s.Equal(original, s.readFile(ring))
	s.requireNoTempFiles(s.dir)
}

func (s *UpdateTestSuite) TestRunInvalidKIDRefused() {
	ring := s.writeKeyring("config.keyring", "v1")
	original := s.readFile(ring)
	c := &update{Base: Base{Key: ring}, KID: "bad/kid"}

	_, err := s.run(c)

	s.Require().EqualError(err, `kid "bad/kid" already exists or is invalid, pass -kid: `+
		`a key id holds only letters, digits, '.', '_' and '-'`)
	s.Equal(original, s.readFile(ring))
	s.requireNoTempFiles(s.dir)
}

func (s *UpdateTestSuite) TestRunCommentKIDRefused() {
	ring := s.writeKeyring("config.keyring", "v1")
	original := s.readFile(ring)
	c := &update{Base: Base{Key: ring}, KID: "#x"}

	_, err := s.run(c)

	s.Require().EqualError(err, `kid "#x" already exists or is invalid, pass -kid: `+
		`a key id holds only letters, digits, '.', '_' and '-'`)
	s.Equal(original, s.readFile(ring))
	s.requireNoTempFiles(s.dir)
}

func (s *UpdateTestSuite) TestRunPaddedKIDRefused() {
	ring := s.writeKeyring("config.keyring", "v1")
	original := s.readFile(ring)
	c := &update{Base: Base{Key: ring}, KID: "v2 "}

	_, err := s.run(c)

	s.Require().EqualError(err, `kid "v2 " already exists or is invalid, pass -kid: `+
		`a key id holds only letters, digits, '.', '_' and '-'`)
	s.Equal(original, s.readFile(ring))
}

// TestRunSymlinkedKeyring writes through a link that sits in a read-only
// directory: every temp file belongs next to the target, not next to the link.
func (s *UpdateTestSuite) TestRunSymlinkedKeyring() {
	if os.Geteuid() == 0 {
		s.T().Skip("root ignores directory permissions")
	}
	s.Require().NoError(os.Mkdir(filepath.Join(s.dir, "data"), 0o700))
	target := s.writeFile(filepath.Join("data", "config.keyring"), "v1: "+testKeyMaterial("v1")+"\n", 0o600)
	links := filepath.Join(s.dir, "links")
	s.Require().NoError(os.Mkdir(links, 0o700))
	link := filepath.Join(links, "config.keyring")
	s.Require().NoError(os.Symlink(target, link))
	s.Require().NoError(os.Chmod(links, 0o500))
	defer func() { s.Require().NoError(os.Chmod(links, 0o700)) }()
	c := &update{Base: Base{Key: link}, KID: "v2"}

	_, err := s.run(c)

	s.Require().NoError(err)
	info, err := os.Lstat(link)
	s.Require().NoError(err)
	s.Equal(os.ModeSymlink, info.Mode().Type())
	s.Contains(s.readFile(target), "\nv2: ")
	s.requireNoTempFiles(filepath.Join(s.dir, "data"))
}

func (s *UpdateTestSuite) TestRunLastLineWithoutLineBreak() {
	ring := s.writeFile("config.keyring", "v1: "+testKeyMaterial("v1")+"\n# old", 0o600)
	c := &update{Base: Base{Key: ring}, KID: "v2"}

	_, err := s.run(c)

	s.Require().NoError(err)
	content := s.readFile(ring)
	s.Require().True(strings.HasPrefix(content, "v1: "+testKeyMaterial("v1")+"\n# old\nv2: "))
	lines := strings.Split(strings.TrimSpace(content), "\n")
	s.Require().Len(lines, 3)
	v2Only := s.writeFile("v2.keyring", lines[2]+"\n", 0o600)
	s.Equal("secret", s.decryptWith(ring, s.encryptWith(v2Only, "secret")), "the new key must load from the keyring")
}

func (s *UpdateTestSuite) TestRunReadOnlyDir() {
	if os.Geteuid() == 0 {
		s.T().Skip("root ignores directory permissions")
	}
	dir := filepath.Join(s.dir, "readonly")
	s.Require().NoError(os.Mkdir(dir, 0o700))
	ring := filepath.Join(dir, "config.keyring")
	s.Require().NoError(os.WriteFile(ring, []byte("v1: "+testKeyMaterial("v1")+"\n"), 0o600))
	s.Require().NoError(os.Chmod(dir, 0o500))
	defer func() { s.Require().NoError(os.Chmod(dir, 0o700)) }()
	c := &update{Base: Base{Key: ring}, KID: "v2"}

	_, err := s.run(c)

	s.Require().ErrorIs(err, os.ErrPermission)
	s.Equal("v1: "+testKeyMaterial("v1")+"\n", s.readFile(ring))
}

func (s *UpdateTestSuite) TestRunMissingKeyring() {
	path := filepath.Join(s.dir, "missing.keyring")
	c := &update{Base: Base{Key: path}, KID: "v2"}

	_, err := s.run(c)

	s.Require().Error(err)
	s.NoFileExists(path)
}

func (s *UpdateTestSuite) TestHelp() {
	c := &update{}

	s.Contains(c.Help(), "configcrypt update")
	s.NotEmpty(c.Synopsis())
}
