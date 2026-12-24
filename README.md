# hone

Omarchy / Hyprland (Wayland) 原生极简 LLM 文本整理工具。在任意应用中选中文本后按 `SUPER + H`，调用 OpenAI `/v1/chat/completions` 流式整理，在当前显示器居中弹出左右双栏只读 diff 染色窗口，按 `Enter` 原地替换。

## 安装

```bash
just install
mkdir -p ~/.config/hone ~/.config/systemd/user
cp deploy/hone.service ~/.config/systemd/user/hone.service
systemctl --user daemon-reload
systemctl --user enable --now hone.service
```

在 `~/.config/hypr/bindings.lua` 中添加：

```lua
o.bind("SUPER + H", "Hone selected text", "hone trigger")
o.window("io\\.cnife\\.hone", { float = true })
```

## 配置（`~/.config/hone/config.toml`）

```toml
[api]
base_url = "https://api.openai.com/v1"
model = "gpt-4o-mini"
api_key_env = "OPENAI_API_KEY"
reasoning_effort = "low"
timeout_sec = 45

[chunk]
threshold_chars = 1500
max_chars = 1000

[paste]
copy_timeout_ms = 150
restore_delay_ms = 180
```

使用 `hone check-config` 校验配置文件与环境变量；若接入无需密钥的本地网关（如 Magpie），将 `api_key_env` 留空即可。

## 快捷键

- `Enter`：替换原选区并恢复原剪贴板
- `Ctrl+Enter`：切回原窗口先全选再替换（终端窗口忽略全选）
- `Ctrl+C`：仅复制整理结果并关闭窗口
- `R`：重新请求整理
- `Esc`：关闭窗口，不改动原输入框
