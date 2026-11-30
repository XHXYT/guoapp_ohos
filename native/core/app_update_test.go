package core

import "testing"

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
			t.Errorf("tag %q 解析失败", item.tag)
			continue
		}
		if newer := nativeVersionNewer(tag, current); newer != item.want {
			t.Errorf("nativeVersionNewer(%q, 2.0.5+117) = %v, want %v", item.tag, newer, item.want)
		}
	}
}

func TestNativeRepoSlug(t *testing.T) {
	original := nativeProjectURL
	defer func() { nativeProjectURL = original }()
	cases := map[string]string{
		"https://github.com/XHXYT/guoapp_ohos":  "XHXYT/guoapp_ohos",
		"https://github.com/XHXYT/guoapp_ohos/": "XHXYT/guoapp_ohos",
		"github.com/a/b":                        "a/b",
		"https://example.com":                   "",
		"":                                      "",
	}
	for input, want := range cases {
		nativeProjectURL = input
		slug, err := nativeRepoSlug()
		if want == "" {
			if err == nil {
				t.Errorf("nativeRepoSlug(%q) 应当失败", input)
			}
			continue
		}
		if err != nil {
			t.Errorf("nativeRepoSlug(%q) 报错：%v", input, err)
			continue
		}
		if slug != want {
			t.Errorf("nativeRepoSlug(%q) = %q, want %q", input, slug, want)
		}
	}
}
