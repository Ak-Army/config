package command

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"github.com/Ak-Army/config/crypto"
)

type CreateTestSuite struct {
	commandSuite
}

func TestCreate(t *testing.T) {
	suite.Run(t, new(CreateTestSuite))
}

func (s *CreateTestSuite) TestRunNewKeyring() {
	path := filepath.Join(s.dir, "nested", "config.keyring")
	c := &create{Base: Base{Key: path}, KID: "v1"}

	s.Require().NoError(c.Run(context.Background()))

	s.Equal(os.FileMode(0o600), s.filePerm(path))
	kid, key, found := strings.Cut(strings.TrimSpace(s.readFile(path)), ": ")
	s.Require().True(found)
	s.Equal("v1", kid)
	raw, err := base64.StdEncoding.DecodeString(key)
	s.Require().NoError(err)
	s.Len(raw, 32)
}

func (s *CreateTestSuite) TestRunKeyringIsLoadable() {
	path := filepath.Join(s.dir, "config.keyring")
	c := &create{Base: Base{Key: path}, KID: "v1"}

	s.Require().NoError(c.Run(context.Background()))

	ring, err := crypto.New(path, keyParser)
	s.Require().NoError(err)
	encoded, err := ring.EncryptValue("secret")
	s.Require().NoError(err)
	s.Equal("secret", s.decryptWith(path, encoded))
}

func (s *CreateTestSuite) TestRunKeyringDirIsPrivate() {
	dir := filepath.Join(s.dir, "nested")
	c := &create{Base: Base{Key: filepath.Join(dir, "config.keyring")}, KID: "v1"}

	s.Require().NoError(c.Run(context.Background()))

	s.Equal(os.FileMode(0o700), s.filePerm(dir))
}

func (s *CreateTestSuite) TestRunExistingKeyringKept() {
	path := s.writeKeyring("config.keyring", "v0")
	original := s.readFile(path)
	c := &create{Base: Base{Key: path}, KID: "v1"}

	err := c.Run(context.Background())

	s.Require().EqualError(err, "keyring "+path+" already exists, pass -force to overwrite it")
	s.Equal(original, s.readFile(path))
}

func (s *CreateTestSuite) TestRunForceOverwrites() {
	path := s.writeKeyring("config.keyring", "v0")
	c := &create{Base: Base{Key: path}, KID: "v1", Force: true}

	s.Require().NoError(c.Run(context.Background()))

	content := s.readFile(path)
	s.Equal(1, strings.Count(content, "\n"))
	s.True(strings.HasPrefix(content, "v1: "))
	s.True(strings.HasPrefix(s.encryptWith(path, "secret"), "ENC(v1:"))
}

func (s *CreateTestSuite) TestRunForceOnDirectory() {
	path := filepath.Join(s.dir, "config.keyring")
	s.Require().NoError(os.Mkdir(path, 0o700))
	c := &create{Base: Base{Key: path}, KID: "v1", Force: true}

	err := c.Run(context.Background())

	s.Require().ErrorIs(err, syscall.EISDIR)
	s.DirExists(path)
}

func (s *CreateTestSuite) TestRunDefaultKID() {
	path := filepath.Join(s.dir, "config.keyring")
	c := &create{Base: Base{Key: path}}

	s.Require().NoError(c.Run(context.Background()))

	s.Require().True(strings.HasPrefix(c.KID, "kid-"))
	_, err := time.Parse("20060102", strings.TrimPrefix(c.KID, "kid-"))
	s.Require().NoError(err)
	s.True(strings.HasPrefix(s.readFile(path), c.KID+": "))
}

func (s *CreateTestSuite) TestRunInvalidKIDRefused() {
	dir := filepath.Join(s.dir, "nested")
	path := filepath.Join(dir, "config.keyring")
	c := &create{Base: Base{Key: path}, KID: "#x"}

	err := c.Run(context.Background())

	s.Require().EqualError(err, `kid "#x" is invalid, pass -kid: a key id holds only letters, digits, '.', '_' and '-'`)
	s.NoFileExists(path)
	s.NoDirExists(dir)
}

func (s *CreateTestSuite) TestRunInvalidKIDKeepsExistingKeyring() {
	path := s.writeKeyring("config.keyring", "v0")
	original := s.readFile(path)
	c := &create{Base: Base{Key: path}, KID: "bad kid", Force: true}

	err := c.Run(context.Background())

	s.Require().EqualError(err, `kid "bad kid" is invalid, pass -kid: a key id holds only letters, digits, '.', '_' and '-'`)
	s.Equal(original, s.readFile(path))
}

func (s *CreateTestSuite) TestRunMkdirError() {
	blocker := s.writeFile("blocker", "not a directory", 0o600)
	c := &create{Base: Base{Key: filepath.Join(blocker, "config.keyring")}, KID: "v1"}

	err := c.Run(context.Background())

	s.Require().Error(err)
}

func (s *CreateTestSuite) TestHelp() {
	c := &create{}

	s.Contains(c.Help(), "configcrypt create")
	s.NotEmpty(c.Synopsis())
}
