// kbtweak: modular QoL installer for King's Bounty: Crossworlds.
//
// Double-click (no flags): opens the native Windows GUI installer with module checkboxes.
// CLI usage:
//   kbtweak -check [-game DIR]
//   kbtweak -apply [-only upgrade,exp,shops,borderless] [-game DIR] [-backup DIR]
//   kbtweak -uninstall [-game DIR] [-backup DIR]
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"syscall"

	"kbtweak/kbdata"
)

var (
	procAttachConsole = syscall.NewLazyDLL("kernel32.dll").NewProc("AttachConsole")
	procGetStdHandle  = syscall.NewLazyDLL("kernel32.dll").NewProc("GetStdHandle")
)

func attachParentConsoleIfNeeded() {
	const stdOutputHandle = ^uintptr(10) // -11 (STD_OUTPUT_HANDLE)
	const attachParentProcess = ^uintptr(0)
	h, _, _ := procGetStdHandle.Call(stdOutputHandle)
	if h != 0 && h != ^uintptr(0) {
		// Stdout is already valid (e.g. redirected/piped by PowerShell or CI)
		return
	}
	if r, _, _ := procAttachConsole.Call(attachParentProcess); r != 0 {
		if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			os.Stdout = f
			os.Stderr = f
		}
	}
}

func parseSelection(only string, hasRedSands bool) (Selection, error) {
	only = strings.TrimSpace(strings.ToLower(only))
	if only == "" || only == "all" {
		return Selection{
			Upgrade:    true,
			CombatExp:  hasRedSands,
			Shops:      true,
			Borderless: true,
		}, nil
	}
	var sel Selection
	for _, part := range strings.Split(only, ",") {
		p := strings.TrimSpace(part)
		switch p {
		case "":
		case "upgrade", "upgrades":
			sel.Upgrade = true
		case "exp", "combat_exp":
			sel.CombatExp = true
		case "shops", "shop":
			sel.Shops = true
		case "borderless", "windowed":
			sel.Borderless = true
		default:
			return Selection{}, fmt.Errorf("неизвестный модуль %q (допустимо: upgrade, exp, shops, borderless, all)", p)
		}
	}
	return sel, nil
}

func main() {
	game := flag.String("game", "", "папка игры (по умолчанию определяется автоматически)")
	backup := flag.String("backup", "", "папка резервных копий (по умолчанию <game>\\kbtweak_backup)")
	check := flag.Bool("check", false, "проверить статус без изменений (CLI)")
	apply := flag.Bool("apply", false, "применить выбранные модули (CLI)")
	uninstall := flag.Bool("uninstall", false, "удалить все модули KBTweaks (CLI)")
	only := flag.String("only", "all", "список модулей для -apply: upgrade,exp,shops,borderless или all")
	flag.Parse()

	gameDir := *game
	if gameDir == "" {
		gameDir = kbdata.DetectGameDir()
	}

	if !*check && !*apply && !*uninstall {
		os.Exit(runGUI(gameDir, *backup))
	}

	attachParentConsoleIfNeeded()
	logFn := func(line string) { fmt.Println(line) }

	switch {
	case *check:
		if !RunCheck(gameDir, logFn) {
			os.Exit(1)
		}
	case *uninstall:
		if !RunUninstall(gameDir, *backup, logFn) {
			os.Exit(1)
		}
	case *apply:
		_, hasRS := DetectCampaigns(gameDir)
		sel, err := parseSelection(*only, hasRS)
		if err != nil {
			fmt.Fprintln(os.Stderr, "ОШИБКА:", err)
			os.Exit(2)
		}
		if !RunApply(gameDir, *backup, sel, logFn) {
			os.Exit(1)
		}
	}
}
