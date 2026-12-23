//go:build !windows

package backend

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// setProcessGroup 让子进程成为新的进程组组长。之后对 -pid 发送信号可以作用于
// 整棵进程树（浏览器会派生渲染进程、GPU 进程等），暂停、恢复和结束都需要这一点。
func setProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// signalProcessGroup 向进程组 groupPID 发送信号 sig；groupPID 不大于 0 时不做任何事。
func signalProcessGroup(groupPID int, sig syscall.Signal) error {
	if groupPID <= 0 {
		return nil
	}
	return syscall.Kill(-groupPID, sig)
}

// pauseProcessGroup 冻结进程组。
func pauseProcessGroup(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return errors.New("进程不存在")
	}
	return pauseProcessGroupPID(cmd.Process.Pid)
}

// pauseProcessGroupPID 冻结以 pid 为组长的进程组。
func pauseProcessGroupPID(pid int) error {
	if pid <= 0 {
		return errors.New("进程不存在")
	}
	return signalProcessGroup(pid, syscall.SIGSTOP)
}

// resumeProcessGroup 解除进程组的暂停。
func resumeProcessGroup(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return errors.New("进程不存在")
	}
	return resumeProcessGroupPID(cmd.Process.Pid)
}

// resumeProcessGroupPID 解除以 pid 为组长的进程组的暂停。
func resumeProcessGroupPID(pid int) error {
	if pid <= 0 {
		return errors.New("进程不存在")
	}
	return signalProcessGroup(pid, syscall.SIGCONT)
}

// stopProcessGroupGracefully 先向进程组发送 SIGTERM，等待 grace 仍未退出再发送 SIGKILL。
// SIGTERM 让浏览器正常退出，登录状态和缓存得以完整写盘。
func stopProcessGroupGracefully(cmd *exec.Cmd, grace time.Duration) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return stopProcessGroupPIDGracefully(cmd.Process.Pid, grace)
}

// stopProcessGroupPIDGracefully 结束以 pid 为组长的进程组：先 SIGTERM，超时后 SIGKILL。
func stopProcessGroupPIDGracefully(pid int, grace time.Duration) error {
	if pid <= 0 {
		return nil
	}
	_ = signalProcessGroup(pid, syscall.SIGTERM)
	if processHasExited(pid, grace) {
		return nil
	}
	_ = signalProcessGroup(pid, syscall.SIGKILL)
	return nil
}

// processHasExited 等待进程 pid 退出，最多等待 timeout；返回是否在超时前退出。
func processHasExited(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		// 信号 0 只做存在性检查，不会影响进程。
		if err := syscall.Kill(pid, 0); err != nil {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// isProcessRunning 报告 pid 对应的进程是否存在（不做任何操作）。
func isProcessRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

// terminateProcessGroup 向进程组发送 SIGKILL。用于清理遗留进程。
func terminateProcessGroup(groupPID int) error {
	return signalProcessGroup(groupPID, syscall.SIGKILL)
}
