package backend

import (
	"ant-chrome/backend/internal/instance"
	"errors"
	"fmt"
	"os"
	"strings"
)

// errInstanceAlreadyExists 表示相同 id 的实例已经存在。
var errInstanceAlreadyExists = errors.New("实例已存在")

// serveInstanceCreate 创建实例：校验定义、写入 YAML 文件，再加入定义表。创建不会启动实例。
func (a *App) serveInstanceCreate(body instance.Instance) error {
	if a.serve == nil {
		return errServeNotReady
	}
	a.serve.serveMu.Lock()
	defer a.serve.serveMu.Unlock()

	definition, err := body.Normalize()
	if err != nil {
		return err
	}
	definition.ProfileID = instance.ProfileIDFor(definition.ID)
	if _, exists := a.serve.definitions[definition.ID]; exists {
		return errInstanceAlreadyExists
	}
	dataRoot := a.resolveAppPath(a.userDataRoot())
	// 新实例的数据目录和指纹种子不能与已有实例相同，否则两个实例会共用登录状态或指纹。
	// 把新定义排在最后：它与任何已有实例冲突时，被拒绝的都是新定义。
	others := make([]instance.Instance, 0, len(a.serve.definitions)+1)
	for _, existing := range a.serve.definitions {
		others = append(others, existing)
	}
	others = append(others, definition)
	kept, _ := instance.ResolveConflicts(others, dataRoot, a.config.Browser.DefaultFingerprintArgs)
	if len(kept) != len(others) {
		return instance.ErrConflict
	}
	path, err := a.serve.loader.Write(definition)
	if err != nil {
		return err
	}
	definition.SourcePath = path
	a.addServeDefinition(definition)
	return nil
}

// serveInstanceUpdate 更新实例定义并写回文件。实例正在运行时新定义在下次启动时生效。
func (a *App) serveInstanceUpdate(body instance.Instance) error {
	if a.serve == nil {
		return errServeNotReady
	}
	a.serve.serveMu.Lock()
	defer a.serve.serveMu.Unlock()

	current, ok := a.serve.definitions[body.ID]
	if !ok {
		return errInstanceNotFound
	}
	if strings.TrimSpace(body.Owner) == "" {
		body.Owner = current.Owner
	}
	definition, err := body.Normalize()
	if err != nil {
		return err
	}
	definition.ProfileID = instance.ProfileIDFor(definition.ID)
	// 数据目录和指纹种子不能与其他实例相同；把更新后的定义排在最后，冲突时被拒绝的是它。
	others := make([]instance.Instance, 0, len(a.serve.definitions))
	for id, existing := range a.serve.definitions {
		if id != definition.ID {
			others = append(others, existing)
		}
	}
	others = append(others, definition)
	kept, _ := instance.ResolveConflicts(others, a.resolveAppPath(a.userDataRoot()), a.config.Browser.DefaultFingerprintArgs)
	if len(kept) != len(others) {
		return instance.ErrConflict
	}
	definition.SourcePath = current.SourcePath
	path, err := a.serve.loader.Write(definition)
	if err != nil {
		return err
	}
	definition.SourcePath = path
	a.setServeDefinition(definition)
	return nil
}

// serveInstanceDelete 停止实例并删除定义文件。purge 为 true 时连同用户数据目录一起删除。
func (a *App) serveInstanceDelete(id string, purge bool) error {
	if a.serve == nil {
		return errServeNotReady
	}
	if _, ok := a.serveDefinition(id); !ok {
		return errInstanceNotFound
	}
	if err := a.serveInstanceStop(id); err != nil {
		return err
	}
	a.serve.serveMu.Lock()
	defer a.serve.serveMu.Unlock()
	current, ok := a.serve.definitions[id]
	if !ok {
		return errInstanceNotFound
	}
	if err := a.serve.loader.Delete(current.SourcePath); err != nil {
		return err
	}
	delete(a.serve.definitions, id)
	profileID := current.ProfileID
	a.browserMgr.Mutex.Lock()
	// 只移除本服务登记的配置；上次运行遗留的运行时信息随配置一起丢弃。
	delete(a.browserMgr.Profiles, profileID)
	delete(a.failedBrowserMonitors, profileID)
	a.browserMgr.Mutex.Unlock()
	if purge {
		if err := os.RemoveAll(a.resolveUserDataDirFor(current)); err != nil {
			return fmt.Errorf("删除用户数据目录失败: %w", err)
		}
	}
	return nil
}

// addServeDefinition 把定义加入定义表和浏览器管理器（调用方需持有 serve.serveMu）。
func (a *App) addServeDefinition(definition instance.Instance) {
	a.serve.definitions[definition.ID] = definition
	a.browserMgr.Mutex.Lock()
	a.browserMgr.Profiles[definition.ProfileID] = definition.ToProfile(a.config)
	a.browserMgr.Mutex.Unlock()
}

// serveDefinition 返回实例当前的定义；实例不存在时返回 false。
func (a *App) serveDefinition(id string) (instance.Instance, bool) {
	a.serve.serveMu.Lock()
	definition, ok := a.serve.definitions[id]
	a.serve.serveMu.Unlock()
	return definition, ok
}

// serveDefinitions 返回全部定义的副本，用于扫描和统计。
func (a *App) serveDefinitions() []instance.Instance {
	a.serve.serveMu.Lock()
	defer a.serve.serveMu.Unlock()
	return a.serveDefinitionsLocked()
}

// serveDefinitionsLocked 返回全部定义的副本（调用方需持有 serve.serveMu）。
func (a *App) serveDefinitionsLocked() []instance.Instance {
	definitions := make([]instance.Instance, 0, len(a.serve.definitions))
	for _, definition := range a.serve.definitions {
		definitions = append(definitions, definition)
	}
	return definitions
}

// setServeDefinition 替换实例的定义并刷新浏览器管理器中的配置（调用方需持有 serve.serveMu）。
// 实例正在运行时，新的启动参数在下次启动时生效。
func (a *App) setServeDefinition(definition instance.Instance) {
	a.serve.definitions[definition.ID] = definition
	a.browserMgr.Mutex.Lock()
	a.browserMgr.Profiles[definition.ProfileID] = definition.ToProfile(a.config)
	a.browserMgr.Mutex.Unlock()
}

// resolveUserDataDirFor 返回实例实际使用的用户数据目录。
func (a *App) resolveUserDataDirFor(definition instance.Instance) string {
	return definition.ResolvedUserDataDir(a.resolveAppPath(a.userDataRoot()))
}

// serveInstanceStderr 返回实例最近的浏览器错误输出，没有可用的输出时返回空串。
// 优先返回最近一次启动失败时保存的输出；实例已停止且进程记录仍在时，返回它退出前的输出。
// 实例仍在运行时没有可用的输出：进程监控要等进程退出后才能给出完整的错误输出，直接读取会一直阻塞。
func (a *App) serveInstanceStderr(id string) string {
	definition, ok := a.serveDefinition(id)
	if !ok {
		return ""
	}
	a.browserMgr.Mutex.Lock()
	monitor := a.failedBrowserMonitors[definition.ProfileID]
	if monitor == nil {
		monitor = a.browserProcessMonitors[definition.ProfileID]
	}
	a.browserMgr.Mutex.Unlock()
	if monitor == nil || !monitor.HasExited() {
		return ""
	}
	return monitor.Result().StderrTail
}

// retainFailedBrowserStderr 保存最近一次启动失败的浏览器的进程记录，供日志接口读取错误输出。
func (a *App) retainFailedBrowserStderr(profileID string) {
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()
	a.retainFailedBrowserStderrUnlocked(profileID, a.browserProcessMonitors[profileID])
}

// retainFailedBrowserStderrUnlocked 保存指定进程记录（调用方需持有 browserMgr.Mutex）。
func (a *App) retainFailedBrowserStderrUnlocked(profileID string, monitor *browserProcessMonitor) {
	if monitor == nil {
		return
	}
	if a.failedBrowserMonitors == nil {
		a.failedBrowserMonitors = make(map[string]*browserProcessMonitor)
	}
	a.failedBrowserMonitors[profileID] = monitor
}

// discardFailedBrowserStderr 清除保存的启动失败记录。实例成功启动或被删除时调用。
func (a *App) discardFailedBrowserStderr(profileID string) {
	a.browserMgr.Mutex.Lock()
	delete(a.failedBrowserMonitors, profileID)
	a.browserMgr.Mutex.Unlock()
}

// serveInstanceLogFile 目前没有单独的实例日志文件，返回空串。
func (a *App) serveInstanceLogFile(id string) string {
	_ = id
	return ""
}
