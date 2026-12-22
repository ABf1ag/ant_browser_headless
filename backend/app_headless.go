package backend

import (
	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/launchcode"
	"ant-chrome/backend/internal/logger"
	"ant-chrome/internal/cli"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// SetCLIOverrides 记录命令行给出的配置覆盖项。必须在 Start 之前调用；
// startup 读取完配置文件后会通过 ApplyConfigOverrides 应用它们。
func (a *App) SetCLIOverrides(opts cli.Options) {
	if a == nil {
		return
	}
	overrides := opts
	a.cliOverrides = &overrides
}

// ApplyConfigOverrides 把命令行参数中的配置覆盖项应用到 cfg 上。
// 所有覆盖都通过 Config.ApplyOverride 登记，所以运行期任何一次保存都不会把
// 命令行参数写进 config.yaml：它们只对本次运行生效。
func ApplyConfigOverrides(cfg *config.Config, opts cli.Options) error {
	if cfg == nil {
		return fmt.Errorf("配置尚未加载")
	}

	// 先应用 --config 指定的配置文件，再应用 --port / --api-key / --set：
	// 这样单条命令行参数总是优先于配置文件里的同名项。
	if path := strings.TrimSpace(opts.ConfigFile); path != "" {
		if err := cfg.ApplyFile(path); err != nil {
			return err
		}
	}

	if opts.Port > 0 {
		if err := cfg.ApplyOverride("launch_server.port", strconv.Itoa(opts.Port)); err != nil {
			return err
		}
	}
	if opts.APIKey != "" {
		// --api-key <密钥> 等价于 --set launch_server.auth.enabled=true --set launch_server.auth.api_key=<密钥>
		for key, value := range map[string]string{
			"launch_server.auth.enabled": "true",
			"launch_server.auth.api_key": opts.APIKey,
		} {
			if err := cfg.ApplyOverride(key, value); err != nil {
				return err
			}
		}
		if strings.TrimSpace(cfg.LaunchServer.Auth.Header) == "" {
			if err := cfg.ApplyOverride("launch_server.auth.header", launchcode.DefaultAPIKeyHeader); err != nil {
				return err
			}
		}
	}

	for _, item := range opts.Sets {
		key, value, _ := strings.Cut(item, "=")
		if err := cfg.ApplyOverride(key, value); err != nil {
			return err
		}
	}
	return nil
}

// ApplyProfile 把命令行描述的实例写入实例库：不存在则创建，已存在同名实例则
// 只更新命令行给出的字段。返回实例。
func (a *App) ApplyProfile(spec cli.ProfileSpec) (*browser.Profile, error) {
	if a == nil || a.browserMgr == nil {
		return nil, fmt.Errorf("实例管理器尚未就绪")
	}
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		return nil, fmt.Errorf("实例名称不能为空")
	}

	var existing *browser.Profile
	for _, item := range a.browserMgr.List() {
		if strings.TrimSpace(item.ProfileName) == name {
			copyOfItem := item
			existing = &copyOfItem
			break
		}
	}

	if existing == nil {
		// 新建：未给出的字段由 Create 回退到配置的默认值。
		profile, err := a.browserMgr.Create(browser.ProfileInput{
			ProfileName:     name,
			UserDataDir:     spec.UserDataDir,
			CoreId:          spec.CoreID,
			ProxyConfig:     spec.Proxy,
			FingerprintArgs: spec.FingerprintArgs,
			LaunchArgs:      spec.LaunchArgs,
			Tags:            spec.Tags,
		})
		if err != nil {
			return nil, err
		}
		return a.applyProfileLaunchCode(profile, spec.Code)
	}

	// 已存在同名实例：以现有配置为底，只覆盖命令行给出的字段。Update 是整体替换，
	// 直接传命令行的值会把未给出的字段清空。合并方式与本地接口 PUT /api/profiles 一致。
	input := profileInputFromProfile(existing)
	input.ProfileName = name
	if value := strings.TrimSpace(spec.UserDataDir); value != "" {
		input.UserDataDir = value
	}
	if value := strings.TrimSpace(spec.CoreID); value != "" {
		input.CoreId = value
	}
	if value := strings.TrimSpace(spec.Proxy); value != "" {
		// 换成本地代理地址；原实例若绑定的是代理池节点，一并解除绑定。
		input.ProxyId = ""
		input.ProxyMode = browser.ProxyModeLocal
		input.ProxyConfig = value
	}
	if len(spec.FingerprintArgs) > 0 {
		input.FingerprintArgs = spec.FingerprintArgs
	}
	if len(spec.LaunchArgs) > 0 {
		input.LaunchArgs = spec.LaunchArgs
	}
	if len(spec.Tags) > 0 {
		input.Tags = spec.Tags
	}

	profile, err := a.browserMgr.Update(existing.ProfileId, input)
	if err != nil {
		return nil, err
	}
	return a.applyProfileLaunchCode(profile, spec.Code)
}

// profileInputFromProfile 把已保存的实例还原成可整体写回的输入。
func profileInputFromProfile(profile *browser.Profile) browser.ProfileInput {
	if profile == nil {
		return browser.ProfileInput{}
	}
	return browser.ProfileInput{
		ProfileName:        strings.TrimSpace(profile.ProfileName),
		UserDataDir:        strings.TrimSpace(profile.UserDataDir),
		CoreId:             strings.TrimSpace(profile.CoreId),
		RestoreLastSession: browser.NormalizeRestoreLastSessionMode(profile.RestoreLastSession),
		FingerprintArgs:    append([]string{}, profile.FingerprintArgs...),
		ProxyMode:          strings.TrimSpace(profile.ProxyMode),
		ProxyId:            strings.TrimSpace(profile.ProxyId),
		ProxyConfig:        strings.TrimSpace(profile.ProxyConfig),
		ProxyGroupName:     browser.NormalizeProxyGroupName(profile.ProxyGroupName),
		MemoryLimitMB:      profile.MemoryLimitMB,
		LaunchArgs:         append([]string{}, profile.LaunchArgs...),
		Tags:               append([]string{}, profile.Tags...),
		Keywords:           append([]string{}, profile.Keywords...),
		GroupId:            strings.TrimSpace(profile.GroupId),
	}
}

func (a *App) applyProfileLaunchCode(profile *browser.Profile, code string) (*browser.Profile, error) {
	if profile == nil || a.launchCodeSvc == nil {
		return profile, nil
	}
	// 指定了 --code 就改用新的启动码；否则保留实例已有的启动码（新实例由服务自动生成）。
	var err error
	if code = strings.TrimSpace(code); code != "" {
		var updated string
		updated, err = a.launchCodeSvc.SetCode(profile.ProfileId, code)
		if err != nil {
			return nil, fmt.Errorf("设置启动码失败: %w", err)
		}
		profile.LaunchCode = updated
		return profile, nil
	}
	profile.LaunchCode, err = a.launchCodeSvc.EnsureCode(profile.ProfileId)
	if err != nil {
		return nil, fmt.Errorf("获取启动码失败: %w", err)
	}
	return profile, nil
}

// StartProfile 启动实例。--url / --no-default-url 是本次启动的临时参数；
// 代理和启动参数已在 ApplyProfile 中写入实例配置，这里使用实例已保存的值。
func (a *App) StartProfile(profileID string, spec cli.ProfileSpec) (*browser.Profile, error) {
	return a.browserInstanceStartInternal(
		profileID,
		nil,
		spec.StartURLs,
		spec.SkipDefaultStartURLs,
		false,
		false,
		"",
		"",
	)
}

// HeadlessRunResult 是无头模式一次运行的结果，供入口决定退出码。
type HeadlessRunResult struct {
	// Err 非空表示启动失败或运行期间实例启动失败。
	Err error
	// Profile 是命令行描述的实例（未指定则为 nil）。
	Profile *browser.Profile
	// Launched 表示实例已按命令行要求启动。
	Launched bool
}

// RunHeadless 启动后端、应用命令行里的实例参数、阻塞等待退出信号，然后完整关闭。
// 无论以哪种方式结束（出错、收到信号、后端请求退出），都会执行完整关闭。
// 调用前必须已调用 EnableHeadless 和 SetCLIOverrides。
func (a *App) RunHeadless(opts cli.Options, signals <-chan os.Signal) HeadlessRunResult {
	log := logger.New("Headless")
	log.Info("无头模式启动中...")

	var result HeadlessRunResult

	// 后台任务需要一个非 nil 的根上下文；无头模式下它不会进入 a.ctx。
	a.startup(context.Background())
	if !a.StartupReady() {
		result.Err = fmt.Errorf("后端启动失败，详见上方日志")
		return a.finishHeadless(log, result)
	}

	if opts.HasProfile() {
		profile, err := a.ApplyProfile(opts.Profile)
		if err != nil {
			result.Err = fmt.Errorf("应用实例参数失败: %w", err)
			return a.finishHeadless(log, result)
		}
		result.Profile = profile
		log.Info("实例参数已应用",
			logger.F("profile_id", profile.ProfileId),
			logger.F("profile_name", profile.ProfileName),
			logger.F("launch_code", profile.LaunchCode),
		)
		if opts.Launch {
			launched, err := a.StartProfile(profile.ProfileId, opts.Profile)
			if err != nil {
				result.Err = fmt.Errorf("启动实例失败: %w", err)
				return a.finishHeadless(log, result)
			}
			result.Launched = true
			log.Info("实例已启动",
				logger.F("profile_id", launched.ProfileId),
				logger.F("debug_port", launched.DebugPort),
				logger.F("debug_ready", launched.DebugReady),
			)
		} else {
			log.Info("实例已配置但未启动（未指定 --launch）")
		}
	}

	info := a.GetLaunchServerInfo()
	log.Info("无头模式已就绪",
		logger.F("base_url", info["baseUrl"]),
		logger.F("pid", os.Getpid()),
	)

	// 等待退出：要么进程收到终止信号（由入口转发到 signals），要么后端自己请求
	// 退出进程。两条路径都会走下面的完整关闭。
	if a.headlessQuit != nil {
		select {
		case sig := <-signals:
			if sig != nil {
				log.Info("收到退出信号，正在关闭全部实例...", logger.F("signal", sig.String()))
			}
		case <-a.headlessQuit:
			log.Info("后端请求退出，正在关闭全部实例...")
		}
	}
	return a.finishHeadless(log, result)
}

// finishHeadless 执行完整关闭：连同浏览器实例、代理内核、接口服务、数据库一起停止。
// 先写日志再关闭：关闭过程的最后一步会关闭全局日志。
func (a *App) finishHeadless(log *logger.Logger, result HeadlessRunResult) HeadlessRunResult {
	if result.Err != nil {
		log.Error("无头模式异常结束，正在关闭", logger.F("error", result.Err.Error()))
	} else {
		log.Info("无头模式正在退出...")
	}
	a.QuitHeadless()
	return result
}
