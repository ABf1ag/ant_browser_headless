package backend

import (
	"ant-chrome/backend/internal/instance"
	"fmt"
)

// serveInstanceStartAction 启动实例。已达到运行数量上限时拒绝启动。
func (a *App) serveInstanceStartAction(id string, params *InstanceStartParams) error {
	if a.serve == nil {
		return errServeNotReady
	}
	definition, ok := a.serveDefinition(id)
	if !ok {
		return errInstanceNotFound
	}
	if running, _, _ := a.InstanceProcessState(definition.ProfileID); running {
		return nil
	}
	if err := a.checkServeQuota(definition.Owner); err != nil {
		return err
	}
	_, err := a.serveInstanceStart(id, params)
	return err
}

// serveInstanceStop 停止实例。实例没有在运行时也算成功（重复停止是安全的）。
func (a *App) serveInstanceStop(id string) error {
	definition, ok := a.serveDefinition(id)
	if !ok {
		return errInstanceNotFound
	}
	if running, _, _ := a.InstanceProcessState(definition.ProfileID); !running {
		return nil
	}
	return a.BrowserInstanceStopGraceful(definition.ProfileID)
}

// serveInstanceStopAction 对应控制接口的 stop 操作。
func (a *App) serveInstanceStopAction(id string) error {
	return a.serveInstanceStop(id)
}

// serveInstanceRestartAction 重启实例，使新的定义生效。
func (a *App) serveInstanceRestartAction(id string, params *InstanceStartParams) error {
	if _, ok := a.serveDefinition(id); !ok {
		return errInstanceNotFound
	}
	if err := a.serveInstanceStop(id); err != nil {
		return err
	}
	_, err := a.serveInstanceStart(id, params)
	return err
}

// serveInstancePauseAction 暂停实例：冻结进程树，不占用 CPU。
func (a *App) serveInstancePauseAction(id string) error {
	return a.serveLifecycle(id, func(definition instance.Instance) error {
		return a.BrowserInstancePause(definition.ProfileID)
	})
}

// serveInstanceResumeAction 恢复已暂停的实例。
func (a *App) serveInstanceResumeAction(id string) error {
	return a.serveLifecycle(id, func(definition instance.Instance) error {
		return a.BrowserInstanceResume(definition.ProfileID)
	})
}

// serveLifecycle 找到实例定义后执行操作；实例不存在时返回统一的错误。
func (a *App) serveLifecycle(id string, action func(definition instance.Instance) error) error {
	if a.serve == nil {
		return errServeNotReady
	}
	definition, ok := a.serveDefinition(id)
	if !ok {
		return errInstanceNotFound
	}
	return action(definition)
}

// serveInstanceReloadAction 重新读取实例的定义文件。restart 为 true 且实例正在运行时，
// 读完后立即重启，让新定义生效；否则新定义在下次启动时生效。
func (a *App) serveInstanceReloadAction(id string, restart bool) error {
	if a.serve == nil {
		return errServeNotReady
	}
	current, ok := a.serveDefinition(id)
	if !ok {
		return errInstanceNotFound
	}
	definition, err := a.serve.loader.ReadFile(current.SourcePath)
	if err != nil {
		return fmt.Errorf("读取实例定义失败: %w", err)
	}
	if definition.ID != id {
		return fmt.Errorf("%w: 文件中的 id %q 与实例 id %q 不一致", instance.ErrInvalid, definition.ID, id)
	}

	a.serve.serveMu.Lock()
	// 其他实例的配置不能与重新读取的定义冲突。把其他实例排在前面、新定义排在最后：
	// ResolveConflicts 保留先出现的定义，这样冲突时被拒绝的一定是新定义。
	others := make([]instance.Instance, 0, len(a.serve.definitions)+1)
	for otherID, existing := range a.serve.definitions {
		if otherID != id {
			others = append(others, existing)
		}
	}
	others = append(others, definition)
	kept, _ := instance.ResolveConflicts(others, a.resolveAppPath(a.userDataRoot()), a.config.Browser.DefaultFingerprintArgs)
	if len(kept) != len(others) {
		a.serve.serveMu.Unlock()
		return fmt.Errorf("%w: 新定义与其他实例冲突，保留原定义", instance.ErrConflict)
	}
	a.setServeDefinition(definition)
	a.serve.serveMu.Unlock()

	if restart {
		if running, _, _ := a.InstanceProcessState(definition.ProfileID); running {
			return a.serveInstanceRestartAction(id, nil)
		}
	}
	return nil
}

// serveInstanceReseedAction 更换实例的指纹种子并重启。新种子写入定义文件，
// 重启后浏览器以新的指纹运行；登录状态保留，但网站可能把实例视为新的设备。
func (a *App) serveInstanceReseedAction(id string) error {
	if a.serve == nil {
		return errServeNotReady
	}
	a.serve.serveMu.Lock()
	current, ok := a.serve.definitions[id]
	if !ok {
		a.serve.serveMu.Unlock()
		return errInstanceNotFound
	}
	seed, err := instance.RandomFingerprintSeed()
	if err != nil {
		a.serve.serveMu.Unlock()
		return err
	}
	updated := current
	updated.FingerprintArgs = instance.ReplaceFingerprintSeed(current.EffectiveFingerprintArgs(a.config.Browser.DefaultFingerprintArgs), seed)
	path, err := a.serve.loader.Write(updated)
	if err != nil {
		a.serve.serveMu.Unlock()
		return err
	}
	updated.SourcePath = path
	a.setServeDefinition(updated)
	a.serve.serveMu.Unlock()
	return a.serveInstanceRestartAction(id, nil)
}
