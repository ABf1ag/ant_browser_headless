package backend

import (
	"errors"
	"net/http"
	"strings"

	"ant-chrome/backend/internal/instance"
)

// handleInstances GET/POST /api/instances：列出全部实例，或创建一个实例。
func (s *ServeServer) handleInstances(w http.ResponseWriter, r *http.Request) {
	if strings.EqualFold(r.Method, http.MethodGet) {
		writeServeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "instances": s.app.serveInstanceList("")})
		return
	}
	body := instance.Instance{}
	if !decodeServeBody(w, r, &body) {
		return
	}
	if err := s.app.serveInstanceCreate(body); err != nil {
		writeServeError(w, serveErrorStatus(err), err)
		return
	}
	writeServeJSON(w, http.StatusCreated, map[string]interface{}{"ok": true, "instance": s.app.serveInstanceView(body.ID)})
}

// handleInstanceGet GET /api/instances/{id}
func (s *ServeServer) handleInstanceGet(w http.ResponseWriter, _ *http.Request, id string) {
	view := s.app.serveInstanceView(id)
	if view == nil {
		writeServeError(w, http.StatusNotFound, errInstanceNotFound)
		return
	}
	writeServeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "instance": view})
}

// handleInstancePut PUT /api/instances/{id}：用请求体替换定义并写回文件。
// 请求体没有给出 id 和 owner 时沿用原定义的值。
func (s *ServeServer) handleInstancePut(w http.ResponseWriter, r *http.Request, id string) {
	body := instance.Instance{}
	if !decodeServeBody(w, r, &body) {
		return
	}
	if body.ID == "" {
		body.ID = id
	}
	if body.ID != id {
		writeServeError(w, http.StatusBadRequest, errServeBadRequest)
		return
	}
	if err := s.app.serveInstanceUpdate(body); err != nil {
		writeServeError(w, serveErrorStatus(err), err)
		return
	}
	writeServeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "instance": s.app.serveInstanceView(id)})
}

// handleInstanceDelete DELETE /api/instances/{id}[?purge=true]：先停止实例，再删除定义文件。
// purge=true 时连同用户数据目录一起删除（登录状态、缓存都会丢失，不可恢复）。
func (s *ServeServer) handleInstanceDelete(w http.ResponseWriter, r *http.Request, id string) {
	purge := r.URL.Query().Get("purge") == "true"
	if err := s.app.serveInstanceDelete(id, purge); err != nil {
		writeServeError(w, serveErrorStatus(err), err)
		return
	}
	writeServeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "id": id, "purged": purge})
}

// handleInstanceLogs GET /api/instances/{id}/logs：启动参数和最近的错误输出。
func (s *ServeServer) handleInstanceLogs(w http.ResponseWriter, _ *http.Request, id string) {
	view := s.app.serveInstanceView(id)
	if view == nil {
		writeServeError(w, http.StatusNotFound, errInstanceNotFound)
		return
	}
	writeServeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":         true,
		"id":         id,
		"lastError":  view["lastError"],
		"launchArgs": view["launchArgs"],
		"stderr":     s.app.serveInstanceStderr(id),
		"logFile":    s.app.serveInstanceLogFile(id),
	})
}

// serveErrorStatus 把实例操作的错误映射为 HTTP 状态码。
func serveErrorStatus(err error) int {
	switch {
	case err == nil:
		return http.StatusOK
	case err == errInstanceNotFound:
		return http.StatusNotFound
	case err == errInstanceNotRunning:
		return http.StatusConflict
	case err == errInstanceAlreadyExists:
		return http.StatusConflict
	case errors.Is(err, errServeQuotaExceeded):
		return http.StatusTooManyRequests
	case errors.Is(err, instance.ErrInvalid):
		return http.StatusBadRequest
	case errors.Is(err, instance.ErrConflict):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}
