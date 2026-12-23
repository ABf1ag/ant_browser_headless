package backend

import (
	"ant-chrome/backend/internal/logger"
	"context"
	"os/exec"
	goruntime "runtime"
	"strings"
	"time"
)

func (a *App) shutdown(ctx context.Context) {
	log := logger.New("App")
	a.stopRuntimeEvents()
	a.stopBackupScheduler()
	a.stopProxySourceRefreshScheduler()
	if a.shouldStopRuntimeServicesOnShutdown() {
		log.Info("应用正在关闭...")
		a.stopRuntimeServices()
	} else {
		log.Info("应用正在关闭（保留当前已打开的浏览器实例）...")
		a.stopAppOnlyRuntimeServices()
	}
	a.finalizeShutdown()
}

func (a *App) GetInterceptor() *logger.MethodInterceptor {
	return a.interceptor
}

// ForceQuit 设置强制退出标志并调用 runtime.Quit
func (a *App) ForceQuit() {
	a.setQuitMode(quitModeFull)
	a.stopRuntimeEvents()
	a.stopRuntimeServices()
	a.runtimeQuit()
}

// QuitAppOnly 仅退出应用本身，保留当前已打开的浏览器实例。
func (a *App) QuitAppOnly() {
	a.setQuitMode(quitModeAppOnly)
	a.stopRuntimeEvents()
	a.runtimeQuit()
}

func Start(a *App, ctx context.Context) {
	a.startup(ctx)
}

func Stop(a *App, ctx context.Context) {
	a.shutdown(ctx)
}

// QuitHeadless 在无头模式下执行完整关闭并返回：连同已打开的浏览器实例、代理内核、
// 本地接口服务、数据库一起停止（等价于 GUI 托盘的"退出"）。幂等，可安全重复调用。
func (a *App) QuitHeadless() {
	if a == nil {
		return
	}
	logger.New("App").Info("无头进程正在关闭...")
	// ForceQuit 会设置完整退出模式并停止全部运行时服务；无头模式下它最后的
	// runtimeQuit 只会关闭 headlessQuit，不会重复触发关闭流程。
	a.ForceQuit()
	// GUI 模式下由 Wails 的 OnShutdown 收尾；无头模式没有这一步，在这里补上。
	a.finalizeShutdown()
}

func platformSupportsTrayCloseFlow() bool {
	return platformSupportsTrayCloseFlowForOS(goruntime.GOOS)
}

func platformSupportsTrayCloseFlowForOS(goos string) bool {
	return strings.EqualFold(strings.TrimSpace(goos), "windows")
}

func (a *App) setQuitMode(mode quitMode) {
	a.quitMu.Lock()
	defer a.quitMu.Unlock()
	a.forceQuit = true
	a.quitMode = mode
}

func (a *App) isQuitRequested() bool {
	a.quitMu.RLock()
	defer a.quitMu.RUnlock()
	return a.forceQuit
}

func (a *App) shouldStopRuntimeServicesOnShutdown() bool {
	a.quitMu.RLock()
	defer a.quitMu.RUnlock()
	return a.quitMode != quitModeAppOnly
}

func ShouldBlockClose(a *App, ctx context.Context) bool {
	if a.isQuitRequested() {
		return false
	}
	if !platformSupportsTrayCloseFlow() {
		return false
	}
	a.emitRuntimeEventWithContext(ctx, "app:request-close")
	return true
}

func (a *App) stopRuntimeServices() {
	a.stopRuntimeEvents()
	a.waitBackgroundTasks()
	a.stopServicesOnce.Do(func() {
		if a.automationMgr != nil {
			a.automationMgr.StopAllTasks()
		}
		if a.speedScheduler != nil {
			a.speedScheduler.Stop()
			a.speedScheduler = nil
		}
		// 实例服务模式：先恢复暂停中的实例，再让浏览器正常退出；停不下来时由后面的通用清理强制结束。
		a.stopServeInstances()
		a.stopTrackedBrowserProcesses()
		if a.xrayMgr != nil {
			a.xrayMgr.StopAll()
		}
		a.clearProfileProxyBridges()
		if a.clashMgr != nil {
			a.clashMgr.StopAll()
		}
		if a.singboxMgr != nil {
			a.singboxMgr.StopAll()
		}
	})
}

func (a *App) stopAppOnlyRuntimeServices() {
	a.stopRuntimeEvents()
	a.waitBackgroundTasks()
	if a.automationMgr != nil {
		a.automationMgr.StopAllTasks()
	}
	if a.speedScheduler != nil {
		a.speedScheduler.Stop()
		a.speedScheduler = nil
	}
}

func (a *App) stopTrackedBrowserProcesses() {
	if a.browserMgr == nil {
		return
	}

	a.browserMgr.Mutex.Lock()
	cmds := make([]*exec.Cmd, 0, len(a.browserMgr.BrowserProcesses))
	for _, cmd := range a.browserMgr.BrowserProcesses {
		cmds = append(cmds, cmd)
	}
	a.browserMgr.Mutex.Unlock()

	for _, cmd := range cmds {
		_ = a.stopProcessCmd(cmd)
	}

	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()

	for profileID, profile := range a.browserMgr.Profiles {
		if profile == nil {
			continue
		}
		if profile.Running || a.browserMgr.BrowserProcesses[profileID] != nil {
			a.markProfileStoppedLocked(profileID, profile)
		}
	}
	a.browserMgr.BrowserProcesses = make(map[string]*exec.Cmd)
}

func (a *App) finalizeShutdown() {
	a.finalizeOnce.Do(func() {
		if a.serveServer != nil {
			// 控制接口先停止监听，避免关闭过程中还有新的启动请求进来。
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = a.serveServer.Shutdown(ctx)
			cancel()
			a.serveServer = nil
		}
		if a.launchServer != nil {
			_ = a.launchServer.Stop()
		}
		if a.db != nil {
			_ = a.db.Close()
		}
		_ = logger.Close()
	})
}
