package backend

import (
	"ant-chrome/backend/internal/instance"
	"ant-chrome/backend/internal/logger"
	"errors"
	"fmt"
	"sort"
	"time"
)

// errServeQuotaExceeded 表示运行数量已达到上限。
var errServeQuotaExceeded = errors.New("运行实例数量已达到上限")

// offlineIdleTimeout 是用户下线后其实例的闲置时限。
// 用户下线可能只是断网，所以不立即停止实例，而是让闲置机制更快地回收它们。
const offlineIdleTimeout = 5 * time.Minute

// ServeQuotas 是实例服务模式的运行数量上限。
type ServeQuotas struct {
	// MaxRunning 是全部用户合计可以同时运行的实例数；0 表示不限制。
	MaxRunning int
	// MaxRunningPerUser 是每个用户可以同时运行的实例数；0 表示不限制。
	MaxRunningPerUser int
}

// serveQuotas 返回当前生效的上限：全局配置 serve 段的 max_running / max_running_per_user。
func (a *App) serveQuotas() ServeQuotas {
	quotas := ServeQuotas{}
	if a.config != nil {
		quotas.MaxRunning = a.config.Serve.MaxRunning
		quotas.MaxRunningPerUser = a.config.Serve.MaxRunningPerUser
	}
	return quotas
}

// checkServeQuota 检查再启动一个实例是否超出上限。
func (a *App) checkServeQuota(owner string) error {
	quotas := a.serveQuotas()
	// 先取出"配置 id → 所属用户"的对应关系，再获取浏览器管理器的锁：
	// 定义表的锁必须先于管理器的锁，反过来会在与其他路径并发时互相等待。
	owners := make(map[string]string)
	for _, definition := range a.serveDefinitions() {
		owners[definition.ProfileID] = definition.Owner
	}
	total, mine := 0, 0
	a.browserMgr.Mutex.Lock()
	for _, profile := range a.browserMgr.Profiles {
		if profile == nil || !profile.Running {
			continue
		}
		total++
		if owners[profile.ProfileId] == owner {
			mine++
		}
	}
	a.browserMgr.Mutex.Unlock()
	if quotas.MaxRunning > 0 && total >= quotas.MaxRunning {
		return fmt.Errorf("%w（全局上限 %d）", errServeQuotaExceeded, quotas.MaxRunning)
	}
	if quotas.MaxRunningPerUser > 0 && mine >= quotas.MaxRunningPerUser {
		return fmt.Errorf("%w（用户 %s 的上限 %d）", errServeQuotaExceeded, owner, quotas.MaxRunningPerUser)
	}
	return nil
}

// serveUserEvent 处理用户上线、下线事件。
//
// 上线：把该用户尚未启动、且 warmupOnOnline 为 true 的实例依次启动（每个之间稍作间隔），
// 并把该用户的全部实例记为有活动。预热在后台进行，接口立即返回。
//
// 下线：不立即停止实例，只是把该用户的闲置时限临时缩短，由闲置回收在它们空闲一段时间后暂停。
func (a *App) serveUserEvent(owner string, online bool) error {
	if a.serve == nil {
		return errServeNotReady
	}
	if err := instance.ValidateOwner(owner); err != nil {
		return err
	}
	log := logger.New("Serve")
	a.serve.userMu.Lock()
	if online {
		a.serve.onlineUsers[owner] = true
		delete(a.serve.offlineSince, owner)
	} else {
		delete(a.serve.onlineUsers, owner)
		a.serve.offlineSince[owner] = time.Now()
	}
	a.serve.userMu.Unlock()

	if !online {
		log.Info("用户下线，其实例的闲置时限已缩短", logger.F("owner", owner))
		return nil
	}
	ids := make([]string, 0)
	for _, definition := range a.serveDefinitions() {
		if definition.Owner != owner || !definition.WarmupEnabled() {
			continue
		}
		a.instanceStates.touch(definition.ProfileID, time.Now())
		if running, _, _ := a.InstanceProcessState(definition.ProfileID); !running {
			ids = append(ids, definition.ID)
		}
	}
	sort.Strings(ids)
	log.Info("用户上线", logger.F("owner", owner), logger.F("warmup", len(ids)))
	if len(ids) == 0 {
		return nil
	}
	go func() {
		for _, id := range ids {
			if err := a.serveInstanceStartAction(id, nil); err != nil {
				log.Warn("上线预热启动实例失败", logger.F("id", id), logger.F("error", err.Error()))
			}
			time.Sleep(instance.StartInterval)
		}
	}()
	return nil
}
