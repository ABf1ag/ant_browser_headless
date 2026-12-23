// Package cli 定义 ant-browser 的命令行参数。
//
// 所有参数都是可选的；不带 --headless 时行为与原先完全一致（启动 GUI）。
// 带上 --headless 时进程不创建窗口，只运行后端：本地接口服务、实例管理、代理内核。
//
// 解析逻辑是纯函数，不依赖 Wails，也不读写文件，便于单独测试。
package cli

import (
	"fmt"
	"strconv"
	"strings"
)

// Options 是解析后的命令行参数。零值即"无任何覆盖"，与直接启动 GUI 等价。
type Options struct {
	// Headless 不创建 GUI 窗口，仅运行后端。
	Headless bool
	// Help 请求打印帮助。
	Help bool
	// Start 不启动新的后台进程，而是请求已经在运行的无头进程创建并启动 Profile 描述的实例。
	// 这样可以一个进程管理多个实例，不受单实例限制的影响。
	Start bool
	// Stop 请求已经在运行的无头进程关闭 Profile 描述的实例。
	Stop bool
	// List 请求已经在运行的无头进程列出全部实例。
	List bool

	// Port 覆盖 launch_server.port（本地接口端口）。
	Port int
	// APIKey 非空时启用本地接口鉴权（launch_server.auth）。
	APIKey string
	// ConfigFile 非空时用这个配置文件覆盖默认配置（只对本次运行生效）。
	ConfigFile string

	// Sets 是通用配置覆盖项，形如 "logging.level=debug"，按书写顺序依次应用。
	// 语法：点号路径对应 config.yaml 的层级，值按 JSON 解析，失败则按字符串处理。
	Sets []string

	// Profile 定义一个实例（不存在则创建，同名已存在则复用）。
	Profile ProfileSpec
	// Launch 为 true 时在接口就绪后启动 Profile 指定的实例。
	Launch bool
}

// ProfileSpec 是由命令行参数描述的实例配置，字段与本地接口
// POST /api/profiles 的请求体一一对应。
type ProfileSpec struct {
	// Name 对应 profile.profileName。为空表示本次不涉及实例。
	Name string
	// Code 对应 launchCode（实例的启动码）。
	Code string
	// UserDataDir 对应 profile.userDataDir。
	UserDataDir string
	// CoreID 对应 profile.coreId（为空则使用默认内核）。
	CoreID string
	// Proxy 对应 profile.proxyConfig，例如 "socks5://127.0.0.1:1080"。
	Proxy string
	// FingerprintArgs 对应 profile.fingerprintArgs；不给出时保留实例已有的值。
	FingerprintArgs []string
	// LaunchArgs 对应 profile.launchArgs；不给出时保留实例已有的值。
	LaunchArgs []string
	// Tags 对应 profile.tags。
	Tags []string
	// StartURLs 对应 start.startUrls（本次启动打开的网址）。
	StartURLs []string
	// SkipDefaultStartURLs 对应 start.skipDefaultStartUrls。
	SkipDefaultStartURLs bool
}

// HasProfile 报告命令行是否描述了一个实例。
func (o Options) HasProfile() bool {
	return strings.TrimSpace(o.Profile.Name) != ""
}

// Error 是参数语法错误，Message 可直接展示给用户。
type Error struct {
	Message string
}

func (e *Error) Error() string {
	return e.Message
}

func errf(format string, args ...interface{}) error {
	return &Error{Message: fmt.Sprintf(format, args...)}
}

// Parse 解析命令行参数（不含程序名）。
func Parse(args []string) (Options, error) {
	var opts Options
	profile := &opts.Profile
	// 记录哪些列表参数在命令行中出现过，以区分"没给"和"给了空值"。
	sawFingerprint := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			return opts, errf("无法识别的参数: %q（参数都需要以 -- 开头）", arg)
		}
		name, inlineValue, hasInline := strings.Cut(arg, "=")

		// takeValue 取出参数值：优先用 --name=value，否则取下一个参数。
		takeValue := func() (string, error) {
			if hasInline {
				return inlineValue, nil
			}
			if i+1 >= len(args) {
				return "", errf("参数 %s 缺少值", name)
			}
			i++
			return args[i], nil
		}

		switch name {
		case "--headless":
			if hasInline {
				return opts, errf("参数 --headless 不接受值")
			}
			opts.Headless = true

		case "--start":
			if hasInline {
				return opts, errf("参数 --start 不接受值")
			}
			opts.Start = true

		case "--stop":
			if hasInline {
				return opts, errf("参数 --stop 不接受值")
			}
			opts.Stop = true

		case "--list":
			if hasInline {
				return opts, errf("参数 --list 不接受值")
			}
			opts.List = true

		case "-h", "--help":
			if hasInline {
				return opts, errf("参数 %s 不接受值", name)
			}
			opts.Help = true

		case "--port":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			port, convErr := strconv.Atoi(strings.TrimSpace(value))
			if convErr != nil || port < 1 || port > 65535 {
				return opts, errf("参数 --port 的值无效: %q（需要 1-65535 的整数）", value)
			}
			opts.Port = port

		case "--api-key":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			value = strings.TrimSpace(value)
			if value == "" {
				return opts, errf("参数 --api-key 的值不能为空")
			}
			opts.APIKey = value

		case "--config":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			value = strings.TrimSpace(value)
			if value == "" {
				return opts, errf("参数 --config 的值不能为空")
			}
			if len(opts.ConfigFile) > 0 {
				return opts, errf("参数 --config 只能指定一次")
			}
			opts.ConfigFile = value

		case "--set":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			key, setValue, ok := strings.Cut(value, "=")
			if !ok || strings.TrimSpace(key) == "" {
				return opts, errf("参数 --set 的值无效: %q（需要写成 路径=值，例如 logging.level=debug）", value)
			}
			opts.Sets = append(opts.Sets, strings.TrimSpace(key)+"="+setValue)

		case "--profile":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			value = strings.TrimSpace(value)
			if value == "" {
				return opts, errf("参数 --profile 的值不能为空")
			}
			profile.Name = value

		case "--code":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			profile.Code = strings.TrimSpace(value)

		case "--user-data-dir":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			profile.UserDataDir = strings.TrimSpace(value)

		case "--core":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			profile.CoreID = strings.TrimSpace(value)

		case "--proxy":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			profile.Proxy = strings.TrimSpace(value)

		case "--fingerprint":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			value = strings.TrimSpace(value)
			if value == "" {
				return opts, errf("参数 --fingerprint 的值不能为空")
			}
			profile.FingerprintArgs = append(profile.FingerprintArgs, value)
			sawFingerprint = true

		case "--arg":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			value = strings.TrimSpace(value)
			if value == "" {
				return opts, errf("参数 --arg 的值不能为空")
			}
			profile.LaunchArgs = append(profile.LaunchArgs, value)

		case "--tag":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			if value = strings.TrimSpace(value); value != "" {
				profile.Tags = append(profile.Tags, value)
			}

		case "--url":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			value = strings.TrimSpace(value)
			if value == "" {
				return opts, errf("参数 --url 的值不能为空")
			}
			profile.StartURLs = append(profile.StartURLs, value)

		case "--no-default-url":
			if hasInline {
				return opts, errf("参数 %s 不接受值", name)
			}
			profile.SkipDefaultStartURLs = true

		case "--launch":
			if hasInline {
				return opts, errf("参数 --launch 不接受值")
			}
			opts.Launch = true

		default:
			return opts, errf("无法识别的参数: %s（使用 --help 查看全部参数）", name)
		}
	}

	if opts.Launch && !opts.HasProfile() {
		return opts, errf("参数 --launch 需要同时指定 --profile <名称>")
	}
	if err := validateRemoteCommands(opts); err != nil {
		return opts, err
	}
	// LaunchArgs / StartURLs / Code 等实例级参数在没有 --profile 时无处应用，直接报错，
	// 避免用户以为配置已生效。
	for _, item := range []struct {
		label string
		set   bool
	}{
		{"--code", profile.Code != ""},
		{"--user-data-dir", profile.UserDataDir != ""},
		{"--core", profile.CoreID != ""},
		{"--proxy", profile.Proxy != ""},
		{"--fingerprint", sawFingerprint},
		{"--arg", len(profile.LaunchArgs) > 0},
		{"--tag", len(profile.Tags) > 0},
		{"--url", len(profile.StartURLs) > 0},
		{"--no-default-url", profile.SkipDefaultStartURLs},
	} {
		if item.set && !opts.HasProfile() {
			return opts, errf("参数 %s 需要同时指定 --profile <名称>", item.label)
		}
	}

	return opts, nil
}

// validateRemoteCommands 检查 --start / --stop / --list 与其它参数的组合。
// 这三个参数都是请求已在运行的无头进程办事，本身不启动后台进程。
func validateRemoteCommands(opts Options) error {
	remote := opts.Start || opts.Stop || opts.List
	if !remote {
		return nil
	}
	if opts.Headless {
		return errf("参数 --start / --stop / --list 用于请求已经在运行的无头进程，不能再与 --headless 同时使用")
	}
	if opts.Port == 0 {
		return errf("参数 --start / --stop / --list 需要同时指定 --port <端口>（无头进程监听的端口）")
	}
	count := 0
	for _, on := range []bool{opts.Start, opts.Stop, opts.List} {
		if on {
			count++
		}
	}
	if count > 1 {
		return errf("参数 --start、--stop、--list 只能选用其中一个")
	}
	if (opts.Start || opts.Stop) && !opts.HasProfile() {
		return errf("参数 --start / --stop 需要同时指定 --profile <名称>")
	}
	if opts.List && opts.HasProfile() {
		return errf("参数 --list 列出全部实例，不需要也不能指定 --profile")
	}
	// 配置只会在无头进程启动时读取一次，之后再请求它时无法更换配置。
	// 直接报错，避免用户以为配置文件里的参数已经作用到新实例上。
	if opts.ConfigFile != "" || len(opts.Sets) > 0 {
		return errf("参数 --config / --set 只能与 --headless 同时使用；要更换配置，请重新启动无头进程")
	}
	return nil
}

// HelpText 是 --help 的输出。
const HelpText = `ant-browser 浏览器实例管理器

用法:
  ant-browser                     启动图形界面
  ant-browser --headless [参数]   不创建窗口，只运行后端（本地接口 + 实例管理）
  ant-browser --start [参数]      请求已在运行的无头进程再启动一个实例

通用参数:
  --headless                 无界面运行；收到 Ctrl+C 或 SIGTERM 时关闭全部实例后退出
  --port <端口>              本地接口端口（对应 launch_server.port）
  --api-key <密钥>           启用本地接口鉴权，请求需携带 X-Ant-Api-Key 头
  --set <路径=值>            覆盖配置文件中的任意项，可重复，例如 --set logging.level=debug
  --config <文件>            用指定的配置文件覆盖默认配置，可用来在多套配置之间切换
  -h, --help                 显示本帮助

同时运行多个实例（一个进程管理多个实例）:
  程序同一时间只允许一个进程运行。要再启动一个实例，不要再次运行 --headless，
  而是用下面的参数请求已经在运行的无头进程；--port 写该进程监听的端口。
  --start                    启动 --profile 描述的实例（不存在则创建），实例参数与下面相同
  --stop                     关闭 --profile 描述的实例
  --list                     列出全部实例和它们的运行状态
  注意：无头进程只在启动时读取一次配置文件，所以 --start 不能搭配 --config 和 --set；
        新建的实例使用无头进程启动时的默认指纹参数和启动参数。

实例参数（描述一个实例；不存在则创建，同名已存在则更新其配置）:
  --profile <名称>           实例名称
  --code <启动码>            实例的启动码（大写字母、数字、- 或 _）
  --proxy <地址>             代理地址，例如 socks5://127.0.0.1:1080 或 http://host:port
  --fingerprint <参数>       指纹启动参数，可重复，例如 --fingerprint --fingerprint-platform=linux
  --arg <参数>               附加启动参数，可重复，例如 --arg --window-size=1280,800
  --tag <标签>               实例标签，可重复
  --user-data-dir <目录>     实例数据目录
  --core <内核ID>            指定浏览器内核
  --url <网址>               启动时打开的网址，可重复
  --no-default-url           不打开默认启动页，只打开 --url 指定的网址
  --launch                   接口就绪后立即启动该实例

示例:
  ant-browser --headless --port 19876
  ant-browser --headless --profile shop1 --code SHOP1 --proxy socks5://127.0.0.1:1080 --launch
  ant-browser --headless --profile shop1 --arg --no-sandbox --url https://example.com --launch
  ant-browser --headless --config ./profiles/win-chrome.yaml --profile shop1 --launch

同时运行多个实例:
  ant-browser --headless --port 19876 --profile shop1 --launch          第一个终端：启动进程和第一个实例
  ant-browser --start --port 19876 --profile shop2                      第二个终端：再启动一个实例
  ant-browser --start --port 19876 --profile shop3 --fingerprint --fingerprint-platform=windows
  ant-browser --list --port 19876                                        查看全部实例
  ant-browser --stop --port 19876 --profile shop2                        关闭其中一个实例

说明:
  --config <文件>: 文件里写了的项会覆盖默认配置，没写的项保持默认值；它只对本次运行生效，
                   默认的 config.yaml 不会被改动。文件里的项必须与默认配置中的名称一致，
                   例如 browser.default_fingerprint_args；布尔值请写 true / false。
  示例:
    browser:
      default_fingerprint_args:
        - --fingerprint-brand=Chrome
        - --fingerprint-platform=win32

  实例参数只描述"这一个"实例，并通过与本地接口相同的校验和存储流程生效；
  其它实例仍可通过本地接口（http://127.0.0.1:<端口>/api/profiles）管理。
  浏览器内核自身仍需要一个显示环境；在无桌面的服务器上请配合 Xvfb 使用。
`
