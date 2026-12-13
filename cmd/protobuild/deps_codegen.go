package protobuild

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pubgo/funk/v2/pathutil"

	"github.com/pubgo/protobuild/internal/config"
)

// prepareDepsStage validates the include_deps configuration and strips
// vendor-subtree dirs from pluginMap BEFORE the root loop: with vendor nested
// under a root, the root stage would otherwise hand vendor files to plain
// plugins first, and stripping afterwards would be a dead call.
func prepareDepsStage(pluginMap map[string]*Config, cfg *Config) ([]*plugin, error) {
	if err := nestedDepsPluginsErr(cfg.Root); err != nil {
		return nil, err
	}
	enabled, err := enabledDepsPlugins(cfg.Plugins)
	if err != nil {
		return nil, err
	}
	if len(enabled) > 0 {
		stripVendorDirs(pluginMap, vendorRelPath(cfg.Vendor))
	}
	return enabled, nil
}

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

// vendorRelPath normalizes the vendor dir to a repo-root relative path.
// The anchor is the cwd at call time — protoc subprocesses inherit it, so
// file spellings and -I prefix stripping stay consistent even if the test
// harness (or a future caller) chdirs after startup. Absolute paths are
// symlink-resolved first: os.Getwd returns the physical path (e.g.
// /private/var vs /var on macOS) and filepath.Rel across mixed roots
// would produce garbage ../ chains.
func vendorRelPath(vendor string) string {
	if !filepath.IsAbs(vendor) {
		return vendor
	}
	if resolved, err := filepath.EvalSymlinks(vendor); err == nil {
		vendor = resolved
	}
	base, err := os.Getwd()
	if err != nil {
		base = pwd
	}
	if rel, err := filepath.Rel(base, vendor); err == nil {
		return rel
	}
	return vendor
}

// collectDepsProtoFiles collects .proto files under the vendor dir as
// repo-root relative paths. Well-known types (google/protobuf) and globally
// excluded paths never enter the universe: deps code generation must not
// produce artifacts for them regardless of configuration.
func collectDepsProtoFiles(vendor string, excludes []string) []string {
	vendorRel := vendorRelPath(vendor)
	if pathutil.IsNotExist(vendor) {
		return nil
	}

	var files []string
	_ = filepath.WalkDir(vendor, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".proto") {
			return err
		}

		rel := filepath.Join(vendorRel, strings.TrimPrefix(path, vendor))
		if config.MatchPattern(rel, filepath.Join(vendorRel, "google", "protobuf")) {
			return nil
		}
		for _, e := range excludes {
			if config.MatchPattern(rel, e) {
				return nil
			}
		}
		files = append(files, rel)
		return nil
	})
	slices.Sort(files)
	return files
}

// stripVendorDirs removes pluginMap entries under the vendor dir, so vendor
// files nested below a root dir are only generated through the deps stage.
func stripVendorDirs(pluginMap map[string]*Config, vendorRel string) {
	for dir := range pluginMap {
		if config.MatchPattern(dir, vendorRel) {
			delete(pluginMap, dir)
		}
	}
}

// runDepsGen generates code for vendor files with the enabled plugins.
// Files stay in repo-root relative spelling: protoc strips the matched -I
// prefix (vendor is declared before pwd), so the canonical name equals the
// vendor-relative path — the same semantics buf derives from module roots.
func runDepsGen(builder *ProtocBuilder, base *Config, enabled []*plugin, depFiles []string) error {
	if len(depFiles) == 0 {
		return fmt.Errorf("include_deps 已开启但 vendor(%s) 下无可产码 proto 文件：请先运行 protobuild vendor；google/protobuf WKT 不参与产码", base.Vendor)
	}
	if len(groupByFileFilter(enabled, depFiles)) == 0 {
		return fmt.Errorf("include_deps 插件的 include/exclude 未命中任何 vendor 文件：vendor 文件按仓库根相对路径匹配（如 %s/<dep>/x.proto），请检查 include 模式", base.Vendor)
	}
	cfg := &Config{BasePlugin: base.BasePlugin, Plugins: enabled}
	return builder.BuildDepsCommand(cfg, depFiles).Execute()
}
