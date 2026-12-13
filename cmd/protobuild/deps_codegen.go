package protobuild

import (
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/pubgo/funk/v2/pathutil"
)

// enabledDepsPlugins returns the plugins with include_deps enabled.
// A plugin without include/exclude filters would match every vendor file,
// so that configuration is rejected.
func enabledDepsPlugins(plugins []*plugin) ([]*plugin, error) {
	var enabled []*plugin
	for _, p := range plugins {
		if !p.IncludeDeps {
			continue
		}
		if !p.HasFileFilter() {
			return nil, fmt.Errorf("插件 %s: include_deps 需搭配 include/exclude（相对仓库根，vendor 路径亦可），否则会匹配全部 deps 文件", p.Name)
		}
		enabled = append(enabled, p)
	}
	return enabled, nil
}

// nestedDepsPluginsErr rejects include_deps declared inside nested
// protobuf.plugin.yaml files: the vendor file universe is repo-global and
// directory-scoped plugin configs replace plugins wholesale, so the
// top-level protobuf.yaml is the only place include_deps may be declared.
func nestedDepsPluginsErr(roots []string) error {
	for _, root := range roots {
		if pathutil.IsNotExist(root) {
			continue
		}

		if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				return nil
			}

			cfgPath := filepath.Join(path, protoPluginCfg)
			if !pathutil.IsExist(cfgPath) {
				return nil
			}

			for _, p := range parsePluginConfig(cfgPath).Plugins {
				if p.IncludeDeps {
					return fmt.Errorf("%s: 插件 %s 的 include_deps 仅支持在顶层 protobuf.yaml 声明", cfgPath, p.Name)
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}
