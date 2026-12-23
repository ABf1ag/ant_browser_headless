package backend

import (
	"sync"
	"time"
)

// instanceRuntimeState 是实例服务模式下每个实例在内存中保存的运行时信息。
// 这些信息不写入 YAML 文件，进程重启后清空。
type instanceRuntimeState struct {
	// Paused 表示实例的进程树已被冻结（SIGSTOP），内存中的状态仍然保留。
	Paused bool
	// PausedAt 是实例被暂停的时刻。
	PausedAt time.Time
	// PausedPID 是暂停时被冻结的进程组组长 pid，恢复时向它发送信号。
	PausedPID int
	// ResumedAt 是最近一次恢复（解除暂停）的时刻，用于给进程监控一段宽限时间：
	// 进程刚解冻时还来不及响应调试端口，这期间的探测失败不应算作实例退出。
	ResumedAt time.Time
	// LastActivityAt 是最近一次检测到活动（CDP 连接、接口调用、用户心跳）的时刻。
	LastActivityAt time.Time
}

// instanceStateTable 保存全部实例的运行时信息，按实例 id（与 profileId 相同）索引。
type instanceStateTable struct {
	mu      sync.RWMutex
	entries map[string]*instanceRuntimeState
}

func newInstanceStateTable() *instanceStateTable {
	return &instanceStateTable{entries: make(map[string]*instanceRuntimeState)}
}

// touch 把实例的最后活动时间更新为 now，实例没有记录时创建一条。
func (t *instanceStateTable) touch(id string, now time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.entryLocked(id).LastActivityAt = now
}

// setPaused 记录实例的暂停状态；paused 为 true 时记录暂停时刻和被冻结的进程组 pid。
func (t *instanceStateTable) setPaused(id string, paused bool, now time.Time, pid int) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	entry := t.entryLocked(id)
	entry.Paused = paused
	entry.PausedAt = now
	entry.PausedPID = pid
	if paused {
		entry.ResumedAt = time.Time{}
	} else {
		// 恢复之后重新开始计算闲置时间，并记下恢复时刻供进程监控使用。
		entry.ResumedAt = now
		entry.LastActivityAt = now
	}
}

// get 返回实例运行时信息的副本；实例没有记录时返回 nil。
func (t *instanceStateTable) get(id string) *instanceRuntimeState {
	if t == nil {
		return nil
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	entry := t.entries[id]
	if entry == nil {
		return nil
	}
	copied := *entry
	return &copied
}

// remove 删除实例的运行时信息。
func (t *instanceStateTable) remove(id string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.entries, id)
}

// each 对每个有记录的实例调用函数 fn（持读锁遍历，fn 内不要再访问本表）。
func (t *instanceStateTable) each(fn func(id string, state instanceRuntimeState)) {
	if t == nil {
		return
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	for id, entry := range t.entries {
		fn(id, *entry)
	}
}

func (t *instanceStateTable) entryLocked(id string) *instanceRuntimeState {
	entry := t.entries[id]
	if entry == nil {
		entry = &instanceRuntimeState{}
		t.entries[id] = entry
	}
	return entry
}
