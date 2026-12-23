package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"ant-chrome/internal/cli"
)

// fakeHeadless 模拟无头进程的本地接口，只实现 --start / --stop / --list 用到的部分，
// 并记录收到的请求，供测试断言。
type fakeHeadless struct {
	server *httptest.Server
	key    string

	requests []fakeRequest
	// profiles 是接口返回的实例列表。
	profiles []map[string]interface{}
	// launchFail 让"创建后自动启动"失败，用于模拟实例已创建但启动失败。
	launchFail bool
	// launchFailCode 让创建后的自动启动因启动码无效而失败（接口会删除刚创建的实例）。
	launchFailCode bool
}

type fakeRequest struct {
	method string
	path   string
	body   map[string]interface{}
	key    string
}

func newFakeHeadless(t *testing.T, key string) *fakeHeadless {
	t.Helper()
	f := &fakeHeadless{key: key}
	mux := http.NewServeMux()
	// 与真实接口一致：配置了密钥时，/api/ 下的请求必须带正确的 X-Ant-Api-Key。
	// Go 的路由会让更长的路径优先，所以用带尾斜杠的 "/api/" 兜住其它路径，并在通过后转发。
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if f.unauthorized(w, r) {
			return
		}
		f.reply(w, http.StatusNotFound, map[string]interface{}{"ok": false, "error": "not found"})
	})
	mux.HandleFunc("/api/profiles", func(w http.ResponseWriter, r *http.Request) {
		if f.unauthorized(w, r) {
			return
		}
		if r.Method == http.MethodGet {
			f.requests = append(f.requests, fakeRequest{method: r.Method, path: r.URL.Path, key: r.Header.Get("X-Ant-Api-Key")})
			f.reply(w, http.StatusOK, map[string]interface{}{"ok": true, "count": len(f.profiles), "items": f.profiles})
			return
		}
		body := f.record(w, r)
		if body == nil {
			return
		}
		name, _ := body["profile"].(map[string]interface{})
		profileName, _ := name["profileName"].(string)
		for _, item := range f.profiles {
			if item["profileName"] == profileName {
				f.reply(w, http.StatusConflict, map[string]interface{}{"ok": false, "error": "profile name already exists"})
				return
			}
		}
		id := "id-" + profileName
		profile := map[string]interface{}{
			"profileId": id, "profileName": profileName, "launchCode": "CODE" + strings.ToUpper(profileName),
		}
		f.profiles = append(f.profiles, profile)
		if f.launchFail {
			// 与真实接口一致：创建成功、启动失败时返回 500，并带着已创建的实例。
			f.reply(w, http.StatusInternalServerError, map[string]interface{}{
				"ok": false, "created": true, "profileId": id, "profileName": profileName,
				"error": "browser start failed",
			})
			return
		}
		f.reply(w, http.StatusCreated, map[string]interface{}{
			"ok": true, "created": true, "launched": true, "profileId": id, "profileName": profileName,
			"launchCode": profile["launchCode"], "debugPort": 39001, "debugReady": true,
		})
	})
	mux.HandleFunc("/api/profiles/", func(w http.ResponseWriter, r *http.Request) {
		if f.unauthorized(w, r) {
			return
		}
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) == 4 && parts[3] == "stop" && r.Method == http.MethodPost {
			f.record(w, r)
			id := parts[2]
			for _, item := range f.profiles {
				if item["profileId"] == id {
					item["running"] = false
					item["debugPort"] = 0
				}
			}
			f.reply(w, http.StatusOK, map[string]interface{}{"ok": true, "profileId": id, "stopped": true})
			return
		}
		f.reply(w, http.StatusNotFound, map[string]interface{}{"ok": false, "error": "profile not found"})
	})
	mux.HandleFunc("/api/launch", func(w http.ResponseWriter, r *http.Request) {
		if f.unauthorized(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			f.reply(w, http.StatusMethodNotAllowed, map[string]interface{}{"ok": false, "error": "method not allowed"})
			return
		}
		body := f.record(w, r)
		if body == nil {
			return
		}
		id, _ := body["profileId"].(string)
		for _, item := range f.profiles {
			if item["profileId"] == id {
				item["running"] = true
				item["debugPort"] = 39002
				f.reply(w, http.StatusOK, map[string]interface{}{
					"ok": true, "profileId": id, "profileName": item["profileName"],
					"launchCode": item["launchCode"], "debugPort": 39002, "debugReady": true,
				})
				return
			}
		}
		f.reply(w, http.StatusNotFound, map[string]interface{}{"ok": false, "error": "profile not found"})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

// unauthorized 在配置了密钥而请求没有带对时回复 401；返回 true 表示已经回复。
func (f *fakeHeadless) unauthorized(w http.ResponseWriter, r *http.Request) bool {
	if f.key == "" || r.Header.Get("X-Ant-Api-Key") == f.key {
		return false
	}
	f.reply(w, http.StatusUnauthorized, map[string]interface{}{"ok": false, "error": "unauthorized: invalid api key"})
	return true
}

// record 读取并保存请求；请求无法解析时直接回 400 并返回 nil。
func (f *fakeHeadless) record(w http.ResponseWriter, r *http.Request) map[string]interface{} {
	var body map[string]interface{}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			f.reply(w, http.StatusBadRequest, map[string]interface{}{"ok": false, "error": "invalid request body"})
			return nil
		}
	}
	f.requests = append(f.requests, fakeRequest{method: r.Method, path: r.URL.Path, body: body, key: r.Header.Get("X-Ant-Api-Key")})
	return body
}

func (f *fakeHeadless) reply(w http.ResponseWriter, status int, payload map[string]interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// port 返回模拟接口的监听端口。
func (f *fakeHeadless) port(t *testing.T) int {
	t.Helper()
	_, portText, err := net.SplitHostPort(f.server.URL[len("http://"):])
	if err != nil {
		t.Fatalf("split server address: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse server port: %v", err)
	}
	return port
}

func running(name string, port int) map[string]interface{} {
	return map[string]interface{}{"profileId": "id-" + name, "profileName": name, "launchCode": "CODE" + strings.ToUpper(name), "running": true, "debugPort": port}
}

func TestRemoteStartCreatesAndLaunchesNewInstance(t *testing.T) {
	f := newFakeHeadless(t, "")
	opts := cli.Options{Start: true, Port: f.port(t), Profile: cli.ProfileSpec{Name: "shop2", Code: "SHOP2"}}
	opts.Launch = true

	result := RunRemoteCommand(opts)

	if result.Err != nil {
		t.Fatalf("RunRemoteCommand: %v", result.Err)
	}
	if result.Instance == nil || result.Instance.Name != "shop2" || result.Instance.DebugPort != 39001 {
		t.Fatalf("instance = %+v", result.Instance)
	}
	if len(f.requests) != 2 {
		t.Fatalf("requests = %d, want 2 (list to look up the name, then create)", len(f.requests))
	}
	create := f.requests[1]
	if create.method != http.MethodPost || create.path != "/api/profiles" {
		t.Fatalf("second request = %s %s", create.method, create.path)
	}
	if create.body["autoLaunch"] != true || create.body["launchCode"] != "SHOP2" {
		t.Errorf("create body = %v", create.body)
	}
	// 没有给出 --code 时不提交 launchCode，由无头进程自动生成。
	bare := cli.Options{Start: true, Port: f.port(t), Profile: cli.ProfileSpec{Name: "shop2b"}}
	if result := RunRemoteCommand(bare); result.Err != nil {
		t.Fatalf("RunRemoteCommand without --code: %v", result.Err)
	}
	if result.Instance == nil || result.Instance.LaunchCode == "" {
		t.Errorf("launch code = %q, want the code generated by the headless process", result.Instance.LaunchCode)
	}
	if _, present := f.requests[len(f.requests)-1].body["launchCode"]; present {
		t.Errorf("launchCode should be omitted when --code is not given: %v", f.requests[len(f.requests)-1].body)
	}
	profile, _ := create.body["profile"].(map[string]interface{})
	// 没有给出的项不提交，由无头进程按它自己的默认配置补齐。
	for _, absent := range []string{"fingerprintArgs", "launchArgs", "proxyConfig", "userDataDir", "coreId", "tags"} {
		if _, present := profile[absent]; present {
			t.Errorf("profile.%s should not be sent when not given", absent)
		}
	}
	if profile["profileName"] != "shop2" {
		t.Errorf("profile.profileName = %v", profile["profileName"])
	}
}

func TestRemoteStartSendsGivenInstanceOptions(t *testing.T) {
	f := newFakeHeadless(t, "")
	opts := cli.Options{Start: true, Port: f.port(t), Profile: cli.ProfileSpec{
		Name:            "shop3",
		Proxy:           "socks5://127.0.0.1:1080",
		FingerprintArgs: []string{"--fingerprint-platform=windows"},
		LaunchArgs:      []string{"--no-sandbox"},
		Tags:            []string{"us"},
		CoreID:          "core-150",
		UserDataDir:     "/data/shop3",
	}}

	if result := RunRemoteCommand(opts); result.Err != nil {
		t.Fatalf("RunRemoteCommand: %v", result.Err)
	}

	profile, _ := f.requests[1].body["profile"].(map[string]interface{})
	want := map[string]interface{}{
		"proxyMode":      "local",
		"proxyConfig":    "socks5://127.0.0.1:1080",
		"fingerprintArgs": []interface{}{"--fingerprint-platform=windows"},
		"launchArgs":      []interface{}{"--no-sandbox"},
		"tags":            []interface{}{"us"},
		"coreId":          "core-150",
		"userDataDir":     "/data/shop3",
	}
	for key, value := range want {
		if fmt.Sprint(profile[key]) != fmt.Sprint(value) {
			t.Errorf("profile.%s = %v, want %v", key, profile[key], value)
		}
	}
}

func TestRemoteStartLaunchesExistingInstanceWithoutChangingIt(t *testing.T) {
	f := newFakeHeadless(t, "")
	f.profiles = []map[string]interface{}{running("shop1", 39000), map[string]interface{}{"profileId": "id-shop9", "profileName": "shop9", "launchCode": "CODE9"}}
	opts := cli.Options{Start: true, Port: f.port(t), Profile: cli.ProfileSpec{Name: "shop9", StartURLs: []string{"https://example.com"}}}

	result := RunRemoteCommand(opts)

	if result.Err != nil {
		t.Fatalf("RunRemoteCommand: %v", result.Err)
	}
	if result.Instance.DebugPort != 39002 {
		t.Errorf("debug port = %d, want 39002 (the port reported by /api/launch)", result.Instance.DebugPort)
	}
	if len(f.requests) != 2 || f.requests[1].path != "/api/launch" {
		t.Fatalf("requests = %+v, want a lookup followed by POST /api/launch", f.requests)
	}
	body := f.requests[1].body
	if body["profileId"] != "id-shop9" {
		t.Errorf("launch body = %v", body)
	}
	if _, present := body["skipDefaultStartUrls"]; present {
		t.Errorf("skipDefaultStartUrls should be omitted when it is false: %v", body)
	}
}

func TestRemoteStartRefusesOptionsThatWouldBeIgnored(t *testing.T) {
	f := newFakeHeadless(t, "")
	f.profiles = []map[string]interface{}{map[string]interface{}{"profileId": "id-shop1", "profileName": "shop1", "launchCode": "OLDCODE"}}
	for _, spec := range []cli.ProfileSpec{
		{Name: "shop1", FingerprintArgs: []string{"--fingerprint-platform=windows"}},
		{Name: "shop1", LaunchArgs: []string{"--no-sandbox"}},
		{Name: "shop1", Proxy: "socks5://127.0.0.1:1080"},
		{Name: "shop1", UserDataDir: "/data/x"},
		{Name: "shop1", CoreID: "core-150"},
		{Name: "shop1", Tags: []string{"us"}},
		{Name: "shop1", Code: "NEWCODE"},
	} {
		opts := cli.Options{Start: true, Port: f.port(t), Profile: spec}
		result := RunRemoteCommand(opts)
		if result.Err == nil {
			t.Errorf("spec %+v: expected an error because the options would be ignored", spec)
			continue
		}
		if !strings.Contains(result.Err.Error(), "已经存在") {
			t.Errorf("spec %+v: error = %v, want it to say the instance already exists", spec, result.Err)
		}
	}
	// 没有任何请求去修改或启动这个实例。
	if len(f.requests) != len([]cli.ProfileSpec{{}, {}, {}, {}, {}, {}, {}}) {
		t.Errorf("requests = %d, want only the name lookups", len(f.requests))
	}
	for _, request := range f.requests {
		if request.method != http.MethodGet {
			t.Errorf("unexpected request %s %s", request.method, request.path)
		}
	}
}

func TestRemoteStartReportsCreatedButNotLaunched(t *testing.T) {
	f := newFakeHeadless(t, "")
	f.launchFail = true
	opts := cli.Options{Start: true, Port: f.port(t), Profile: cli.ProfileSpec{Name: "shop4"}}

	result := RunRemoteCommand(opts)

	if result.Err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(result.Err.Error(), "已创建") || !strings.Contains(result.Err.Error(), "browser start failed") {
		t.Errorf("error = %v, want it to say the instance was created but not launched", result.Err)
	}
	if result.Instance != nil {
		t.Errorf("instance = %+v, want nil", result.Instance)
	}
}

func TestRemoteStop(t *testing.T) {
	f := newFakeHeadless(t, "")
	f.profiles = []map[string]interface{}{running("shop1", 39000), running("shop2", 39001)}
	opts := cli.Options{Stop: true, Port: f.port(t), Profile: cli.ProfileSpec{Name: "shop2"}}

	result := RunRemoteCommand(opts)

	if result.Err != nil {
		t.Fatalf("RunRemoteCommand: %v", result.Err)
	}
	if result.Instance == nil || result.Instance.Running {
		t.Fatalf("instance = %+v, want it reported as stopped", result.Instance)
	}
	if len(f.requests) != 2 || f.requests[1].method != http.MethodPost || f.requests[1].path != "/api/profiles/id-shop2/stop" {
		t.Fatalf("requests = %+v", f.requests)
	}
}

func TestRemoteStopErrors(t *testing.T) {
	f := newFakeHeadless(t, "")
	f.profiles = []map[string]interface{}{
		running("shop1", 39000),
		map[string]interface{}{"profileId": "id-shop5", "profileName": "shop5", "launchCode": "CODE5", "running": false},
	}

	for name, want := range map[string]string{
		"nosuch": "没有名为 nosuch 的实例",
		"shop5":  "没有在运行",
	} {
		opts := cli.Options{Stop: true, Port: f.port(t), Profile: cli.ProfileSpec{Name: name}}
		result := RunRemoteCommand(opts)
		if result.Err == nil || !strings.Contains(result.Err.Error(), want) {
			t.Errorf("stop %s: error = %v, want it to contain %q", name, result.Err, want)
		}
	}
	// 没有发出任何关闭请求。
	for _, request := range f.requests {
		if request.method != http.MethodGet {
			t.Errorf("unexpected request %s %s", request.method, request.path)
		}
	}
}

func TestRemoteList(t *testing.T) {
	f := newFakeHeadless(t, "")
	f.profiles = []map[string]interface{}{
		running("shop1", 39000),
		map[string]interface{}{"profileId": "id-shop2", "profileName": "shop2", "launchCode": "CODE2", "running": false, "debugPort": 0},
	}
	opts := cli.Options{List: true, Port: f.port(t)}

	result := RunRemoteCommand(opts)

	if result.Err != nil {
		t.Fatalf("RunRemoteCommand: %v", result.Err)
	}
	if len(result.Instances) != 2 {
		t.Fatalf("instances = %+v", result.Instances)
	}
	if got := result.Instances[0]; got.Name != "shop1" || !got.Running || got.DebugPort != 39000 || got.LaunchCode != "CODESHOP1" {
		t.Errorf("first instance = %+v", got)
	}
	if got := result.Instances[1]; got.Name != "shop2" || got.Running || got.DebugPort != 0 {
		t.Errorf("second instance = %+v", got)
	}
}

// 无头进程启用了接口鉴权时，请求必须带上密钥。
func TestRemoteSendsAPIKeyWhenConfigured(t *testing.T) {
	f := newFakeHeadless(t, "secret")
	opts := cli.Options{List: true, Port: f.port(t), APIKey: "secret"}

	if result := RunRemoteCommand(opts); result.Err != nil {
		t.Fatalf("RunRemoteCommand: %v", result.Err)
	}
	if len(f.requests) != 1 || f.requests[0].key != "secret" {
		t.Fatalf("requests = %+v, want one request carrying the api key", f.requests)
	}
}

// 没有给密钥或密钥不对时，提示用户用 --api-key 提供，而不是只显示接口的英文错误。
func TestRemoteReportsMissingAPIKey(t *testing.T) {
	f := newFakeHeadless(t, "secret")
	for _, key := range []string{"", "wrong"} {
		opts := cli.Options{List: true, Port: f.port(t), APIKey: key}
		result := RunRemoteCommand(opts)
		if result.Err == nil || !strings.Contains(result.Err.Error(), "--api-key") {
			t.Errorf("key %q: error = %v, want it to mention --api-key", key, result.Err)
		}
	}
}

// 这个端口上没有无头进程在监听。
func TestRemoteReportsHeadlessNotRunning(t *testing.T) {
	// 找一个确定没有被监听的端口：先占用再释放。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	_, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	_ = listener.Close()

	for _, flag := range []string{"start", "stop", "list"} {
		opts := cli.Options{Port: port, Profile: cli.ProfileSpec{Name: "shop1"}}
		switch flag {
		case "start":
			opts.Start = true
		case "stop":
			opts.Stop = true
		case "list":
			opts.List = true
		}
		result := RunRemoteCommand(opts)
		if result.Err == nil {
			t.Errorf("%s: expected an error", flag)
			continue
		}
		if !strings.Contains(result.Err.Error(), "没有找到在这个端口上监听的无头进程") {
			t.Errorf("%s: error = %v, want it to say no headless process is listening", flag, result.Err)
		}
	}
}

// 端口上是别的程序在应答：它的响应不是接口的格式，提示里要带上响应的开头。
func TestRemoteReportsForeignService(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html>not the ant-browser api</html>")
	}))
	defer server.Close()
	_, portText, _ := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	port, _ := strconv.Atoi(portText)

	result := RunRemoteCommand(cli.Options{List: true, Port: port})

	if result.Err == nil || !strings.Contains(result.Err.Error(), "无法理解") {
		t.Fatalf("error = %v, want it to say the response could not be understood", result.Err)
	}
}

// 连接错误描述对常见原因给出稳定的说明。
func TestDescribeConnectError(t *testing.T) {
	base := "http://127.0.0.1:19876"
	plain := errors.New("some other failure")
	if got := describeConnectError(plain, base); !strings.Contains(got, "没有找到在这个端口上监听的无头进程") {
		t.Errorf("plain error: %q", got)
	}
	refused := &net.OpError{Op: "dial", Err: errors.New("connect: connection refused")}
	if got := describeConnectError(refused, base); strings.Contains(got, "另外") {
		t.Errorf("connection refused should use the short message, got %q", got)
	}
	timeout := &net.OpError{Op: "dial", Err: errors.New("i/o timeout")}
	if got := describeConnectError(timeout, base); !strings.Contains(got, "i/o timeout") {
		t.Errorf("other connect errors should include the cause, got %q", got)
	}
}
