package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/liliang-cn/tagit/internal/api"
)

func runUI(ctx context.Context, args []string) error {
	noOpen := false
	for _, a := range args {
		switch a {
		case "--no-open", "--url":
			noOpen = true
		case "-h", "--help":
			fmt.Println("tagit ui usage:")
			fmt.Println("  tagit ui [--no-open]")
			fmt.Println("Opens the TagIt Web Console hosted by tagitd.")
			return nil
		default:
			return fmt.Errorf("unknown flag for ui: %s", a)
		}
	}

	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	client := api.NewClient(wd)
	if !client.Available() {
		return fmt.Errorf("tagitd is not running; start it with \"tagit start\" first")
	}
	uiURL := client.UIURL()
	if uiURL == "" {
		if st, err := client.Status(ctx); err == nil {
			uiURL = strings.TrimSpace(st.UIURL)
		}
	}
	if uiURL == "" {
		return fmt.Errorf("tagitd Web UI is disabled (start tagitd without --ui-addr off)")
	}
	fmt.Println(uiURL)
	if noOpen {
		return nil
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", uiURL).Start()
	case "windows":
		return exec.Command("cmd", "/c", "start", uiURL).Start()
	default:
		return exec.Command("xdg-open", uiURL).Start()
	}
}
