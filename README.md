# SSH Launchpad

SSH Launchpad 把一次性接入码、桌面向导、跨平台 CLI 和自建 Hub 合在一起。被协助者先核对并同意变更，协助结束后可撤销本次接入。

> 当前源码为 Unified v1.0 候选；可下载版本以 GitHub Releases 为准。验证范围见 [STATUS](STATUS.md)。
>
> 接手开发先看 [当前状态](STATUS.md)、[下一步](ROADMAP.md) 和[目录与开发说明](docs/development.md)。现行交互记录见[前端优化](docs/records/ui-refinement-2026-09.md)，早期截图已[归档](docs/90.Archive/01.2026-08-audits/ARCHIVE_NOTE.md)。

## Windows：下载后只做三步

1. 在 [最新 Release](https://github.com/Shallow-dusty/ssh-launchpad/releases/latest) 下载
   `SSH-Launchpad_*_Windows_x64_Installer_UNSIGNED.exe`（推荐）。
2. 双击安装并打开，在需要被连接的电脑上选择“开始”。
3. 按“检查 → 准备安装 → 完成”完成向导；只有确认安装内容后才会请求 Windows 权限。

普通用户直接启动即可；真正安装系统组件时才会出现 Windows UAC 权限确认。取消确认不会继续执行。

> 当前安装器没有代码签名。请只从本仓库 Release 下载并核对 SHA-256；不要把关闭 SmartScreen
> 或安全软件当作常规解决办法。

没有桌面、需要修复或想传到另一台电脑时，下载
`SSH-Launchpad_*_Windows_x64_Portable.zip`，完整解压后双击
`开始使用 SSH Launchpad.cmd`。它已包含独立 exe、中文/英文双击入口、示例配置、
双语离线帮助和包内校验清单，不需要 Go、Node、Wails 或 PowerShell 项目环境。

## 使用接入码

- **协助者**：在控制端运行 `ssh-launchpad host create --json`，把一次性接入码只交给目标机使用者。
- **被协助者**：桌面首页选择「我有接入码（一键协助）」，查看组件、防火墙档位和私网日志地址，确认后再执行。CLI 可从标准输入读取接入码。
- **结束协助**：目标机点「结束协助并撤销」，或执行 `ssh-launchpad revoke --session SESSION_ID --yes`；之后协助者关闭会话。

控制端、目标端命令和 MCP 见 [Agent 契约](docs/agent-contract.md)；双面 Hub 见 [部署手册](docs/hub-deployment.md)。

## 先分清两台电脑

- **被连接电脑**：正在运行向导、等待别人连接的电脑。
- **控制电脑**：你坐在旁边，用来发起连接的另一台电脑。
- 被连接电脑只需要控制电脑的 `.pub` **公钥**。
- **私钥永远留在控制电脑**，不会上传，也不能写进 profile。

向导会检测现有公钥、允许安全生成或导入公钥/配对文件，并在最后给出可复制的连接命令。第一次连接必须核对主机指纹；本机显示绿色不等于跨设备认证已经成功。

## 装机卡

在高级选项中创建“装机卡”，可以把以下内容导出为一个
`.sshlaunchpad-card` 文件，再发送到新的被连接电脑直接导入：

- 装机卡名称、控制电脑名称和备注；
- 一个或多个控制电脑 SSH 公钥以及 SSH 端口；
- Tailnet / LAN 模式、是否安装 Tailscale；
- 可选的 Tailscale 一次性或短期授权码。

装机卡不包含 SSH 私钥。Tailscale 授权码在界面中默认遮挡，也不会进入可查看的计划、
执行日志或支持报告；装机卡文件本身包含该授权码，因此应像普通个人凭据文件一样只发给
你准备控制的设备。导入后应用先执行只读 Check，再显示将要安装和开放的内容，仍需手动
通过 Windows UAC 才会修改系统。

## 安全默认值

- 默认只允许 Tailscale 私有网络设备访问；Tailscale 是推荐项，不是 SSH 的硬依赖。
- Check 和 Plan 只读；Verify 不提权。GUI 的“准备安装”也只展示已审阅的内容。
- Apply 会逐项说明“安装什么、打开哪个端口、谁能连接”后再确认。
- 如果操作可能切断当前唯一 SSH/Tailscale 连接，默认阻止并给出本地执行、第二通道或延迟验证方案。
- 重复运行先重新检查差异；失败后停止后续步骤，按执行记录尝试恢复可逆改动。恢复失败或旧后台任务需人工核查，不能承诺完整撤销。
- UFW 自定义 raw rules 不在当前自动清单范围内；此类目标需要人工检查，详见[验证盲区](docs/records/audit-2026-09.md)。
- 下载必须使用可信 HTTPS 来源并通过 SHA-256，不会关闭 TLS 校验。
- 不收集使用统计。协助日志只在选中对应组件后发往确认页显示的私网 Hub；支持报告会脱敏。

## Portable 与离线

Windows、Linux 和 macOS portable 包都包含单文件 CLI，不需要预装项目运行时。macOS 包带
`.command` 入口；Linux 包带终端 `.desktop` 入口。未签名 macOS 文件可能触发 Gatekeeper，
Linux 文件管理器也可能要求先允许执行；详情见包内双语离线帮助。

工具本身可以完全离线运行。若目标系统尚未安装 OpenSSH 或可选 Tailscale，完整离线 Apply
还需要相应平台依赖。仓库提供
[`new-offline-pack`](docs/offline-pack.md) 命令生成带来源、许可声明和 SHA-256 的本地依赖包；
不具备再分发许可的第三方安装器不会进入源码或标准 Release。
统一版可用 [`components cache`](docs/components.md) 预取 Windows OpenSSH/Tailscale MSI 或 macOS Tailscale PKG，并在 Plan/Apply 中指明同一个 `--offline-dir`。

统一版 Release 提供 `install.sh` 和 `install.ps1`。先下载脚本到本地，再以 `sh ./install.sh version`
或 `powershell -NoProfile -File .\install.ps1 version` 运行。脚本对平台压缩包核对 `SHA256SUMS` 后才运行 CLI，并原样透传参数。

## CLI 与自动化

无参数运行会进入与 GUI 同样的小白向导。`--lang auto|zh-CN|en` 或
`SSH_LAUNCHPAD_LANG` 控制语言；重定向、CI 或 `--non-interactive` 时绝不等待输入。

```text
ssh-launchpad check --output check.json
ssh-launchpad plan --profile profiles/example.yaml --output plan.json
# 审阅 plan.json 后，把 plan.digest 原样传给 Apply；状态变化会拒绝执行
ssh-launchpad apply --profile profiles/example.yaml --yes --plan-digest COPY_PLAN_DIGEST_HERE
ssh-launchpad verify --profile profiles/example.yaml --output verify.json
```

机器 JSON 字段和退出码始终保持稳定英文，不因界面语言变化。Windows 控制台由程序临时启用
UTF-8 并在退出时恢复；JSON/日志为 UTF-8 no BOM。非 UTF-8 的 Linux/macOS locale
安全回退英文 ASCII。

## English

Download the recommended unsigned Windows installer from the
[latest Release](https://github.com/Shallow-dusty/ssh-launchpad/releases/latest), open it, and follow
the guided UI. Choose the portable package for servers or repair; extract the complete archive and
open `Start SSH Launchpad.cmd`. The flow is Check → Ready to install → Finish. The language switch is always available and persists.

## 相关项目

- [Remote-Onboarder](https://github.com/Shallow-dusty/remote-onboarder) 是统一版的来源项目。
  新协助会话使用一次性接入码与按需下载，不再分发内嵌凭据的定制安装包。

## 文档

- [当前状态](STATUS.md)
- [下一步与优先级](ROADMAP.md)
- [完整文档导航](docs/README.md)
- [九月审计与验证边界](docs/records/audit-2026-09.md)
- [真机验收记录](docs/records/acceptance-2026-09.md)
- [前端设计与交互记录](docs/records/ui-refinement-2026-09.md)
- [版本变化](CHANGELOG.md)
- [平台支持与验证边界](docs/platform-support.md)
- [架构](docs/architecture.md)
- [网络与下载策略](docs/network-download-strategy.md)
- [离线依赖包](docs/offline-pack.md)
- [威胁模型](docs/threat-model.md)
- [故障排查与恢复](docs/troubleshooting.md)
- [开发与构建](docs/development.md)
- [安全策略](SECURITY.md)

MIT License。
