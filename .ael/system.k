import ael
import ael.impl
import ael.ref

ael.Requirement("streaming_polish") {
    title = "Streaming text polish"
    statement = "The tool streams OpenAI-compatible chat completions and splits long text into natural paragraph chunks with seam context."
}

ael.Requirement("fidelity_verification") {
    title = "Fidelity verification alerts"
    statement = "The polish pipeline flags missing numeric tokens and sharp length drops between original and polished text."
}

ael.Requirement("single_active_session") {
    title = "Single active IPC session"
    statement = "The daemon accepts one active polish trigger at a time over its Unix domain socket and reports busy for concurrent requests."
}

ael.Requirement("cursor_near_popup") {
    title = "Cursor-near floating popup"
    statement = "The Hyprland helper computes popup coordinates near the cursor while clamping the window within the active monitor work area."
}

ael.Invariant("single_active_trigger") {
    title = "Exclusive trigger lock"
    statement = "Only one trigger callback runs concurrently until the active session invokes its completion callback."
    category = "consistency"
    scope = [ref.component("ipc")]
}

ael.Invariant("llm_error_fail_fast") {
    title = "Explicit LLM error propagation"
    statement = "Non-2xx responses, malformed SSE payloads, and timeouts return errors instead of partial silent success."
    category = "safety"
    scope = [ref.component("llm")]
}

ael.Component("config") {
    title = "Config loader and validator"
    statement = "Loads TOML settings from disk, applies user-facing defaults, validates bounds, and resolves optional API key env vars."
    runtime = "go_package"
    forbids = [
        ael.Forbid(ref.component("ui")) {
            reason = "Configuration is a leaf package and must not depend on the UI layer."
        }
        ael.Forbid(ref.component("cli")) {
            reason = "Configuration is a leaf package and must not depend on the CLI entry point."
        }
    ]
}

ael.Component("ipc") {
    title = "Unix socket IPC server"
    statement = "Serves JSON-line trigger and ping requests over a Unix domain socket with atomic busy-state deduplication."
    runtime = "go_package"
    satisfies = [ref.requirement("single_active_session")]
    preserves = [ref.invariant("single_active_trigger")]
    forbids = [
        ael.Forbid(ref.component("ui")) {
            reason = "IPC stays independent of UI implementation details."
        }
        ael.Forbid(ref.component("cli")) {
            reason = "IPC is a leaf package and must not depend on the CLI entry point."
        }
    ]
}

ael.Component("llm") {
    title = "OpenAI SSE client"
    statement = "Sends streaming chat completion requests with optional bearer auth and emits delta tokens while propagating HTTP and SSE failures."
    runtime = "go_package"
    preserves = [ref.invariant("llm_error_fail_fast")]
    forbids = [
        ael.Forbid(ref.component("ui")) {
            reason = "The LLM client must stay decoupled from UI state."
        }
        ael.Forbid(ref.component("polish")) {
            reason = "The LLM client is a lower-level transport package consumed by polish."
        }
    ]
}

ael.Component("hypr") {
    title = "Hyprland desktop integration"
    statement = "Interacts with Hyprland dispatchers and clipboard helpers for selection capture, monitor-clamped popup positioning, and pasteback."
    runtime = "go_package"
    uses = [ref.component("config")]
    satisfies = [ref.requirement("cursor_near_popup")]
    forbids = [
        ael.Forbid(ref.component("ui")) {
            reason = "Hyprland integration must not depend on the MyGo window layer."
        }
    ]
}

ael.Component("polish") {
    title = "Polish pipeline"
    statement = "Builds system prompts, chunks long input across natural paragraphs with seam context, invokes streaming LLM calls, and checks fidelity."
    runtime = "go_package"
    uses = [
        ref.component("config")
        ref.component("llm")
    ]
    satisfies = [
        ref.requirement("streaming_polish")
        ref.requirement("fidelity_verification")
    ]
    forbids = [
        ael.Forbid(ref.component("ui")) {
            reason = "Polish logic must stay testable without initializing GTK or MyGo."
        }
    ]
}

ael.Component("ui") {
    title = "MyGo diff window"
    statement = "Renders the floating two-pane read-only diff window, streams progress updates, and executes keyboard actions via Hyprland."
    runtime = "go_package"
    uses = [
        ref.component("config")
        ref.component("hypr")
        ref.component("llm")
        ref.component("polish")
    ]
}

ael.Component("cli") {
    title = "CLI entrypoint"
    statement = "Dispatches daemon, trigger, and check-config subcommands and wires config, IPC, and the UI lifecycle."
    runtime = "go_binary"
    uses = [
        ref.component("config")
        ref.component("ipc")
        ref.component("ui")
    ]
}

ael.Decision("purego_ui_binding") {
    title = "Pure Go native UI integration"
    statement = "Uses MyGo and purego dynamic loading rather than CGo bindings so builds and tests run without GTK development headers."
    rationale = "Keeps local builds and Ubuntu CI fast and header-free while reusing MyGo native GTK 4 and Vulkan rendering."
    governs = [ref.component("ui")]
}

ael.Decision("local_real_integration_tests") {
    title = "Real local HTTP and socket tests"
    statement = "Tests exercise real httptest SSE servers and Unix domain sockets instead of mock interfaces."
    rationale = "Catches framing, timeout, and concurrency behavior directly across package boundaries."
    governs = [
        ref.component("ipc")
        ref.component("llm")
        ref.component("polish")
        ref.component("hypr")
    ]
}

impl.Bind(ref.component("config")) {
    owns = [impl.glob("internal/config/**")]
}

impl.Bind(ref.component("ipc")) {
    owns = [impl.glob("internal/ipc/**")]
}

impl.Bind(ref.component("llm")) {
    owns = [impl.glob("internal/llm/**")]
}

impl.Bind(ref.component("hypr")) {
    owns = [impl.glob("internal/hypr/**")]
}

impl.Bind(ref.component("polish")) {
    owns = [impl.glob("internal/polish/**")]
}

impl.Bind(ref.component("ui")) {
    owns = [impl.glob("internal/ui/**")]
}

impl.Bind(ref.component("cli")) {
    owns = [impl.glob("cmd/hone/**")]
}

impl.Bind(ref.requirement("streaming_polish")) {
    verified_by = [
        impl.symbol("TestShortTextStreamingEndToEnd")
        impl.symbol("TestLongTextChunkingAndSeamContext")
    ]
}

impl.Bind(ref.requirement("fidelity_verification")) {
    verified_by = [
        impl.symbol("TestFidelityAlertsAndCleanPass")
    ]
}

impl.Bind(ref.requirement("single_active_session")) {
    verified_by = [
        impl.symbol("TestIPCTriggerDeduplication")
    ]
}

impl.Bind(ref.requirement("cursor_near_popup")) {
    verified_by = [
        impl.symbol("TestMonitorCursorPositioning")
    ]
}

impl.Bind(ref.invariant("single_active_trigger")) {
    verified_by = [
        impl.symbol("TestIPCTriggerDeduplication")
    ]
}

impl.Bind(ref.invariant("llm_error_fail_fast")) {
    verified_by = [
        impl.symbol("TestLLMErrorHandling")
    ]
}
