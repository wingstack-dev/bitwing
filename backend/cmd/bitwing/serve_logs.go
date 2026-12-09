package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
)

func serveLogsCmd() *cli.Command {
	var follow bool
	var limit int
	cmd := &cli.Command{Use: "logs", Short: "Show up to 40 log lines; --follow streams new lines", Args: cli.NoArgs}
	cmd.RunE = func(cmd *cli.Command, _ []string) error {
		format, e := cliout.Resolve(cmd)
		if e != nil {
			return e
		}
		if limit < 0 {
			return fmt.Errorf("--limit must be nonnegative")
		}
		paths, e := inspectServePaths()
		if e != nil {
			return e
		}
		f, e := os.OpenFile(paths.log, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if os.IsNotExist(e) && !follow {
			return nil
		}
		if e != nil {
			return e
		}
		defer func() { _ = f.Close() }()
		st, e := f.Stat()
		if e != nil {
			return e
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("service log is not a regular file")
		}
		emit := func(line string) error {
			if len(line) > 65536 {
				return fmt.Errorf("log line exceeds 64 KiB; inspect %s", paths.log)
			}
			if format == cliout.JSON {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
					Kind    string `json:"kind"`
					Tool    string `json:"tool"`
					Service string `json:"service"`
					Line    string `json:"line"`
				}{"log", "bitwing", "server", line})
			}
			_, e := fmt.Fprintln(cmd.OutOrStdout(), line)
			return e
		}
		offset := st.Size()
		pending := ""
		if limit > 0 && offset > 0 {
			start := max(int64(0), offset-(1<<20))
			if _, e = f.Seek(start, io.SeekStart); e != nil {
				return e
			}
			b, e := io.ReadAll(io.LimitReader(f, offset-start))
			if e != nil {
				return e
			}
			text := string(b)
			if start > 0 {
				i := strings.IndexByte(text, '\n')
				if i < 0 {
					return fmt.Errorf("log tail exceeds 1 MiB; inspect %s", paths.log)
				}
				text = text[i+1:]
			}
			if follow && !strings.HasSuffix(text, "\n") {
				boundary := strings.LastIndexByte(text, '\n') + 1
				pending, text = text[boundary:], text[:boundary]
				if len(pending) > 65536 {
					return fmt.Errorf("log line exceeds 64 KiB; inspect %s", paths.log)
				}
			}
			lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
			if text == "" {
				lines = nil
			}
			if start > 0 && len(lines) < limit {
				return fmt.Errorf("requested tail exceeds 1 MiB; reduce --limit or inspect %s", paths.log)
			}
			if len(lines) > limit {
				lines = lines[len(lines)-limit:]
			}
			for _, line := range lines {
				if e = emit(line); e != nil {
					return e
				}
			}
		}
		if !follow {
			return nil
		}
		ctx, cancel := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
		defer cancel()
		return followServeLog(ctx, paths.log, f, offset, pending, emit)
	}
	cmd.Flags().IntVar(&limit, "limit", 40, cli.Flag(cli.Optional, "Number of trailing log records", "", "40"))
	cmd.Flags().BoolVar(&follow, "follow", false, cli.Flag(cli.Optional, "Stream appended records until interrupted", "", ""))
	return cmd
}

func followServeLog(ctx context.Context, path string, f *os.File, offset int64, pending string, emit func(string) error) error {
	defer func() { _ = f.Close() }()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			stat, e := os.Stat(path)
			if e != nil {
				return e
			}
			current, e := f.Stat()
			if e != nil {
				return e
			}
			if !os.SameFile(stat, current) {
				next, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
				if e != nil {
					return e
				}
				ns, e := next.Stat()
				if e != nil || !ns.Mode().IsRegular() {
					next.Close()
					return fmt.Errorf("rotated log is not regular")
				}
				f.Close()
				f = next
				offset = 0
				pending = ""
			}
			if stat.Size() < offset {
				offset = 0
				pending = ""
			}
			if _, e = f.Seek(offset, io.SeekStart); e != nil {
				return e
			}
			b := make([]byte, 32768)
			n, e := f.Read(b)
			if e != nil && !errors.Is(e, io.EOF) {
				return e
			}
			offset += int64(n)
			pending += string(b[:n])
			for {
				i := strings.IndexByte(pending, '\n')
				if i < 0 {
					break
				}
				if e = emit(pending[:i]); e != nil {
					return e
				}
				pending = pending[i+1:]
			}
			if len(pending) > 65536 {
				return fmt.Errorf("log line exceeds 64 KiB; inspect %s", path)
			}
		}
	}
}
