package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/Ak-Army/cli"
	"github.com/Ak-Army/xlog"

	_ "github.com/Ak-Army/config/cmd/configcrypt/command"
)

// Exit codes of configcrypt.
const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
)

func main() {
	os.Exit(run(os.Args, os.Stdout, os.Stderr))
}

// run executes the command of args and returns the exit code. cli prints a
// usage error itself, together with the help; any other error is printed here.
func run(args []string, stdout, stderr io.Writer) int {
	ctx := xlog.NewContext(context.Background(), initLogger())
	c := cli.New("configcrypt", "1.1.0")
	c.HelpWriter = stdout
	c.ErrorWriter = stderr
	cli.RootCommand().Authors = []string{"Ak-Army"}
	err := c.Run(ctx, args)
	if err == nil {
		return exitOK
	}
	var usageErr *cli.UsageError
	if errors.As(err, &usageErr) {
		return exitUsage
	}
	_, _ = fmt.Fprintln(stderr, err)
	return exitFailure
}

func initLogger() xlog.Logger {
	xlog.SetLogger(xlog.NopLogger)
	multiOutput := xlog.MultiOutput{}
	multiOutput = append(multiOutput, xlog.NewConsoleOutput())
	conf := xlog.Config{
		Level:  xlog.LevelInfo,
		Output: multiOutput,
	}
	log.SetFlags(0)
	l := xlog.New(conf)
	xlog.SetLogger(l)
	log.SetOutput(l)

	return l
}
