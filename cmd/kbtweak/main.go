// kbtweak: modular installer for Red Sands (Steam adaptation) + QoL tweaks
// for King's Bounty: Crossworlds.
//
// Double-click (no flags): opens the native Windows GUI installer with module checkboxes.
// CLI usage:
//   kbtweak -check [-game DIR] [-pack red_sands.zip]
//   kbtweak -apply [-only redsands,upgrade,exp,shops,borderless] [-game DIR] [-pack red_sands.zip]
//   kbtweak -uninstall [-game DIR]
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
		return
	}
	if r, _, _ := procAttachConsole.Call(attachParentProcess); r != 0 {
		if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			os.Stdout = f
			os.Stderr = f
		}
	}
}

func parseSelection(only string, canRedSands bool) (Selection, error) {
	only = strings.TrimSpace(strings.ToLower(only))
	if only == "" || only == "all" {
		return Selection{
			RedSands:   canRedSands,
			Upgrade:    true,
			CombatExp:  canRedSands,
			Shops:      true,
			Borderless: true,
		}, nil
	}
	var sel Selection
	for _, part := range strings.Split(only, ",") {
		p := strings.TrimSpace(part)
		switch p {
		case "":
		case "redsands", "red_sands", "rs":
			sel.RedSands = true
		case "upgrade", "upgrades":
			sel.Upgrade = true
		case "exp", "combat_exp":
			sel.CombatExp = true
		case "shops", "shop":
			sel.Shops = true
		case "borderless", "windowed":
			sel.Borderless = true
		default:
			return Selection{}, fmt.Errorf("неизвестный модуль %q (допустимо: redsands, upgrade, exp, shops, borderless, all)", p)
		}
	}
	return sel, nil
}

func main() {
	game := flag.String("game", "", "папка игры (по умолчанию определяется автоматически)")
	backup := flag.String("backup", "", "папка резервных копий (по умолчанию <game>\\kbtweak_backup)")
	pack := flag.String("pack", "", "путь к архиву red_sands.zip (по умолчанию ищется рядом с kbtweak.exe)")
	check := flag.Bool("check", false, "проверить статус без изменений (CLI)")
	apply := flag.Bool("apply", false, "применить выбранные модули (CLI)")
	uninstall := flag.Bool("uninstall", false, "удалить все модули и отключить Красные пески (CLI)")
	only := flag.String("only", "all", "список модулей для -apply: redsands,upgrade,exp,shops,borderless или all")
	flag.Parse()

	gameDir := *game
	if gameDir == "" {
		gameDir = kbdata.DetectGameDir()
	}
	packPath := findRedSandsPack(*pack)

	if !*check && !*apply && !*uninstall {
		os.Exit(runGUI(gameDir, *backup, packPath))
	}

	attachParentConsoleIfNeeded()
	logFn := func(line string) { fmt.Println(line) }

	switch {
	case *check:
		if !RunCheck(gameDir, packPath, logFn) {
			os.Exit(1)
		}
	case *uninstall:
		if !RunUninstall(gameDir, *backup, logFn) {
			os.Exit(1)
		}
	case *apply:
		_, hasRS := DetectCampaigns(gameDir)
		sel, err := parseSelection(*only, hasRS || packPath != "")
		if err != nil {
			fmt.Fprintln(os.Stderr, "ОШИБКА:", err)
			os.Exit(2)
		}
		if !RunApply(gameDir, *backup, packPath, sel, logFn) {
			os.Exit(1)
		}
	}
}
