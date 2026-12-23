package backend

import (
	"ant-chrome/backend/internal/instance"
	"ant-chrome/backend/internal/logger"
	"context"
	"time"
)

// serveIdleInterval 是闲置回收扫描的时间间隔。
const serveIdleInterval = 30 * time.Second

// runServeIdleLoop 周期性扫描实例，回收长时间没有活动的实例：
// 运行中的实例闲置超过 idleTimeout 时先暂停（保留内存中的状态，不占 CPU）；
// 已暂停的实例超过 stopTimeout 时再停止（释放内存）。
func (a *App) runServeIdleLoop(ctx context.Context) {
	log := logger.New("Serve")
	ticker := time.NewTicker(serveIdleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.serveIdlePass(time.Now(), log)
		}
	}
}

// serveIdlePass 执行一次闲置回收扫描。now 是本次扫描的时刻（便于测试）。
func (a *App) serveIdlePass(now time.Time, log *logger.Logger) {
	if a.serve == nil {
		return
	}
	type target struct {
		id         string
		profileID  string
		definition instance.Instance
		paused     bool
	}
	var targets []target
	// 先取出定义副本，再获取浏览器管理器的锁：定义表的锁必须先于管理器的锁（与其他路径的顺序一致）。
	definitions := a.serveDefinitions()
	a.browserMgr.Mutex.Lock()
	for _, definition := range definitions {
		profile := a.browserMgr.Profiles[definition.ProfileID]
		if profile == nil || !profile.Running {
			continue
		}
		runtimeState := a.instanceStates.get(definition.ProfileID)
		if runtimeState == nil {
			continue
		}
		targets = append(targets, target{id: definition.ID, profileID: definition.ProfileID, definition: definition, paused: runtimeState.Paused})
	}
	a.browserMgr.Mutex.Unlock()

	for _, item := range targets {
		state := a.instanceStates.get(item.profileID)
		if state == nil {
			continue
		}
		if !item.paused {
			idleTimeout := item.definition.IdleTimeoutValue(instance.DefaultIdleTimeout)
			if a.serveUserOffline(item.definition.Owner) {
				idleTimeout = offlineIdleTimeout
			}
			if idleTimeout <= 0 || now.Sub(state.LastActivityAt) <= idleTimeout {
				continue
			}
			if err := a.BrowserInstancePause(item.profileID); err != nil {
				log.Warn("闲置暂停实例失败", logger.F("id", item.id), logger.F("error", err.Error()))
				continue
			}
			log.Info("实例长时间没有活动，已暂停", logger.F("id", item.id), logger.F("idle", now.Sub(state.LastActivityAt).Round(time.Second).String()))
			continue
		}
		stopTimeout := item.definition.StopTimeoutValue(instance.DefaultStopTimeout)
		if stopTimeout <= 0 || state.PausedAt.IsZero() || now.Sub(state.PausedAt) <= stopTimeout {
			continue
		}
		if err := a.BrowserInstanceStopGraceful(item.profileID); err != nil {
			log.Warn("闲置停止实例失败", logger.F("id", item.id), logger.F("error", err.Error()))
			continue
		}
		log.Info("实例暂停时间过长，已停止", logger.F("id", item.id), logger.F("paused_for", now.Sub(state.PausedAt).Round(time.Second).String()))
	}
}

// serveUserOffline 报告用户是否处于下线状态（调用了下线接口且尚未重新上线）。
func (a *App) serveUserOffline(owner string) bool {
	a.serve.userMu.Lock()
	defer a.serve.userMu.Unlock()
	_, offline := a.serve.offlineSince[owner]
	return offline
}
