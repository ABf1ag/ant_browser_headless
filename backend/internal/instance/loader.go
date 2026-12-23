package instance

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Loader 读写实例目录中的 YAML 文件。文件是实例定义的唯一来源：
// 控制接口的增删改都通过 Loader 写回文件。
type Loader struct {
	dir string
}

// NewLoader 创建读取 dir 下 YAML 文件的加载器。
func NewLoader(dir string) *Loader {
	return &Loader{dir: dir}
}

// Dir 返回实例目录。
func (l *Loader) Dir() string { return l.dir }

// Path 返回实例 id 对应的默认文件路径。
func (l *Loader) Path(id string) string {
	return filepath.Join(l.dir, id+FileSuffix)
}

// LoadResult 是一次目录加载的结果。
type LoadResult struct {
	// Instances 是通过校验的实例，按文件名排序。
	Instances []Instance
	// Warnings 列出被跳过的文件及原因。
	Warnings []string
}

// LoadDir 读取目录下全部 YAML 文件。目录不存在时按空目录处理。
// 单个文件不合法或与其它实例冲突时只跳过该文件并记入 Warnings，不影响其余实例。
// dataRoot 是用户数据根目录的绝对路径，defaultFingerprintArgs 是全局默认指纹参数，
// 两者只用于判断实例之间是否冲突。
func (l *Loader) LoadDir(dataRoot string, defaultFingerprintArgs []string) (LoadResult, error) {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return LoadResult{}, nil
		}
		return LoadResult{}, err
	}
	var loaded []Instance
	result := LoadResult{}
	// os.ReadDir 已按文件名排序，所以冲突时保留的是文件名靠前的定义。
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !isDefinitionFile(name) {
			continue
		}
		in, err := l.ReadFile(filepath.Join(l.dir, name))
		if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("跳过 %s: %v", name, err))
			continue
		}
		loaded = append(loaded, in)
	}
	instances, warnings := ResolveConflicts(loaded, dataRoot, defaultFingerprintArgs)
	result.Instances = instances
	result.Warnings = append(result.Warnings, warnings...)
	return result, nil
}

func isDefinitionFile(name string) bool {
	return strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")
}

// ReadFile 读取并规范化一个实例定义文件。
// 文件中出现未知的字段时报错，避免拼写错误被悄悄忽略。
func (l *Loader) ReadFile(path string) (Instance, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Instance{}, err
	}
	var in Instance
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&in); err != nil {
		return Instance{}, err
	}
	normalized, err := in.Normalize()
	if err != nil {
		return Instance{}, err
	}
	normalized.SourcePath = path
	normalized.ProfileID = normalized.profileID()
	return normalized, nil
}

// Write 把实例定义写入文件，返回文件路径。
// 写入是原子的：先写临时文件再改名，中途失败不会留下只写了一半的文件。
// 目标文件已有内容且与新内容不同时，先保留一份 .bak 备份。
// 实例已有来源文件时写回原文件，否则写入 <id>.yaml。
func (l *Loader) Write(in Instance) (string, error) {
	target := strings.TrimSpace(in.SourcePath)
	if target == "" {
		if err := ValidateID(in.ID); err != nil {
			return "", err
		}
		target = l.Path(in.ID)
	}
	data, err := marshalInstance(in)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(l.dir, 0o755); err != nil {
		return "", err
	}
	previous, readErr := os.ReadFile(target)
	if readErr == nil && len(previous) > 0 && !bytes.Equal(previous, data) {
		if err := os.WriteFile(target+".bak", previous, 0o644); err != nil {
			return "", fmt.Errorf("备份 %s 失败: %w", target+".bak", err)
		}
	}
	tmp, err := os.CreateTemp(l.dir, ".instance-*.tmp")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err = tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return "", err
	}
	if err = tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return "", err
	}
	if err = tmp.Close(); err != nil {
		cleanup()
		return "", err
	}
	if err = os.Chmod(tmpName, 0o644); err != nil {
		cleanup()
		return "", err
	}
	if err = os.Rename(tmpName, target); err != nil {
		cleanup()
		return "", err
	}
	return target, nil
}

// Delete 删除实例的定义文件及其备份。
func (l *Loader) Delete(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Remove(path + ".bak"); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func marshalInstance(in Instance) ([]byte, error) {
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(in); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ResolveConflicts 检查实例之间是否冲突，返回可以加载的实例和被拒绝的原因。
// 冲突项：id 相同、用户数据目录相同、指纹种子相同。
// 排在前面的定义保留，与它冲突的定义被拒绝。
func ResolveConflicts(instances []Instance, dataRoot string, defaultFingerprintArgs []string) ([]Instance, []string) {
	kept := make([]Instance, 0, len(instances))
	var warnings []string
	seenID := make(map[string]string, len(instances))
	seenDataDir := make(map[string]string, len(instances))
	seenSeed := make(map[string]string, len(instances))
	reject := func(in Instance, reason string) {
		warnings = append(warnings, fmt.Sprintf("拒绝实例 %s（%s）: %s", in.ID, filepath.Base(in.SourcePath), reason))
	}
	for _, in := range instances {
		if owner, ok := seenID[in.ID]; ok {
			reject(in, fmt.Sprintf("id 与 %s 重复", owner))
			continue
		}
		dataDir := in.ResolvedUserDataDir(dataRoot)
		if owner, ok := seenDataDir[dataDir]; ok {
			reject(in, fmt.Sprintf("用户数据目录 %s 已被实例 %s 使用", dataDir, owner))
			continue
		}
		if seed := FingerprintSeed(in.EffectiveFingerprintArgs(defaultFingerprintArgs)); seed != "" {
			if owner, ok := seenSeed[seed]; ok {
				reject(in, fmt.Sprintf("指纹种子 %s 与实例 %s 重复，请为每个实例指定不同的 --fingerprint= 值", seed, owner))
				continue
			}
			seenSeed[seed] = in.ID
		}
		seenID[in.ID] = in.ID
		seenDataDir[dataDir] = in.ID
		kept = append(kept, in)
	}
	return kept, warnings
}
