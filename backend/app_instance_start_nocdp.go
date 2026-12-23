package backend

import (
	"strings"
	"time"
)

// browserProcessAliveWindow 是没有调试端口的实例启动后观察进程是否存活的时间。
// 浏览器因为参数错误、内核损坏等原因退出时，通常在这个时间内就会退出。
const browserProcessAliveWindow = 1500 * time.Millisecond

// waitForBrowserProcessAlive 等待一小段时间，确认浏览器进程在启动后没有立即退出。
// 没有调试端口的实例无法通过接口判断是否就绪，只能用进程存活作为"已启动"的标准。
func waitForBrowserProcessAlive(monitor *browserProcessMonitor, window time.Duration) bool {
	if monitor == nil {
		return false
	}
	deadline := time.Now().Add(window)
	for time.Now().Before(deadline) {
		if monitor.HasExited() {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
	return !monitor.HasExited()
}

// browserStartFailureHint 从浏览器的错误输出中取出最后几行，作为启动失败的提示。
func browserStartFailureHint(monitor *browserProcessMonitor) string {
	if monitor == nil {
		return ""
	}
	tail := strings.TrimSpace(monitor.Result().StderrTail)
	if tail == "" {
		return ""
	}
	lines := strings.Split(tail, "\n")
	if len(lines) > 5 {
		lines = lines[len(lines)-5:]
	}
	return "浏览器输出：" + strings.Join(lines, " | ")
}
