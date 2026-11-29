# SSH-Launchpad × Remote-Onboarder 统一合并开发任务书与执行手册

> **文档性质**：面向执行代理（Codex / 工程师）的端到端架构规范、接口契约与分阶段施工手册。
> **制定日期**：2026-11-28
> **整合范围**：将 `Shallow-dusty/remote-onboarder` 的零摩擦实战能力、云端日志接收器与双平台救火经验，完整合入 `Shallow-dusty/ssh-launchpad` 的跨平台 Go 引擎与 Wails 桌面底座，演进为统一仓库（下称 **Unified v1.0 / `ssh-launchpad`**）。

---

此公开副本使用示例主机名、Tailnet 地址与工作目录；部署时通过本地运维记录取得真实值。旧仓在统一开发和部署过程中保持只读，迁移公告与归档需另行确认。

## 0. 给 Codex 的执行总则（必读）

### 0.1 目标一句话
打造**一个公开无密钥的代码仓**，产出一套**可从 GitHub Releases / 包管理器直接拉取**的跨平台远程协助系统：
- **多种形态**：极简 CLI 单二进制、一行拉取执行脚本、可选 Wails 桌面 App、可选离线组件包、自建 Hub 服务端（Ticket 中继 + 实时日志 + 完整制品回收）。
- **一切组件可选**：OpenSSH、Tailscale、SSH 加固、防火墙策略、云日志、GUI 全部以声明式组件清单按需下载/安装（类 VS Installer / Android Studio 模型），主程序不默认捆绑重型第三方安装包。
- **双向 Agent 友好**：控制端通过一次性端到端加密 Ticket 下发配置（支持手动 auth key 与 Tailscale OAuth API 全自动签发两种模式），被控端支持全 `--json --non-interactive` 契约与 `needs_human_action` 结构化权限墙协议，彻底消除“定制打包 → 微信传 35MB ZIP → 截图排障”的多轮摩擦。
- **跨平台打透权限与防火墙**：覆盖 Windows 10/11 (x64/ARM64)、macOS (Apple Silicon/Intel)、Linux (x64/ARM64)、WSL；三档防火墙策略 + 单次提权边界 + 一键精准撤销（`revoke`）。

### 0.2 不可违背的安全与工程红线
1. **绝不提交任何真实凭据、私钥、Tailscale Auth Key、OAuth Client Secret、真实设备日志或主机身份**。测试一律使用合成凭据与临时目录。
2. **绝不在开发机上执行真实 `apply` / `revoke` 修改宿主机的 SSH、Tailscale、防火墙或用户账户**。所有变更逻辑通过单元测试、Mock Runner、PowerShell 5.1 语法解析、ShellCheck 及临时目录 fixture 验证。
3. **只读边界不可破**：`check`、`plan`、`components list` 必须严格只读；`verify` 永不请求提权。
4. **下载必须零妥协**：所有远程组件与二进制下载强制 HTTPS、拒绝重定向降级、强制 SHA-256 校验；Windows MSI 额外校验官方 Authenticode 签名与发布者；绝不执行 `curl | sh` 安装第三方软件。
5. **契约单一来源**：保留 `ssh-launchpad` 现有根桥接结构（`main.go`、`app*.go`、`frontend/dist`）与 `scripts/internal/bridge-types` 自动生成的 `build/contracts/wire-types.ts`，禁止手写重复的前后端类型定义；UI 永不拼装 Shell 命令或绕过引擎安全策略。
6. **统一门禁**：每个 Milestone 完成前必须通过对应范围的 `node scripts/check.mjs quick|full|release` 与新增单测/竞态测试（Go 测试保持 `-p 1` 串行以尊重系统级 mutation lock）。

---

## 1. 现状资产映射与仓库合并策略

### 1.1 主仓选择与旧仓收尾
- **主仓**：`https://github.com/Shallow-dusty/ssh-launchpad`（Go 1.26.9 底座、Wails v2 GUI、跨平台探测/规划/执行/回滚引擎、提权协议、CI/Release 流水线均已就绪）。
- **合入源**：`https://github.com/Shallow-dusty/remote-onboarder`（本地路径 `~/work/19.Remote-Onboarder`）。
- **旧仓处理**（统一部署和实机验收后，经操作者另行确认才执行）：
  - 在 `remote-onboarder` 的 `README.md` 顶部添加迁移公告，指向统一主仓；
  - `remote-onboarder` 本地 `build/`（含 `friend-inventory/`、`notes/`、`oneclick/private-config.json`）与 `archive/` **不迁入主仓**，仅作为只读历史留存。

### 1.2 资产迁移映射表

| 原资产 | 来源仓 | 目标位置（主仓） | 改造要求 |
|---|---|---|---|
| 核心引擎（Check/Plan/Apply/Verify/Rollback） | `ssh-launchpad` | `internal/launchpad/` | 保持主骨架；合入实战补丁、组件化与 Revoke |
| 提权协议（UAC 请求文件 + SHA-256 + 消费即删） | `ssh-launchpad` | `internal/elevation/` | 保持兼容；扩展支持 `revoke` 与结构化 `needs_human_action` |
| Wails GUI & `bridge-types` | `ssh-launchpad` | 根 `app*.go` + `frontend/` | 保持根路径契约；新增“接入码模式 + 组件勾选 + 一键撤销” |
| Go 日志接收器 + 制品上传 + Dashboard | `remote-onboarder/log-receiver/` | `cmd/ssh-launchpad-hub/` + `internal/hub/` | 升级为双面 Hub（私网日志/制品 + 公网极窄 E2E 密文 Ticket 中继） |
| Windows 实战补丁（AppContainer SID 排除、`compatibilityMode`、MSI 1618 重试、非 ASCII 用户名 SSH config、诊断包、`--resolve` 私网上传） | `remote-onboarder/payload/*.ps1` | `internal/launchpad/` + `internal/telemetry/` | 用 Go 原生引擎与受检 PowerShell 片段重写，淘汰模板拼接方式 |
| macOS 实跑逻辑（远程登录 TCC 引导、`sshd_config.d`、Tailscale `.pkg`） | `remote-onboarder/build/dist/Mac-Onboard-20261020/` | `internal/launchpad/` + `internal/components/` | 彻底剥离硬编码密钥，收编进正式 macOS 适配器 |
| 便携打包器 & IExpress 脚本 | `remote-onboarder/scripts/build-*` | **废弃主线地位**，功能由 GitHub Release 公开二进制 + `components cache` 离线缓存命令替代 | 不再把密钥烤进 35MB 安装包 |

---

## 2. 统一目标架构

### 2.1 目标目录结构

```text
ssh-launchpad/                       # 统一单仓
├── main.go, app*.go, elevation.go, rollback.go   # Wails 桌面入口与桥接（保持原路径契约）
├── cmd/
│   ├── ssh-launchpad/               # 统一跨平台 CLI（人机向导 + Agent --json + host/join/revoke/components/mcp）
│   └── ssh-launchpad-hub/           # 自建轻量 Hub 服务端单二进制入口（Dockerfile 同级或 deploy/hub/）
├── internal/
│   ├── launchpad/                   # 核心状态机：Probe / Plan / Apply / Verify / Revoke / Rollback
│   ├── elevation/                   # 跨平台提权协议（Windows UAC / Unix sudo / macOS TCC 墙状态）
│   ├── components/                  # 声明式组件目录、官方源清单、校验下载器与离线缓存
│   ├── ticket/                      # 一次性 E2E 加密 Ticket 编解码（AES-256-GCM + Hub 客户端）
│   ├── tailscaleapi/                # Tailscale OAuth2 API 客户端（自动签发短期一次性 key + 结束删节点）
│   ├── telemetry/                   # 结构化 JSONL 事件流、私网 --resolve 上传、脱敏制品上传与诊断包导出
│   ├── hub/                         # Hub 核心逻辑（双面路由：公网加密 Ticket 存储 + 私网事件/制品/Dashboard）
│   └── mcp/                         # 轻量 stdio JSON-RPC MCP server（纯 Go 标准库，薄封装引擎与 host 命令）
├── frontend/                        # Wails 前端（Vanilla TS，无框架迁移，消费 build/contracts/wire-types.ts）
├── deploy/
│   └── hub/                         # Dockerfile、docker-compose.yml、systemd unit 样例、Caddy 窄路径反代样例
├── packaging/
│   ├── launchers/                   # 双击入口（Windows .cmd / macOS .command / Linux .desktop）
│   ├── windows/                     # NSIS 安装器模板
│   ├── homebrew/                    # Formula 模板（Release 自动更新到 tap）
│   └── scoop/                       # Scoop manifest 模板（Release 自动更新）
├── scripts/
│   ├── check.mjs                    # 统一本地 & CI 门禁（扩展 hub 与新增包检查）
│   ├── install.ps1                  # 公开 Windows 一行拉取与校验脚本（校验 GitHub Release SHA256SUMS）
│   ├── install.sh                   # 公开 macOS/Linux 一行拉取与校验脚本（校验 SHA256SUMS）
│   └── internal/bridge-types/       # Go -> TS 契约生成器
├── skills/
│   └── remote-assist/SKILL.md       # 双向 Agent 可直接加载的标准化 Skill 文档
└── docs/
    ├── UNIFIED_DEVELOPMENT_HANDBOOK.md
    ├── architecture.md
    ├── ticket-protocol.md           # Ticket 加密与双面 Hub 安全模型
    ├── components.md                # 可选组件目录与离线包用法
    ├── agent-contract.md            # JSON Schema、退出码、needs_human_action 与 MCP 说明
    └── hub-deployment.md            # assist-hub Caddy + Tailnet 8443 双面部署手册
```

---

## 3. 核心机制详细设计规范

### 3.1 一次性 E2E 加密 Ticket 与双面 Hub 协议 (`internal/ticket`, `internal/hub`)

#### 设计目标
解决“被控端入网前连不上私网日志服务、又不想把私钥/auth key 烤进 35MB 定制包”的鸡生蛋问题，同时确保 **Hub 服务端零知识（Zero-Knowledge）**：即使公网入口被攻破或磁盘泄露，服务端也只有不可解密的密文。

#### 双面监听架构（`ssh-launchpad-hub`）
`ssh-launchpad-hub` 监听两个独立的地址（均默认绑定 loopback，生产通过反代/Tailscale Serve 暴露）：

1. **私网管理面**（`--private-listen 127.0.0.1:18765`，由 `tailscale serve --https=8443` 暴露在 Tailnet 内网）：
   - `GET /healthz`：健康检查。
   - `POST /api/v1/tickets`：控制端写入已加密 Ticket 密文（带 `sessionId`, `ttlSeconds`, `ciphertext`, `nonce`, `prejoinTokenHash`），返回 `ticketId` 和 `expiresAt`。
   - `DELETE /api/v1/tickets/{id}`：控制端主动撤销未消费的 Ticket。
   - `GET /api/v1/sessions`、`GET /api/v1/sessions/{id}`、`GET /api/v1/sessions/{id}/wait`（长轮询或 SSE，供 `host wait` 实时追踪）：兼容旧 `/sessions`、`/sessions/{id}`。
   - `POST /events`：兼容现有结构化 JSONL 事件上报。
   - `PUT /artifacts/{session}/{name}`、`GET /artifacts/{session}/{name}`：兼容现有完整脱敏制品存取（新增允许 `manifest.json`、`connection.json`）。
   - `GET /`：沿用并升级轻量 HTML Dashboard（增加 Ticket 状态与组件进度展示）。

2. **公网极窄面**（`--public-listen 127.0.0.1:18766`，由 `assist-hub` 现有 Caddy 443 反代仅转发 `/t/*`）：
   - `POST /t/{id}/redeem`：**原子单次消费**（优先用 `POST` 而非 `GET`，防止浏览器预加载、聊天软件链接预览机器人意外消费掉一次性 Ticket！）。
     - 行为：在互斥锁内检查 Ticket 是否存在且未过期 → **立即从内存/磁盘物理删除该 Ticket 密文** → 返回 `200 OK` 与密文 JSON；第二次请求一律返回 `410 Gone` 或 `404 Not Found`。
     - 限流：按源 IP 令牌桶限流（例如 10 req/min，burst 5），防枚举爆破。
   - `POST /t/{id}/prejoin-error`（可选，需携带 Ticket 解密后才知晓的 `prejoinToken`）：
     - 当被控端在 Tailscale 入网之前就失败时，允许回传一份不超过 32 KiB 的**脱敏错误摘要**（用同一密钥 `K` 加密），控制端 `host wait` 能立刻看到“对方入网前卡在哪一步”，彻底消灭截图往返。
   - **严禁在公网面暴露** `/sessions`、`/events`、`/artifacts`、Dashboard 或任何未加密设备信息。

#### Ticket 编码与加密规范
- **明文载荷 `TicketPayload`（JSON v1）**：
  ```json
  {
    "version": 1,
    "sessionId": "20261128T101500Z-a1b2c3",
    "createdAt": "2026-11-28T10:15:00Z",
    "expiresAt": "2026-11-28T10:45:00Z",
    "preset": "assist",
    "components": ["openssh", "tailscale", "ssh-hardening", "firewall", "telemetry"],
    "profile": {
      "ssh": { "enabled": true, "port": 22, "publicKeys": ["ssh-ed25519 ..."], "passwordAuthentication": false, "adminAccessMode": "target-user-only" },
      "transport": { "mode": "tailnet", "install": true, "expectedTailnet": "tailnet.example", "authKey": "tskey-auth-..." },
      "exposure": { "mode": "tailnet", "firewallPolicy": "scoped-assist" }
    },
    "telemetry": {
      "logEndpoints": ["https://assist-hub.tailnet.example:8443/events"],
      "logEndpointAddresses": { "assist-hub.tailnet.example": "100.64.0.42" },
      "prejoinUploadToken": "<random-32-hex>"
    }
  }
  ```
- **加密算法**：
  - 控制端使用 `crypto/rand` 生成 32 字节（256-bit）密钥 `K`（或 16 字节 128-bit 高熵密钥 + HKDF-SHA256 派生出 32 字节 AES-256-GCM 密钥与 `AAD = "slp-ticket-v1:" + ticketId`，推荐使用 128-bit 随机种子经 HKDF 派生，既保证 128-bit 抗暴力强度，又让短码足够短方便复制粘贴）。
  - 使用 `AES-256-GCM` 加密 `TicketPayload`，随机 12 字节 `nonce`。
  - **短码格式**：
    - 当使用默认/显式 Hub URL 时：`SLP1.<ticketId>.<base32-no-pad-seed>`（约 36~44 字符，无易混淆字符）；
    - 自描述 URI 格式（推荐默认，对端无需手输 Hub 地址）：`slp://assist.example.com/t/<ticketId>#<base32-seed>`（`#` 后的密钥永远保留在本地，不进 HTTP 请求与反代访问日志）。
- **过期与清理**：
  - 默认 TTL 30 分钟（允许范围 `5m` ~ `24h`）；Hub 后台定时每分钟清理过期条目；Ticket 密文仅存受保护文件（`0600`）或纯内存（默认纯内存可选持久化，重启即失效更符合临时协助语义）。

---

### 3.2 控制端 Tailscale Auth Key 双模式 (`internal/tailscaleapi`)

同时支持用户指定的两种模式，统一通过 `KeyProvider` 接口抽象：

1. **模式 A：手动 / 本地配置注入 (`manual`)**
   - 来源优先级：`--auth-key-file <path>`（校验权限 0600，绝不通过命令行参数明文传 `--auth-key` 作为唯一途径，避免泄露进 shell history/ps；如支持 `--auth-key-stdin` 更安全） → 配置文件 `~/.config/ssh-launchpad/host.json`（0600）。
   - 适合临时快速启用，不依赖 Tailscale OAuth 配置。

2. **模式 B：Tailscale OAuth2 API 全自动签发 (`oauth`)**
   - 凭据来源：环境变量 `TAILSCALE_OAUTH_CLIENT_ID` / `TAILSCALE_OAUTH_CLIENT_SECRET` / `TAILSCALE_TAILNET`（天然兼容 `op run` 1Password 临时注入）或 `0600` 配置文件。
   - 流程：
     1. `POST https://api.tailscale.com/api/v2/oauth/token`（`grant_type=client_credentials`）换取短期 access token；
     2. `POST https://api.tailscale.com/api/v2/tailnet/{tailnet}/keys` 创建一次性 Auth Key：
        ```json
        {
          "capabilities": {
            "devices": {
              "create": {
                "reusable": false,
                "ephemeral": true,
                "preauthorized": true,
                "tags": ["tag:remote-assist"]
              }
            }
          },
          "expirySeconds": 1800,
          "description": "ssh-launchpad session <sessionId>"
        }
        ```
     3. 结束清理时（`ssh-launchpad host close --session <id> --delete-tailscale-device`）：
        - 查询设备列表匹配该 session 上报的 `tailnetIp` / `nodeId`，调用 `DELETE https://api.tailscale.com/api/v2/device/{deviceId}` 自动清理临时节点。
   - **安全要求**：OAuth token 与生成的 auth key 仅驻留内存，绝不写入日志、stdout（除非明确非敏感摘要）、或任何未加密文件。

---

### 3.3 声明式可选组件体系 (`internal/components`)

类似 Visual Studio Installer / Android Studio SDK Manager，将所有能力拆为显式可选组件，由嵌入式 `catalog.json` 声明版本、官方源、校验和与平台适用性：

| 组件 ID | 必选/可选 | 默认预设 (`assist`) | 说明 |
|---|---|---|---|
| `openssh` | 可选 | 开启 | 检测系统 OpenSSH Server/Client；缺失或二进制损坏时按平台自动安装/修复（Windows 支持 `msi-official` 锁定官方 MSI 或 `windows-capability`，优先在无网络/老系统/Capability 卡死时允许切换到锁定 MSI；macOS 复用系统自带；Linux 走系统包管理器） |
| `tailscale` | 可选 | 开启 | 安装官方锁定版 Tailscale 并入网（Windows: 锁定 MSI 或 winget；macOS: 锁定官方 `.pkg` 或 brew cask；Linux: 仅可信包源或离线包，禁止 curl-to-shell） |
| `ssh-hardening` | 可选 | 开启 | 写入带 session 注释标记的公钥、关闭密码与键盘交互认证、`sshd -t` & `sshd -T` 生效配置校验 |
| `firewall` | 可选 | 开启 | 按所选档位（`strict` / `scoped-assist` / `none`）配置与审计防火墙 |
| `telemetry` | 可选 | 开启 | 结构化 JSONL 实时事件、入网前内存/本地队列、入网后自动补传、结束上传完整脱敏日志与连接信息、失败自动导出桌面诊断 ZIP |
| `gui` | 独立分发包 | 独立下载 | Wails 桌面版，不捆绑进 CLI 二进制 |

#### 组件管理 CLI
```bash
ssh-launchpad components list [--platform windows/amd64] [--json]
ssh-launchpad components cache --components openssh,tailscale --platform windows/amd64 --dir ./offline-cache
```
- 被控端在 `join` 或 `apply` 时支持 `--offline-dir <dir>`：优先命中本地缓存并校验 SHA-256，缺失再按需从官方 HTTPS 源下载。
- Windows MSI 安装统一封装 **MSI 1618（另一安装正在进行）有界重试**（最多 3 次，指数退避）与 **1641/3010 重启提示码保留**。

---

### 3.4 跨平台权限边界与防火墙策略引擎

#### A. 防火墙三档策略（统一 `ExposureProfile.FirewallPolicy`）

| 策略值 | 行为契约 | 报告/Verify 语义 |
|---|---|---|
| `strict` | 默认值（兼容旧 `ssh-launchpad` 严格模式）。要求全配置文件启用且默认阻止入站；全量审计可到达 sshd 的放行规则；自动排除 Windows AppContainer Package SID (`^S-1-15-2-(?:\d+-)*\d+$`) 与非 sshd 应用规则；仅自动禁用明确旧 OpenSSH 宽规则；发现陌生宽规则直接阻断 Plan/Apply。 | Verify 通过时可声明 `firewallConfidence: "strict_scoped"`。 |
| `scoped-assist` | 临时协助预设默认档。本工具托管规则严格限定 `100.64.0.0/10`（或显式 CIDR）；仅处理常规已知 OpenSSH 规则，**保留陌生/第三方/GPO 规则不阻断主流程**；并行有界采集完整防火墙清单写入诊断报告。 | Verify 显式输出 `firewallConfidence: "scoped_rule_only_foreign_preserved"` 与明确警示，绝不假称全机仅对 Tailnet 开放。 |
| `none` | 不修改也不阻断于防火墙（适用于受管企业机、家用 NAT 后的 macOS 或用户自带防火墙方案）。仍强制执行 `ssh-hardening`（禁密码、仅公钥）。 | Verify 显式输出 `firewallConfidence: "unmanaged_by_request"`。 |

#### B. 必须清零的 2026-10-10 安全审计遗留项（F01–F05）
1. **F01（Windows sshd 真实服务绑定）**：
   - `probe` 与 `apply` / `verify` 必须读取 `Win32_Service` 中 `sshd` 服务的真实 `PathName`（解析可执行文件路径与 `-f <config>` 参数）；
   - 如果存在陌生二进制路径或自定义 `-f`，Plan 阶段默认阻断并报错，绝不出现“校验 A 配置、实际跑 B 服务”；
   - Verify 阶段核对 TCP 22（或自定义端口）监听套接字的 `OwningProcess` PID 与 `sshd` 服务主 PID 一致。
2. **F02（Windows 管理员公钥授权边界）**：
   - 新增 `SSHProfile.AdminAccessMode`：`target-user-only`（默认） / `administrators-shared`（需显式开启并在 Plan 警告中突出提示）。
   - 默认仅对当前目标用户授权；若目标用户属于 `Administrators` 且 Windows 默认 `Match Group administrators` 生效，优先通过明确记录与 `AllowUsers` / 独立 `Match User <targetUser>` 规则收窄范围，避免无条件向所有管理员账户开放登录；特别处理“标准用户发起、另一管理员通过 UAC 提权”的双身份场景（保留原始发起用户名，不误授提权管理员账户）。
3. **F03（真公钥结构校验）**：
   - CLI、Hub、Ticket 生成端、GUI、Profile Loader 全部统一使用 `golang.org/x/crypto/ssh.ParseAuthorizedKey` 校验（并拒绝弱算法/畸形 blob），替代一切正则或前缀判断。
4. **F04（完整 Revoke / 结束协助闭环）**：见 3.6 节。
5. **F05（主机指纹与非 ASCII 用户名交付）**：
   - Verify 与连接信息交付物（`connection.txt` + `connection.json`）必须读取目标机实际生效的 sshd 主机公钥并计算 SHA-256 指纹（`ssh-ed25519 SHA256:...` 等）；
   - 用户名包含任何非 ASCII 字符（如中文用户名 `示例用户`）时，**禁止输出不可用的 `ssh -l "<user>" <ip>` 单行命令**，必须输出可直接粘贴进控制端 `~/.ssh/config` 的 `Host` 配置段（标明 `IdentityFile` 占位符）。

#### C. 跨平台权限墙协议（`needs_human_action`）
新增稳定退出码 `ExitNeedsHumanAction = 10` 及标准报告结构：
```json
{
  "schemaVersion": 1,
  "stage": "apply",
  "success": false,
  "exitCode": 10,
  "reasonCode": "needs_human_action",
  "humanAction": {
    "code": "macos_remote_login_tcc",
    "platform": "macos",
    "title": "需要在系统设置中开启远程登录",
    "instruction": "macOS 限制终端自动开启远程登录。已为您打开「系统设置 → 通用 → 共享」，请手动打开「远程登录（Remote Login）」开关。",
    "autoOpenedTarget": "x-apple.systempreferences:com.apple.Sharing-Settings.extension",
    "pollCondition": "tcp_listen_127.0.0.1:22",
    "resumeCommand": "ssh-launchpad join --resume --session 20261128T101500Z-a1b2c3"
  }
}
```
覆盖的四种标准权限墙 code：
- `windows_uac_required`：未提权且 `--non-interactive` 时无法弹窗，提示人工授权或运行指定提权命令；交互/GUI 模式直接走 `internal/elevation` 单次 UAC。
- `macos_remote_login_tcc`：`systemsetup -setremotelogin on` 失败且 `127.0.0.1:22` 未监听 → 自动执行 `open "x-apple.systempreferences:com.apple.Sharing-Settings.extension"`；若带 `--wait-human <dur>` 则每 2 秒轮询端口，一旦监听立即继续后续 `sshd_config.d` 加固与 Verify。
- `macos_tailscale_vpn_approval`：Tailscale `up` 超时且检测到系统扩展未批准 → 提示点击弹窗“允许 / Allow”，支持 `--wait-human` 轮询直至 `BackendState == Running`。
- `unix_sudo_required`：Linux/macOS 在 `--non-interactive` 下 `sudo -n true` 失败 → 返回结构化指令由上层 Agent 请求用户执行提权命令。

#### D. macOS SSH 加固补齐（修复旧版 Mac 脚本漏洞）
- macOS 启用远程登录后，通过 drop-in 文件 `/etc/ssh/sshd_config.d/99-ssh-launchpad.conf`（严格检查 `/etc/ssh/sshd_config` 是否 `Include /etc/ssh/sshd_config.d/*`，备份原状态，写入后执行 `sshd -t` 验证，失败立即回滚删除该 drop-in）强制设置：
  ```text
  # Managed by ssh-launchpad (session <sessionId>)
  PasswordAuthentication no
  KbdInteractiveAuthentication no
  PubkeyAuthentication yes
  ```
- 写入 `$HOME/.ssh/authorized_keys` 时附加稳定注释标记 `# ssh-launchpad:<sessionId>`，确保 `revoke` 可精准删除。

---

### 3.5 双向 Agent 协议、CLI 命令族与 MCP Server

#### 完整 CLI 命令设计（向后兼容旧 `check/plan/apply/verify/rollback`）

| 命令 | 角色 | 核心职责 |
|---|---|---|
| `ssh-launchpad check/plan/apply/verify/rollback` | 原引擎兼容 | 100% 保持既有 CLI 契约、退出码 `0..9`、JSON v1 schema |
| `ssh-launchpad host create` | 控制端（你 / 你的 Agent） | 生成 `TicketPayload`（支持 `--auth-key-file` 或 `--ts-oauth`），本地加密并上传 Hub 私网，输出短码、各平台一行拉取命令、Dashboard URL |
| `ssh-launchpad host wait` | 控制端 | 阻塞/流式等待指定 `sessionId` 的实时进度与终态，完成后直接吐出 `connection.json`（Tailnet IP、用户名、主机指纹、`~/.ssh/config` 块） |
| `ssh-launchpad host verify` | 控制端 | 用本机指定私钥与收到的主机指纹（写入临时 `known_hosts`，绝不关闭 `StrictHostKeyChecking`）做一次真实非交互 SSH 连通探测（`exit 0`） |
| `ssh-launchpad host close` | 控制端 | 标记会话结束、可选撤销未用 Ticket、可选调用 Tailscale OAuth API 删除对端临时设备节点 |
| `ssh-launchpad join <ticket>` | 被控端（朋友 / 朋友 Agent） | 原子兑换并本地解密 Ticket → Probe → Plan → 按需下载缺失组件 → 单次提权 Apply → Verify → 上传脱敏日志与连接信息；支持 `--wait-human 5m`、`--offline-dir`、`--dry-run`、`--json` |
| `ssh-launchpad revoke` | 被控端 | 读取 `SessionManifest`，精准一键撤销本次接入（删标记公钥、删托管防火墙规则、恢复 drop-in/sshd 状态、可选 `tailscale logout`），幂等且保留审计记录 |
| `ssh-launchpad components list\|cache` | 通用 | 查看可选组件目录、预下载并校验离线组件包 |
| `ssh-launchpad mcp` | 双向 Agent | 启动纯 Go 标准库 stdio MCP server，把上述命令以结构化 Tool 形式暴露给任何 MCP 兼容 Agent |

#### 标准化 Agent Skill (`skills/remote-assist/SKILL.md`)
随仓库交付一份中英清晰、可直接安装到 Pi / Codex / Claude Code 的 Skill，定义两条标准 SOP：
1. **协助方（控制端 Agent）**：调用 `host create --json` → 把短码和对应平台一行命令给用户转发 → 后台 `host wait --json` → 收到 `ready` 后自动 `host verify` → 协助结束后执行 `host close --delete-tailscale-device`。
2. **被助方（客户端 Agent）**：检查环境（如未装 CLI 则按校验脚本拉取）→ `join <ticket> --json --wait-human 3m` → 若收到 `exitCode == 10 (needs_human_action)` 则用 `humanAction.instruction` 指导机主点击系统弹窗后自动续跑 → 结束时执行 `revoke --json`。

---

### 3.6 结束协助 / 一键撤销闭环 (`revoke`)

- **变更清单持久化**：每次 Apply 成功（或部分成功）后，在受保护状态目录（Windows `C:\ProgramData\SSHLaunchpad\manifests\<sessionId>.json`，Unix `/var/lib/ssh-launchpad/manifests/<sessionId>.json` 或 `~/.local/state/ssh-launchpad/manifests/`，权限 0600）写入带 SHA-256 自校验的 `SessionManifest`：
  - `sessionId`、`createdAt`、`platform`、`targetUser`
  - `addedPublicKeyMarkers`: `["# ssh-launchpad:<sessionId>"]` 及写入的文件路径列表
  - `managedFirewallRules`: 本次新建/修改的规则名及变更前状态
  - `sshdDropInPath`:（Linux/macOS）本次新建的 `99-ssh-launchpad.conf` 路径
  - `sshdPriorRunning` / `sshdPriorStartPolicy`: 变更前服务状态
  - `tailscaleJoinedBySession`: `bool`、`tailnet`、`installedBySession`: `bool`
- **撤销原则（不误伤用户后续改动）**：
  1. 仅删除含 `# ssh-launchpad:<sessionId>` 精确标记的 `authorized_keys` 行，不粗暴覆盖整个文件；
  2. 仅删除/恢复 `managedFirewallRules` 里记录的规则；
  3. 删除本次生成的 `sshd_config.d/99-ssh-launchpad.conf`（Windows 恢复托管配置块或保留既有有效配置），若 `sshdPriorRunning == false` 则停止并恢复原启动方式（macOS 通过引导或 `launchctl` 关闭远程登录）；
  4. 若 `tailscaleJoinedBySession == true` 且带 `--logout-tailscale`（默认 `true`），执行 `tailscale logout`（默认不强行卸载软件，除非显式传 `--uninstall-tailscale`）；
  5. 撤销过程同样写入日志并支持幂等重复执行；最后通知 Hub 记录 `revoked` 事件（在 logout 前发送）。

---

## 4. 分阶段开发计划（Milestones & Codex 施工单）

> **执行方式**：请 Codex **严格按 M0 → M6 顺序逐个 Milestone 完成**。每个 Milestone 结束必须跑完对应验证命令并保证全绿，再进入下一个 Milestone；代码阶段（M0–M5）每个 Milestone 单独形成干净提交（或 PR），M6 在 M0–M5 全绿后执行受控的 `assist-hub` 线上升级与联调验证。

### Milestone 0 · 仓库初始化与基线确认
- **工作目录**：克隆 `Shallow-dusty/ssh-launchpad` 到本地工作目录（如 `~/work/24.SSH-Launchpad` 或用户指定路径），同时以只读方式引用 `~/work/19.Remote-Onboarder` 迁入代码。
- **任务**：
  1. 核对 `ssh-launchpad` 当前 `main` HEAD 基线，运行 `node scripts/check.mjs quick` 确认初始环境全绿；
  2. 将本任务书放入主仓 `docs/UNIFIED_DEVELOPMENT_HANDBOOK.md` 并更新 `docs/README.md` 索引；
  3. 制定 `VERSION` 规划（例如进入 `1.0.0-alpha.1` 或保持 `0.3.0-dev` 至 M5 统一发布 `v1.0.0`）。
- **验收标准**：基线 `node scripts/check.mjs quick` 全绿；无未跟踪脏文件。

### Milestone 1 · 核心引擎合并与安全债清零（F01–F05 + 防火墙三档 + macOS 加固）
- **改动文件**：
  - `internal/launchpad/types.go`、`profile.go`、`probe.go`、`ssh_probe.go`、`firewall_probe.go`、`firewall_probe_unix.go`、`planner.go`、`config_actions.go`、`firewall_actions.go`、`install_actions.go`、`service_actions.go`、`executor.go`
  - 对应 `*_test.go` 与 `scripts/internal/bridge-types`
- **任务**：
  1. **防火墙三档策略**：在 `ExposureProfile` 新增 `FirewallPolicy`（`strict` | `scoped-assist` | `none`，默认 `strict` 保证向后兼容）；移植 `remote-onboarder` 的 Windows AppContainer Package SID 精确排除与 `scoped-assist` 保留陌生规则 + 并行诊断采集逻辑。
  2. **修复 F01**：Windows `ssh_probe.go` 始终读取 `Win32_Service.PathName` 与 `-f` 参数；`planner.go` 阻断未知服务路径/自定义配置；`verify` 核对监听进程 PID 属于实际 `sshd` 服务。
  3. **修复 F02**：新增 `SSHProfile.AdminAccessMode`（`target-user-only` 默认 | `administrators-shared`），补标准用户发起 + 管理员 UAC 提权用例。
  4. **修复 F03**：确认全路径使用 `ssh.ParseAuthorizedKey` 并拒绝弱/畸形公钥（补充畸形 Ed25519 blob 回归测试）。
  5. **修复 F05**：`Verify` 与结果报告输出实际 sshd 主机公钥 SHA-256 指纹；新增统一连接信息格式化器 `FormatConnectionInfo`，对含非 ASCII 字符的用户名输出 `~/.ssh/config` Host 段，ASCII 用户名保留单行命令（补中文用户名单测）。
  6. **macOS 加固与 Windows MSI 1618 重试**：macOS 适配器支持 `/etc/ssh/sshd_config.d/99-ssh-launchpad.conf`（校验 `sshd -t` + 回滚）；Windows MSI 安装增加 1618 有界 3 次重试与 1641/3010 识别。
- **验收标准**：
  - `node scripts/check.mjs full` 全绿；
  - 新增 F01/F02/F03/F05、三档防火墙、中文用户名、macOS drop-in 生成与 ShellCheck 单测全部通过。

### Milestone 2 · 双面 Hub 服务端、E2E 加密 Ticket 与 Telemetry 上传
- **改动文件**：
  - 新建 `internal/hub/`（迁移并重构 `remote-onboarder/log-receiver/` 的 `main.go`、`artifacts.go`、`dashboard.html` 及测试，新增 `tickets.go`、`tickets_test.go`、`ratelimit.go`）
  - 新建 `cmd/ssh-launchpad-hub/main.go` 与 `deploy/hub/`（`Dockerfile`、`docker-compose.yml`、`systemd` 与 Caddy 窄路径反代配置样例）
  - 新建 `internal/ticket/`（`crypto.go`、`client.go`、`format.go`、`ticket_test.go`）
  - 新建 `internal/telemetry/`（事件上报、本地队列、入网后补传、自定义 dialer 实现等同 `curl --resolve` 的私网 IP 映射且**保持完整 HTTPS 域名证书校验**、完整脱敏制品 PUT + SHA-256 回执核对、桌面诊断反馈 ZIP 导出）
  - 更新 `scripts/check.mjs` 将 `internal/hub`、`cmd/ssh-launchpad-hub`、`internal/ticket`、`internal/telemetry` 纳入 `go`、`race`、`security` 门禁
- **任务**：
  1. 实现双面监听（`--private-listen` 与 `--public-listen`），严格测试公网面无法访问 `/sessions`、`/events`、`/artifacts`、Dashboard；
  2. 实现 `POST /t/{id}/redeem` 原子单次消费 + TTL 过期 + IP 限流 + `POST /t/{id}/prejoin-error`；
  3. 实现 `AES-256-GCM + HKDF-SHA256` Ticket 加解密与 `slp://` / `SLP1.` 两种短码编解码（严格单测防篡改、错密钥、过期、重放）；
  4. 实现 `internal/telemetry` 并接入 `Engine` 事件流（支持 `logEndpointAddresses` 映射而不改系统 DNS）。
- **验收标准**：
  - `go test -p 1 -race ./...` 全绿；
  - Docker 容器构建 + 双面路由冒烟测试（私网建 Ticket → 公网 redeem 一次成功、二次返回 410 → 私网传 event 与 artifact 并校对 SHA-256）通过；
  - `govulncheck`、`staticcheck`、`gosec` 无高危告警。

### Milestone 3 · 声明式可选组件体系 & 跨平台权限墙协议
- **改动文件**：
  - 新建 `internal/components/`（`catalog.go`、`catalog.json`、`downloader.go`、`cache.go`、`components_test.go`）
  - 更新 `internal/launchpad/types.go`、`report.go`、`install_actions.go`、`executor.go`、`internal/elevation/`
  - 更新 `cmd/ssh-launchpad/`（新增 `components` 子命令与 `--wait-human`、`ExitNeedsHumanAction = 10`）
- **任务**：
  1. 落地声明式组件清单 `catalog.json`：锁定 Windows Win32-OpenSSH MSI、Windows Tailscale MSI、macOS Tailscale `.pkg` 的官方 HTTPS URL、SHA-256 与 Windows 发布者约束；
  2. 实现按需下载与离线缓存（`components list`、`components cache`、`--offline-dir`），复用 `DownloadVerified` 强化校验，下载进度透出到统一 Event 流；
  3. 落地 `needs_human_action` 结构化状态与 `ExitNeedsHumanAction = 10`，重点实现：
     - macOS `systemsetup` 失败时自动 `open "x-apple.systempreferences:com.apple.Sharing-Settings.extension"` + `--wait-human` 轮询 `:22`；
     - macOS Tailscale VPN 授权等待；
     - Windows 非交互 UAC 明确返回 `windows_uac_required`；
     - Linux/macOS 无免密 sudo 返回 `unix_sudo_required`。
- **验收标准**：
  - 组件目录 Schema 校验、哈希篡改拒绝、离线缓存命中、4 种 `needs_human_action` 场景单测全部通过；
  - `node scripts/check.mjs full` 全绿。

### Milestone 4 · 双向 Agent 工作流、Tailscale 双模式、Revoke 闭环与 MCP/Skill
- **改动文件**：
  - 新建 `internal/tailscaleapi/`（`oauth.go`、`manual.go`、`devices.go`、`tailscaleapi_test.go`）
  - 新建 `internal/launchpad/manifest.go`、`revoke.go`、`revoke_test.go`
  - 更新 `cmd/ssh-launchpad/`（新增 `host create|wait|verify|close`、`join`、`revoke`、`mcp`）
  - 新建 `internal/mcp/`（纯 Go 标准库 stdio JSON-RPC 2.0 MCP server + 单测）
  - 新建 `skills/remote-assist/SKILL.md`、`docs/agent-contract.md`、`docs/ticket-protocol.md`
- **任务**：
  1. 实现 Tailscale Auth Key 双模式（手动/本地 0600 配置 + OAuth2 API 全自动签发短期一次性 ephemeral key + `host close` 删设备节点），全部用 `httptest.Server` 写完备单测；
  2. 实现 `host create / wait / verify / close` 与 `join <ticket>` 端到端闭环（全流程通过本地内存双面 Hub + Mock Runner 跑通自动化集成测试）；
  3. 实现 `SessionManifest` 落盘与 `revoke` 精准撤销（公钥标记行移除、托管防火墙规则清理、drop-in 清理、服务恢复、可选 `tailscale logout`），含幂等重复撤销测试与“用户后续添加的其他公钥不被误删”保护测试；
  4. 实现薄层 `ssh-launchpad mcp` 并编写 `skills/remote-assist/SKILL.md`。
- **验收标准**：
  - 端到端集成测试（Mock Host `create` → Mock Client `join` → Mock Hub 回收连接信息与日志 → Host `wait` 解析出中文用户 `~/.ssh/config` 与指纹 → Client `revoke` 清理干净 → Host `close` 调 Mock Tailscale API 删节点）全绿；
  - `node scripts/check.mjs release` 全绿。

### Milestone 5 · Wails GUI 适配、公开拉取脚本与多平台 Release / 包管理器分发
- **改动文件**：
  - 根 `app*.go` + `scripts/internal/bridge-types` + `frontend/src/` + `frontend/tests/`
  - 新建 `scripts/install.ps1`、`scripts/install.sh`（严格校验 GitHub Release `SHA256SUMS` 后才执行二进制）
  - 新建 `packaging/homebrew/ssh-launchpad.rb.tmpl`、`packaging/scoop/ssh-launchpad.json.tmpl`
  - 更新 `.github/workflows/ci.yml` 与 `.github/workflows/release.yml`
  - 更新 `README.md`、`STATUS.md`、`CHANGELOG.md`、`docs/hub-deployment.md`
- **任务**：
  1. **Wails GUI 升级**：
     - 保持 Vanilla TS 架构与 `bridge-types` 生成契约；
     - 默认首页提供“**我有接入码（一键协助）**”与“**自定义配置（高级向导）**”双入口；
     - 在配置页与接入码确认页提供类 VS Installer 的**组件勾选卡片**（OpenSSH / Tailscale / SSH 加固 / 防火墙档位 / 云日志）以及完成后的**“结束协助并撤销”**按钮；
     - 补齐 Playwright 浏览器端到端测试用例。
  2. **公开拉取脚本**：
     - `scripts/install.ps1` 与 `scripts/install.sh` 从 GitHub Releases 下载对应 OS/Arch 压缩包与 `SHA256SUMS`，强制核对校验和后解压运行，支持透传 `join <ticket>` 等参数；通过 ShellCheck 与 Pester 测试。
  3. **Release 流水线升级**：
     - 自动产出：6 平台 CLI 单二进制压缩包 + Windows Wails 安装器 + `ssh-launchpad-hub` Linux amd64/arm64 静态二进制与容器镜像 + `install.ps1`/`install.sh` + `SHA256SUMS` + Homebrew Formula / Scoop Manifest；
     - 编写清晰的 `docs/hub-deployment.md`（覆盖 `assist-hub` 现有 Caddy 443 `/t/*` 窄路径反代 + Tailnet 8443 升级与回滚步骤）。
- **验收标准**：
  - `node scripts/check.mjs release` 在 Linux/macOS/Windows CI 全绿；
  - gitleaks 密钥扫描全绿；
  - 文档链接检查 `docs` 组全绿。

### Milestone 6 · `assist-hub` 线上双面 Hub 部署、联调与收尾
- **前置硬门禁**：必须先完成 M0–M5 且 `node scripts/check.mjs release` 与全部单元测试/集成测试全绿；**严禁在代码未过门禁前碰线上服务器**。
- **目标主机**：`assist-hub`（Tailnet IP `100.64.0.42`，域名 `assist-hub.tailnet.example`）。
- **施工步骤（必须按顺序执行，严禁跳过备份与校验）**：
  1. **只读摸底**：
     - 检查现有 `/etc/systemd/system/remote-onboarder-logs.service`、`tailscale serve status`、`caddy` 配置路径（如 `/etc/caddy/Caddyfile`）及已有 443 站点列表，记录各现有站点基线健康状态；
     - 确认公网 `/t/*` 挂载的域名（优先复用现有公网 HTTPS 域名的 `/t/*` 窄路径或已解析专用子域；若存在多个候选域名且无法唯一判定，停下来向用户确认域名后再改 Caddyfile）。
  2. **改前强制备份（保证一键回滚）**：
     - 在 `assist-hub` 本地备份目录（如 `/var/backups/ssh-launchpad-hub-<timestamp>/`）完整备份现有 `Caddyfile`、`remote-onboarder-logs.service`、旧二进制 `/opt/remote-onboarder/log-receiver`；
     - **严禁删除**现有 `/var/lib/remote-onboarder-logs` 历史数据目录。
  3. **构建并部署双面 Hub**：
     - 交叉编译静态 Linux amd64 二进制 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" ./cmd/ssh-launchpad-hub`；
     - 上传到 `/opt/ssh-launchpad-hub/ssh-launchpad-hub`（`0755`），部署 `ssh-launchpad-hub.service`（`DynamicUser` / `StateDirectory`，`--private-listen 127.0.0.1:18765`，`--public-listen 127.0.0.1:18766`，数据目录承接或只读保留旧日志）；
     - 停止旧 `remote-onboarder-logs.service` 并启动 `ssh-launchpad-hub.service`，确认 `tailscale serve --https=8443` 正常代理 `http://127.0.0.1:18765`；
     - 在 Caddyfile 中**仅新增 `/t/*` 窄路径反向代理**到 `127.0.0.1:18766`（不触碰任何既有站点路由），必须先执行 `caddy validate` 通过后再 `systemctl reload caddy`。
  4. **线上实测验收（全程合成数据，不改动任何真实设备 SSH/Tailnet）**：
     - 私网健康检查：`GET https://assist-hub.tailnet.example:8443/healthz` 返回 `200`；
     - 端到端 Ticket 实测：用新编译的本机 `ssh-launchpad host create`（合成 auth key，不入网）向私网创建加密 Ticket → 从公网调用 `POST https://<公网域名>/t/<id>/redeem` 第 1 次返回 `200` 且本机可解密还原，第 2 次必须返回 `410 Gone`；
     - 公网隔离实测：访问 `https://<公网域名>/sessions`、`/events`、`/artifacts/...` 不得暴露任何 Hub 私网接口；
     - 私网事件与制品实测：`POST /events` + `PUT /artifacts/smoke-<ts>/setup.log` + `GET` 回读 SHA-256 一致；
     - 回归检查：`assist-hub` 上原有的 Caddy 443 站点全部响应正常。
  5. **失败自动回滚策略**：
     - 步骤 3 或步骤 4 任一项失败，立即恢复备份的 `Caddyfile` 并 `systemctl reload caddy`，停用 `ssh-launchpad-hub.service` 并恢复启动原 `remote-onboarder-logs.service`，向用户汇报完整错误与回滚结果。
  6. **本地控制端衔接与旧仓收尾**：
     - 在本机配置好控制端连接信息（不提交进仓库，文件权限 `0600`），同时验证**手动 auth key** 与 **Tailscale OAuth2**（如用户提供凭据）两种模式；
     - 输出清晰的线上部署摘要（落盘到 `build/cloud/DEPLOYMENT.md`，gitignore 忽略不入库）；
     - 待用户确认后，为 `Shallow-dusty/remote-onboarder` 补上迁移公告并归档。

---

## 5. 关键契约速查（Codex 实现校验清单）

### 5.1 进程退出码总表（稳定契约，严禁破坏向后兼容）

| Exit Code | 常量 | `reasonCode` | 含义 |
|---:|---|---|---|
| `0` | `ExitOK` | `""` | 成功 |
| `2` | `ExitInvalidProfile` | `invalid_profile` | 参数、Profile、Ticket 格式/解密无效或已过期/已消费 |
| `3` | `ExitVerificationFailed` | `verification_failed` | Verify 失败或 Plan 存在 Blocker |
| `4` | `ExitNeedsElevation` | `elevation_required` | 需要管理员权限（纯权限缺失） |
| `5` | `ExitConfirmationRequired` | `confirmation_required` / `plan_changed` / `mutation_busy` | 缺少确认、Plan 过期漂移、或锁冲突 |
| `6` | `ExitSelfCutBlocked` | `self_cut_blocked` | 存在自断连接风险被保护阻断 |
| `7` | `ExitPartialFailure` | `execution_failed` / `rollback_failed` / `revoke_failed` | 执行/回滚/撤销部分失败 |
| `8` | `ExitDownloadFailure` | `download_failed` | 组件下载、哈希或签名校验失败 |
| `9` | `ExitUnsupported` | `unsupported` | 不支持的平台、策略或手动步骤 |
| `10` | `ExitNeedsHumanAction` | `needs_human_action` | 触发系统权限墙（macOS TCC/VPN、UAC 等），见 `humanAction` 字段 |

### 5.2 安全不变量检查表（每个 PR 自检）
- [ ] Ticket 明文密钥（seed）只出现在 `#fragment` 或本地内存，从未出现在 Hub HTTP 路径、Query 参数、反代日志或持久化明文文件中。
- [ ] 公网 Hub 端口除 `POST /t/{id}/redeem` 与带 token 的 `POST /t/{id}/prejoin-error` 外，不响应任何会话列表、日志流或制品下载请求。
- [ ] `authKey` 与 Tailscale OAuth `client_secret` 永不进入 Plan、Journal、Manifest、Event 流、反馈 ZIP 或任何错误消息（经过 `redact` 过滤）。
- [ ] `scoped-assist` 与 `none` 档位绝不在报告中谎称“整机仅对 Tailnet 开放”。
- [ ] 非 ASCII 用户名绝不输出 `ssh -l "<user>"` 单行命令，统一输出 `~/.ssh/config` Host 段。
- [ ] `revoke` 只移除带 `# ssh-launchpad:<sessionId>` 标记的行与本会话托管规则，不覆盖用户其他公钥与防火墙规则。
- [ ] 所有下载组件均校验 HTTPS + SHA-256（Windows MSI 另检官方发布者签名）；零 `curl | sh`。

---

## 6. 交付与交接说明（给操作者 / 运维）

完成 M0–M6 并打 `v1.0.0` Release 后，整套系统即进入“随时零摩擦”状态：
1. **`assist-hub` 双面 Hub 已就绪**（M6 产出）：私网 `127.0.0.1:18765` 挂现有 `tailscale serve --https=8443`；公网 `127.0.0.1:18766` 仅通过 Caddy 443 `/t/*` 窄路径暴露阅后即焚密文 Ticket。
2. **本机控制端双模式任选**：
   - 手动模式：在 `~/.config/ssh-launchpad/host.json`（0600）填入 Hub 地址、公钥路径与（按需）auth key；
   - 全自动模式：在 Tailscale 后台建一个仅具 `devices:core`（写）与 `auth_keys` 权限、绑定 `tag:remote-assist` 的 OAuth Client，通过 1Password `op run` 或 0600 配置注入。
3. **旧仓归档**：确认实战跑通一次 Windows + 一次 macOS 后，给 `Shallow-dusty/remote-onboarder` 写迁移说明并归档，同时在 Tailscale 控制台清理历史僵尸设备。
