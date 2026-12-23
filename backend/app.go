package backend

import (
	"ant-chrome/backend/internal/automation"
	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/database"
	"ant-chrome/backend/internal/launchcode"
	"ant-chrome/backend/internal/logger"
	"ant-chrome/backend/internal/proxy"
	"ant-chrome/internal/cli"
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type quitMode uint8

const (
	quitModeFull quitMode = iota
	quitModeAppOnly
)

// App 应用结构体
type App struct {
	ctx                         context.Context
	config                      *config.Config
	db                          *database.DB
	interceptor                 *logger.MethodInterceptor
	browserMgr                  *browser.Manager
	xrayMgr                     *proxy.XrayManager
	clashMgr                    *proxy.ClashManager
	singboxMgr                  *proxy.SingBoxManager
	mieruMgr                    *proxy.MieruManager
	launchCodeSvc               *launchcode.LaunchCodeService
	launchServer                *launchcode.LaunchServer
	automationMgr               *automation.Manager
	speedScheduler              *browser.ProxySpeedScheduler
	backupScheduler             *backupScheduler
	proxySourceRefreshScheduler *proxySourceRefreshScheduler
	appRoot                     string
	version                     string
	// headless 为 true 表示进程不带 GUI 运行（ant-browser --headless）：
	// 此时 a.ctx 必须始终为 nil，任何 Wails 运行时调用都会让进程 log.Fatalf 退出。
	headless bool
	// headlessQuit 在无头模式下由 runtimeQuit 触发，通知入口进程结束等待并走完整关闭流程。
	headlessQuit chan struct{}
	quitOnce     sync.Once
	// cliOverrides 是命令行给出的配置覆盖项；startup 每次都会重新读取配置文件，
	// 所以覆盖必须在读取之后、创建接口服务之前应用，见 ApplyConfigOverrides。
	cliOverrides *cli.Options
	// instanceStates 保存实例服务模式下每个实例的运行时信息（暂停状态、最后活动时间）。
	instanceStates *instanceStateTable
	// serve 在实例服务模式（ant-chrome serve）下非空，保存实例定义和用户状态。
	serve *serveStore
	// serveServer 是实例服务模式的控制接口。
	serveServer *http.Server

	forceQuit                   bool
	quitMode                    quitMode
	quitMu                      sync.RWMutex
	runtimeMu                   sync.RWMutex
	runtimeStopped              bool
	backgroundTaskCtx           context.Context
	backgroundTaskCancel        context.CancelFunc
	startupReady                atomic.Bool
	backgroundTasks             sync.WaitGroup
	backgroundTasksBlocked      bool
	maintenanceMu               sync.Mutex
	bridgeMu                    sync.Mutex
	proxyVirtualGroupMu         sync.Mutex
	proxyVirtualGroupCursor     map[string]int
	proxyVirtualGroupLocks      map[string]*sync.Mutex
	virtualGroupSnapshot        virtualGroupSnapshotCache
	virtualGroupMemberStateGate virtualGroupMemberStateGateCache
	proxyFailoverMu             sync.Mutex
	proxySourceIgnoredMu        sync.Mutex
	// proxySourceRefreshMu 串行化订阅刷新的"读池 → 合并 → 全量保存"过程。
	// 前端手动刷新、前端自动刷新与后端调度器可能同时触发，非原子会导致后保存者覆盖先保存者的结果。
	proxySourceRefreshMu sync.Mutex
	proxyFailoverLastAt  map[string]time.Time
	proxyFailoverCount   map[string]int
	// instanceGate 实例并发启动闸门（安全控制），见 app_instance_launch_gate.go。
	instanceGate           *instanceLaunchGate
	instanceGateOnce       sync.Once
	profileBridgeRefs      map[string]profileProxyBridgeRef
	deferredStartTargetsMu sync.Mutex
	deferredStartTargets   map[string]deferredStartTargetsPlan
	automationTargetMu     sync.Mutex
	automationTargetCursor map[string]string
	profileWindowMarkersMu sync.Mutex
	profileWindowMarkers   map[string]*profileWindowMarker
	browserProcessMonitors map[string]*browserProcessMonitor
	// failedBrowserMonitors 保存最近一次启动失败的浏览器的进程记录，供实例服务模式的日志接口读取错误输出。
	failedBrowserMonitors         map[string]*browserProcessMonitor
	backupLocalConfigPathOverride string
	stopServicesOnce              sync.Once
	finalizeOnce                  sync.Once
}

// NewApp 创建新的应用实例
func NewApp(appRoot string, appVersion ...string) *App {
	version := ""
	if len(appVersion) > 0 {
		version = strings.TrimSpace(appVersion[0])
	}
	return &App{
		appRoot:                 strings.TrimSpace(appRoot),
		version:                 version,
		profileBridgeRefs:       make(map[string]profileProxyBridgeRef),
		proxyVirtualGroupCursor: make(map[string]int),
		proxyVirtualGroupLocks:  make(map[string]*sync.Mutex),
		proxyFailoverLastAt:     make(map[string]time.Time),
		proxyFailoverCount:      make(map[string]int),
		deferredStartTargets:    make(map[string]deferredStartTargetsPlan),
		automationTargetCursor:  make(map[string]string),
		profileWindowMarkers:    make(map[string]*profileWindowMarker),
		browserProcessMonitors:  make(map[string]*browserProcessMonitor),
		instanceStates:          newInstanceStateTable(),
	}
}

func (a *App) appName() string {
	if a.config != nil {
		if name := strings.TrimSpace(a.config.App.Name); name != "" {
			return name
		}
	}
	return "Ant Browser"
}

func (a *App) appVersion() string {
	version := strings.TrimSpace(a.version)
	if version == "" {
		return "unknown"
	}
	return version
}
