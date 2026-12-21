//go:build windows

package main

import "os"

// headlessSignals 是无头模式下会触发完整关闭的信号。
// Windows 没有 SIGTERM，只处理 Ctrl+C（Ctrl+Break 同样映射为 os.Interrupt）。
func headlessSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}
