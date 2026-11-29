# 文档导航

## 先看哪份

| 你要做什么 | 入口 | 内容归属 |
| --- | --- | --- |
| 下载、安装、使用产品 | [项目 README](../README.md) | 接入码协助、桌面安装、CLI 与快速开始 |
| 了解当前版本与验证边界 | [STATUS](../STATUS.md) | 已发布版本（v1.0.0）、CI/上线基线、未闭合边界 |
| 看接下来的待办与优先级 | [ROADMAP](../ROADMAP.md) | v1.0.0 之后的待验收项与演进方向 |
| 改代码、跑测试、找目录 | [开发说明](development.md) | 工具链、完整目录地图、前后端契约与产物位置 |
| 准备发布新版本 | [发布清单](release-verification.md) | 发版前检查、版本对齐与流水线步骤 |
| 查历史版本变更 | [CHANGELOG](../CHANGELOG.md) | 各版本已完成变化 |

现行合同以代码和主题文档为准；[STATUS](../STATUS.md) 中的日期、提交与验证范围决定哪些
证据仍适用。日期记录与历史归档不自动等于当前版本已实机验收。

## 使用、协作与恢复

- [协助端 Agent、CLI 与 MCP 契约](agent-contract.md)（含 [Agent 技能包](../skills/remote-assist/SKILL.md)）
- [可选组件目录与离线缓存](components.md)（`components list|cache` 与权限墙 `exit 10`）
- [中文离线帮助](offline-help.zh-CN.md) / [English offline help](offline-help.en.md)
- [故障排查与恢复](troubleshooting.md)
- [下载策略与依赖适配边界](network-download-strategy.md)
- [早期版本离线依赖包](offline-pack.md)

## 架构、协议与运维

- [架构与执行合同](architecture.md)
- [Ticket 加密与双面中继协议](ticket-protocol.md)
- [Hub 部署与新旧日志兼容](hub-deployment.md)
- [平台支持与验证边界](platform-support.md)
- [威胁模型](threat-model.md) / [安全问题报告](../SECURITY.md)
- [贡献约定](../CONTRIBUTING.md)

## 日期化证据记录：`records/`

记录当时节点的发现、改动与验证结果；后续验收追加独立日期记录并更新 STATUS 摘要，
不把历史记录里的“当时未完成”直接当作今天的待办。

- [2026-11-29 Devin 三平台实机报告与回归清单](records/devin-host-regression-2026-11-29.md)
- [2026-11-29 Unified v1.0.0 合并与发布记录](records/unified-v1-release-2026-11-29.md)
- [2026-10-08/09 代码收敛、安全升级与本地回归](records/code-consolidation-2026-10-09.md)
- [2026-09-15/16 真机验收](records/acceptance-2026-09.md)
- [2026-09-13 安全修复与验证](records/audit-2026-09.md)
- [2026-09-13 前端设计与浏览器验证](records/ui-refinement-2026-09.md)

## 历史归档：`90.Archive/`

- [八月审计、设计审核和早期界面截图](90.Archive/01.2026-08-audits/ARCHIVE_NOTE.md)
- [整理前 STATUS / ROADMAP 原文](90.Archive/02.pre-organization-baseline/ARCHIVE_NOTE.md)
- [Unified v1.0 合并开发任务书（M0–M6 已完工归档）](90.Archive/03.unified-v1-handbook/ARCHIVE_NOTE.md)

归档只作来源追溯，不作为现行实施规范。各发布版本的 tag notes 仍保留在
`.github/release-notes-<tag>.md`，供发布工作流校验和读取。

## 原始产物不进文档

本地日志、线上部署证明、测试报告与敏感 journal 放在被忽略的 `build/audit/` 或
`build/cloud/`；浏览器结果在 `frontend/test-results/`。完整路径约定见
[开发说明](development.md#repository-map)。
