package main

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
)

func portsCmd() *cli.Command {
	cmd := &cli.Command{Use: "ports", Short: "Show and manage listening ports"}
	cmd.AddCommand(portsListCmd(), portsKillCmd())
	return cmd
}

type listeningPort struct {
	Port    string `json:"port"`
	PID     string `json:"pid"`
	Process string `json:"process"`
	User    string `json:"user"`
}

func lsof(args ...string) (string, error) {
	out, err := exec.Command("lsof", args...).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && len(out) == 0 && len(exit.Stderr) == 0 {
			return "", nil
		}
		return "", fmt.Errorf("lsof: %w", err)
	}
	return string(out), nil
}

func portsListCmd() *cli.Command {
	cmd := &cli.Command{
		Use: "list", Short: "Show all listening ports", Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			out, err := lsof("-iTCP", "-sTCP:LISTEN", "-nP")
			if err != nil {
				return err
			}
			rows := []listeningPort{}
			seen := map[string]bool{}
			lines := strings.Split(strings.TrimSpace(out), "\n")
			for _, line := range lines[1:] {
				fields := strings.Fields(line)
				if len(fields) < 9 {
					return fmt.Errorf("unrecognized lsof record")
				}
				colon := strings.LastIndexByte(fields[8], ':')
				if colon < 0 {
					return fmt.Errorf("unrecognized lsof address")
				}
				port := fields[8][colon+1:]
				key := fields[1] + ":" + port
				if seen[key] {
					continue
				}
				seen[key] = true
				rows = append(rows, listeningPort{port, fields[1], fields[0], fields[2]})
			}
			if format == cliout.JSON {
				return cliout.EmitNDJSON(cmd.OutOrStdout(), rows)
			}
			for _, row := range rows {
				if format == cliout.Plain {
					fmt.Fprintln(cmd.OutOrStdout(), row.Port)
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "%-8s %-8s %-20s %s\n", row.Port, row.PID, row.Process, row.User)
				}
			}
			return nil
		},
	}
	return cmd
}

func portsKillCmd() *cli.Command {
	var port string
	cmd := &cli.Command{
		Use: "kill", Short: "Kill the process listening on a port", Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			number, err := strconv.Atoi(port)
			if err != nil || number < 1 || number > 65535 {
				return fmt.Errorf("--port must be between 1 and 65535")
			}
			out, err := lsof("-iTCP:"+port, "-sTCP:LISTEN", "-t")
			if err != nil {
				return err
			}
			pids := strings.Fields(out)
			seen := map[string]bool{}
			for _, pid := range pids {
				if seen[pid] {
					continue
				}
				seen[pid] = true
				if err := exec.Command("kill", "-9", pid).Run(); err != nil {
					return fmt.Errorf("kill PID %s: %w", pid, err)
				}
			}
			if format == cliout.JSON {
				return cliout.EmitJSON(cmd.OutOrStdout(), struct {
					Port string   `json:"port"`
					PIDs []string `json:"pids"`
				}{port, pids})
			}
			for _, pid := range pids {
				if format == cliout.Plain {
					fmt.Fprintln(cmd.OutOrStdout(), pid)
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "Killed PID %s on port %s\n", pid, port)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&port, "port", "p", "", "Port number (required)")
	return cmd
}
