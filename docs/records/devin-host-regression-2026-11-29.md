# Devin 实机报告：v1.0.0 后的修复与验证

报告基线：`3d8070a`。Windows Server 2022、macOS arm64、Ubuntu/UFW 和 Rocky 9/firewalld 的发现归入统一主仓。以下编号与原始报告一致；原始日志、截图和设备标识未纳入源码。

| 报告项 | 处理结果 |
| --- | --- |
| Linux 1–2：sudo 后自断、跨用户锁 | Linux 从进程祖先识别 SSH，不依赖 sudo 保留 `SSH_*`。Apply 与 Revoke 使用同一判断。系统变更锁位于 `/run/ssh-launchpad-mutation.lock`；无权限、文件异常和真正的锁竞争分别报告。切换版本前先结束旧版变更进程。 |
| Linux 3、9、10：防火墙和 SELinux | strict 对比 firewalld 运行态和永久配置，核对 Rocky 内建 IPv6 策略及服务的实际定义。已有 `ssh` 服务向所有来源开放目标端口时继续阻断并点明原因；不擅自删规则。UFW 未启用单独报告。SELinux enforcing 下先核对非 22 端口是否属于 `ssh_port_t`，不自动改系统标签。 |
| Linux 4、6–8、10：依赖、接入码及运维 | 优先原生包管理器；APT、DNF/YUM 在本地元数据有候选包时可规划 Tailscale 安装。未配源时列出前置条件；向导可明确选择 LAN，不自动扩大暴露范围。未提权的 Linux `join --dry-run` 在兑换前返回；获准兑换的预览仍按一次性协议消耗票据。修正 revoke 错误阶段、新建 SSH 文件的属组和 Linux root journal 默认位置；补充 sudo 绝对路径与 Linux ShellCheck 工具链。 |
| Windows 2、Linux 5、macOS 2：权限与计划 | 普通权限读不到关键策略时只请求管理员复查。交互式 Apply 展示权限提升后的计划，再确认新 digest；硬性策略阻断保留。macOS 不再因为普通用户读不到有效配置就把它列作待重写。脚本应在同一授权上下文执行 Plan/Apply。 |
| Windows 1、4–6；macOS 5：安装及构建 | 缺卸载标记时 `/S` 无弹窗返回 68，保留安装目录；CLI 构建与 Wails 分目录；本地与 CI 共享精确 pnpm 版本；Go 清单 CRLF 改写不产生内容差异。 |
| Windows 3、7–8：策略及环境 | 共享与个人多密钥路径、外部密钥命令涉及额外授权来源，保留阻断并说明由管理员复核。旧版本 mutex 失败已在 v1.0.0 修复。打包在创建输出目录前检查 Syft；更新检查提示 GitHub API 限流。 |
| macOS 1、3–4、6：启动与诊断 | 未公证下载包提供双语 SHA-256 核验及终端入口，不移除 quarantine。增加端口 22、明确不管理防火墙的 macOS 示例；通用默认值仍为 strict。只读检查报告实际服务、认证和 Tailscale 状态；不把检查成功写成“已准备好”。TTY 可读摘要，显式 JSON/重定向保留机器输出。目标用户管理员组身份与当前进程权限分别展示。无配置的 Check 不再声称请求了 Tailnet；MCP 使用实际构建版本。 |

## 第一轮回归范围

- macOS 本地：`node scripts/check.mjs release` 通过（含 Go 单测、race、vet、安全检查、前端类型检查与 38 项 Playwright 用例）。Windows、macOS、Linux 的 amd64/arm64 共六个 CLI 目标均交叉构建通过。macOS 普通权限实测 Check，管理员组成员与未提权的进程状态能分别识别。
- 单独的 Ubuntu ARM64 VM：经真实 SSH 在移除 `SSH_CONNECTION`、`SSH_CLIENT`、`SSH_TTY` 后运行 Check/Plan，仍报告 `ssh` 和 `selfCutDetected: true`。原生运行跨进程锁、文件权限、计划权限门禁及防火墙/SELinux 固定输入测试。没有执行真实 Apply 或改变防火墙规则。
- 下一轮实机验收：用新构建在 Windows 复测 UAC 两步确认及 NSIS 缺标记卸载；在 Rocky 9 复测目标 zone、SELinux 与回滚；在 macOS 复测浏览器下载后的 Finder/终端路径和 Remote Login 权限弹窗。签名、公证与真实 Tailnet 加入仍是独立验收项。

## 第二轮 `26a16cc` 与第三轮 `39768a4`

逐平台核对了两个 `round*-all.zip` 中的六份报告。以下实机结论来自 Devin；后续源码修复仍需要新构建复测。

| 范围 | Devin 实机结果 | 后续处理 / 验收条件 |
| --- | --- | --- |
| Ubuntu / UFW | 第三轮验证：缺日志返回 2；SSH 下 sudo 变更端口返回 6；本地 Apply → 公钥登录 2222 → Verify → Rollback 通过，配置哈希、规则与密钥复原。 | 保留自断保护。容器内 sudo 祖先链被截断时保守拦截，故障指南给出本地控制台或独立通道。 |
| Rocky 9.8 / firewalld | 第三轮仍拒绝发行版的 4 条 MLD 规则。第二轮移除这 4 条才通过，不计为原生 strict 验收通过。 | 精确识别 4 个 MLD 类型；回归夹具覆盖 8 条原生 ICMPv6 规则、额外 TCP 规则和双存储漂移。实机复测必须保留原生策略。 |
| Linux / Tailscale | 第二轮 RPM 安装成功，服务仍为 disabled/inactive；第三轮确认该路径未改。 | systemd 安装方案将启用并启动 tailscaled 列为独立动作，再登录。需在干净 Rocky 实机复测；真实 Tailnet 加入与 revoke 单列，SELinux enforcing 仍待测。 |
| 终端复查 | 第二轮：提权后默认倾倒 JSON，直接 `apply --yes` 缺少交互复查入口。 | TTY 输出可读方案，`?` 可看完整 JSON；只接受所示 digest。机器调用仍需显式 digest。 |
| macOS | 第三轮确认自定义 AuthorizedKeysCommand 仍硬阻断，中文提示、认证信息、阻断标题存在问题。 | 保留阻断和零动作；只读 `sshd -T` 补全可读取的认证信息，不信任外部密钥来源。中文终端与桌面提示保留配置路径。待同类主机复测。TCC、真实 Apply/恢复仍未测。 |
| Windows | 第二轮 Server 2022 验证 NSIS 退出码 66/67/68、正常卸载与打包；第三轮复跑 Go/vet、文档、Pester 34/34 和 CLI，未重跑 GUI/安装。 | 修正 Windows 本地包校验清单换行及中文策略提示；CLI 构建移出 Wails `-clean` 目录。标准用户遭遇硬策略阻断，仍需 Win10/11 实测 UAC；`go.mod` 的 stat 刷新是无内容差异的 Git 显示问题。 |
| 工具链与分发 | macOS 上 Go 1.27 与固定扫描器不兼容；用 go.mod 的工具链通过。发布基线仍为 v1.0.0。 | 扫描子进程按 go.mod 选择 Go。示例和离线帮助只在源码/新构建验证；不替换 v1.0.0 资产，随下一版本发布。 |

修复后的本地门禁：`node scripts/check.mjs release` 通过，含 39 项 Playwright、Go 单测/race/vet、ShellCheck 和安全扫描；六个 CLI 目标交叉构建通过。用 PowerShell 实际执行打包器的两个清单写入表达式，产物均为无 BOM、仅 LF。上述检查没有执行实机 Apply 或发布。
