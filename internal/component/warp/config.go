package warp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"vps-auto-deploy/internal/pkg/executil"
)

// ConfigSummary warp.conf 脱敏摘要信息
type ConfigSummary struct {
	HasAccount  bool   `json:"has_account"`
	AccountType string `json:"account_type,omitempty"`
	DeviceID    string `json:"device_id,omitempty"`
	Endpoint    string `json:"endpoint"`
	MTU         int    `json:"mtu"`
	AllowedIPs  string `json:"allowed_ips"`
	Mode        string `json:"mode"` // "unconfigured" | "non_global" | "global" | "ipv4_only" | "ipv6_only" | "custom"
}

// ReadConfig 读取 warp.conf 原始内容
func ReadConfig() (string, bool, error) {
	confPath := GetConfigPath()
	/* #nosec G304 - internal component config file */
	data, err := os.ReadFile(confPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	return string(data), true, nil
}

// SaveConfig 安全写入 warp.conf (0600 权限)，若原文件已存在则自动备份至 warp.conf.bak
func SaveConfig(content string) error {
	confPath := GetConfigPath()
	if err := os.MkdirAll(filepath.Dir(confPath), 0750); err != nil {
		return fmt.Errorf("create config dir failed: %w", err)
	}
	if oldData, err := os.ReadFile(confPath); err == nil && len(oldData) > 0 {
		_ = os.WriteFile(confPath+".bak", oldData, 0600)
	}
	tmpPath := confPath + ".tmp"
	if err := os.WriteFile(tmpPath, []byte(content), 0600); err != nil {
		return fmt.Errorf("write temp config failed: %w", err)
	}
	if err := os.Rename(tmpPath, confPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace config failed: %w", err)
	}
	return nil
}

// ValidateConfig 基础校验 warp.conf 是否包含必要的 [Account] 与 [Peer] 配置段
func ValidateConfig(content string) error {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return fmt.Errorf("配置内容不能为空")
	}
	hasAccount := false
	hasPeer := false
	hasPrivateKey := false
	hasPublicKey := false
	section := ""

	scanner := bufio.NewScanner(strings.NewReader(trimmed))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			if section == "account" {
				hasAccount = true
			} else if section == "peer" {
				hasPeer = true
			}
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(parts[0]))
		val := strings.TrimSpace(parts[1])
		if section == "account" && key == "privatekey" && val != "" {
			hasPrivateKey = true
		}
		if section == "peer" && key == "publickey" && val != "" {
			hasPublicKey = true
		}
	}
	if !hasAccount {
		return fmt.Errorf("缺少必要的 [Account] 配置段")
	}
	if !hasPeer {
		return fmt.Errorf("缺少必要的 [Peer] 配置段")
	}
	if !hasPrivateKey {
		return fmt.Errorf("[Account] 段缺少 PrivateKey")
	}
	if !hasPublicKey {
		return fmt.Errorf("[Peer] 段缺少 PublicKey")
	}
	return nil
}

// HumanizeWarpError 将 warp-go 常见报错映射为可读中文排查建议
func HumanizeWarpError(raw string) string {
	lower := strings.ToLower(raw)
	switch {
	case strings.Contains(lower, "401") || strings.Contains(lower, "403") || strings.Contains(lower, "jwt") || strings.Contains(lower, "unauthorized"):
		return "Zero Trust JWT 校验未通过或已过期，请重新打开 https://<team-name>.cloudflareaccess.com/warp 登录获取最新 Token 后立即重试。"
	case strings.Contains(lower, "1070") || strings.Contains(lower, "referral code"):
		return "Cloudflare 已于 2024-11 下线推荐码接口（code 1070）。面板已切换为直连 Cloudflare 免费注册接口，请升级至最新面板版本后重试。"
	case strings.Contains(lower, "429") || strings.Contains(lower, "too many requests") || strings.Contains(lower, "rate limit"):
		return "Cloudflare API 触发限流（429），请等待几分钟后再重试注册。"
	case strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded"):
		return "连接 Cloudflare 注册接口超时，请检查 VPS 出网连通性或 DNS 设置。"
	case strings.Contains(lower, "/dev/net/tun") || strings.Contains(lower, "no such file or directory") && strings.Contains(lower, "tun"):
		return "系统缺少 /dev/net/tun 设备（常见于 OpenVZ/LXC 容器）。请改用「一键导入为 Sing-box 出站」的用户态 WireGuard 模式。"
	case strings.Contains(lower, "permission denied") || strings.Contains(lower, "operation not permitted"):
		return "权限不足，请确认服务以具备 CAP_NET_ADMIN 的身份或 Root 权限运行。"
	case strings.Contains(lower, "address already in use"):
		return "接口或端口已被占用，请检查是否已有其他 WARP/WireGuard 实例正在运行。"
	default:
		return ""
	}
}

// TraceResult Cloudflare cdn-cgi/trace 检测结果
type TraceResult struct {
	IP     string `json:"ip"`
	Loc    string `json:"loc"`
	Colo   string `json:"colo"`
	Warp   string `json:"warp"` // "on" | "plus" | "off" | "unknown"
	Active bool   `json:"active"`
}

// ParseTrace 解析 Cloudflare /cdn-cgi/trace 文本响应
func ParseTrace(body string) TraceResult {
	res := TraceResult{Warp: "unknown"}
	scanner := bufio.NewScanner(strings.NewReader(body))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(parts[0]))
		v := strings.TrimSpace(parts[1])
		switch k {
		case "ip":
			res.IP = v
		case "loc":
			res.Loc = v
		case "colo":
			res.Colo = v
		case "warp":
			res.Warp = v
		}
	}
	res.Active = res.Warp == "on" || res.Warp == "plus"
	return res
}

// CheckTrace 检测本机当前出口是否已走 Cloudflare WARP
func CheckTrace() (TraceResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.cloudflare.com/cdn-cgi/trace", nil)
	if err != nil {
		return TraceResult{}, err
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return TraceResult{}, fmt.Errorf("检测出口状态失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	if err != nil {
		return TraceResult{}, err
	}
	return ParseTrace(string(body)), nil
}

// ExportedOutbound 用于写入 Sing-box outbounds 表的结构
type ExportedOutbound struct {
	Tag        string
	Server     string
	ServerPort int
	RawJSON    string
}

// ExportSingboxOutbound 通过 warp-go --export-singbox 导出标准 Sing-box WireGuard 出站配置
func ExportSingboxOutbound(tag string) (ExportedOutbound, error) {
	bin := GetBinaryPath()
	if bin == "" {
		return ExportedOutbound{}, fmt.Errorf("warp-go 尚未安装")
	}
	confPath := GetConfigPath()
	if _, err := os.Stat(confPath); err != nil {
		return ExportedOutbound{}, fmt.Errorf("尚未生成 warp.conf，请先完成注册")
	}
	if strings.TrimSpace(tag) == "" {
		tag = "warp-out"
	}

	tmpOut := filepath.Join(os.TempDir(), fmt.Sprintf("warp-singbox-%d.json", time.Now().UnixNano()))
	defer os.Remove(tmpOut)

	out, err := executil.RunCommand(15*time.Second, bin, "--config", confPath, "--export-singbox", tmpOut)
	if err != nil {
		return ExportedOutbound{}, fmt.Errorf("warp-go 导出 Sing-box 配置失败: %w (%s)", err, strings.TrimSpace(out))
	}

	/* #nosec G304 - temporary exported json file */
	data, err := os.ReadFile(tmpOut)
	if err != nil {
		return ExportedOutbound{}, fmt.Errorf("读取导出结果失败: %w", err)
	}

	// 兼容导出为完整配置对象 ({outbounds: [...]}) 或单个出站对象 ({type: "wireguard", ...})
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return ExportedOutbound{}, fmt.Errorf("解析导出 JSON 失败: %w", err)
	}

	var wg map[string]any
	if rawObs, ok := obj["outbounds"].([]any); ok && len(rawObs) > 0 {
		for _, item := range rawObs {
			if m, ok := item.(map[string]any); ok {
				if t, _ := m["type"].(string); t == "wireguard" {
					wg = m
					break
				}
			}
		}
		if wg == nil {
			if m, ok := rawObs[0].(map[string]any); ok {
				wg = m
			}
		}
	} else {
		wg = obj
	}
	if wg == nil {
		return ExportedOutbound{}, fmt.Errorf("导出配置中未找到有效的 wireguard 出站")
	}

	wg["tag"] = tag
	server, _ := wg["server"].(string)
	serverPort := 0
	if p, ok := wg["server_port"].(float64); ok {
		serverPort = int(p)
	}

	// 转换为 sing-box 1.11+ / 1.14 WireGuard endpoint 现代格式（address + peers），避免旧版 local_address 报错
	modern := map[string]any{
		"type": "wireguard",
		"tag":  tag,
	}
	if v, ok := wg["private_key"]; ok {
		modern["private_key"] = v
	}
	if v, ok := wg["mtu"]; ok {
		modern["mtu"] = v
	}
	if addr, ok := wg["address"]; ok {
		modern["address"] = addr
	} else if localAddr, ok := wg["local_address"]; ok {
		modern["address"] = localAddr
	}
	if peers, ok := wg["peers"]; ok {
		modern["peers"] = peers
	} else {
		peer := map[string]any{
			"allowed_ips": []string{"0.0.0.0/0", "::/0"},
		}
		if server != "" {
			peer["address"] = server
		}
		if serverPort > 0 {
			peer["port"] = serverPort
		}
		if pk, ok := wg["peer_public_key"]; ok && pk != "" {
			peer["public_key"] = pk
		}
		if psk, ok := wg["pre_shared_key"]; ok && psk != "" {
			peer["pre_shared_key"] = psk
		}
		if rsv, ok := wg["reserved"]; ok && rsv != nil {
			peer["reserved"] = rsv
		}
		modern["peers"] = []map[string]any{peer}
	}

	pretty, err := json.MarshalIndent(modern, "", "  ")
	if err != nil {
		return ExportedOutbound{}, err
	}

	return ExportedOutbound{
		Tag:        tag,
		Server:     server,
		ServerPort: serverPort,
		RawJSON:    string(pretty),
	}, nil
}

// ParseConfigSummary 从 INI 格式 warp.conf 提取脱敏摘要（严禁暴露 PrivateKey/Token）
func ParseConfigSummary(content string) ConfigSummary {
	summary := ConfigSummary{
		MTU:  1280,
		Mode: "unconfigured",
	}
	if strings.TrimSpace(content) == "" {
		return summary
	}

	section := ""
	hasPrivateKey := false
	hasToken := false
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(parts[0]))
		val := strings.TrimSpace(parts[1])

		switch section {
		case "account":
			switch key {
			case "device":
				summary.DeviceID = val
			case "type":
				summary.AccountType = strings.ToLower(val)
			case "privatekey":
				if val != "" {
					hasPrivateKey = true
				}
			case "token":
				if val != "" {
					hasToken = true
				}
			}
		case "device":
			if key == "mtu" {
				if n, err := strconv.Atoi(val); err == nil && n >= 1280 && n <= 1500 {
					summary.MTU = n
				}
			}
		case "peer":
			switch key {
			case "endpoint":
				summary.Endpoint = val
			case "allowedips":
				summary.AllowedIPs = val
			}
		}
	}

	summary.HasAccount = summary.DeviceID != "" || (hasPrivateKey && hasToken)
	summary.Mode = classifyAllowedIPs(summary.AllowedIPs, summary.HasAccount)
	return summary
}

func classifyAllowedIPs(allowedIPs string, hasAccount bool) string {
	if !hasAccount {
		return "unconfigured"
	}
	clean := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(allowedIPs)), " ", "")
	if clean == "" {
		return "non_global"
	}
	switch clean {
	case "0.0.0.0/0,::/0", "::/0,0.0.0.0/0":
		return "global"
	case "0.0.0.0/0":
		return "ipv4_only"
	case "::/0":
		return "ipv6_only"
	default:
		return "custom"
	}
}

// UpdateConfigOptions 更新 warp.conf 中的 Endpoint、MTU、AllowedIPs（保留 [Account] 等其余字段）
func UpdateConfigOptions(content, endpoint string, mtu int, allowedIPs string) string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var out []string
	section := ""
	hasDeviceSection := false
	hasPeerSection := false
	updatedMTU := false
	updatedEndpoint := false
	updatedAllowedIPs := false

	flushSection := func(sec string) {
		switch sec {
		case "device":
			if mtu > 0 && !updatedMTU {
				out = append(out, fmt.Sprintf("MTU = %d", mtu))
				updatedMTU = true
			}
		case "peer":
			if endpoint != "" && !updatedEndpoint {
				out = append(out, fmt.Sprintf("Endpoint = %s", endpoint))
				updatedEndpoint = true
			}
			if !updatedAllowedIPs {
				if strings.TrimSpace(allowedIPs) == "" {
					out = append(out, "#AllowedIPs = 0.0.0.0/0, ::/0")
				} else {
					out = append(out, fmt.Sprintf("AllowedIPs = %s", strings.TrimSpace(allowedIPs)))
				}
				updatedAllowedIPs = true
			}
		}
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			flushSection(section)
			section = strings.ToLower(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
			if section == "device" {
				hasDeviceSection = true
			} else if section == "peer" {
				hasPeerSection = true
			}
			out = append(out, line)
			continue
		}

		// 处理 [Device] MTU
		if section == "device" && mtu > 0 && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, ";") {
			if parts := strings.SplitN(trimmed, "=", 2); len(parts) == 2 && strings.EqualFold(strings.TrimSpace(parts[0]), "mtu") {
				out = append(out, fmt.Sprintf("MTU = %d", mtu))
				updatedMTU = true
				continue
			}
		}

		// 处理 [Peer] Endpoint / AllowedIPs (包括被注释掉的 #AllowedIPs)
		if section == "peer" {
			check := strings.TrimLeft(trimmed, "#; ")
			if parts := strings.SplitN(check, "=", 2); len(parts) == 2 {
				k := strings.ToLower(strings.TrimSpace(parts[0]))
				if k == "endpoint" && endpoint != "" && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, ";") {
					out = append(out, fmt.Sprintf("Endpoint = %s", endpoint))
					updatedEndpoint = true
					continue
				}
				if k == "allowedips" {
					if strings.TrimSpace(allowedIPs) == "" {
						out = append(out, "#AllowedIPs = 0.0.0.0/0, ::/0")
					} else {
						out = append(out, fmt.Sprintf("AllowedIPs = %s", strings.TrimSpace(allowedIPs)))
					}
					updatedAllowedIPs = true
					continue
				}
			}
		}

		out = append(out, line)
	}
	flushSection(section)

	if !hasDeviceSection && mtu > 0 {
		out = append(out, "", "[Device]", "Name = WARP", fmt.Sprintf("MTU = %d", mtu))
	}
	if !hasPeerSection && (endpoint != "" || strings.TrimSpace(allowedIPs) != "") {
		out = append(out, "", "[Peer]")
		if endpoint != "" {
			out = append(out, fmt.Sprintf("Endpoint = %s", endpoint))
		}
		if strings.TrimSpace(allowedIPs) == "" {
			out = append(out, "#AllowedIPs = 0.0.0.0/0, ::/0")
		} else {
			out = append(out, fmt.Sprintf("AllowedIPs = %s", strings.TrimSpace(allowedIPs)))
		}
	}

	return strings.TrimSpace(strings.Join(out, "\n")) + "\n"
}

// RegisterAccount 直接调用 Cloudflare 官方注册接口生成 warp.conf，默认注释 AllowedIPs 保持安全非全局模式
// teamToken 非空时按 Zero Trust / Teams 设备注册，为空时按免费版注册
func RegisterAccount(deviceName, teamToken string) (string, error) {
	confContent, _, summaryMsg, err := registerViaCloudflareAPI(deviceName, teamToken)
	if err != nil {
		return summaryMsg, err
	}

	if err := SaveConfig(confContent); err != nil {
		return summaryMsg, fmt.Errorf("保存 warp.conf 失败: %w", err)
	}
	return summaryMsg, nil
}
