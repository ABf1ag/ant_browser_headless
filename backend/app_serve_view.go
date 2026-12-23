package backend

import (
	"sort"
	"time"
)

// serveInstanceIDs 返回全部实例 id，按字母顺序排列。
func (a *App) serveInstanceIDs() []string {
	ids := make([]string, 0)
	for _, definition := range a.serveDefinitions() {
		ids = append(ids, definition.ID)
	}
	sort.Strings(ids)
	return ids
}

// serveInstanceView 返回实例在控制接口中的展示形式：定义、运行状态和活动时间。
// 实例不存在时返回 nil。
func (a *App) serveInstanceView(id string) map[string]interface{} {
	if a.serve == nil {
		return nil
	}
	definition, ok := a.serveDefinition(id)
	if !ok {
		return nil
	}
	running, paused, pid := a.InstanceProcessState(definition.ProfileID)
	debugPort := 0
	debugReady := false
	lastError := ""
	launchArgs := []string{}
	if profile := a.browserProfileSnapshot(definition.ProfileID); profile != nil {
		debugPort = profile.DebugPort
		debugReady = profile.DebugReady
		lastError = profile.LastError
		launchArgs = profile.LastLaunchArgs
	}
	var lastActivity, pausedAt interface{}
	if state := a.instanceStates.get(definition.ProfileID); state != nil {
		if !state.LastActivityAt.IsZero() {
			lastActivity = state.LastActivityAt.Format(time.RFC3339)
		}
		if state.Paused {
			pausedAt = state.PausedAt.Format(time.RFC3339)
		}
	}
	view := map[string]interface{}{
		"id":              definition.ID,
		"owner":           definition.Owner,
		"profileId":       definition.ProfileID,
		"profileName":     definition.ProfileName,
		"coreId":          definition.CoreID,
		"userDataDir":     definition.UserDataDir,
		"proxyConfig":     definition.ProxyConfig,
		"cdp":             definition.CDPEnabled(),
		"cdpPort":         definition.CDPPort,
		"headless":        definition.Headless,
		"autostart":       definition.Autostart,
		"warmupOnOnline":  definition.WarmupEnabled(),
		"idleTimeout":     definition.IdleTimeout,
		"stopTimeout":     definition.StopTimeout,
		"fingerprintArgs": definition.FingerprintArgs,
		"launchArgs":      launchArgs,
		"startUrls":       definition.StartURLs,
		"tags":            definition.Tags,
		"running":         running,
		"paused":          paused,
		"pid":             pid,
		"debugPort":       debugPort,
		"debugReady":      debugReady,
		"lastError":       lastError,
		"lastActivityAt":  lastActivity,
		"pausedAt":        pausedAt,
		"status":          serveInstanceStatus(running, paused),
	}
	return view
}

// serveInstanceStatus 把运行状态写成 stopped / running / paused 之一。
func serveInstanceStatus(running, paused bool) string {
	switch {
	case !running:
		return "stopped"
	case paused:
		return "paused"
	default:
		return "running"
	}
}

// serveInstanceList 返回实例列表；owner 非空时只返回属于该用户的实例。
func (a *App) serveInstanceList(owner string) []map[string]interface{} {
	list := []map[string]interface{}{}
	for _, id := range a.serveInstanceIDs() {
		view := a.serveInstanceView(id)
		if view == nil {
			continue
		}
		if owner != "" && view["owner"] != owner {
			continue
		}
		list = append(list, view)
	}
	return list
}

// browserProfileSnapshot 返回实例配置的副本；实例不存在时返回 nil。
func (a *App) browserProfileSnapshot(profileID string) *BrowserProfile {
	if a.browserMgr == nil {
		return nil
	}
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()
	return copyBrowserProfileSnapshot(a.browserMgr.Profiles[profileID])
}

// serveStartedAt 返回实例服务的启动时刻。
func (a *App) serveStartedAt() string {
	if a.serve == nil || a.serve.startedAt.IsZero() {
		return ""
	}
	return a.serve.startedAt.Format(time.RFC3339)
}
