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
	// Serve 以实例服务模式运行：读取实例目录下的 YAML 定义，按 id 提供控制接口，不使用数据库。
	Serve bool
	// InstancesDir 是 serve 模式读取实例定义的目录（默认 instances）。
	InstancesDir string
	// HTTPPort 是 serve 模式控制接口的监听端口（默认 19876）。
	HTTPPort int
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

const (
	// DefaultServeInstancesDir 是 serve 模式默认的实例定义目录（相对应用根目录）。
	DefaultServeInstancesDir = "instances"
	// DefaultServeHTTPPort 是 serve 模式控制接口的默认端口。
	DefaultServeHTTPPort = 19876
)

// ServeCommand 是实例服务模式的子命令名。
const ServeCommand = "serve"

// Parse 解析命令行参数（不含程序名）。
func Parse(args []string) (Options, error) {
	var opts Options
	profile := &opts.Profile
	// 记录哪些列表参数在命令行中出现过，以区分"没给"和"给了空值"。
	sawFingerprint := false

	// 子命令只能是第一个参数：ant-chrome serve --instances-dir ./instances --http 19876
	if len(args) > 0 && args[0] == ServeCommand {
		opts.Serve = true
		args = args[1:]
	} else if len(args) > 0 && !strings.HasPrefix(args[0], "-") && args[0] != "-" {
		return opts, errf("无法识别的参数: %q（参数都需要以 -- 开头）", args[0])
	}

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

		case "--instances-dir":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			value = strings.TrimSpace(value)
			if value == "" {
				return opts, errf("参数 --instances-dir 的值不能为空")
			}
			if len(opts.InstancesDir) > 0 {
				return opts, errf("参数 --instances-dir 只能指定一次")
			}
			opts.InstancesDir = value

		case "--http":
			value, err := takeValue()
			if err != nil {
				return opts, err
			}
			port, convErr := strconv.Atoi(strings.TrimSpace(value))
			if convErr != nil || port < 1 || port > 65535 {
				return opts, errf("参数 --http 的值无效: %q（需要 1-65535 的整数）", value)
			}
			if opts.HTTPPort != 0 {
				return opts, errf("参数 --http 只能指定一次")
			}
			opts.HTTPPort = port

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

	if err := validateServeCommand(opts); err != nil {
		return opts, err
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

// validateServeCommand 检查 serve 子命令与其它参数的组合。
// serve 模式的实例来自实例目录里的 YAML 文件，按 id 而不是实例名称寻址，
// 所以描述单个实例的参数（--profile、--proxy、--fingerprint 等）在这里没有意义。
func validateServeCommand(opts Options) error {
	if !opts.Serve {
		for _, item := range []struct {
			label   string
			set     bool
			example string
		}{
			{"--instances-dir", opts.InstancesDir != "", "ant-chrome serve --instances-dir ./instances"},
			{"--http", opts.HTTPPort != 0, "ant-chrome serve --http 19877"},
		} {
			if item.set {
				return errf("参数 %s 只能与子命令 serve 同时使用，例如 %s", item.label, item.example)
			}
		}
		return nil
	}
	if opts.Headless {
		return errf("参数 --headless 与子命令 serve 不能同时使用：serve 本身就不创建窗口")
	}
	if opts.Start || opts.Stop || opts.List {
		return errf("参数 --start / --stop / --list 不能与子命令 serve 同时使用")
	}
	if opts.HasProfile() || profileLevelFlagsSet(opts.Profile) {
		return errf("serve 模式的实例由实例目录中的 YAML 文件定义，不能再使用 --profile、--proxy、--fingerprint、--arg 等实例参数")
	}
	if opts.Launch {
		return errf("参数 --launch 不能与子命令 serve 同时使用；启动实例请调用 POST /api/instances/{id}/start，或在实例 YAML 中设置 autostart: true")
	}
	if opts.Port != 0 {
		return errf("参数 --port 不能与子命令 serve 同时使用；serve 的接口端口用 --http 指定")
	}
	return nil
}

func profileLevelFlagsSet(p ProfileSpec) bool {
	return p.Name != "" || p.Code != "" || p.UserDataDir != "" || p.CoreID != "" || p.Proxy != "" ||
		len(p.FingerprintArgs) > 0 || len(p.LaunchArgs) > 0 || len(p.Tags) > 0 ||
		len(p.StartURLs) > 0 || p.SkipDefaultStartURLs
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
  ant-browser serve [参数]        实例服务：按 YAML 文件管理多个实例，不使用数据库

通用参数:
  --headless                 无界面运行；收到 Ctrl+C 或 SIGTERM 时关闭全部实例后退出
  --port <端口>              本地接口端口（对应 launch_server.port）
  --api-key <密钥>           启用本地接口鉴权，请求需携带 X-Ant-Api-Key 头
  --set <路径=值>            覆盖配置文件中的任意项，可重复，例如 --set logging.level=debug
  --config <文件>            用指定的配置文件覆盖默认配置，可用来在多套配置之间切换
  -h, --help                 显示本帮助

实例服务（ant-chrome serve）:
  一个进程管理多个实例。实例由实例目录中的 YAML 文件定义（文件是唯一的事实来源），
  每个实例有唯一的 id 和所属用户 owner，控制接口按 id 寻址。默认不启动任何实例，
  由接口调用、autostart、用户上线预热来启动；闲置的实例会被自动暂停、再自动停止。
    ant-chrome serve --instances-dir ./instances --http 19876
  --instances-dir <目录>     实例定义目录（默认 instances，相对应用根目录）
  --http <端口>              控制接口端口（默认 19876；也可用 --api-key 启用鉴权）
  实例 YAML 的字段见仓库 docs/serve-mode.md。常用接口:
    GET    /api/health
    GET    /api/instances                      列表（含状态、pid、debugPort、lastActivityAt）
    POST   /api/instances                      创建（写 YAML，不启动）
    GET    /api/instances/{id}                 详情
    PUT    /api/instances/{id}                 更新（重写 YAML）
    DELETE /api/instances/{id}                 删除（先停止；?purge=true 连数据目录一起删）
    POST   /api/instances/{id}/start           启动，body 可带 {"startUrls": [...], "launchArgs": [...]}
    POST   /api/instances/{id}/stop            停止
    POST   /api/instances/{id}/restart         重启
    POST   /api/instances/{id}/pause           暂停（冻结进程，保留内存中的状态）
    POST   /api/instances/{id}/resume          恢复
    POST   /api/instances/{id}/reload          重新读取 YAML（?restart=true 时立即重启）
    POST   /api/instances/{id}/reseed          更换指纹种子并重启
    GET    /api/instances/{id}/logs            启动日志与最近的错误
    POST   /api/users/{owner}/online           用户上线，预热其 warmupOnOnline 实例
    POST   /api/users/{owner}/offline          用户下线，缩短其实例的闲置时限
    GET    /api/users/{owner}/instances        按用户列出实例
  注意：同一时间只能运行一个 ant-browser 进程；serve 进程运行期间，不要再启动图形界面或 --headless。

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

实例服务:
  ant-chrome serve                                            用默认目录 instances 和端口 19876 启动
  ant-chrome serve --instances-dir /srv/ant/instances --http 19877 --api-key secret
  curl -s http://127.0.0.1:19876/api/instances | head                          查看全部实例
  curl -s -X POST http://127.0.0.1:19876/api/instances/shop-a/start           启动一个实例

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
