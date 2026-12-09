// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/config"
)

// configFlag adds -config to the flags of a subcommand that reads the
// selector's config.
func configFlag(flags *flag.FlagSet) *string {
	return flags.String("config", "", "the selector's config, a YAML file (default: "+testimpact.DefaultConfigFile+" under the root when it is there, else the neutral defaults)")
}

// readConfig reads the config a subcommand runs by: the file -config names,
// a relative path taken from the current directory; else the root's
// testimpact.DefaultConfigFile where it is there; else the neutral
// defaults. It is read from the file system and never from git, whichever
// commit the subcommand judges: a replay of an old commit runs by today's
// config. The config's File is its path under the root, where it lies
// under it, so that a change to it runs every test. Nothing is printed of
// which file was read.
func readConfig(file, root string) (*testimpact.Config, error) {
	if file != "" {
		cfg, err := config.Load(file)
		if err != nil {
			return nil, err
		}
		cfg.File = underRoot(file, root)
		return &cfg, nil
	}
	at := filepath.Join(root, testimpact.DefaultConfigFile)
	if _, err := os.Stat(at); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		cfg := config.Neutral()
		return &cfg, nil
	}
	cfg, err := config.Load(at)
	if err != nil {
		return nil, err
	}
	cfg.File = testimpact.DefaultConfigFile
	return &cfg, nil
}

// underRoot returns file's path under root, with forward slashes; "" when
// it lies outside root.
func underRoot(file, root string) string {
	absFile, err := filepath.Abs(file)
	if err != nil {
		return ""
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(absRoot, absFile)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.ToSlash(rel)
}

// needPrefix derives cfg's module prefix from the working tree at root
// where the config gives none (config.Resolve), for a subcommand that reads
// import paths but judges no tree: a prefix the config gives is taken as
// it is there.
func needPrefix(cfg *testimpact.Config, root string) error {
	if cfg.ModulePrefix != "" {
		return nil
	}
	return config.Resolve(cfg, diskText{root: root}.Read)
}
