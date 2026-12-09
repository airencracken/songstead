// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/airencracken/comfylib/autobackup"
	"github.com/airencracken/songstead/internal/store"
)

func rehearseRestore(ctx context.Context, args []string, out io.Writer) (err error) {
	flags := flag.NewFlagSet("songstead rehearse-restore", flag.ContinueOnError)
	flags.SetOutput(out)
	input := flags.String("input", "", "Songstead snapshot database")
	scratch := flags.String("scratch-dir", "", "parent for the disposable restore directory (defaults to the system temp directory)")
	limit := flags.Int64("max-bytes", 5<<30, "maximum snapshot size")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *input == "" || *limit < 1 || flags.NArg() != 0 {
		return errors.New("provide --input and a positive --max-bytes")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(*input + suffix); !errors.Is(err, os.ErrNotExist) {
			return errors.New("database has SQLite sidecars; use a completed snapshot")
		}
	}
	dir, err := os.MkdirTemp(*scratch, "songstead-rehearsal-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	path := filepath.Join(dir, "songstead.db")
	if err := autobackup.CopyPrivate(ctx, *input, path, *limit); err != nil {
		return fmt.Errorf("copy snapshot: %w", err)
	}
	if err := store.ValidateSnapshot(ctx, path); err != nil {
		return fmt.Errorf("validate snapshot: %w", err)
	}
	s, err := store.Open(path)
	if err != nil {
		return fmt.Errorf("migrate restored snapshot: %w", err)
	}
	if err := s.Close(); err != nil {
		return err
	}
	if err := store.ValidateSnapshot(ctx, path); err != nil {
		return fmt.Errorf("read migrated snapshot: %w", err)
	}
	_, err = fmt.Fprintln(out, "Songstead restore, migrations and database checks passed.")
	return err
}
