package backend

import (
	"context"
	"testing"
	"time"
)

// 无头模式下运行时上下文必须保持为 nil：后端里所有 Wails 运行时调用都以
// "a.ctx != nil" 作为可用性判断，拿到普通 context 会让进程 log.Fatalf 退出。
func TestHeadlessKeepsRuntimeContextNil(t *testing.T) {
	app := NewApp(t.TempDir())
	app.EnableHeadless()

	// 入口传入的是普通 context，而不是 Wails 的运行时上下文。
	app.setRuntimeContext(context.Background())

	if app.ctx != nil {
		t.Fatal("headless app must not keep a runtime context")
	}
	if !app.IsHeadless() {
		t.Error("IsHeadless = false, want true")
	}
}

// GUI 模式的行为不能被无头改动影响：运行时上下文照常保存。
func TestGUIModeKeepsRuntimeContext(t *testing.T) {
	app := NewApp(t.TempDir())
	ctx := context.Background()

	app.setRuntimeContext(ctx)

	if app.ctx != ctx {
		t.Errorf("ctx = %v, want the context passed in", app.ctx)
	}
	if app.IsHeadless() {
		t.Error("IsHeadless = true, want false")
	}
}

// 无头模式下 a.ctx 为 nil，后台任务仍必须能启动，且拿到可取消的上下文。
func TestHeadlessBackgroundTasksStart(t *testing.T) {
	app := NewApp(t.TempDir())
	app.EnableHeadless()
	app.setRuntimeContext(context.Background())

	started := make(chan struct{})
	stopped := make(chan struct{})
	err := app.startBackgroundTask(func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		close(stopped)
	})
	if err != nil {
		t.Fatalf("startBackgroundTask: %v", err)
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("background task did not start")
	}

	app.stopRuntimeEvents()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("background task was not cancelled on stop")
	}
}

// 未经初始化（既非无头、也没有运行时上下文）时，后台任务照旧拒绝启动。
func TestBackgroundTaskRefusedWithoutRuntime(t *testing.T) {
	app := NewApp(t.TempDir())
	if err := app.startBackgroundTask(func(context.Context) {}); err == nil {
		t.Fatal("expected an error when the runtime is not initialized")
	}
}

// 无头模式下后端请求退出时，要通知入口而不是调用 Wails。
func TestHeadlessQuitNotifiesEntry(t *testing.T) {
	app := NewApp(t.TempDir())
	app.EnableHeadless()

	select {
	case <-app.HeadlessQuit():
		t.Fatal("quit channel closed before it was requested")
	default:
	}

	app.runtimeQuit()

	select {
	case <-app.HeadlessQuit():
	case <-time.After(2 * time.Second):
		t.Fatal("quit channel was not closed")
	}

	// 重复调用不能 panic（channel 只能关闭一次）。
	app.runtimeQuit()
}

func TestHeadlessQuitChannelIsNilInGUIMode(t *testing.T) {
	app := NewApp(t.TempDir())
	if app.HeadlessQuit() != nil {
		t.Fatal("GUI mode should not expose a quit channel")
	}
}

func TestStartupReadyReportsStartupState(t *testing.T) {
	app := NewApp(t.TempDir())
	if app.StartupReady() {
		t.Fatal("StartupReady = true before startup")
	}
	app.startupReady.Store(true)
	if !app.StartupReady() {
		t.Fatal("StartupReady = false after startup completed")
	}
}
