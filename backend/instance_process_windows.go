//go:build windows

package backend

import (
	"os/exec"
	"strconv"
	"time"
)

// setProcessGroup 在 Windows 上不需要设置进程组：结束进程时用 taskkill /T 结束整棵进程树。

// setProcessGroup 在 Windows 上不需要设置进程组：结束进程时用 taskkill /T 结束整棵进程树。
func setProcessGroup(cmd *exec.Cmd) {}

// pauseProcessGroup：Windows 没有对应 SIGSTOP 的通用做法，实例服务模式不支持在 Windows 上暂停实例。
func pauseProcessGroup(cmd *exec.Cmd) error {
	return errInstanceProcessControlUnsupported
}

// resumeProcessGroup：Windows 没有对应 SIGCONT 的通用做法，实例服务模式不支持在 Windows 上暂停实例。
func resumeProcessGroup(cmd *exec.Cmd) error {
	return errInstanceProcessControlUnsupported
}

// pauseProcessGroupPID：Windows 没有对应 SIGSTOP 的通用做法，实例服务模式不支持在 Windows 上暂停实例。
func pauseProcessGroupPID(pid int) error {
	return errInstanceProcessControlUnsupported
}

// resumeProcessGroupPID：Windows 没有对应 SIGCONT 的通用做法，实例服务模式不支持在 Windows 上暂停实例。
func resumeProcessGroupPID(pid int) error {
	return errInstanceProcessControlUnsupported
}

// stopProcessGroupPIDGracefully 在 Windows 上按进程树结束进程（先正常结束，再强制结束）。
func stopProcessGroupPIDGracefully(pid int, _ time.Duration) error {
	if pid <= 0 {
		return nil
	}
	for _, args := range [][]string{{"/PID", strconv.Itoa(pid), "/T"}, {"/F", "/PID", strconv.Itoa(pid), "/T"}} {
		cmd := exec.Command("taskkill", args...)
		hideWindow(cmd)
		if err := cmd.Run(); err == nil {
			if waitProcessExitWindows(pid, 3*time.Second) {
				return nil
			}
		}
	}
	return nil
}

// stopProcessGroupGracefully 在 Windows 上结束整棵进程树（先正常结束，再强制结束）。
func stopProcessGroupGracefully(cmd *exec.Cmd, grace time.Duration) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return stopProcessGroupPIDGracefully(cmd.Process.Pid, grace)
}

// isProcessRunning 报告 pid 对应的进程是否存在。
func isProcessRunning(pid int) bool {
	alive, err := isProcessAliveWindows(pid)
	return err == nil && alive
}

// terminateProcessGroup 在 Windows 上按进程树强制结束。
func terminateProcessGroup(pid int) error {
	if pid <= 0 {
		return nil
	}
	cmd := exec.Command("taskkill", "/F", "/PID", strconv.Itoa(pid), "/T")
	hideWindow(cmd)
	return cmd.Run()
}
