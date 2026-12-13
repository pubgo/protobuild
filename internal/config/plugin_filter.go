package config

import (
	"path/filepath"
	"strings"
)

// HasFileFilter reports whether the plugin declares include/exclude file filters.
func (p *Plugin) HasFileFilter() bool {
	return p != nil && (len(p.Include) > 0 || len(p.Exclude) > 0)
}

// MatchFile reports whether the plugin applies to the file (repo-root relative path).
// A plugin without filters applies to every file.
func (p *Plugin) MatchFile(file string) bool {
	if p == nil {
		return false
	}

	for _, e := range p.Exclude {
		if matchPattern(file, e) {
			return false
		}
	}

	if len(p.Include) == 0 {
		return true
	}

	for _, i := range p.Include {
		if matchPattern(file, i) {
			return true
		}
	}
	return false
}

// matchPattern 边界感知：精确文件或目录前缀（pattern v1 不误匹配 v1x）。
func matchPattern(file, pattern string) bool {
	file = filepath.Clean(file)
	pattern = filepath.Clean(pattern)
	return file == pattern || strings.HasPrefix(file, pattern+string(filepath.Separator))
}

// MatchPattern 导出边界感知模式匹配（精确文件或目录前缀）。
func MatchPattern(file, pattern string) bool {
	return matchPattern(file, pattern)
}
