// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// checkRelated refuses a command line of plan that cannot mean its -related: one
// without the config that says what a service is; one that is not of a change, or
// is a recording's, which runs all that is picked; one with an argument that is no
// flag, for it may be "-related false"; and one in a run of the merge queue, after
// which the change lands: no later run would be left for the tests left out.
func checkRelated(cfg *testimpact.Config, base string, recording bool, rest []string, getenv func(string) string) error {
	switch {
	case len(rest) > 0:
		return fail.Newf(entry.CodeUsage, "plan -related: %q is no flag, and no flag after it was read; a value needs an equals sign, as in -related=false", rest[0])
	case cfg.Related == nil:
		return fail.New(entry.CodeUsage, "plan -related needs the config's section related, which says what a service of the repository is")
	case base == "":
		return fail.New(entry.CodeUsage, "plan takes -related with -base alone: the plan of a change is narrowed, and none of a recording")
	case recording:
		return fail.New(entry.CodeUsage, "plan takes -related with none of -every, -rest, -full-after, -full-landings, -min-age and -shards: a recording's plan is never narrowed")
	case getenv(eventVariable) == queueEvent:
		return fail.Newf(entry.CodeUsage, "plan -related in a run of the merge queue (%s is %s): the change lands after it, and no later run is left for the tests left out", eventVariable, queueEvent)
	}
	return nil
}
