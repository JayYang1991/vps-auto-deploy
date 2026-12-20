<template>
  <div>
    <!-- 头部标题与操作栏 -->
    <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 1.5rem; flex-wrap: wrap; gap: 1rem;">
      <div>
        <div style="display: flex; align-items: center; gap: 0.5rem;">
          <span style="font-size: 1.5rem;">🌀</span>
          <h2 style="font-size: 1.35rem; font-weight: 700; color: #f8fafc;">Cloudflare WARP (warp-go) 引导与配置</h2>
          <span v-if="!loading" :class="['badge', getStatusBadge(status.running_status)]">
            {{ getStatusText(status.running_status) }}
          </span>
        </div>
        <p style="color: #94a3b8; font-size: 0.85rem; margin-top: 0.25rem;">
          按步骤完成内核安装、首次账号注册、安全路由配置与出口连通性验证，避免误接管 VPS 默认路由导致 SSH 失联。
        </p>
      </div>

      <div style="display: flex; gap: 0.55rem; align-items: center; flex-wrap: wrap;">
        <button @click="loadStatus" class="btn btn-secondary" :disabled="loading" style="font-size: 0.825rem; padding: 0.4rem 0.75rem;">
          🔄 刷新状态
        </button>
        <button
          v-if="status.installed"
          @click="openLogs"
          class="btn btn-secondary"
          style="font-size: 0.825rem; padding: 0.4rem 0.75rem;"
        >
          📜 查看日志
        </button>
        <button
          v-if="status.installed"
          @click="openRawEditor"
          class="btn btn-secondary"
          style="font-size: 0.825rem; padding: 0.4rem 0.75rem;"
        >
          ✏️ 编辑 warp.conf
        </button>
        <button
          v-if="status.installed && status.config_exists"
          @click="serviceAction(status.active ? 'stop' : 'start')"
          :class="['btn', status.active ? 'btn-danger' : 'btn-success']"
          :disabled="actioning"
          style="font-size: 0.825rem; padding: 0.4rem 0.85rem;"
        >
          {{ status.active ? '⏹ 停止服务' : '▶ 启动服务' }}
        </button>
        <button
          v-if="status.installed && status.config_exists"
          @click="serviceAction('restart')"
          class="btn btn-secondary"
          :disabled="actioning"
          style="font-size: 0.825rem; padding: 0.4rem 0.75rem;"
        >
          🔁 重启
        </button>
      </div>
    </div>

    <!-- 未安装 warp-go 渐进式空状态引导卡片 -->
    <div v-if="!loading && !status.installed" class="card" style="margin-bottom: 1.5rem; background: rgba(245, 158, 11, 0.08); border-color: rgba(245, 158, 11, 0.35);">
      <div style="display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 1rem;">
        <div style="display: flex; align-items: center; gap: 0.75rem;">
          <span style="font-size: 1.6rem;">📦</span>
          <div>
            <div style="font-weight: 600; color: #fbbf24; font-size: 0.95rem;">未检测到已安装的 warp-go 客户端</div>
            <div style="color: #94a3b8; font-size: 0.825rem; margin-top: 0.25rem;">
              请先前往「软件中心」一键安装 Cloudflare WARP (warp-go)，完成后点击弹窗中的「去完成首次配置」即可回到本页。
            </div>
          </div>
        </div>
        <router-link to="/components?install=warp-go" class="btn btn-primary" style="font-size: 0.825rem; padding: 0.45rem 0.9rem;">
          🚀 前往「软件中心」一键安装
        </router-link>
      </div>
    </div>

    <!-- /dev/net/tun 缺失预警 -->
    <div v-if="!loading && status.installed && !status.tun_available" class="card" style="margin-bottom: 1.25rem; background: rgba(239, 68, 68, 0.08); border-color: rgba(239, 68, 68, 0.35);">
      <div style="display: flex; align-items: flex-start; gap: 0.7rem;">
        <span style="font-size: 1.25rem;">⚠️</span>
        <div style="font-size: 0.83rem; line-height: 1.5; color: #fca5a5;">
          <strong style="color: #f87171;">检测到当前宿主机缺少 <code>/dev/net/tun</code> 设备</strong>（常见于 OpenVZ/LXC 容器）。
          TUN 模式的 <code>warp-go.service</code> 将无法启动，但您仍可正常完成账号注册，并点击下方
          <strong>「一键导入为 Sing-box 出站」</strong>，在用户态通过 WireGuard 出站使用 WARP。
        </div>
      </div>
    </div>

    <!-- 配置保存后待重启提示条 (Dirty State) -->
    <div v-if="needsRestart" class="card" style="margin-bottom: 1.25rem; background: rgba(245, 158, 11, 0.1); border-color: rgba(245, 158, 11, 0.4);">
      <div style="display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 0.75rem;">
        <div style="font-size: 0.85rem; color: #fde68a;">
          ⏳ <strong>配置已更新但尚未生效</strong>：<code>warp-go</code> 当前正在运行，请重启服务以加载最新参数。
        </div>
        <button @click="serviceAction('restart')" class="btn btn-primary" :disabled="actioning" style="font-size: 0.8rem; padding: 0.35rem 0.8rem;">
          🔁 立即重启生效
        </button>
      </div>
    </div>

    <!-- 四步首次安装与配置引导条 -->
    <div class="card" style="margin-bottom: 1.5rem;">
      <div style="font-weight: 600; color: #f8fafc; font-size: 0.95rem; margin-bottom: 1rem;">
        🧭 首次部署引导清单
      </div>
      <div style="display: grid; grid-template-columns: repeat(auto-fit, minmax(210px, 1fr)); gap: 0.85rem;">
        <div class="step-card" :class="{ 'step-done': status.installed }">
          <div class="step-header">
            <span class="step-num">{{ status.installed ? '✓' : '1' }}</span>
            <span class="step-title">安装 warp-go 内核</span>
          </div>
          <p class="step-desc">
            {{ status.installed ? `已安装版本 ${status.installed_version || '未知'}` : '前往软件中心一键安装（支持 GitHub/GitLab 双源）。' }}
          </p>
        </div>

        <div class="step-card" :class="{ 'step-done': status.config_exists && status.summary.has_account }">
          <div class="step-header">
            <span class="step-num">{{ status.config_exists && status.summary.has_account ? '✓' : '2' }}</span>
            <span class="step-title">注册账号 / 写入配置</span>
          </div>
          <p class="step-desc">
            {{ status.config_exists && status.summary.has_account ? `${accountTypeLabel}（${status.summary.device_id || '已配置'}）` : '支持免费版匿名注册或 Zero Trust / Teams JWT 登录。' }}
          </p>
        </div>

        <div class="step-card" :class="{ 'step-done': status.active || singboxExported }">
          <div class="step-header">
            <span class="step-num">{{ status.active || singboxExported ? '✓' : '3' }}</span>
            <span class="step-title">启动或导入 Sing-box</span>
          </div>
          <p class="step-desc">
            {{ status.active ? 'warp-go 服务正在运行。' : (singboxExported ? '已导入 Sing-box 出站规则。' : '推荐导入 Sing-box 出站，按域名安全分流。') }}
          </p>
        </div>

        <div class="step-card" :class="{ 'step-done': traceResult && traceResult.active }">
          <div class="step-header">
            <span class="step-num">{{ traceResult && traceResult.active ? '✓' : '4' }}</span>
            <span class="step-title">验证出口连通性</span>
          </div>
          <p class="step-desc">
            {{ traceResult ? `WARP: ${traceResult.warp} · ${traceResult.ip || '-'} (${traceResult.loc || '-'})` : '点击下方按钮检测实际出口状态。' }}
          </p>
        </div>
      </div>
    </div>

    <!-- 加载中 -->
    <div v-if="loading" class="card loading-box">
      <div class="loading-spinner"></div>
      <p class="loading-text">正在读取 warp-go 状态与配置...</p>
    </div>

    <!-- 账号注册 / 切换卡片（未配置时默认展开，已配置时可点击「切换 / 重新注册账号」展开） -->
    <div v-else-if="status.installed && (!status.config_exists || !status.summary.has_account || showRegisterPanel)" class="card" style="margin-bottom: 1.5rem; border-color: rgba(56, 189, 248, 0.35);">
      <div style="display: flex; justify-content: space-between; align-items: center; gap: 0.75rem; margin-bottom: 0.85rem; flex-wrap: wrap;">
        <div style="display: flex; align-items: center; gap: 0.5rem;">
          <span style="font-size: 1.2rem;">✨</span>
          <h3 style="font-size: 1.05rem; font-weight: 600; color: #f8fafc;">
            {{ status.config_exists && status.summary.has_account ? '切换 / 重新注册 WARP 账号' : '首次配置：注册 Cloudflare WARP 账号' }}
          </h3>
        </div>
        <button
          v-if="status.config_exists && status.summary.has_account"
          @click="showRegisterPanel = false"
          class="btn btn-secondary"
          style="font-size: 0.78rem; padding: 0.3rem 0.65rem;"
        >
          收起面板
        </button>
      </div>

      <!-- 账户类型切换 -->
      <div style="display: inline-flex; background: #0f172a; padding: 0.25rem; border-radius: 0.5rem; border: 1px solid #334155; gap: 0.3rem; margin-bottom: 1rem; flex-wrap: wrap;">
        <button
          type="button"
          @click="registerForm.mode = 'free'"
          :class="['btn', registerForm.mode === 'free' ? 'btn-primary' : 'btn-secondary']"
          style="font-size: 0.8rem; padding: 0.35rem 0.8rem; border: none;"
        >
          🆓 免费版（推荐 · 无需登录）
        </button>
        <button
          type="button"
          @click="registerForm.mode = 'team'"
          :class="['btn', registerForm.mode === 'team' ? 'btn-primary' : 'btn-secondary']"
          style="font-size: 0.8rem; padding: 0.35rem 0.8rem; border: none;"
        >
          🏢 Zero Trust / Teams 账户登录
        </button>
      </div>

      <!-- 免费版说明 -->
      <p v-if="registerForm.mode === 'free'" style="color: #94a3b8; font-size: 0.85rem; margin-bottom: 1rem; line-height: 1.55;">
        直连 Cloudflare 免费注册接口自动申请设备凭据并写入
        <code style="color: #38bdf8;">{{ status.config_path }}</code>（无需邮箱或账号登录）。
        注册完成后将<strong style="color: #34d399;">默认注释 AllowedIPs（非全局安全模式）</strong>，不会立即劫持 VPS 默认路由。
      </p>

      <!-- Zero Trust / Teams Cloudflare 操作指引 -->
      <div v-else style="margin-bottom: 1rem; background: #0f172a; border: 1px solid #1e293b; border-radius: 0.5rem; padding: 0.9rem 1rem;">
        <div style="font-weight: 600; color: #38bdf8; font-size: 0.88rem; margin-bottom: 0.6rem;">
          📘 Cloudflare Zero Trust 控制台操作步骤
        </div>
        <ol style="margin: 0; padding-left: 1.25rem; color: #cbd5e1; font-size: 0.8rem; line-height: 1.75;">
          <li>
            登录
            <a href="https://one.dash.cloudflare.com/" target="_blank" rel="noopener noreferrer" style="color: #38bdf8; text-decoration: underline;">Cloudflare Zero Trust 控制台</a>，
            在 <strong>Settings → General</strong> 查看你的 <strong>Team Name</strong>（即 <code style="color: #fbbf24;">&lt;team-name&gt;.cloudflareaccess.com</code> 的前缀）。
          </li>
          <li>
            前往 <strong>Settings → WARP Client → Device enrollment permissions → Manage</strong>，添加允许你邮箱或域名的 <strong>Include</strong> 规则并保存。
          </li>
          <li>
            在下方输入 <strong>Team Name</strong>，然后打开生成的认证地址完成邮箱验证码 / SSO 登录：
            <div style="display: flex; gap: 0.5rem; align-items: center; margin: 0.45rem 0; flex-wrap: wrap;">
              <input
                v-model="registerForm.team_name"
                type="text"
                placeholder="输入你的 Team Name（如 myteam）"
                class="form-input"
                style="max-width: 240px; padding: 0.35rem 0.6rem; font-size: 0.8rem;"
              />
              <code style="color: #38bdf8; font-size: 0.78rem; background: #0b0f19; padding: 0.3rem 0.55rem; border-radius: 0.35rem; border: 1px solid #334155;">
                {{ teamAuthURL }}
              </code>
              <button
                type="button"
                @click="copyToClipboard(teamAuthURL, 'Zero Trust 登录地址')"
                class="btn btn-secondary"
                style="font-size: 0.75rem; padding: 0.28rem 0.6rem;"
              >
                复制
              </button>
              <a
                v-if="registerForm.team_name.trim()"
                :href="teamAuthURL"
                target="_blank"
                rel="noopener noreferrer"
                class="btn btn-secondary"
                style="font-size: 0.75rem; padding: 0.28rem 0.6rem;"
              >
                打开 ↗
              </a>
            </div>
          </li>
          <li>
            登录成功后会看到 <strong>Open Cloudflare One Client</strong> 按钮（弹出打开客户端提示时点「取消」）：
            右键该按钮 → <strong>检查（Inspect）</strong>，复制整段 <code style="color: #fbbf24;">&lt;button id="redirect-button" ...&gt;</code> 或其 <code>data-url</code> 属性（面板会自动提取其中的 <code>eyJ...</code> JWT）。
          </li>
          <li style="color: #fde68a;">
            JWT 有效期仅约 <strong>60 秒</strong>（若按钮变为 <code>Authentication Expired</code> 请刷新页面重拿），获取后请立即粘贴并点击注册（面板不会明文保存该 JWT，仅用于兑换设备凭据）。
          </li>
        </ol>
      </div>

      <div style="display: flex; flex-direction: column; gap: 0.75rem;">
        <div v-if="registerForm.mode === 'team'">
          <label style="display: block; font-size: 0.78rem; color: #94a3b8; margin-bottom: 0.35rem;">
            Teams JWT 或完整回调链接（支持直接粘贴 <code style="color: #38bdf8;">com.cloudflare.warp://...auth?token=eyJ...</code>）
          </label>
          <textarea
            v-model="registerForm.team_token"
            rows="3"
            spellcheck="false"
            autocomplete="off"
            placeholder="粘贴 eyJ... 开头的 JWT 或完整的 com.cloudflare.warp://... 回调链接"
            class="form-input"
            style="font-family: monospace; font-size: 0.78rem; resize: vertical;"
          ></textarea>
        </div>

        <div style="display: flex; gap: 0.75rem; align-items: flex-end; flex-wrap: wrap;">
          <div style="flex: 1; min-width: 220px;">
            <label style="display: block; font-size: 0.78rem; color: #94a3b8; margin-bottom: 0.35rem;">设备备注名（可选）</label>
            <input
              v-model="registerForm.device_name"
              type="text"
              placeholder="例如 vps-warp-node"
              class="form-input"
            />
          </div>
          <button @click="registerAccount" class="btn btn-primary" :disabled="registering" style="height: 38px;">
            {{ registering ? '正在注册中...' : (registerForm.mode === 'team' ? '🏢 使用 Zero Trust 注册并生成配置' : '⚡ 一键注册并生成安全配置') }}
          </button>
          <button @click="openRawEditor" class="btn btn-secondary" style="height: 38px;">
            📄 手动粘贴 warp.conf
          </button>
        </div>
      </div>

      <div v-if="registerHint" style="margin-top: 0.85rem; padding: 0.65rem 0.85rem; border-radius: 0.45rem; background: rgba(239, 68, 68, 0.1); border: 1px solid rgba(239, 68, 68, 0.35); color: #fca5a5; font-size: 0.82rem;">
        💡 排查建议：{{ registerHint }}
      </div>

      <div v-if="registerOutput" style="margin-top: 0.85rem; background: #0b0f19; border: 1px solid #1e293b; border-radius: 0.5rem; padding: 0.75rem; font-family: monospace; font-size: 0.78rem; color: #cbd5e1; white-space: pre-wrap; max-height: 180px; overflow-y: auto;">
        {{ registerOutput }}
      </div>
    </div>

    <!-- Sing-box 无缝联动 + 出口验证卡片（自动识别当前运行方式 + 单一智能主按钮 + 折叠切换） -->
    <div v-if="!loading && (status.config_exists || status.detected.detected_proxy_url || status.detected.has_warp_interface)" class="card" style="margin-bottom: 1.5rem; border-color: rgba(56, 189, 248, 0.28);">
      <div style="display: flex; justify-content: space-between; align-items: flex-start; flex-wrap: wrap; gap: 1rem;">
        <div>
          <div style="font-weight: 600; color: #f8fafc; font-size: 0.98rem;">🔗 Sing-box 分流联动与出口验证</div>
          <div style="display: flex; gap: 0.75rem; flex-wrap: wrap; margin-top: 0.45rem; font-size: 0.8rem;">
            <span style="color: #94a3b8;">
              当前 WARP 方式：
              <span class="badge badge-primary" style="font-size: 0.72rem;">{{ detectedWarpModeLabel }}</span>
            </span>
            <span style="color: #94a3b8;">
              Sing-box <code style="color: #cbd5e1;">warp-out</code>：
              <span :class="['badge', status.singbox_outbound.exists ? 'badge-success' : 'badge-secondary']" style="font-size: 0.72rem;">
                {{ singboxOutboundLabel }}
              </span>
            </span>
          </div>
        </div>

        <div style="display: flex; gap: 0.5rem; flex-wrap: wrap; align-items: center;">
          <button
            @click="exportToSingbox(recommendedExportMode)"
            class="btn btn-primary"
            :disabled="exporting || (recommendedExportMode === 'wireguard' && (!status.installed || !status.config_exists))"
            style="font-size: 0.82rem; padding: 0.42rem 0.9rem;"
          >
            {{ exporting ? '同步中...' : primaryExportLabel }}
          </button>
          <button
            type="button"
            @click="showExportModeSwitch = !showExportModeSwitch"
            class="btn btn-secondary"
            style="font-size: 0.78rem; padding: 0.4rem 0.7rem;"
          >
            {{ showExportModeSwitch ? '收起 ▴' : '切换模式 ▾' }}
          </button>
          <router-link v-if="singboxExported || status.singbox_outbound.exists" to="/services?tab=singbox&sub=outbounds" class="btn btn-secondary" style="font-size: 0.78rem; padding: 0.4rem 0.7rem;">
            查看出站 →
          </router-link>
        </div>
      </div>

      <!-- 折叠的高级导出模式切换 -->
      <div v-if="showExportModeSwitch" style="margin-top: 0.75rem; padding: 0.65rem 0.85rem; border-radius: 0.45rem; background: #0f172a; border: 1px dashed #334155; display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 0.6rem; font-size: 0.8rem; color: #94a3b8;">
        <span>
          {{ recommendedExportMode === 'wireguard'
            ? '当前优先推荐 WireGuard Endpoint（零额外进程、无 TUN 依赖）；如需复用本机官方客户端 / MASQUE 代理，可改用 SOCKS5 出站。'
            : '当前优先推荐复用检测到的本地代理（适合官方客户端 / MASQUE）；若已生成 warp.conf，也可改用 WireGuard Endpoint。' }}
        </span>
        <button
          type="button"
          @click="exportToSingbox(recommendedExportMode === 'wireguard' ? 'socks' : 'wireguard')"
          class="btn btn-secondary"
          :disabled="exporting || (recommendedExportMode !== 'wireguard' && (!status.installed || !status.config_exists))"
          style="font-size: 0.78rem; padding: 0.35rem 0.75rem;"
        >
          {{ recommendedExportMode === 'wireguard' ? '🔌 改用 SOCKS5 出站' : '📦 改用 WireGuard Endpoint' }}
        </button>
      </div>

      <!-- 出口探测方式选择器（默认自动识别，支持手动覆盖） -->
      <div style="margin-top: 0.9rem; padding: 0.75rem 0.9rem; border-radius: 0.45rem; background: #0f172a; border: 1px solid #1e293b; display: flex; gap: 0.65rem; flex-wrap: wrap; align-items: center;">
        <span style="font-size: 0.8rem; color: #94a3b8;">探测方式:</span>
        <select v-model="probeForm.mode" class="form-input" style="width: auto; min-width: 170px; padding: 0.35rem 0.6rem; font-size: 0.8rem;">
          <option value="auto">自动识别（推荐）</option>
          <option value="proxy">本地代理 (SOCKS5 / HTTP)</option>
          <option value="interface">指定网卡 (TUN)</option>
          <option value="direct">默认直连出口</option>
        </select>
        <input
          v-if="probeForm.mode === 'proxy'"
          v-model="probeForm.proxy_url"
          type="text"
          placeholder="socks5://127.0.0.1:40000"
          class="form-input"
          style="width: 240px; padding: 0.35rem 0.6rem; font-size: 0.8rem; font-family: monospace;"
        />
        <input
          v-if="probeForm.mode === 'interface'"
          v-model="probeForm.interface"
          type="text"
          placeholder="WARP"
          class="form-input"
          style="width: 140px; padding: 0.35rem 0.6rem; font-size: 0.8rem; font-family: monospace;"
        />
        <button @click="checkTrace" class="btn btn-secondary" :disabled="checkingTrace" style="font-size: 0.8rem; padding: 0.35rem 0.8rem;">
          {{ checkingTrace ? '检测中...' : '🔍 检测出口状态' }}
        </button>
      </div>

      <div v-if="traceError" style="margin-top: 0.75rem; padding: 0.7rem 0.9rem; border-radius: 0.45rem; background: rgba(239, 68, 68, 0.1); border: 1px solid rgba(239, 68, 68, 0.35); color: #fca5a5; font-size: 0.82rem; line-height: 1.5; word-break: break-all;">
        ❌ <strong>探测失败：</strong>{{ traceError }}
      </div>

      <div v-if="traceResult" style="margin-top: 0.75rem; padding: 0.7rem 0.9rem; border-radius: 0.45rem; background: #0f172a; border: 1px solid #1e293b; display: flex; gap: 1.25rem; flex-wrap: wrap; align-items: center; font-size: 0.82rem;">
        <span>
          WARP 状态：
          <span :class="['badge', traceResult.active ? 'badge-success' : 'badge-secondary']">
            {{ traceResult.warp === 'plus' ? 'WARP+ 已启用' : (traceResult.active ? '已启用 (on)' : traceResult.warp) }}
          </span>
        </span>
        <span v-if="traceResult.target" style="color: #64748b; font-family: monospace; font-size: 0.76rem;">通道: {{ traceResult.target }}</span>
        <span style="color: #94a3b8;">出口 IP: <strong style="color: #38bdf8;">{{ traceResult.ip || '-' }}</strong></span>
        <span style="color: #94a3b8;">地区: <strong style="color: #f1f5f9;">{{ traceResult.loc || '-' }}</strong></span>
        <span style="color: #94a3b8;">节点机房: <strong style="color: #f1f5f9;">{{ traceResult.colo || '-' }}</strong></span>
      </div>
    </div>

    <!-- 场景化路由模式与基础参数（已有 warp.conf 时展示） -->
    <div v-if="!loading && status.config_exists" class="card" style="margin-bottom: 1.5rem;">
      <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 1rem; flex-wrap: wrap; gap: 0.5rem;">
        <div>
          <div style="display: flex; align-items: center; gap: 0.5rem;">
            <h3 style="font-size: 1.05rem; font-weight: 600; color: #f8fafc;">路由接管场景与基础参数</h3>
            <span v-if="status.summary.account_type" :class="['badge', status.summary.account_type === 'team' ? 'badge-primary' : 'badge-secondary']" style="font-size: 0.7rem;">
              {{ accountTypeLabel }}
            </span>
          </div>
          <p style="color: #64748b; font-size: 0.78rem; margin-top: 0.2rem; font-family: monospace;">
            配置路径: {{ status.config_path }}
          </p>
        </div>
        <button v-if="status.installed" @click="showRegisterPanel = !showRegisterPanel" class="btn btn-secondary" :disabled="registering" style="font-size: 0.78rem; padding: 0.35rem 0.7rem;">
          🔄 切换 / 重新注册账号（支持 Zero Trust）
        </button>
      </div>

      <!-- 场景化模式卡片 -->
      <div style="display: grid; grid-template-columns: repeat(auto-fit, minmax(210px, 1fr)); gap: 0.75rem; margin-bottom: 1.1rem;">
        <button
          v-for="item in modeOptions"
          :key="item.value"
          type="button"
          @click="configForm.mode = item.value"
          :class="['mode-card', configForm.mode === item.value ? 'mode-card-active' : '', item.danger ? 'mode-card-danger' : '']"
        >
          <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 0.3rem;">
            <span style="font-weight: 600; font-size: 0.85rem; color: #f8fafc;">{{ item.title }}</span>
            <span v-if="item.badge" :class="['badge', item.danger ? 'badge-danger' : 'badge-success']" style="font-size: 0.65rem;">
              {{ item.badge }}
            </span>
          </div>
          <div style="font-size: 0.76rem; color: #94a3b8; line-height: 1.4; text-align: left;">
            {{ item.desc }}
          </div>
        </button>
      </div>

      <div style="display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: 1rem; margin-bottom: 1rem;">
        <div>
          <label style="display: block; font-size: 0.8rem; color: #94a3b8; margin-bottom: 0.35rem;">Endpoint 地址</label>
          <input
            v-model="configForm.endpoint"
            type="text"
            placeholder="162.159.193.10:2408"
            class="form-input"
          />
        </div>

        <div>
          <label style="display: block; font-size: 0.8rem; color: #94a3b8; margin-bottom: 0.35rem;">MTU (1280 ~ 1500)</label>
          <input
            v-model.number="configForm.mtu"
            type="number"
            min="1280"
            max="1500"
            class="form-input"
          />
        </div>
      </div>

      <div v-if="configForm.mode === 'custom'" style="margin-bottom: 1rem;">
        <label style="display: block; font-size: 0.8rem; color: #94a3b8; margin-bottom: 0.35rem;">自定义 AllowedIPs（逗号分隔 CIDR）</label>
        <input
          v-model="configForm.allowed_ips"
          type="text"
          placeholder="例如 104.16.0.0/13, 172.64.0.0/13"
          class="form-input"
        />
      </div>

      <div v-if="configForm.mode === 'global' || configForm.mode === 'ipv4_only'" style="margin-bottom: 1rem; padding: 0.7rem 0.9rem; border-radius: 0.45rem; background: rgba(239, 68, 68, 0.1); border: 1px solid rgba(239, 68, 68, 0.35); color: #fca5a5; font-size: 0.8rem; line-height: 1.5;">
        ⚠️ <strong>路由安全提示：</strong>启用全局或仅 IPv4 接管会修改系统默认路由，若未预先配置策略路由排除 SSH 管理端口/IP，可能导致 VPS 失联。请确认具备 VNC 救援能力后再启动。
      </div>

      <div style="display: flex; justify-content: flex-end; gap: 0.6rem;">
        <button @click="saveFormConfig" class="btn btn-primary" :disabled="saving">
          {{ saving ? '保存中...' : '💾 保存参数配置' }}
        </button>
      </div>
    </div>

    <!-- 快捷命令参考 -->
    <div class="card">
      <div style="font-weight: 600; color: #f8fafc; font-size: 0.92rem; margin-bottom: 0.75rem;">
        💡 常用排查与备份命令
      </div>
      <div style="display: flex; flex-direction: column; gap: 0.55rem;">
        <div v-for="cmd in helperCommands" :key="cmd.label" class="cmd-row">
          <div style="min-width: 0; flex: 1;">
            <div style="font-size: 0.75rem; color: #94a3b8; margin-bottom: 0.15rem;">{{ cmd.label }}</div>
            <code style="font-size: 0.8rem; color: #38bdf8; word-break: break-all;">{{ cmd.value }}</code>
          </div>
          <button @click="copyToClipboard(cmd.value, cmd.label)" class="btn btn-secondary" style="font-size: 0.75rem; padding: 0.25rem 0.6rem; flex-shrink: 0;">
            复制
          </button>
        </div>
      </div>
    </div>

    <!-- 原始 warp.conf 编辑器模态框（禁止遮罩层点击关闭） -->
    <div v-if="rawEditor.show" class="modal-overlay">
      <div class="modal-content" style="max-width: 720px; max-height: 86vh; display: flex; flex-direction: column;">
        <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 0.65rem;">
          <div>
            <h3 style="font-size: 1.1rem; font-weight: 600; color: #f8fafc;">编辑 warp.conf 原始配置</h3>
            <div style="color: #64748b; font-size: 0.75rem; font-family: monospace; margin-top: 0.2rem;">
              {{ status.config_path }}
            </div>
          </div>
          <button @click="rawEditor.show = false" class="btn btn-secondary" style="font-size: 0.8rem; padding: 0.3rem 0.65rem;">
            ✕ 关闭
          </button>
        </div>

        <div style="margin-bottom: 0.65rem; padding: 0.55rem 0.8rem; border-radius: 0.4rem; background: rgba(245, 158, 11, 0.1); border: 1px solid rgba(245, 158, 11, 0.35); color: #fde68a; font-size: 0.78rem;">
          🔐 <strong>敏感凭据提示：</strong>此文件包含 <code>PrivateKey</code> 与 <code>Token</code>，请勿泄露给他人。保存时系统会自动校验必填段并备份原文件至 <code>warp.conf.bak</code>。
        </div>

        <textarea
          v-model="rawEditor.content"
          rows="15"
          spellcheck="false"
          autocomplete="off"
          placeholder="[Account]&#10;Device = ...&#10;PrivateKey = ...&#10;Token = ...&#10;&#10;[Device]&#10;Name = WARP&#10;MTU = 1280&#10;&#10;[Peer]&#10;PublicKey = ...&#10;Endpoint = 162.159.193.10:2408&#10;#AllowedIPs = 0.0.0.0/0, ::/0"
          style="width: 100%; flex: 1; background: #0b0f19; color: #e2e8f0; border: 1px solid #334155; border-radius: 0.5rem; padding: 0.85rem; font-family: 'JetBrains Mono', Consolas, monospace; font-size: 0.82rem; line-height: 1.5; resize: vertical;"
        ></textarea>

        <div style="display: flex; justify-content: flex-end; gap: 0.6rem; margin-top: 0.85rem;">
          <button @click="rawEditor.show = false" class="btn btn-secondary">取消</button>
          <button @click="saveRawConfig" class="btn btn-primary" :disabled="saving">
            {{ saving ? '保存中...' : '💾 校验并保存 warp.conf' }}
          </button>
        </div>
      </div>
    </div>

    <!-- 内嵌实时运行日志弹窗 (SSE journalctl，禁止遮罩层点击关闭) -->
    <div v-if="logModal.show" class="modal-overlay">
      <div class="modal-content" style="max-width: 820px; width: 92vw; height: 74vh; display: flex; flex-direction: column;">
        <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 0.75rem; gap: 0.5rem; flex-wrap: wrap;">
          <div style="display: flex; align-items: center; gap: 0.5rem;">
            <span style="font-size: 1.15rem;">📜</span>
            <h3 style="font-size: 1.05rem; font-weight: 600; color: #f8fafc;">warp-go.service 实时日志</h3>
          </div>
          <div style="display: flex; gap: 0.5rem;">
            <button @click="fetchLogSnapshot" class="btn btn-secondary" style="font-size: 0.75rem; padding: 0.3rem 0.65rem;">
              🔄 刷新快照
            </button>
            <button @click="copyToClipboard(logModal.lines.join('\n'), 'WARP 服务日志')" class="btn btn-secondary" style="font-size: 0.75rem; padding: 0.3rem 0.65rem;">
              📋 复制
            </button>
            <button @click="logModal.lines = []" class="btn btn-secondary" style="font-size: 0.75rem; padding: 0.3rem 0.65rem;">
              🗑️ 清空
            </button>
            <button @click="closeLogs" class="btn btn-secondary" style="font-size: 0.75rem; padding: 0.3rem 0.65rem;">
              ✕ 关闭
            </button>
          </div>
        </div>

        <div
          ref="logContainer"
          style="flex: 1; background: #0b0f19; border: 1px solid #1e293b; border-radius: 0.5rem; padding: 0.9rem; overflow-y: auto; font-family: 'JetBrains Mono', Consolas, monospace; font-size: 0.8rem; line-height: 1.45; color: #cbd5e1;"
        >
          <div v-for="(line, idx) in logModal.lines" :key="idx" style="white-space: pre-wrap; word-break: break-all; margin-bottom: 2px;">
            {{ line }}
          </div>
          <div v-if="logModal.lines.length === 0" style="color: #64748b; text-align: center; margin-top: 2.5rem;">
            正在建立日志流连接...
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted, onUnmounted, nextTick } from 'vue'
import api, { getSecretPath, getStreamTicket } from '../api'
import { useToast, copyToClipboard } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'

const { toast } = useToast()
const { showConfirm } = useConfirm()

const loading = ref(true)
const registering = ref(false)
const saving = ref(false)
const actioning = ref(false)
const checkingTrace = ref(false)
const exporting = ref(false)
const needsRestart = ref(false)
const singboxExported = ref(false)
const showExportModeSwitch = ref(false)
const showRegisterPanel = ref(false)
const registerOutput = ref('')
const registerHint = ref('')

const traceResult = ref<{ ip: string; loc: string; colo: string; warp: string; active: boolean; mode?: string; target?: string } | null>(null)
const traceError = ref('')

const probeForm = reactive({
  mode: 'auto' as 'auto' | 'direct' | 'proxy' | 'interface',
  proxy_url: 'socks5://127.0.0.1:40000',
  interface: 'WARP',
})

const modeOptions = [
  {
    value: 'non_global',
    title: '非全局安全模式',
    badge: '推荐',
    desc: '注释 AllowedIPs，不动系统默认路由；适合配合 Sing-box 分流使用。',
    danger: false,
  },
  {
    value: 'ipv4_only',
    title: '仅补充 IPv4 出口',
    badge: '',
    desc: '设置 AllowedIPs = 0.0.0.0/0，常用于纯 IPv6 VPS 访问 IPv4 资源。',
    danger: false,
  },
  {
    value: 'ipv6_only',
    title: '仅补充 IPv6 出口',
    badge: '',
    desc: '设置 AllowedIPs = ::/0，常用于仅 IPv4 VPS 补充 IPv6 出口。',
    danger: false,
  },
  {
    value: 'global',
    title: '全局接管',
    badge: '高风险',
    desc: '接管全机 IPv4/IPv6 流量，未排除 SSH 路由可能导致失联。',
    danger: true,
  },
  {
    value: 'custom',
    title: '自定义 AllowedIPs',
    badge: '',
    desc: '手动指定需要走 WARP 隧道的目标网段 CIDR 列表。',
    danger: false,
  },
]

const status = reactive({
  installed: false,
  installed_version: '',
  active: false,
  running_status: 'not_installed',
  config_path: '/etc/vps-auto-deploy/components/warp-go/warp.conf',
  config_exists: false,
  binary_path: '',
  tun_available: true,
  detected: {
    has_warp_interface: false,
    detected_proxy_url: '',
    detected_proxy_source: '',
    recommended_probe_mode: 'direct',
  },
  singbox_outbound: {
    exists: false,
    tag: 'warp-out',
    type: '',
    server: '',
    server_port: 0,
    enabled: false,
  },
  summary: {
    has_account: false,
    account_type: '',
    device_id: '',
    endpoint: '',
    mtu: 1280,
    allowed_ips: '',
    mode: 'unconfigured',
  },
})

const registerForm = reactive({
  mode: 'free' as 'free' | 'team',
  team_name: '',
  team_token: '',
  device_name: '',
})

const teamAuthURL = computed(() => {
  const name = registerForm.team_name.trim().replace(/\.cloudflareaccess\.com.*$/i, '')
  return `https://${name || '<team-name>'}.cloudflareaccess.com/warp`
})

const accountTypeLabel = computed(() => {
  const t = (status.summary.account_type || '').toLowerCase()
  if (t === 'team') return 'Zero Trust (Team)'
  if (t === 'plus') return 'WARP+'
  return '免费版 (Free)'
})

const detectedWarpModeLabel = computed(() => {
  if (status.detected.has_warp_interface) return 'warp-go TUN (WARP 网卡)'
  if (status.detected.detected_proxy_url) return `本地代理 (${status.detected.detected_proxy_url})`
  if (status.config_exists) return '仅配置文件 (warp.conf)'
  return '未配置'
})

const singboxOutboundLabel = computed(() => {
  const ob = status.singbox_outbound
  if (!ob.exists) return '未导入'
  if (ob.type === 'wireguard') return 'WireGuard Endpoint'
  if (ob.type === 'socks') return `SOCKS5 (${ob.server}:${ob.server_port})`
  return ob.type || '已导入'
})

const recommendedExportMode = computed<'wireguard' | 'socks'>(() => {
  if (status.config_exists) return 'wireguard'
  if (status.detected.detected_proxy_url) return 'socks'
  return 'wireguard'
})

const primaryExportLabel = computed(() => {
  if (recommendedExportMode.value === 'wireguard') {
    return '⚡ 一键同步到 Sing-box（WireGuard Endpoint · 推荐）'
  }
  return `⚡ 一键同步到 Sing-box（SOCKS5 → ${status.detected.detected_proxy_url}）`
})

const configForm = reactive({
  mode: 'non_global',
  endpoint: '162.159.193.10:2408',
  mtu: 1280,
  allowed_ips: '',
})

const rawEditor = reactive({
  show: false,
  content: '',
})

const logModal = reactive({
  show: false,
  lines: [] as string[],
  eventSource: null as EventSource | null,
})
const logContainer = ref<HTMLElement | null>(null)

const helperCommands = computed(() => {
  const bin = status.binary_path || 'warp-go'
  const conf = status.config_path
  return [
    { label: '命令行注册新账号', value: `${bin} --register --config ${conf}` },
    { label: '导出为 Sing-box 配置片段', value: `${bin} --config ${conf} --export-singbox /tmp/warp-singbox.json` },
    { label: '查看自动备份配置', value: `cat ${conf}.bak` },
  ]
})

async function loadStatus() {
  loading.value = true
  try {
    const res = await api.get('/warp/status')
    Object.assign(status, res.data)
    if (res.data.detected?.detected_proxy_url) {
      probeForm.proxy_url = res.data.detected.detected_proxy_url
    }
    const s = res.data.summary || {}
    configForm.mode = s.mode && s.mode !== 'unconfigured' ? s.mode : 'non_global'
    configForm.endpoint = s.endpoint || '162.159.193.10:2408'
    configForm.mtu = s.mtu || 1280
    configForm.allowed_ips = s.allowed_ips || ''
  } catch (err: any) {
    toast.error('获取 WARP 状态失败: ' + (err.response?.data?.error || err.message))
  } finally {
    loading.value = false
  }
}

async function registerAccount() {
  if (registerForm.mode === 'team' && !registerForm.team_token.trim()) {
    toast.warning('请先粘贴 Cloudflare Zero Trust JWT 或完整回调链接')
    return
  }

  if (status.config_exists && status.summary.has_account) {
    const ok = await showConfirm({
      title: '确认覆盖现有 WARP 账号？',
      message: '重新注册会先将原配置备份至 warp.conf.bak，然后覆盖当前设备凭据。是否继续？',
      confirmText: '确认注册并覆盖',
      danger: true,
    })
    if (!ok) return
  }

  registering.value = true
  registerOutput.value = ''
  registerHint.value = ''
  try {
    const payload: Record<string, string> = {
      device_name: registerForm.device_name,
    }
    if (registerForm.mode === 'team') {
      payload.team_token = registerForm.team_token.trim()
    }
    const res = await api.post('/warp/register', payload)
    registerOutput.value = res.data.output || ''
    if (registerForm.mode === 'team') {
      registerForm.team_token = ''
    }
    showRegisterPanel.value = false
    toast.success(res.data.message || 'WARP 账号注册成功')
    await loadStatus()
  } catch (err: any) {
    registerOutput.value = err.response?.data?.output || ''
    registerHint.value = err.response?.data?.human_error || ''
    toast.error('注册失败: ' + (err.response?.data?.error || err.message))
  } finally {
    registering.value = false
  }
}

async function saveFormConfig() {
  if (configForm.mode === 'global') {
    const ok = await showConfirm({
      title: '确认启用全局接管模式？',
      message: '将 AllowedIPs 设为 0.0.0.0/0, ::/0 后，启动/重启 warp-go 可能会接管默认路由并影响 SSH 连接。是否确认保存？',
      confirmText: '确认保存',
      danger: true,
    })
    if (!ok) return
  }

  saving.value = true
  try {
    const res = await api.post('/warp/config', {
      mode: configForm.mode,
      endpoint: configForm.endpoint,
      mtu: configForm.mtu,
      allowed_ips: configForm.allowed_ips,
    })
    needsRestart.value = !!res.data.needs_restart
    toast.success(res.data.message || '配置已保存')
    await loadStatus()
  } catch (err: any) {
    toast.error('保存失败: ' + (err.response?.data?.error || err.message))
  } finally {
    saving.value = false
  }
}

async function openRawEditor() {
  try {
    const res = await api.get('/warp/config')
    rawEditor.content = res.data.content || ''
    rawEditor.show = true
  } catch (err: any) {
    toast.error('读取 warp.conf 失败: ' + (err.response?.data?.error || err.message))
  }
}

async function saveRawConfig() {
  if (!rawEditor.content.trim()) {
    toast.warning('配置内容不能为空')
    return
  }
  saving.value = true
  try {
    const res = await api.post('/warp/config', { content: rawEditor.content })
    needsRestart.value = !!res.data.needs_restart
    toast.success(res.data.message || 'warp.conf 已保存')
    rawEditor.show = false
    await loadStatus()
  } catch (err: any) {
    toast.error('保存失败: ' + (err.response?.data?.error || err.message))
  } finally {
    saving.value = false
  }
}

async function serviceAction(action: 'start' | 'stop' | 'restart') {
  actioning.value = true
  try {
    await api.post('/warp/action', { action })
    if (action === 'restart' || action === 'start') {
      needsRestart.value = false
    }
    const label = action === 'start' ? '启动' : action === 'stop' ? '停止' : '重启'
    toast.success(`已下发${label}指令`)
    await loadStatus()
  } catch (err: any) {
    const hint = err.response?.data?.human_error
    toast.error((err.response?.data?.error || err.message) + (hint ? `（${hint}）` : ''))
  } finally {
    actioning.value = false
  }
}

async function checkTrace() {
  checkingTrace.value = true
  traceError.value = ''
  try {
    const res = await api.post('/warp/check', {
      mode: probeForm.mode,
      proxy_url: probeForm.proxy_url,
      interface: probeForm.interface,
    })
    if (res.data?.ok === false) {
      traceResult.value = null
      traceError.value = res.data.error || '探测失败，未返回具体原因'
      toast.error('检测失败: ' + traceError.value)
      return
    }
    traceResult.value = res.data
    if (res.data.active) {
      toast.success(`检测到 WARP 出口已生效（${res.data.ip} / ${res.data.loc}）`)
    } else {
      toast.warning(`当前探测出口未走 WARP（warp=${res.data.warp}）。`)
    }
  } catch (err: any) {
    traceResult.value = null
    traceError.value = err.response?.data?.error || err.message
    toast.error('检测失败: ' + traceError.value)
  } finally {
    checkingTrace.value = false
  }
}

async function exportToSingbox(mode: 'wireguard' | 'socks' = 'wireguard') {
  const isSocks = mode === 'socks'
  const targetProxy = probeForm.proxy_url || status.detected.detected_proxy_url || 'socks5://127.0.0.1:40000'
  const ok = await showConfirm({
    title: isSocks ? '导入为 Sing-box SOCKS5 出站？' : '导入为 Sing-box WireGuard Endpoint？',
    message: isSocks
      ? `将创建（或覆盖）标签为 warp-out 的 SOCKS5 出站，指向本机代理 ${targetProxy}，并自动写入磁盘重载 Sing-box。是否继续？`
      : '将从当前 warp.conf 导出 WireGuard endpoint 并写入（或覆盖）标签为 warp-out 的记录，且自动写入磁盘重载 Sing-box。是否继续？',
    confirmText: '确认导入',
  })
  if (!ok) return

  exporting.value = true
  try {
    const res = await api.post('/warp/export-singbox-outbound', {
      tag: 'warp-out',
      mode,
      proxy_url: isSocks ? targetProxy : '',
    })
    singboxExported.value = true
    showExportModeSwitch.value = false
    toast.success(res.data.message || '已导入 Sing-box 出站规则')
    await loadStatus()
  } catch (err: any) {
    const hint = err.response?.data?.human_error
    toast.error((err.response?.data?.error || err.message) + (hint ? `（${hint}）` : ''))
  } finally {
    exporting.value = false
  }
}

async function fetchLogSnapshot() {
  try {
    const res = await api.get('/warp/logs')
    const raw = (res.data?.logs || '').trim()
    if (raw) {
      logModal.lines = raw.split('\n')
      nextTick(() => {
        if (logContainer.value) {
          logContainer.value.scrollTop = logContainer.value.scrollHeight
        }
      })
    } else if (logModal.lines.length === 0) {
      logModal.lines.push('[系统提示] 当前暂无 warp-go.service 日志输出。')
    }
  } catch (err: any) {
    logModal.lines.push(`[ERROR] 拉取诊断快照失败: ${err.response?.data?.error || err.message}`)
  }
}

async function openLogs() {
  logModal.lines = []
  logModal.show = true

  // 先拉取 HTTP 诊断快照（systemctl status + journalctl），确保即使 SSE 被反代缓冲/拦截也能立即看到崩溃原因
  await fetchLogSnapshot()

  const secret = getSecretPath()
  const ticket = await getStreamTicket()
  if (!ticket) {
    toast.warning('实时日志流票据申请失败，当前仅展示静态日志快照')
    return
  }
  const activeNodeId = localStorage.getItem('active_node_id') || '1'
  let url = `/${secret}/api/system/logs?unit=warp-go.service&ticket=${ticket}`
  if (activeNodeId !== '1') {
    url += `&node_id=${activeNodeId}`
  }

  if (logModal.eventSource) {
    logModal.eventSource.close()
  }

  const es = new EventSource(url)
  es.onmessage = (e) => {
    logModal.lines.push(e.data)
    nextTick(() => {
      if (logContainer.value) {
        logContainer.value.scrollTop = logContainer.value.scrollHeight
      }
    })
  }
  es.addEventListener('error', (e: any) => {
    if (e.data) {
      logModal.lines.push(`[ERROR] ${e.data}`)
    }
  })
  es.onerror = () => {
    if (logModal.lines.length === 0 && es.readyState === EventSource.CLOSED) {
      logModal.lines.push('[ERROR] 无法建立 warp-go.service 实时日志流连接，请点击「刷新快照」查看。')
    }
  }
  logModal.eventSource = es
}

function closeLogs() {
  if (logModal.eventSource) {
    logModal.eventSource.close()
    logModal.eventSource = null
  }
  logModal.show = false
}

function getStatusBadge(st: string) {
  switch (st) {
    case 'running': return 'badge-success'
    case 'stopped': return 'badge-secondary'
    case 'failed': return 'badge-danger'
    default: return 'badge-warning'
  }
}

function getStatusText(st: string) {
  switch (st) {
    case 'running': return '运行中'
    case 'stopped': return '已停止'
    case 'failed': return '异常'
    case 'not_installed': return '未安装'
    default: return st || '未知'
  }
}

onMounted(() => {
  loadStatus()
})

onUnmounted(() => {
  closeLogs()
})
</script>

<style scoped>
.step-card {
  background: #0f172a;
  border: 1px solid #1e293b;
  border-radius: 0.5rem;
  padding: 0.85rem;
}

.step-done {
  border-color: rgba(16, 185, 129, 0.4);
  background: rgba(16, 185, 129, 0.06);
}

.step-header {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 0.35rem;
}

.step-num {
  width: 22px;
  height: 22px;
  border-radius: 999px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 0.75rem;
  font-weight: 700;
  background: #1e293b;
  color: #38bdf8;
}

.step-done .step-num {
  background: rgba(16, 185, 129, 0.2);
  color: #34d399;
}

.step-title {
  font-size: 0.86rem;
  font-weight: 600;
  color: #f8fafc;
}

.step-desc {
  font-size: 0.77rem;
  color: #94a3b8;
  line-height: 1.45;
  margin: 0;
}

.mode-card {
  background: #0f172a;
  border: 1px solid #334155;
  border-radius: 0.5rem;
  padding: 0.75rem 0.85rem;
  cursor: pointer;
  transition: all 0.2s ease;
  display: flex;
  flex-direction: column;
}

.mode-card:hover {
  border-color: #475569;
}

.mode-card-active {
  border-color: #38bdf8;
  background: rgba(56, 189, 248, 0.08);
  box-shadow: 0 0 0 1px rgba(56, 189, 248, 0.25);
}

.mode-card-danger.mode-card-active {
  border-color: #ef4444;
  background: rgba(239, 68, 68, 0.1);
  box-shadow: 0 0 0 1px rgba(239, 68, 68, 0.25);
}

.form-input {
  width: 100%;
  background: #0f172a;
  border: 1px solid #334155;
  border-radius: 0.45rem;
  padding: 0.5rem 0.7rem;
  color: #f1f5f9;
  font-size: 0.85rem;
  outline: none;
}

.form-input:focus {
  border-color: #38bdf8;
}

.cmd-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  background: #0f172a;
  border: 1px solid #1e293b;
  border-radius: 0.45rem;
  padding: 0.6rem 0.8rem;
}
</style>
