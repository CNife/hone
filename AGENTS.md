# hone

面向 Linux + Omarchy + Hyprland (Wayland) 的原生极简 LLM 文本整理工具。技术栈：Go 1.27 + MyGo Native UI（GTK 4 + Vulkan，内置 `editor.DiffView`）。

## 工作区

- 目录结构：`cmd/hone/`（`daemon` / `trigger` / `check-config`）、`internal/config/`（配置加载与校验）、`internal/hypr/`（Hyprland 交互、选区采集、定位与粘贴）、`internal/llm/`（OpenAI `/v1/chat/completions` SSE 客户端）、`internal/polish/`（提示词、长文分块与保真核查）、`internal/ipc/`（Unix Socket 与并发去重）、`internal/ui/`（MyGo 双栏只读 diff 浮动窗）、`tests/`（真实 `httptest.Server` 与 Unix Socket 集成测试）。
- 门禁入口（单一真源为 `justfile`）：
  - `just check-fast`：`fmt-check` + `vet`（`.githooks/pre-commit` 执行；新克隆后运行 `git config core.hooksPath .githooks` 激活）。
  - `just check-full`：`check-fast` + `lint`（`golangci-lint`）+ `test`（`go test -race ./...`）+ `build-all`（推送与提 PR 前执行）。
  - `just install`：构建并安装二进制至 `~/.local/bin/hone`。
  - 远端 CI（`.github/workflows/ci.yml`）：并行拆分 `fmt-vet`、`lint`、`test`、`build` 四个确定性 job；`security.yml` 定时执行非阻断 `govulncheck`。
- 交付与版本：
  - 交付方式：功能分支 + PR，合入前须通过 `ci.yml` 全部确定性 job 并完成语义审阅（`/check`）。
  - 版本与发版：遵循 SemVer，版本号以 `mygo.json` 的 `version` 字段为单一真源；推送 `v*` tag 触发 `.github/workflows/release.yml` 构建并发布 GitHub Release（附 `bin/hone` 与 `bin/hone.sha256`）。
  - 发版核对：推送 tag 前执行 `just check-version <tag>` 与 `just check-full`；发版后核对 GitHub Release 附件及本地/远端分支与 tag 一致。

## 领域与架构

- `GLOSSARY.md`（按需懒创建）：探索代码、讨论概念或命名（代码、测试、issue）前先读（缺失则跳过），沿用词表术语；新术语或用词冲突按 `domain-modeling` 当场确认并更新。
- 组件边界、不变量与架构决策以 `.ael/` 为准（`ael map` / `ael contract <file>` / `ael check --strict`）。
