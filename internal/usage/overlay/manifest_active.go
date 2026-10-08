package overlay

// ManifestActive 只读报告 source 的导出设置是否仍由我方写在客户端配置里(托管清单用)。
// 不拿锁、不 reconcile、不写任何文件:manifest 经原子替换写入,读到的总是某个完整版本。
// manifest 读不了或解析失败时返回错误,调用方应当作「未知」,不能当成没有生效。
func (m *Manager) ManifestActive(source Source) (bool, error) {
	state, err := m.loadManifest(source)
	if err != nil {
		return false, err
	}
	return state != nil && state.Active, nil
}
