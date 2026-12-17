package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ak-Army/cli"
	"github.com/Ak-Army/xlog"
	"github.com/stretchr/testify/suite"
)

// The commands are global singletons whose current field values become the
// flag defaults of the next run, so these tests cover only the exit codes and
// the output streams; the flags are tested on fresh structs in the command
// package.
type MainTestSuite struct {
	suite.Suite
	stdout bytes.Buffer
	stderr bytes.Buffer
}

func TestMain(t *testing.T) {
	suite.Run(t, new(MainTestSuite))
}

func (s *MainTestSuite) SetupTest() {
	s.stdout.Reset()
	s.stderr.Reset()
}

func (s *MainTestSuite) TearDownTest() {
	xlog.SetLogger(xlog.NopLogger)
}

func (s *MainTestSuite) TestInitLoggerSetsGlobalLogger() {
	l := initLogger()
	s.Require().NotNil(l)
	s.Same(l, xlog.GetLogger())
}

func (s *MainTestSuite) TestSubCommandsRegistered() {
	subCommands := cli.RootCommand().SubCommands()

	s.Contains(subCommands, "create")
	s.Contains(subCommands, "update")
	s.Contains(subCommands, "encrypt")
	s.Contains(subCommands, "decrypt")
}

func (s *MainTestSuite) TestRunCommandErrorExitsOne() {
	missing := filepath.Join(s.T().TempDir(), "missing.keyring")

	code := run([]string{"configcrypt", "encrypt", "-key", missing, "-in", "x"}, &s.stdout, &s.stderr)

	s.Equal(1, code)
	s.Equal("open "+missing+": no such file or directory\n", s.stderr.String())
	s.Empty(s.stdout.String())
}

func (s *MainTestSuite) TestRunUsageErrorExitsTwo() {
	code := run([]string{"configcrypt", "bogus"}, &s.stdout, &s.stderr)

	s.Equal(2, code)
	s.True(strings.HasPrefix(s.stderr.String(), "unknown command \"bogus\"\n\n"))
	s.Equal(1, strings.Count(s.stderr.String(), "unknown command"), "the usage error is printed once")
	s.Empty(s.stdout.String())
}

func (s *MainTestSuite) TestRunWithoutArgsPrintsHelp() {
	code := run([]string{"configcrypt"}, &s.stdout, &s.stderr)

	s.Equal(0, code)
	s.Contains(s.stdout.String(), "Commands:")
	s.Contains(s.stdout.String(), "create")
	s.Empty(s.stderr.String())
}
