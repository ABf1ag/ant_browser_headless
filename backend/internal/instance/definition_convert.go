package instance

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"github.com/google/uuid"
)

// profileIDNamespace 是由实例 id 生成 profileId 所用的命名空间（随机生成后固定不变）。
var profileIDNamespace = uuid.MustParse("6f1c2d3e-4a5b-4c6d-8e7f-90a1b2c3d4e5")

// profileIDFor 由实例 id 确定性地生成 profileId。
//
// 用户数据目录默认是 data/<profileId>。如果每次加载都生成随机 UUID，进程重启后
// 每个实例都会指向一个新的空目录，登录状态全部丢失。所以同一个 id 始终得到同一个 profileId。
func profileIDFor(id string) string {
	return uuid.NewSHA1(profileIDNamespace, []byte(strings.TrimSpace(id))).String()
}

// ParseDuration 把 "30m"、"2h" 这样的时间段解析为时限；空值或 0 表示关闭。
func ParseDuration(text string) (time.Duration, error) {
	text = strings.TrimSpace(text)
	if text == "" || text == "0" {
		return 0, nil
	}
	parsed, err := time.ParseDuration(text)
	if err != nil || parsed < 0 {
		return 0, fmt.Errorf("时间段 %q 无效（可以写成 30m、2h、90s 或 1h30m）", text)
	}
	return parsed, nil
}

// Normalize 补齐默认值并检查定义是否合法，返回规范化后的副本。
func (in Instance) Normalize() (Instance, error) {
	out := in
	out.ID = strings.TrimSpace(out.ID)
	out.Owner = strings.TrimSpace(out.Owner)
	if err := ValidateID(out.ID); err != nil {
		return out, err
	}
	if err := ValidateOwner(out.Owner); err != nil {
		return out, err
	}
	out.ProfileName = strings.TrimSpace(out.ProfileName)
	if out.ProfileName == "" {
		out.ProfileName = out.ID
	}
	out.CoreID = strings.TrimSpace(out.CoreID)
	out.UserDataDir = strings.TrimSpace(out.UserDataDir)
	out.ProxyConfig = strings.TrimSpace(out.ProxyConfig)
	out.ProxyID = strings.TrimSpace(out.ProxyID)
	if out.CDPPort < 0 || out.CDPPort > 65535 {
		return out, fmt.Errorf("%w: 实例 %s 的 cdpPort %d 无效（需要 1-65535，或 0 表示随机端口）", ErrInvalid, out.ID, out.CDPPort)
	}
	if !out.CDPEnabled() && out.CDPPort != 0 {
		return out, fmt.Errorf("%w: 实例 %s 设置了 cdp: false，就不能再指定 cdpPort", ErrInvalid, out.ID)
	}
	if _, err := ParseDuration(out.IdleTimeout); err != nil {
		return out, fmt.Errorf("%w: 实例 %s 的 idleTimeout: %v", ErrInvalid, out.ID, err)
	}
	if _, err := ParseDuration(out.StopTimeout); err != nil {
		return out, fmt.Errorf("%w: 实例 %s 的 stopTimeout: %v", ErrInvalid, out.ID, err)
	}
	out.FingerprintArgs = normalizeArgs(out.FingerprintArgs)
	out.LaunchArgs = normalizeArgs(out.LaunchArgs)
	out.StartURLs = normalizeArgs(out.StartURLs)
	out.Tags = normalizeArgs(out.Tags)
	return out, nil
}

// IdleTimeoutValue 返回实例的闲置暂停时限；没有写时使用 defaultValue。
func (in Instance) IdleTimeoutValue(defaultValue time.Duration) time.Duration {
	if strings.TrimSpace(in.IdleTimeout) == "" {
		return defaultValue
	}
	value, err := ParseDuration(in.IdleTimeout)
	if err != nil {
		return defaultValue
	}
	return value
}

// StopTimeoutValue 返回实例的暂停后停止时限；没有写时使用 defaultValue。
func (in Instance) StopTimeoutValue(defaultValue time.Duration) time.Duration {
	if strings.TrimSpace(in.StopTimeout) == "" {
		return defaultValue
	}
	value, err := ParseDuration(in.StopTimeout)
	if err != nil {
		return defaultValue
	}
	return value
}

func normalizeArgs(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if value := strings.TrimSpace(item); value != "" {
			out = append(out, value)
		}
	}
	return out
}

// ToProfile 把实例定义转换成浏览器管理器使用的实例配置。
// 定义里没有写指纹参数或启动参数时，使用全局配置中的默认值。
func (in Instance) ToProfile(cfg *config.Config) *browser.Profile {
	now := time.Now().Format(time.RFC3339)
	profile := &browser.Profile{
		ProfileId:       in.profileID(),
		ProfileName:     in.ProfileName,
		CoreId:          in.CoreID,
		FingerprintArgs: append([]string{}, in.FingerprintArgs...),
		ProxyMode:       browser.ProxyModeLocal,
		ProxyId:         in.ProxyID,
		ProxyConfig:     in.ProxyConfig,
		LaunchArgs:      append([]string{}, in.LaunchArgs...),
		Tags:            append([]string{}, in.Tags...),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	// 浏览器管理器把相对的 userDataDir 解释为相对于数据根目录，所以默认填 profileId，
	// 得到 data/<profileId>：与实例 id 一一对应，并且重启后不变。
	if dir := strings.TrimSpace(in.UserDataDir); dir != "" {
		profile.UserDataDir = dir
	} else {
		profile.UserDataDir = in.profileID()
	}
	// 没写 fingerprintArgs 时沿用全局默认参数，并把种子换成由实例 id 生成的稳定值。
	var defaultFingerprintArgs []string
	if cfg != nil {
		defaultFingerprintArgs = cfg.Browser.DefaultFingerprintArgs
	}
	profile.FingerprintArgs = in.EffectiveFingerprintArgs(defaultFingerprintArgs)
	if len(profile.LaunchArgs) == 0 && cfg != nil {
		profile.LaunchArgs = append([]string{}, cfg.Browser.DefaultLaunchArgs...)
	}
	return profile
}

// EffectiveFingerprintArgs 返回实例实际使用的指纹参数。
//
// 实例自己写了 fingerprintArgs 时原样使用。没有写时沿用全局默认参数，但把其中的
// --fingerprint= 种子换成由实例 id 生成的值：多个实例共用同一个种子会得到相同的指纹，
// 而由 id 生成的种子对同一个实例保持不变，重启后指纹不会变。
func (in Instance) EffectiveFingerprintArgs(defaultArgs []string) []string {
	if len(in.FingerprintArgs) > 0 {
		return append([]string{}, in.FingerprintArgs...)
	}
	return ReplaceFingerprintSeed(defaultArgs, FingerprintSeedFor(in.ID))
}

// ReplaceFingerprintSeed 把参数列表中 --fingerprint= 的值换成 seed，列表中没有这一项时原样返回副本。
func ReplaceFingerprintSeed(args []string, seed string) []string {
	out := append([]string{}, args...)
	for i, arg := range out {
		if match := fingerprintSeedPattern.FindStringSubmatch(strings.TrimSpace(arg)); match != nil {
			out[i] = "--fingerprint=" + seed
		}
	}
	return out
}

// FingerprintSeedFor 由实例 id 生成稳定的指纹种子（9 位数字）。
func FingerprintSeedFor(id string) string {
	sum := sha256.Sum256([]byte("ant-browser-instance:" + id))
	return fmt.Sprintf("%09d", binary.BigEndian.Uint64(sum[:8])%1000000000)
}

// RandomFingerprintSeed 生成一个新的随机指纹种子（9 位数字），用于 reseed。
func RandomFingerprintSeed() (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("%09d", binary.BigEndian.Uint64(buf[:])%1000000000), nil
}

func (in Instance) profileID() string {
	if in.ProfileID != "" {
		return in.ProfileID
	}
	return profileIDFor(in.ID)
}

// ProfileIDFor 返回实例对应的 profileId（浏览器管理器用它索引实例）。
func ProfileIDFor(id string) string {
	return profileIDFor(id)
}

// ResolvedUserDataDir 返回实例实际使用的用户数据目录的绝对路径。
// dataRoot 是全局配置中的用户数据根目录（绝对路径）。
func (in Instance) ResolvedUserDataDir(dataRoot string) string {
	if dir := strings.TrimSpace(in.UserDataDir); dir != "" {
		if filepath.IsAbs(dir) {
			return filepath.Clean(dir)
		}
		return filepath.Join(dataRoot, filepath.Clean(dir))
	}
	return filepath.Join(dataRoot, in.profileID())
}
