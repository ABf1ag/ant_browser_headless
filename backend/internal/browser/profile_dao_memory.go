package browser

import (
	"fmt"
	"sort"
	"sync"
)

// MemoryProfileDAO 把实例配置只保存在内存里。
//
// browser.Manager 在没有注入 ProfileDAO 时会把实例写回 config.yaml，
// 而 serve 模式以 instances/ 下的 YAML 文件作为实例定义的唯一来源，
// 所以用这个实现把"持久化"限制在进程内存中：写操作由加载器负责落到 YAML 文件。
type MemoryProfileDAO struct {
	mu       sync.RWMutex
	profiles map[string]*Profile
}

// NewMemoryProfileDAO 创建一个空的内存实例存储。
func NewMemoryProfileDAO() *MemoryProfileDAO {
	return &MemoryProfileDAO{profiles: make(map[string]*Profile)}
}

func cloneProfileForStore(profile *Profile) *Profile {
	if profile == nil {
		return nil
	}
	stored := *profile
	stored.FingerprintArgs = append([]string{}, profile.FingerprintArgs...)
	stored.LaunchArgs = append([]string{}, profile.LaunchArgs...)
	stored.LastLaunchArgs = append([]string{}, profile.LastLaunchArgs...)
	stored.Tags = append([]string{}, profile.Tags...)
	stored.Keywords = append([]string{}, profile.Keywords...)
	return &stored
}

// List 返回全部实例，按 profileId 排序，顺序稳定。
func (d *MemoryProfileDAO) List() ([]*Profile, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	list := make([]*Profile, 0, len(d.profiles))
	for _, profile := range d.profiles {
		if profile == nil || profile.DeletedAt != "" {
			continue
		}
		list = append(list, cloneProfileForStore(profile))
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ProfileId < list[j].ProfileId })
	return list, nil
}

// ListDeleted 返回回收站中的实例。serve 模式不使用回收站，始终为空。
func (d *MemoryProfileDAO) ListDeleted() ([]*Profile, error) {
	return nil, nil
}

// GetById 按 profileId 查询实例。
func (d *MemoryProfileDAO) GetById(profileId string) (*Profile, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	profile, ok := d.profiles[profileId]
	if !ok || profile == nil {
		return nil, fmt.Errorf("实例不存在: %s", profileId)
	}
	return cloneProfileForStore(profile), nil
}

// Upsert 写入或替换一个实例。
func (d *MemoryProfileDAO) Upsert(profile *Profile) error {
	return d.UpsertMany([]*Profile{profile})
}

// UpsertMany 批量写入实例。
func (d *MemoryProfileDAO) UpsertMany(profiles []*Profile) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, profile := range profiles {
		if profile == nil {
			continue
		}
		d.profiles[profile.ProfileId] = cloneProfileForStore(profile)
	}
	return nil
}

// Delete 删除实例。
func (d *MemoryProfileDAO) Delete(profileId string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.profiles, profileId)
	return nil
}

// SoftDelete 在 serve 模式下等同于删除。
func (d *MemoryProfileDAO) SoftDelete(profileId string, _ string) error {
	return d.Delete(profileId)
}

// Restore 在 serve 模式下没有回收站，实例不存在时返回错误。
func (d *MemoryProfileDAO) Restore(profileId string) error {
	return fmt.Errorf("实例不存在或不在回收站中: %s", profileId)
}

// ListExpiredDeleted 在 serve 模式下没有回收站，始终为空。
func (d *MemoryProfileDAO) ListExpiredDeleted(_ string) ([]*Profile, error) {
	return nil, nil
}
