package instance

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeDefinition(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// 加载目录时，不合法或冲突的实例被单独拒绝，其余实例照常加载。
func TestLoadDirRejectsInvalidAndConflictingDefinitions(t *testing.T) {
	dir := t.TempDir()
	dataRoot := filepath.Join(dir, "data")
	writeDefinition(t, dir, "a.yaml", "id: shop-a\nowner: user-1\nuserDataDir: shared\n")
	writeDefinition(t, dir, "b.yaml", "id: shop-b\nowner: user-1\nuserDataDir: shared\n")
	writeDefinition(t, dir, "c.yaml", "id: shop-c\nowner: user-2\nfingerprintArgs: [--fingerprint=222222222]\n")
	writeDefinition(t, dir, "d.yaml", "id: shop-d\nowner: user-2\nfingerprintArgs: [--fingerprint=222222222]\n")
	writeDefinition(t, dir, "dup.yaml", "id: shop-a\nowner: user-3\n")
	writeDefinition(t, dir, "broken.yaml", "id: broken\nowner: user-3\nunknownField: 1\n")
	writeDefinition(t, dir, "no-owner.yaml", "id: no-owner\n")
	writeDefinition(t, dir, "notes.txt", "not a definition")

	result, err := NewLoader(dir).LoadDir(dataRoot, nil)
	if err != nil {
		t.Fatalf("LoadDir: %v", err)
	}
	var ids []string
	for _, in := range result.Instances {
		ids = append(ids, in.ID)
	}
	if got, want := strings.Join(ids, ","), "shop-a,shop-c"; got != want {
		t.Errorf("kept = %q, want %q; warnings: %v", got, want, result.Warnings)
	}
	if len(result.Warnings) != 5 {
		t.Errorf("warnings = %v, want 5 entries", result.Warnings)
	}
	for _, in := range result.Instances {
		// 文件名不一定是 <id>.yaml（如 user-1001-shop-a.yaml），来源路径就是读到的那个文件。
		wantPath := map[string]string{"shop-a": "a.yaml", "shop-c": "c.yaml"}[in.ID]
		if in.SourcePath != filepath.Join(dir, wantPath) {
			t.Errorf("SourcePath of %s = %q, want %s", in.ID, in.SourcePath, wantPath)
		}
		if in.ProfileID != profileIDFor(in.ID) {
			t.Errorf("ProfileID of %s = %q", in.ID, in.ProfileID)
		}
	}
}

func TestLoadDirMissingDirectoryIsEmpty(t *testing.T) {
	result, err := NewLoader(filepath.Join(t.TempDir(), "instances")).LoadDir(t.TempDir(), nil)
	if err != nil || len(result.Instances) != 0 {
		t.Errorf("LoadDir on a missing directory = %+v, %v; want empty and no error", result, err)
	}
}

// 写入是原子的：内容变化时保留上一版作为备份，写完后可以原样读回。
func TestWriteKeepsBackupAndRoundTrips(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "instances")
	loader := NewLoader(dir)
	path, err := loader.Write(Instance{ID: "shop-a", Owner: "user-1"})
	if err != nil {
		t.Fatalf("first Write: %v", err)
	}
	if path != loader.Path("shop-a") {
		t.Errorf("path = %q", path)
	}
	if _, err := loader.Write(Instance{ID: "shop-a", Owner: "user-2", Tags: []string{"电商"}}); err != nil {
		t.Fatalf("second Write: %v", err)
	}
	backup, err := os.ReadFile(path + ".bak")
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if !strings.Contains(string(backup), "owner: user-1") {
		t.Errorf("backup = %q, want the previous owner", backup)
	}
	loaded, err := loader.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if loaded.Owner != "user-2" || loaded.ID != "shop-a" || len(loaded.Tags) != 1 {
		t.Errorf("round trip = %+v", loaded)
	}
	if _, err := loader.Write(Instance{ID: "bad id", Owner: "user-1"}); err == nil {
		t.Error("Write with an invalid id succeeded, want an error")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Errorf("directory has %d entries (%v), want the definition and its backup", len(entries), err)
	}
	if err := loader.Delete(path); err != nil {
		t.Errorf("Delete: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("definition still exists after Delete")
	}
}

func TestNormalizeDefaults(t *testing.T) {
	in := Instance{ID: " shop-a ", Owner: "user-1"}
	normalized, err := in.Normalize()
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if normalized.ID != "shop-a" || normalized.ProfileName != "shop-a" {
		t.Errorf("normalized = %+v", normalized)
	}
	if !normalized.CDPEnabled() || !normalized.WarmupEnabled() {
		t.Error("cdp and warmupOnOnline should default to true when omitted")
	}
	off := false
	normalized, err = (Instance{ID: "a", Owner: "u", CDP: &off}).Normalize()
	if err != nil || normalized.CDPEnabled() {
		t.Errorf("cdp: false was not honoured: %+v, %v", normalized, err)
	}
	if normalized.IdleTimeoutValue(DefaultIdleTimeout) != DefaultIdleTimeout {
		t.Errorf("default idle timeout = %v", normalized.IdleTimeoutValue(DefaultIdleTimeout))
	}
	normalized, _ = (Instance{ID: "a", Owner: "u", IdleTimeout: "0"}).Normalize()
	if normalized.IdleTimeoutValue(DefaultIdleTimeout) != 0 {
		t.Error("idleTimeout: 0 should disable the automatic pause")
	}
	for name, bad := range map[string]Instance{
		"missing id":      {Owner: "u"},
		"invalid id":      {ID: "a/b", Owner: "u"},
		"missing owner":   {ID: "a"},
		"bad owner":       {ID: "a", Owner: "u/1"},
		"cdpPort no cdp":  {ID: "a", Owner: "u", CDP: &off, CDPPort: 9222},
		"cdpPort range":   {ID: "a", Owner: "u", CDPPort: 70000},
		"bad idleTimeout": {ID: "a", Owner: "u", IdleTimeout: "soon"},
		"bad stopTimeout": {ID: "a", Owner: "u", StopTimeout: "-1h"},
	} {
		if _, err := bad.Normalize(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestFingerprintSeedIsStableAndDerivedFromID(t *testing.T) {
	defaults := []string{"--fingerprint=111111111", "--lang=zh-CN"}
	first := Instance{ID: "shop-a"}.EffectiveFingerprintArgs(defaults)
	second := Instance{ID: "shop-a"}.EffectiveFingerprintArgs(defaults)
	other := Instance{ID: "shop-b"}.EffectiveFingerprintArgs(defaults)
	if FingerprintSeed(first) == "" || FingerprintSeed(first) != FingerprintSeed(second) {
		t.Errorf("seed should be stable: %q vs %q", FingerprintSeed(first), FingerprintSeed(second))
	}
	if FingerprintSeed(first) == FingerprintSeed(other) || FingerprintSeed(first) == "111111111" {
		t.Errorf("seeds should differ per instance: %q, %q", FingerprintSeed(first), FingerprintSeed(other))
	}
	if first[1] != "--lang=zh-CN" || defaults[0] != "--fingerprint=111111111" {
		t.Errorf("other arguments changed or input was mutated: %v", first)
	}
	own := Instance{ID: "shop-a", FingerprintArgs: []string{"--fingerprint=726451839"}}
	if got := FingerprintSeed(own.EffectiveFingerprintArgs(defaults)); got != "726451839" {
		t.Errorf("an explicit seed must be kept, got %q", got)
	}
	seed, err := RandomFingerprintSeed()
	if err != nil || len(seed) != 9 {
		t.Errorf("RandomFingerprintSeed = %q, %v", seed, err)
	}
}
