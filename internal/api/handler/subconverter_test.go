package handler

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"vps-auto-deploy/internal/component/subconverter"
	"vps-auto-deploy/internal/model"
)

func TestRollbackSubconverter(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "pref.ini")

	oldContent := []byte("[common]\nport=25500\nlisten=127.0.0.1\n")
	newContent := []byte("[common]\nport=99999\nlisten=invalid\n")

	if err := os.WriteFile(cfgPath, newContent, 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	drv := subconverter.NewDriver()
	rollbackSubconverter(cfgPath, oldContent, drv)

	restored, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("failed to read restored config: %v", err)
	}
	if string(restored) != string(oldContent) {
		t.Errorf("expected restored content %s, got %s", string(oldContent), string(restored))
	}
}

func TestSaveSubconverterConfigValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/subconverter/config", SaveSubconverterConfig)

	// 1. 测试非法端口 (>65535)
	badPortReq := SaveSubconverterConfigRequest{
		Port:   70000,
		Listen: "127.0.0.1",
	}
	body, _ := json.Marshal(badPortReq)
	req := httptest.NewRequest(http.MethodPost, "/subconverter/config", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for port > 65535, got %d", w.Code)
	}

	// 2. 测试非法 IP 地址
	badIPReq := SaveSubconverterConfigRequest{
		Port:   25500,
		Listen: "999.888.777.666",
	}
	body, _ = json.Marshal(badIPReq)
	req = httptest.NewRequest(http.MethodPost, "/subconverter/config", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for invalid listen IP, got %d", w.Code)
	}

	// 3. 测试 raw_content 中包含非法端口
	badRawReq := SaveSubconverterConfigRequest{
		RawContent: "[common]\nport=88888\nlisten=127.0.0.1\n",
	}
	body, _ = json.Marshal(badRawReq)
	req = httptest.NewRequest(http.MethodPost, "/subconverter/config", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for raw_content with invalid port, got %d", w.Code)
	}
}

func TestCustomRulesHandler(t *testing.T) {
	_, _ = model.InitDB(":memory:")
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/subconverter/custom-rules", GetSubconverterCustomRules)
	r.POST("/subconverter/custom-rules", SaveSubconverterCustomRules)
	r.GET("/subconverter/templates", ListSubconverterTemplates)

	// 1. 获取默认自定义规则模板（此时文件可能尚未落盘，应返回预置范例）
	req := httptest.NewRequest(http.MethodGet, "/subconverter/custom-rules", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for GetSubconverterCustomRules, got %d", w.Code)
	}

	var getResp struct {
		Path    string `json:"path"`
		Exists  bool   `json:"exists"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("unmarshal json failed: %v", err)
	}
	if getResp.Content == "" {
		t.Errorf("expected non-empty default custom rules content")
	}

	// 2. 保存自定义规则内容
	customContent := "[custom]\ncustom_group=测试策略组`select`.*"
	saveBody, _ := json.Marshal(map[string]string{"content": customContent})
	req = httptest.NewRequest(http.MethodPost, "/subconverter/custom-rules", bytes.NewReader(saveBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for SaveSubconverterCustomRules, got %d: %s", w.Code, w.Body.String())
	}

	// 3. 再次获取，验证已成功落盘
	req = httptest.NewRequest(http.MethodGet, "/subconverter/custom-rules", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	_ = json.Unmarshal(w.Body.Bytes(), &getResp)
	if !getResp.Exists || getResp.Content != customContent {
		t.Errorf("expected content '%s', got '%s'", customContent, getResp.Content)
	}

	// 4. 获取模板列表，验证 custom_rules.ini 处于模板选项中
	req = httptest.NewRequest(http.MethodGet, "/subconverter/templates", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var templates []RuleTemplateItem
	_ = json.Unmarshal(w.Body.Bytes(), &templates)
	foundCustom := false
	for _, tpl := range templates {
		if tpl.Name == "custom_rules.ini" && tpl.ConfigValue == "config/custom_rules.ini" {
			foundCustom = true
			break
		}
	}
	if !foundCustom {
		t.Errorf("expected custom_rules.ini found in templates list")
	}
}

func TestSaveAndGetSubconverterConfigPersistence(t *testing.T) {
	t.Setenv("SKIP_SERVICE_RELOAD", "1")
	// 初始化内存数据库
	dbPath := filepath.Join(t.TempDir(), "test_subconverter.db")
	_, err := model.InitDB(dbPath)
	if err != nil {
		t.Fatalf("init db: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/subconverter/config", GetSubconverterConfig)
	r.POST("/subconverter/config", SaveSubconverterConfig)

	// 1. 保存结构化配置，包含 exclude_remarks="socks-in"
	saveReq := SaveSubconverterConfigRequest{
		IsRaw:         false,
		Listen:        "127.0.0.1",
		Port:          25500,
		ExcludeRemark: "socks-in",
		IncludeRemark: "HK",
		DefaultConfig: "config/ACL4SSR_Online.ini",
	}
	body, _ := json.Marshal(saveReq)
	req := httptest.NewRequest(http.MethodPost, "/subconverter/config", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for SaveSubconverterConfig, got %d: %s", w.Code, w.Body.String())
	}

	// 2. 验证数据库中已持久化配置
	dbExclude, err := model.GetSetting("subconverter_exclude_remarks")
	if err != nil || dbExclude != "socks-in" {
		t.Fatalf("expected db subconverter_exclude_remarks='socks-in', got: %s (err: %v)", dbExclude, err)
	}

	// 3. 验证通过 GET 读取返回的配置
	req = httptest.NewRequest(http.MethodGet, "/subconverter/config", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for GetSubconverterConfig, got %d", w.Code)
	}
	var resp SubconverterConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.ExcludeRemark != "socks-in" {
		t.Fatalf("expected exclude_remarks='socks-in', got: %s", resp.ExcludeRemark)
	}

	// 4. 模拟组件升级或文件被清理（删除磁盘 pref.ini）
	configPath := subconverter.GetConfigPath()
	_ = os.Remove(configPath)

	// 再次调用 GET /subconverter/config，验证自动从数据库兜底还原
	req = httptest.NewRequest(http.MethodGet, "/subconverter/config", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for GetSubconverterConfig after file removal, got %d", w.Code)
	}
	var restoredResp SubconverterConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &restoredResp)
	if restoredResp.ExcludeRemark != "socks-in" {
		t.Fatalf("expected exclude_remarks restored from SQLite as 'socks-in', got: %s", restoredResp.ExcludeRemark)
	}

	// 验证磁盘上的 pref.ini 已被重新创建并包含 exclude_remarks
	recreatedData, err := os.ReadFile(configPath)
	if err != nil || !bytes.Contains(recreatedData, []byte("exclude_remarks=socks-in")) {
		t.Fatalf("expected recreated pref.ini on disk with exclude_remarks, got: %s (err: %v)", string(recreatedData), err)
	}
}

func TestIsSafeLocalTemplate(t *testing.T) {
	// 确保 custom_rules.ini 存在
	if err := EnsureCustomRulesFile(); err != nil {
		t.Fatalf("ensure custom rules file: %v", err)
	}

	// 合法模板
	if !IsSafeLocalTemplate("config/custom_rules.ini") {
		t.Errorf("expected config/custom_rules.ini to be safe")
	}

	// 非法穿越路径
	unsafePaths := []string{
		"../etc/passwd",
		"../../secret.key",
		"/etc/shadow",
		"config/../../etc/passwd",
		"http://evil.com",
		"https://evil.com",
		"config/not_exist_file_9999.ini",
		"config/illegal.sh",
		"",
	}
	for _, p := range unsafePaths {
		if IsSafeLocalTemplate(p) {
			t.Errorf("expected path '%s' to be unsafe", p)
		}
	}
}

func TestPatchSingboxTLSAndTransportSNI(t *testing.T) {
	rawJSON := []byte(`{
  "outbounds": [
    {
      "type": "vless",
      "tag": "test-vless",
      "server": "45.76.207.88",
      "server_port": 443,
      "sni": "argo.example.com",
      "tls": {
        "enabled": true
      },
      "transport": {
        "type": "ws",
        "path": "/ws",
        "headers": {}
      }
    }
  ]
}`)

	patched := PatchSingboxTLSAndTransportSNI(rawJSON)

	var root map[string]interface{}
	if err := json.Unmarshal(patched, &root); err != nil {
		t.Fatalf("unmarshal patched failed: %v", err)
	}

	outbounds := root["outbounds"].([]interface{})
	ob := outbounds[0].(map[string]interface{})
	tls := ob["tls"].(map[string]interface{})
	if tls["server_name"] != "argo.example.com" {
		t.Errorf("expected tls.server_name == 'argo.example.com', got '%v'", tls["server_name"])
	}

	transport := ob["transport"].(map[string]interface{})
	headers := transport["headers"].(map[string]interface{})
	if headers["Host"] != "argo.example.com" {
		t.Errorf("expected transport.headers.Host == 'argo.example.com', got '%v'", headers["Host"])
	}
}

func TestPatchClashPacketEncoding(t *testing.T) {
	sourceURLs := strings.Join([]string{
		"vless://uuid-1@1.2.3.4:443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=dl.google.com&fp=chrome&pbk=abc&sid=123&type=tcp&packetEncoding=xudp#US%20%7C%20reality-443",
		"vless://uuid-2@5.6.7.8:443?encryption=none&security=tls&type=ws#JP%20%7C%20ws-443",
		"vless://uuid-3@9.9.9.9:8443?encryption=none&security=reality&type=tcp&packetEncoding=none#HK%20%7C%20reality-none",
	}, "|")

	rawYAML := []byte(`mixed-port: 7890
proxies:
  - {name: "🇺🇸 US | reality-443", type: vless, server: 1.2.3.4, port: 443, uuid: uuid-1, udp: true}
  - {name: "JP | ws-443", type: vless, server: 5.6.7.8, port: 443, uuid: uuid-2, udp: true}
  - {name: "HK | reality-none", type: vless, server: 9.9.9.9, port: 8443, uuid: uuid-3, udp: true}
  - {name: "SS-Node", type: ss, server: 2.2.2.2, port: 8388}
`)

	patched := string(PatchClashPacketEncoding(rawYAML, sourceURLs))

	if !strings.Contains(patched, "packet-encoding: xudp") {
		t.Fatalf("expected patched Clash YAML to contain 'packet-encoding: xudp', got:\n%s", patched)
	}
	if strings.Count(patched, "packet-encoding:") != 1 {
		t.Fatalf("expected exactly 1 node to have packet-encoding, got:\n%s", patched)
	}
	if strings.Contains(patched, "packet-encoding: none") {
		t.Fatalf("expected 'none' packetEncoding not to be injected, got:\n%s", patched)
	}
}

func TestResolveAndCacheRemoteTemplate_Security(t *testing.T) {
	// 1. 空 URL
	if _, err := ResolveAndCacheRemoteTemplate(""); err == nil {
		t.Errorf("expected error for empty url")
	}

	// 2. 非 HTTPS 协议
	if _, err := ResolveAndCacheRemoteTemplate("http://raw.githubusercontent.com/test.ini"); err == nil {
		t.Errorf("expected error for non-https url")
	}

	// 3. SSRF 回环与局域网 IP
	if _, err := ResolveAndCacheRemoteTemplate("https://127.0.0.1:25500/test.ini"); err == nil {
		t.Errorf("expected error for loopback ip")
	}
	if _, err := ResolveAndCacheRemoteTemplate("https://192.168.1.1/test.ini"); err == nil {
		t.Errorf("expected error for private ip")
	}

	// 4. 未受信任域名
	if _, err := ResolveAndCacheRemoteTemplate("https://evil-attacker.com/rule.ini"); err == nil {
		t.Errorf("expected error for untrusted domain")
	}

	// 5. 本地缓存复用测试
	compDir := subconverter.GetComponentDir()
	cacheDir := filepath.Join(compDir, "config", "cache")
	_ = os.MkdirAll(cacheDir, 0755)

	testURL := "https://raw.githubusercontent.com/JayYang1991/ACL4SSR/refs/heads/main/Clash/config/ACL4SSR_Online_Bespoke.ini"
	// 手动创建缓存文件模拟已缓存状态
	h := sha256Sum([]byte(testURL))
	mockCacheFile := filepath.Join(cacheDir, h + ".ini")
	_ = os.WriteFile(mockCacheFile, []byte("[custom]\nrule=direct\n"), 0600)
	defer os.Remove(mockCacheFile)

	rel, err := ResolveAndCacheRemoteTemplate(testURL)
	if err != nil {
		t.Fatalf("expected cache hit for testURL, got error: %v", err)
	}
	expectedRel := filepath.Join("config", "cache", h + ".ini")
	if rel != expectedRel {
		t.Errorf("expected rel path %s, got %s", expectedRel, rel)
	}

	if !IsSafeLocalTemplate(rel) {
		t.Errorf("expected cached path %s to be recognized as safe local template", rel)
	}
}

func sha256Sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:16])
}
