package warp

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"

	"vps-auto-deploy/internal/component"
)

func TestDriverMetadata(t *testing.T) {
	d := NewDriver()
	if d.Name() != "warp-go" {
		t.Fatalf("expected name warp-go, got %s", d.Name())
	}
	if d.Category() != "network" {
		t.Fatalf("expected category network, got %s", d.Category())
	}
	if d.DisplayName() == "" || d.Description() == "" {
		t.Fatalf("display name and description must not be empty")
	}
}

func TestSelectAssetForArch(t *testing.T) {
	assets := []component.GitHubAsset{
		{Name: "warp-go_1.0.8_linux_amd64v4.tar.gz", BrowserDownloadURL: "https://example.com/v4"},
		{Name: "warp-go_1.0.8_linux_amd64v3.tar.gz", BrowserDownloadURL: "https://example.com/v3"},
		{Name: "warp-go_1.0.8_linux_amd64.tar.gz", BrowserDownloadURL: "https://example.com/amd64"},
		{Name: "warp-go_1.0.8_linux_arm64.tar.gz", BrowserDownloadURL: "https://example.com/arm64"},
		{Name: "warp-go_1.0.8_linux_armv7.tar.gz", BrowserDownloadURL: "https://example.com/armv7"},
	}

	got, ok := selectAssetForArch(assets, "amd64")
	if !ok || got.Name != "warp-go_1.0.8_linux_amd64.tar.gz" {
		t.Fatalf("expected exact amd64 asset, got %+v (ok=%v)", got, ok)
	}

	got, ok = selectAssetForArch(assets, "arm64")
	if !ok || got.Name != "warp-go_1.0.8_linux_arm64.tar.gz" {
		t.Fatalf("expected arm64 asset, got %+v (ok=%v)", got, ok)
	}

	got, ok = selectAssetForArch(assets, "arm")
	if !ok || got.Name != "warp-go_1.0.8_linux_armv7.tar.gz" {
		t.Fatalf("expected armv7 asset, got %+v (ok=%v)", got, ok)
	}

	if _, ok := selectAssetForArch(assets, "mips64"); ok {
		t.Fatalf("expected unsupported arch to return false")
	}
}

func TestExtractTarGzToDir(t *testing.T) {
	tmpDir := t.TempDir()
	archivePath := filepath.Join(tmpDir, "warp-go.tar.gz")
	destDir := filepath.Join(tmpDir, "dest")
	if err := os.MkdirAll(destDir, 0750); err != nil {
		t.Fatal(err)
	}

	// 预先写入用户 warp.conf 验证不会被覆盖
	existingConf := filepath.Join(destDir, "warp.conf")
	if err := os.WriteFile(existingConf, []byte("user-config"), 0600); err != nil {
		t.Fatal(err)
	}

	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)

	entries := []struct {
		name     string
		content  string
		mode     int64
		typeflag byte
	}{
		{"warp-go", "binary-content", 0755, tar.TypeReg},
		{"warp.conf", "default-config", 0600, tar.TypeReg},
		{"../escape", "bad", 0644, tar.TypeReg},
		{"evil-link", "", 0777, tar.TypeSymlink},
	}
	for _, e := range entries {
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     e.mode,
			Size:     int64(len(e.content)),
			Typeflag: e.typeflag,
		}
		if e.typeflag == tar.TypeSymlink {
			hdr.Linkname = "/etc/passwd"
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if e.typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(e.content)); err != nil {
				t.Fatal(err)
			}
		}
	}
	_ = tw.Close()
	_ = gw.Close()
	_ = f.Close()

	if err := extractTarGzToDir(archivePath, destDir); err != nil {
		t.Fatalf("extract failed: %v", err)
	}

	if data, err := os.ReadFile(filepath.Join(destDir, "warp-go")); err != nil || string(data) != "binary-content" {
		t.Fatalf("expected extracted warp-go binary, got %q (err=%v)", string(data), err)
	}
	if data, err := os.ReadFile(existingConf); err != nil || string(data) != "user-config" {
		t.Fatalf("expected existing warp.conf preserved, got %q (err=%v)", string(data), err)
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "escape")); !os.IsNotExist(err) {
		t.Fatalf("zip-slip file should not exist")
	}
	if _, err := os.Lstat(filepath.Join(destDir, "evil-link")); !os.IsNotExist(err) {
		t.Fatalf("symlink should not be extracted")
	}
}

func TestParseAndUpdateConfigOptions(t *testing.T) {
	sample := `[Account]
Device = dev-123
PrivateKey = super-secret-key
Token = super-secret-token

[Device]
Name = WARP
MTU = 1420

[Peer]
PublicKey = pub-key
Endpoint = 162.159.193.10:2408
#AllowedIPs = 0.0.0.0/0, ::/0
`
	summary := ParseConfigSummary(sample)
	if !summary.HasAccount || summary.DeviceID != "dev-123" {
		t.Fatalf("expected account parsed, got %+v", summary)
	}
	if summary.MTU != 1420 || summary.Endpoint != "162.159.193.10:2408" || summary.Mode != "non_global" {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	updated := UpdateConfigOptions(sample, "162.159.192.1:2408", 1280, "0.0.0.0/0")
	summary2 := ParseConfigSummary(updated)
	if summary2.Endpoint != "162.159.192.1:2408" || summary2.MTU != 1280 || summary2.Mode != "ipv4_only" {
		t.Fatalf("unexpected updated summary: %+v\ncontent:\n%s", summary2, updated)
	}
	if !summary2.HasAccount || summary2.DeviceID != "dev-123" {
		t.Fatalf("expected [Account] preserved after update, got %+v", summary2)
	}

	safe := UpdateConfigOptions(updated, "162.159.192.1:2408", 1280, "")
	summary3 := ParseConfigSummary(safe)
	if summary3.Mode != "non_global" || summary3.AllowedIPs != "" {
		t.Fatalf("expected non_global after clearing AllowedIPs, got %+v", summary3)
	}
}

func TestValidateConfigAndHelpers(t *testing.T) {
	valid := `[Account]
PrivateKey = abc
[Peer]
PublicKey = xyz
`
	if err := ValidateConfig(valid); err != nil {
		t.Fatalf("expected valid config, got %v", err)
	}
	if err := ValidateConfig("[Account]\nDevice=1"); err == nil {
		t.Fatalf("expected invalid config without [Peer]")
	}
	if hint := HumanizeWarpError("HTTP 429 Too Many Requests"); hint == "" {
		t.Fatalf("expected humanized hint for 429")
	}
	trace := ParseTrace("ip=104.28.1.1\nloc=JP\ncolo=NRT\nwarp=on\n")
	if !trace.Active || trace.Warp != "on" || trace.Loc != "JP" || trace.Colo != "NRT" || trace.IP != "104.28.1.1" {
		t.Fatalf("unexpected trace parse result: %+v", trace)
	}
	if hint := HumanizeWarpError(`{"code":1070,"message":"We are no longer accepting referral codes."}`); hint == "" {
		t.Fatalf("expected humanized hint for code 1070")
	}

	priv, pub, err := generateX25519KeyPair()
	if err != nil || len(priv) == 0 || len(pub) == 0 {
		t.Fatalf("generateX25519KeyPair failed: %v", err)
	}
	conf := buildWarpConf("dev-uuid", priv, "tok-xyz", "free", "test-node", "", "")
	if err := ValidateConfig(conf); err != nil {
		t.Fatalf("generated warp.conf failed validation: %v\n%s", err, conf)
	}
	summary := ParseConfigSummary(conf)
	if !summary.HasAccount || summary.DeviceID != "dev-uuid" || summary.AccountType != "free" || summary.Mode != "non_global" {
		t.Fatalf("unexpected summary for generated warp.conf: %+v", summary)
	}

	sampleJWT := "eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.sig_abc-123"
	if got := ExtractTeamJWT("com.cloudflare.warp://myteam.cloudflareaccess.com/auth?token=" + sampleJWT); got != sampleJWT {
		t.Fatalf("expected extracted JWT %q, got %q", sampleJWT, got)
	}
	if got := ExtractTeamJWT("not-a-jwt"); got != "" {
		t.Fatalf("expected empty JWT for invalid input, got %q", got)
	}
	teamConf := buildWarpConf("team-dev", priv, "tok-team", "team", "vps", "", "")
	if s := ParseConfigSummary(teamConf); s.AccountType != "team" {
		t.Fatalf("expected account_type team, got %q", s.AccountType)
	}

	if !isLoopbackHost("127.0.0.1") || !isLoopbackHost("localhost") || !isLoopbackHost("::1") {
		t.Fatalf("expected loopback hosts to pass")
	}
	if isLoopbackHost("169.254.169.254") || isLoopbackHost("example.com") {
		t.Fatalf("expected non-loopback hosts to be rejected")
	}
	if _, err := CheckTraceWithOptions("proxy", "socks5://169.254.169.254:1080", ""); err == nil {
		t.Fatalf("expected SSRF non-loopback proxy to be rejected")
	}
	if got := parseWarpCliProxyPort("Proxy port: 40000\nMode: WarpProxy"); got != 40000 {
		t.Fatalf("expected parsed proxy port 40000, got %d", got)
	}
	if got := parseWarpCliProxyPort("Mode: Warp"); got != 0 {
		t.Fatalf("expected 0 when no proxy port present, got %d", got)
	}
}
