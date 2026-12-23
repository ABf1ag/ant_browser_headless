package backend

import (
	"ant-chrome/backend/internal/apppath"
	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/logger"
	"ant-chrome/backend/internal/proxy"
	"ant-chrome/internal/cli"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
)

// ServeOptions 是实例服务模式（ant-chrome serve）的启动选项。
type ServeOptions struct {
	// InstancesDir 是实例定义目录（相对应用根目录或绝对路径）。
	InstancesDir string
	// HTTPPort 是控制接口的监听端口；为 0 时使用默认端口。
	HTTPPort int
}

// RunServe 启动后端并进入实例服务模式：读取实例目录、提供控制接口、运行闲置回收，
// 阻塞等待退出信号，然后关闭全部实例并退出。调用前必须已调用 EnableHeadless 和 SetCLIOverrides。
func (a *App) RunServe(opts ServeOptions, signals <-chan os.Signal) error {
	log := logger.New("Serve")
	log.Info("实例服务模式启动中...")

	if err := a.startupServe(opts); err != nil {
		return err
	}

	// 等待退出：收到终止信号，或后端自己请求退出进程。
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
	log.Info("实例服务正在退出...")
	a.QuitHeadless()
	return nil
}

// stopServeInstances 是实例服务模式的退出清理：先恢复暂停中的实例（冻结的进程无法响应正常关闭请求），
// 再让每个浏览器正常退出，超时后才强制结束整棵进程树。按此顺序处理可以保住登录状态和缓存。
func (a *App) stopServeInstances() {
	if a.serve == nil || a.browserMgr == nil {
		return
	}
	log := logger.New("Serve")
	definitions := a.serveDefinitions()
	// 先取出需要停止的实例，避免在停止过程中持有管理器的锁。
	type target struct {
		id        string
		profileID string
	}
	targets := make([]target, 0, len(definitions))
	a.browserMgr.Mutex.Lock()
	for _, definition := range definitions {
		profile := a.browserMgr.Profiles[definition.ProfileID]
		if profile == nil || !profile.Running {
			continue
		}
		// 暂停中的实例必须先恢复，否则它无法响应正常退出的请求。
		a.resumePausedInstanceLocked(definition.ProfileID)
		targets = append(targets, target{id: definition.ID, profileID: definition.ProfileID})
	}
	a.browserMgr.Mutex.Unlock()

	for _, item := range targets {
		if err := a.BrowserInstanceStopGraceful(item.profileID); err != nil {
			log.Warn("退出时停止实例失败", logger.F("id", item.id), logger.F("error", err.Error()))
		}
	}
}

// startupServe 是实例服务模式的启动流程。与图形界面相比，这里不打开数据库，
// 不使用启动码、自动化任务、备份、订阅刷新和自动更新。
func (a *App) startupServe(opts ServeOptions) error {
	a.setRuntimeContext(context.Background())
	if err := apppath.EnsureWritableLayout(a.appRoot); err != nil {
		return fmt.Errorf("初始化用户数据目录失败: %w", err)
	}

	cfg, err := a.startupLoadCheckedConfig()
	if err != nil {
		return err
	}
	log := a.startupInitLogger(context.Background(), cfg)
	a.startupLogEnvironment(log, cfg)

	if err := os.MkdirAll(a.resolveAppPath("data"), 0o755); err != nil {
		log.Warn("创建 data 目录失败", logger.F("error", err.Error()))
	}
	a.ensureDefaultCores()

	a.initServeManagers(cfg)
	if err := a.initServeInstances(opts, log); err != nil {
		return err
	}
	// 先加载定义，再开始监听：接口可用时实例列表已经完整。
	if err := a.startServeServer(opts, log); err != nil {
		return err
	}
	if err := a.startBackgroundTask(a.runServeIdleLoop); err != nil {
		return fmt.Errorf("启动闲置回收失败: %w", err)
	}
	// autostart 的实例在后台依次启动：接口先可用，不会因为启动大量浏览器而迟迟无法连接。
	if err := a.startBackgroundTask(func(context.Context) { a.startAutostartInstances(log) }); err != nil {
		return fmt.Errorf("启动自动启动任务失败: %w", err)
	}
	a.startupReady.Store(true)
	log.Info("实例服务已就绪")
	return nil
}

// startServeServer 启动控制接口，监听 127.0.0.1 上的端口。
func (a *App) startServeServer(opts ServeOptions, log *logger.Logger) error {
	port := opts.HTTPPort
	if port == 0 {
		port = cli.DefaultServeHTTPPort
	}
	apiKey := ""
	if a.cliOverrides != nil {
		apiKey = a.cliOverrides.APIKey
	}
	server := &http.Server{
		Addr:              fmt.Sprintf("127.0.0.1:%d", port),
		Handler:           newServeServer(a, apiKey).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return fmt.Errorf("控制接口监听失败（端口 %d）: %w", port, err)
	}
	a.serveServer = server
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("控制接口异常退出", logger.F("error", err.Error()))
		}
	}()
	log.Info("控制接口已监听", logger.F("url", fmt.Sprintf("http://127.0.0.1:%d", port)))
	return nil
}

// startupLoadCheckedConfig 读取配置文件并应用命令行覆盖；覆盖项无效时返回错误而不是使用默认配置。
func (a *App) startupLoadCheckedConfig() (*config.Config, error) {
	cfg, err := LoadConfig(a.resolveAppPath("config.yaml"))
	if err != nil {
		cfg = config.DefaultConfig()
	}
	if a.cliOverrides != nil {
		if overrideErr := ApplyConfigOverrides(cfg, *a.cliOverrides); overrideErr != nil {
			return nil, fmt.Errorf("命令行配置覆盖无效: %w", overrideErr)
		}
	}
	a.config = cfg
	a.applyRuntimeConfig(cfg.Runtime)
	return cfg, nil
}

// initServeManagers 创建浏览器管理器和代理管理器，并接入内存实例存储。
func (a *App) initServeManagers(cfg *config.Config) {
	a.browserMgr = browser.NewManager(cfg, a.appRoot)
	a.browserMgr.EventEmitter = a.emitRuntimeEvent
	a.browserMgr.ProfileRuntimeDetector = func(profile *browser.Profile) bool {
		return browserProfileHasRuntime(a, profile, nil)
	}
	a.browserMgr.ProfileDAO = browser.NewMemoryProfileDAO()
	a.xrayMgr = proxy.NewXrayManager(cfg, a.appRoot)
	a.clashMgr = proxy.NewClashManager(cfg, a.appRoot)
	a.singboxMgr = proxy.NewSingBoxManager(cfg, a.appRoot)
	a.mieruMgr = proxy.NewMieruManager(cfg, a.appRoot)

	a.startupInitBridgeHooks()
}
