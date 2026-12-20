package warp

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	cloudflareRegURL        = "https://api.cloudflareclient.com/v0a2158/reg"
	defaultWARPEndpoint     = "162.159.193.10:2408"
	defaultWARPPeerPubKey   = "bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo="
	cloudflareClientVersion = "a-6.10-2158"
)

type cfRegRequest struct {
	Key       string `json:"key"`
	InstallID string `json:"install_id"`
	FCMToken  string `json:"fcm_token"`
	TOS       string `json:"tos"`
	Model     string `json:"model"`
	Type      string `json:"type"`
	Locale    string `json:"locale"`
	Name      string `json:"name,omitempty"`
}

type cfRegResponse struct {
	ID      string `json:"id"`
	Token   string `json:"token"`
	Account struct {
		AccountType string `json:"account_type"`
	} `json:"account"`
	Config struct {
		Peers []struct {
			PublicKey string `json:"public_key"`
			Endpoint  struct {
				Host string `json:"host"`
				V4   string `json:"v4"`
			} `json:"endpoint"`
		} `json:"peers"`
	} `json:"config"`
	Success bool `json:"success"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
}

// generateX25519KeyPair 使用 Go 标准库生成 WireGuard X25519 密钥对（Base64 编码）
func generateX25519KeyPair() (privB64, pubB64 string, err error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(priv.Bytes()),
		base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()),
		nil
}

func buildWarpConf(deviceID, privKey, token, accountType, deviceName, peerPubKey, endpoint string) string {
	if accountType == "" {
		accountType = "free"
	}
	if peerPubKey == "" {
		peerPubKey = defaultWARPPeerPubKey
	}
	if endpoint == "" {
		endpoint = defaultWARPEndpoint
	}
	var sb strings.Builder
	sb.WriteString("[Account]\n")
	sb.WriteString(fmt.Sprintf("Device = %s\n", deviceID))
	sb.WriteString(fmt.Sprintf("PrivateKey = %s\n", privKey))
	sb.WriteString(fmt.Sprintf("Token = %s\n", token))
	sb.WriteString(fmt.Sprintf("Type = %s\n", accountType))
	sb.WriteString("Model = PC\n")
	if strings.TrimSpace(deviceName) != "" {
		sb.WriteString(fmt.Sprintf("Name = %s\n", strings.TrimSpace(deviceName)))
	}
	sb.WriteString("\n[Device]\n")
	sb.WriteString("Name = WARP\n")
	sb.WriteString("MTU = 1280\n")
	sb.WriteString("\n[Peer]\n")
	sb.WriteString(fmt.Sprintf("PublicKey = %s\n", peerPubKey))
	sb.WriteString(fmt.Sprintf("Endpoint = %s\n", endpoint))
	sb.WriteString("#AllowedIPs = 0.0.0.0/0, ::/0\n")
	return sb.String()
}

var jwtExtractRegex = regexp.MustCompile(`(eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)`)

// ExtractTeamJWT 从用户输入中安全提取 Cloudflare Access JWT Token
// 兼容：纯 JWT、com.cloudflare.warp://...auth?token=eyJ... 回调链接或网页源码片段
func ExtractTeamJWT(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if m := jwtExtractRegex.FindString(trimmed); m != "" {
		return m
	}
	return ""
}

// registerViaCloudflareAPI 直接调用 Cloudflare 官方注册接口
// - teamToken 为空时注册免费版 Consumer WARP（不携带已废弃的 referrer 字段，规避 code 1070）
// - teamToken 非空时通过 Cf-Access-Jwt-Assertion 请求头注册 Zero Trust / Teams 设备
func registerViaCloudflareAPI(deviceName, teamToken string) (confContent string, accountType string, summaryMsg string, err error) {
	jwt := ""
	if strings.TrimSpace(teamToken) != "" {
		jwt = ExtractTeamJWT(teamToken)
		if jwt == "" {
			return "", "", "", fmt.Errorf("未识别到有效的 Cloudflare Access JWT（请粘贴完整的 com.cloudflare.warp:// 回调链接或以 eyJ 开头的 Token）")
		}
	}

	privB64, pubB64, err := generateX25519KeyPair()
	if err != nil {
		return "", "", "", fmt.Errorf("生成 X25519 密钥对失败: %w", err)
	}

	reqBody := cfRegRequest{
		Key:       pubB64,
		InstallID: "",
		FCMToken:  "",
		TOS:       time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		Model:     "PC",
		Type:      "Android",
		Locale:    "en_US",
		Name:      strings.TrimSpace(deviceName),
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", "", "", err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cloudflareRegURL, bytes.NewReader(payload))
	if err != nil {
		return "", "", "", err
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("User-Agent", "okhttp/3.12.1")
	req.Header.Set("CF-Client-Version", cloudflareClientVersion)
	if jwt != "" {
		req.Header.Set("Cf-Access-Jwt-Assertion", jwt)
	}

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", "", fmt.Errorf("请求 Cloudflare 注册接口失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", "", "", fmt.Errorf("读取 Cloudflare 响应失败: %w", err)
	}

	var parsed cfRegResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", "", string(body), fmt.Errorf("解析 Cloudflare 注册响应失败 (HTTP %d): %w", resp.StatusCode, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 || parsed.ID == "" || parsed.Token == "" {
		return "", "", string(body), fmt.Errorf("Cloudflare 注册失败 (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	peerPubKey := defaultWARPPeerPubKey
	endpoint := defaultWARPEndpoint
	if len(parsed.Config.Peers) > 0 {
		p := parsed.Config.Peers[0]
		if p.PublicKey != "" {
			peerPubKey = p.PublicKey
		}
		if p.Endpoint.Host != "" {
			endpoint = p.Endpoint.Host
		} else if p.Endpoint.V4 != "" {
			endpoint = p.Endpoint.V4
		}
	}

	fallbackType := "free"
	planLabel := "免费账户"
	if jwt != "" {
		fallbackType = "team"
		planLabel = "Zero Trust / Teams"
	}
	finalType := orDefault(parsed.Account.AccountType, fallbackType)
	if jwt != "" && finalType == "free" {
		finalType = "team"
	}

	conf := buildWarpConf(parsed.ID, privB64, parsed.Token, finalType, deviceName, peerPubKey, endpoint)
	msg := fmt.Sprintf("注册成功（%s）\nDevice: %s\nType: %s\nEndpoint: %s\n已默认注释 AllowedIPs（非全局安全模式）",
		planLabel,
		parsed.ID,
		finalType,
		endpoint,
	)
	return conf, finalType, msg, nil
}

func orDefault(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
