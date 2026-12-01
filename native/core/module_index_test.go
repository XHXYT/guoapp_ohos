package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestExtraModuleEntriesUsable(t *testing.T) {
	for _, entry := range moduleExtraIndexEntries {
		if !entry.usable() {
			t.Errorf("内置快照条目 %s 未通过索引校验", entry.ID)
		}
	}
}

func TestAppendExtraModuleEntriesDeduplicates(t *testing.T) {
	engine := &nativeEngine{
		trackedEntries: moduleExtraIndexEntries,
		trackedAt:      time.Now(),
	}
	base := []moduleIndexEntry{{ID: "hongguo", Name: "官方版本", API: moduleAPIVersion}}
	if merged := engine.appendExtraModuleEntries(context.Background(), base); len(merged) != len(base) {
		t.Errorf("与官方索引重复时应去重，得到 %d 条", len(merged))
	}
	if merged := engine.appendExtraModuleEntries(context.Background(), nil); len(merged) != len(moduleTrackedRepos) {
		t.Errorf("空索引应附加全部跟踪条目，得到 %d 条", len(merged))
	}
}

func TestTrackedModuleResolutionAndCache(t *testing.T) {
	manifest, err := json.Marshal(map[string]any{
		"id":          "hongguo",
		"name":        "红果",
		"version":     "9.9.9",
		"description": "短剧 · 漫剧 · AI 剧 · 听书",
		"api":         moduleAPIVersion,
	})
	if err != nil {
		t.Fatal(err)
	}
	code := []byte("module.exports = {};\n")
	manifestSum := sha256.Sum256(manifest)
	codeSum := sha256.Sum256(code)

	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		hits.Add(1)
		switch request.URL.Path {
		case "/hhhaieee/hongguo/main/" + moduleManifest, "/hhhaieee/hongguo/v9.9.9/" + moduleManifest:
			_, _ = writer.Write(manifest)
		case "/hhhaieee/hongguo/v9.9.9/" + moduleEntry:
			_, _ = writer.Write(code)
		default:
			http.NotFound(writer, request)
		}
	}))
	t.Cleanup(server.Close)

	previous := moduleFileAddresses
	moduleFileAddresses = []string{server.URL + "/%s/%s/%s"}
	t.Cleanup(func() { moduleFileAddresses = previous })

	engine := &nativeEngine{
		downloader:     &Downloader{cfg: Config{dataDir: t.TempDir()}, client: server.Client()},
		cacheDirectory: t.TempDir(),
	}
	entries := engine.trackedModuleEntries(context.Background())
	if len(entries) != 1 {
		t.Fatalf("解析出 %d 条跟踪条目", len(entries))
	}
	entry := entries[0]
	if entry.ID != "hongguo" || entry.Version != "9.9.9" || entry.Tag != "v9.9.9" {
		t.Fatalf("解析结果不符：%+v", entry)
	}
	if entry.SHA256[moduleManifest] != hex.EncodeToString(manifestSum[:]) ||
		entry.SHA256[moduleEntry] != hex.EncodeToString(codeSum[:]) {
		t.Fatalf("解析哈希不符：%+v", entry.SHA256)
	}
	if !entry.usable() {
		t.Fatalf("解析条目未通过校验：%+v", entry)
	}

	cached := engine.trackedModuleEntries(context.Background())
	if len(cached) != 1 || cached[0].Tag != entry.Tag {
		t.Fatalf("缓存条目不符：%+v", cached)
	}
	if hits.Load() != 3 {
		t.Fatalf("应缓存解析结果不再重复请求，实际请求 %d 次", hits.Load())
	}
}

func TestTrackedModuleFallsBackToSnapshot(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Error(writer, "unavailable", http.StatusBadGateway)
	}))
	t.Cleanup(server.Close)

	previous := moduleFileAddresses
	moduleFileAddresses = []string{server.URL + "/%s/%s/%s"}
	t.Cleanup(func() { moduleFileAddresses = previous })

	engine := &nativeEngine{
		downloader:     &Downloader{cfg: Config{dataDir: t.TempDir()}, client: server.Client()},
		cacheDirectory: t.TempDir(),
	}
	entries := engine.trackedModuleEntries(context.Background())
	if len(entries) != len(moduleExtraIndexEntries) || entries[0].Tag != "v1.0.15" {
		t.Fatalf("解析失败应回退内置快照，得到 %+v", entries)
	}
}
