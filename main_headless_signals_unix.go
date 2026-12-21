//go:build unix

package main

import (
	"os"
	"syscall"
)

// headlessSignals 是无头模式下会触发完整关闭的信号。
// 非 Windows 平台包含 SIGTERM：容器编排和 systemd 默认用它请求进程退出。
func headlessSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}
