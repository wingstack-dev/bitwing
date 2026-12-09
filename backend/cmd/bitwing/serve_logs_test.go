package main

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestLogFollowJoinsHistoricalPartialLine(t *testing.T) {
	if os.Getenv("BITWING_TEST_LOG_FOLLOW") == "1" {
		cmd := newRootCmd()
		cmd.SetArgs([]string{"serve", "logs", "--follow", "-o", "json"})
		if e := cmd.Execute(); e != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	paths := isolateServeHome(t)
	if e := os.WriteFile(paths.log, []byte("par"), 0o600); e != nil {
		t.Fatal(e)
	}
	self, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	child := exec.Command(self, "-test.run=^TestLogFollowJoinsHistoricalPartialLine$")
	child.Env = append(os.Environ(), "BITWING_TEST_LOG_FOLLOW=1")
	output, e := child.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = child.Start(); e != nil {
		t.Fatal(e)
	}
	records := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(output).ReadString('\n'); records <- line }()
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	defer func() {
		_ = child.Process.Signal(syscall.SIGTERM)
		select {
		case e := <-done:
			if e != nil {
				t.Errorf("follow: %v", e)
			}
		case <-time.After(2 * time.Second):
			_ = child.Process.Kill()
			<-done
			t.Error("follow did not cancel")
		}
	}()
	select {
	case record := <-records:
		t.Fatalf("emitted incomplete line: %q", record)
	case <-time.After(250 * time.Millisecond):
	}
	f, e := os.OpenFile(paths.log, os.O_APPEND|os.O_WRONLY, 0)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.WriteString("tial\n"); e != nil {
		f.Close()
		t.Fatal(e)
	}
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
	select {
	case record := <-records:
		var got struct {
			Line string `json:"line"`
		}
		if e = json.Unmarshal([]byte(record), &got); e != nil || got.Line != "partial" {
			t.Fatalf("record: %q %v", record, e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("completed line not emitted")
	}
}
