package backend

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type browserStartupExitError struct {
	exitErr    error
	stderrTail string
}

func (e *browserStartupExitError) Error() string {
	detail := e.Detail()
	if detail == "" {
		detail = browserStderrSummary(e.stderrTail, 5)
	}
	if detail == "" && e.exitErr != nil {
		detail = strings.TrimSpace(e.exitErr.Error())
	}
	if detail == "" {
		return "browser process exited before ready"
	}
	return fmt.Sprintf("browser process exited before ready: %s", detail)
}

// Detail 返回最能说明退出原因的一行错误输出，没有输出时返回空串。
//
// 不能直接取最后一行：Chrome 在退出前常常输出与失败无关的记录（例如崩溃报告组件读取
// 系统文件失败的 ERROR 行），它会排在真正的原因之后。这里跳过这些已知无关的行；
// 如果输出里全是没有说明文字的 ERROR 行，则合并显示最后几行，避免只看到其中一条。
func (e *browserStartupExitError) Detail() string {
	lines := stderrLines(e.stderrTail)
	for i := len(lines) - 1; i >= 0; i-- {
		if line := browserStderrCauseLine(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

// browserStderrCauseLine 把一行浏览器错误输出整理成可以显示的原因；这一行与启动失败无关时返回空串。
func browserStderrCauseLine(line string) string {
	line = strings.TrimSpace(line)
	if line == "" || isBrowserStderrNoise(line) {
		return ""
	}
	return line
}

// isBrowserStderrNoise 判断一行输出是否为与启动失败无关的记录。
func isBrowserStderrNoise(line string) bool {
	lower := strings.ToLower(line)
	for _, marker := range []string{
		// 崩溃报告组件读取系统文件失败，是 Chrome 在容器和部分虚拟机中的常见输出。
		"open /sys/devices/system/cpu/",
		// 调试协议的握手输出。
		"devtools listening on",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// browserStderrSummary 返回浏览器错误输出的最后几行，用 " | " 连接，用于在没有明确原因时提供线索。
func browserStderrSummary(tail string, maxLines int) string {
	lines := stderrLines(tail)
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, " | ")
}

func stderrLines(tail string) []string {
	if strings.TrimSpace(tail) == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(tail), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func newBrowserStartupExitError(result browserProcessExitResult) error {
	return &browserStartupExitError{
		exitErr:    result.Err,
		stderrTail: result.StderrTail,
	}
}

func describeChromeProcessStartError(chromeBinaryPath string, err error) string {
	raw := strings.TrimSpace(err.Error())
	lower := strings.ToLower(raw)

	switch {
	case strings.Contains(lower, "access is denied"),
		strings.Contains(lower, "permission denied"),
		strings.Contains(raw, "拒绝访问"):
		return fmt.Sprintf("实例启动失败：系统拒绝启动浏览器进程。可执行文件：%s。请检查文件权限、杀毒软件拦截，或尝试以管理员身份运行。", chromeBinaryPath)
	case strings.Contains(lower, "not a valid win32 application"),
		strings.Contains(raw, "不是有效的 win32 应用程序"),
		strings.Contains(raw, "不是有效的 Win32 应用程序"),
		strings.Contains(raw, "bad exe format"),
		strings.Contains(lower, "exec format error"),
		strings.Contains(lower, "cannot execute binary file"):
		return fmt.Sprintf("实例启动失败：当前浏览器内核与系统/架构不兼容。可执行文件：%s。请确认 Linux 环境使用的是对应架构的 Chrome 内核，而不是 Windows 可执行文件。", chromeBinaryPath)
	case strings.Contains(raw, "系统找不到指定的文件"),
		strings.Contains(lower, "file not found"),
		strings.Contains(lower, "no such file"),
		strings.Contains(lower, "cannot find the file"):
		return fmt.Sprintf("实例启动失败：浏览器可执行文件不存在。可执行文件：%s。请检查内核路径是否正确，或重新下载内核。", chromeBinaryPath)
	case strings.Contains(raw, "目录名称无效"),
		strings.Contains(lower, "directory name is invalid"):
		return fmt.Sprintf("实例启动失败：浏览器工作目录无效。当前目录：%s。请检查内核路径配置是否正确。", chromeBinaryPath)
	default:
		return fmt.Sprintf("实例启动失败：浏览器进程拉起失败。可执行文件：%s。原因：%s。请检查内核文件是否完整、启动参数是否正确，或是否被安全软件拦截。", chromeBinaryPath, raw)
	}
}

func describeBrowserReadyTimeout(debugPort int, timeout time.Duration) string {
	if debugPort <= 0 {
		return fmt.Sprintf("实例启动失败：浏览器进程已拉起，但在 %s 内未完成就绪，且未获取到调试端口。请检查内核文件是否完整、启动参数是否正确，或是否被安全软件拦截。", timeout.Round(time.Second))
	}
	return fmt.Sprintf("实例启动失败：浏览器进程已拉起，但在 %s 内未完成就绪，调试端口 %d 未就绪。请检查内核文件是否完整、启动参数是否正确，或是否被安全软件拦截。", timeout.Round(time.Second), debugPort)
}

func describeBrowserReadyFailure(chromeBinaryPath string, debugPort int, timeout time.Duration, err error) string {
	var exitErr *browserStartupExitError
	if errors.As(err, &exitErr) {
		// 浏览器的错误输出最能说明原因。有明确的原因行时显示它；输出里只有无法判断的记录时，
		// 把最后几行一起显示出来，避免只看到其中一条无关的记录。
		if detail := describeBrowserStderr(exitErr.stderrTail, exitErr.exitErr); detail != "" {
			return fmt.Sprintf("实例启动失败：浏览器进程在完成就绪前退出。可执行文件：%s。浏览器输出：%s。", chromeBinaryPath, detail)
		}
		return fmt.Sprintf("实例启动失败：浏览器进程在完成就绪前退出。可执行文件：%s。请检查内核文件是否完整、启动参数是否正确，或是否被安全软件拦截。", chromeBinaryPath)
	}
	return describeBrowserReadyTimeout(debugPort, timeout)
}

// describeBrowserStderr 把浏览器的错误输出整理成启动失败的原因，没有可用的输出时返回空串。
func describeBrowserStderr(stderrTail string, exitErr error) string {
	lines := stderrLines(stderrTail)
	for i := len(lines) - 1; i >= 0; i-- {
		if line := browserStderrCauseLine(lines[i]); line != "" {
			return line
		}
	}
	if len(lines) > 0 {
		return browserStderrSummary(strings.Join(lines, "\n"), 5)
	}
	if exitErr != nil {
		return strings.TrimSpace(exitErr.Error())
	}
	return ""
}
