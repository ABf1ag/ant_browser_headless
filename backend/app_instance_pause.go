package backend

import (
	"ant-chrome/backend/internal/logger"
	"errors"
	"time"
)

// errInstanceProcessControlUnsupported 表示当前系统不支持对实例进程做暂停/恢复。
var errInstanceProcessControlUnsupported = errors.New("当前系统不支持暂停或恢复实例")

// instanceStatePaused 报告实例当前是否处于暂停状态。
func (a *App) instanceStatePaused(profileID string) bool {
	state := a.instanceStates.get(profileID)
	return state != nil && state.Paused
}

// instanceResumeGrace 是实例恢复后进程监控不判定其退出的时间。
const instanceResumeGrace = 15 * time.Second

// instanceStateResuming 报告实例是否刚恢复、仍处于宽限期内。
func (a *App) instanceStateResuming(profileID string) bool {
	state := a.instanceStates.get(profileID)
	return state != nil && !state.Paused && !state.ResumedAt.IsZero() && time.Since(state.ResumedAt) < instanceResumeGrace
}

// instanceGracefulStopTimeout 是停止实例时等待浏览器自行退出的时间，超时后强制结束。
const instanceGracefulStopTimeout = 5 * time.Second

// InstanceProcessState 报告实例的进程状态，供控制接口展示。
func (a *App) InstanceProcessState(profileID string) (running bool, paused bool, pid int) {
	if a == nil || a.browserMgr == nil {
		return false, false, 0
	}
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()
	profile := a.browserMgr.Profiles[profileID]
	if profile == nil {
		return false, false, 0
	}
	state := a.instanceStates.get(profileID)
	return profile.Running, state != nil && state.Paused, profile.Pid
}

// BrowserInstancePause 冻结实例的整棵进程树（SIGSTOP）。暂停的实例保留内存中的状态，
// 但不占用 CPU；代理连接可能被对端超时，恢复后可能需要刷新页面。
// 已经暂停或没有运行时重复调用没有副作用。
func (a *App) BrowserInstancePause(profileID string) error {
	if a == nil || a.browserMgr == nil {
		return errBrowserStartRuntimeStopped
	}
	log := logger.New("Browser")
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()

	profile, exists := a.browserMgr.Profiles[profileID]
	if !exists || profile == nil {
		return errInstanceNotFound
	}
	if state := a.instanceStates.get(profileID); state != nil && state.Paused {
		return nil
	}
	if !profile.Running {
		return errInstanceNotRunning
	}
	// 进程可能以进程组组长启动（启动器退出后只剩浏览器的子进程），也可能按旧方式启动。
	// 有进程句柄时按它的 pid 发信号；没有句柄时（启动器已退出，实例改为按调试端口监控）
	// 使用登记的 pid。两者都没有说明实例没有可暂停的进程。
	pid := 0
	if cmd := a.browserMgr.BrowserProcesses[profileID]; cmd != nil && cmd.Process != nil {
		pid = cmd.Process.Pid
	} else if profile.Pid > 0 {
		pid = profile.Pid
	}
	if pid <= 0 {
		return errInstanceNotRunning
	}
	// 先登记暂停状态，再冻结进程：进程监控一旦看到暂停标记就不再用调试端口判断实例是否退出，
	// 否则进程已冻结而状态尚未登记的瞬间，监控可能把连不上调试端口误判为实例退出。
	a.instanceStates.setPaused(profileID, true, time.Now(), pid)
	if err := pauseProcessGroupPID(pid); err != nil {
		a.instanceStates.setPaused(profileID, false, time.Now(), 0)
		return err
	}
	log.Info("实例已暂停",
		logger.F("profile_id", profileID),
		logger.F("pid", pid),
	)
	return nil
}

// BrowserInstanceResume 解除实例的暂停（SIGCONT）。没有暂停的实例不做任何事。
func (a *App) BrowserInstanceResume(profileID string) error {
	if a == nil || a.browserMgr == nil {
		return errBrowserStartRuntimeStopped
	}
	log := logger.New("Browser")
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()

	profile, exists := a.browserMgr.Profiles[profileID]
	if !exists || profile == nil {
		return errInstanceNotFound
	}
	state := a.instanceStates.get(profileID)
	if state == nil || !state.Paused {
		return nil
	}
	cmd := a.browserMgr.BrowserProcesses[profileID]
	if cmd == nil || cmd.Process == nil {
		// 进程句柄已经不在了（启动器退出后实例改为按调试端口监控），按暂停时记录的 pid 恢复。
		if state.PausedPID <= 0 {
			a.instanceStates.setPaused(profileID, false, time.Now(), 0)
			return nil
		}
		if err := resumeProcessGroupPID(state.PausedPID); err != nil {
			return err
		}
		a.instanceStates.setPaused(profileID, false, time.Now(), 0)
		log.Info("实例已恢复",
			logger.F("profile_id", profileID),
			logger.F("pid", state.PausedPID),
		)
		return nil
	}
	if err := resumeProcessGroup(cmd); err != nil {
		return err
	}
	a.instanceStates.setPaused(profileID, false, time.Now(), 0)
	log.Info("实例已恢复",
		logger.F("profile_id", profileID),
		logger.F("pid", profile.Pid),
	)
	return nil
}

// BrowserInstanceStopGraceful 停止实例：先解除暂停，再请求浏览器正常退出（SIGTERM），
// 超时后强制结束整棵进程树。停止不会删除实例定义和用户数据目录。
func (a *App) BrowserInstanceStopGraceful(profileID string) error {
	if a == nil || a.browserMgr == nil {
		return errBrowserStartRuntimeStopped
	}
	log := logger.New("Browser")

	a.browserMgr.Mutex.Lock()
	profile, exists := a.browserMgr.Profiles[profileID]
	if !exists || profile == nil {
		a.browserMgr.Mutex.Unlock()
		return errInstanceNotFound
	}
	// 暂停中的实例必须先恢复，否则它无法响应正常退出的请求。
	if state := a.instanceStates.get(profileID); state != nil && state.Paused {
		if cmd := a.browserMgr.BrowserProcesses[profileID]; cmd != nil && cmd.Process != nil {
			_ = resumeProcessGroup(cmd)
		} else if state.PausedPID > 0 {
			_ = resumeProcessGroupPID(state.PausedPID)
		}
		a.instanceStates.setPaused(profileID, false, time.Now(), 0)
		log.Info("停止前先恢复已暂停的实例", logger.F("profile_id", profileID))
	}
	a.browserMgr.Mutex.Unlock()

	// 先尝试通过调试接口让浏览器自行关闭，登录状态得以完整写盘。
	if profile.DebugPort > 0 {
		_ = tryCloseBrowserViaCDP(profile.DebugPort, 5*time.Second)
	}

	a.browserMgr.Mutex.Lock()
	profile, exists = a.browserMgr.Profiles[profileID]
	if !exists || profile == nil {
		a.browserMgr.Mutex.Unlock()
		return errInstanceNotFound
	}
	cmd := a.browserMgr.BrowserProcesses[profileID]
	if cmd != nil && cmd.Process != nil {
		if err := stopProcessGroupGracefully(cmd, instanceGracefulStopTimeout); err != nil {
			log.Warn("结束实例进程组失败，改为结束主进程", logger.F("profile_id", profileID), logger.F("error", err.Error()))
		}
		if isProcessRunning(cmd.Process.Pid) {
			_ = a.stopProcessCmd(cmd)
		}
	} else if profile.Pid > 0 {
		// 启动器已经退出，实例改为按调试端口监控：按登记的 pid 结束整个进程组。
		_ = stopProcessGroupPIDGracefully(profile.Pid, instanceGracefulStopTimeout)
	}
	a.markProfileStoppedLocked(profileID, profile)
	a.instanceStates.remove(profileID)
	a.browserMgr.Mutex.Unlock()

	log.Info("实例停止", logger.F("profile_id", profileID))
	return nil
}

// errInstanceNotFound 表示实例 id 对应的定义不存在。
var errInstanceNotFound = errors.New("实例不存在")

// errInstanceNotRunning 表示实例没有在运行。
var errInstanceNotRunning = errors.New("实例未运行")

// resumePausedInstanceLocked 解除实例的暂停状态（调用方需持有 browserMgr.Mutex）。
// 关闭进程时使用：暂停中的实例必须先恢复才能正常结束。
func (a *App) resumePausedInstanceLocked(profileID string) {
	if a.instanceStates == nil {
		return
	}
	state := a.instanceStates.get(profileID)
	if state == nil || !state.Paused {
		return
	}
	if cmd := a.browserMgr.BrowserProcesses[profileID]; cmd != nil && cmd.Process != nil {
		_ = resumeProcessGroup(cmd)
	} else if state.PausedPID > 0 {
		_ = resumeProcessGroupPID(state.PausedPID)
	}
	a.instanceStates.setPaused(profileID, false, time.Now(), 0)
}
