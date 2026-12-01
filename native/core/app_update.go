package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

var nativeUpdateServer = ""

var nativeProjectURL = "https://github.com/XHXYT/guoapp_ohos"

var nativeAppVersionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+\+(\d+)$`)
var nativeInstallIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

type nativeUpdate struct {
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	URL       string `json:"url,omitempty"`
}

func nativeUpdateServers() []string {
	servers := []string{}
	for _, server := range strings.Split(nativeUpdateServer, ",") {
		if server = strings.TrimRight(strings.TrimSpace(server), "/"); server != "" {
			servers = append(servers, server)
		}
	}
	return servers
}

func nativeReleasePrefix() string {
	project := strings.TrimRight(strings.TrimSpace(nativeProjectURL), "/")
	if project == "" {
		return ""
	}
	return project + "/releases/"
}

func nativeAppBuildSlug() string { return "guoapp" }

func nativeAppBuildNumber(version string) (int, bool) {
	match := nativeAppVersionPattern.FindStringSubmatch(version)
	if match == nil {
		return 0, false
	}
	number, err := strconv.Atoi(match[1])
	return number, err == nil
}

func (engine *nativeEngine) installID() (string, error) {
	engine.installIDMu.Lock()
	defer engine.installIDMu.Unlock()
	path := filepath.Join(engine.directory, "install-id")
	if data, err := os.ReadFile(path); err == nil && nativeInstallIDPattern.Match(data) {
		return string(data), nil
	}
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	id := hex.EncodeToString(buffer)
	if err := writeNativeCacheFile(path, []byte(id)); err != nil {
		return "", err
	}
	return id, nil
}

func (engine *nativeEngine) reportUsage(ctx context.Context, version string) error {
	if _, valid := nativeAppBuildNumber(version); !valid {
		return errors.New("应用版本号无效")
	}
	servers := nativeUpdateServers()
	if len(servers) == 0 {
		return nil
	}
	id, err := engine.installID()
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]string{"id": id, "version": version, "platform": runtime.GOOS, "build": nativeAppBuildSlug()})
	if err != nil {
		return err
	}
	for _, server := range servers {
		if err = engine.postUsage(ctx, server, payload); err == nil || ctx.Err() != nil {
			return err
		}
	}
	return err
}

func (engine *nativeEngine) postUsage(ctx context.Context, server string, payload []byte) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/v1/ping", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := engine.downloader.client.Do(request)
	if err != nil {
		return err
	}
	response.Body.Close()
	if response.StatusCode/100 != 2 {
		return fmt.Errorf("使用统计失败：HTTP %d", response.StatusCode)
	}
	return nil
}

func (engine *nativeEngine) checkUpdate(ctx context.Context, version string) (nativeUpdate, error) {
	// 应用版本号 2.0.5+117 同样匹配 tag 模式，requireBuild 保证必须带构建号。
	current, valid := parseNativeVersion(version, nativeTagPattern, true)
	if !valid {
		return nativeUpdate{}, errors.New("应用版本号无效")
	}
	if len(nativeUpdateServers()) > 0 {
		return engine.checkUpdateViaServer(ctx, version, current.build)
	}
	return engine.checkUpdateViaReleases(ctx, current)
}

// 原更新服务器方案：编译时通过 UPDATE_SERVER_URL 注入更新服务器，
// 请求 GET /v1/latest 获取最新版本。
func (engine *nativeEngine) checkUpdateViaServer(ctx context.Context, version string, current int) (nativeUpdate, error) {
	servers := nativeUpdateServers()
	var latest nativeUpdate
	var err error
	for _, server := range servers {
		if latest, err = engine.fetchLatest(ctx, server); err == nil || ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		return nativeUpdate{}, fmt.Errorf("更新服务器请求失败：%w", err)
	}
	number, valid := nativeAppBuildNumber(latest.Version)
	if !valid {
		return nativeUpdate{}, errors.New("更新服务器没有返回有效的版本号")
	}
	if number <= current {
		return nativeUpdate{}, nil
	}
	prefix := nativeReleasePrefix()
	if prefix == "" {
		return nativeUpdate{}, errors.New("这个安装包没有配置项目地址，无法确认新版本的发布页")
	}
	if !strings.HasPrefix(latest.URL, prefix) {
		return nativeUpdate{}, errors.New("更新服务器返回的发布页不属于本项目，已忽略")
	}
	return nativeUpdate{Available: true, Version: latest.Version, URL: latest.URL}, nil
}

type nativeVersion struct {
	major, minor, patch, build int
	hasBuild                   bool
}

// 仓库 release tag 形如 v2.0.4、2.0.2、v2.0.5+118，构建号可省略。
var nativeTagPattern = regexp.MustCompile(`^[vV]?(\d+)\.(\d+)\.(\d+)(?:[+\-](\d+))?$`)

func parseNativeVersion(text string, pattern *regexp.Regexp, requireBuild bool) (nativeVersion, bool) {
	match := pattern.FindStringSubmatch(text)
	if match == nil {
		return nativeVersion{}, false
	}
	var version nativeVersion
	var err error
	if version.major, err = strconv.Atoi(match[1]); err != nil {
		return nativeVersion{}, false
	}
	if version.minor, err = strconv.Atoi(match[2]); err != nil {
		return nativeVersion{}, false
	}
	if version.patch, err = strconv.Atoi(match[3]); err != nil {
		return nativeVersion{}, false
	}
	if match[4] != "" {
		if version.build, err = strconv.Atoi(match[4]); err != nil {
			return nativeVersion{}, false
		}
		version.hasBuild = true
	} else if requireBuild {
		return nativeVersion{}, false
	}
	return version, true
}

func (version nativeVersion) text() string {
	if !version.hasBuild {
		return fmt.Sprintf("%d.%d.%d", version.major, version.minor, version.patch)
	}
	return fmt.Sprintf("%d.%d.%d+%d", version.major, version.minor, version.patch, version.build)
}

// candidate 是否比 baseline 新：先比语义化版本号，相同时比构建号。
// tag 不带构建号时不视为更新（如 v2.0.5 对 2.0.5+117）。
func nativeVersionNewer(candidate, baseline nativeVersion) bool {
	if candidate.major != baseline.major ||
		candidate.minor != baseline.minor ||
		candidate.patch != baseline.patch {
		return candidate.major > baseline.major ||
			(candidate.major == baseline.major && candidate.minor > baseline.minor) ||
			(candidate.major == baseline.major && candidate.minor == baseline.minor && candidate.patch > baseline.patch)
	}
	return candidate.hasBuild && baseline.hasBuild && candidate.build > baseline.build
}

func nativeRepoSlug() (string, error) {
	project := strings.TrimRight(strings.TrimSpace(nativeProjectURL), "/")
	project = strings.TrimPrefix(strings.TrimPrefix(project, "https://"), "http://")
	project = strings.TrimPrefix(project, "github.com/")
	parts := strings.Split(project, "/")
	if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
		return project, nil
	}
	return "", errors.New("这个安装包没有配置有效的仓库地址，无法检查更新")
}

type nativeGithubRelease struct {
	TagName    string `json:"tag_name"`
	HTMLURL    string `json:"html_url"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

// 仓库 release 方案：没有配置更新服务器时，直接校验本项目
// GitHub 仓库发布页的 release tag 版本号。
func (engine *nativeEngine) checkUpdateViaReleases(ctx context.Context, current nativeVersion) (nativeUpdate, error) {
	slug, err := nativeRepoSlug()
	if err != nil {
		return nativeUpdate{}, err
	}
	releases, err := engine.fetchGithubReleases(ctx, slug)
	if err != nil {
		return nativeUpdate{}, fmt.Errorf("获取仓库发布失败：%w", err)
	}
	var best nativeVersion
	var bestText string
	var bestURL string
	for _, release := range releases {
		if release.Draft {
			continue
		}
		tag, valid := parseNativeVersion(release.TagName, nativeTagPattern, false)
		if !valid {
			continue
		}
		if bestText == "" || nativeVersionNewer(tag, best) {
			best = tag
			bestText = tag.text()
			bestURL = release.HTMLURL
		}
	}
	if bestText == "" {
		return nativeUpdate{}, errors.New("仓库发布页没有有效的版本标签")
	}
	if !nativeVersionNewer(best, current) {
		return nativeUpdate{}, nil
	}
	prefix := nativeReleasePrefix()
	if prefix != "" && !strings.HasPrefix(bestURL, prefix) {
		return nativeUpdate{}, errors.New("仓库发布页地址不属于本项目，已忽略")
	}
	return nativeUpdate{Available: true, Version: bestText, URL: bestURL}, nil
}

func (engine *nativeEngine) fetchGithubReleases(ctx context.Context, slug string) ([]nativeGithubRelease, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://api.github.com/repos/"+slug+"/releases?per_page=30", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "guoapp")
	response, err := engine.downloader.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("检查更新失败：HTTP %d", response.StatusCode)
	}
	var releases []nativeGithubRelease
	return releases, json.NewDecoder(io.LimitReader(response.Body, 512<<10)).Decode(&releases)
}

func (engine *nativeEngine) fetchLatest(ctx context.Context, server string) (nativeUpdate, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/v1/latest", nil)
	if err != nil {
		return nativeUpdate{}, err
	}
	response, err := engine.downloader.client.Do(request)
	if err != nil {
		return nativeUpdate{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nativeUpdate{}, fmt.Errorf("检查更新失败：HTTP %d", response.StatusCode)
	}
	var latest nativeUpdate
	return latest, json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&latest)
}
