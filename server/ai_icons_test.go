package main

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAIConnectorBranding(t *testing.T) {
	f := newGrantFixture(t)
	token := f.issue()
	type icon struct {
		Src, MimeType string
		Sizes         []string
	}
	type info struct {
		Icons      []icon
		WebsiteURL string
	}
	type reply struct {
		Result struct {
			ServerInfo info
			Tools      []info
		}
	}
	rpc := func(body, protocol string) reply {
		t.Helper()
		r := grantRequest("POST", "/mcp", body, "")
		r.Host = "different.example"
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("MCP-Protocol-Version", protocol)
		var result reply
		if err := json.Unmarshal([]byte(f.check(r, 200)), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	const current = "2025-11-25"
	server := rpc(grantInitialize, current).Result.ServerInfo
	if server.WebsiteURL != grantOrigin || len(server.Icons) != 2 {
		t.Fatal(server)
	}
	if server.Icons[0].Src != grantOrigin+"/favicon.png" || server.Icons[0].MimeType != "image/png" || server.Icons[1].Src != grantOrigin+"/favicon.svg" || server.Icons[1].MimeType != "image/svg+xml" {
		t.Fatal(server.Icons)
	}
	tools := rpc(`{"jsonrpc":"2.0","method":"tools/list","id":2}`, current).Result.Tools
	if len(tools) == 0 {
		t.Fatal("missing tools")
	}
	for _, tool := range tools {
		if len(tool.Icons) != 2 || tool.Icons[0].Src != server.Icons[0].Src {
			t.Fatal(tool)
		}
	}
	legacy := rpc(strings.Replace(grantInitialize, current, "2025-06-18", 1), "2025-06-18")
	if legacy.Result.ServerInfo.Icons != nil {
		t.Fatal("unexpected icons in legacy protocol")
	}

	// Public icon requests must reach actual files, not the SPA fallback.
	f.s.static = newStaticHandler(*f.s.cfg)
	handler := f.s.routes()
	for path, size := range map[string]int{"/favicon.png": 128, "/apple-touch-icon.png": 180, "/favicon.ico": 0, "/favicon.svg": 0} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", grantOrigin+path, nil))
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "image/") {
			t.Fatalf("%s: %d %s", path, w.Code, w.Header().Get("Content-Type"))
		}
		if size != 0 {
			cfg, err := png.DecodeConfig(w.Body)
			if err != nil || cfg.Width != size || cfg.Height != size {
				t.Fatalf("%s: %v %v", path, cfg, err)
			}
		} else if path == "/favicon.ico" && !bytes.HasPrefix(w.Body.Bytes(), []byte{0, 0, 1, 0, 4, 0}) {
			t.Fatal("invalid multi-size ICO")
		}
	}
}
