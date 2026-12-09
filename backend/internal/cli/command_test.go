package cli

import (
	"bytes"
	"reflect"
	"testing"
)

func TestFindUsesSelectedRouteFlagArity(t *testing.T) {
	for _, args := range [][]string{{"-a", "tools", "git", "branches"}, {"tools", "git", "-hC", "/tmp", "branches"}, {"tools", "git", "-C", "branches", "branches"}, {"tools", "git", "branches", "-C/tmp"}} {
		root := &Command{Use: "bitwing"}
		serve := &Command{Use: "serve"}
		serve.Flags().StringP("addr", "a", "", "")
		tools := &Command{Use: "tools"}
		git := &Command{Use: "git"}
		branches := &Command{Use: "branches"}
		branches.Flags().BoolP("all", "a", false, "")
		git.PersistentFlags().StringP("chdir", "C", "", "")
		root.AddCommand(serve, tools)
		tools.AddCommand(git)
		git.AddCommand(branches)
		target, rest, err := root.Find(args)
		if err != nil || target != branches {
			t.Fatalf("%v resolved to %s: %v", args, target.CommandPath(), err)
		}
		if err := target.ParseFlags(rest); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
}

func TestFindPreservesChildBoundary(t *testing.T) {
	root := &Command{Use: "bitwing"}
	child := &Command{Use: "child"}
	root.AddCommand(child)
	got, rest, err := root.Find([]string{"child", "--", "--output", "raw", "child"})
	if err != nil || got != child || !reflect.DeepEqual(rest, []string{"--", "--output", "raw", "child"}) {
		t.Fatalf("%v %v %v", got, rest, err)
	}
}

func TestValidationRunsBeforeAction(t *testing.T) {
	ran := false
	cmd := &Command{Use: "write", RunE: func(*Command, []string) error { ran = true; return nil }, PersistentPreRunE: func(*Command, []string) error { ran = true; return nil }}
	cmd.Flags().String("id", "", "")
	if err := cmd.MarkFlagRequired("id"); err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs([]string{})
	cmd.SetOut(&bytes.Buffer{})
	if err := cmd.Execute(); err == nil || ran {
		t.Fatalf("missing flag ran an action: %v", err)
	}
}
