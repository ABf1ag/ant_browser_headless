package backend

import (
	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/instance"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// newServeTestApp 创建一个只带实例服务数据、不启动任何浏览器的应用实例。
func newServeTestApp(t *testing.T) *App {
	t.Helper()
	app := NewApp(t.TempDir())
	app.config = config.DefaultConfig()
	app.browserMgr = browser.NewManager(app.config, app.appRoot)
	app.browserMgr.ProfileDAO = browser.NewMemoryProfileDAO()
	app.serve = &serveStore{
		loader:       instance.NewLoader(filepath.Join(app.appRoot, "instances")),
		definitions:  map[string]instance.Instance{},
		onlineUsers:  map[string]bool{},
		offlineSince: map[string]time.Time{},
		startedAt:    time.Now(),
	}
	return app
}

// serveGet 创建一个来自本机、不带请求体的测试请求。
// 控制接口只接受 127.0.0.1 的请求，而 httptest.NewRequest 默认的来源地址会被拒绝。
func serveGet(t *testing.T, method, path string) *http.Request {
	t.Helper()
	request := httptest.NewRequest(method, path, nil)
	request.RemoteAddr = "127.0.0.1:50000"
	return request
}

// serveJSON 创建一个来自本机、带 JSON 请求体的测试请求。
func serveJSON(t *testing.T, method, path, body string) *http.Request {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.RemoteAddr = "127.0.0.1:50000"
	return request
}

func TestServeInstanceStatus(t *testing.T) {
	cases := map[string][2]bool{
		"stopped": {false, false},
		"running": {true, false},
		"paused":  {true, true},
	}
	for want, flags := range cases {
		if got := serveInstanceStatus(flags[0], flags[1]); got != want {
			t.Errorf("serveInstanceStatus(%v) = %q, want %q", flags, got, want)
		}
	}
}

func TestServeHandlerRejectsWrongKeyAndMethod(t *testing.T) {
	app := newServeTestApp(t)
	handler := newServeServer(app, "secret").Handler()

	// 没有密钥：401。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, serveGet(t, http.MethodGet, "/api/health"))
	if recorder.Code != http.StatusUnauthorized {
		t.Errorf("without key: code = %d, want 401", recorder.Code)
	}

	// 密钥正确：200。
	request := serveGet(t, http.MethodGet, "/api/health")
	request.Header.Set(serveAPIKeyHeader, "secret")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"mode":"serve"`) {
		t.Errorf("with key: code = %d body = %s", recorder.Code, recorder.Body.String())
	}

	// 不支持的方法：405。
	request = serveGet(t, http.MethodDelete, "/api/instances")
	request.Header.Set(serveAPIKeyHeader, "secret")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE /api/instances: code = %d, want 405", recorder.Code)
	}
}

func TestServeHandlerUnknownInstance(t *testing.T) {
	handler := newServeServer(newServeTestApp(t), "").Handler()

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, serveGet(t, http.MethodGet, "/api/instances/nope"))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("GET unknown instance: code = %d, want 404", recorder.Code)
	}
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, serveGet(t, http.MethodPost, "/api/instances/nope/start"))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("start unknown instance: code = %d, want 404", recorder.Code)
	}
}

func TestServeHandlerCreateAndList(t *testing.T) {
	server := newServeServer(newServeTestApp(t), "")
	handler := server.Handler()

	// 创建只写文件，不启动实例。
	body := `{"id":"shop-a","owner":"user-1","proxyConfig":"direct://","startUrls":["https://example.com"]}`
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, serveJSON(t, http.MethodPost, "/api/instances", body))
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create: code = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var created struct {
		Instance map[string]interface{} `json:"instance"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Instance["profileId"] == "" || created.Instance["status"] != "stopped" || created.Instance["cdp"] != true || created.Instance["warmupOnOnline"] != true {
		t.Errorf("created = %v", created.Instance)
	}

	// 创建只写文件：定义文件存在，但没有启动任何浏览器。
	definition, err := server.app.serve.loader.ReadFile(server.app.serve.loader.Path("shop-a"))
	if err != nil {
		t.Fatalf("written definition: %v", err)
	}
	if definition.ID != "shop-a" || definition.Owner != "user-1" {
		t.Errorf("written definition = %+v", definition)
	}

	// 相同 id 不能重复创建。
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, serveJSON(t, http.MethodPost, "/api/instances", body))
	if recorder.Code != http.StatusConflict {
		t.Errorf("duplicate create: code = %d, want 409", recorder.Code)
	}

	// 请求体里出现未知字段时拒绝。
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, serveJSON(t, http.MethodPost, "/api/instances", `{"id":"shop-b","owner":"user-1","nope":1}`))
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("unknown field: code = %d, want 400", recorder.Code)
	}

	// 更新：改写定义文件，并刷新浏览器管理器中的配置。
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, serveJSON(t, http.MethodPut, "/api/instances/shop-a", `{"owner":"user-1","profileName":"店铺A-改","proxyConfig":"direct://"}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("update: code = %d body = %s", recorder.Code, recorder.Body.String())
	}
	if profile := server.app.browserMgr.Profiles[instance.ProfileIDFor("shop-a")]; profile == nil || profile.ProfileName != "店铺A-改" {
		t.Errorf("profile after update = %+v", profile)
	}

	// 列表和按用户列出。
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, serveGet(t, http.MethodGet, "/api/instances"))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"id":"shop-a"`) {
		t.Errorf("list: code = %d body = %s", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, serveGet(t, http.MethodGet, "/api/users/user-2/instances"))
	if !strings.Contains(recorder.Body.String(), `"instances":[]`) {
		t.Errorf("list of another owner: %s", recorder.Body.String())
	}

	// 删除后不再存在。
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, serveGet(t, http.MethodDelete, "/api/instances/shop-a"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("delete: code = %d body = %s", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, serveGet(t, http.MethodGet, "/api/instances/shop-a"))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("get after delete: code = %d, want 404", recorder.Code)
	}
}

func TestServeUserOfflineIsRecorded(t *testing.T) {
	app := newServeTestApp(t)
	if err := app.serveUserEvent("user-1", false); err != nil {
		t.Fatalf("offline: %v", err)
	}
	if !app.serveUserOffline("user-1") || app.serveUserOffline("user-2") {
		t.Error("offline state was not recorded for user-1 only")
	}
	if err := app.serveUserEvent("user-1", true); err != nil {
		t.Fatalf("online: %v", err)
	}
	if app.serveUserOffline("user-1") {
		t.Error("owner is still offline after going online again")
	}
	if err := app.serveUserEvent("bad/owner", true); err == nil {
		t.Error("an invalid owner should be rejected")
	}
}

// TestServeHandlerConcurrentAccess 让多个协程同时创建、查询、列出和删除实例。
// 配合 -race 运行时，用来检查定义表的加锁是否完整。
func TestServeHandlerConcurrentAccess(t *testing.T) {
	server := newServeServer(newServeTestApp(t), "")
	handler := server.Handler()

	var group sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		group.Add(1)
		go func(worker int) {
			defer group.Done()
			for round := 0; round < 25; round++ {
				id := fmt.Sprintf("inst-%d-%d", worker, round)
				body := fmt.Sprintf(`{"id":%q,"owner":"user-%d"}`, id, worker%3)
				recorder := httptest.NewRecorder()
				handler.ServeHTTP(recorder, serveJSON(t, http.MethodPost, "/api/instances", body))
				if recorder.Code != http.StatusCreated {
					t.Errorf("create %s: code = %d body = %s", id, recorder.Code, recorder.Body.String())
					return
				}
				// 同一个 id 并发重复创建时，只允许成功或 409。
				recorder = httptest.NewRecorder()
				handler.ServeHTTP(recorder, serveJSON(t, http.MethodPost, "/api/instances", body))
				if recorder.Code != http.StatusConflict {
					t.Errorf("duplicate create %s: code = %d, want 409", id, recorder.Code)
					return
				}
				recorder = httptest.NewRecorder()
				handler.ServeHTTP(recorder, serveGet(t, http.MethodGet, "/api/instances"))
				if recorder.Code != http.StatusOK {
					t.Errorf("list: code = %d", recorder.Code)
					return
				}
				recorder = httptest.NewRecorder()
				handler.ServeHTTP(recorder, serveGet(t, http.MethodGet, "/api/users/user-1/instances"))
				if recorder.Code != http.StatusOK {
					t.Errorf("list by owner: code = %d", recorder.Code)
					return
				}
				recorder = httptest.NewRecorder()
				handler.ServeHTTP(recorder, serveGet(t, http.MethodDelete, "/api/instances/"+id))
				if recorder.Code != http.StatusOK {
					t.Errorf("delete %s: code = %d body = %s", id, recorder.Code, recorder.Body.String())
					return
				}
			}
		}(worker)
	}
	group.Wait()

	if count := len(server.app.serveInstanceIDs()); count != 0 {
		t.Errorf("%d instances left after the test, want 0", count)
	}
}
