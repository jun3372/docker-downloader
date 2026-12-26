package downloader

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"cnb.cool/jun3.work/docker/downloader/internal/registry"
)

type tarLayerInfo struct {
	Digest string
	Size   int64
}

type saveManifestEntry struct {
	Config   string   `json:"Config"`
	RepoTags []string `json:"RepoTags,omitempty"`
	Layers   []string `json:"Layers"`
}

// WriteDockerSaveTar 将已缓存且通过 sha256 校验的 config 与 layers 组装为 docker save 兼容的 .tar 文件。
// 先写临时文件再原子重命名，避免留下半个 tar 被误用。
func WriteDockerSaveTar(ctx context.Context, cacheDir, outPath, configDigest string, configSize int64, repoTag string, layers []tarLayerInfo) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	tmpPath := outPath + ".part"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("创建临时 tar 文件失败: %w", err)
	}

	tw := tar.NewWriter(f)
	cleanup := func() {
		tw.Close()
		f.Close()
		os.Remove(tmpPath)
	}

	writeEntry := func(name string, size int64, srcPath string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr := &tar.Header{
			Name:     name,
			Mode:     0o644,
			Size:     size,
			ModTime:  time.Now(),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		sf, err := os.Open(srcPath)
		if err != nil {
			return err
		}
		_, cpErr := io.Copy(tw, io.LimitReader(sf, size))
		clErr := sf.Close()
		if cpErr != nil {
			return cpErr
		}
		return clErr
	}

	cfgHex := registry.DigestHex(configDigest)
	if err := writeEntry(cfgHex+".json", configSize, filepath.Join(cacheDir, cfgHex)); err != nil {
		cleanup()
		return fmt.Errorf("写入 config 失败: %w", err)
	}

	layerNames := make([]string, 0, len(layers))
	for _, l := range layers {
		lhex := registry.DigestHex(l.Digest)
		lname := lhex + "/layer.tar"
		// 目录头
		if err := tw.WriteHeader(&tar.Header{
			Name:     lhex + "/",
			Mode:     0o755,
			Typeflag: tar.TypeDir,
			ModTime:  time.Now(),
		}); err != nil {
			cleanup()
			return err
		}
		if err := writeEntry(lname, l.Size, filepath.Join(cacheDir, lhex)); err != nil {
			cleanup()
			return fmt.Errorf("写入镜像层 %s 失败: %w", lhex[:12], err)
		}
		layerNames = append(layerNames, lname)
	}

	entry := saveManifestEntry{
		Config: cfgHex + ".json",
		Layers: layerNames,
	}
	if repoTag != "" {
		entry.RepoTags = []string{repoTag}
	}
	mj, err := json.Marshal([]saveManifestEntry{entry})
	if err != nil {
		cleanup()
		return err
	}
	if err := tw.WriteHeader(&tar.Header{
		Name:     "manifest.json",
		Mode:     0o644,
		Size:     int64(len(mj)),
		ModTime:  time.Now(),
		Typeflag: tar.TypeReg,
	}); err != nil {
		cleanup()
		return err
	}
	if _, err := tw.Write(mj); err != nil {
		cleanup()
		return err
	}
	if err := tw.Close(); err != nil {
		f.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		// Windows 下目标已存在时 Rename 可能失败
		_ = os.Remove(outPath)
		if err := os.Rename(tmpPath, outPath); err != nil {
			os.Remove(tmpPath)
			return err
		}
	}
	return nil
}

// OCIManifestArtifact 一个已解析平台的 manifest 及其原始字节。
type OCIManifestArtifact struct {
	Platform     string
	MediaType    string
	Raw          []byte
	Digest       string // sha256:<hex>，为 Raw 的字节摘要
	ConfigDigest string
	ConfigSize   int64
	Layers       []tarLayerInfo
}

type ociPlatformObj struct {
	Architecture string `json:"architecture"`
	OS           string `json:"os"`
	Variant      string `json:"variant,omitempty"`
}

type ociDescriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Size        int64             `json:"size"`
	Platform    *ociPlatformObj   `json:"platform,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

type ociIndexDoc struct {
	SchemaVersion int             `json:"schemaVersion"`
	MediaType     string          `json:"mediaType"`
	Manifests     []ociDescriptor `json:"manifests"`
}

func splitPlatformObj(p string) ociPlatformObj {
	obj := ociPlatformObj{OS: "linux", Architecture: "amd64"}
	parts := strings.Split(p, "/")
	if len(parts) >= 1 && parts[0] != "" {
		obj.OS = parts[0]
	}
	if len(parts) >= 2 && parts[1] != "" {
		obj.Architecture = parts[1]
	}
	if len(parts) >= 3 {
		obj.Variant = parts[2]
	}
	return obj
}

// BundleImageGroup 一个镜像在合并打包产物中的一组平台清单。
type BundleImageGroup struct {
	RepoTag   string
	Artifacts []OCIManifestArtifact
}

// WriteMultiArchOCITar 将多个平台的 manifest/config/layers 打包为单个多架构 OCI Image Layout .tar。
func WriteMultiArchOCITar(ctx context.Context, cacheDir, outPath, repoTag string, artifacts []OCIManifestArtifact) error {
	return WriteMultiImageOCITar(ctx, cacheDir, outPath, []BundleImageGroup{{RepoTag: repoTag, Artifacts: artifacts}})
}

func mediaTypeOrDefault(mt string) string {
	if mt == "" {
		return registry.MediaTypeOCIManifest
	}
	return mt
}

// refTagOnly 从 repo:tag 中提取纯 tag 部分（与 docker save 的 org.opencontainers.image.ref.name 一致）。
func refTagOnly(repoTag string) string {
	slash := strings.LastIndexByte(repoTag, '/')
	if colon := strings.LastIndexByte(repoTag, ':'); colon > slash && colon+1 < len(repoTag) {
		return repoTag[colon+1:]
	}
	return "latest"
}

// normalizeFullImageRef 生成 containerd 使用的规范完整镜像引用（io.containerd.image.name）。
func normalizeFullImageRef(repoTag string) string {
	repoTag = strings.TrimSpace(repoTag)
	if repoTag == "" {
		return ""
	}
	namePart := repoTag
	tagPart := ""
	slash := strings.LastIndexByte(repoTag, '/')
	if colon := strings.LastIndexByte(repoTag, ':'); colon > slash {
		namePart = repoTag[:colon]
		tagPart = repoTag[colon:]
	}
	first := strings.SplitN(namePart, "/", 2)[0]
	if strings.Contains(first, ".") || strings.Contains(first, ":") || first == "localhost" {
		return namePart + tagPart
	}
	if !strings.Contains(namePart, "/") {
		namePart = "library/" + namePart
	}
	return "docker.io/" + namePart + tagPart
}

func pickDefaultArtifact(arts []OCIManifestArtifact) OCIManifestArtifact {
	want := hostPlatform()
	for _, a := range arts {
		if a.Platform == want {
			return a
		}
	}
	// 同 OS/arch 匹配兜底（忽略 variant 差异）
	wantParts := strings.Split(want, "/")
	for _, a := range arts {
		p := splitPlatformObj(a.Platform)
		if len(wantParts) >= 2 && p.OS == wantParts[0] && p.Architecture == wantParts[1] {
			return a
		}
	}
	return arts[0]
}

// WriteMultiImageOCITar 将多个镜像（各镜像可含多个平台）打包为单个 .tar 文件。
// 同时写入 OCI Image Layout（根 index.json 每个镜像一个条目并带 ref.name 注解，支持多架构）
// 与 docker save 的 manifest.json（兼容传统非 containerd 存储的 docker load -i 导入多个镜像），
// 底层 blob 只在 tar 内保存一份。
func WriteMultiImageOCITar(ctx context.Context, cacheDir, outPath string, groups []BundleImageGroup) error {
	rootDescs := make([]ociDescriptor, 0, len(groups))
	childIndexBytesMap := make(map[string][]byte) // hex -> 子 index 字节
	manifestRawMap := make(map[string][]byte)     // manifest digest hex -> manifest 原始 JSON
	var manifestOrder []string                    // 记录写入顺序
	var cfgList, layerList []tarLayerInfo
	seenBlobs := map[string]bool{}
	seenManifest := map[string]bool{}
	saveEntries := make([]saveManifestEntry, 0, len(groups))

	recordManifest := func(a OCIManifestArtifact) string {
		hexName := registry.DigestHex(a.Digest)
		if !seenManifest[a.Digest] {
			seenManifest[a.Digest] = true
			manifestRawMap[hexName] = a.Raw
			manifestOrder = append(manifestOrder, hexName)
		}
		return hexName
	}

	for _, g := range groups {
		if len(g.Artifacts) == 0 {
			continue
		}
		childDescs := make([]ociDescriptor, 0, len(g.Artifacts))
		for _, a := range g.Artifacts {
			p := splitPlatformObj(a.Platform)
			childDescs = append(childDescs, ociDescriptor{
				MediaType: mediaTypeOrDefault(a.MediaType),
				Digest:    a.Digest,
				Size:      int64(len(a.Raw)),
				Platform:  &p,
			})
			recordManifest(a)
		}
		childBytes, err := json.Marshal(ociIndexDoc{
			SchemaVersion: 2,
			MediaType:     registry.MediaTypeOCIIndex,
			Manifests:     childDescs,
		})
		if err != nil {
			return err
		}
		childDigest, err := registry.VerifyDigest(bytes.NewReader(childBytes))
		if err != nil {
			return err
		}
		childIndexBytesMap[registry.DigestHex(childDigest)] = childBytes
		refAnnotations := map[string]string{
			"org.opencontainers.image.ref.name": refTagOnly(g.RepoTag),
		}
		if fullRef := normalizeFullImageRef(g.RepoTag); fullRef != "" {
			refAnnotations["io.containerd.image.name"] = fullRef
		}
		rootDescs = append(rootDescs, ociDescriptor{
			MediaType:   registry.MediaTypeOCIIndex,
			Digest:      childDigest,
			Size:        int64(len(childBytes)),
			Annotations: refAnnotations,
		})

		// 传统 docker save manifest.json 条目（多平台取默认平台），路径直接复用 OCI blob 路径
		defArt := pickDefaultArtifact(g.Artifacts)
		legacyLayers := make([]string, 0, len(defArt.Layers))
		for _, l := range defArt.Layers {
			legacyLayers = append(legacyLayers, "blobs/sha256/"+registry.DigestHex(l.Digest))
		}
		entry := saveManifestEntry{
			Config: "blobs/sha256/" + registry.DigestHex(defArt.ConfigDigest),
			Layers: legacyLayers,
		}
		if g.RepoTag != "" {
			entry.RepoTags = []string{g.RepoTag}
		}
		saveEntries = append(saveEntries, entry)

		for _, a := range g.Artifacts {
			if !seenBlobs[a.ConfigDigest] {
				seenBlobs[a.ConfigDigest] = true
				cfgList = append(cfgList, tarLayerInfo{Digest: a.ConfigDigest, Size: a.ConfigSize})
			}
			for _, l := range a.Layers {
				if !seenBlobs[l.Digest] {
					seenBlobs[l.Digest] = true
					layerList = append(layerList, l)
				}
			}
		}
	}

	if len(rootDescs) == 0 {
		return fmt.Errorf("没有可打包的镜像清单")
	}
	rootIndexBytes, err := json.Marshal(ociIndexDoc{
		SchemaVersion: 2,
		MediaType:     registry.MediaTypeOCIIndex,
		Manifests:     rootDescs,
	})
	if err != nil {
		return err
	}
	manifestJSON, err := json.Marshal(saveEntries)
	if err != nil {
		return err
	}

	// 写 OCI layout + manifest.json 混合 tar（临时文件 + 原子重命名）
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	tmpPath := outPath + ".part"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("创建临时 OCI tar 文件失败: %w", err)
	}
	tw := tar.NewWriter(f)
	cleanup := func() {
		tw.Close()
		f.Close()
		os.Remove(tmpPath)
	}

	writeBytes := func(name string, b []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{
			Name: name, Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg, ModTime: time.Now(),
		}); err != nil {
			return err
		}
		_, err := tw.Write(b)
		return err
	}

	writeFile := func(name string, srcPath string, size int64) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		st, err := os.Stat(srcPath)
		if err != nil {
			return err
		}
		if size <= 0 {
			size = st.Size()
		}
		if err := tw.WriteHeader(&tar.Header{
			Name: name, Mode: 0o644, Size: size, Typeflag: tar.TypeReg, ModTime: time.Now(),
		}); err != nil {
			return err
		}
		sf, err := os.Open(srcPath)
		if err != nil {
			return err
		}
		_, cpErr := io.CopyN(tw, sf, size)
		sf.Close()
		return cpErr
	}

	if err := writeBytes("oci-layout", []byte(`{"imageLayoutVersion":"1.0.0"}`)); err != nil {
		cleanup()
		return err
	}
	if err := writeBytes("index.json", rootIndexBytes); err != nil {
		cleanup()
		return err
	}
	if err := writeBytes("manifest.json", manifestJSON); err != nil {
		cleanup()
		return err
	}
	// 子多架构 index blob
	childKeys := make([]string, 0, len(childIndexBytesMap))
	for k := range childIndexBytesMap {
		childKeys = append(childKeys, k)
	}
	slices.Sort(childKeys)
	for _, k := range childKeys {
		if err := writeBytes("blobs/sha256/"+k, childIndexBytesMap[k]); err != nil {
			cleanup()
			return err
		}
	}
	// 平台 manifest JSON blob
	for _, k := range manifestOrder {
		if err := writeBytes("blobs/sha256/"+k, manifestRawMap[k]); err != nil {
			cleanup()
			return err
		}
	}
	// config 与 layer blob（跨镜像共享只写一次）
	for _, c := range cfgList {
		p := filepath.Join(cacheDir, registry.DigestHex(c.Digest))
		if err := writeFile("blobs/sha256/"+registry.DigestHex(c.Digest), p, c.Size); err != nil {
			cleanup()
			return fmt.Errorf("写入 config blob 失败: %w", err)
		}
	}
	for _, l := range layerList {
		p := filepath.Join(cacheDir, registry.DigestHex(l.Digest))
		if err := writeFile("blobs/sha256/"+registry.DigestHex(l.Digest), p, l.Size); err != nil {
			cleanup()
			return fmt.Errorf("写入 layer blob 失败: %w", err)
		}
	}

	if err := tw.Close(); err != nil {
		f.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(outPath)
		if err := os.Rename(tmpPath, outPath); err != nil {
			os.Remove(tmpPath)
			return err
		}
	}
	return nil
}
