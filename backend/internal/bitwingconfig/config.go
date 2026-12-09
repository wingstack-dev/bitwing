package bitwingconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const DefaultBackupKeep = 7

// ConfigFileName is the user config, ~/.bitwing/config.yaml. The JSON file it
// replaced is migrated on first load and kept beside it as config.json.migrated.
const (
	ConfigFileName       = "config.yaml"
	legacyConfigFileName = "config.json"
	migratedLegacyName   = "config.json.migrated"
)

// Config is the user-level bitwing configuration. Field order is file order:
// the current profile comes first so a reader sees where this machine points
// before anything else.
type Config struct {
	// Profile names the entry in Profiles this machine uses now. Local means
	// the ledger is this machine's file; any other profile routes ledger
	// commands to that profile's host.
	Profile string `yaml:"profile" json:"profile"`
	// Profiles name the machines the ledger can live on.
	Profiles map[string]Profile `yaml:"profiles,omitempty" json:"profiles,omitempty"`
	Backup   BackupConfig       `yaml:"backup,omitempty" json:"backup,omitempty"`
	// SourceDir names the checkout used for dashboard builds and updates.
	SourceDir  string `yaml:"source_dir,omitempty" json:"source_dir,omitempty"`
	OwnerActor string `yaml:"owner_actor,omitempty" json:"owner_actor,omitempty"`
}

// RemoteTransportHTTP sends ledger operations to another bitwing's API.
const RemoteTransportHTTP = "http"

// removedTransportSSH is refused with directions: ledger verbs no longer travel over ssh.
const removedTransportSSH = "ssh"

// ProfileTransportLocal marks the profile whose ledger is this machine's file.
const ProfileTransportLocal = "local"

// LocalProfileName is the profile every config has even when none is written.
const LocalProfileName = "local"

// Profile describes one machine the ledger can live on. A local profile means
// this machine; an http profile carries the API ledger commands are sent to
// while it is current.
type Profile struct {
	Transport string      `yaml:"transport" json:"transport"`
	HTTP      *HTTPRemote `yaml:"http,omitempty" json:"http,omitempty"`
}

// HTTPRemote describes the http transport.
type HTTPRemote struct {
	// URL is the base of the remote API: http(s)://host[:port].
	URL string `yaml:"url" json:"url"`
	// Token is the bearer credential that API requires beyond loopback. Empty
	// defers to BITWING_LEDGER_TOKEN at run time.
	Token string `yaml:"token,omitempty" json:"token,omitempty"`
}

// Local reports whether the profile means this machine.
func (p Profile) Local() bool { return p.Transport == ProfileTransportLocal }

// Validate rejects a profile routing cannot act on.
func (p Profile) Validate() error {
	switch p.Transport {
	case ProfileTransportLocal:
		return nil
	case removedTransportSSH:
		return errors.New("transport \"ssh\" was removed; define the machine again with: " +
			"bitwing profile set --name <name> --url <url> --token <token> (see bitwing docs overview)")
	case RemoteTransportHTTP:
		if p.HTTP == nil || p.HTTP.URL == "" {
			return errors.New("http.url is required when transport is \"http\"")
		}
		return nil
	case "":
		return errors.New("transport is required: \"local\" or \"http\"")
	default:
		return fmt.Errorf("transport %q is not available: \"local\" or \"http\"", p.Transport)
	}
}

type BackupConfig struct {
	// Zero falls back to DefaultBackupKeep.
	KeepCount int `yaml:"keep_count,omitempty" json:"keep_count,omitempty"`
	// Runs after each snapshot with the snapshot path substituted for the {}
	// placeholder (appended when absent), through the shell so a user's own
	// pipes and flags work.
	UploadCommand string `yaml:"upload_command,omitempty" json:"upload_command,omitempty"`
	// Fetches the newest offsite snapshot into the path substituted for the {}
	// placeholder (appended when absent), through the shell like UploadCommand.
	DownloadCommand string `yaml:"download_command,omitempty" json:"download_command,omitempty"`
}

func (b BackupConfig) EffectiveKeepCount() int {
	if b.KeepCount <= 0 {
		return DefaultBackupKeep
	}
	return b.KeepCount
}

// CurrentProfileName is the profile in use, local when none is written.
func (c Config) CurrentProfileName() string {
	if c.Profile == "" {
		return LocalProfileName
	}
	return c.Profile
}

// Profile resolves a profile by name. The local profile exists even when the
// config never wrote one, so a fresh machine can take the ledger without
// defining anything first.
func (c Config) LookupProfile(name string) (Profile, error) {
	if p, ok := c.Profiles[name]; ok {
		if err := p.Validate(); err != nil {
			return Profile{}, fmt.Errorf("profile %q: %w", name, err)
		}
		if name == LocalProfileName && !p.Local() {
			return Profile{}, fmt.Errorf("profile %q must be this machine, not a remote", name)
		}
		return p, nil
	}
	if name == LocalProfileName {
		return Profile{Transport: ProfileTransportLocal}, nil
	}
	return Profile{}, fmt.Errorf("profile %q is not defined; define it with: bitwing profile set --name %s --url <url> --token <token>", name, name)
}

// Current resolves the profile in use.
func (c Config) Current() (string, Profile, error) {
	name := c.CurrentProfileName()
	p, err := c.LookupProfile(name)
	if err != nil {
		return name, Profile{}, fmt.Errorf("current %w; fix ~/.bitwing/%s or run: bitwing profile use local", err, ConfigFileName)
	}
	return name, p, nil
}

// HTTPRoute is the http remote ledger operations go to, nil when the current
// profile is local or uses another transport.
func (c Config) HTTPRoute() (*HTTPRemote, error) {
	_, p, err := c.Current()
	if err != nil {
		return nil, err
	}
	if p.Transport != RemoteTransportHTTP {
		return nil, nil
	}
	return p.HTTP, nil
}

// RoutesAway reports whether ledger commands leave this machine.
func (c Config) RoutesAway() bool {
	_, p, err := c.Current()
	return err == nil && !p.Local()
}

// SetCurrent selects a profile, which must exist or be local.
func (c *Config) SetCurrent(name string) error {
	if _, err := c.LookupProfile(name); err != nil {
		return err
	}
	c.Profile = name
	return nil
}

// UpsertHTTPProfile defines or replaces an http profile.
func (c *Config) UpsertHTTPProfile(name, url, token string) {
	if c.Profiles == nil {
		c.Profiles = map[string]Profile{}
	}
	c.Profiles[name] = Profile{Transport: RemoteTransportHTTP, HTTP: &HTTPRemote{URL: url, Token: token}}
}

// ProfileNameForURL finds the profile that already points at url.
func (c Config) ProfileNameForURL(url string) (string, bool) {
	names := make([]string, 0, len(c.Profiles))
	for name := range c.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p := c.Profiles[name]
		if p.HTTP != nil && strings.TrimRight(p.HTTP.URL, "/") == strings.TrimRight(url, "/") {
			return name, true
		}
	}
	return "", false
}

// ProfileNames lists the defined profiles plus the implicit local one, sorted.
func (c Config) ProfileNames() []string {
	names := make([]string, 0, len(c.Profiles)+1)
	seen := false
	for name := range c.Profiles {
		if name == LocalProfileName {
			seen = true
		}
		names = append(names, name)
	}
	if !seen {
		names = append(names, LocalProfileName)
	}
	sort.Strings(names)
	return names
}

// removedKeys are top-level keys no version reads any more; remote is
// folded into a profile before it is dropped.
var removedKeys = []string{"agent_backend", "default_owner", "github_token"}

var knownKeys = []string{"profile", "profiles", "backup", "source_dir", "owner_actor", "remote", "agent_backend", "default_owner", "github_token"}

// MigrateRemovedKeys strips unsupported top-level keys from a valid user config.
// Malformed or unreadable files are left for commands such as init --force to
// repair; commands that need typed configuration still report Load's error.
func MigrateRemovedKeys() {
	_, _ = Load()
}

// MigrateRemovedState deletes product state whose owning surface no longer
// exists and strips removed fields from the state that remains.
func MigrateRemovedState() error {
	MigrateRemovedKeys()

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("get home dir: %w", err)
	}
	modelConfig := filepath.Join(home, ".config", "bitwing", "config.yaml")
	if err := os.Remove(modelConfig); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove model config: %w", err)
	}

	stateDir := filepath.Join(home, ".bitwing")
	reposDir := filepath.Join(stateDir, "repos")
	entries, err := os.ReadDir(reposDir)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read repository state: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if err := os.RemoveAll(filepath.Join(reposDir, entry.Name(), "specs")); err != nil {
			return fmt.Errorf("remove spec artifacts for %s: %w", entry.Name(), err)
		}
	}

	for _, path := range removedServeOptionPaths(stateDir) {
		if err := removeJSONField(path, "model"); err != nil {
			return fmt.Errorf("migrate serve options: %w", err)
		}
	}
	return nil
}

func removedServeOptionPaths(stateDir string) []string {
	paths := []string{filepath.Join(stateDir, "serve.json")}
	entries, err := os.ReadDir(filepath.Join(stateDir, "serve.runs"))
	if err != nil {
		return paths
	}
	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".json" {
			paths = append(paths, filepath.Join(stateDir, "serve.runs", entry.Name()))
		}
	}
	return paths
}

func removeJSONField(path, key string) error {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	fields, err := decodeJSONObject(data)
	if err != nil {
		return nil
	}
	if _, present := fields[key]; !present {
		return nil
	}
	delete(fields, key)
	return writeJSONMap(path, fields)
}

// Load reads and validates ~/.bitwing/config.yaml, returning a default
// configuration when the file does not exist. A config.json from an older
// build is converted first.
func Load() (Config, error) {
	path, err := configPath()
	if err != nil {
		return defaultConfig(), nil
	}
	if err := migrateLegacyJSON(path); err != nil {
		return Config{}, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return defaultConfig(), nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("read bitwing config: %w", err)
	}
	fields, err := decodeYAMLObject(data)
	if err != nil {
		return Config{}, fmt.Errorf("parse bitwing config: %w", err)
	}
	if migrateFields(fields) {
		if err := writeYAMLMap(path, fields); err != nil {
			return Config{}, fmt.Errorf("migrate bitwing config: %w", err)
		}
	}
	cfg, err := configFromMap(fields)
	if err != nil {
		return Config{}, fmt.Errorf("parse bitwing config: %w", err)
	}
	return cfg, nil
}

// migrateLegacyJSON converts a config.json beside a missing config.yaml and
// sets the old file aside, so the next load reads YAML only.
func migrateLegacyJSON(yamlPath string) error {
	if _, err := os.Stat(yamlPath); err == nil {
		return nil
	}
	jsonPath := filepath.Join(filepath.Dir(yamlPath), legacyConfigFileName)
	data, err := os.ReadFile(jsonPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read legacy bitwing config: %w", err)
	}
	raw, err := decodeJSONObject(data)
	if err != nil {
		return fmt.Errorf("parse legacy bitwing config %s: %w", jsonPath, err)
	}
	fields := map[string]any{}
	for k, v := range raw {
		var value any
		if err := json.Unmarshal(v, &value); err != nil {
			return fmt.Errorf("parse legacy bitwing config key %q: %w", k, err)
		}
		fields[k] = value
	}
	migrateFields(fields)
	if err := writeYAMLMap(yamlPath, fields); err != nil {
		return fmt.Errorf("write migrated bitwing config: %w", err)
	}
	if err := os.Rename(jsonPath, filepath.Join(filepath.Dir(yamlPath), migratedLegacyName)); err != nil {
		return fmt.Errorf("set aside legacy bitwing config: %w", err)
	}
	return nil
}

// setAsideLegacyJSON parks a config.json that a forced init could not or did
// not convert, so a malformed legacy file stops failing every load.
func setAsideLegacyJSON(yamlPath string) error {
	jsonPath := filepath.Join(filepath.Dir(yamlPath), legacyConfigFileName)
	if _, err := os.Stat(jsonPath); err != nil {
		return nil
	}
	if err := os.Rename(jsonPath, filepath.Join(filepath.Dir(yamlPath), migratedLegacyName)); err != nil {
		return fmt.Errorf("set aside legacy bitwing config: %w", err)
	}
	return nil
}

// migrateFields applies every in-place migration to a raw config and reports
// whether anything changed: removed keys go, and a remote block becomes the
// current profile.
func migrateFields(fields map[string]any) bool {
	changed := false
	for _, key := range removedKeys {
		if _, present := fields[key]; present {
			delete(fields, key)
			changed = true
		}
	}
	if remote, present := fields["remote"]; present {
		// safety: the block named an ssh host. Carried forward as a profile whose
		// transport is refused, it fails every ledger verb with directions instead
		// of silently routing them to an empty local file.
		if host := legacyRemoteHost(remote); host != "" {
			profiles, _ := fields["profiles"].(map[string]any)
			if profiles == nil {
				profiles = map[string]any{}
			}
			name := legacyProfileForHost(profiles, host)
			if _, defined := profiles[name]; !defined {
				profiles[name] = map[string]any{"transport": removedTransportSSH}
			}
			fields["profiles"] = profiles
			fields["profile"] = name
		}
		delete(fields, "remote")
		changed = true
	}
	if _, present := fields["profile"]; !present {
		fields["profile"] = LocalProfileName
		changed = true
	}
	return changed
}

// legacyRemoteHost reads the host a pre-profile remote block named.
func legacyRemoteHost(remote any) string {
	block, _ := remote.(map[string]any)
	ssh, _ := block["ssh"].(map[string]any)
	host, _ := ssh["host"].(string)
	return host
}

// legacyProfileForHost names the raw profile already pointing at host, else
// the host itself.
func legacyProfileForHost(profiles map[string]any, host string) string {
	names := make([]string, 0, len(profiles))
	for name := range profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if legacyRemoteHost(profiles[name]) == host {
			return name
		}
	}
	return host
}

// Save writes ~/.bitwing/config.yaml atomically at mode 0600, keeping keys it
// does not know so a newer build's settings survive an older one's save.
func Save(cfg Config) error {
	path, err := configPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	fields := map[string]any{}
	if data, readErr := os.ReadFile(path); readErr == nil {
		fields, err = decodeYAMLObject(data)
		if err != nil {
			return fmt.Errorf("parse bitwing config: %w", err)
		}
	} else if !os.IsNotExist(readErr) {
		return fmt.Errorf("read bitwing config: %w", readErr)
	}
	for _, key := range knownKeys {
		delete(fields, key)
	}
	if cfg.Profile == "" {
		cfg.Profile = LocalProfileName
	}
	current, err := configAsMap(cfg)
	if err != nil {
		return err
	}
	for key, value := range current {
		fields[key] = value
	}
	return writeYAMLMap(path, fields)
}

func configPath() (string, error) {
	base, err := StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, ConfigFileName), nil
}

// StateDir returns ~/.bitwing, where bitwing keeps the config, the ledger, and
// the small state files that are neither.
func StateDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("get home dir: %w", err)
	}
	return filepath.Join(home, ".bitwing"), nil
}

func defaultConfig() Config {
	return Config{Profile: LocalProfileName}
}

// ReadSourceDir reads the configured checkout without migrating user state.
func ReadSourceDir() (string, error) {
	path, err := configPath()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	fields, err := decodeYAMLObject(data)
	if err != nil {
		return "", err
	}
	cfg, err := configFromMap(fields)
	return cfg.SourceDir, err
}

type InitResult struct {
	Path      string
	Created   bool
	Rewritten bool
	AddedKeys []string
	SourceDir string
}

func (r InitResult) UpToDate() bool {
	return !r.Created && !r.Rewritten && len(r.AddedKeys) == 0
}

// InitFile initializes ~/.bitwing/config.yaml, never erroring because the file
// already exists:
//   - missing        → write the defaults;
//   - exists, force  → overwrite with fresh defaults;
//   - exists, !force → add only the top-level keys absent on disk, preserving
//     every current key and value exactly.
//
// The top-up manipulates the raw mapping rather than round-tripping through
// Config, so unknown keys a newer bitwing might read are never dropped. Removed
// keys are stripped by Load's one-shot migration.
func InitFile(force bool, sourceDir string) (InitResult, error) {
	defaultsConfig := Config{Profile: LocalProfileName, SourceDir: sourceDir}
	res := InitResult{SourceDir: sourceDir}
	path, err := configPath()
	if err != nil {
		return res, err
	}
	res.Path = path
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return res, fmt.Errorf("create config dir: %w", err)
	}
	if !force {
		if err := migrateLegacyJSON(path); err != nil {
			return res, err
		}
	}

	data, readErr := os.ReadFile(path)
	switch {
	case os.IsNotExist(readErr):
		if err := writeYAMLConfig(path, defaultsConfig); err != nil {
			return res, err
		}
		if err := setAsideLegacyJSON(path); err != nil {
			return res, err
		}
		res.Created = true
		return res, nil
	case readErr != nil:
		return res, fmt.Errorf("read bitwing config: %w", readErr)
	}

	if force {
		if err := writeYAMLConfig(path, defaultsConfig); err != nil {
			return res, err
		}
		if err := setAsideLegacyJSON(path); err != nil {
			return res, err
		}
		res.Rewritten = true
		return res, nil
	}

	have, err := decodeYAMLObject(data)
	if err != nil {
		return res, fmt.Errorf("parse bitwing config: %w", err)
	}
	defaults, err := configAsMap(defaultsConfig)
	if err != nil {
		return res, err
	}
	for k, v := range defaults {
		if _, ok := have[k]; !ok {
			have[k] = v
			res.AddedKeys = append(res.AddedKeys, k)
		}
	}
	sort.Strings(res.AddedKeys)
	if len(res.AddedKeys) > 0 {
		if err := writeYAMLMap(path, have); err != nil {
			return res, err
		}
	}
	if cfg, err := Load(); err == nil {
		res.SourceDir = cfg.SourceDir
	}
	return res, nil
}

func configAsMap(cfg Config) (map[string]any, error) {
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("encode bitwing config: %w", err)
	}
	m, err := decodeYAMLObject(data)
	if err != nil {
		return nil, fmt.Errorf("encode bitwing config: %w", err)
	}
	return m, nil
}

func configFromMap(fields map[string]any) (Config, error) {
	data, err := yaml.Marshal(fields)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func writeYAMLConfig(path string, cfg Config) error {
	fields, err := configAsMap(cfg)
	if err != nil {
		return err
	}
	return writeYAMLMap(path, fields)
}

// decodeYAMLObject accepts only a top-level mapping: a scalar or list would
// otherwise decode into an empty Config and silently drop the file's content.
func decodeYAMLObject(data []byte) (map[string]any, error) {
	var node yaml.Node
	if err := yaml.Unmarshal(data, &node); err != nil {
		return nil, err
	}
	if node.Kind == 0 || (node.Kind == yaml.DocumentNode && len(node.Content) == 0) {
		return map[string]any{}, nil
	}
	root := &node
	if node.Kind == yaml.DocumentNode {
		root = node.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("top level must be a YAML mapping")
	}
	var m map[string]any
	if err := root.Decode(&m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

// fileKeyOrder is the order known keys appear in the file; unknown keys
// follow, sorted.
var fileKeyOrder = []string{"profile", "profiles", "backup", "source_dir", "owner_actor"}

// writeYAMLMap writes the mapping with the current profile first, atomically
// at mode 0600.
func writeYAMLMap(path string, fields map[string]any) error {
	root := &yaml.Node{Kind: yaml.MappingNode}
	add := func(key string) error {
		value, ok := fields[key]
		if !ok {
			return nil
		}
		var v yaml.Node
		if err := v.Encode(value); err != nil {
			return fmt.Errorf("encode bitwing config key %q: %w", key, err)
		}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, &v)
		return nil
	}
	seen := map[string]bool{}
	for _, key := range fileKeyOrder {
		if err := add(key); err != nil {
			return err
		}
		seen[key] = true
	}
	rest := make([]string, 0, len(fields))
	for key := range fields {
		if !seen[key] {
			rest = append(rest, key)
		}
	}
	sort.Strings(rest)
	for _, key := range rest {
		if err := add(key); err != nil {
			return err
		}
	}
	data, err := yaml.Marshal(root)
	if err != nil {
		return fmt.Errorf("encode bitwing config: %w", err)
	}
	return writeAtomic(path, data)
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("write bitwing config: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("write bitwing config: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("write bitwing config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("write bitwing config: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("write bitwing config: %w", err)
	}
	return nil
}

// decodeJSONObject accepts only a top-level object; the serve option files
// and the legacy config are JSON.
func decodeJSONObject(data []byte) (map[string]json.RawMessage, error) {
	var probe any
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, err
	}
	if _, ok := probe.(map[string]any); !ok {
		return nil, errors.New("top level must be a JSON object")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func writeJSONMap(path string, fields map[string]json.RawMessage) error {
	data, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", filepath.Base(path), err)
	}
	return writeAtomic(path, append(data, '\n'))
}
