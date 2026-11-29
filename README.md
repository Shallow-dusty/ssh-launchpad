# SSH Launchpad

SSH Launchpad 是跨平台 SSH 远程协助与接入工具，把**一次性端到端加密接入码**、**可选组件按需安装**、**桌面中文向导（Studio）**、**Agent 友好 CLI / MCP** 和**自建双面 Hub** 统一在一个公开无密钥的代码仓里。被协助者先核对并同意变更，协助结束后可一键精准撤销本次接入。

> 当前已发布版本：[**v1.0.0**](https://github.com/Shallow-dusty/ssh-launchpad/releases/tag/v1.0.0)（2026-11-29）。验证基线与边界见 [STATUS](STATUS.md)。
>
> 接手开发先看 [当前状态](STATUS.md)、[路线图](ROADMAP.md) 和 [开发与构建](docs/development.md)；完整文档目录见 [docs/README.md](docs/README.md)。

## 一分钟快速开始

### 场景 A：临时远程协助（一次性接入码，推荐）

1. **协助方（控制端）** 生成一次性加密接入码（支持手动 auth key 或 Tailscale OAuth 自动签发）：
   ```bash
   # 手动 key（经 stdin 传入，不落历史）
   ssh-launchpad host create --public-key-file ~/.ssh/id_ed25519.pub --auth-key-stdin --json

   # 或 Tailscale OAuth 全自动签发短期一次性 ephemeral key
   ssh-launchpad host create --public-key-file ~/.ssh/id_ed25519.pub --ts-oauth --json

   # 等待对方完成并取回连接信息与主机指纹
   ssh-launchpad host wait --session <SESSION_ID> --json
   ```
2. **被协助方（目标机）** 无需预装开发环境，也无需接收含密钥的定制压缩包：
   - **Windows 桌面（推荐小白）**：从 [最新 Release](https://github.com/Shallow-dusty/ssh-launchpad/releases/latest) 下载 `SSH-Launchpad_*_Windows_x64_Installer_UNSIGNED.exe` → 打开后点「我有接入码（一键协助）」→ 粘贴接入码，核对组件、防火墙档位和日志地址后确认执行。
   - **Windows PowerShell（校验后运行 CLI）**：从 Release 下载 `install.ps1` 后运行：
     ```powershell
     powershell -NoProfile -File .\install.ps1 join --ticket-stdin --yes
     ```
   - **macOS / Linux（校验后运行 CLI）**：从 Release 下载 `install.sh` 后运行：
     ```bash
     sh ./install.sh join --ticket-stdin --yes --wait-human 3m
     ```
     `install.sh` / `install.ps1` 会先下载平台压缩包并核对 `SHA256SUMS`，通过后才解压运行 CLI，所有参数原样透传。
3. **协助结束后一键撤销**：
   - 桌面点「结束协助并撤销」，或目标机运行：
     ```bash
     ssh-launchpad revoke --session <SESSION_ID> --yes
     ```
   - 协助方关闭会话（OAuth 模式下可选同时删除临时 Tailscale 节点）：
     ```bash
     ssh-launchpad host close --session <SESSION_ID> [--delete-tailscale-device]
     ```

控制端、目标端 `--json` 契约、权限墙退出码 `10`（`needs_human_action`）和 stdio MCP 见 [Agent 契约](docs/agent-contract.md)；双面 Hub 部署见 [Hub 部署手册](docs/hub-deployment.md)；Agent 技能包位于 [skills/remote-assist/SKILL.md](skills/remote-assist/SKILL.md)。

### 场景 B：自助配置本机（桌面安装器 / Portable / 装机卡）

1. **Windows 桌面**：从 [最新 Release](https://github.com/Shallow-dusty/ssh-launchpad/releases/latest) 下载 `SSH-Launchpad_*_Windows_x64_Installer_UNSIGNED.exe`，按「检查 → 准备安装 → 完成」三步向导执行。普通用户即可启动，仅实际修改系统时请求 Windows UAC。
2. **无桌面 / 跨平台 Portable**：下载对应平台的 `SSH-Launchpad_*_Portable.{zip,tar.gz}`，完整解压后运行：
   - Windows：双击 `开始使用 SSH Launchpad.cmd`（或 `Start SSH Launchpad.cmd`）
   - macOS：优先按[校验后从终端启动](docs/offline-help.zh-CN.md#macos从终端启动-portable)操作（包内也有「离线帮助-中文.md」）。若 Gatekeeper 拒绝双击 `.command`，不要关闭保护。手写配置请从 [macOS 示例](profiles/macos-example.yaml)开始。
   - Linux / WSL：运行 `ssh-launchpad`（桌面环境提供 `ssh-launchpad.desktop`）
3. **包管理器清单**：Release 资产同时发布经校验和生成的 Homebrew Formula (`ssh-launchpad.rb`) 与 Scoop Manifest (`ssh-launchpad.json`)。

> 当前 Windows 安装器未代码签名，macOS 产物未公证。请只从本仓库 Release 下载并核对 `SHA256SUMS`（同 `checksums.txt`），不要把关闭 SmartScreen 或安全软件当作常规做法。

## 先分清两台电脑与装机卡

- **被连接电脑**：运行向导或 `join`、等待被连接的电脑，**只需要控制电脑的 `.pub` 公钥**。
- **控制电脑**：发起 SSH 连接的电脑，**私钥永远留在控制电脑**，不会上传，也不能写进 profile 或装机卡。
- **首次连接必核对主机指纹**：本机 Verify 通过只代表本地状态达标，控制端可用 `host verify` 或对照输出的 SHA-256 指纹完成真实公钥认证；非 ASCII 用户名（如中文用户名）会自动输出 `~/.ssh/config` Host 段而非不可用的 `ssh -l` 单行命令。
- **装机卡（`.sshlaunchpad-card`）**：适合自建多台机器。可在高级选项中导出包含公钥、SSH 端口、暴露模式及可选 Tailscale 授权码的装机卡文件并在目标机导入（不含 SSH 私钥；若含授权码，应按个人凭据私下传递）。

## 可选组件与离线缓存

主程序不默认捆绑重型第三方安装包。`openssh`、`tailscale`、`ssh-hardening`、`firewall`、`telemetry` 和 `gui` 全部按需选择与验证（详情见 [可选组件与离线缓存](docs/components.md)）：

```bash
ssh-launchpad components list --platform windows/amd64 --json
ssh-launchpad components cache --components openssh,tailscale --platform windows/amd64 --dir ./offline-cache
ssh-launchpad apply --profile profile.yaml --offline-dir ./offline-cache --yes --plan-digest <DIGEST>
```

此外，仓库仍保留早期 [`new-offline-pack`](docs/offline-pack.md) 工具用于带许可声明的本地依赖打包。

## 安全默认值

- **只读与最小权限**：`check`、`plan`、`components list` 严格只读；`verify` 永不提权；Windows UAC 经单次完整性校验请求文件传递，执行前消费即删。
- **公钥认证优先**：默认关闭密码和键盘交互认证；Windows 默认 `adminAccessMode: target-user-only`，不无条件写入共用管理员密钥文件；macOS 通过可回滚的 `/etc/ssh/sshd_config.d/99-ssh-launchpad.conf` 仅公钥加固。
- **三档防火墙策略**：
  - `strict`（默认）：要求全配置启用且默认阻断入站，审计全部可到达 `sshd` 的放行规则，遇到陌生宽规则阻断 Apply；
  - `scoped-assist`（协助默认）：新增规则严格限定 `100.64.0.0/10`（或显式 CIDR），保留陌生/第三方规则并在报告中如实标明仅验证了托管规则；
  - `none`：不改动防火墙，仅执行 SSH 仅公钥加固。
- **防自断与可恢复**：修改当前唯一 SSH/Tailscale 通道默认阻止；写入变更前记录写前日志（journal）与会话清单（manifest），支持 `rollback` 恢复可逆改动和 `revoke` 精准撤销本会话接入。
- **零信任下载与中继**：所有远程下载强制 HTTPS + SHA-256（Windows MSI 另检 Authenticode 与官方发布者，macOS PKG 检公证与开发者签名）；公网 Hub 仅开放阅后即焚加密 Ticket，解密密钥留在 `#fragment`/本地内存，绝不上送服务端。

## CLI 自动化与机器契约

无参数运行会进入交互向导；重定向、CI 或 `--non-interactive` 绝不阻塞等待输入；`--lang auto|zh-CN|en` 或 `SSH_LAUNCHPAD_LANG` 控制界面语言，而 JSON 字段与退出码（`0..10`）始终保持稳定英文。

```bash
ssh-launchpad check --output check.json
ssh-launchpad plan --profile profiles/example.yaml --output plan.json
# 审阅 plan.json 后传入精确的 plan.digest；状态漂移会拒绝执行
ssh-launchpad apply --profile profiles/example.yaml --yes --plan-digest <PLAN_DIGEST>
ssh-launchpad verify --profile profiles/example.yaml --output verify.json
```

## English summary

Download the latest release (`v1.0.0`) from [GitHub Releases](https://github.com/Shallow-dusty/ssh-launchpad/releases/latest). Use the Windows Studio installer (`SSH-Launchpad_*_Windows_x64_Installer_UNSIGNED.exe`), a cross-platform portable bundle, or the checksum-verifying `install.sh` / `install.ps1` launchers.

On macOS, use the [checksum-verified Terminal instructions](docs/offline-help.en.md#macos-portable-from-terminal) and the [macOS example profile](profiles/macos-example.yaml), not the generic port-2222 profile.

For assisted sessions, the controller mints a one-use, end-to-end encrypted access code (`ssh-launchpad host create --json`), the target reviews and approves components before applying (`join` or Studio's access-code mode), and either side closes cleanly with `revoke` and `host close`. See [Agent CLI and MCP contract](docs/agent-contract.md) and [Hub deployment](docs/hub-deployment.md).

## 来源项目

- [Remote-Onboarder](https://github.com/Shallow-dusty/remote-onboarder)（已归档）是统一版的来源项目，其双面云日志与实战修复已全部合入本仓 `v1.0.0`。新协助会话统一使用一次性接入码与按需下载，不再分发内嵌凭据的定制安装包。

## 文档索引

- **状态与规划**：[当前状态](STATUS.md) · [路线图](ROADMAP.md) · [版本变更](CHANGELOG.md) · [完整文档导航](docs/README.md)
- **使用与协议**：[Agent / CLI / MCP 契约](docs/agent-contract.md) · [可选组件与离线缓存](docs/components.md) · [Ticket 加密协议](docs/ticket-protocol.md) · [Hub 部署手册](docs/hub-deployment.md) · [故障排查与恢复](docs/troubleshooting.md)
- **架构与安全**：[架构与执行合同](docs/architecture.md) · [平台支持与边界](docs/platform-support.md) · [网络与下载策略](docs/network-download-strategy.md) · [威胁模型](docs/threat-model.md) · [安全策略](SECURITY.md)
- **开发与证据**：[开发与构建](docs/development.md) · [发布清单](docs/release-verification.md) · [v1.0.0 发布记录](docs/records/unified-v1-release-2026-11-29.md)

MIT License.
