package warp

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"vps-auto-deploy/internal/component"
	"vps-auto-deploy/internal/pkg/executil"
)

const (
	DriverName = "warp-go"
	Owner      = "Fangliding"
	Repo       = "warp-go"
	UnitName   = "warp-go.service"
)

type Driver struct {
	systemd *component.SystemdManager
}

func NewDriver() *Driver {
	return &Driver{
		systemd: component.NewSystemdManager(UnitName),
	}
}

func (d *Driver) Name() string {
	return DriverName
}

func (d *Driver) DisplayName() string {
	return "Cloudflare WARP (warp-go)"
}

func (d *Driver) Description() string {
	return "轻量级 Go 实现的 Cloudflare WARP 客户端，支持为 VPS 提供 WireGuard 出口、解锁受限流媒体或作为前置代理。"
}

func (d *Driver) Category() string {
	return "network"
}

// GetComponentDir 获取 warp-go 独立运行时工作目录
func GetComponentDir() string {
	return component.GetDefaultComponentDir(DriverName)
}

// GetConfigPath 获取 warp.conf 配置文件路径
func GetConfigPath() string {
	return filepath.Join(GetComponentDir(), "warp.conf")
}

// GetBinaryPath 动态探测可执行文件绝对路径
func GetBinaryPath() string {
	compDir := GetComponentDir()
	return component.FindBinary(
		DriverName,
		filepath.Join(compDir, DriverName),
		component.GetDefaultBinaryPath(DriverName),
		"/usr/local/bin/warp-go",
		"/usr/bin/warp-go",
		"/opt/warp-go/warp-go",
	)
}

// GetInstalledVersion 获取本地已安装版本
func (d *Driver) GetInstalledVersion() (string, error) {
	bin := GetBinaryPath()
	if bin == "" {
		return "", nil
	}

	versionFile := filepath.Join(GetComponentDir(), "version")
	/* #nosec G304 - internal version marker file */
	if data, err := os.ReadFile(versionFile); err == nil {
		if v := strings.TrimSpace(string(data)); v != "" {
			return v, nil
		}
	}

	if out, err := executil.RunCommand(3*time.Second, bin, "-v"); err == nil {
		if v := component.ExtractVersion(out); v != "" {
			return v, nil
		}
	}
	if out, err := executil.RunCommand(3*time.Second, bin, "--version"); err == nil {
		if v := component.ExtractVersion(out); v != "" {
			return v, nil
		}
	}

	return "", nil
}

func (d *Driver) GetLatestRelease() (string, error) {
	rel, err := component.FetchLatestRelease(Owner, Repo)
	if err != nil {
		return "", err
	}
	return rel.TagName, nil
}

// selectAssetForArch 从 Release 资产列表中精确匹配目标架构的 Linux 安装包（避免 amd64 误命中 amd64v2/v3/v4）
func selectAssetForArch(assets []component.GitHubAsset, arch string) (component.GitHubAsset, bool) {
	var suffix string
	switch arch {
	case "amd64":
		suffix = "_linux_amd64.tar.gz"
	case "arm64":
		suffix = "_linux_arm64.tar.gz"
	case "arm":
		suffix = "_linux_armv7.tar.gz"
	case "386":
		suffix = "_linux_386.tar.gz"
	default:
		return component.GitHubAsset{}, false
	}

	for _, asset := range assets {
		if strings.HasSuffix(asset.Name, suffix) {
			return asset, true
		}
	}
	return component.GitHubAsset{}, false
}

// HasTUNDevice 探测宿主机是否具备 /dev/net/tun 设备（LXC/OpenVZ 容器常见缺失）
func HasTUNDevice() bool {
	fi, err := os.Stat("/dev/net/tun")
	return err == nil && !fi.IsDir()
}

// gitlabFallbackURL 构造官方 GitLab (ProjectWARP/warp-go) 的兜底下载地址
func gitlabFallbackURL(tagName, arch string) string {
	cleanVer := strings.TrimPrefix(strings.TrimSpace(tagName), "v")
	if cleanVer == "" {
		return ""
	}
	var platform string
	switch arch {
	case "amd64":
		platform = "linux_amd64"
	case "arm64":
		platform = "linux_arm64"
	case "arm":
		platform = "linux_armv7"
	case "386":
		platform = "linux_386"
	default:
		return ""
	}
	return fmt.Sprintf("https://gitlab.com/ProjectWARP/warp-go/-/releases/v%s/downloads/warp-go_%s_%s.tar.gz", cleanVer, cleanVer, platform)
}

func (d *Driver) InstallOrUpgrade(version string, logFn func(string)) error {
	if logFn == nil {
		logFn = func(string) {}
	}

	arch := runtime.GOARCH
	var targetVersion, downloadURL, expectedHash string
	var latestTag string

	logFn(fmt.Sprintf("正在查询 GitHub 镜像仓库 %s/%s 发布信息...", Owner, Repo))
	if rel, err := component.FetchLatestRelease(Owner, Repo); err == nil {
		latestTag = rel.TagName
		targetVersion = rel.TagName
		if version != "" && version != "latest" {
			targetVersion = version
		}
		if asset, ok := selectAssetForArch(rel.Assets, arch); ok {
			downloadURL = asset.BrowserDownloadURL
			logFn(fmt.Sprintf("已确定目标版本: %s", targetVersion))
			logFn("正在获取官方 Release 校验和清单...")
			checksums := component.FetchReleaseChecksums(rel)
			expectedHash = checksums[asset.Name]
			if expectedHash != "" {
				logFn(fmt.Sprintf("已识别到官方 SHA-256 签名: %s...", expectedHash[:16]))
			}
		} else {
			logFn(fmt.Sprintf("[WARN] GitHub 镜像未找到 %s 对应资产，尝试切换官方 GitLab 兜底源...", arch))
		}
	} else {
		logFn(fmt.Sprintf("[WARN] GitHub 镜像查询失败 (%v)，尝试使用官方 GitLab 兜底源...", err))
	}

	if downloadURL == "" {
		if targetVersion == "" {
			if version != "" && version != "latest" {
				targetVersion = version
			} else {
				targetVersion = "v1.0.8"
			}
		}
		fallback := gitlabFallbackURL(targetVersion, arch)
		if fallback == "" {
			return fmt.Errorf("unsupported arch: %s", arch)
		}
		downloadURL = fallback
		logFn(fmt.Sprintf("已切换至官方 GitLab 兜底源: %s", downloadURL))
	}

	tmpArchive := filepath.Join(os.TempDir(), fmt.Sprintf("warp-go-%s.tar.gz", strings.ReplaceAll(targetVersion, "/", "_")))
	defer os.Remove(tmpArchive)

	logFn(fmt.Sprintf("开始安全下载资产: %s", downloadURL))
	if err := component.DownloadFileWithChecksum(downloadURL, tmpArchive, expectedHash); err != nil {
		// 若主源下载失败且尚未使用 GitLab 兜底，自动回退一次
		fallback := gitlabFallbackURL(targetVersion, arch)
		if fallback != "" && downloadURL != fallback {
			logFn(fmt.Sprintf("[WARN] 主源下载失败 (%v)，正在回退至官方 GitLab 源重试...", err))
			if err2 := component.DownloadFileWithChecksum(fallback, tmpArchive, ""); err2 != nil {
				return fmt.Errorf("download/verify failed (github: %v; gitlab: %w)", err, err2)
			}
		} else {
			return fmt.Errorf("download/verify failed: %w", err)
		}
	}

	logFn("资产包下载完成，正在停止现有服务以释放文件锁...")
	_ = d.systemd.Stop()

	compDir := GetComponentDir()
	if err := os.MkdirAll(compDir, 0750); err != nil {
		return fmt.Errorf("create component dir failed: %w", err)
	}

	logFn(fmt.Sprintf("正在解压至运行时目录 %s...", compDir))
	if err := extractTarGzToDir(tmpArchive, compDir); err != nil {
		return fmt.Errorf("extract assets error: %w", err)
	}

	binPath := filepath.Join(compDir, DriverName)
	if _, err := os.Stat(binPath); err != nil {
		return fmt.Errorf("extracted binary not found at %s: %w", binPath, err)
	}
	/* #nosec G302 - binary executable requires execute permission */
	if err := os.Chmod(binPath, 0755); err != nil {
		logFn(fmt.Sprintf("[WARN] 设置二进制执行权限失败: %v", err))
	}

	globalBin := component.GetDefaultBinaryPath(DriverName)
	_ = os.MkdirAll(filepath.Dir(globalBin), 0750)
	if globalBin != binPath {
		_ = os.Remove(globalBin)
		_ = os.Symlink(binPath, globalBin)
	}

	_ = os.WriteFile(filepath.Join(compDir, "version"), []byte(targetVersion), 0600)

	confPath := GetConfigPath()
	logFn("配置并更新 Systemd 服务单元...")
	if err := writeWarpServiceUnit(binPath, confPath); err != nil {
		logFn(fmt.Sprintf("[WARN] 写入服务单元失败: %v", err))
	}
	_ = d.systemd.Enable()

	if _, err := os.Stat(confPath); err == nil {
		logFn("检测到已有 warp.conf，正在重启 warp-go 服务...")
		_ = d.systemd.Restart()
	} else {
		logFn(fmt.Sprintf("已保留未启动状态：尚未检测到 %s。请在确认不会影响 SSH 路由后，执行 `%s --register --config %s` 注册并配置 warp.conf，再启动服务。", confPath, binPath, confPath))
	}

	if latestTag != "" {
		component.SetCachedLatestVersion(DriverName, latestTag)
	}
	logFn("warp-go 安装/升级流程已完成！")
	return nil
}

func (d *Driver) Uninstall() error {
	_ = d.systemd.Stop()
	_ = d.systemd.Disable()
	_ = component.RemoveServiceUnit(UnitName)

	globalBin := component.GetDefaultBinaryPath(DriverName)
	if globalBin != "" {
		_ = os.Remove(globalBin)
	}

	compDir := GetComponentDir()
	// 清理可执行文件与版本标记，默认保留用户 warp.conf 账户凭据配置
	_ = os.Remove(filepath.Join(compDir, DriverName))
	_ = os.Remove(filepath.Join(compDir, "version"))

	return nil
}

func (d *Driver) Status() (component.ServiceStatus, error) {
	installedVer, _ := d.GetInstalledVersion()
	installed := installedVer != "" || GetBinaryPath() != ""
	active := false
	runningStatus := "not_installed"

	if installed {
		active = d.systemd.IsActive() || component.IsProcessRunning(DriverName)
		if active {
			runningStatus = "running"
		} else {
			rawStatus := strings.TrimSpace(d.systemd.Status())
			switch rawStatus {
			case "active":
				runningStatus = "running"
				active = true
			case "inactive", "stopped", "":
				runningStatus = "stopped"
			case "activating":
				runningStatus = "activating"
			case "deactivating":
				runningStatus = "deactivating"
			case "failed":
				runningStatus = "failed"
			default:
				runningStatus = rawStatus
			}
		}
	}

	return component.ServiceStatus{
		Name:             DriverName,
		DisplayName:      d.DisplayName(),
		Description:      d.Description(),
		Category:         d.Category(),
		CategoryLabel:    "网络工具",
		ConfigRoute:      "/services?tab=warp",
		Order:            4,
		Installed:        installed,
		InstalledVersion: installedVer,
		Active:           active,
		RunningStatus:    runningStatus,
	}, nil
}

func writeWarpServiceUnit(binPath, confPath string) error {
	compDir := filepath.Dir(confPath)
	unitContent := fmt.Sprintf(`[Unit]
Description=Cloudflare WARP (warp-go) Client
Documentation=https://gitlab.com/ProjectWARP/warp-go
After=network.target network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=%s
ExecStart=%s --config %s
Restart=on-failure
RestartSec=5s
CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_BIND_SERVICE CAP_NET_RAW
AmbientCapabilities=CAP_NET_ADMIN CAP_NET_BIND_SERVICE CAP_NET_RAW

[Install]
WantedBy=multi-user.target
`, compDir, binPath, confPath)
	return component.WriteServiceUnit(UnitName, unitContent)
}

func healLegacyForegroundFlag() {
	unitPath := filepath.Join("/etc/systemd/system", UnitName)
	/* #nosec G304 - managed systemd unit file */
	data, err := os.ReadFile(unitPath)
	if err != nil {
		return
	}
	if strings.Contains(string(data), "--foreground") {
		if bin := GetBinaryPath(); bin != "" {
			_ = writeWarpServiceUnit(bin, GetConfigPath())
		}
	}
}

func (d *Driver) preflightStartCheck() error {
	content, exists, err := ReadConfig()
	if err != nil {
		return fmt.Errorf("读取 warp.conf 失败: %w", err)
	}
	if !exists {
		return fmt.Errorf("尚未生成 warp.conf，请先前往「配置中心 → Cloudflare WARP」完成首次注册或配置")
	}
	if err := ValidateConfig(content); err != nil {
		return fmt.Errorf("warp.conf 配置不完整 (%v)，请前往「配置中心 → Cloudflare WARP」检查并保存", err)
	}
	if !HasTUNDevice() {
		return fmt.Errorf("当前宿主机缺少 /dev/net/tun 设备（常见于 OpenVZ/LXC 容器），请前往「配置中心 → Cloudflare WARP」使用「一键导入为 Sing-box 出站」")
	}
	// 自动修复旧版本写入的无效 --foreground 启动参数
	healLegacyForegroundFlag()
	return nil
}

func (d *Driver) Start() error {
	if err := d.preflightStartCheck(); err != nil {
		return err
	}
	return d.systemd.Start()
}

func (d *Driver) Stop() error {
	return d.systemd.Stop()
}

func (d *Driver) Restart() error {
	if err := d.preflightStartCheck(); err != nil {
		return err
	}
	return d.systemd.Restart()
}

// extractTarGzToDir 安全解压 tar.gz 并保护现有 warp.conf 不被覆盖
func extractTarGzToDir(archivePath, destDir string) error {
	/* #nosec G304 - archivePath verified in temporary download directory */
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	gzReader, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gzReader.Close()

	tarReader := tar.NewReader(gzReader)
	var totalExtracted int64
	const maxArchiveTotal = 150 * 1024 * 1024
	const maxPerFile = 100 * 1024 * 1024

	cleanDest := filepath.Clean(destDir)
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		cleanName := filepath.Clean(header.Name)
		if cleanName == "." || filepath.IsAbs(cleanName) || strings.HasPrefix(cleanName, "..") {
			continue
		}

		// 若归档顶层包含单个目录（如 warp-go/warp-go），仅保留相对内容；否则直接放入 destDir
		relPath := cleanName
		parts := strings.Split(cleanName, string(filepath.Separator))
		if len(parts) > 1 && strings.HasPrefix(parts[0], DriverName) {
			relPath = filepath.Join(parts[1:]...)
		}
		if relPath == "" || relPath == "." {
			continue
		}

		targetPath := filepath.Join(cleanDest, relPath)
		if !strings.HasPrefix(targetPath, cleanDest+string(filepath.Separator)) && targetPath != cleanDest {
			continue
		}

		switch header.Typeflag {
		case tar.TypeSymlink, tar.TypeLink:
			continue
		case tar.TypeDir:
			if err := os.MkdirAll(targetPath, 0750); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(targetPath), 0750); err != nil {
				return err
			}

			// 保护用户已有 warp.conf
			if filepath.Base(targetPath) == "warp.conf" {
				if _, err := os.Stat(targetPath); err == nil {
					continue
				}
			}

			tmpPath := targetPath + ".tmp"
			safeMode := (header.FileInfo().Mode() & 0755) &^ (os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
			safeMode |= 0600
			/* #nosec G304 - temporary destination file verified by prefix check */
			outFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, safeMode)
			if err != nil {
				return err
			}

			limited := io.LimitReader(tarReader, maxPerFile)
			written, err := io.Copy(outFile, limited)
			if err != nil {
				outFile.Close()
				_ = os.Remove(tmpPath)
				return err
			}
			if written >= maxPerFile {
				outFile.Close()
				_ = os.Remove(tmpPath)
				return fmt.Errorf("解包异常: 单文件超出安全限制 (100MB)")
			}
			totalExtracted += written
			if totalExtracted > maxArchiveTotal {
				outFile.Close()
				_ = os.Remove(tmpPath)
				return fmt.Errorf("解包异常: 累计解压体积超出安全阈值 (150MB)")
			}
			outFile.Close()

			if err := os.Rename(tmpPath, targetPath); err != nil {
				_ = os.Remove(targetPath)
				if err := os.Rename(tmpPath, targetPath); err != nil {
					_ = os.Remove(tmpPath)
					return err
				}
			}
		}
	}
	return nil
}
