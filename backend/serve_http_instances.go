package backend

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// errServeBadRequest 表示请求内容不合法。
var errServeBadRequest = errors.New("请求不合法")

// handleInstancePath 处理 /api/instances/{id} 和 /api/instances/{id}/{action}。
// 对某个实例的每次调用都算作一次活动，闲置回收不会把正在被操作 的实例回收。
func (s *ServeServer) handleInstancePath(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/instances/")
	id, action, _ := strings.Cut(rest, "/")
	action = strings.Trim(action, "/")
	if id == "" {
		writeServeError(w, http.StatusBadRequest, errServeBadRequest)
		return
	}
	// 对某个实例的每次调用都算作一次活动。活动时间按实例配置的 id 记录，与闲置回收使用的索引一致。
	if definition, ok := s.app.serveDefinition(id); ok {
		s.app.instanceStates.touch(definition.ProfileID, time.Now())
	}

	switch action {
	case "":
		switch r.Method {
		case http.MethodGet:
			s.handleInstanceGet(w, r, id)
		case http.MethodPut:
			s.handleInstancePut(w, r, id)
		case http.MethodDelete:
			s.handleInstanceDelete(w, r, id)
		default:
			w.Header().Set("Allow", "GET, PUT, DELETE")
			writeServeJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"ok": false, "error": "method not allowed: " + r.Method})
		}
	case "logs":
		s.requireMethod(http.MethodGet)(func(w http.ResponseWriter, r *http.Request) {
			s.handleInstanceLogs(w, r, id)
		})(w, r)
	default:
		s.requireMethod(http.MethodPost)(func(w http.ResponseWriter, r *http.Request) {
			s.handleInstanceAction(w, r, id, action)
		})(w, r)
	}
}

// handleInstanceAction 处理 /api/instances/{id}/{start|stop|restart|pause|resume|reload|reseed}。
func (s *ServeServer) handleInstanceAction(w http.ResponseWriter, r *http.Request, id, action string) {
	var params *InstanceStartParams
	if action == "start" || action == "restart" {
		params = &InstanceStartParams{}
		if !decodeServeBody(w, r, params) {
			return
		}
	}
	var err error
	switch action {
	case "start":
		err = s.app.serveInstanceStartAction(id, params)
	case "stop":
		err = s.app.serveInstanceStopAction(id)
	case "restart":
		err = s.app.serveInstanceRestartAction(id, params)
	case "pause":
		err = s.app.serveInstancePauseAction(id)
	case "resume":
		err = s.app.serveInstanceResumeAction(id)
	case "reload":
		err = s.app.serveInstanceReloadAction(id, r.URL.Query().Get("restart") == "true")
	case "reseed":
		err = s.app.serveInstanceReseedAction(id)
	default:
		writeServeJSON(w, http.StatusNotFound, map[string]interface{}{"ok": false, "error": "unknown action: " + action})
		return
	}
	s.writeInstanceResult(w, err, id)
}

// handleUserPath 处理 /api/users/{owner}/{online|offline|instances}。
func (s *ServeServer) handleUserPath(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/users/")
	owner, action, _ := strings.Cut(rest, "/")
	action = strings.Trim(action, "/")
	if owner == "" {
		writeServeError(w, http.StatusBadRequest, errServeBadRequest)
		return
	}
	switch action {
	case "online", "offline":
		s.requireMethod(http.MethodPost)(func(w http.ResponseWriter, r *http.Request) {
			if err := s.app.serveUserEvent(owner, action == "online"); err != nil {
				writeServeError(w, http.StatusBadRequest, err)
				return
			}
			writeServeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "owner": owner, "online": action == "online"})
		})(w, r)
	case "instances":
		s.requireMethod(http.MethodGet)(func(w http.ResponseWriter, r *http.Request) {
			writeServeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "owner": owner, "instances": s.app.serveInstanceList(owner)})
		})(w, r)
	default:
		writeServeJSON(w, http.StatusNotFound, map[string]interface{}{"ok": false, "error": "unknown action: " + action})
	}
}

// writeInstanceResult 根据操作结果写入响应。
func (s *ServeServer) writeInstanceResult(w http.ResponseWriter, err error, id string) {
	if err != nil {
		writeServeError(w, serveErrorStatus(err), err)
		return
	}
	writeServeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "instance": s.app.serveInstanceView(id)})
}

// decodeServeBody 读取 JSON 请求体；请求体为空时使用零值。出现未知字段时返回 400。
func decodeServeBody(w http.ResponseWriter, r *http.Request, target interface{}) bool {
	if r.Body == nil {
		return true
	}
	decoder := json.NewDecoder(r.Body)
	// 与本地接口一致：请求体里出现未知字段时拒绝，避免拼写错误被悄悄忽略。
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			return true
		}
		writeServeJSON(w, http.StatusBadRequest, map[string]interface{}{"ok": false, "error": "invalid request body: " + err.Error()})
		return false
	}
	return true
}
