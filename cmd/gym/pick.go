package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/medunes/gym/internal/agent"
	"github.com/medunes/gym/internal/pick"
	"github.com/medunes/gym/internal/source"
	"github.com/medunes/gym/internal/tui"
	"github.com/medunes/gym/internal/ui"
)

func cmdTUI(ctx context.Context, args []string) error {
	for _, a := range args {
		if !source.IsClaudeAIExport(a) {
			return fmt.Errorf("%q is not a Claude app export (other sessions are found on their own)", a)
		}
	}
	if !isTTY() {
		return errors.New("gym's interface needs a terminal; scripts use gym scan")
	}
	env := pick.Env{Ctx: ctx, Cfg: agent.LoadConfig(), Clip: tui.DetectClipboard(), Exports: args, MDStyle: ui.MarkdownStyle()}
	return ui.Run(ctx, pick.New(env))
}

func cmdImport(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: gym import EXPORT... (a Claude app export: .zip, its folder, or conversations.json)")
	}
	for _, a := range args {
		dst, n, err := source.ImportExport(a)
		if err != nil {
			return err
		}
		fmt.Printf("imported %d chats → %s\n", n, dst)
	}
	return nil
}
