package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cnife/hone/internal/config"
	"github.com/cnife/hone/internal/ipc"
	"github.com/cnife/hone/internal/ui"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: hone <daemon|trigger|check-config>")
		os.Exit(2)
	}

	switch os.Args[1] {
	case "daemon":
		if err := runDaemon(); err != nil {
			fmt.Fprintf(os.Stderr, "hone daemon: %v\n", err)
			os.Exit(1)
		}
	case "trigger":
		if err := runTrigger(); err != nil {
			fmt.Fprintf(os.Stderr, "hone trigger: %v\n", err)
			os.Exit(1)
		}
	case "check-config":
		if err := runCheckConfig(); err != nil {
			fmt.Fprintf(os.Stderr, "hone check-config: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand: %s\nusage: hone <daemon|trigger|check-config>\n", os.Args[1])
		os.Exit(2)
	}
}

func runDaemon() error {
	path, err := config.DefaultPath()
	if err != nil {
		return err
	}
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	srv := ipc.NewServer(ipc.DefaultSocketPath())
	app := ui.NewApp(cfg)
	return app.Run(func(triggerFn func(done func())) {
		go func() {
			if err := srv.Start(ctx, triggerFn); err != nil {
				fmt.Fprintf(os.Stderr, "hone ipc: %v\n", err)
				os.Exit(1)
			}
		}()
	})
}

func runTrigger() error {
	resp, err := ipc.Trigger(ipc.DefaultSocketPath(), 2*time.Second)
	if err != nil {
		return err
	}
	if resp.Status == "error" {
		return fmt.Errorf("%s", resp.Message)
	}
	return nil
}

func runCheckConfig() error {
	path, err := config.DefaultPath()
	if err != nil {
		return err
	}
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err != nil {
		fmt.Printf("config: %s (absent, using defaults)\n", path)
	} else {
		fmt.Printf("config: %s (ok)\n", path)
	}
	fmt.Printf("base_url: %s\nmodel: %s\nreasoning_effort: %s\napi_key_env: %s\n", cfg.API.BaseURL, cfg.API.Model, cfg.API.ReasoningEffort, cfg.API.APIKeyEnv)
	key, err := config.ResolveAPIKey(cfg.API)
	if err != nil {
		return err
	}
	if key == "" {
		fmt.Println("api_key: not required")
	} else {
		fmt.Println("api_key: present")
	}
	return nil
}
