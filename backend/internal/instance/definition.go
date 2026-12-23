package instance

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Instance 是一个实例的定义，字段与 YAML 文件一一对应。
// 文件是实例定义的唯一来源：控制接口的增删改都通过写文件生效。
type Instance struct {
	ID          string `yaml:"id" json:"id"`
	Owner       string `yaml:"owner" json:"owner"`
	ProfileName string `yaml:"profileName" json:"profileName"`
	CoreID      string `yaml:"coreId" json:"coreId"`
	UserDataDir string `yaml:"userDataDir" json:"userDataDir"`
	ProxyConfig string `yaml:"proxyConfig" json:"proxyConfig"`
	ProxyID     string `yaml:"proxyId,omitempty" json:"proxyId,omitempty"`
	// CDP 表示是否分配调试端口。实例没有写这一项时默认为 true。
	CDP             *bool    `yaml:"cdp,omitempty" json:"cdp,omitempty"`
	CDPPort         int      `yaml:"cdpPort" json:"cdpPort"`
	Headless        bool     `yaml:"headless" json:"headless"`
	Autostart       bool     `yaml:"autostart" json:"autostart"`
	IdleTimeout     string   `yaml:"idleTimeout" json:"idleTimeout"`
	StopTimeout     string   `yaml:"stopTimeout" json:"stopTimeout"`
	FingerprintArgs []string `yaml:"fingerprintArgs" json:"fingerprintArgs"`
	LaunchArgs      []string `yaml:"launchArgs" json:"launchArgs"`
	StartURLs       []string `yaml:"startUrls" json:"startUrls"`
	Tags            []string `yaml:"tags" json:"tags"`
	// WarmupOnOnline 表示用户上线后是否预热该实例；实例没有写这一项时默认为 true。
	WarmupOnOnline *bool `yaml:"warmupOnOnline,omitempty" json:"warmupOnOnline,omitempty"`
	// ProfileID 在实例被加载时生成，不写入 YAML，也不接受从接口传入。
	ProfileID string `yaml:"-" json:"-"`
	// SourcePath 是定义文件的路径，由加载器填写。
	SourcePath string `yaml:"-" json:"-"`
}

var instanceIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

const (
	// DefaultIdleTimeout 是实例无活动多久后被暂停的默认时限。
	DefaultIdleTimeout = 30 * time.Minute
	// DefaultStopTimeout 是实例暂停多久后被停止的默认时限。
	DefaultStopTimeout = 2 * time.Hour
	// FileSuffix 是实例定义文件的扩展名。
	FileSuffix = ".yaml"
	// StartInterval 是连续启动两个实例之间的间隔，避免同时启动占满 CPU 和磁盘。
	StartInterval = 1500 * time.Millisecond
)

var (
	// ErrNotFound 表示实例不存在。
	ErrNotFound = errors.New("实例不存在")
	// ErrInvalid 表示实例定义不合法。
	ErrInvalid = errors.New("实例定义不合法")
	// ErrConflict 表示新定义与已有实例冲突。
	ErrConflict = errors.New("实例定义冲突")
)

// ValidateID 检查实例 id：只允许字母、数字、下划线和连字符，长度 1-64。
func ValidateID(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("%w: id 不能为空", ErrInvalid)
	}
	if !instanceIDPattern.MatchString(id) {
		return fmt.Errorf("%w: id %q 不合法（只允许字母、数字、下划线和连字符，长度 1-64）", ErrInvalid, id)
	}
	return nil
}

// ValidateOwner 检查用户标识：不能为空，长度不超过 128，不含路径分隔符和空白字符。
func ValidateOwner(owner string) error {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return fmt.Errorf("%w: owner 不能为空", ErrInvalid)
	}
	if len(owner) > 128 || strings.ContainsAny(owner, "/?# \t") {
		return fmt.Errorf("%w: owner %q 不合法（不能包含 / ? # 和空白字符，长度不超过 128）", ErrInvalid, owner)
	}
	return nil
}

// CDPEnabled 报告实例是否分配调试端口；没有写 cdp 时默认为 true。
func (in Instance) CDPEnabled() bool {
	return in.CDP == nil || *in.CDP
}

// WarmupEnabled 报告用户上线后是否预热该实例；没有写 warmupOnOnline 时默认为 true。
func (in Instance) WarmupEnabled() bool {
	return in.WarmupOnOnline == nil || *in.WarmupOnOnline
}

// fingerprintSeedPattern 匹配指纹参数里的种子值。
var fingerprintSeedPattern = regexp.MustCompile(`^--fingerprint=(.+)$`)

// FingerprintSeed 返回指纹参数中的种子（--fingerprint=... 的值）；没有时返回空串。
func FingerprintSeed(args []string) string {
	for _, arg := range args {
		if match := fingerprintSeedPattern.FindStringSubmatch(strings.TrimSpace(arg)); match != nil {
			return strings.TrimSpace(match[1])
		}
	}
	return ""
}
