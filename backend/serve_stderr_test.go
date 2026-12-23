package backend

import (
	"errors"
	"strings"
	"testing"

	"ant-chrome/backend/internal/instance"
)

// TestBrowserStartupExitErrorDetail 检查启动失败的原因取的是真正说明问题的那一行，
// 而不是浏览器退出前最后一条与失败无关的记录。
func TestBrowserStartupExitErrorDetail(t *testing.T) {
	// Chrome 的崩溃报告组件读取系统文件失败的记录，在能正常启动的 Chrome 上也会出现。
	noise := "[1223/194856.359036:ERROR:third_party/crashpad/crashpad/util/file/file_io_posix.cc:145] open /sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq: No such file or directory (2)"
	cause := "GLib: creating thread 'gmain': Error creating thread: Resource temporarily unavailable"
	cases := map[string]struct {
		stderrTail string
		wantDetail string
	}{
		"cause before unrelated line": {stderrTail: cause + "\n" + noise, wantDetail: cause},
		"only unrelated lines":        {stderrTail: noise, wantDetail: ""},
		"blank lines are skipped":     {stderrTail: "\n" + noise + "\n\n", wantDetail: ""},
		"no output":                   {stderrTail: "  ", wantDetail: ""},
	}
	for name, tc := range cases {
		exitErr := &browserStartupExitError{exitErr: errors.New("exit status 1"), stderrTail: tc.stderrTail}
		if got := exitErr.Detail(); got != tc.wantDetail {
			t.Errorf("%s: Detail() = %q, want %q", name, got, tc.wantDetail)
		}
	}

	// 输出里没有能说明原因的行时，错误信息带上最后几行输出，而不是只显示其中一条。
	exitErr := &browserStartupExitError{exitErr: errors.New("exit status 1"), stderrTail: noise}
	if got := exitErr.Error(); !strings.Contains(got, "scaling_max_freq") {
		t.Errorf("Error() should include the browser output, got %q", got)
	}
	message := describeBrowserReadyFailure("/opt/chrome", 0, 0, exitErr)
	if !strings.Contains(message, "/opt/chrome") || !strings.Contains(message, "scaling_max_freq") {
		t.Errorf("describeBrowserReadyFailure() = %q", message)
	}
	// 有明确原因时显示原因。
	exitErr = &browserStartupExitError{exitErr: errors.New("exit status 1"), stderrTail: cause + "\n" + noise}
	message = describeBrowserReadyFailure("/opt/chrome", 0, 0, exitErr)
	if !strings.Contains(message, cause) || strings.Contains(message, "scaling_max_freq") {
		t.Errorf("describeBrowserReadyFailure() with a cause = %q", message)
	}
	// 完全没有输出时显示通用的提示。
	exitErr = &browserStartupExitError{exitErr: errors.New("exit status 1")}
	if message = describeBrowserReadyFailure("/opt/chrome", 0, 0, exitErr); !strings.Contains(message, "/opt/chrome") {
		t.Errorf("describeBrowserReadyFailure() without output = %q", message)
	}
}

// TestServeInstanceStderrAfterFailure 检查实例的浏览器退出后，日志接口仍能读到它退出前的错误输出。
// 浏览器启动失败时运行记录会被清除，输出必须另外保存，否则接口只返回空串。
func TestServeInstanceStderrAfterFailure(t *testing.T) {
	app := newServeTestApp(t)
	definition, err := instance.Instance{ID: "shop-stderr", Owner: "user-1"}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	definition.ProfileID = instance.ProfileIDFor(definition.ID)
	app.addServeDefinition(definition)
	profileID := definition.ProfileID

	if got := app.serveInstanceStderr(definition.ID); got != "" {
		t.Errorf("stderr before any start = %q, want empty", got)
	}

	// 实例运行中：进程没有退出，读取输出会阻塞，所以返回空串。
	app.browserMgr.Mutex.Lock()
	app.browserProcessMonitors[profileID] = newDetachedBrowserProcessMonitor()
	app.browserMgr.Mutex.Unlock()
	if got := app.serveInstanceStderr(definition.ID); got != "" {
		t.Errorf("stderr of a still-running browser = %q, want empty", got)
	}

	// 浏览器退出：运行记录被清除，输出转存到失败记录，接口可以读到它。
	exited := exitedMonitor("thread creation failed")
	app.browserMgr.Mutex.Lock()
	app.browserProcessMonitors[profileID] = exited
	app.markProfileStoppedLocked(profileID, app.browserMgr.Profiles[profileID])
	app.browserMgr.Mutex.Unlock()
	if got := app.serveInstanceStderr(definition.ID); got != "thread creation failed" {
		t.Errorf("stderr after exit = %q", got)
	}

	// 再次启动成功后，上一次失败的输出不再返回。
	app.discardFailedBrowserStderr(profileID)
	if got := app.serveInstanceStderr(definition.ID); got != "" {
		t.Errorf("stderr after a successful start = %q, want empty", got)
	}
}

// exitedMonitor 返回一个已经退出、带有指定错误输出的进程监控。
func exitedMonitor(stderr string) *browserProcessMonitor {
	monitor := newDetachedBrowserProcessMonitor()
	monitor.mu.Lock()
	monitor.result = browserProcessExitResult{Err: errors.New("exit status 1"), StderrTail: stderr}
	monitor.mu.Unlock()
	return monitor
}
