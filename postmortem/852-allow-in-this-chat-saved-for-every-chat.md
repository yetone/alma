# 852: "在此对话中允许"被 agent 记成了永久规则

日期：2026-12-23 · 平台：桌面端后台服务 · 版本：0.4.3003

## 现象

在一个对话里点"在此对话中始终允许"之后，其他对话也不再询问工具权限，重启后仍然如此；关掉"自动批准"和"只问高风险命令"都没用（Discord: humorce）。

## 根因

Alma 自己的授权按对话记录，没有串。问题在把选择交给 Claude Code / Codex 的那一步：Alma 回的是 agent 给出的 `allow_always` 选项，而它的含义由 agent 决定，比"这个对话"宽得多：

- claude-agent-acp：写进项目的 `.claude/settings.local.json`，对整个项目永久生效
- codex-acp 的 `accept_execpolicy_amendment`：写进 `~/.codex/rules`，对所有项目永久生效

之后 agent 不再来问，Alma 的开关也就管不到。Alma 自动放行的请求走的也是同一个选项。

另外，对话的授权一旦给出就收不回，界面上没有入口。

## 修复

- `internal/acpsession/updates.go` 的 `allowOption`：永远回 `allow_once`，"这个对话"由 Alma 自己记；没有 `allow_once` 时先选只在会话内有效的选项，最后才用 `allow_always`。Node 侧 `electron/acp-session-manager.ts` 相同。
- 对话的右键菜单多一项"撤回工具授权"（只在有授权时出现），对应 `GET/DELETE /api/handoff/tool-approvals/grants`。

已经写进那两个文件的旧规则，Alma 不会去改，要用户自己删。

## 教训

把用户的选择转交给别的程序时，先看清对方会把它存在哪里、存多久。界面上写的范围由 Alma 负责，就不能交给一个范围更大的选项。
