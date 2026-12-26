package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseReference(t *testing.T) {
	cases := []struct {
		in   string
		repo string
		ref  string
		host string
	}{
		{"nginx", "library/nginx", "latest", ""},
		{"nginx:1.27", "library/nginx", "1.27", ""},
		{"library/redis:7", "library/redis", "7", ""},
		{"docker.io/library/alpine:3.20", "library/alpine", "3.20", ""},
		{"docker.m.daocloud.io/library/nginx:1.27", "library/nginx", "1.27", "docker.m.daocloud.io"},
		{"registry.example.com/ns/app:2.0", "ns/app", "2.0", "registry.example.com"},
		{"nginx@sha256:abc123", "library/nginx", "sha256:abc123", ""},
	}
	for _, c := range cases {
		r, err := ParseReference(c.in)
		if err != nil {
			t.Fatalf("ParseReference(%q) err: %v", c.in, err)
		}
		if r.Repo != c.repo || r.Ref() != c.ref {
			t.Errorf("ParseReference(%q) got repo=%s ref=%s", c.in, r.Repo, r.Ref())
		}
		if r.RegistryHost != c.host {
			t.Errorf("ParseReference(%q) host=%s want %s", c.in, r.RegistryHost, c.host)
		}
	}
	if _, err := ParseReference("   "); err == nil {
		t.Fatal("期望空字符串报错")
	}
}

func TestClientAuthAndResolvePlatform(t *testing.T) {
	const platformManifestType = "application/vnd.oci.image.manifest.v1+json"
	layerA := []byte("layer-amd64")
	layerB := []byte("layer-arm64")
	cfg := []byte(`{"architecture":"amd64","os":"linux"}`)
	digest := func(b []byte) string { return sha256Sum(b) }

	manifestAMD := mustJSONManifest(t, layerA, cfg)
	manifestARM := mustJSONManifest(t, layerB, cfg)

	var tokenRequests atomic.Int32
	var baseURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			tokenRequests.Add(1)
			if r.URL.Query().Get("scope") == "" {
				t.Error("token 请求缺少 scope")
			}
			json.NewEncoder(w).Encode(map[string]any{"token": "test-token", "expires_in": 300})
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="test"`, baseURL))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v2/library/nginx/manifests/1.27":
			w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
			json.NewEncoder(w).Encode(map[string]any{
				"schemaVersion": 2,
				"mediaType":     "application/vnd.oci.image.index.v1+json",
				"manifests": []map[string]any{
					{"mediaType": platformManifestType, "digest": digest(manifestAMD), "size": len(manifestAMD), "platform": map[string]string{"os": "linux", "architecture": "amd64"}},
					{"mediaType": platformManifestType, "digest": digest(manifestARM), "size": len(manifestARM), "platform": map[string]string{"os": "linux", "architecture": "arm64"}},
				},
			})
		default:
			if strings.HasPrefix(r.URL.Path, "/v2/library/nginx/manifests/sha256:") {
				want := strings.TrimPrefix(r.URL.Path, "/v2/library/nginx/manifests/")
				for _, mb := range [][]byte{manifestAMD, manifestARM} {
					if digest(mb) == want {
						w.Header().Set("Content-Type", platformManifestType)
						w.Write(mb)
						return
					}
				}
			}
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	baseURL = srv.URL

	c := NewClient()
	ctx := context.Background()

	// 坏镜像源排在第一位，测试故障转移
	mirrors := []string{"http://127.0.0.1:1", srv.URL}
	ref, _ := ParseReference("nginx:1.27")
	m, _, _, used, err := c.ResolveManifest(ctx, mirrors, ref, "linux/arm64")
	if err != nil {
		t.Fatalf("ResolveManifest err: %v", err)
	}
	if used != srv.URL {
		t.Errorf("used mirror = %s", used)
	}
	if len(m.Layers) != 1 || m.Layers[0].Digest != digest(layerB) {
		t.Errorf("未选中 arm64 层: %+v", m)
	}
	if tokenRequests.Load() != 1 {
		t.Errorf("token 应只请求 1 次（有缓存），实际 %d", tokenRequests.Load())
	}
}

func mustJSONManifest(t *testing.T, layer, cfg []byte) []byte {
	t.Helper()
	b, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config":        map[string]any{"mediaType": "application/vnd.oci.image.config.v1+json", "digest": sha256Sum(cfg), "size": len(cfg)},
		"layers":        []map[string]any{{"mediaType": "application/vnd.oci.image.layer.v1.tar+gzip", "digest": sha256Sum(layer), "size": len(layer)}},
	})
	return b
}

func sha256Sum(b []byte) string {
	h := sha256.New()
	h.Write(b)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}
