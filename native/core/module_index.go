package core

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	moduleIndexFormat  = 1
	moduleIndexBytes   = 1 << 20
	moduleFetchTimeout = 10 * time.Second
)

var (
	moduleIndexAddresses = []string{
		"https://raw.githubusercontent.com/guoapp-modules/index/main/index.json",
		"https://cdn.jsdelivr.net/gh/guoapp-modules/index@main/index.json",
		"https://fastly.jsdelivr.net/gh/guoapp-modules/index@main/index.json",
		"https://testingcf.jsdelivr.net/gh/guoapp-modules/index@main/index.json",
		"https://gh-proxy.org/https://raw.githubusercontent.com/guoapp-modules/index/main/index.json",
		"https://gh-proxy.com/https://raw.githubusercontent.com/guoapp-modules/index/main/index.json",
		"https://edgeone.gh-proxy.org/https://raw.githubusercontent.com/guoapp-modules/index/main/index.json",
		"https://ghfast.top/https://raw.githubusercontent.com/guoapp-modules/index/main/index.json",
	}
	moduleFileAddresses = []string{
		"https://raw.githubusercontent.com/%s/%s/%s",
		"https://cdn.jsdelivr.net/gh/%s@%s/%s",
		"https://fastly.jsdelivr.net/gh/%s@%s/%s",
		"https://testingcf.jsdelivr.net/gh/%s@%s/%s",
		"https://gh-proxy.org/https://raw.githubusercontent.com/%s/%s/%s",
		"https://gh-proxy.com/https://raw.githubusercontent.com/%s/%s/%s",
		"https://edgeone.gh-proxy.org/https://raw.githubusercontent.com/%s/%s/%s",
		"https://ghfast.top/https://raw.githubusercontent.com/%s/%s/%s",
	}
	moduleIndexRepo = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)
	moduleIndexTag  = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)
	moduleIndexHash = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type moduleIndexEntry struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	Description string            `json:"description"`
	API         int               `json:"api"`
	Adult       bool              `json:"adult"`
	Repo        string            `json:"repo"`
	Tag         string            `json:"tag"`
	SHA256      map[string]string `json:"sha256"`
	Bundled     bool              `json:"bundled,omitempty"`
}

func (entry moduleIndexEntry) usable() bool {
	return entry.API == moduleAPIVersion && moduleIDPattern.MatchString(entry.ID) && strings.TrimSpace(entry.Name) != "" &&
		moduleIndexRepo.MatchString(entry.Repo) && moduleIndexTag.MatchString(entry.Tag) &&
		moduleIndexHash.MatchString(entry.SHA256[moduleManifest]) && moduleIndexHash.MatchString(entry.SHA256[moduleEntry])
}

func parseModuleIndex(raw []byte) ([]moduleIndexEntry, error) {
	var index struct {
		Format  int                `json:"format"`
		Modules []moduleIndexEntry `json:"modules"`
	}
	if err := json.Unmarshal(raw, &index); err != nil {
		return nil, errors.New("索引格式无效")
	}
	if index.Format != moduleIndexFormat {
		return nil, fmt.Errorf("索引格式为第 %d 版，请更新应用", index.Format)
	}
	entries := []moduleIndexEntry{}
	for _, entry := range index.Modules {
		if entry.usable() {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// 官方索引之外随请求合并进在线仓库的附加模块。
// 红果已从官方索引撤回（Xanerix/guoapp#256），这里动态跟踪原仓库：
// main 分支 manifest 的版本号即最新 tag，按 tag 实时下载文件计算 sha256 生成条目，
// 解析失败时回退到下面的内置快照；上游重新收录时自动去重。
var moduleTrackedRepos = []moduleTrackedRepo{
	{ID: "hongguo", Repo: "hhhaieee/hongguo"},
}

const moduleTrackCacheTTL = time.Hour

// 内置快照兜底：动态解析失败（仓库改名、网络不通等）时仍能展示并安装旧版。
var moduleExtraIndexEntries = []moduleIndexEntry{
	{
		ID:          "hongguo",
		Name:        "红果",
		Version:     "1.0.15",
		Description: "短剧 · 漫剧 · AI 剧 · 听书",
		API:         moduleAPIVersion,
		Repo:        "hhhaieee/hongguo",
		Tag:         "v1.0.15",
		SHA256: map[string]string{
			moduleManifest: "e545e8e0be485e1cb5f24ce9bc5bc91f82d46e79a286f267370235e154f039bd",
			moduleEntry:    "30d7aa8340472d939afadbd0b7529c951d8a4e46e393e7f541005283c0fb8141",
		},
	},
}

type moduleTrackedRepo struct {
	ID   string
	Repo string
}

func (engine *nativeEngine) trackedModuleEntries(ctx context.Context) []moduleIndexEntry {
	engine.trackedMu.Lock()
	defer engine.trackedMu.Unlock()
	if engine.trackedEntries == nil || time.Since(engine.trackedAt) >= moduleTrackCacheTTL {
		engine.trackedAt = time.Now()
		if entries, err := engine.resolveTrackedModules(ctx); err == nil {
			engine.trackedEntries = entries
		}
	}
	if engine.trackedEntries != nil {
		return engine.trackedEntries
	}
	return moduleExtraIndexEntries
}

func (engine *nativeEngine) resolveTrackedModules(ctx context.Context) ([]moduleIndexEntry, error) {
	entries := make([]moduleIndexEntry, 0, len(moduleTrackedRepos))
	for _, tracked := range moduleTrackedRepos {
		entry, err := engine.resolveTrackedModule(ctx, tracked)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (engine *nativeEngine) resolveTrackedModule(ctx context.Context, tracked moduleTrackedRepo) (moduleIndexEntry, error) {
	head, err := engine.fetchRepoFile(ctx, tracked.Repo, "main", moduleManifest, moduleManifestBytes)
	if err != nil {
		return moduleIndexEntry{}, err
	}
	var manifest struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Version     string `json:"version"`
		Description string `json:"description"`
		Adult       bool   `json:"adult"`
	}
	if err := json.Unmarshal(head, &manifest); err != nil {
		return moduleIndexEntry{}, fmt.Errorf("解析 %s 的 %s 失败", tracked.Repo, moduleManifest)
	}
	tag := "v" + manifest.Version
	if manifest.ID != tracked.ID || !moduleIndexTag.MatchString(tag) {
		return moduleIndexEntry{}, fmt.Errorf("%s 的 manifest 版本信息无效", tracked.Repo)
	}
	entry := moduleIndexEntry{
		ID:          manifest.ID,
		Name:        manifest.Name,
		Version:     manifest.Version,
		Description: manifest.Description,
		API:         moduleAPIVersion,
		Adult:       manifest.Adult,
		Repo:        tracked.Repo,
		Tag:         tag,
		SHA256:      map[string]string{},
	}
	for _, name := range []string{moduleManifest, moduleEntry} {
		data, err := engine.fetchRepoFile(ctx, tracked.Repo, tag, name, moduleEntryBytes)
		if err != nil {
			return moduleIndexEntry{}, err
		}
		sum := sha256.Sum256(data)
		entry.SHA256[name] = hex.EncodeToString(sum[:])
	}
	if !entry.usable() {
		return moduleIndexEntry{}, fmt.Errorf("%s 的 manifest 信息不完整", tracked.Repo)
	}
	return entry, nil
}

func (engine *nativeEngine) fetchRepoFile(ctx context.Context, repo, ref, name string, limit int) ([]byte, error) {
	var failures []string
	for _, pattern := range moduleFileAddresses {
		data, err := engine.fetchModuleResource(ctx, fmt.Sprintf(pattern, repo, ref, name), limit)
		if err == nil {
			return data, nil
		}
		failures = append(failures, err.Error())
	}
	return nil, fmt.Errorf("下载 %s 的 %s 失败：%s", repo, name, strings.Join(failures, "；"))
}

func (engine *nativeEngine) appendExtraModuleEntries(ctx context.Context, entries []moduleIndexEntry) []moduleIndexEntry {
	present := map[string]bool{}
	for _, entry := range entries {
		present[entry.ID] = true
	}
	for _, entry := range engine.trackedModuleEntries(ctx) {
		if !present[entry.ID] {
			entries = append(entries, entry)
		}
	}
	return entries
}

func (engine *nativeEngine) moduleIndex(ctx context.Context) ([]moduleIndexEntry, int, error) {
	var failures []string
	for mirror, address := range moduleIndexAddresses {
		raw, err := engine.fetchModuleResource(ctx, address, moduleIndexBytes)
		if err == nil {
			var entries []moduleIndexEntry
			if entries, err = parseModuleIndex(raw); err == nil {
				return engine.appendExtraModuleEntries(ctx, entries), mirror, nil
			}
		}
		failures = append(failures, err.Error())
	}
	return nil, 0, fmt.Errorf("读取模块索引失败：%s", strings.Join(failures, "；"))
}

func (engine *nativeEngine) moduleStore(ctx context.Context) (map[string]any, error) {
	entries, _, err := engine.moduleIndex(ctx)
	items := append(bundledIndexEntries(), entries...)
	result := map[string]any{"items": items}
	if err != nil {
		result["warning"] = err.Error()
	}
	return result, nil
}

func (engine *nativeEngine) indexedModulePackage(ctx context.Context, id string, bundled bool) ([]byte, error) {
	if bundled {
		modules, _ := readBundledModules()
		if modules[id].raw == nil {
			return nil, fmt.Errorf("安装包没有内置 %s", id)
		}
		return zipModuleFiles(modules[id].raw, modules[id].code)
	}
	entries, mirror, err := engine.moduleIndex(ctx)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.ID != id {
			continue
		}
		manifest, err := engine.fetchIndexedFile(ctx, entry, mirror, moduleManifest, moduleManifestBytes)
		if err != nil {
			return nil, err
		}
		code, err := engine.fetchIndexedFile(ctx, entry, mirror, moduleEntry, moduleEntryBytes)
		if err != nil {
			return nil, err
		}
		return zipModuleFiles(manifest, code)
	}
	return nil, fmt.Errorf("模块索引里没有 %s", id)
}

func (engine *nativeEngine) fetchIndexedFile(ctx context.Context, entry moduleIndexEntry, mirror int, name string, limit int) ([]byte, error) {
	var failures []string
	for offset := range moduleFileAddresses {
		pattern := moduleFileAddresses[(mirror+offset)%len(moduleFileAddresses)]
		data, err := engine.fetchModuleResource(ctx, fmt.Sprintf(pattern, entry.Repo, entry.Tag, name), limit)
		if err == nil {
			sum := sha256.Sum256(data)
			if hex.EncodeToString(sum[:]) == entry.SHA256[name] {
				return data, nil
			}
			err = errors.New("文件校验不符")
		}
		failures = append(failures, err.Error())
	}
	return nil, fmt.Errorf("下载 %s 的 %s 失败：%s", entry.Name, name, strings.Join(failures, "；"))
}

func (engine *nativeEngine) fetchModuleResource(ctx context.Context, address string, limit int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, moduleFetchTimeout)
	defer cancel()
	return engine.fetchLimited(ctx, address, limit)
}

func zipModuleFiles(manifest, code []byte) ([]byte, error) {
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	for _, file := range []struct {
		name string
		data []byte
	}{{moduleManifest, manifest}, {moduleEntry, code}} {
		writer, err := archive.Create(file.name)
		if err != nil {
			return nil, err
		}
		if _, err := writer.Write(file.data); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}
