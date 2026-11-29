package main

import (
	"fmt"
	"strings"
)

var zhMessages = map[string]string{
	"welcome":                 "SSH Launchpad 远程连接助手",
	"chooseTask":              "你想做什么？不用先了解 SSH 或配置文件。",
	"setupTask":               "让这台电脑可以被远程连接（推荐）",
	"repairTask":              "检查并修复远程连接",
	"checkTask":               "只检查，不做改动",
	"choicePrompt":            "请输入序号",
	"invalidChoice":           "没有识别这个选项，电脑没有改动。",
	"checking":                "正在检查这台电脑……",
	"ready":                   "已准备好",
	"checkFailed":             "检查没有完成，电脑没有改动。",
	"checkComplete":           "只读检查完成。要确认能否连接，请使用 verify。",
	"serviceRunning":          "SSH 服务运行中",
	"unverified":              "未核实",
	"pubkeyAuth":              "公钥认证",
	"computer":                "电脑",
	"recommendTitle":          "推荐方案",
	"recommendTailnet":        "优先只允许你的安全网络设备连接；若 Tailscale 不可用，会在安装前说明其他选择。",
	"linuxNetworkChoice":      "Tailscale 未上线。请选择连接范围：",
	"linuxNetworkTailnet":     "继续使用 Tailscale（可能需要先从可信软件源安装并登录）",
	"linuxNetworkLAN":         "仅使用当前局域网（不安装或登录 Tailscale；局域网内持有授权密钥的设备可连接）",
	"alreadyReady":            "已经配置好；重复运行不会重复修改。",
	"willChange":              "确认后将做这些事：",
	"blockedPlan":             "无法继续，原因：",
	"reviewNeeded":            "需要管理员只读复查：",
	"externalKeys":            "%s 配置了外部 AuthorizedKeysCommand，可绕过本工具管理的密钥文件授权登录。请与主机管理员核对；不会改写该策略。",
	"windowsFirewallProfiles": "防火墙：Windows 防火墙的三个配置文件都必须启用，默认入站策略必须是阻止。",
	"startTailscaled":         "启用 tailscaled 开机启动并立即启动服务",
	"signInTailscale":         "登录所选 Tailscale 网络",
	"reviewDigest":            "输入上方完整 digest 并按 Enter 确认；输入 ? 查看完整计划；直接回车取消。",
	"whoCanConnect":           "默认只允许安全网络中的设备连接，不会开放给整个互联网。",
	"selfCutBlocked":          "这些操作可能切断当前唯一远程连接，已自动阻止。请到目标机本地执行，或先准备第二条连接。",
	"applyPrompt":             "是否使用推荐设置并继续？输入“是”才会改动",
	"permissionPrompt":        "下一步需要系统管理员权限。系统会显示安全确认窗口。",
	"continuePrompt":          "继续",
	"permissionCancelled":     "你取消了管理员授权，没有继续改动。",
	"permissionDone":          "管理员步骤已完成。",
	"noChanges":               "已取消，电脑没有改动。",
	"keyTitle":                "谁来控制这台电脑？",
	"keyExplain":              "这里只需要“控制电脑”的公钥。私钥始终留在控制电脑上，绝不会复制或上传。",
	"foundKey":                "发现 %v 个现有公钥。请选择实际控制电脑使用的那一把。",
	"noKey":                   "没有发现公钥。你可以粘贴控制电脑的公钥，或在本机生成一对新密钥。",
	"pasteKey":                "粘贴控制电脑的公钥",
	"generateKey":             "安全生成新密钥（私钥只保存在本机）",
	"pastePrompt":             "粘贴以 ssh-ed25519 等开头的一整行公钥",
	"publicOnly":              "这里只接受公钥；不要粘贴、复制或上传私钥。",
	"privateExists":           "默认私钥文件已经存在，为避免覆盖已停止。请使用现有公钥或在高级模式选择其他位置。",
	"keygenFailed":            "生成密钥失败",
	"generatedKey":            "已生成密钥；私钥只保存在当前用户的 .ssh 目录。",
	"verifyFailed":            "本机验证未通过，请先处理以下问题。",
	"copyCommand":             "在另一台电脑复制并运行：",
	"fingerprintWarning":      "首次连接请核对屏幕上的主机指纹；不要静默接受未知指纹。",
	"pressEnter":              "按 Enter 键关闭……",
	"alreadyRunning":          "另一个 SSH Launchpad 修改流程正在运行。请回到那个窗口，避免同时修改。",
	"yes":                     "是",
	"no":                      "否",
	"installSSH":              "安装 OpenSSH 远程连接服务",
	"configureSSH":            "使用安全设置配置远程连接",
	"configureKeys":           "允许选定控制电脑的公钥登录",
	"enableSSH":               "启动服务并在开机后自动启动",
	"configureFirewall":       "仅为端口 %v 添加受限防火墙规则",
	"installTailscale":        "安装可选的安全网络组件",
	"systemChange":            "完成必要的系统设置",
	"working":                 "正在处理",
	"completed":               "已完成",
	"rollingBack":             "正在恢复到执行前",
	"operationFailed":         "操作没有完成。已停止后续步骤；可重试或查看支持信息。",
	"checksumFailed":          "下载文件校验失败，已拒绝使用。请重新下载或换可信来源。",
	"networkFailed":           "网络暂时不可用。可检查代理、稍后重试，或使用已校验的离线包。",
	"unknownCommand":          "无法识别命令 %q",
	"rollbackRequiresJournal": "恢复操作需要 --journal 指定执行记录。",
	"profileHelp":             "JSON 或 YAML 高级配置文件",
	"outputHelp":              "报告文件路径；- 表示标准输出",
	"confirmHelp":             "确认执行 Apply",
	"confirmationRequired":    "请先核对并确认当前变更方案，再执行。",
	"planChanged":             "机器状态或配置发生了变化，请重新检查并审阅方案。",
	"reviewPrivilegedPlan":    "请审阅上方以管理员权限生成的新方案。输入其完整 digest 并按 Enter 确认执行；否则取消。",
	"planDigestHelp":          "已检查 Plan 的 digest；状态变化时拒绝执行",
	"selfCutHelp":             "允许可能切断当前远程连接的操作",
	"scheduleHelp":            "持锁、可取消地延迟高风险操作（请保持此进程运行）",
	"journalHelp":             "恢复记录目录",
	"externalHelp":            "由另一台电脑验证的 host:port",
	"updateAvailable":         "发现新的稳定版：",
	"upToDate":                "当前已是最新稳定版。不会静默升级系统组件。",
	"usage": `SSH Launchpad — 远程连接助手

直接双击或无参数运行：打开中文交互向导

常用命令：
  ssh-launchpad check                         只检查，不改动
  ssh-launchpad plan --profile profile.yaml   查看将要改什么
  ssh-launchpad apply --profile profile.yaml --yes --plan-digest <Plan 中的 digest>
  ssh-launchpad verify --profile profile.yaml
  ssh-launchpad rollback --journal <记录文件>
  ssh-launchpad host create|wait|verify|close  协助方接入码与连接交付
  ssh-launchpad join --ticket-stdin --yes     被助方确认接入
  ssh-launchpad revoke --session <id> --yes   撤销指定会话
  ssh-launchpad mcp                           启动 stdio MCP
  ssh-launchpad update                        只检查稳定版更新
  ssh-launchpad components list --platform windows/amd64 --json
  ssh-launchpad components cache --components openssh,tailscale --platform windows/amd64 --dir ./offline-cache

语言与自动化：
  --offline-dir <dir>      从已校验的离线组件缓存读取（Plan/Apply 使用相同路径）
  --wait-human 5m          等待 macOS 系统设置授权
  --lang auto|zh-CN|en     自动/中文/English（也可用 SSH_LAUNCHPAD_LANG）
  --non-interactive        CI/脚本模式，绝不等待输入
  --json                   机器输出保持稳定英文 JSON 字段

Check 和 Plan 严格只读；Verify 不提权；Apply 会明确确认并默认阻止切断当前唯一远程连接。`,
}

var enMessages = map[string]string{
	"welcome":                 "SSH Launchpad connection assistant",
	"chooseTask":              "What would you like to do? You do not need to know SSH or edit a profile.",
	"setupTask":               "Make this computer available for remote connection (recommended)",
	"repairTask":              "Check and repair remote connection",
	"checkTask":               "Check only; make no changes",
	"choicePrompt":            "Enter a number",
	"invalidChoice":           "That option was not recognized. No changes were made.",
	"checking":                "Checking this computer...",
	"ready":                   "Ready",
	"checkFailed":             "The check did not finish. No changes were made.",
	"checkComplete":           "Read-only check complete. Use verify to check connection readiness.",
	"serviceRunning":          "SSH service running",
	"unverified":              "Not verified",
	"pubkeyAuth":              "Public key authentication",
	"computer":                "Computer",
	"recommendTitle":          "Recommended setup",
	"recommendTailnet":        "Only your trusted network devices can connect by default. Alternatives are explained before installation if Tailscale is unavailable.",
	"linuxNetworkChoice":      "Tailscale is not online. Choose which network can reach SSH:",
	"linuxNetworkTailnet":     "Keep Tailscale (you may need to install it from a trusted repository and sign in first)",
	"linuxNetworkLAN":         "Use this local network only (no Tailscale install or sign-in; devices on the LAN need an authorized key)",
	"alreadyReady":            "Already configured. Running again will not repeat changes.",
	"willChange":              "After confirmation, SSH Launchpad will:",
	"blockedPlan":             "Cannot continue:",
	"reviewNeeded":            "A read-only administrator review is needed:",
	"externalKeys":            "external AuthorizedKeysCommand in %s can grant access outside the managed key file; review with the host administrator before using this profile",
	"windowsFirewallProfiles": "firewall: all three Windows Firewall profiles must be enabled with a blocking default inbound policy",
	"startTailscaled":         "Enable and start the tailscaled service",
	"signInTailscale":         "Sign in to the selected Tailscale network",
	"reviewDigest":            "Enter the full digest above to confirm, ? for the full plan, or press Enter to cancel.",
	"whoCanConnect":           "Allow trusted-network devices only by default; it will not expose the computer to the entire internet.",
	"selfCutBlocked":          "These actions might cut the only remote connection and were blocked. Run locally on the target or prepare a second connection.",
	"applyPrompt":             "Continue with recommended settings? Type \"yes\" to make changes",
	"permissionPrompt":        "The next step needs administrator permission. Your system will show a security prompt.",
	"continuePrompt":          "Continue",
	"permissionCancelled":     "Administrator permission was cancelled. No further changes were made.",
	"permissionDone":          "Administrator step completed.",
	"noChanges":               "Cancelled. No changes were made.",
	"keyTitle":                "Which computer will control this one?",
	"keyExplain":              "Only the controller computer's public key is needed. Its private key stays on the controller and is never copied or uploaded.",
	"foundKey":                "Found %v public keys. Choose the one used by the actual controller computer.",
	"noKey":                   "No public key was found. Paste the controller's public key or safely generate a new key pair.",
	"pasteKey":                "Paste the controller computer's public key",
	"generateKey":             "Safely generate a key (private key stays here)",
	"pastePrompt":             "Paste the complete public-key line beginning with ssh-ed25519, for example",
	"publicOnly":              "Only a public key is accepted. Never paste, copy, or upload a private key.",
	"privateExists":           "The default private-key file already exists, so it was not overwritten. Use its public key or select another path in advanced mode.",
	"keygenFailed":            "Key generation failed",
	"generatedKey":            "Key generated. The private key stays in this user's .ssh directory.",
	"verifyFailed":            "Local verification failed. Resolve the reported issue before connecting.",
	"copyCommand":             "Copy and run on the other computer:",
	"fingerprintWarning":      "On first connection, compare the host fingerprint shown on screen. Never silently accept an unknown fingerprint.",
	"pressEnter":              "Press Enter to close...",
	"alreadyRunning":          "Another SSH Launchpad mutation is running. Return to that window to avoid concurrent changes.",
	"yes":                     "yes",
	"no":                      "no",
	"installSSH":              "Install the OpenSSH remote connection service",
	"configureSSH":            "Configure remote access with secure settings",
	"configureKeys":           "Allow the selected controller public key",
	"enableSSH":               "Start the service and enable it at sign-in or boot",
	"configureFirewall":       "Add a restricted firewall rule for port %v",
	"installTailscale":        "Install the optional secure-network component",
	"systemChange":            "Complete a required system setting",
	"working":                 "Working",
	"completed":               "Completed",
	"rollingBack":             "Restoring the previous state",
	"operationFailed":         "The operation did not finish. Later steps were stopped; retry or open support details.",
	"checksumFailed":          "The downloaded file failed verification and was rejected. Download again or use another trusted source.",
	"networkFailed":           "The network is unavailable. Check the proxy, retry later, or use a verified offline bundle.",
	"unknownCommand":          "Unknown command %q",
	"rollbackRequiresJournal": "Rollback requires --journal with an execution record.",
	"profileHelp":             "JSON or YAML advanced profile",
	"outputHelp":              "report path, or - for standard output",
	"confirmHelp":             "confirm Apply",
	"confirmationRequired":    "Review and confirm the current change plan before applying it.",
	"planChanged":             "Machine state or profile changed. Check again and review the new plan.",
	"reviewPrivilegedPlan":    "Review the fresh administrator plan above. Enter its full digest and press Enter to Apply, or leave it blank to cancel.",
	"planDigestHelp":          "digest of the reviewed Plan; changed state is rejected",
	"selfCutHelp":             "allow an action that could cut the active connection",
	"scheduleHelp":            "delay risky work while retaining the lock (keep this process running)",
	"journalHelp":             "rollback journal directory",
	"externalHelp":            "controller-visible host:port for external verification",
	"updateAvailable":         "New stable release:",
	"upToDate":                "You have the latest stable version. System components are never silently upgraded.",
	"usage": `SSH Launchpad - remote connection assistant

Double-click or run without arguments: open the interactive wizard

Common commands:
  ssh-launchpad check                         check only; no changes
  ssh-launchpad plan --profile profile.yaml   review exact changes
  ssh-launchpad apply --profile profile.yaml --yes --plan-digest <digest from Plan>
  ssh-launchpad verify --profile profile.yaml
  ssh-launchpad rollback --journal <record>
  ssh-launchpad host create|wait|verify|close  controller assist workflow
  ssh-launchpad join --ticket-stdin --yes     confirm setup on the target
  ssh-launchpad revoke --session <id> --yes   remove exactly one session
  ssh-launchpad mcp                           start the stdio MCP server
  ssh-launchpad update                        check the stable channel only
  ssh-launchpad components list --platform windows/amd64 --json
  ssh-launchpad components cache --components openssh,tailscale --platform windows/amd64 --dir ./offline-cache

Language and automation:
  --offline-dir <dir>      use a verified component cache (same path for Plan and Apply)
  --wait-human 5m          wait for macOS system settings approval
  --lang auto|zh-CN|en     auto/Chinese/English (or SSH_LAUNCHPAD_LANG)
  --non-interactive        never wait for input in CI/scripts
  --json                   stable English JSON field names

Check and Plan are strictly read-only. Verify never elevates. Apply confirms exact changes and blocks active-connection self-cut by default.`,
}

func tr(key string, values ...any) string {
	messages := enMessages
	if currentLanguage == langZH {
		messages = zhMessages
	}
	value, ok := messages[key]
	if !ok {
		value = enMessages[key]
	}
	if len(values) > 0 {
		return fmt.Sprintf(value, values...)
	}
	return value
}

func languageCompleteness() []string {
	var missing []string
	for key := range zhMessages {
		if strings.TrimSpace(enMessages[key]) == "" {
			missing = append(missing, "en:"+key)
		}
	}
	for key := range enMessages {
		if strings.TrimSpace(zhMessages[key]) == "" {
			missing = append(missing, "zh-CN:"+key)
		}
	}
	return missing
}
