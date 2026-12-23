package backend

import (
	"ant-chrome/backend/internal/instance"
	"ant-chrome/backend/internal/logger"
	"ant-chrome/internal/cli"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// serveStore 保存实例服务模式的定义表和用户状态。
// 定义表的增删改由 serveMu 串行化，避免并发的接口调用互相覆盖。
type serveStore struct {
	serveMu sync.Mutex
	loader  *instance.Loader
	// definitions 按实例 id 保存当前生效的定义。
	definitions map[string]instance.Instance
	// onlineUsers 记录调用了上线接口、尚未下线的用户。
	onlineUsers map[string]bool
	// offlineSince 记录用户下线的时刻，用于临时缩短闲置时限。
	offlineSince map[string]time.Time
	// userMu 保护 onlineUsers 和 offlineSince。
	userMu sync.Mutex
	// startedAt 是实例服务启动的时刻。
	startedAt time.Time
}

// initServeInstances 读取实例目录，把定义注入浏览器管理器，接管上次遗留的浏览器，
// 然后启动 autostart 为 true 的实例。
func (a *App) initServeInstances(opts ServeOptions, log *logger.Logger) error {
	dir := strings.TrimSpace(opts.InstancesDir)
	if dir == "" {
		dir = cli.DefaultServeInstancesDir
	}
	loader := instance.NewLoader(a.resolveAppPath(dir))
	dataRoot := a.resolveAppPath(a.userDataRoot())
	result, err := loader.LoadDir(dataRoot, a.config.Browser.DefaultFingerprintArgs)
	if err != nil {
		return fmt.Errorf("读取实例目录失败: %w", err)
	}
	a.serve = &serveStore{
		loader:       loader,
		definitions:  make(map[string]instance.Instance, len(result.Instances)),
		onlineUsers:  make(map[string]bool),
		offlineSince: make(map[string]time.Time),
		startedAt:    time.Now(),
	}
	for _, warning := range result.Warnings {
		log.Warn(warning)
	}
	a.serve.definitions = make(map[string]instance.Instance, len(result.Instances))
	for _, in := range result.Instances {
		a.addServeDefinition(in)
	}
	log.Info("实例定义已加载",
		logger.F("dir", loader.Dir()),
		logger.F("instances", len(result.Instances)),
		logger.F("rejected", len(result.Warnings)),
	)

	if err := a.loadProxies(); err != nil {
		return fmt.Errorf("读取代理列表失败: %w", err)
	}
	// 上次进程异常退出后，浏览器子进程可能仍在运行：按用户数据目录找到它们并接管。
	a.recoverBrowserRuntimeStates()
	return nil
}

// startAutostartInstances 依次启动 autostart 为 true 的实例，两个之间稍作间隔，
// 避免同时启动大量浏览器把 CPU 和磁盘占满。
func (a *App) startAutostartInstances(log *logger.Logger) {
	ids := make([]string, 0, len(a.serve.definitions))
	for _, definition := range a.serveDefinitions() {
		if definition.Autostart {
			ids = append(ids, definition.ID)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		if _, err := a.serveInstanceStart(id, nil); err != nil {
			log.Error("自动启动实例失败", logger.F("id", id), logger.F("error", err.Error()))
		}
		time.Sleep(instance.StartInterval)
	}
}

// userDataRoot 返回全局配置中的用户数据根目录（相对应用根目录）。
func (a *App) userDataRoot() string {
	if root := strings.TrimSpace(a.config.Browser.UserDataRoot); root != "" {
		return root
	}
	return "data"
}
