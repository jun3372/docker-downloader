package registry

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"net"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const manifestAccept = "application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.docker.distribution.manifest.v2+json"

var (
	MediaTypeOCIManifest        = "application/vnd.oci.image.manifest.v1+json"
	MediaTypeDockerManifestV2   = "application/vnd.docker.distribution.manifest.v2+json"
	MediaTypeOCIIndex           = "application/vnd.oci.image.index.v1+json"
	MediaTypeDockerManifestList = "application/vnd.docker.distribution.manifest.list.v2+json"
)

// Descriptor 对应 OCI / Docker manifest 中的描述符。
type Descriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Size        int64             `json:"size"`
	Platform    *Platform         `json:"platform,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// Platform 描述镜像目标平台。
type Platform struct {
	Architecture string `json:"architecture"`
	OS           string `json:"os"`
	Variant      string `json:"variant,omitempty"`
}

func (p Platform) String() string {
	if p.Variant != "" {
		return p.OS + "/" + p.Architecture + "/" + p.Variant
	}
	return p.OS + "/" + p.Architecture
}

// Manifest 对应镜像 manifest 或 index。
type Manifest struct {
	SchemaVersion int          `json:"schemaVersion"`
	MediaType     string       `json:"mediaType"`
	Config        Descriptor   `json:"config"`
	Layers        []Descriptor `json:"layers"`
	Manifests     []Descriptor `json:"manifests"`
}

// IsIndex 判断是否为多架构索引。
func (m *Manifest) IsIndex() bool {
	return len(m.Manifests) > 0
}

type cachedToken struct {
	token   string
	expires time.Time
}

// Client 实现 Docker Registry HTTP API V2 客户端。
type Client struct {
	http      *http.Client
	probeHTTP *http.Client

	mu     sync.Mutex
	tokens map[string]cachedToken
	// 每个 (mirror, repo) 一把锁，避免并发请求重复申请 token
	authLocks sync.Map
}

func NewClient() *Client {
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	baseTransport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		ResponseHeaderTimeout: 60 * time.Second,
		MaxIdleConns:          128,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	tr := baseTransport.Clone()
	return &Client{
		http: &http.Client{
			Transport: tr,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return errors.New("重定向次数过多")
				}
				// 跨主机跳转（如跳转到 S3 / OSS CDN）时去掉 Authorization，避免预签名 URL 鉴权冲突
				if req.URL.Host != via[0].URL.Host {
					req.Header.Del("Authorization")
				}
				return nil
			},
		},
		probeHTTP: &http.Client{
			Transport: tr.Clone(),
			Timeout:   10 * time.Second,
		},
		tokens: make(map[string]cachedToken),
	}
}

func normalizeMirror(m string) string {
	m = strings.TrimSpace(m)
	if m == "" {
		return m
	}
	if !strings.HasPrefix(m, "http://") && !strings.HasPrefix(m, "https://") {
		m = "https://" + m
	}
	return strings.TrimRight(m, "/")
}

func (c *Client) authLock(key string) *sync.Mutex {
	v, _ := c.authLocks.LoadOrStore(key, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// CheckMirror 测试加速源可达性，返回耗时。
func (c *Client) CheckMirror(ctx context.Context, mirror string) (time.Duration, error) {
	mirror = normalizeMirror(mirror)
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, mirror+"/v2/", nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.probeHTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusUnauthorized {
		return time.Since(start), nil
	}
	return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
}

// do 发送带认证与 token 自动刷新的请求。返回的 resp.Body 由调用方关闭。
func (c *Client) do(ctx context.Context, method, mirror, repo, path string, headers map[string]string) (*http.Response, error) {
	mirror = normalizeMirror(mirror)
	u := mirror + path
	tokenKey := mirror + "|" + repo

	getToken := func(force bool) (string, error) {
		mu := c.authLock(tokenKey)
		mu.Lock()
		defer mu.Unlock()
		c.mu.Lock()
		tk, ok := c.tokens[tokenKey]
		c.mu.Unlock()
		if !force && ok && time.Now().Before(tk.expires) {
			return tk.token, nil
		}
		// 首次先探测 /v2/ 或直接使用当前 401 携带的 challenge（外部处理）
		return "", nil
	}

	send := func(token string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, u, nil)
		if err != nil {
			return nil, err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		return c.http.Do(req)
	}

	tk, _ := getToken(false)
	resp, err := send(tk)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusUnauthorized {
		challenge := resp.Header.Get("WWW-Authenticate")
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
		resp.Body.Close()

		mu := c.authLock(tokenKey)
		mu.Lock()
		c.mu.Lock()
		existing, ok := c.tokens[tokenKey]
		c.mu.Unlock()
		var token string
		// 若并发请求已经刷新过 token（与之前使用的不同），直接复用
		if ok && existing.token != tk && time.Now().Before(existing.expires) {
			token = existing.token
		} else {
			token, err = c.fetchToken(ctx, mirror, tokenKey, challenge, repo)
			if err != nil {
				mu.Unlock()
				return nil, err
			}
		}
		mu.Unlock()

		resp, err = send(token)
		if err != nil {
			return nil, err
		}
	}
	return resp, nil
}

func (c *Client) fetchToken(ctx context.Context, mirror, tokenKey, challenge, repo string) (string, error) {
	scheme, params := parseAuthHeader(challenge)
	switch strings.ToLower(scheme) {
	case "bearer":
		realm := params["realm"]
		if realm == "" {
			return "", errors.New("Bearer 认证缺少 realm")
		}
		u, err := url.Parse(realm)
		if err != nil {
			return "", err
		}
		q := u.Query()
		if s := params["service"]; s != "" {
			q.Set("service", s)
		}
		if sc := params["scope"]; sc != "" {
			q.Set("scope", sc)
		} else if repo != "" {
			q.Set("scope", "repository:"+repo+":pull")
		}
		u.RawQuery = q.Encode()

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return "", err
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return "", fmt.Errorf("获取 token 失败: %w", err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return "", err
		}
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("获取 token 返回 HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
		}
		var tr struct {
			Token       string `json:"token"`
			AccessToken string `json:"access_token"`
			ExpiresIn   int64  `json:"expires_in"`
		}
		if err := json.Unmarshal(body, &tr); err != nil {
			return "", fmt.Errorf("解析 token 响应失败: %w", err)
		}
		tok := tr.Token
		if tok == "" {
			tok = tr.AccessToken
		}
		if tok == "" {
			return "", errors.New("token 响应为空")
		}
		expIn := tr.ExpiresIn
		if expIn <= 0 {
			expIn = 300
		}
		if expIn > 30 {
			expIn -= 15
		}
		c.mu.Lock()
		c.tokens[tokenKey] = cachedToken{token: tok, expires: time.Now().Add(time.Duration(expIn) * time.Second)}
		c.mu.Unlock()
		return tok, nil
	default:
		return "", fmt.Errorf("暂不支持的认证方式: %s", challenge)
	}
}

func parseAuthHeader(h string) (string, map[string]string) {
	params := make(map[string]string)
	before, after, ok := strings.Cut(h, " ")
	if !ok {
		return strings.TrimSpace(h), params
	}
	scheme := before
	rest := after
	for len(rest) > 0 {
		rest = strings.TrimLeft(rest, " ,")
		eq := strings.IndexByte(rest, '=')
		if eq <= 0 {
			break
		}
		key := strings.TrimSpace(rest[:eq])
		rest = rest[eq+1:]
		if strings.HasPrefix(rest, "\"") {
			rest = rest[1:]
			end := strings.IndexByte(rest, '"')
			if end < 0 {
				params[key] = rest
				break
			}
			params[key] = rest[:end]
			rest = rest[end+1:]
		} else {
			end := strings.IndexByte(rest, ',')
			if end < 0 {
				params[key] = strings.TrimSpace(rest)
				break
			}
			params[key] = strings.TrimSpace(rest[:end])
			rest = rest[end:]
		}
	}
	return scheme, params
}

// GetRawManifest 从指定 mirror 获取 manifest 原始字节与 Content-Type。
func (c *Client) GetRawManifest(ctx context.Context, mirror, repo, ref string) ([]byte, string, error) {
	resp, err := c.do(ctx, http.MethodGet, mirror, repo, "/v2/"+repo+"/manifests/"+ref, map[string]string{
		"Accept": manifestAccept,
	})
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", &HTTPStatusError{Code: resp.StatusCode, Body: truncate(string(body), 300), Mirror: mirror}
	}
	ct := strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0])
	if ct == "" {
		ct = strings.TrimSpace(strings.Split(detectMediaType(body), ";")[0])
	}
	return body, ct, nil
}

type HTTPStatusError struct {
	Code   int
	Body   string
	Mirror string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("镜像源 %s 返回 HTTP %d: %s", e.Mirror, e.Code, e.Body)
}

func detectMediaType(body []byte) string {
	var probe struct {
		MediaType string `json:"mediaType"`
	}
	if json.Unmarshal(body, &probe) == nil {
		return probe.MediaType
	}
	return ""
}

// ResolveManifest 按优先级尝试镜像源，解析到指定平台的最终镜像 manifest（非 index）。
// 返回解析后的 manifest、原始 JSON 字节、其 MediaType、命中的 mirror。
func (c *Client) ResolveManifest(ctx context.Context, mirrors []string, ref Reference, platform string) (*Manifest, []byte, string, string, error) {
	var lastErr error
	seen := map[string]bool{}
	for _, rawMirror := range mirrors {
		m := normalizeMirror(rawMirror)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		mani, raw, mt, usedMirror, err := c.resolveFromMirror(ctx, m, ref.Repo, ref.Ref(), platform, 0)
		if err == nil {
			return mani, raw, mt, usedMirror, nil
		}
		lastErr = err
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, "", "", err
		}
	}
	if lastErr == nil {
		lastErr = errors.New("没有可用的镜像源")
	}
	return nil, nil, "", "", fmt.Errorf("所有镜像源均获取清单失败，最后错误: %w", lastErr)
}

func (c *Client) resolveFromMirror(ctx context.Context, mirror, repo, ref, platform string, depth int) (*Manifest, []byte, string, string, error) {
	if depth > 4 {
		return nil, nil, "", "", errors.New("manifest 嵌套层级过深")
	}
	body, ct, err := c.GetRawManifest(ctx, mirror, repo, ref)
	if err != nil {
		return nil, nil, "", "", err
	}
	var m Manifest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, nil, "", "", fmt.Errorf("解析 manifest 失败: %w", err)
	}
	mediaType := m.MediaType
	if mediaType == "" {
		mediaType = ct
	}
	if mediaType == "" {
		mediaType = MediaTypeOCIManifest
	}
	if m.IsIndex() || mediaType == MediaTypeOCIIndex || mediaType == MediaTypeDockerManifestList {
		desc, err := selectPlatform(m.Manifests, platform)
		if err != nil {
			return nil, nil, "", "", err
		}
		return c.resolveFromMirror(ctx, mirror, repo, desc.Digest, platform, depth+1)
	}
	if m.Config.Digest == "" {
		return nil, nil, "", "", fmt.Errorf("不支持的 manifest 类型 (%s)，请确认镜像使用 schema2/OCI 格式", mediaType)
	}
	return &m, body, mediaType, mirror, nil
}

func selectPlatform(list []Descriptor, platform string) (Descriptor, error) {
	wantOS, wantArch, wantVariant := splitPlatform(platform)
	var available []string
	for _, d := range list {
		if d.Platform == nil {
			continue
		}
		available = append(available, d.Platform.String())
		if d.Platform.OS == wantOS && d.Platform.Architecture == wantArch {
			if wantVariant != "" && d.Platform.Variant != "" && !strings.EqualFold(wantVariant, d.Platform.Variant) {
				continue
			}
			return d, nil
		}
	}
	return Descriptor{}, fmt.Errorf("镜像不包含平台 %s（可用平台: %s）", platform, strings.Join(available, ", "))
}

func splitPlatform(p string) (osName, arch, variant string) {
	parts := strings.Split(p, "/")
	if len(parts) >= 1 {
		osName = parts[0]
	}
	if len(parts) >= 2 {
		arch = parts[1]
	}
	if len(parts) >= 3 {
		variant = parts[2]
	}
	return
}

// OpenBlob 打开一个 blob 流（可选 Range 头）。由调用方负责关闭 Body。
func (c *Client) OpenBlob(ctx context.Context, mirror, repo, digest, rangeHeader string) (*http.Response, error) {
	headers := map[string]string{}
	if rangeHeader != "" {
		headers["Range"] = rangeHeader
	}
	resp, err := c.do(ctx, http.MethodGet, mirror, repo, "/v2/"+repo+"/blobs/"+digest, headers)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, &HTTPStatusError{Code: resp.StatusCode, Body: truncate(string(body), 300), Mirror: mirror}
	}
	return resp, nil
}

// VerifyDigest 计算数据 sha256 并返回 "sha256:hex"。
func VerifyDigest(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func DigestHex(digest string) string {
	return strings.TrimPrefix(digest, "sha256:")
}

// ParseContentRangeTotal 从 Content-Range: bytes start-end/total 解析 total（可能为 -1）。
func ParseContentRangeTotal(header string) int64 {
	idx := strings.LastIndexByte(header, '/')
	if idx < 0 || idx+1 >= len(header) {
		return -1
	}
	n, err := strconv.ParseInt(strings.TrimSpace(header[idx+1:]), 10, 64)
	if err != nil {
		return -1
	}
	return n
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// SetRootCAs 允许外部指定自定义根证书池（如企业代理证书）。
func (c *Client) SetRootCAs(pool *x509.CertPool) {
	for _, hc := range []*http.Client{c.http, c.probeHTTP} {
		tr, ok := hc.Transport.(*http.Transport)
		if !ok || tr == nil {
			continue
		}
		clone := tr.Clone()
		if clone.TLSClientConfig == nil {
			clone.TLSClientConfig = &tls.Config{RootCAs: pool}
		} else {
			cfg := clone.TLSClientConfig.Clone()
			cfg.RootCAs = pool
			clone.TLSClientConfig = cfg
		}
		hc.Transport = clone
	}
}

// PlatformOption 描述镜像支持的一个平台。
type PlatformOption struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	Variant      string `json:"variant"`
	Platform     string `json:"platform"` // os/arch 或 os/arch/variant
}

// InspectPlatforms 从镜像源查询镜像实际支持的平台列表（过滤掉 buildx 证明用的 unknown/unknown 条目）。
// 返回平台列表与实际命中的镜像源。
func (c *Client) InspectPlatforms(ctx context.Context, mirrors []string, ref Reference) ([]PlatformOption, string, error) {
	var lastErr error
	seenMirror := map[string]bool{}
	for _, rawMirror := range mirrors {
		mirror := normalizeMirror(rawMirror)
		if mirror == "" || seenMirror[mirror] {
			continue
		}
		seenMirror[mirror] = true
		body, ct, err := c.GetRawManifest(ctx, mirror, ref.Repo, ref.Ref())
		if err != nil {
			lastErr = err
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, "", err
			}
			continue
		}
		var m Manifest
		if err := json.Unmarshal(body, &m); err != nil {
			lastErr = err
			continue
		}
		mt := m.MediaType
		if mt == "" {
			mt = ct
		}
		if m.IsIndex() || mt == MediaTypeOCIIndex || mt == MediaTypeDockerManifestList {
			seenPlat := map[string]bool{}
			var out []PlatformOption
			for _, d := range m.Manifests {
				if d.Platform == nil {
					continue
				}
				osName := d.Platform.OS
				arch := d.Platform.Architecture
				if osName == "" || arch == "" || osName == "unknown" || arch == "unknown" {
					continue
				}
				p := osName + "/" + arch
				if d.Platform.Variant != "" {
					p += "/" + d.Platform.Variant
				}
				if seenPlat[p] {
					continue
				}
				seenPlat[p] = true
				out = append(out, PlatformOption{
					OS:           osName,
					Architecture: arch,
					Variant:      d.Platform.Variant,
					Platform:     p,
				})
			}
			if len(out) == 0 {
				lastErr = fmt.Errorf("镜像源 %s 的清单中未发现可用平台", mirror)
				continue
			}
			return out, mirror, nil
		}
		// 单平台 manifest：读取 config 中的 os/architecture/variant
		resp, err := c.OpenBlob(ctx, mirror, ref.Repo, m.Config.Digest, "")
		if err != nil {
			lastErr = err
			continue
		}
		cfgBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		var cfg struct {
			OS           string `json:"os"`
			Architecture string `json:"architecture"`
			Variant      string `json:"variant"`
		}
		if err := json.Unmarshal(cfgBytes, &cfg); err != nil || cfg.OS == "" || cfg.Architecture == "" {
			lastErr = errors.New("解析镜像 config 中的平台信息失败")
			continue
		}
		p := cfg.OS + "/" + cfg.Architecture
		if cfg.Variant != "" {
			p += "/" + cfg.Variant
		}
		return []PlatformOption{{
			OS:           cfg.OS,
			Architecture: cfg.Architecture,
			Variant:      cfg.Variant,
			Platform:     p,
		}}, mirror, nil
	}
	if lastErr == nil {
		lastErr = errors.New("没有可用的镜像源")
	}
	return nil, "", fmt.Errorf("查询镜像平台失败: %w", lastErr)
}
