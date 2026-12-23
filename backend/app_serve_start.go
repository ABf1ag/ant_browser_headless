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
	extraArgs := append([]string{}, definition.LaunchArgs...)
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
		return profile, err
	}
	a.instanceStates.touch(profileID, time.Now())
	return profile, nil
}
