package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func loadTestConfig(t *testing.T) *Config {
	t.Helper()
	cfg := DefaultConfig()
	cfg.LaunchServer.Port = 19900
	return cfg
}

func TestApplyOverrideChangesValueInMemory(t *testing.T) {
	cfg := loadTestConfig(t)
	if err := cfg.ApplyOverride("launch_server.port", "20000"); err != nil {
		t.Fatalf("ApplyOverride: %v", err)
	}
	if cfg.LaunchServer.Port != 20000 {
		t.Fatalf("Port = %d, want 20000", cfg.LaunchServer.Port)
	}
	if err := cfg.ApplyOverride("logging.level", "debug"); err != nil {
		t.Fatalf("ApplyOverride: %v", err)
	}
	if cfg.Logging.Level != "debug" {
		t.Fatalf("Logging.Level = %q, want debug", cfg.Logging.Level)
	}
	if err := cfg.ApplyOverride("update.enabled", "false"); err != nil {
		t.Fatalf("ApplyOverride: %v", err)
	}
	if cfg.Update.Enabled == nil || *cfg.Update.Enabled {
		t.Fatalf("Update.Enabled = %v, want false", cfg.Update.Enabled)
	}
}

// 命令行覆盖只对本次运行生效：之后保存配置不能把它写进文件。
func TestSaveDoesNotPersistOverrides(t *testing.T) {
	cfg := loadTestConfig(t)
	for key, value := range map[string]string{
		"launch_server.port":         "20000",
		"launch_server.auth.enabled": "true",
		"launch_server.auth.api_key": "secret-from-command-line",
		"logging.level":              "debug",
	} {
		if err := cfg.ApplyOverride(key, value); err != nil {
			t.Fatalf("ApplyOverride(%s): %v", key, err)
		}
	}

	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := cfg.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	written := string(data)

	if strings.Contains(written, "secret-from-command-line") {
		t.Error("command-line API key was persisted to config.yaml")
	}
	if strings.Contains(written, "port: 20000") {
		t.Error("command-line port was persisted to config.yaml")
	}
	if strings.Contains(written, "level: debug") {
		t.Error("command-line log level was persisted to config.yaml")
	}
	if !strings.Contains(written, "port: 19900") {
		t.Errorf("original port missing from config.yaml:\n%s", written)
	}
	if !strings.Contains(written, "level: info") {
		t.Errorf("original log level missing from config.yaml:\n%s", written)
	}
	// 磁盘上的鉴权保持关闭。
	if !strings.Contains(written, "enabled: false") {
		t.Errorf("expected auth to stay disabled on disk:\n%s", written)
	}

	// 内存中的运行配置仍然是覆盖后的值。
	if cfg.LaunchServer.Port != 20000 || cfg.LaunchServer.Auth.APIKey != "secret-from-command-line" {
		t.Errorf("in-memory config lost its overrides: %+v", cfg.LaunchServer)
	}

	// 从磁盘重新加载，得到的是未覆盖的配置。
	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if reloaded.LaunchServer.Port != 19900 {
		t.Errorf("reloaded Port = %d, want 19900", reloaded.LaunchServer.Port)
	}
	if reloaded.LaunchServer.Auth.Enabled {
		t.Error("reloaded auth should be disabled")
	}
}

// 运行期对其它配置项的修改必须照常保存，不能被"还原覆盖"一并抹掉。
func TestSaveKeepsUnrelatedRuntimeChanges(t *testing.T) {
	cfg := loadTestConfig(t)
	if err := cfg.ApplyOverride("launch_server.port", "20000"); err != nil {
		t.Fatalf("ApplyOverride: %v", err)
	}
	// 模拟运行期改动：注册一个新内核。
	cfg.Browser.Cores = []BrowserCore{{CoreId: "c1", CoreName: "core one", CorePath: "/opt/ant-browser/chrome/one"}}

	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := cfg.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(reloaded.Browser.Cores) != 1 || reloaded.Browser.Cores[0].CoreId != "c1" {
		t.Errorf("runtime change was not persisted: %+v", reloaded.Browser.Cores)
	}
	if reloaded.LaunchServer.Port != 19900 {
		t.Errorf("reloaded Port = %d, want 19900", reloaded.LaunchServer.Port)
	}
}

// 保存之后内存里的运行配置不能被磁盘上的原始值覆盖回去。
func TestSaveLeavesInMemoryOverridesIntact(t *testing.T) {
	cfg := loadTestConfig(t)
	if err := cfg.ApplyOverride("launch_server.port", "20000"); err != nil {
		t.Fatalf("ApplyOverride: %v", err)
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	for i := 0; i < 2; i++ {
		if err := cfg.Save(path); err != nil {
			t.Fatalf("Save #%d: %v", i+1, err)
		}
	}
	if cfg.LaunchServer.Port != 20000 {
		t.Fatalf("Port = %d after saving, want 20000", cfg.LaunchServer.Port)
	}
}

// 磁盘上原本没有的键被覆盖后，保存时要保持"不存在"，而不是写出覆盖值。
// 经过正常加载的配置里可选布尔字段都会被补上默认值，所以这里直接构造
// 一个缺少该键的配置来覆盖这条分支。
func TestSaveRemovesKeyThatWasAbsentOnDisk(t *testing.T) {
	cfg := &Config{Logging: LoggingConfig{Level: "info"}}
	if _, present := mustLookup(t, cfg, "logging", "rotation"); present {
		t.Skip("rotation key is already present; nothing to assert")
	}

	if err := cfg.ApplyOverride("logging.rotation.enabled", "true"); err != nil {
		t.Fatalf("ApplyOverride: %v", err)
	}
	if !cfg.Logging.Rotation.Enabled {
		t.Fatal("override was not applied in memory")
	}

	data, err := cfg.marshalForDisk(cfg)
	if err != nil {
		t.Fatalf("marshalForDisk: %v", err)
	}
	written := string(data)
	if strings.Contains(written, "rotation") {
		t.Errorf("overridden key was written to disk although it was absent before:\n%s", written)
	}
	if !strings.Contains(written, "level: info") {
		t.Errorf("unrelated setting missing from output:\n%s", written)
	}
}

func mustLookup(t *testing.T, cfg *Config, parts ...string) (interface{}, bool) {
	t.Helper()
	document, err := cfg.toDocument()
	if err != nil {
		t.Fatalf("toDocument: %v", err)
	}
	return lookupPath(document, parts)
}

// 省略键原本存在（值为空列表）时，保存后应保持为空列表。
func TestSaveRestoresEmptyListThatWasOnDisk(t *testing.T) {
	cfg := &Config{Browser: BrowserConfig{DefaultStartURLs: []string{}}}
	if err := cfg.ApplyOverride("browser.default_start_urls", `["https://example.com"]`); err != nil {
		t.Fatalf("ApplyOverride: %v", err)
	}
	if len(cfg.Browser.DefaultStartURLs) != 1 {
		t.Fatal("override was not applied in memory")
	}

	data, err := cfg.marshalForDisk(cfg)
	if err != nil {
		t.Fatalf("marshalForDisk: %v", err)
	}
	written := string(data)
	if strings.Contains(written, "example.com") {
		t.Errorf("override was written to disk:\n%s", written)
	}
	if !strings.Contains(written, "default_start_urls: []") {
		t.Errorf("original empty list missing from output:\n%s", written)
	}
}

func TestApplyOverrideRejectsUnknownPath(t *testing.T) {
	cfg := loadTestConfig(t)
	for _, key := range []string{
		"launch_server.nope",
		"nope",
		"launch_server.port.deeper",
		"launch_server..port",
		"",
	} {
		if err := cfg.ApplyOverride(key, "1"); err == nil {
			t.Errorf("ApplyOverride(%q) succeeded, want an error", key)
		}
	}
	// 失败的调用不应留下任何记录。
	if len(cfg.overrides) != 0 {
		t.Errorf("overrides = %v, want empty", cfg.overrides)
	}
}

func TestApplyOverrideListValue(t *testing.T) {
	cfg := loadTestConfig(t)
	if err := cfg.ApplyOverride("browser.default_launch_args", `["--disable-sync","--no-first-run","--disable-gpu"]`); err != nil {
		t.Fatalf("ApplyOverride: %v", err)
	}
	if len(cfg.Browser.DefaultLaunchArgs) != 3 || cfg.Browser.DefaultLaunchArgs[2] != "--disable-gpu" {
		t.Fatalf("DefaultLaunchArgs = %v", cfg.Browser.DefaultLaunchArgs)
	}
}

// Config 新增的 overrides 字段不能出现在序列化结果里。
func TestOverridesFieldIsNotSerialized(t *testing.T) {
	cfg := loadTestConfig(t)
	if err := cfg.ApplyOverride("launch_server.port", "20000"); err != nil {
		t.Fatalf("ApplyOverride: %v", err)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "overrides") {
		t.Errorf("overrides leaked into serialized config:\n%s", data)
	}
}

// 没有 ApplyOverride 过的配置，保存行为与改动前完全一致。
func TestSaveWithoutOverridesIsUnchanged(t *testing.T) {
	cfg := loadTestConfig(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := cfg.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if reloaded.LaunchServer.Port != 19900 {
		t.Errorf("Port = %d, want 19900", reloaded.LaunchServer.Port)
	}
	if len(reloaded.overrides) != 0 {
		t.Errorf("overrides = %v, want empty after load", reloaded.overrides)
	}
}

func writeTestFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// --config 指定的文件：写了的项生效，没写的保持默认值。
func TestApplyFileOverridesOnlyWhatItLists(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "fp.yaml", "browser:\n  default_fingerprint_args:\n    - --fingerprint-brand=Chrome\n    - --fingerprint-platform=win32\nlaunch_server:\n  port: 20222\n")
	cfg := loadTestConfig(t)
	if err := cfg.ApplyFile(path); err != nil {
		t.Fatalf("ApplyFile: %v", err)
	}
	want := []string{"--fingerprint-brand=Chrome", "--fingerprint-platform=win32"}
	if len(cfg.Browser.DefaultFingerprintArgs) != len(want) || cfg.Browser.DefaultFingerprintArgs[1] != want[1] {
		t.Errorf("DefaultFingerprintArgs = %v, want %v", cfg.Browser.DefaultFingerprintArgs, want)
	}
	if cfg.LaunchServer.Port != 20222 {
		t.Errorf("Port = %d, want 20222", cfg.LaunchServer.Port)
	}
	if len(cfg.Browser.DefaultLaunchArgs) != len(DefaultConfig().Browser.DefaultLaunchArgs) {
		t.Errorf("an unlisted setting changed: DefaultLaunchArgs = %v", cfg.Browser.DefaultLaunchArgs)
	}
}

// 选用的配置文件只对本次运行生效：默认的 config.yaml 不能被它的内容改动。
func TestApplyFileIsNotPersisted(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "fp.yaml", "browser:\n  default_fingerprint_args:\n    - --fingerprint-platform=win32\n")
	cfg := loadTestConfig(t)
	if err := cfg.ApplyFile(path); err != nil {
		t.Fatalf("ApplyFile: %v", err)
	}
	configPath := filepath.Join(dir, "config.yaml")
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	defaults := DefaultConfig()
	if len(reloaded.Browser.DefaultFingerprintArgs) != len(defaults.Browser.DefaultFingerprintArgs) {
		t.Errorf("the selected file was persisted to config.yaml: %v", reloaded.Browser.DefaultFingerprintArgs)
	}
	// 内存里仍然是选用的值。
	if len(cfg.Browser.DefaultFingerprintArgs) != 1 {
		t.Errorf("in-memory config lost the selected file: %v", cfg.Browser.DefaultFingerprintArgs)
	}
}

func TestApplyFileErrors(t *testing.T) {
	dir := t.TempDir()
	unknown := writeTestFile(t, dir, "unknown.yaml", "browser:\n  core_root: /usr/lib/chromium\n")
	wrongType := writeTestFile(t, dir, "type.yaml", "launch_server:\n  port: not-a-number\n")
	broken := writeTestFile(t, dir, "broken.yaml", "launch_server:\n  port: [1\n")
	for name, path := range map[string]string{
		"unknown key": unknown,
		"wrong type":  wrongType,
		"broken yaml": broken,
		"missing":     filepath.Join(dir, "nope.yaml"),
		"empty path":  "  ",
	} {
		cfg := loadTestConfig(t)
		err := cfg.ApplyFile(path)
		if err == nil {
			t.Errorf("%s: ApplyFile succeeded, want an error", name)
			continue
		}
		if !strings.Contains(err.Error(), "配置文件") {
			t.Errorf("%s: error does not mention the config file: %v", name, err)
		}
		if strings.Contains(err.Error(), "--set") {
			t.Errorf("%s: error mentions --set, which the user did not type: %v", name, err)
		}
		if len(cfg.overrides) != 0 && name != "unknown key" {
			t.Errorf("%s: a failed ApplyFile left overrides behind: %v", name, cfg.overrides)
		}
	}
}

// 空文件或只有注释的文件不做任何改动。
func TestApplyFileEmpty(t *testing.T) {
	cfg := loadTestConfig(t)
	before := cfg.LaunchServer.Port
	if err := cfg.ApplyFile(writeTestFile(t, t.TempDir(), "e.yaml", "# nothing here\n")); err != nil {
		t.Fatalf("ApplyFile: %v", err)
	}
	if cfg.LaunchServer.Port != before || len(cfg.overrides) != 0 {
		t.Errorf("an empty file changed the config: port=%d overrides=%v", cfg.LaunchServer.Port, cfg.overrides)
	}
}
