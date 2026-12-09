package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestGitGroupHelpShowsCuratedListing(t *testing.T) {
	root := buildTestRoot()
	buf := &bytes.Buffer{}
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs([]string{"git", "--help"})
	_ = root.Execute()

	got := buf.String()
	if !strings.Contains(got, "Git utilities") {
		t.Errorf("git group --help should show curated listing, got:\n%s", got)
	}
	if !strings.Contains(got, "sync-main") {
		t.Errorf("git group --help should list all subcommands including sync-main, got:\n%s", got)
	}
}

// A child renders its own help, even when its parent has a long description.
func TestGitSubcommandHelpShowsLong(t *testing.T) {
	root := buildTestRoot()
	buf := &bytes.Buffer{}
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs([]string{"git", "branches", "--help"})
	_ = root.Execute()

	got := buf.String()
	const (
		branchesLongOpening  = "Show all branches"
		groupListingOnlyVerb = "sync-main"
	)
	if !strings.Contains(got, branchesLongOpening) {
		t.Errorf("git subcommand --help should render the subcommand's Long text, got:\n%s", got)
	}
	if strings.Contains(got, groupListingOnlyVerb) {
		t.Errorf("git subcommand --help must not render the group's curated listing, got:\n%s", got)
	}
}
