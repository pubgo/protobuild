package protobuild

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/pubgo/funk/v2/assert"
	"github.com/pubgo/funk/v2/log"
	"github.com/pubgo/funk/v2/pathutil"
	"github.com/pubgo/protobuild/internal/shutil"
	"github.com/samber/lo"
)

// ProtocBuilder builds protoc commands for code generation.
type ProtocBuilder struct {
	includes []string
	vendor   string
	pwd      string
}

// NewProtocBuilder creates a new ProtocBuilder.
func NewProtocBuilder(includes []string, vendor, pwd string) *ProtocBuilder {
	return &ProtocBuilder{
		includes: includes,
		vendor:   vendor,
		pwd:      pwd,
	}
}

// BuildCommand builds a protoc command for the given config and proto path.
func (b *ProtocBuilder) BuildCommand(cfg *Config, protoPath string, files []string) *ProtocCommand {
	return &ProtocCommand{
		cfg:       cfg,
		protoPath: protoPath,
		files:     files,
		includes:  lo.Uniq(append(b.includes, cfg.Includes...)),
		vendor:    b.vendor,
		pwd:       b.pwd,
	}
}

// BuildDepsCommand builds the deps-stage (include_deps) command: files stay
// repo-root relative for include/exclude matching, but protoc args are
// spelled vendor-relative. protoc matches a relative argument against -I
// entries by string subpath, so an absolute -I can never strip one; only the
// vendor-relative spelling yields the correct canonical name for both
// relative and absolute vendor dirs.
func (b *ProtocBuilder) BuildDepsCommand(cfg *Config, files []string) *ProtocCommand {
	c := b.BuildCommand(cfg, b.vendor, files)
	c.argPrefixToStrip = vendorRelPath(b.vendor) + string(filepath.Separator)
	return c
}

// ProtocCommand represents a protoc command to execute.
type ProtocCommand struct {
	cfg              *Config
	protoPath        string
	files            []string
	includes         []string
	vendor           string
	pwd              string
	argPrefixToStrip string
}

// Execute runs the protoc commands.
func (c *ProtocCommand) Execute() error {
	mains, retags := c.build()

	logger := log.GetLogger("protobuild")
	for _, mainCmd := range mains {
		logger.Info().Msg(mainCmd)

		if err := shutil.Shell(mainCmd).Run(); err != nil {
			return fmt.Errorf("protoc failed: %w", err)
		}
	}

	// Run retag plugin after all main compilations to modify generated files
	for _, retagCmd := range retags {
		logger.Info().Bool(reTagPluginName, true).Msg(retagCmd)
		if err := shutil.Shell(retagCmd).Run(); err != nil {
			return fmt.Errorf("retag failed: %w", err)
		}
	}

	return nil
}

// pluginGroup is one protoc invocation: a plugin set and the files they apply to.
type pluginGroup struct {
	plugins []*plugin
	files   []string
}

// groupByFileFilter partitions files into groups keyed by which filtered plugins
// apply. Unfiltered plugins are common to every group. Group order follows
// first appearance in files (callers pass sorted lists). Files whose group
// would carry no plugins are dropped: no plugin, no invocation.
func groupByFileFilter(plugins []*plugin, files []string) []*pluginGroup {
	var plain []*plugin
	var aggregators []*plugin
	for _, plg := range plugins {
		if plg.HasFileFilter() {
			continue
		}
		if plg.Name == "doc" {
			// doc 的输出覆盖整个文件集：跟着分组跑会让后一组覆盖前一组产物
			aggregators = append(aggregators, plg)
			continue
		}
		plain = append(plain, plg)
	}

	result := make([]*pluginGroup, 0, len(files)+1)
	if len(files) > 0 {
		for _, agg := range aggregators {
			result = append(result, &pluginGroup{plugins: []*plugin{agg}, files: files})
		}
	}

	var keys []string
	groups := make(map[string]*pluginGroup)
	for _, f := range files {
		var matched []int
		for j, plg := range plugins {
			if plg.HasFileFilter() && plg.MatchFile(f) {
				matched = append(matched, j)
			}
		}
		if len(plain) == 0 && len(matched) == 0 {
			continue
		}

		// 组键按条目身份（索引）而非 Name：同名过滤条目是合法配置，须各归各组
		key := strings.Join(lo.Map(matched, func(j, _ int) string { return strconv.Itoa(j) }), "\x00")
		g, ok := groups[key]
		if !ok {
			matchedPlugins := make([]*plugin, 0, len(matched))
			for _, j := range matched {
				matchedPlugins = append(matchedPlugins, plugins[j])
			}
			// 不能 append(plain, ...)：plain 背底数组会在组间被覆写
			g = &pluginGroup{plugins: slices.Concat(plain, matchedPlugins)}
			groups[key] = g
			keys = append(keys, key)
		}
		g.files = append(g.files, f)
	}

	for _, k := range keys {
		result = append(result, groups[k])
	}
	return result
}

// renderGroup renders one protoc invocation: base + plugin args + file list.
func (c *ProtocCommand) renderGroup(base string, plugins []*plugin, protoFiles string) (main, retag string) {
	var pluginArgs, retagArgs strings.Builder

	for _, plg := range plugins {
		args := c.buildPluginArgs(plg)

		if plg.Name == reTagPluginName {
			retagArgs.WriteString(args)
		} else {
			pluginArgs.WriteString(args)
		}
	}

	main = base + pluginArgs.String() + " " + protoFiles
	if retagArgs.Len() > 0 {
		retag = base + retagArgs.String() + " " + protoFiles
	}

	return
}

// build constructs the protoc command strings. Directories without filtered
// plugins keep the legacy single glob invocation; filtered plugins split the
// directory into one invocation per plugin-set signature.
func (c *ProtocCommand) build() (mains, retags []string) {
	includes := lo.Uniq(append(c.includes, c.vendor, c.pwd))

	// Build base command with includes
	var base strings.Builder
	base.WriteString("protoc")
	for _, inc := range includes {
		base.WriteString(fmt.Sprintf(" -I %s", inc))
	}

	runPlugins := lo.Filter(c.cfg.Plugins, func(p *plugin, _ int) bool {
		return !p.SkipRun
	})

	if !lo.ContainsBy(runPlugins, func(p *plugin) bool { return p.HasFileFilter() }) {
		main, retag := c.renderGroup(base.String(), runPlugins, filepath.Join(c.protoPath, "*.proto"))
		mains = append(mains, main)
		if retag != "" {
			retags = append(retags, retag)
		}
		return mains, retags
	}

	for _, g := range groupByFileFilter(runPlugins, c.files) {
		quoted := make([]string, len(g.files))
		for i, f := range g.files {
			arg := strings.TrimPrefix(f, c.argPrefixToStrip)
			// 显式文件列表经 /bin/sh -c 重解析，须逐个加引号（glob 展开不受元字符影响，legacy 路径无需处理）
			quoted[i] = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
		}
		main, retag := c.renderGroup(base.String(), g.plugins, strings.Join(quoted, " "))
		if main != "" {
			mains = append(mains, main)
		}
		if retag != "" {
			retags = append(retags, retag)
		}
	}

	return
}

// buildPluginArgs builds command arguments for a single plugin.
func (c *ProtocCommand) buildPluginArgs(plg *plugin) string {
	var args strings.Builder
	name := plg.Name

	// Plugin path
	if plg.Path != "" {
		plgPath := assert.Must1(exec.LookPath(plg.Path))
		assert.If(pathutil.IsNotExist(plgPath), "plugin path not found: %s", plgPath)
		args.WriteString(fmt.Sprintf(" --plugin=protoc-gen-%s=%s", name, plgPath))
	}

	// Output directory
	out := c.resolveOutputDir(plg)
	assert.Exit(pathutil.IsNotExistMkDir(out))

	// Build options
	opts := c.buildPluginOpts(plg, out)

	// Handle wrapper plugins (shell/docker)
	if plg.Shell != "" || plg.Docker != "" {
		opts = append(opts, "__wrapper="+name)
		wrapperPath := assert.Must1(exec.LookPath("protobuild"))
		args.WriteString(fmt.Sprintf(" --plugin=protoc-gen-%s=%s", name, wrapperPath))
	}

	// Handle retag plugin specially - run after main compilation to modify generated files
	if name == reTagPluginName {
		args.WriteString(fmt.Sprintf(" --%s_out=%s", name, out))
		if len(opts) > 0 {
			filteredOpts := c.filterExcludedOpts(opts, plg.ExcludeOpts)
			if len(filteredOpts) > 0 {
				args.WriteString(fmt.Sprintf(" --%s_opt=%s", name, strings.Join(filteredOpts, ",")))
			}
		}
		return args.String()
	}

	// Output
	args.WriteString(fmt.Sprintf(" --%s_out=%s", name, out))

	// Options
	if len(opts) > 0 {
		filteredOpts := c.filterExcludedOpts(opts, plg.ExcludeOpts)
		if len(filteredOpts) > 0 {
			args.WriteString(fmt.Sprintf(" --%s_opt=%s", name, strings.Join(filteredOpts, ",")))
		}
	}

	return args.String()
}

// resolveOutputDir determines the output directory for a plugin.
func (c *ProtocCommand) resolveOutputDir(plg *plugin) string {
	// Special handling for doc plugin
	if plg.Name == "doc" {
		out := filepath.Join(plg.Out, c.protoPath)
		assert.Must(pathutil.IsNotExistMkDir(out))
		return out
	}

	if plg.Out != "" {
		return plg.Out
	}

	if c.cfg.BasePlugin != nil && c.cfg.BasePlugin.Out != "" {
		return c.cfg.BasePlugin.Out
	}

	return "."
}

// buildPluginOpts builds the options for a plugin.
func (c *ProtocCommand) buildPluginOpts(plg *plugin, out string) []string {
	opts := append(plg.Opt, plg.Opts...)

	// Add base paths option if not set
	hasPath := lo.ContainsBy(opts, func(opt string) bool {
		return strings.HasPrefix(opt, "paths=")
	})
	if !hasPath && c.cfg.BasePlugin != nil && c.cfg.BasePlugin.Paths != "" && !plg.SkipBase {
		opts = append(opts, fmt.Sprintf("paths=%s", c.cfg.BasePlugin.Paths))
	}

	// Add base module option if not set
	hasModule := lo.ContainsBy(opts, func(opt string) bool {
		return strings.HasPrefix(opt, "module=")
	})
	if !hasModule && c.cfg.BasePlugin != nil && c.cfg.BasePlugin.Module != "" && !plg.SkipBase {
		opts = append(opts, fmt.Sprintf("module=%s", c.cfg.BasePlugin.Module))
	}

	return opts
}

// filterExcludedOpts filters out excluded options.
func (c *ProtocCommand) filterExcludedOpts(opts []string, excludes pluginOpts) []string {
	return lo.Filter(opts, func(opt string, _ int) bool {
		return !lo.ContainsBy(excludes, func(ex string) bool {
			return strings.HasPrefix(opt, ex)
		})
	})
}
