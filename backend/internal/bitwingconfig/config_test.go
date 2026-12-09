package bitwingconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func stateDir(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".bitwing")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func rawYAML(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := yaml.Unmarshal(data, &m); err != nil {
		t.Fatalf("parse %s: %v\n%s", path, err, data)
	}
	return m
}

func TestSaveLoadRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	want := Config{
		SourceDir: "/tmp/bitwing-source",
		Backup:    BackupConfig{KeepCount: 14, UploadCommand: "cp {} dest", DownloadCommand: "cp src {}"},
		Profiles: map[string]Profile{
			"desktop": {Transport: RemoteTransportHTTP, HTTP: &HTTPRemote{URL: "http://desktop:3201", Token: "t"}},
		},
		Profile: "desktop",
	}
	if err := Save(want); err != nil {
		t.Fatalf("save: %v", err)
	}

	got, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.SourceDir != want.SourceDir || got.Profile != "desktop" {
		t.Errorf("loaded config = %+v", got)
	}
	if got.Backup != want.Backup {
		t.Errorf("loaded backup = %+v", got.Backup)
	}
	if p := got.Profiles["desktop"]; p.HTTP == nil || p.HTTP.URL != "http://desktop:3201" || p.HTTP.Token != "t" {
		t.Errorf("loaded profile = %+v", p)
	}
}

// The current profile is the first line: the one fact a reader wants first.
func TestSaveWritesTheCurrentProfileFirst(t *testing.T) {
	dir := stateDir(t)
	if err := Save(Config{SourceDir: "/x", Backup: BackupConfig{KeepCount: 3}}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ConfigFileName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "profile: local\n") {
		t.Errorf("config does not start with the current profile:\n%s", data)
	}
}

func TestLoadRemovesDeletedKeysAndKeepsUnknownOnes(t *testing.T) {
	dir := stateDir(t)
	path := filepath.Join(dir, ConfigFileName)
	seed := "default_owner: old\nagent_backend: codex\ngithub_token: gone\nfuture_key:\n  keep: true\n"
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
	fields := rawYAML(t, path)
	for _, key := range []string{"default_owner", "agent_backend", "github_token"} {
		if _, present := fields[key]; present {
			t.Errorf("removed key %s survived migration: %v", key, fields)
		}
	}
	future, _ := fields["future_key"].(map[string]any)
	if future["keep"] != true {
		t.Errorf("unknown config key was not preserved: %v", fields)
	}
	if fields["profile"] != "local" {
		t.Errorf("migration did not write the current profile: %v", fields)
	}
}

func TestLoadThenSavePreservesUnknownKeys(t *testing.T) {
	dir := stateDir(t)
	path := filepath.Join(dir, ConfigFileName)
	if err := os.WriteFile(path, []byte("agent_backend: gone\nfuture_key:\n  keep: true\nbackup:\n  keep_count: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Backup.KeepCount = 14
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	fields := rawYAML(t, path)
	if _, present := fields["agent_backend"]; present {
		t.Errorf("removed key survived save: %v", fields)
	}
	if future, _ := fields["future_key"].(map[string]any); future["keep"] != true {
		t.Errorf("unknown key was not preserved: %v", fields)
	}
	if backup, _ := fields["backup"].(map[string]any); backup["keep_count"] != 14 {
		t.Errorf("known field was not updated: %v", fields)
	}
}

// A config.json from an older build becomes config.yaml on first load, its
// remote block becomes the current profile, and the old file is set aside.
func TestLoadMigratesLegacyJSONWithARemoteBlock(t *testing.T) {
	dir := stateDir(t)
	legacy := `{"backup":{"upload_command":"cp {} dest"},"profiles":{"laptop":{"transport":"ssh","ssh":{"host":"desktop","bitwing":"/opt/bw"}}},"remote":{"transport":"ssh","ssh":{"host":"desktop"}},"source_dir":"/src","future_key":{"keep":true}}`
	if err := os.WriteFile(filepath.Join(dir, legacyConfigFileName), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Profile != "laptop" || cfg.SourceDir != "/src" || cfg.Backup.UploadCommand != "cp {} dest" {
		t.Errorf("migrated config = %+v", cfg)
	}
	if _, err := cfg.HTTPRoute(); err == nil || !strings.Contains(err.Error(), "bitwing docs overview") {
		t.Errorf("a migrated ssh profile must refuse with the docs command: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, legacyConfigFileName)); !os.IsNotExist(err) {
		t.Error("legacy config.json was not set aside")
	}
	if _, err := os.Stat(filepath.Join(dir, migratedLegacyName)); err != nil {
		t.Error("legacy config.json was not kept as config.json.migrated")
	}
	fields := rawYAML(t, filepath.Join(dir, ConfigFileName))
	if _, present := fields["remote"]; present {
		t.Errorf("remote block survived: %v", fields)
	}
	if future, _ := fields["future_key"].(map[string]any); future["keep"] != true {
		t.Errorf("unknown key lost in migration: %v", fields)
	}
}

// A legacy remote block named an ssh host. It becomes a profile the transport
// check refuses, so the machine fails loudly instead of routing to an empty
// local file.
func TestLoadCarriesALegacyRemoteBlockAsARefusedProfile(t *testing.T) {
	dir := stateDir(t)
	if err := os.WriteFile(filepath.Join(dir, ConfigFileName), []byte("remote:\n  transport: ssh\n  ssh:\n    host: desktop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Profile != "desktop" {
		t.Errorf("current profile = %q, want the legacy host", cfg.Profile)
	}
	if _, err := cfg.HTTPRoute(); err == nil || !strings.Contains(err.Error(), "bitwing docs overview") {
		t.Errorf("routing must refuse with the docs command: %v", err)
	}
	if _, present := rawYAML(t, filepath.Join(dir, ConfigFileName))["remote"]; present {
		t.Error("remote block survived")
	}
}

func TestMigrateRemovedStateDeletesSpecAndModelArtifacts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	modelDir := filepath.Join(home, ".config", "bitwing")
	if err := os.MkdirAll(modelDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modelDir, "config.yaml"), []byte("model: x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	specDir := filepath.Join(home, ".bitwing", "repos", "r1", "specs")
	if err := os.MkdirAll(specDir, 0o755); err != nil {
		t.Fatal(err)
	}
	serve := filepath.Join(home, ".bitwing", "serve.json")
	if err := os.WriteFile(serve, []byte(`{"addr":"127.0.0.1:1","model":"gone"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := MigrateRemovedState(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(modelDir, "config.yaml")); !os.IsNotExist(err) {
		t.Error("model config survived")
	}
	if _, err := os.Stat(specDir); !os.IsNotExist(err) {
		t.Error("spec artifacts survived")
	}
	data, err := os.ReadFile(serve)
	if err != nil || strings.Contains(string(data), "model") {
		t.Errorf("serve options still carry model: %v %s", err, data)
	}
}

func TestInitFileWritesDefaultConfigWithSourceDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	res, err := InitFile(false, "/example/checkout")
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	if !res.Created {
		t.Fatal("first InitFile should report created")
	}
	if _, err := os.Stat(res.Path); err != nil || filepath.Base(res.Path) != ConfigFileName {
		t.Fatalf("config not written at %s: %v", res.Path, err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	wantSrc := "/example/checkout"
	if cfg.SourceDir != wantSrc || cfg.CurrentProfileName() != LocalProfileName {
		t.Errorf("config = %+v, want source %q and local", cfg, wantSrc)
	}
	if res.SourceDir != wantSrc {
		t.Errorf("reported source_dir = %q, want %q", res.SourceDir, wantSrc)
	}
}

func TestInitFileTopsUpMissingKeysPreservingCustomValues(t *testing.T) {
	dir := stateDir(t)
	if err := os.WriteFile(filepath.Join(dir, ConfigFileName), []byte("future_key: keep\n"), 0o600); err != nil {
		t.Fatalf("seed write: %v", err)
	}
	res, err := InitFile(false, "/example/checkout")
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	if res.Created || res.Rewritten {
		t.Fatalf("expected an additive top-up, got %+v", res)
	}
	if !containsStr(res.AddedKeys, "source_dir") || !containsStr(res.AddedKeys, "profile") {
		t.Errorf("missing keys were not added; added=%v", res.AddedKeys)
	}
	got, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.SourceDir != "/example/checkout" {
		t.Errorf("source_dir not defaulted after top-up: %q", got.SourceDir)
	}
	if fields := rawYAML(t, filepath.Join(dir, ConfigFileName)); fields["future_key"] != "keep" {
		t.Errorf("top-up lost the unrelated key: %v", fields)
	}
}

func TestInitFileForceOverwrites(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := Save(Config{SourceDir: "/custom/checkout"}); err != nil {
		t.Fatalf("seed save: %v", err)
	}
	res, err := InitFile(true, "")
	if err != nil {
		t.Fatalf("init --force: %v", err)
	}
	if !res.Rewritten {
		t.Fatalf("--force should report rewritten, got %+v", res)
	}
	got, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.SourceDir != "" {
		t.Errorf("--force did not reset source_dir: %q", got.SourceDir)
	}
}

func TestInitFileCompleteConfigIsNoOp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if _, err := InitFile(false, ""); err != nil {
		t.Fatalf("first init: %v", err)
	}
	path := filepath.Join(home, ".bitwing", ConfigFileName)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	res, err := InitFile(false, "")
	if err != nil {
		t.Fatalf("second init: %v", err)
	}
	if !res.UpToDate() {
		t.Errorf("complete config should be up to date, got %+v", res)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Errorf("no-op init rewrote the file:\nbefore=%s\nafter=%s", before, after)
	}
}

func TestLoadLeavesSourceDirEmptyWhenNoConfigFileExists(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	got, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.SourceDir != "" || got.CurrentProfileName() != LocalProfileName {
		t.Errorf("config with no file = %+v", got)
	}
}

func TestLoadLeavesSourceDirUnset(t *testing.T) {
	dir := stateDir(t)
	path := filepath.Join(dir, ConfigFileName)
	if err := os.WriteFile(path, []byte("profile: local\nbackup:\n  keep_count: 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.SourceDir != "" {
		t.Errorf("source_dir unexpectedly set: %q", got.SourceDir)
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "source_dir") {
		t.Errorf("source_dir appeared on disk: %v %s", err, data)
	}
}

func TestNonMappingConfigIsRejectedAndForceInitRepairsIt(t *testing.T) {
	dir := stateDir(t)
	path := filepath.Join(dir, ConfigFileName)
	if err := os.WriteFile(path, []byte("- just\n- a list\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "top level must be a YAML mapping") {
		t.Fatalf("Load error = %v, want mapping-shape error", err)
	}
	if err := Save(Config{}); err == nil || !strings.Contains(err.Error(), "top level must be a YAML mapping") {
		t.Fatalf("Save error = %v, want mapping-shape error", err)
	}
	if _, err := InitFile(false, ""); err == nil || !strings.Contains(err.Error(), "top level must be a YAML mapping") {
		t.Fatalf("InitFile error = %v, want mapping-shape error", err)
	}
	if _, err := InitFile(true, ""); err != nil {
		t.Fatalf("force init: %v", err)
	}
	if _, err := Load(); err != nil {
		t.Fatalf("Load after force repair: %v", err)
	}
}

func TestCurrentProfileAndRoute(t *testing.T) {
	cfg := Config{Profiles: map[string]Profile{
		"desktop": {Transport: RemoteTransportHTTP, HTTP: &HTTPRemote{URL: "http://desktop:3201", Token: "t"}},
	}}
	if r, err := cfg.HTTPRoute(); err != nil || r != nil || cfg.RoutesAway() {
		t.Errorf("empty profile should be local: %+v, %v", r, err)
	}
	if err := cfg.SetCurrent("desktop"); err != nil {
		t.Fatal(err)
	}
	r, err := cfg.HTTPRoute()
	if err != nil || r == nil || r.URL != "http://desktop:3201" || !cfg.RoutesAway() {
		t.Errorf("route = %+v, %v", r, err)
	}
	if err := cfg.SetCurrent("nowhere"); err == nil || !strings.Contains(err.Error(), "bitwing profile set --name nowhere") {
		t.Errorf("selecting an undefined profile: %v", err)
	}
	if err := cfg.SetCurrent(LocalProfileName); err != nil || cfg.RoutesAway() {
		t.Errorf("back to local: %v", err)
	}
	cfg.Profile = "ghost"
	if _, err := cfg.HTTPRoute(); err == nil || !strings.Contains(err.Error(), "bitwing profile use local") {
		t.Errorf("a current profile that no longer exists must fail loudly: %v", err)
	}
	if name, ok := cfg.ProfileNameForURL("http://desktop:3201/"); !ok || name != "desktop" {
		t.Errorf("profile for url = %q, %v", name, ok)
	}
	cfg.UpsertHTTPProfile("pi", "http://pi.local:3201", "")
	if cfg.Profiles["pi"].HTTP.URL != "http://pi.local:3201" {
		t.Errorf("upsert = %+v", cfg.Profiles["pi"])
	}
	if names := cfg.ProfileNames(); strings.Join(names, ",") != "desktop,local,pi" {
		t.Errorf("profile names = %v", names)
	}
}

func TestProfileValidateRejectsWhatRoutingCannotUse(t *testing.T) {
	cases := map[string]Profile{
		"empty transport":  {},
		"http without url": {Transport: RemoteTransportHTTP},
		"removed ssh":      {Transport: "ssh"},
		"unknown":          {Transport: "carrier-pigeon"},
	}
	for name, p := range cases {
		if err := p.Validate(); err == nil {
			t.Errorf("%s: validated %+v", name, p)
		}
	}
	cfg := Config{Profiles: map[string]Profile{"bad": {Transport: RemoteTransportHTTP}}}
	if _, err := cfg.LookupProfile("bad"); err == nil || !strings.Contains(err.Error(), `profile "bad"`) {
		t.Errorf("invalid stored profile error = %v", err)
	}
	cfg = Config{Profiles: map[string]Profile{"local": {Transport: RemoteTransportHTTP, HTTP: &HTTPRemote{URL: "http://x:1"}}}}
	if _, err := cfg.LookupProfile("local"); err == nil || !strings.Contains(err.Error(), "must be this machine") {
		t.Errorf("local profile pointing at a remote: %v", err)
	}
	if err := (Profile{Transport: "ssh"}).Validate(); err == nil || !strings.Contains(err.Error(), "bitwing docs overview") {
		t.Errorf("the removed ssh transport must point at the embedded docs: %v", err)
	}
}

func containsStr(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

// A config.json that no longer parses fails every load until a forced init
// writes a fresh YAML config and parks the broken file.
func TestInitForceParksAMalformedLegacyJSON(t *testing.T) {
	dir := stateDir(t)
	if err := os.WriteFile(filepath.Join(dir, legacyConfigFileName), []byte(`{"broken"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "legacy") {
		t.Fatalf("Load with a malformed legacy file: %v", err)
	}
	if _, err := InitFile(true, ""); err != nil {
		t.Fatalf("force init: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, legacyConfigFileName)); !os.IsNotExist(err) {
		t.Error("malformed config.json was not parked")
	}
	if cfg, err := Load(); err != nil || cfg.CurrentProfileName() != LocalProfileName {
		t.Errorf("Load after repair: %+v, %v", cfg, err)
	}
}

func TestDashboardActorYAMLRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name, setting, agent, user, want string
	}{
		{"configured", "dashboard-operator", "agent-actor", "user-actor", "dashboard-operator"},
		{"agent default", "", "agent-actor", "user-actor", "agent-actor"},
		{"user default", "", "", "user-actor", "user-actor"},
		{"unknown default", "", "", "", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := stateDir(t)
			t.Setenv("BITWING_AGENT", tc.agent)
			t.Setenv("USER", tc.user)
			if err := Save(Config{OwnerActor: tc.setting}); err != nil {
				t.Fatal(err)
			}
			if actor, exists := rawYAML(t, filepath.Join(dir, ConfigFileName))["owner_actor"]; exists != (tc.setting != "") || (exists && actor != tc.setting) {
				t.Fatalf("YAML owner_actor = %v, want %q or absent when unset", actor, tc.setting)
			}
			loaded, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if loaded.OwnerActor != tc.setting || loaded.DashboardActor() != tc.want {
				t.Fatalf("loaded owner_actor = %q, effective actor = %q, want %q and %q", loaded.OwnerActor, loaded.DashboardActor(), tc.setting, tc.want)
			}
		})
	}
}
