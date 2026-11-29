# SSH Launchpad 离线帮助

## 最简单的使用方法

Windows 桌面用户优先下载安装器，双击安装后按中文向导操作。服务器或无桌面环境请完整解压 portable ZIP，再双击 `开始使用 SSH Launchpad.cmd`。

## macOS：从终端启动 Portable

如果 Finder 提示 `Start SSH Launchpad.command` 已损坏或无法打开，请保留
Gatekeeper 和隔离属性，不修改系统保护。从本项目 GitHub Release 的**同一标签**
下载 macOS `.tar.gz` 和 `SHA256SUMS`，放进一个空目录。在该目录打开终端，
将 `archive` 改成实际下载的文件名（Apple 芯片选 `ARM64`，Intel 选 `x64`，注意版本号）：

```sh
archive='SSH-Launchpad_1.0.0_macOS_ARM64_Portable.tar.gz'
entry=$(awk -v name="$archive" '$2 == name && NF == 2 && length($1) == 64 && $1 ~ /^[[:xdigit:]]+$/ { print; count++ } END { if (count != 1) exit 1 }' SHA256SUMS) &&
  printf '%s\n' "$entry" | shasum -a 256 -c - &&
  tar -xzf "$archive" &&
  cd "${archive%.tar.gz}" &&
  ./ssh-launchpad
```

校验失败请停止，从官方 Release 重新下载；如果已校验的二进制仍被 macOS 拦截，
请停止，不要绕过系统提示。用 CLI 配置时，可复制 `profiles/macos-example.yaml`，
用控制电脑的 `.pub` 公钥替换示例公钥。该示例使用局域网、远程登录端口 22 和
`exposure.firewallPolicy: none`，不添加防火墙规则、不改变全局默认值；请另行限制网络访问范围。

## 公钥不要弄反

- 正在设置的是“被连接电脑”。
- 需要提供的是“控制电脑”的 `.pub` 公钥。
- 私钥没有 `.pub` 后缀，必须留在控制电脑上；不要复制、粘贴、上传或放进 profile。
- 第一次从控制电脑连接时，要核对主机指纹，不要静默接受未知指纹。

## 没有网络

工具本身可离线运行。下载工具时，可通过 bootstrap / `install.sh` / `install.ps1` 指定本地发布目录或显式 HTTPS 镜像/代理，并核对 `SHA256SUMS`（同 `checksums.txt`）；这不代表 profile 的同名设置会传给依赖包管理器。

缺少依赖时，统一版支持通过 `ssh-launchpad components cache` 预取受校验的 Windows OpenSSH/Tailscale MSI 或 macOS Tailscale PKG，再通过 `--offline-dir` 离线使用；旧版 profile 仍支持 Windows Tailscale 的固定 SHA-256 `offlineBundle`。不支持的组合会被 Plan 阻止。不要关闭 TLS 或系统安全软件绕过校验。

## 管理员授权、取消、撤销和恢复

Windows GUI 可由普通用户启动，仅实际变更/恢复时请求 UAC；Unix CLI 的管理员要求按命令提示处理。非交互模式下若需人工点选 UAC、sudo 或 macOS 远程登录/VPN 弹窗，会返回退出码 10（`needs_human_action`）和明确指引。取消授权后不会继续执行。

协助结束后可在桌面点「结束协助并撤销」，或执行 `ssh-launchpad revoke --session <SESSION_ID> --yes` 精准移除本次写入的标记公钥与托管规则。部分失败会停止后续步骤；自动恢复启用时尝试恢复可逆改动。失败页和高级选项可导出诊断报告或选择“恢复可逆改动”。软件安装/登录可能无法撤销；先查看恢复结果，不要盲目重跑。界面仍显示执行中时不要关闭窗口或重复启动。

## 远程运行安全

若当前唯一连接正依赖 SSH/Tailscale，工具默认阻止可能让自己断线的操作。请到目标机本地执行、准备第二条通道，或从另一台电脑完成外部验证。

`--schedule-risky` 是持有变更锁的进程内延迟，不是后台任务；需保持进程运行。旧版 scheduled journal 必须人工确认后台任务已停止后处理。UFW 自定义 raw rules 未被完整自动检查。

完成页表示本机检查通过，还需从控制电脑核对主机指纹并实际用公钥试连。

当前版本未代码签名。遇到系统警告时请先核对 Release 页的 SHA-256，不建议关闭 SmartScreen 或安全软件。
