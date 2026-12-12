package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestPlugin_MatchFile(t *testing.T) {
	tests := []struct {
		name   string
		plg    *Plugin
		file   string
		expect bool
	}{
		{
			name:   "nil plugin matches nothing",
			plg:    nil,
			file:   "proto/v1/a.proto",
			expect: false,
		},
		{
			name:   "no filter matches any file",
			plg:    &Plugin{Name: "go"},
			file:   "anywhere/anything.proto",
			expect: true,
		},
		{
			name:   "exact file include hit",
			plg:    &Plugin{Include: []string{"proto/v1/a.proto"}},
			file:   "proto/v1/a.proto",
			expect: true,
		},
		{
			name:   "exact file include miss",
			plg:    &Plugin{Include: []string{"proto/v1/a.proto"}},
			file:   "proto/v1/b.proto",
			expect: false,
		},
		{
			name:   "subtree prefix include hit",
			plg:    &Plugin{Include: []string{"proto/v1"}},
			file:   "proto/v1/a.proto",
			expect: true,
		},
		{
			name:   "boundary pattern v1 does not match v1x",
			plg:    &Plugin{Include: []string{"proto/v1"}},
			file:   "proto/v1x/a.proto",
			expect: false,
		},
		{
			name:   "exclude wins over include",
			plg:    &Plugin{Include: []string{"proto/v1"}, Exclude: []string{"proto/v1/b.proto"}},
			file:   "proto/v1/b.proto",
			expect: false,
		},
		{
			name:   "include hit not excluded",
			plg:    &Plugin{Include: []string{"proto/v1"}, Exclude: []string{"proto/v1/b.proto"}},
			file:   "proto/v1/a.proto",
			expect: true,
		},
		{
			name:   "exclude without include keeps rest",
			plg:    &Plugin{Exclude: []string{"proto/v1/testdata"}},
			file:   "proto/v1/frame.proto",
			expect: true,
		},
		{
			name:   "exclude without include drops excluded subtree",
			plg:    &Plugin{Exclude: []string{"proto/v1/testdata"}},
			file:   "proto/v1/testdata/x.proto",
			expect: false,
		},
		{
			name:   "dot-slash pattern cleaned like plain path",
			plg:    &Plugin{Include: []string{"./proto/v1/a.proto"}},
			file:   "proto/v1/a.proto",
			expect: true,
		},
		{
			name:   "dot-slash file cleaned like plain path",
			plg:    &Plugin{Include: []string{"proto/v1/a.proto"}},
			file:   "./proto/v1/a.proto",
			expect: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.plg.MatchFile(tt.file); got != tt.expect {
				t.Fatalf("MatchFile(%q) = %v, expect %v", tt.file, got, tt.expect)
			}
		})
	}
}

func TestPlugin_HasFileFilter(t *testing.T) {
	if (*Plugin)(nil).HasFileFilter() {
		t.Fatal("nil plugin should have no filter")
	}
	if (&Plugin{Name: "go"}).HasFileFilter() {
		t.Fatal("plain plugin should have no filter")
	}
	if !(&Plugin{Include: []string{"a.proto"}}).HasFileFilter() {
		t.Fatal("include counts as filter")
	}
	if !(&Plugin{Exclude: []string{"a.proto"}}).HasFileFilter() {
		t.Fatal("exclude counts as filter")
	}
}

func TestPlugin_FileFilterYamlRoundTrip(t *testing.T) {
	src := Plugin{Name: "es", Out: "gen", Include: []string{"x.proto"}, Exclude: []string{"y.proto"}}

	data, err := yaml.Marshal(&src)
	if err != nil {
		t.Fatal(err)
	}
	// 键名必须是单数 include/exclude（顶层 Config 已占用 includes/excludes）
	if !strings.Contains(string(data), "include:") || strings.Contains(string(data), "includes:") {
		t.Fatalf("yaml must use singular include key:\n%s", data)
	}
	if !strings.Contains(string(data), "exclude:") {
		t.Fatalf("yaml must use exclude key:\n%s", data)
	}

	var got Plugin
	if err := yaml.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Include) != 1 || got.Include[0] != "x.proto" {
		t.Fatalf("include round trip broken: %v", got.Include)
	}
	if len(got.Exclude) != 1 || got.Exclude[0] != "y.proto" {
		t.Fatalf("exclude round trip broken: %v", got.Exclude)
	}

	unset, err := yaml.Marshal(&Plugin{Name: "go"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(unset), "include:") {
		t.Fatalf("unset include leaked into yaml (omitempty broken):\n%s", unset)
	}
	if strings.Contains(string(unset), "exclude:") {
		t.Fatalf("unset exclude leaked into yaml (omitempty broken):\n%s", unset)
	}
}
