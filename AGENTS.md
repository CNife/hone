# hone 工作区约定

面向 Linux + Omarchy + Hyprland (Wayland) 的原生极简 LLM 文本整理工具。技术栈：Go 1.27 + MyGo Native UI（GTK 4 + Vulkan，内置 `editor.DiffView`）。

## 目录结构

- `cmd/hone/main.go`：子命令入口（`daemon` / `trigger` / `check-config`）
- `internal/config/`：加载并校验 `~/.config/hone/config.toml`
- `internal/hypr/`：Hyprland Lua dispatcher 交互、选区采集、鼠标就近定位、焦点切回与粘贴
- `internal/llm/`：OpenAI `/v1/chat/completions` SSE 流式客户端
- `internal/polish/`：提示词、长文自然段分块拼接与保真核查
- `internal/ipc/`：`$XDG_RUNTIME_DIR/hone.sock` Unix Socket 服务端与并发去重
- `internal/ui/`：MyGo 原生左右双栏只读 diff 浮动窗与快捷键
- `tests/`：基于本地真实 `httptest.Server` 与真实 Unix Socket 的集成测试

## 常用门禁

- `just check-fast`：`gofmt` 检查与 `go vet ./...`（已挂载至 `.githooks/pre-commit`）
- `just check-full`：`gofmt`、`go vet ./...`、`go test -race ./...`、`go build ./...`
- `just install`：构建并安装二进制至 `~/.local/bin/hone`

## 工程规则

- 不写代码注释（shebang、功能性指令除外）。
- 采用线性控制流与早返回；仅在用户配置边界设置默认值。
- 不使用 Mock；通过本地真实 HTTP/Socket 服务做集成测试。
- 提交信息使用简短的一行中文。
- 删除文件使用 `trash-cli`。
