package downloader

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jun3372/docker-downloader/internal/registry"
)

func newTestManager(t *testing.T, s Settings, dbPath string) *Manager {
	t.Helper()
	if strings.TrimSpace(s.CacheDir) == "" || s.CacheDir == DefaultSettings().CacheDir {
		if dbPath != "" {
			s.CacheDir = filepath.Join(filepath.Dir(dbPath), "global-blob-cache")
		} else {
			s.CacheDir = filepath.Join(t.TempDir(), "global-blob-cache")
		}
	}
	return NewManager(s, dbPath)
}

// makeGzipLayer 生成一个真实可解压的 gzip tar layer，内部包含指定文件。
func makeGzipLayer(t *testing.T, files map[string]string) ([]byte, int64) {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, content := range files {
		hdr := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gw.Close()
	uncompressed := &bytes.Buffer{}
	gr, _ := gzip.NewReader(bytes.NewReader(buf.Bytes()))
	io.Copy(uncompressed, gr)
	return buf.Bytes(), int64(uncompressed.Len())
}

type fakeRegistry struct {
	t            *testing.T
	mu           sync.Mutex
	blobs        map[string][]byte
	manifests    map[string][]byte // key: repo + "|" + ref
	supportRange bool
	slowBlob     string // 若设置，该 digest 的流会缓慢输出以便测试暂停/继续
	gate         chan struct{}

	blobRequests atomic.Int64
	rangeCount   atomic.Int64
	failAll      atomic.Bool

	rangeStartsMu sync.Mutex
	rangeStarts   []int64
}

func (f *fakeRegistry) snapshotRangeStarts() []int64 {
	f.rangeStartsMu.Lock()
	defer f.rangeStartsMu.Unlock()
	return append([]int64(nil), f.rangeStarts...)
}

func (f *fakeRegistry) digest(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}

func (f *fakeRegistry) addImage(repo string, layers [][]byte, configContent []byte) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.blobs == nil {
		f.blobs = map[string][]byte{}
	}
	layerDescs := make([]map[string]any, 0, len(layers))
	for _, l := range layers {
		d := f.digest(l)
		f.blobs[d] = l
		layerDescs = append(layerDescs, map[string]any{
			"mediaType": "application/vnd.oci.image.layer.v1.tar+gzip",
			"digest":    d,
			"size":      len(l),
		})
	}
	cfgDigest := f.digest(configContent)
	f.blobs[cfgDigest] = configContent
	m := map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config": map[string]any{
			"mediaType": "application/vnd.oci.image.config.v1+json",
			"digest":    cfgDigest,
			"size":      len(configContent),
		},
		"layers": layerDescs,
	}
	mb, _ := json.Marshal(m)
	md := f.digest(mb)
	f.manifests = f.manifestsOf()
	f.manifests[repo+"|"+md] = mb
	return md
}

func (f *fakeRegistry) manifestsOf() map[string][]byte {
	if f.manifests == nil {
		f.manifests = map[string][]byte{}
	}
	return f.manifests
}

func (f *fakeRegistry) setIndex(repo, tag string, manifestDigests map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := make([]map[string]any, 0, len(manifestDigests))
	for plat, md := range manifestDigests {
		parts := strings.Split(plat, "/")
		mb := f.manifests[repo+"|"+md]
		list = append(list, map[string]any{
			"mediaType": "application/vnd.oci.image.manifest.v1+json",
			"digest":    md,
			"size":      len(mb),
			"platform":  map[string]string{"os": parts[0], "architecture": parts[1]},
		})
	}
	mb, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.index.v1+json",
		"manifests":     list,
	})
	f.manifestsOf()[repo+"|"+tag] = mb
}

func (f *fakeRegistry) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			json.NewEncoder(w).Encode(map[string]any{"token": "tok123", "expires_in": 300})
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok123" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+schemeHost(r)+`/token",service="fake"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if f.failAll.Load() {
			http.Error(w, "mirror broken", http.StatusInternalServerError)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()

		if strings.HasPrefix(r.URL.Path, "/v2/") && strings.Contains(r.URL.Path, "/manifests/") {
			idx := strings.Index(r.URL.Path, "/manifests/")
			repo := strings.TrimPrefix(r.URL.Path[:idx], "/v2/")
			refName := r.URL.Path[idx+len("/manifests/"):]
			mb, ok := f.manifests[repo+"|"+refName]
			if !ok {
				http.NotFound(w, r)
				return
			}
			var hdr struct{ MediaType string }
			json.Unmarshal(mb, &hdr)
			w.Header().Set("Content-Type", hdr.MediaType)
			w.Header().Set("Docker-Content-Digest", f.digest(mb))
			w.Write(mb)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v2/") && strings.Contains(r.URL.Path, "/blobs/") {
			idx := strings.Index(r.URL.Path, "/blobs/")
			d := r.URL.Path[idx+len("/blobs/"):]
			b, ok := f.blobs[d]
			if !ok {
				http.NotFound(w, r)
				return
			}
			f.blobRequests.Add(1)
			if f.supportRange {
				if rng := r.Header.Get("Range"); rng != "" {
					f.rangeCount.Add(1)
					startStr := strings.TrimPrefix(rng, "bytes=")
					parts := strings.SplitN(startStr, "-", 2)
					start, _ := strconv.ParseInt(parts[0], 10, 64)
					end := int64(len(b) - 1)
					if parts[1] != "" {
						end, _ = strconv.ParseInt(parts[1], 10, 64)
					}
					if start < 0 || start >= int64(len(b)) {
						w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
						return
					}
					if end >= int64(len(b)) {
						end = int64(len(b)) - 1
					}
					f.rangeStartsMu.Lock()
					f.rangeStarts = append(f.rangeStarts, start)
					f.rangeStartsMu.Unlock()

					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(b)))
					w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
					w.WriteHeader(http.StatusPartialContent)
					if f.slowBlob == d && f.gate != nil {
						total := end - start + 1
						head := total / 4
						if head == 0 {
							head = total
						}
						w.Write(b[start : start+head])
						if fl, ok := w.(http.Flusher); ok {
							fl.Flush()
						}
						select {
						case <-f.gate:
							w.Write(b[start+head : end+1])
						case <-r.Context().Done():
						}
						return
					}
					w.Write(b[start : end+1])
					return
				}
			}
			if f.slowBlob == d && f.gate != nil {
				// 先写一小段，等待 gate 或 ctx 取消后再写剩余部分
				w.Header().Set("Content-Length", strconv.Itoa(len(b)))
				w.WriteHeader(http.StatusOK)
				head := len(b) / 4
				if head == 0 {
					head = len(b)
				}
				w.Write(b[:head])
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				select {
				case <-f.gate:
					w.Write(b[head:])
				case <-r.Context().Done():
				}
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(b)))
			w.WriteHeader(http.StatusOK)
			w.Write(b)
			return
		}
		http.NotFound(w, r)
	})
}

func schemeHost(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func TestManagerEndToEnd(t *testing.T) {
	l1, _ := makeGzipLayer(t, map[string]string{"hello.txt": "hello world", "dir/a.txt": "abc"})
	l2, _ := makeGzipLayer(t, map[string]string{"etc/conf": "foo=bar"})

	fr := &fakeRegistry{t: t, supportRange: true}
	// 用大层（8MB 以上）触发分块下载路径；另附小层 l1
	cfg := []byte(`{"architecture":"amd64","os":"linux"}`)
	mdAMD := fr.addImage("library/nginx", [][]byte{l1, l2}, cfg)
	cfgARM := []byte(`{"architecture":"arm64","os":"linux"}`)
	mdARM := fr.addImage("library/nginx", [][]byte{l1}, cfgARM)
	fr.setIndex("library/nginx", "1.27", map[string]string{"linux/amd64": mdAMD, "linux/arm64": mdARM})

	// 第一个加速源全挂，验证故障转移
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer badSrv.Close()

	srv := httptest.NewServer(fr.handler())
	defer srv.Close()

	dir := t.TempDir()
	s := DefaultSettings()
	s.Mirrors = []string{badSrv.URL, srv.URL}
	s.WorkerPoolSize = 6
	s.MaxConcurrentTasks = 2
	s.ChunkThresholdMB = 4
	s.ChunkSizeMB = 4

	m := newTestManager(t, s, "")
	defer m.Close()

	created, err := m.CreateTasks("nginx:1.27", []string{"linux/amd64", "linux/arm64"}, dir, "")
	if err != nil || len(created) != 1 {
		t.Fatalf("多平台应合并为 1 个任务，返回 %d 个, err=%v", len(created), err)
	}
	if len(created[0].Platforms) != 2 || !strings.Contains(created[0].FilePath, "multi-arch") {
		t.Fatalf("任务平台信息或文件名不符: %+v", created[0])
	}

	var finalSnap Snapshot
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		finalSnap = m.computeSnapshot(time.Now())
		if len(finalSnap.Tasks) == 1 {
			st := finalSnap.Tasks[0].Status
			if st == StatusCompleted || st == StatusError {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(finalSnap.Tasks) != 1 || finalSnap.Tasks[0].Status != StatusCompleted {
		t.Fatalf("任务未完成: %+v", finalSnap.Tasks)
	}
	if finalSnap.Tasks[0].TotalLayers != 2 {
		// amd64 有 l1,l2 两层，arm64 与 amd64 共享 l1，因此唯一层为 2
		t.Errorf("唯一层计数应为 2，实际 %d", finalSnap.Tasks[0].TotalLayers)
	}
	verifyMultiArchOCITar(t, finalSnap.Tasks[0].FilePath, "nginx:1.27", []string{"linux/amd64", "linux/arm64"})
}

func verifyMultiArchOCITar(t *testing.T, tarPath, wantRepoTag string, wantPlatforms []string) {
	t.Helper()
	f, err := os.Open(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	files := map[string][]byte{}
	tr := tar.NewReader(f)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		files[hdr.Name] = b
	}
	layout, ok := files["oci-layout"]
	if !ok || !strings.Contains(string(layout), "1.0.0") {
		t.Fatal("缺少有效 oci-layout 文件")
	}
	rootData, ok := files["index.json"]
	if !ok {
		t.Fatal("缺少 index.json")
	}
	var rootIdx ociIndexDoc
	if err := json.Unmarshal(rootData, &rootIdx); err != nil || len(rootIdx.Manifests) != 1 {
		t.Fatalf("根 index.json 格式错误: %v", err)
	}
	rootDesc := rootIdx.Manifests[0]
	wantTag := wantRepoTag
	if slash, colon := strings.LastIndexByte(wantRepoTag, '/'), strings.LastIndexByte(wantRepoTag, ':'); colon > slash {
		wantTag = wantRepoTag[colon+1:]
	}
	if rootDesc.Annotations["org.opencontainers.image.ref.name"] != wantTag {
		t.Errorf("ref.name 注解不符（期望 tag %s）: %+v", wantTag, rootDesc.Annotations)
	}
	if !strings.HasSuffix(rootDesc.Annotations["io.containerd.image.name"], "/"+wantRepoTag) && rootDesc.Annotations["io.containerd.image.name"] != wantRepoTag {
		t.Errorf("io.containerd.image.name 注解不符: %+v", rootDesc.Annotations)
	}
	// 内层多架构 index blob
	childBlobPath := "blobs/sha256/" + strings.TrimPrefix(rootDesc.Digest, "sha256:")
	childBytes, ok := files[childBlobPath]
	if !ok {
		t.Fatalf("缺少内层 index blob: %s", childBlobPath)
	}
	if sha256DigestOf(childBytes) != rootDesc.Digest {
		t.Fatal("内层 index digest 与内容不匹配")
	}
	var childIdx ociIndexDoc
	if err := json.Unmarshal(childBytes, &childIdx); err != nil {
		t.Fatal(err)
	}
	if len(childIdx.Manifests) != len(wantPlatforms) {
		t.Fatalf("内层应有 %d 个平台，实际 %d", len(wantPlatforms), len(childIdx.Manifests))
	}
	platSet := map[string]bool{}
	for _, d := range childIdx.Manifests {
		if d.Platform == nil {
			t.Fatal("缺少 platform 字段")
		}
		platSet[d.Platform.OS+"/"+d.Platform.Architecture] = true

		// 校验 manifest blob
		mbPath := "blobs/sha256/" + strings.TrimPrefix(d.Digest, "sha256:")
		mb, ok := files[mbPath]
		if !ok || sha256DigestOf(mb) != d.Digest {
			t.Fatalf("manifest blob 缺失或 hash 不符: %s", mbPath)
		}
		var m registry.Manifest
		json.Unmarshal(mb, &m)
		// 校验 config blob
		cfgPath := "blobs/sha256/" + strings.TrimPrefix(m.Config.Digest, "sha256:")
		cb, ok := files[cfgPath]
		if !ok || sha256DigestOf(cb) != m.Config.Digest {
			t.Fatalf("config blob 缺失或 hash 不符: %s", cfgPath)
		}
		// 校验 layer blobs
		for _, l := range m.Layers {
			lp := "blobs/sha256/" + strings.TrimPrefix(l.Digest, "sha256:")
			lb, ok := files[lp]
			if !ok || sha256DigestOf(lb) != l.Digest {
				t.Fatalf("layer blob 缺失或 hash 不符: %s", lp)
			}
		}
	}
	for _, p := range wantPlatforms {
		if !platSet[p] {
			t.Errorf("tar 中缺少平台 %s（实际 %v）", p, platSet)
		}
	}
}

func verifyTar(t *testing.T, tarPath, wantRepoTag string, sampleLayer []byte, wantInnerSize int64) {
	t.Helper()
	f, err := os.Open(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tr := tar.NewReader(f)
	foundManifest := false
	layerFiles := 0
	wantLayerFiles := -1
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch hdr.Name {
		case "manifest.json":
			foundManifest = true
			b, _ := io.ReadAll(tr)
			var entries []saveManifestEntry
			if err := json.Unmarshal(b, &entries); err != nil {
				t.Fatalf("manifest.json 解析失败: %v", err)
			}
			if len(entries) != 1 || len(entries[0].RepoTags) == 0 || entries[0].RepoTags[0] != wantRepoTag {
				t.Errorf("RepoTags 不符: %+v want %s", entries, wantRepoTag)
			}
			wantLayerFiles = len(entries[0].Layers)
		default:
			if strings.HasSuffix(hdr.Name, "/layer.tar") {
				layerFiles++
				raw, err := io.ReadAll(io.LimitReader(tr, hdr.Size+1))
				if err != nil || int64(len(raw)) != hdr.Size {
					t.Fatalf("读取 layer.tar 失败 %s: %v", hdr.Name, err)
				}
				gr, err := gzip.NewReader(bytes.NewReader(raw))
				if err != nil {
					t.Fatalf("layer.tar 非有效 gzip 流 %s: %v", hdr.Name, err)
				}
				innerTR := tar.NewReader(gr)
				if _, err := innerTR.Next(); err != nil {
					t.Fatalf("layer.tar 内层 tar 无法读取: %v", err)
				}
				gr.Close()
			}
		}
	}
	if !foundManifest || wantLayerFiles < 0 || layerFiles != wantLayerFiles {
		t.Errorf("tar 结构不完整 manifest=%v layerFiles=%d want=%d", foundManifest, layerFiles, wantLayerFiles)
	}
	_ = sampleLayer
	_ = wantInnerSize
}

func TestChunkedDownloadAndRange(t *testing.T) {
	// 20MB 伪随机性数据分块下载并开启 Range
	big := make([]byte, 20<<20)
	for i := range big {
		big[i] = byte((i*31 + 7) & 0xff)
	}
	fr := &fakeRegistry{t: t, supportRange: true}
	cfg := []byte(`{"architecture":"amd64","os":"linux"}`)
	fr.addImage("library/big", [][]byte{big}, cfg)
	srv := httptest.NewServer(fr.handler())
	defer srv.Close()

	s := DefaultSettings()
	s.Mirrors = []string{srv.URL}
	s.WorkerPoolSize = 8
	m := newTestManager(t, s, "")
	defer m.Close()

	dir := t.TempDir()
	digest := "sha256:" + sha256Hex(big)
	pool := NewPool(8)
	defer pool.Close()
	err := m.downloadBlobChunked(context.Background(), pool, []string{srv.URL}, 0, "library/big", digest, int64(len(big)), dir, 3<<20, 2, 5*time.Second, nil)
	if err != nil {
		t.Fatalf("downloadBlobChunked 失败: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, registry.DigestHex(digest)))
	if err != nil || !bytes.Equal(got, big) {
		t.Fatalf("分块下载结果不一致: err=%v", err)
	}
	if fr.rangeCount.Load() < 7 {
		t.Errorf("应发起多个 Range 请求，实际 %d", fr.rangeCount.Load())
	}
}

func TestPauseAndResume(t *testing.T) {
	l1, _ := makeGzipLayer(t, map[string]string{"a.txt": strings.Repeat("Z", 50000)})
	fr := &fakeRegistry{t: t, supportRange: true, slowBlob: sha256DigestOf(l1), gate: make(chan struct{})}
	cfg := []byte(`{"architecture":"amd64","os":"linux"}`)
	md := fr.addImage("library/slow", [][]byte{l1}, cfg)
	fr.setIndex("library/slow", "1", map[string]string{"linux/amd64": md})
	srv := httptest.NewServer(fr.handler())
	defer srv.Close()

	s := DefaultSettings()
	s.Mirrors = []string{srv.URL}
	s.MaxConcurrentTasks = 1
	m := newTestManager(t, s, "")
	defer m.Close()

	dir := t.TempDir()
	created, err := m.CreateTasks("slow:1", []string{"linux/amd64"}, dir, "")
	if err != nil || len(created) != 1 {
		t.Fatal(err)
	}
	id := created[0].ID

	// 等到 downloading 且有部分字节落盘
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		info := m.GetTasks()[0]
		if info.Status == StatusDownloading && info.DownloadedBytes > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := m.PauseTask(id); err != nil {
		t.Fatal(err)
	}
	close(fr.gate) // 释放慢速流
	time.Sleep(200 * time.Millisecond)
	if st := m.GetTasks()[0].Status; st != StatusPaused {
		t.Fatalf("暂停后状态应为 paused，实际 %s err=%+v", st, m.GetTasks()[0])
	}
	if err := m.ResumeTask(id); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if st := m.GetTasks()[0].Status; st == StatusCompleted {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("恢复后未完成: %+v", m.GetTasks()[0])
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// makeLargeLayer 生成一个压缩后仍有较大体积的 gzip layer，便于测试暂停/断点续传。
func makeLargeLayer(t *testing.T) ([]byte, int64) {
	t.Helper()
	buf := make([]byte, 256*1024)
	// 确定性伪随机字节，降低 gzip 压缩率
	seed := uint32(123456789)
	for i := range buf {
		seed = seed*1664525 + 1013904223
		buf[i] = byte(seed >> 24)
	}
	return makeGzipLayer(t, map[string]string{"data.bin": string(buf)})
}

func waitPartBytes(t *testing.T, cacheDir string, minBytes int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		parts, _ := filepath.Glob(filepath.Join(cacheDir, "*.part"))
		for _, p := range parts {
			if st, err := os.Stat(p); err == nil && st.Size() >= minBytes {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("超时：未等到 .part 临时文件达到预期字节数")
}

func TestResumeAfterPauseNoOverlap(t *testing.T) {
	l1, innerSize := makeLargeLayer(t)
	fr := &fakeRegistry{t: t, supportRange: true, slowBlob: sha256DigestOf(l1), gate: make(chan struct{})}
	cfg := []byte(`{"architecture":"amd64","os":"linux"}`)
	md := fr.addImage("library/resume", [][]byte{l1}, cfg)
	fr.setIndex("library/resume", "1", map[string]string{"linux/amd64": md})
	srv := httptest.NewServer(fr.handler())
	defer srv.Close()

	s := DefaultSettings()
	s.CacheEnabled = true
	s.Mirrors = []string{srv.URL}
	s.MaxConcurrentTasks = 1
	dir := t.TempDir()
	settingsPath := filepath.Join(t.TempDir(), "app.db")
	m := newTestManager(t, s, settingsPath)
	defer m.Close()

	created, err := m.CreateTasks("resume:1", []string{"linux/amd64"}, dir, "")
	if err != nil || len(created) != 1 {
		t.Fatalf("CreateTasks: %v", err)
	}
	id := created[0].ID
	cacheDir := m.GetSettings().CacheDir
	waitPartBytes(t, cacheDir, 8*1024)

	// 连续快速暂停/恢复多轮，制造旧 goroutine 未退出即触发 Resume 的竞态场景
	for i := 0; i < 8; i++ {
		_ = m.PauseTask(id)
		_ = m.ResumeTask(id)
	}
	close(fr.gate) // 后续请求直接放行

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		info := m.GetTasks()[0]
		if info.Status == StatusCompleted {
			verifyTar(t, info.FilePath, "resume:1", l1, innerSize)
			foundResumeRange := false
			for _, st := range fr.snapshotRangeStarts() {
				if st > 0 {
					foundResumeRange = true
					break
				}
			}
			if !foundResumeRange {
				t.Fatal("未检测到从非 0 偏移发起的 Range 续传请求")
			}
			// 任务列表已持久化到 SQLite 数据库
			st, stErr := openStore(settingsPath)
			if stErr != nil {
				t.Fatalf("打开 SQLite 失败: %v", stErr)
			}
			recs, loadErr := st.loadTasks()
			_ = st.close()
			if loadErr != nil || len(recs) != 1 {
				t.Fatalf("SQLite 任务未持久化: recs=%d err=%v", len(recs), loadErr)
			}
			return
		}
		if info.Status == StatusError {
			t.Fatalf("续传过程中报错: %s", info.Error)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("快速暂停恢复后任务未完成: %+v", m.GetTasks()[0])
}

func TestRestartResumeFromPart(t *testing.T) {
	l1, innerSize := makeLargeLayer(t)
	gate := make(chan struct{})
	fr := &fakeRegistry{t: t, supportRange: true, slowBlob: sha256DigestOf(l1), gate: gate}
	cfg := []byte(`{"architecture":"amd64","os":"linux"}`)
	md := fr.addImage("library/reboot", [][]byte{l1}, cfg)
	fr.setIndex("library/reboot", "1", map[string]string{"linux/amd64": md})
	srv := httptest.NewServer(fr.handler())
	defer srv.Close()

	s := DefaultSettings()
	s.CacheEnabled = true
	s.Mirrors = []string{srv.URL}
	s.MaxConcurrentTasks = 1
	dir := t.TempDir()
	cfgDir := t.TempDir()
	settingsPath := filepath.Join(cfgDir, "app.db")

	m1 := newTestManager(t, s, settingsPath)
	created, err := m1.CreateTasks("reboot:1", []string{"linux/amd64"}, dir, "")
	if err != nil || len(created) != 1 {
		t.Fatalf("CreateTasks: %v", err)
	}
	cacheDir := m1.GetSettings().CacheDir
	waitPartBytes(t, cacheDir, 8*1024)
	m1.Close() // 模拟应用退出：持久化到 SQLite 并取消在途请求

	// 等待 m1 在途 goroutine 退出，避免两个 Manager 同时写同一 .part
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st := m1.GetTasks()[0].Status; st == StatusCanceled || st == StatusError {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(gate) // 重启后不再限速，快速下完

	beforeStarts := fr.snapshotRangeStarts()
	m2 := newTestManager(t, s, settingsPath)
	defer m2.Close()

	restored := m2.GetTasks()
	if len(restored) != 1 || restored[0].ID != created[0].ID {
		t.Fatalf("重启后未恢复任务: %+v", restored)
	}
	if restored[0].Status == StatusCompleted {
		t.Fatal("任务不应在重启前已完成")
	}
	if restored[0].TotalBytes <= 0 || restored[0].DownloadedBytes <= 0 {
		t.Fatalf("重启后应立即显示已下载的部分进度: total=%d dl=%d", restored[0].TotalBytes, restored[0].DownloadedBytes)
	}

	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		info := m2.GetTasks()[0]
		if info.Status == StatusCompleted {
			verifyTar(t, info.FilePath, "reboot:1", l1, innerSize)
			resumed := false
			for _, st := range fr.snapshotRangeStarts()[len(beforeStarts):] {
				if st > 0 {
					resumed = true
					break
				}
			}
			if !resumed {
				t.Fatal("重启后续传未发送非 0 偏移的 Range 请求，疑似从头重下")
			}
			return
		}
		if info.Status == StatusError {
			t.Fatalf("重启续传出错: %s", info.Error)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("重启后续传未在超时内完成: %+v", m2.GetTasks()[0])
}

func sha256DigestOf(b []byte) string {
	return "sha256:" + sha256Hex(b)
}

func TestLiveAlpineDownload(t *testing.T) {
	if os.Getenv("LIVE_TEST") != "1" {
		t.Skip("设置 LIVE_TEST=1 启用真实镜像源联网测试")
	}
	s := DefaultSettings()
	s.WorkerPoolSize = 8
	m := newTestManager(t, s, "")
	defer m.Close()
	pool := x509.NewCertPool()
	pemBytes, err := os.ReadFile("/etc/ssl/cert.pem")
	if err == nil {
		pool.AppendCertsFromPEM(pemBytes)
		m.client.SetRootCAs(pool)
	}

	dir := t.TempDir()
	plat := "linux/" + hostArchForTest()
	created, err := m.CreateTasks("alpine:latest", []string{plat}, dir, "")
	if err != nil || len(created) != 1 {
		t.Fatalf("CreateTasks: %v", err)
	}
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		info := m.GetTasks()[0]
		if info.Status == StatusCompleted {
			t.Logf("完成: %s (%d 字节), tag=%s", info.FilePath, info.TotalBytes, info.RepoTag)
			f, err := os.Open(info.FilePath)
			if err != nil {
				t.Fatal(err)
			}
			tr := tar.NewReader(f)
			var names []string
			for {
				h, err := tr.Next()
				if err != nil {
					break
				}
				names = append(names, h.Name)
			}
			f.Close()
			t.Logf("tar 条目: %v", names)
			return
		}
		if info.Status == StatusError {
			t.Fatalf("任务失败: %s", info.Error)
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatal("真实下载超时")
}

func hostArchForTest() string {
	return runtime.GOARCH
}

func TestSinglePlatformProducesDockerSaveTar(t *testing.T) {
	l1, _ := makeGzipLayer(t, map[string]string{"hello.txt": "single arch"})
	cfg := []byte(`{"architecture":"amd64","os":"linux"}`)
	fr := &fakeRegistry{t: t, supportRange: false}
	fr.addImage("library/nginx", [][]byte{l1}, cfg)
	md := ""
	for k := range fr.manifests {
		if strings.HasSuffix(k, "|"+sha256DigestOf(fr.manifests[k])) {
			// 找到 manifest 值本身
			mb := fr.manifests[k]
			for kk, vv := range fr.manifests {
				if string(vv) == string(mb) {
					md = strings.SplitN(kk, "|", 2)[1]
					break
				}
			}
		}
	}
	fr.setIndex("library/nginx", "1.27", map[string]string{"linux/amd64": md})
	srv := httptest.NewServer(fr.handler())
	defer srv.Close()

	s := DefaultSettings()
	s.Mirrors = []string{srv.URL}
	m := newTestManager(t, s, "")
	defer m.Close()
	dir := t.TempDir()
	created, err := m.CreateTasks("nginx:1.27", []string{"linux/amd64"}, dir, "")
	if err != nil || len(created) != 1 {
		t.Fatalf("创建失败: %v", err)
	}
	if strings.Contains(created[0].FilePath, "multi-arch") {
		t.Fatalf("单平台文件名不应含 multi-arch: %s", created[0].FilePath)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		info := m.GetTasks()[0]
		if info.Status == StatusCompleted {
			verifyTar(t, info.FilePath, "nginx:1.27", l1, 0)
			return
		}
		if info.Status == StatusError {
			t.Fatalf("失败: %s", info.Error)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("超时")
}

func TestLiveMultiArchAlpine(t *testing.T) {
	if os.Getenv("LIVE_TEST") != "1" {
		t.Skip("设置 LIVE_TEST=1 启用真实镜像源联网测试")
	}
	s := DefaultSettings()
	s.WorkerPoolSize = 8
	m := newTestManager(t, s, "")
	defer m.Close()
	pool := x509.NewCertPool()
	if pemBytes, err := os.ReadFile("/etc/ssl/cert.pem"); err == nil {
		pool.AppendCertsFromPEM(pemBytes)
		m.client.SetRootCAs(pool)
	}

	dir := t.TempDir()
	created, err := m.CreateTasks("alpine:latest", []string{"linux/amd64", "linux/arm64"}, dir, "")
	if err != nil || len(created) != 1 {
		t.Fatalf("多平台应创建 1 个任务: %v len=%d", err, len(created))
	}
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		info := m.GetTasks()[0]
		if info.Status == StatusCompleted {
			t.Logf("多架构打包完成: %s (%d 字节)", info.FilePath, info.TotalBytes)
			verifyMultiArchOCITar(t, info.FilePath, "alpine:latest", []string{"linux/amd64", "linux/arm64"})
			return
		}
		if info.Status == StatusError {
			t.Fatalf("任务失败: %s", info.Error)
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatal("真实多架构下载超时")
}

func TestAutoStartUnfinishedDisabled(t *testing.T) {
	l1, _ := makeLargeLayer(t)
	fr := &fakeRegistry{t: t, supportRange: true, slowBlob: sha256DigestOf(l1), gate: make(chan struct{})}
	cfg := []byte(`{"architecture":"amd64","os":"linux"}`)
	md := fr.addImage("library/noauto", [][]byte{l1}, cfg)
	fr.setIndex("library/noauto", "1", map[string]string{"linux/amd64": md})
	srv := httptest.NewServer(fr.handler())
	defer srv.Close()

	s := DefaultSettings()
	s.CacheEnabled = true
	s.Mirrors = []string{srv.URL}
	s.MaxConcurrentTasks = 1
	dir := t.TempDir()
	settingsPath := filepath.Join(t.TempDir(), "app.db")

	m1 := newTestManager(t, s, settingsPath)
	if _, err := m1.CreateTasks("noauto:1", []string{"linux/amd64"}, dir, ""); err != nil {
		t.Fatal(err)
	}
	waitPartBytes(t, m1.GetSettings().CacheDir, 8*1024)
	m1.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := m1.GetTasks()[0].Status
		if st == StatusCanceled || st == StatusError {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(fr.gate)

	s2 := s
	s2.AutoStartUnfinished = false
	m2 := newTestManager(t, s2, settingsPath)
	defer m2.Close()
	restored := m2.GetTasks()
	if len(restored) != 1 || restored[0].Status != StatusPaused {
		t.Fatalf("关闭启动后自动开始时，恢复任务应为 paused，实际 %+v", restored)
	}
}

func TestSQLiteSettingsPersist(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "app.db")
	s := DefaultSettings()
	m := newTestManager(t, s, dbPath)
	defer m.Close()

	updated := s
	updated.Mirrors = []string{"https://mirror-a.example.com", "https://mirror-b.example.com"}
	updated.WorkerPoolSize = 24
	updated.MaxConcurrentTasks = 5
	updated.ChunkThresholdMB = 64
	updated.ChunkSizeMB = 8
	updated.MaxRetries = 6
	updated.StallTimeoutSec = 45
	updated.DefaultOutputDir = t.TempDir()
	updated.AutoStartUnfinished = false
	updated.RememberLastDir = false
	m.UpdateSettings(updated)

	got, ok := LoadSavedSettings(dbPath)
	if !ok {
		t.Fatal("SQLite 中未读取到已保存配置")
	}
	if got.WorkerPoolSize != 24 || got.MaxConcurrentTasks != 5 || got.ChunkThresholdMB != 64 ||
		got.ChunkSizeMB != 8 || got.MaxRetries != 6 || got.StallTimeoutSec != 45 || got.AutoStartUnfinished || got.RememberLastDir ||
		got.DefaultOutputDir != updated.DefaultOutputDir || !stringSlicesEqual(got.Mirrors, updated.Mirrors) {
		t.Fatalf("读取到的配置与保存的不一致: %+v", got)
	}

	// 全新初始化时不存在记录的内存库不应返回已存配置
	if _, ok := LoadSavedSettings(filepath.Join(t.TempDir(), "fresh.db")); ok {
		t.Fatal("全新数据库不应返回已存配置")
	}
}

func TestCreateTaskCustomFileName(t *testing.T) {
	l1, _ := makeGzipLayer(t, map[string]string{"a.txt": "hello custom filename"})
	fr := &fakeRegistry{t: t, supportRange: true}
	cfg := []byte(`{"architecture":"amd64","os":"linux"}`)
	md := fr.addImage("library/myimg", [][]byte{l1}, cfg)
	fr.setIndex("library/myimg", "1", map[string]string{"linux/amd64": md})
	srv := httptest.NewServer(fr.handler())
	defer srv.Close()

	s := DefaultSettings()
	s.Mirrors = []string{srv.URL}
	m := newTestManager(t, s, filepath.Join(t.TempDir(), "app.db"))
	defer m.Close()
	dir := t.TempDir()

	created, err := m.CreateTasks("myimg:1", []string{"linux/amd64"}, dir, "../my/img*name")
	if err != nil || len(created) != 1 {
		t.Fatalf("CreateTasks 失败: %v", err)
	}
	id := created[0].ID
	wantPath := filepath.Join(dir, "img_name.tar")
	if created[0].FilePath != wantPath {
		t.Fatalf("自定义文件名未生效或被路径穿越: got %s, want %s", created[0].FilePath, wantPath)
	}
	waitCondition := func(pred func() bool, msg string) {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if pred() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal(msg)
	}
	waitCondition(func() bool {
		for _, info := range m.GetTasks() {
			if info.ID == id && info.Status == StatusCompleted {
				return true
			}
			if info.ID == id && info.Status == StatusError {
				t.Fatalf("任务下载失败: %s", info.Error)
			}
		}
		return false
	}, "自定义文件名任务超时未完成")
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("自定义文件名的 .tar 未生成: %v", err)
	}
	if got := normalizeTarFileName("  my-archive  "); got != "my-archive.tar" {
		t.Fatalf("normalizeTarFileName 补后缀异常: %q", got)
	}
	if got := normalizeTarFileName("a.tar"); got != "a.tar" {
		t.Fatalf("normalizeTarFileName 重复后缀异常: %q", got)
	}
}

// newStallTestServers 构建两个镜像源：badSrv 返回 blob 时先发送部分字节后永久挂起，
// goodSrv 正常支持 Range 断点下载。
func newStallTestServers(t *testing.T, blob []byte) (badSrv, goodSrv *httptest.Server, badStarts *int64List) {
	t.Helper()
	badStarts = &int64List{}
	badSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/blobs/") {
			http.NotFound(w, r)
			return
		}
		rng := r.Header.Get("Range")
		start := int64(0)
		if rng != "" {
			parts := strings.SplitN(strings.TrimPrefix(rng, "bytes="), "-", 2)
			start, _ = strconv.ParseInt(parts[0], 10, 64)
		}
		badStarts.append(start)
		if start < 0 || start >= int64(len(blob)) {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		end := int64(len(blob)) - 1
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		if rng != "" {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(blob)))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		head := (end - start + 1) / 4
		if head < 1 {
			head = 1
		}
		w.Write(blob[start : start+head])
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		<-r.Context().Done() // 模拟镜像源彻底卡住，直到客户端主动断开
	}))

	goodSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/blobs/") {
			http.NotFound(w, r)
			return
		}
		rng := r.Header.Get("Range")
		start := int64(0)
		end := int64(len(blob)) - 1
		if rng != "" {
			parts := strings.SplitN(strings.TrimPrefix(rng, "bytes="), "-", 2)
			start, _ = strconv.ParseInt(parts[0], 10, 64)
			if parts[1] != "" {
				end, _ = strconv.ParseInt(parts[1], 10, 64)
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(blob)))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		if start <= end {
			w.Write(blob[start : end+1])
		}
	}))
	t.Cleanup(func() {
		badSrv.Close()
		goodSrv.Close()
	})
	return badSrv, goodSrv, badStarts
}

type int64List struct {
	mu   sync.Mutex
	vals []int64
}

func (l *int64List) append(v int64) {
	l.mu.Lock()
	l.vals = append(l.vals, v)
	l.mu.Unlock()
}

func (l *int64List) list() []int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]int64(nil), l.vals...)
}

func TestSingleDownloadStallSwitchesMirrorAndResumes(t *testing.T) {
	blob := bytes.Repeat([]byte("0123456789abcdef"), 128*1024) // 2MB
	badSrv, goodSrv, badStarts := newStallTestServers(t, blob)

	m := newTestManager(t, DefaultSettings(), "")
	defer m.Close()
	dir := t.TempDir()
	digest := "sha256:" + sha256Hex(blob)

	startTime := time.Now()
	err := m.downloadBlobSingle(context.Background(), []string{badSrv.URL, goodSrv.URL}, 0,
		"library/app", digest, int64(len(blob)), dir, 2, 300*time.Millisecond, nil)
	elapsed := time.Since(startTime)
	if err != nil {
		t.Fatalf("卡住后应自动切换镜像源下载成功，实际报错: %v", err)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("卡住切换耗时过长: %v", elapsed)
	}
	got, readErr := os.ReadFile(filepath.Join(dir, registry.DigestHex(digest)))
	if readErr != nil || !bytes.Equal(got, blob) {
		t.Fatalf("切换后下载的文件内容不一致: err=%v", readErr)
	}
	if len(badStarts.list()) != 1 || badStarts.list()[0] != 0 {
		t.Fatalf("坏源应只被请求一次（从 0 开始），实际请求: %v", badStarts.list())
	}
}

func TestRangePartStallSwitchesMirror(t *testing.T) {
	blob := bytes.Repeat([]byte("abcdefghijklmnop"), 64*1024) // 1MB
	badSrv, goodSrv, _ := newStallTestServers(t, blob)

	m := newTestManager(t, DefaultSettings(), "")
	defer m.Close()
	dir := t.TempDir()
	digest := "sha256:" + sha256Hex(blob)
	partPath := filepath.Join(dir, "part-0")

	err := m.downloadRangePart(context.Background(), []string{badSrv.URL, goodSrv.URL}, 0,
		"library/app", digest, 0, int64(len(blob))-1, partPath, 2, 300*time.Millisecond, nil)
	if err != nil {
		t.Fatalf("分块卡住后应切换镜像源下载成功，实际报错: %v", err)
	}
	got, readErr := os.ReadFile(partPath)
	if readErr != nil || !bytes.Equal(got, blob) {
		t.Fatalf("分块下载内容不一致: err=%v len=%d", readErr, len(got))
	}
}

func TestTaskLayersSnapshot(t *testing.T) {
	l1, _ := makeLargeLayer(t) // 压缩后约 256KB，足够观察部分字节落盘
	l2, _ := makeGzipLayer(t, map[string]string{"b.txt": "second-layer-content"})
	l1Digest := sha256DigestOf(l1)
	fr := &fakeRegistry{t: t, supportRange: true, slowBlob: l1Digest, gate: make(chan struct{})}
	cfg := []byte(`{"architecture":"amd64","os":"linux"}`)
	md := fr.addImage("library/layersnap", [][]byte{l1, l2}, cfg)
	fr.setIndex("library/layersnap", "1", map[string]string{"linux/amd64": md})
	srv := httptest.NewServer(fr.handler())
	defer srv.Close()

	s := DefaultSettings()
	s.CacheEnabled = true
	s.Mirrors = []string{srv.URL}
	m := newTestManager(t, s, "")
	defer m.Close()
	var gateOnce sync.Once
	defer gateOnce.Do(func() { close(fr.gate) })

	dir := t.TempDir()
	created, err := m.CreateTasks("layersnap:1", []string{"linux/amd64"}, dir, "")
	if err != nil || len(created) != 1 {
		t.Fatalf("创建任务失败: %v", err)
	}
	id := created[0].ID

	// 等 l1 有部分字节落盘且任务处于 downloading
	waitPartBytes(t, m.GetSettings().CacheDir, 1024)
	deadline := time.Now().Add(5 * time.Second)
	var found *LayerInfo
	for time.Now().Before(deadline) {
		m.computeSnapshot(time.Now())
		info, ok := m.findTask(id)
		if !ok {
			t.Fatal("任务不存在")
		}
		ti := info.toInfo()
		if ti.Status == StatusDownloading {
			for i := range ti.Layers {
				if ti.Layers[i].Digest == l1Digest && ti.Layers[i].Downloaded > 0 {
					l := ti.Layers[i]
					found = &l
					break
				}
			}
		}
		if found != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if found == nil {
		t.Fatal("未在快照中找到正在下载的镜像层信息")
	}
	if found.Status != StatusDownloading || found.Mirror != srv.URL || found.Size != int64(len(l1)) || found.ShortDigest != l1Digest[7:19] {
		t.Fatalf("下载中的层快照字段不符: %+v", found)
	}

	// 暂停后层状态应为 paused 且速度为 0
	if err := m.PauseTask(id); err != nil {
		t.Fatal(err)
	}
	gateOnce.Do(func() { close(fr.gate) }) // 关闭通道，确保阻塞流结束
	time.Sleep(200 * time.Millisecond)
	m.computeSnapshot(time.Now())
	for _, tk := range m.GetTasks() {
		if tk.ID != id {
			continue
		}
		for _, l := range tk.Layers {
			if l.Digest == l1Digest && l.Status != StatusPaused && l.Status != StatusCompleted {
				t.Fatalf("暂停后未完成层应为 paused，实际: %+v", l)
			}
		}
	}

	// 恢复并等任务完成
	if err := m.ResumeTask(id); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if m.GetTasks()[0].Status == StatusCompleted {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	m.computeSnapshot(time.Now())
	doneTask := m.GetTasks()[0]
	if doneTask.Status != StatusCompleted {
		t.Fatalf("恢复后任务未完成: %+v", doneTask)
	}
	nonCfgCount := 0
	for _, l := range doneTask.Layers {
		if l.IsConfig {
			continue
		}
		nonCfgCount++
		if l.Status != StatusCompleted || l.Progress != 100 || l.Downloaded != l.Size || l.SpeedBps != 0 {
			t.Fatalf("完成后层快照不正确: %+v", l)
		}
	}
	if nonCfgCount != 2 {
		t.Fatalf("应包含 2 个非 config 层，实际 %d（全部 %+v）", nonCfgCount, doneTask.Layers)
	}
}

// makeConfigWithDiffIDs 生成包含合法 rootfs.diff_ids 的镜像 config JSON，便于真实 docker load / docker run。
func makeConfigWithDiffIDs(t *testing.T, arch, osName string, gzLayers ...[]byte) []byte {
	t.Helper()
	diffIDs := make([]string, 0, len(gzLayers))
	for _, gz := range gzLayers {
		gr, err := gzip.NewReader(bytes.NewReader(gz))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(gr)
		gr.Close()
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.Sum256(raw)
		diffIDs = append(diffIDs, "sha256:"+hex.EncodeToString(h[:]))
	}
	cfg := map[string]any{
		"architecture": arch,
		"os":           osName,
		"created":      "2024-01-01T00:00:00Z",
		"config":       map[string]any{"Cmd": []string{"cat", "/hello.txt"}},
		"rootfs":       map[string]any{"type": "layers", "diff_ids": diffIDs},
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCreateBundleTaskMultiImage(t *testing.T) {
	shared, _ := makeGzipLayer(t, map[string]string{"base.txt": "shared-base-layer"})
	n1Amd, _ := makeGzipLayer(t, map[string]string{"hello.txt": "nginx-amd64", "nginx.conf": "amd64-conf"})
	n1Arm, _ := makeGzipLayer(t, map[string]string{"hello.txt": "nginx-arm64", "nginx.conf": "arm64-conf"})
	rArm, _ := makeGzipLayer(t, map[string]string{"hello.txt": "redis-arm64"})

	fr := &fakeRegistry{t: t, supportRange: true}
	mdNgxAmd := fr.addImage("library/nginx", [][]byte{shared, n1Amd}, makeConfigWithDiffIDs(t, "amd64", "linux", shared, n1Amd))
	mdNgxArm := fr.addImage("library/nginx", [][]byte{shared, n1Arm}, makeConfigWithDiffIDs(t, "arm64", "linux", shared, n1Arm))
	mdRedArm := fr.addImage("library/redis", [][]byte{shared, rArm}, makeConfigWithDiffIDs(t, "arm64", "linux", shared, rArm))
	fr.setIndex("library/nginx", "1.27", map[string]string{"linux/amd64": mdNgxAmd, "linux/arm64": mdNgxArm})
	fr.setIndex("library/redis", "7", map[string]string{"linux/arm64": mdRedArm})

	var reqMu sync.Mutex
	blobRepoPaths := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/blobs/") {
			reqMu.Lock()
			blobRepoPaths[r.URL.Path] = true
			reqMu.Unlock()
		}
		fr.handler().ServeHTTP(w, r)
	}))
	defer srv.Close()

	dbPath := filepath.Join(t.TempDir(), "app.db")
	s := DefaultSettings()
	s.Mirrors = []string{srv.URL}
	m := newTestManager(t, s, dbPath)
	defer m.Close()

	dir := t.TempDir()
	info, err := m.CreateBundleTask([]ImageSpec{
		{Ref: "nginx:1.27", Platforms: []string{"linux/amd64", "linux/arm64"}},
		{Ref: "redis:7", Platforms: []string{"linux/arm64"}},
	}, dir, "my-images.tar")
	if err != nil {
		t.Fatalf("CreateBundleTask 失败: %v", err)
	}
	if len(info.Images) != 2 {
		t.Fatalf("任务 Images 应有 2 项，实际 %+v", info.Images)
	}

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		got := m.GetTasks()
		if len(got) != 1 {
			t.Fatalf("应只有 1 个合并任务，实际 %d", len(got))
		}
		if got[0].Status == StatusCompleted {
			info = got[0]
			break
		}
		if got[0].Status == StatusError {
			t.Fatalf("任务失败: %s", got[0].Error)
		}
		time.Sleep(80 * time.Millisecond)
	}
	if info.Status != StatusCompleted {
		t.Fatalf("合并任务超时未完成: %+v", info)
	}
	if filepath.Base(info.FilePath) != "my-images.tar" || info.DisplayName == "" {
		t.Fatalf("文件名或展示名不符: %+v", info)
	}
	if len(info.Images) != 2 || info.Images[0].CompletedLayers != info.Images[0].TotalLayers || info.Images[1].CompletedLayers != info.Images[1].TotalLayers {
		t.Fatalf("各镜像层进度统计不正确: %+v", info.Images)
	}
	if info.Images[0].TotalLayers != 3 || info.Images[1].TotalLayers != 2 {
		t.Fatalf("各镜像唯一层数不符（期望 3 和 2）: %+v", info.Images)
	}

	// 校验跨仓库 blob 按各自仓库路径请求
	if !blobRepoPaths["/v2/library/nginx/blobs/"] && len(blobRepoPaths) == 0 {
		t.Fatal("未记录到 blob 请求")
	}
	foundNginxBlob, foundRedisBlob := false, false
	reqMu.Lock()
	for p := range blobRepoPaths {
		if strings.HasPrefix(p, "/v2/library/nginx/blobs/") {
			foundNginxBlob = true
		}
		if strings.HasPrefix(p, "/v2/library/redis/blobs/") {
			foundRedisBlob = true
		}
	}
	reqMu.Unlock()
	if !foundNginxBlob || !foundRedisBlob {
		t.Fatalf("nginx 与 redis 的 blob 均应通过各自仓库路径请求: %v", blobRepoPaths)
	}

	// 校验混合 tar 的 index.json、manifest.json、共享 blob 去重
	files := readTarFilesMap(t, info.FilePath)
	var rootIdx ociIndexDoc
	if err := json.Unmarshal(files["index.json"], &rootIdx); err != nil || len(rootIdx.Manifests) != 2 {
		t.Fatalf("根 index.json 应含 2 个镜像条目: err=%v %+v", err, rootIdx)
	}
	if rootIdx.Manifests[0].Annotations["org.opencontainers.image.ref.name"] != "1.27" ||
		rootIdx.Manifests[1].Annotations["org.opencontainers.image.ref.name"] != "7" {
		t.Fatalf("根 index 注解不符: %+v", rootIdx.Manifests)
	}
	if rootIdx.Manifests[0].MediaType != registry.MediaTypeOCIIndex {
		t.Errorf("nginx 含 2 平台，根 descriptor 应指向子 index，实际 %s", rootIdx.Manifests[0].MediaType)
	}
	var saveList []saveManifestEntry
	if err := json.Unmarshal(files["manifest.json"], &saveList); err != nil || len(saveList) != 2 {
		t.Fatalf("manifest.json 应含 2 条记录: err=%v", err)
	}
	// 所有 manifest.json 引用的文件必须在 tar 中存在
	for _, e := range saveList {
		if _, ok := files[e.Config]; !ok {
			t.Errorf("manifest.json 引用的 config %s 不在 tar 中", e.Config)
		}
		for _, lp := range e.Layers {
			if _, ok := files[lp]; !ok {
				t.Errorf("manifest.json 引用的 layer %s 不在 tar 中", lp)
			}
		}
	}

	// 快照中共享层 ImageTags 应包含两个镜像
	m.computeSnapshot(time.Now())
	for _, taskInfo := range m.GetTasks() {
		sharedTagged := false
		for _, l := range taskInfo.Layers {
			if l.Digest == sha256DigestOf(shared) && len(l.ImageTags) == 2 {
				sharedTagged = true
			}
		}
		if !sharedTagged {
			t.Fatalf("共享层应带有 2 个 ImageTags: %+v", taskInfo.Layers)
		}
	}

	// 持久化恢复验证
	m.saveTasksNow()
	m2 := newTestManager(t, s, dbPath)
	defer m2.Close()
	restored := m2.GetTasks()
	if len(restored) != 1 || len(restored[0].Images) != 2 || !strings.Contains(restored[0].RefInput, "\n") {
		t.Fatalf("重启恢复后多镜像任务信息丢失: %+v", restored)
	}
}

func readTarFilesMap(t *testing.T, path string) map[string][]byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string][]byte{}
	tr := tar.NewReader(f)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out[hdr.Name] = b
	}
	return out
}

// TestBundleTarRealDockerLoad 设置 DOCKER_LOAD_TEST=1 且本机 Docker 可用时，实测 docker load -i 导入多个镜像。
func TestBundleTarRealDockerLoad(t *testing.T) {
	if os.Getenv("DOCKER_LOAD_TEST") != "1" {
		t.Skip("设置 DOCKER_LOAD_TEST=1 启用真实 docker load 验证")
	}
	dockerBin, err := exec.LookPath("docker")
	if err != nil {
		t.Skip("未安装 docker CLI")
	}

	lBase, _ := makeGzipLayer(t, map[string]string{"base.txt": "common-base"})
	lApp1, _ := makeGzipLayer(t, map[string]string{"hello.txt": "bundle-app-one-marker"})
	lApp2, _ := makeGzipLayer(t, map[string]string{"hello.txt": "bundle-app-two-marker"})
	lApp2Arm, _ := makeGzipLayer(t, map[string]string{"hello.txt": "bundle-app-two-arm64"})

	fr := &fakeRegistry{t: t, supportRange: true}
	md1 := fr.addImage("library/dloadtest1", [][]byte{lBase, lApp1}, makeConfigWithDiffIDs(t, "amd64", "linux", lBase, lApp1))
	md2Amd := fr.addImage("library/dloadtest2", [][]byte{lBase, lApp2}, makeConfigWithDiffIDs(t, "amd64", "linux", lBase, lApp2))
	md2Arm := fr.addImage("library/dloadtest2", [][]byte{lBase, lApp2Arm}, makeConfigWithDiffIDs(t, "arm64", "linux", lBase, lApp2Arm))
	fr.manifestsOf()["library/dloadtest1|latest"] = fr.manifestsOf()["library/dloadtest1|"+md1]
	fr.setIndex("library/dloadtest2", "latest", map[string]string{"linux/amd64": md2Amd, "linux/arm64": md2Arm})

	srv := httptest.NewServer(fr.handler())
	defer srv.Close()

	s := DefaultSettings()
	s.Mirrors = []string{srv.URL}
	m := newTestManager(t, s, "")
	defer m.Close()
	dir := t.TempDir()

	info, err := m.CreateBundleTask([]ImageSpec{
		{Ref: "dloadtest1:latest", Platforms: []string{"linux/amd64"}},
		{Ref: "dloadtest2:latest", Platforms: []string{"linux/amd64", "linux/arm64"}},
	}, dir, "bundle.tar")
	if err != nil {
		t.Fatal(err)
	}
	_ = info
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		gt := m.GetTasks()[0]
		if gt.Status == StatusCompleted {
			info = gt
			break
		}
		if gt.Status == StatusError {
			t.Fatal(gt.Error)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if info.Status != StatusCompleted {
		t.Fatal("打包超时")
	}

	out, err := exec.Command(dockerBin, "load", "-i", info.FilePath).CombinedOutput()
	if err != nil {
		t.Fatalf("docker load -i 失败: %v\n%s", err, out)
	}
	t.Logf("docker load 输出:\n%s", out)
	// 检查同一 RepoTag 不重复、可被 inspect 正常定位
	for _, img := range []string{"dloadtest1:latest", "dloadtest2:latest"} {
		ins, err := exec.Command(dockerBin, "image", "inspect", img, "--format", "{{.Os}}/{{.Architecture}}").CombinedOutput()
		if err != nil {
			t.Fatalf("镜像 %s 未成功导入: %v\n%s", img, err, ins)
		}
		t.Logf("导入镜像 %s -> %s", img, strings.TrimSpace(string(ins)))
	}

	// 验证多架构镜像确实包含两个平台 manifest（通过 docker save 导出再检查 index）
	tmpSave := filepath.Join(t.TempDir(), "resave.tar")
	if out, err := exec.Command(dockerBin, "save", "-o", tmpSave, "dloadtest2:latest").CombinedOutput(); err != nil {
		t.Logf("docker save 多架构镜像告警/失败: %v\n%s", err, out)
	}
	cname := fmt.Sprintf("dloadtest-check-%d", time.Now().UnixNano())
	if out, err := exec.Command(dockerBin, "create", "--name", cname, "--platform", "linux/amd64", "dloadtest2:latest").CombinedOutput(); err != nil {
		t.Fatalf("docker create 多架构容器失败: %v\n%s", err, out)
	}
	defer func() {
		_ = exec.Command(dockerBin, "rm", cname).Run()
		_ = exec.Command(dockerBin, "rmi", "dloadtest1:latest", "dloadtest2:latest").Run()
	}()
	expOut, err := exec.Command(dockerBin, "export", cname).CombinedOutput()
	if err != nil {
		t.Fatalf("docker export 失败: %v", err)
	}
	hasHello := false
	tr := tar.NewReader(bytes.NewReader(expOut))
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
		if hdr.Name == "hello.txt" {
			b, _ := io.ReadAll(tr)
			if string(b) == "bundle-app-two-marker" {
				hasHello = true
			}
		}
	}
	if !hasHello {
		t.Fatal("导入并导出的镜像内 hello.txt 内容不符")
	}
}

func TestPerTaskPoolsAreIndependent(t *testing.T) {
	gate := make(chan struct{})
	var slowArrived atomic.Int32

	layersA := [][]byte{
		bytes.Repeat([]byte("a"), 65536),
		bytes.Repeat([]byte("b"), 65536),
		bytes.Repeat([]byte("c"), 65536),
		bytes.Repeat([]byte("d"), 65536),
	}
	slowDigests := map[string][]byte{}
	layerDescsA := make([]map[string]any, 0, len(layersA))
	for _, b := range layersA {
		dg := "sha256:" + sha256Hex(b)
		slowDigests[dg] = b
		layerDescsA = append(layerDescsA, map[string]any{"mediaType": "application/vnd.oci.image.layer.v1.tar+gzip", "digest": dg, "size": len(b)})
	}
	layersB := [][]byte{bytes.Repeat([]byte("e"), 32768)}
	layerDescsB := []map[string]any{{"mediaType": "application/vnd.oci.image.layer.v1.tar+gzip", "digest": "sha256:" + sha256Hex(layersB[0]), "size": len(layersB[0])}}

	makeManifest := func(layers []map[string]any, variant string) ([]byte, string, string) {
		cfg := []byte(`{"architecture":"amd64","os":"linux","variant":"` + variant + `"}`)
		cfgHex := sha256Hex(cfg)
		doc := map[string]any{
			"schemaVersion": 2,
			"mediaType":     "application/vnd.oci.image.manifest.v1+json",
			"config":        map[string]any{"mediaType": "application/vnd.oci.image.config.v1+json", "digest": "sha256:" + cfgHex, "size": len(cfg)},
			"layers":        layers,
		}
		mb, _ := json.Marshal(doc)
		return mb, "sha256:" + sha256Hex(mb), cfgHex
	}
	mbA, mdA, cfgHexA := makeManifest(layerDescsA, "a")
	mbB, mdB, cfgHexB := makeManifest(layerDescsB, "b")
	srvBlobData := map[string][]byte{
		"sha256:" + cfgHexA: []byte(`{"architecture":"amd64","os":"linux","variant":"a"}`),
		"sha256:" + cfgHexB: []byte(`{"architecture":"amd64","os":"linux","variant":"b"}`),
	}
	srvBlobData["sha256:"+sha256Hex(layersB[0])] = layersB[0]
	for dg, b := range slowDigests {
		srvBlobData[dg] = b
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/manifests/"):
			if strings.Contains(r.URL.Path, "pool_a/") {
				w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
				w.Header().Set("Docker-Content-Digest", mdA)
				w.Write(mbA)
				return
			}
			if strings.Contains(r.URL.Path, "pool_b/") {
				w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
				w.Header().Set("Docker-Content-Digest", mdB)
				w.Write(mbB)
				return
			}
		case strings.Contains(r.URL.Path, "/blobs/"):
			dg := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			b, ok := srvBlobData[dg]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(b)))
			if _, slow := slowDigests[dg]; slow {
				w.WriteHeader(http.StatusOK)
				w.Write(b[:1024])
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				slowArrived.Add(1)
				select {
				case <-gate:
					w.Write(b[1024:])
				case <-r.Context().Done():
				}
				return
			}
			w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	s := DefaultSettings()
	s.Mirrors = []string{srv.URL}
	s.WorkerPoolSize = 2
	s.MaxConcurrentTasks = 2
	s.ChunkThresholdMB = 64
	m := newTestManager(t, s, filepath.Join(t.TempDir(), "app.db"))
	defer m.Close()

	infos, err := m.CreateTasks("pool_a", []string{"linux/amd64"}, t.TempDir(), "")
	if err != nil || len(infos) != 1 {
		t.Fatalf("创建任务 A 失败: %v", err)
	}
	idA := infos[0].ID

	// 等待 A 的慢层占满 A 池的全部 2 个 worker（其余慢层排队在 A 池队列中）
	deadline := time.Now().Add(5 * time.Second)
	for slowArrived.Load() < 2 {
		if time.Now().After(deadline) {
			close(gate)
			t.Fatalf("任务 A 的慢层未按预期占满池，当前阻塞数 %d，状态 %s", slowArrived.Load(), findInfo(t, m, idA).Status)
		}
		time.Sleep(20 * time.Millisecond)
	}

	infosB, err := m.CreateTasks("pool_b", []string{"linux/amd64"}, t.TempDir(), "")
	if err != nil || len(infosB) != 1 {
		t.Fatalf("创建任务 B 失败: %v", err)
	}
	idB := infosB[0].ID

	// B 必须使用自己独立的 2 大小协程池立即完成，而不是等 A 的慢层释放共享池
	deadline = time.Now().Add(3 * time.Second)
	doneB := false
	for time.Now().Before(deadline) {
		infoB := findInfo(t, m, idB)
		if infoB.Status == StatusCompleted {
			doneB = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !doneB {
		close(gate)
		infoB := findInfo(t, m, idB)
		t.Fatalf("任务 B 未能在 3 秒内完成，状态=%s text=%s err=%s layers=%+v pool=%d/%d", infoB.Status, infoB.StatusText, infoB.Error, infoB.Layers, infoB.ActiveWorkers, infoB.MaxWorkers)
	}
	if infoA := findInfo(t, m, idA); infoA.Status == StatusCompleted {
		close(gate)
		t.Fatalf("任务 A 的慢层尚未放行，不应已完成")
	} else if infoA.MaxWorkers != 2 {
		t.Errorf("任务 A 应有大小为 2 的独立协程池，实际 MaxWorkers=%d", infoA.MaxWorkers)
	}

	close(gate)
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if findInfo(t, m, idA).Status == StatusCompleted {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("放行后任务 A 未完成: %s", findInfo(t, m, idA).Status)
}
