package backend

import (
	"errors"
	"time"
)

// InstanceStartParams 是控制接口 start 请求体中的参数，只对本次启动生效。
type InstanceStartParams struct {
	LaunchArgs           []string `json:"launchArgs"`
	StartURLs            []string `json:"startUrls"`
	SkipDefaultStartURLs bool     `json:"skipDefaultStartURLs"`
}

var errServeNotReady = errors.New("实例服务尚未就绪")

// serveInstanceStart 按定义启动实例。实例已在运行时不重复启动，并记录一次活动。
// 请求体里给出的启动参数和网址只在本次启动生效；没有给出网址时打开定义里的 startUrls。
func (a *App) serveInstanceStart(id string, params *InstanceStartParams) (*BrowserProfile, error) {
	if a.serve == nil {
		return nil, errServeNotReady
	}
	definition, ok := a.serveDefinition(id)
	if !ok {
		return nil, errInstanceNotFound
	}
	startURLs := append([]string{}, definition.StartURLs...)
	skipDefault := len(startURLs) > 0
	// 定义里的 launchArgs 已经在浏览器管理器的实例配置中，启动时会自动带上，这里不再重复传入；
	// 否则同一组参数会在命令行里出现两次。
	extraArgs := []string{}
	if definition.Headless {
		extraArgs = append(extraArgs, "--headless=new")
	}
	if params != nil {
		extraArgs = append(extraArgs, params.LaunchArgs...)
		if len(params.StartURLs) > 0 {
			startURLs = params.StartURLs
		}
		skipDefault = skipDefault || params.SkipDefaultStartURLs
	}
	profileID := definition.ProfileID
	input := newBrowserStartInput(profileID, extraArgs, startURLs, skipDefault, false, false, "", "")
	input.DebugPort = definition.CDPPort
	input.DisableDebugPort = !definition.CDPEnabled()
	input.ProcessGroup = true
	profile, err := a.startBrowserInstanceWithInput(input)
	if err != nil {
		// 实例服务模式没有界面，日志接口是查看启动失败的唯一途径：保留这次失败浏览器的错误输出。
		a.retainFailedBrowserStderr(profileID)
		return profile, err
	}
	// 启动成功后，上一次失败留下的错误输出不再有参考价值。
	a.discardFailedBrowserStderr(profileID)
	a.instanceStates.touch(profileID, time.Now())
	return profile, nil
}
