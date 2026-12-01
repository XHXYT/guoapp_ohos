package core

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestInstallIDConcurrentInitialization(t *testing.T) {
	dir := t.TempDir()
	engine := &nativeEngine{directory: dir}

	const workers = 16
	ids := make([]string, workers)
	errs := make([]error, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			ids[index], errs[index] = engine.installID()
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d returned error: %v", i, err)
		}
		if !nativeInstallIDPattern.MatchString(ids[i]) {
			t.Fatalf("worker %d returned invalid id %q", i, ids[i])
		}
		if ids[i] != ids[0] {
			t.Fatalf("worker %d returned id %q, want %q", i, ids[i], ids[0])
		}
	}

	raw, err := os.ReadFile(filepath.Join(dir, "install-id"))
	if err != nil {
		t.Fatalf("read install-id: %v", err)
	}
	if string(raw) != ids[0] {
		t.Fatalf("disk install-id = %q, want %q", string(raw), ids[0])
	}
}

func TestParseNativeVersion(t *testing.T) {
	cases := []struct {
		text         string
		requireBuild bool
		valid        bool
		version      nativeVersion
	}{
		{text: "2.0.5+117", requireBuild: true, valid: true, version: nativeVersion{major: 2, minor: 0, patch: 5, build: 117, hasBuild: true}},
		{text: "2.0.5", requireBuild: true, valid: false},
		{text: "v2.0.4", requireBuild: false, valid: true, version: nativeVersion{major: 2, minor: 0, patch: 4}},
		{text: "2.0.2", requireBuild: false, valid: true, version: nativeVersion{major: 2, minor: 0, patch: 2}},
		{text: "v2.0.5+118", requireBuild: false, valid: true, version: nativeVersion{major: 2, minor: 0, patch: 5, build: 118, hasBuild: true}},
		{text: "v2.0.5-118", requireBuild: false, valid: true, version: nativeVersion{major: 2, minor: 0, patch: 5, build: 118, hasBuild: true}},
		{text: "release-1", requireBuild: false, valid: false},
		{text: "", requireBuild: false, valid: false},
		{text: "2.0", requireBuild: false, valid: false},
	}
	for _, item := range cases {
		version, valid := parseNativeVersion(item.text, nativeTagPattern, item.requireBuild)
		if valid != item.valid {
			t.Errorf("parseNativeVersion(%q, requireBuild=%v) valid = %v, want %v", item.text, item.requireBuild, valid, item.valid)
			continue
		}
		if valid && version != item.version {
			t.Errorf("parseNativeVersion(%q) = %+v, want %+v", item.text, version, item.version)
		}
	}
}

func TestNativeVersionNewer(t *testing.T) {
	current, valid := parseNativeVersion("2.0.5+117", nativeTagPattern, true)
	if !valid {
		t.Fatal("应用版本号解析失败")
	}
	cases := []struct {
		tag  string
		want bool
	}{
		{"v2.0.4", false},
		{"v2.0.5", false},
		{"v2.0.5+117", false},
		{"v2.0.5+118", true},
		{"v2.0.6", true},
		{"v2.1.0", true},
		{"v3.0.0", true},
		{"v2.0.4+999", false},
	}
	for _, item := range cases {
		tag, valid := parseNativeVersion(item.tag, nativeTagPattern, false)
		if !valid {
			t.Fatalf("标签 %q 解析失败", item.tag)
		}
		if got := nativeVersionNewer(tag, current); got != item.want {
			t.Errorf("nativeVersionNewer(%q) = %v, want %v", item.tag, got, item.want)
		}
	}
}

func TestNativeRepoSlug(t *testing.T) {
	slug, err := nativeRepoSlug()
	if err != nil {
		t.Fatalf("nativeRepoSlug: %v", err)
	}
	parts := strings.Split(slug, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		t.Fatalf("nativeRepoSlug 返回 %q，不是合法的仓库路径", slug)
	}
}
