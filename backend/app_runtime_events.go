package backend

import (
	"ant-chrome/backend/internal/logger"
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// EnableHeadless 让后端以无 GUI 方式运行（ant-browser --headless）。
// 必须在 Start 之前调用。
//
// 约束：无头模式下 a.ctx 必须始终为 nil。后端里所有 Wails 运行时调用
// （对话框、EventsEmit、Quit）都以 "a.ctx != nil" 作为可用性判断，一旦拿到
// 非 nil 的普通 context，Wails 会直接 log.Fatalf 结束进程且不执行任何清理。
// 后台任务改用独立的根上下文，不再借用 a.ctx。
func (a *App) EnableHeadless() {
	if a == nil {
		return
	}
	a.headless = true
	a.headlessQuit = make(chan struct{})
}

// HeadlessQuit 返回一个 channel，后端请求退出进程时（ForceQuit 等）会被关闭。
// 仅在 EnableHeadless 之后有效，否则返回 nil。
func (a *App) HeadlessQuit() <-chan struct{} {
	if a == nil {
		return nil
	}
	return a.headlessQuit
}

// IsHeadless 报告当前进程是否以无 GUI 方式运行。
func (a *App) IsHeadless() bool {
	return a != nil && a.headless
}

func (a *App) setRuntimeContext(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	a.runtimeMu.Lock()
	if a.headless {
		// 无头：不保存运行时上下文，只准备后台任务的根上下文。
		a.ctx = nil
	} else {
		a.ctx = ctx
	}
	a.runtimeStopped = false
	a.backgroundTasksBlocked = false
	a.backgroundTaskCtx, a.backgroundTaskCancel = context.WithCancel(ctx)
	a.runtimeMu.Unlock()
}

func (a *App) stopRuntimeEvents() {
	a.runtimeMu.Lock()
	a.runtimeStopped = true
	a.backgroundTasksBlocked = true
	cancel := a.backgroundTaskCancel
	a.backgroundTaskCtx = nil
	a.backgroundTaskCancel = nil
	a.runtimeMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *App) startBackgroundTask(task func(context.Context)) error {
	if a == nil {
		return fmt.Errorf("应用未初始化")
	}
	if task == nil {
		return fmt.Errorf("后台任务不能为空")
	}

	a.runtimeMu.Lock()
	// 运行时上下文未建立：GUI 模式看 a.ctx，无头模式 a.ctx 恒为 nil，看后台任务上下文。
	if a.ctx == nil && !a.headless {
		a.runtimeMu.Unlock()
		return fmt.Errorf("应用上下文未初始化")
	}
	if a.runtimeStopped {
		a.runtimeMu.Unlock()
		return fmt.Errorf("应用正在关闭")
	}
	if a.backgroundTasksBlocked {
		a.runtimeMu.Unlock()
		return fmt.Errorf("应用正在维护")
	}
	if a.backgroundTaskCtx == nil || a.backgroundTaskCancel == nil {
		if a.headless {
			// 无头模式 a.ctx 恒为 nil，后台任务的根上下文不能从它派生。
			a.backgroundTaskCtx, a.backgroundTaskCancel = context.WithCancel(context.Background())
		} else {
			a.backgroundTaskCtx, a.backgroundTaskCancel = context.WithCancel(a.ctx)
		}
	}
	taskCtx := a.backgroundTaskCtx
	a.backgroundTasks.Add(1)
	a.runtimeMu.Unlock()

	go func() {
		defer a.backgroundTasks.Done()
		task(taskCtx)
	}()
	return nil
}

func (a *App) cancelBackgroundTasksAndWait() {
	if a == nil {
		return
	}
	a.runtimeMu.Lock()
	a.backgroundTasksBlocked = true
	cancel := a.backgroundTaskCancel
	a.backgroundTaskCtx = nil
	a.backgroundTaskCancel = nil
	a.runtimeMu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.waitBackgroundTasks()
}

func (a *App) resumeBackgroundTasks() {
	if a == nil {
		return
	}
	a.runtimeMu.Lock()
	if !a.runtimeStopped {
		a.backgroundTasksBlocked = false
	}
	a.runtimeMu.Unlock()
}

// backgroundTaskWaitTimeout 是关闭/维护流程等待后台任务的上限。
// 后台任务（典型是代理测速扫描：每个代理都要拉起一个 sing-box/xray 内核进程）
// 在 ctx 取消后仍可能把整轮队列跑完，无上限等待会让「退出应用」被拖到数分钟。
// 超时只记录告警并继续关闭流程，不阻塞退出。
const backgroundTaskWaitTimeout = 8 * time.Second

// waitGroupWithTimeout 等待 wg 归零，最多等 timeout；返回 false 表示超时。
func waitGroupWithTimeout(wg *sync.WaitGroup, timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}

func (a *App) waitBackgroundTasks() {
	if a == nil {
		return
	}
	if !waitGroupWithTimeout(&a.backgroundTasks, backgroundTaskWaitTimeout) {
		logger.New("App").Warn("等待后台任务超时，继续关闭流程",
			logger.F("timeout", backgroundTaskWaitTimeout.String()))
	}
}

func (a *App) emitRuntimeEvent(eventName string, optionalData ...interface{}) {
	a.emitRuntimeEventWithContext(nil, eventName, optionalData...)
}

func (a *App) emitRuntimeEventWithContext(ctx context.Context, eventName string, optionalData ...interface{}) {
	if a == nil {
		return
	}
	a.runtimeMu.RLock()
	defer a.runtimeMu.RUnlock()
	if a.runtimeStopped {
		return
	}
	if ctx == nil {
		ctx = a.ctx
	}
	if ctx == nil {
		return
	}
	runtime.EventsEmit(ctx, eventName, optionalData...)
}

func (a *App) runtimeQuit() {
	if a == nil {
		return
	}
	if a.headless {
		// 无头模式没有 Wails 事件循环可以 Quit，改为通知入口进程结束等待。
		a.quitOnce.Do(func() {
			if a.headlessQuit != nil {
				close(a.headlessQuit)
			}
		})
		return
	}
	a.runtimeMu.RLock()
	ctx := a.ctx
	a.runtimeMu.RUnlock()
	if ctx != nil {
		runtime.Quit(ctx)
	}
}
