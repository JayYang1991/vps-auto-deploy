package handler

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"vps-auto-deploy/internal/component/singbox"
	"vps-auto-deploy/internal/component/warp"
	"vps-auto-deploy/internal/configgen"
	"vps-auto-deploy/internal/model"
)

type WarpRegisterRequest struct {
	DeviceName string `json:"device_name"`
	TeamToken  string `json:"team_token"`
}

type WarpSaveConfigRequest struct {
	Content    string `json:"content"`
	Mode       string `json:"mode"` // "non_global" | "global" | "ipv4_only" | "ipv6_only" | "custom"
	Endpoint   string `json:"endpoint"`
	MTU        int    `json:"mtu"`
	AllowedIPs string `json:"allowed_ips"`
}

type WarpActionRequest struct {
	Action string `json:"action" binding:"required"` // "start" | "stop" | "restart"
}

type WarpExportOutboundRequest struct {
	Tag      string `json:"tag"`
	Mode     string `json:"mode"`      // "wireguard" (default) | "socks"
	ProxyURL string `json:"proxy_url"` // used when mode == "socks"
}

// GetWarpStatus 获取 warp-go 安装、运行状态、TUN 设备可用性与脱敏配置摘要
func GetWarpStatus(c *gin.Context) {
	drv := warp.NewDriver()
	status, _ := drv.Status()
	content, exists, err := warp.ReadConfig()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取 warp.conf 失败: " + err.Error()})
		return
	}

	summary := warp.ParseConfigSummary(content)

	var sbOutbound gin.H
	if model.DB != nil {
		var obType, obServer string
		var obPort, obEnabled int
		err := model.DB.QueryRow(
			"SELECT type, server, server_port, enabled FROM outbounds WHERE tag = 'warp-out' LIMIT 1",
		).Scan(&obType, &obServer, &obPort, &obEnabled)
		if err == nil {
			sbOutbound = gin.H{
				"exists":      true,
				"tag":         "warp-out",
				"type":        obType,
				"server":      obServer,
				"server_port": obPort,
				"enabled":     obEnabled == 1,
			}
		} else {
			sbOutbound = gin.H{"exists": false, "tag": "warp-out"}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"name":              status.Name,
		"display_name":      status.DisplayName,
		"installed":         status.Installed,
		"installed_version": status.InstalledVersion,
		"active":            status.Active,
		"running_status":    status.RunningStatus,
		"config_path":       warp.GetConfigPath(),
		"config_exists":     exists,
		"binary_path":       warp.GetBinaryPath(),
		"tun_available":     warp.HasTUNDevice(),
		"detected":          warp.DetectWARPEnv(),
		"singbox_outbound":  sbOutbound,
		"summary":           summary,
	})
}

// GetWarpConfig 获取原始 warp.conf 内容（用于高级编辑器）
func GetWarpConfig(c *gin.Context) {
	content, exists, err := warp.ReadConfig()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取配置失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"config_path": warp.GetConfigPath(),
		"exists":      exists,
		"content":     content,
		"summary":     warp.ParseConfigSummary(content),
	})
}

// SaveWarpConfig 保存快捷参数或原始 warp.conf 内容（自动校验关键段并备份 .bak）
func SaveWarpConfig(c *gin.Context) {
	var req WarpSaveConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数无效: " + err.Error()})
		return
	}

	var nextContent string
	if strings.TrimSpace(req.Content) != "" {
		if len(req.Content) > 256*1024 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "配置文件体积超出限制 (256KB)"})
			return
		}
		if err := warp.ValidateConfig(req.Content); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "配置校验未通过: " + err.Error()})
			return
		}
		nextContent = strings.TrimSpace(req.Content) + "\n"
	} else {
		existing, exists, err := warp.ReadConfig()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取现有配置失败: " + err.Error()})
			return
		}
		if !exists {
			c.JSON(http.StatusBadRequest, gin.H{"error": "尚未存在 warp.conf，请先执行「一键注册 WARP 账号」或直接粘贴完整配置"})
			return
		}

		mtu := req.MTU
		if mtu != 0 && (mtu < 1280 || mtu > 1500) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "MTU 必须介于 1280 ~ 1500 之间"})
			return
		}
		if mtu == 0 {
			mtu = 1280
		}

		allowedIPs := ""
		switch strings.ToLower(strings.TrimSpace(req.Mode)) {
		case "", "non_global":
			allowedIPs = ""
		case "global":
			allowedIPs = "0.0.0.0/0, ::/0"
		case "ipv4_only":
			allowedIPs = "0.0.0.0/0"
		case "ipv6_only":
			allowedIPs = "::/0"
		case "custom":
			allowedIPs = strings.TrimSpace(req.AllowedIPs)
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的路由模式"})
			return
		}

		endpoint := strings.TrimSpace(req.Endpoint)
		nextContent = warp.UpdateConfigOptions(existing, endpoint, mtu, allowedIPs)
	}

	if err := warp.SaveConfig(nextContent); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存 warp.conf 失败: " + err.Error()})
		return
	}

	drv := warp.NewDriver()
	status, _ := drv.Status()
	c.JSON(http.StatusOK, gin.H{
		"message":       "warp.conf 已保存（原配置已备份为 warp.conf.bak）",
		"config_path":   warp.GetConfigPath(),
		"needs_restart": status.Active,
		"summary":       warp.ParseConfigSummary(nextContent),
	})
}

// RegisterWarpAccount 注册 Cloudflare WARP（支持免费版匿名注册与 Zero Trust / Teams JWT 绑定）
func RegisterWarpAccount(c *gin.Context) {
	var req WarpRegisterRequest
	_ = c.ShouldBindJSON(&req)

	output, err := warp.RegisterAccount(req.DeviceName, req.TeamToken)
	if err != nil {
		hint := warp.HumanizeWarpError(err.Error() + " " + output)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error":       err.Error(),
			"human_error": hint,
			"output":      output,
		})
		return
	}

	msg := "WARP 免费账号注册成功，已默认置为安全非全局模式"
	if strings.TrimSpace(req.TeamToken) != "" {
		msg = "Zero Trust (Teams) 设备注册成功，已默认置为安全非全局模式"
	}

	content, exists, _ := warp.ReadConfig()
	c.JSON(http.StatusOK, gin.H{
		"message":       msg,
		"config_path":   warp.GetConfigPath(),
		"config_exists": exists,
		"output":        strings.TrimSpace(output),
		"summary":       warp.ParseConfigSummary(content),
	})
}

type WarpCheckRequest struct {
	Mode      string `json:"mode"`       // "direct" | "proxy" | "interface"
	ProxyURL  string `json:"proxy_url"`  // e.g. "socks5://127.0.0.1:40000"
	Interface string `json:"interface"`  // e.g. "WARP"
}

// CheckWarpTrace 检测当前 VPS / 代理 / WARP 网卡出口是否已通过 Cloudflare WARP
// 注意：探测失败属于正常诊断结果，统一返回 HTTP 200 + ok:false，避免 Nginx/Cloudflare 拦截 502 吞掉具体错误原因
func CheckWarpTrace(c *gin.Context) {
	var req WarpCheckRequest
	_ = c.ShouldBindJSON(&req)
	res, err := warp.CheckTraceWithOptions(req.Mode, req.ProxyURL, req.Interface)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"ok":     false,
			"active": false,
			"warp":   "error",
			"mode":   req.Mode,
			"error":  err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"ok":     true,
		"ip":     res.IP,
		"loc":    res.Loc,
		"colo":   res.Colo,
		"warp":   res.Warp,
		"active": res.Active,
		"mode":   res.Mode,
		"target": res.Target,
	})
}

// GetWarpLogs 获取 warp-go.service 的 systemctl status 与最近 journalctl 日志快照（兜底排查）
func GetWarpLogs(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"unit": warp.UnitName,
		"logs": warp.ReadServiceDiagnostics(),
	})
}

// ExportWarpToSingboxOutbound 将 WARP 导入为 Sing-box 出站（支持 wireguard endpoint 或 socks5 代理模式）
func ExportWarpToSingboxOutbound(c *gin.Context) {
	var req WarpExportOutboundRequest
	_ = c.ShouldBindJSON(&req)
	tag := strings.TrimSpace(req.Tag)
	if tag == "" {
		tag = "warp-out"
	}
	exportMode := strings.ToLower(strings.TrimSpace(req.Mode))
	if exportMode == "" {
		exportMode = "wireguard"
	}

	var obType, server, specJSON, label string
	var serverPort int

	switch exportMode {
	case "wireguard":
		exported, err := warp.ExportSingboxOutbound(tag)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error":       err.Error(),
				"human_error": warp.HumanizeWarpError(err.Error()),
			})
			return
		}
		obType = "wireguard"
		server = exported.Server
		serverPort = exported.ServerPort
		specJSON = exported.RawJSON
		label = "WireGuard endpoint"

	case "socks":
		proxyURL := strings.TrimSpace(req.ProxyURL)
		if proxyURL == "" {
			if env := warp.DetectWARPEnv(); env.DetectedProxyURL != "" {
				proxyURL = env.DetectedProxyURL
			} else {
				proxyURL = "socks5://127.0.0.1:40000"
			}
		}
		u, err := warp.ParseLoopbackProxy(proxyURL)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		portNum, err := strconv.Atoi(u.Port())
		if err != nil || portNum < 1 || portNum > 65535 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "代理端口无效"})
			return
		}
		obType = "socks"
		server = u.Hostname()
		serverPort = portNum
		specBytes, _ := json.MarshalIndent(map[string]any{
			"type":        "socks",
			"tag":         tag,
			"server":      server,
			"server_port": serverPort,
			"version":     "5",
		}, "", "  ")
		specJSON = string(specBytes)
		label = "SOCKS5 出站"

	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的导出模式: " + exportMode})
		return
	}

	now := time.Now()
	var existingID int64
	err := model.DB.QueryRow("SELECT id FROM outbounds WHERE tag = ?", tag).Scan(&existingID)
	updated := false
	if err == nil && existingID > 0 {
		_, err = model.DB.Exec(
			"UPDATE outbounds SET type = ?, server = ?, server_port = ?, spec_json = ?, enabled = 1, updated_at = ? WHERE id = ?",
			obType, server, serverPort, specJSON, now, existingID,
		)
		updated = true
	} else {
		_, err = model.DB.Exec(
			"INSERT INTO outbounds (tag, type, server, server_port, spec_json, priority, enabled, is_system, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 20, 1, 0, ?, ?)",
			tag, obType, server, serverPort, specJSON, now, now,
		)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "写入 Sing-box 出站数据库失败: " + err.Error()})
		return
	}

	msg := "已导出并创建 Sing-box " + label + ": " + tag
	if updated {
		msg = "已更新现有 Sing-box " + label + ": " + tag
	}

	applied := false
	applyErrMsg := ""
	if err := configgen.ApplyAndReload(singbox.GetConfigPath()); err != nil {
		applyErrMsg = err.Error()
		msg += "（已写入面板数据库，但自动应用到磁盘失败：" + applyErrMsg + "）"
	} else {
		applied = true
		msg += "，并已写入磁盘配置且重载 sing-box"
	}

	c.JSON(http.StatusOK, gin.H{
		"message":     msg,
		"mode":        exportMode,
		"tag":         tag,
		"server":      server,
		"server_port": serverPort,
		"updated":     updated,
		"applied":     applied,
		"apply_error": applyErrMsg,
	})
}

// ActionWarpService 启停或重启 warp-go 服务
func ActionWarpService(c *gin.Context) {
	var req WarpActionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	drv := warp.NewDriver()
	var err error
	switch req.Action {
	case "start":
		if _, exists, _ := warp.ReadConfig(); !exists {
			c.JSON(http.StatusBadRequest, gin.H{"error": "尚未生成 warp.conf，请先完成首次注册或配置"})
			return
		}
		err = drv.Start()
	case "stop":
		err = drv.Stop()
	case "restart":
		if _, exists, _ := warp.ReadConfig(); !exists {
			c.JSON(http.StatusBadRequest, gin.H{"error": "尚未生成 warp.conf，请先完成首次注册或配置"})
			return
		}
		err = drv.Restart()
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的操作: " + req.Action})
		return
	}

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error":       "执行失败: " + err.Error(),
			"human_error": warp.HumanizeWarpError(err.Error()),
		})
		return
	}

	status, _ := drv.Status()
	c.JSON(http.StatusOK, gin.H{
		"message": "指令已下发",
		"status":  status,
	})
}
