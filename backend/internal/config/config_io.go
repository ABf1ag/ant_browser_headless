package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// configWriteMu 串行化配置的“读改写 + 序列化”。
//
// yaml.Marshal 会遍历 Config 里的所有 map；如果另一个 goroutine 正在改 map
// （例如订阅源忽略名单），Go 会直接 fatal：concurrent map iteration and map write。
// 因此所有 Save 都经过这把锁，需要“改 map 后立即保存”的调用方必须用
// LockConfigWrite + SaveLocked 把两步包在同一临界区里。
var configWriteMu sync.Mutex

// LockConfigWrite 获取配置写锁，返回解锁函数。
func LockConfigWrite() func() {
	configWriteMu.Lock()
	return configWriteMu.Unlock
}

// Load 加载配置文件
func Load(configPath string) (*Config, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return DefaultConfig(), nil
		}
		return nil, fmt.Errorf("读取配置文件失败: %w", err)
	}

	var config Config
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("解析配置文件失败: %w", err)
	}

	normalizeConfig(&config)

	return &config, nil
}

// Save 保存配置到文件
func (c *Config) Save(configPath string) error {
	unlock := LockConfigWrite()
	defer unlock()
	return c.SaveLocked(configPath)
}

// SaveLocked 在已持有 LockConfigWrite 锁的情况下保存配置。
// 用于把“修改配置 map”和“序列化写盘”放在同一个临界区内。
func (c *Config) SaveLocked(configPath string) error {
	safeConfig := *c
	safeConfig.Backup = sanitizeBackupConfig(c.Backup)
	data, err := c.marshalForDisk(&safeConfig)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}
	if err := os.WriteFile(configPath, data, 0o644); err != nil {
		return fmt.Errorf("写入配置文件失败: %w", err)
	}

	return nil
}

// marshalForDisk 把配置序列化为写入磁盘的内容。仅对本次运行生效的覆盖
// （见 ApplyOverride）在写盘前会被还原成磁盘上的原始值，其余运行期改动照常保留。
func (c *Config) marshalForDisk(safeConfig *Config) ([]byte, error) {
	data, err := yaml.Marshal(safeConfig)
	if err != nil {
		return nil, fmt.Errorf("序列化配置失败: %w", err)
	}
	if len(c.overrides) == 0 {
		return data, nil
	}

	// 经由通用 map 还原，而不是按结构体字段逐个处理：这样任意配置键都能被覆盖，
	// 新增配置项时这里无需改动。
	var document map[string]interface{}
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("序列化配置失败: %w", err)
	}
	paths := make([]string, 0, len(c.overrides))
	for path := range c.overrides {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		restorePathValue(document, strings.Split(path, "."), c.overrides[path])
	}

	restored, err := yaml.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("序列化配置失败: %w", err)
	}
	return restored, nil
}

// ApplyOverride 把配置键 key（点号路径，如 launch_server.port）设为 value，并把该键
// 在磁盘上的原始值记录下来：之后任何 Save 写盘时都会写回原始值，所以覆盖只对本次
// 运行生效，不会被持久化到 config.yaml。
//
// 调用方必须在配置加载完成之后、运行期修改开始之前调用；否则"原始值"会把运行期
// 改动一并记进去。
//
// value 按 JSON 解析（数字、布尔、数组与配置文件写法一致），不是合法 JSON 时按字符串处理。
// 路径指向的结构体字段不存在时返回错误。
func (c *Config) ApplyOverride(key, value string) error {
	if c == nil {
		return fmt.Errorf("配置未加载")
	}
	parts, err := splitOverridePath(key)
	if err != nil {
		return err
	}

	// 记录该键当前的磁盘原始值。
	current, err := c.toDocument()
	if err != nil {
		return err
	}
	snapshot, found := lookupPath(current, parts)
	if !found {
		return fmt.Errorf("--set 的路径在配置中不存在: %q", key)
	}
	if c.overrides == nil {
		c.overrides = make(map[string]overrideSnapshot)
	}
	if _, alreadyRecorded := c.overrides[key]; !alreadyRecorded {
		if snapshot == nil {
			c.overrides[key] = overrideSnapshot{}
		} else {
			c.overrides[key] = overrideSnapshot{present: true, value: snapshot}
		}
	}

	// 应用覆盖：把 value 包成与配置文件同构的 YAML 文档，再合并到现有配置上。
	var parsed interface{}
	if jsonErr := json.Unmarshal([]byte(value), &parsed); jsonErr != nil {
		parsed = value
	}
	if parsed == nil {
		parsed = ""
	}
	doc := interface{}(parsed)
	for i := len(parts) - 1; i >= 0; i-- {
		doc = map[string]interface{}{parts[i]: doc}
	}
	data, err := yaml.Marshal(doc)
	if err != nil {
		return fmt.Errorf("--set %s 序列化失败: %w", key, err)
	}
	if err := yaml.Unmarshal(data, c); err != nil {
		return fmt.Errorf("--set %s 应用失败: %w", key, err)
	}
	return nil
}

// toDocument 把配置转成通用 map，用于按路径读写配置键。
func (c *Config) toDocument() (map[string]interface{}, error) {
	data, err := yaml.Marshal(c)
	if err != nil {
		return nil, fmt.Errorf("序列化配置失败: %w", err)
	}
	var document map[string]interface{}
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("序列化配置失败: %w", err)
	}
	return document, nil
}

// splitOverridePath 把点号路径拆成各段，并校验每一段都非空。
func splitOverridePath(key string) ([]string, error) {
	parts := strings.Split(strings.TrimSpace(key), ".")
	for _, part := range parts {
		if strings.TrimSpace(part) == "" {
			return nil, fmt.Errorf("--set 的路径无效: %q", key)
		}
	}
	return parts, nil
}

// lookupPath 取 parts 指向的值；任一中间层不存在或不是映射时 found 为 false。
func lookupPath(document map[string]interface{}, parts []string) (interface{}, bool) {
	node := document
	for i, part := range parts {
		value, ok := node[part]
		if !ok {
			return nil, false
		}
		if i == len(parts)-1 {
			return value, true
		}
		next, ok := value.(map[string]interface{})
		if !ok {
			return nil, false
		}
		node = next
	}
	return nil, false
}

// restorePathValue 把 snapshot 写回 parts 指向的位置（原地修改 document）。
// 中间层缺失时不做处理：该层整体是由覆盖新建的，写盘时保留默认结构即可。
func restorePathValue(document map[string]interface{}, parts []string, snapshot overrideSnapshot) {
	node := document
	for i := 0; i < len(parts)-1; i++ {
		next, ok := node[parts[i]].(map[string]interface{})
		if !ok {
			return
		}
		node = next
	}
	last := parts[len(parts)-1]
	if !snapshot.present {
		delete(node, last)
		return
	}
	node[last] = snapshot.value
}

func sanitizeBackupConfig(value BackupConfig) BackupConfig {
	value.Channels.OpenList.Username = ""
	value.Channels.OpenList.Password = ""
	value.Channels.OpenList.Token = ""
	value.Channels.S3 = S3ChannelConfig{}
	return value
}

// ProxyStore 代理数据文件结构
type ProxyStore struct {
	Proxies []BrowserProxy `yaml:"proxies"`
}

// LoadProxies 从独立文件加载代理列表
func LoadProxies(path string) ([]BrowserProxy, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取代理文件失败: %w", err)
	}
	var store ProxyStore
	if err := yaml.Unmarshal(data, &store); err != nil {
		return nil, fmt.Errorf("解析代理文件失败: %w", err)
	}
	return store.Proxies, nil
}

// SaveProxies 将代理列表保存到独立文件
func SaveProxies(path string, proxies []BrowserProxy) error {
	store := ProxyStore{Proxies: proxies}
	data, err := yaml.Marshal(store)
	if err != nil {
		return fmt.Errorf("序列化代理数据失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建代理目录失败: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("写入代理文件失败: %w", err)
	}
	return nil
}
