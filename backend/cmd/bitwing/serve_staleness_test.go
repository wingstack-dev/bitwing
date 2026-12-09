package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchDaemonBuild(t *testing.T) {
	t.Run("reports revision and dirty from /version", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"vcs_revision":"abc123","dirty":true,"go_version":"go1.22"}`))
		}))
		defer ts.Close()
		build, err := fetchDaemonBuild(ts.URL, "")
		ok := err == nil
		if !ok {
			t.Fatal("ok = false, want true")
		}
		if build.VCSRevision != "abc123" || !build.Dirty {
			t.Errorf("build = %+v, want abc123 dirty", build)
		}
	})

	t.Run("older daemon without /version reports not ok", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		defer ts.Close()
		if _, err := fetchDaemonBuild(ts.URL, ""); err == nil {
			t.Error("ok = true for a daemon missing /version, want false")
		}
	})

	t.Run("empty revision reports not ok", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"vcs_revision":"","go_version":"go1.22"}`))
		}))
		defer ts.Close()
		if _, err := fetchDaemonBuild(ts.URL, ""); err == nil {
			t.Error("ok = true for an empty revision, want false")
		}
	})

	t.Run("unreachable daemon reports not ok", func(t *testing.T) {
		if _, err := fetchDaemonBuild("http://127.0.0.1:0", ""); err == nil {
			t.Error("ok = true for an unreachable daemon, want false")
		}
	})
}

func TestDaemonBuildProbeSendsTheTokenAndNamesARefusal(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"vcs_revision": "abc"})
	}))
	defer ts.Close()
	if _, err := fetchDaemonBuild(ts.URL, ""); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("without the token: %v", err)
	}
	build, err := fetchDaemonBuild(ts.URL, "fixture")
	if err != nil || build.VCSRevision != "abc" {
		t.Fatalf("with the token: %+v, %v", build, err)
	}
}
