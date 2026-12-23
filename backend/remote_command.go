package backend

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"ant-chrome/backend/internal/launchcode"
	"ant-chrome/internal/cli"
)

// remoteRequestTimeout 是一次请求的总时限。启动实例要等浏览器进程起来并报告调试端口，
// 机器负载高时会慢一些，所以留得比普通接口调用宽。
const remoteRequestTimeout = 60 * time.Second

// RunningInstance 描述已在运行的无头进程中的一个实例。
type RunningInstance struct {
	Name       string
	ID         string
	LaunchCode string
	Running    bool
	DebugPort  int
}

// RemoteCommandResult 是 --start / --stop / --list 的执行结果，供入口展示和决定退出码。
type RemoteCommandResult struct {
	// Err 非空表示请求没有成功完成。
	Err error
	// Instance 是 --start / --stop 涉及的实例。
	Instance *RunningInstance
	// Instances 是 --list 得到的全部实例。
	Instances []RunningInstance
}

// RunRemoteCommand 请求监听在 127.0.0.1:<port> 上的无头进程执行 opts 描述的操作：
// --start 创建（不存在时）并启动实例，--stop 关闭实例，--list 列出全部实例。
// 它只发本地请求，不启动后台进程，所以不受单实例限制的影响。
func RunRemoteCommand(opts cli.Options) RemoteCommandResult {
	var result RemoteCommandResult
	if !opts.Start && !opts.Stop && !opts.List {
		result.Err = fmt.Errorf("没有指定要请求的操作")
		return result
	}

	client := &http.Client{Timeout: remoteRequestTimeout}
	// 接口只监听 127.0.0.1，不经过代理，避免环境变量里的 HTTP_PROXY 把本地请求转走。
	client.Transport = &http.Transport{Proxy: nil}
	api := &remoteAPI{
		client: client,
		base:   "http://127.0.0.1:" + strconv.Itoa(opts.Port),
		key:    strings.TrimSpace(opts.APIKey),
	}

	switch {
	case opts.List:
		instances, err := api.list()
		if err != nil {
			result.Err = err
			return result
		}
		result.Instances = instances
	case opts.Stop:
		instance, err := api.stop(strings.TrimSpace(opts.Profile.Name))
		if err != nil {
			result.Err = err
			return result
		}
		result.Instance = instance
	default:
		instance, err := api.start(opts)
		if err != nil {
			result.Err = err
			return result
		}
		result.Instance = instance
	}
	return result
}

// remoteAPI 是本地接口的客户端。
type remoteAPI struct {
	client *http.Client
	base   string
	key    string
}

// apiError 是接口返回的错误，Status 是 HTTP 状态码。
type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	return e.Message
}

// do 发送请求并把响应解码到 out。响应里的错误信息会换成中文说明。
func (a *remoteAPI) do(method, path string, body interface{}, out interface{}) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("构造请求失败: %w", err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, a.base+path, reader)
	if err != nil {
		return fmt.Errorf("构造请求失败: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if a.key != "" {
		req.Header.Set(launchcode.DefaultAPIKeyHeader, a.key)
	}

	resp, err := a.client.Do(req)
	if err != nil {
		// 连接失败：这个端口上没有无头进程在监听，或者监听的是别的程序。
		return &apiError{Message: describeConnectError(err, a.base)}
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("读取响应失败: %w", err)
	}

	// 接口的响应是 {"ok": bool, "error": "...", ...}。
	var envelope struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("无法理解 %s 的响应（HTTP %d）: %s", a.base, resp.StatusCode, summarizeBody(data))
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return &apiError{
			Status:  resp.StatusCode,
			Message: "无头进程启用了接口鉴权，请用 --api-key 提供正确的密钥",
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !envelope.OK {
		message := strings.TrimSpace(envelope.Error)
		if message == "" {
			message = "HTTP " + strconv.Itoa(resp.StatusCode)
		}
		// 出错的响应也可能带有有用的数据（例如"实例已创建但启动失败"时的实例编号），
		// 所以在返回错误之前仍然尝试解码到 out。
		if out != nil {
			_ = json.Unmarshal(data, out)
		}
		return &apiError{Status: resp.StatusCode, Message: message}
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("无法理解 %s 的响应: %w", a.base, err)
		}
	}
	return nil
}

func summarizeBody(data []byte) string {
	text := strings.TrimSpace(string(data))
	if text == "" {
		return "（内容为空）"
	}
	// 这个端口上可能是别的程序在监听，响应内容可能很长，只取开头一段。
	if len(text) > 200 {
		text = text[:200] + "..."
	}
	return text
}

// describeConnectError 把连接失败的原因说清楚：端口上没有进程，还是端口被别的程序占用。
func describeConnectError(err error, base string) string {
	message := "无法连接到 " + base + "，没有找到在这个端口上监听的无头进程；请先确认它已经用 --headless --port <端口> 启动"
	var opErr *net.OpError
	if !errors.As(err, &opErr) {
		return message
	}
	// "connect: connection refused" 表示端口上没有程序监听，这是最常见的情况，用上面的默认说明。
	if strings.Contains(strings.ToLower(opErr.Err.Error()), "refused") {
		return message
	}
	// 其它连接错误（超时、被重置等）说明端口上有东西在响应，但它不是无头进程的接口。
	return message + "；另外，连接 " + base + " 时出错: " + opErr.Err.Error()
}

// start 请求无头进程创建（不存在时）并启动实例。
// 已存在的实例不会被修改：它的指纹参数和启动参数保持原样，只带上本次给出的临时参数。
func (a *remoteAPI) start(opts cli.Options) (*RunningInstance, error) {
	spec := opts.Profile
	name := strings.TrimSpace(spec.Name)

	// 先查这个名称的实例是否已经存在。接口的"创建"遇到同名实例会报错，
	// 而"启动"只会启动已有的实例，不会创建，所以要先区分开。
	existing, err := a.findByName(name)
	if err != nil {
		return nil, err
	}

	if existing == nil {
		// 新实例：命令行给出的实例参数随请求提交；没有给出的项由无头进程按它的默认配置补齐。
		body := map[string]interface{}{
			"profile":    profileInputFromSpec(spec),
			"autoLaunch": true,
		}
		if code := strings.TrimSpace(spec.Code); code != "" {
			body["launchCode"] = code
		}
		var created struct {
			ProfileID   string `json:"profileId"`
			ProfileName string `json:"profileName"`
			LaunchCode  string `json:"launchCode"`
			DebugPort   int    `json:"debugPort"`
		}
		if err := a.do(http.MethodPost, "/api/profiles", body, &created); err != nil {
			// 实例创建成功但启动失败时，接口返回 500，并在响应里带着已创建的实例和失败原因。
			// 这种情况要和"创建失败"区分开：实例已经存在，再执行一次会变成启动已有实例。
			if createErr, ok := err.(*apiError); ok && createErr.Status == http.StatusInternalServerError && created.ProfileID != "" {
				reason := strings.TrimSpace(createErr.Message)
				if reason == "" {
					reason = "原因未知"
				}
				return nil, fmt.Errorf("实例 %s 已创建，但启动失败: %s", name, reason)
			}
			return nil, err
		}
		return &RunningInstance{
			Name:       created.ProfileName,
			ID:         created.ProfileID,
			LaunchCode: created.LaunchCode,
			Running:    true,
			DebugPort:  created.DebugPort,
		}, nil
	}

	// 已存在的实例：只启动它，不改动它保存的配置。本次给出的网址等临时参数照常生效。
	if len(spec.FingerprintArgs) > 0 || len(spec.LaunchArgs) > 0 || strings.TrimSpace(spec.Proxy) != "" ||
		strings.TrimSpace(spec.UserDataDir) != "" || strings.TrimSpace(spec.CoreID) != "" || len(spec.Tags) > 0 {
		return nil, fmt.Errorf("实例 %s 已经存在，这次给出的 --fingerprint / --arg / --proxy 等实例参数不会生效；请换一个新的实例名称", name)
	}
	if code := strings.TrimSpace(spec.Code); code != "" && code != existing.LaunchCode {
		return nil, fmt.Errorf("实例 %s 已经存在，这次给出的 --code 不会生效；请换一个新的实例名称", name)
	}
	launched, err := a.launchByID(existing.ID, spec.StartURLs, spec.SkipDefaultStartURLs)
	if err != nil {
		return nil, err
	}
	return launched, nil
}

// launchByID 启动一个已存在的实例。
func (a *remoteAPI) launchByID(profileID string, startURLs []string, skipDefaultStartURLs bool) (*RunningInstance, error) {
	body := map[string]interface{}{
		"profileId": profileID,
		"startUrls": startURLs,
	}
	if skipDefaultStartURLs {
		body["skipDefaultStartUrls"] = true
	}
	var launched struct {
		ProfileID   string `json:"profileId"`
		ProfileName string `json:"profileName"`
		LaunchCode  string `json:"launchCode"`
		DebugPort   int    `json:"debugPort"`
	}
	if err := a.do(http.MethodPost, "/api/launch", body, &launched); err != nil {
		return nil, err
	}
	return &RunningInstance{
		Name:       launched.ProfileName,
		ID:         launched.ProfileID,
		LaunchCode: launched.LaunchCode,
		Running:    true,
		DebugPort:  launched.DebugPort,
	}, nil
}

// stop 请求无头进程关闭实例。实例不存在或没有在运行时返回错误。
func (a *remoteAPI) stop(name string) (*RunningInstance, error) {
	existing, err := a.findByName(name)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, fmt.Errorf("没有名为 %s 的实例", name)
	}
	if !existing.Running {
		return nil, fmt.Errorf("实例 %s 没有在运行", name)
	}
	if err := a.do(http.MethodPost, "/api/profiles/"+existing.ID+"/stop", nil, nil); err != nil {
		return nil, err
	}
	existing.Running = false
	existing.DebugPort = 0
	return existing, nil
}

// list 列出无头进程管理的全部实例。
func (a *remoteAPI) list() ([]RunningInstance, error) {
	var listed struct {
		Items []struct {
			ProfileID   string `json:"profileId"`
			ProfileName string `json:"profileName"`
			LaunchCode  string `json:"launchCode"`
			Running     bool   `json:"running"`
			DebugPort   int    `json:"debugPort"`
		} `json:"items"`
	}
	if err := a.do(http.MethodGet, "/api/profiles", nil, &listed); err != nil {
		return nil, err
	}
	instances := make([]RunningInstance, 0, len(listed.Items))
	for _, item := range listed.Items {
		instances = append(instances, RunningInstance{
			Name:       item.ProfileName,
			ID:         item.ProfileID,
			LaunchCode: item.LaunchCode,
			Running:    item.Running,
			DebugPort:  item.DebugPort,
		})
	}
	return instances, nil
}

// findByName 按名称查找实例；没有找到时返回 (nil, nil)。
func (a *remoteAPI) findByName(name string) (*RunningInstance, error) {
	instances, err := a.list()
	if err != nil {
		return nil, err
	}
	for i := range instances {
		if strings.TrimSpace(instances[i].Name) == name {
			return &instances[i], nil
		}
	}
	return nil, nil
}

// profileInputFromSpec 把命令行描述的实例转换成接口接受的请求体。
// 空值不提交，这样没有给出的项由无头进程按它自己的默认配置补齐。
func profileInputFromSpec(spec cli.ProfileSpec) map[string]interface{} {
	input := map[string]interface{}{}
	input["profileName"] = strings.TrimSpace(spec.Name)
	if value := strings.TrimSpace(spec.UserDataDir); value != "" {
		input["userDataDir"] = value
	}
	if value := strings.TrimSpace(spec.CoreID); value != "" {
		input["coreId"] = value
	}
	if value := strings.TrimSpace(spec.Proxy); value != "" {
		input["proxyMode"] = "local"
		input["proxyConfig"] = value
	}
	if len(spec.FingerprintArgs) > 0 {
		input["fingerprintArgs"] = spec.FingerprintArgs
	}
	if len(spec.LaunchArgs) > 0 {
		input["launchArgs"] = spec.LaunchArgs
	}
	if len(spec.Tags) > 0 {
		input["tags"] = spec.Tags
	}
	return input
}
