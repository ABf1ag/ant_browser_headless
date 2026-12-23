package backend

import (
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
)

// ServeServer 是实例服务模式的控制接口（ant-chrome serve）。
// 接口只监听 127.0.0.1；配置了密钥时，/api/ 下的请求必须携带正确的 X-Ant-Api-Key 头。
type ServeServer struct {
	app  *App
	auth serveAuthConfig
	mu   sync.RWMutex
}

type serveAuthConfig struct {
	Enabled bool
	APIKey  string
	Header  string
}

// serveAPIKeyHeader 是控制接口携带密钥的请求头。
const serveAPIKeyHeader = "X-Ant-Api-Key"

func newServeServer(app *App, apiKey string) *ServeServer {
	apiKey = strings.TrimSpace(apiKey)
	return &ServeServer{
		app: app,
		auth: serveAuthConfig{
			Enabled: apiKey != "",
			APIKey:  apiKey,
			Header:  serveAPIKeyHeader,
		},
	}
}

// Handler 返回控制接口的处理器。限制请求只能来自本机。
func (s *ServeServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/instances", s.requireMethod("GET", "POST")(s.handleInstances))
	mux.HandleFunc("/api/instances/", s.handleInstancePath)
	mux.HandleFunc("/api/users/", s.handleUserPath)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeServeJSON(w, http.StatusNotFound, map[string]interface{}{"ok": false, "error": "not found"})
	})
	return s.localhostOnly(s.apiAuth(mux))
}

// requireMethod 生成一个包装器，只放行列出的 HTTP 方法。
func (s *ServeServer) requireMethod(methods ...string) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			for _, method := range methods {
				if strings.EqualFold(r.Method, method) {
					next(w, r)
					return
				}
			}
			w.Header().Set("Allow", strings.Join(methods, ", "))
			writeServeJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"ok": false, "error": "method not allowed: " + r.Method})
		}
	}
}

// apiAuth 在配置了密钥时校验请求头。
func (s *ServeServer) apiAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.auth.Enabled && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(r.Header.Get(s.auth.Header))), []byte(s.auth.APIKey)) != 1 {
			writeServeJSON(w, http.StatusUnauthorized, map[string]interface{}{
				"ok":         false,
				"error":      "unauthorized: invalid api key",
				"authHeader": s.auth.Header,
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// localhostOnly 只允许来自 127.0.0.1 的请求。
func (s *ServeServer) localhostOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || host != "127.0.0.1" {
			writeServeJSON(w, http.StatusForbidden, map[string]interface{}{"ok": false, "error": "forbidden: only localhost is allowed"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// handleHealth GET /api/health
func (s *ServeServer) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeServeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":        true,
		"mode":      "serve",
		"startedAt": s.app.serveStartedAt(),
		"instances": len(s.app.serveInstanceIDs()),
	})
}

func writeServeJSON(w http.ResponseWriter, status int, value interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// writeServeError 写入一个带错误信息的响应。
func writeServeError(w http.ResponseWriter, status int, err error) {
	writeServeJSON(w, status, map[string]interface{}{"ok": false, "error": err.Error()})
}
