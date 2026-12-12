// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

// Package entry is the shared start-up of the module's binaries: it turns
// SIGINT and SIGTERM into a cancelled context, answers "version", prints a
// failure once and maps it to an exit code.
package entry

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/forgecart/test-impact/internal/fail"
)

// Codes that Main maps to their own exit codes.
const (
	// CodeUsage marks a wrong command line. Exit code 64.
	CodeUsage fail.Code = "entry.usage"
	// CodeNotBuilt marks a binary or mode whose body does not exist yet.
	// Exit code 70.
	CodeNotBuilt fail.Code = "entry.not_built"
	// CodeReported marks a failure the body already wrote to standard error,
	// in the format its caller chose (such as --format=json). Run writes
	// nothing more, and still maps the exit code from the codes in its chain.
	CodeReported fail.Code = "entry.reported"
)

// Exit codes returned by Main.
const (
	ExitOK       = 0
	ExitFailure  = 1
	ExitUsage    = 64
	ExitNotBuilt = 70
)

// Body is the work of one binary. It must return when ctx is cancelled.
type Body func(ctx context.Context, args []string, stdout, stderr io.Writer) error

// Main runs body with the process arguments and standard streams and returns
// the exit code for os.Exit. The single argument "version" is answered here.
func Main(name string, body Body) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return Run(ctx, name, body, os.Args[1:], os.Stdout, os.Stderr)
}

// Run is Main with its inputs passed in, for tests and for callers that
// already own a context.
func Run(ctx context.Context, name string, body Body, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "version" {
		_, _ = fmt.Fprintf(stdout, "%s %s %s\n", name, Revision(), GoVersion())
		return ExitOK
	}
	err := body(ctx, args, stdout, stderr)
	if err == nil {
		return ExitOK
	}
	if !fail.Has(err, CodeReported) {
		_, _ = fmt.Fprintf(stderr, "%s: %v\n", name, err)
	}
	switch {
	case fail.Has(err, CodeUsage):
		return ExitUsage
	case fail.Has(err, CodeNotBuilt):
		return ExitNotBuilt
	default:
		return ExitFailure
	}
}

// Revision returns the commit the binary was built from, with "+dirty" when
// the tree had local changes, or "unknown" when the build recorded none.
func Revision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	revision, dirty := "", false
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			dirty = setting.Value == "true"
		}
	}
	if revision == "" {
		return "unknown"
	}
	if dirty {
		return revision + "+dirty"
	}
	return revision
}

// GoVersion returns the Go release the binary was built with, such as
// "go1.27.5", or "unknown" when the build recorded none.
func GoVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.GoVersion == "" {
		return "unknown"
	}
	return info.GoVersion
}
