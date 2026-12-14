package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"kbtweak/kbdata"
)

// Selection specifies which KBTweaks modules should be enabled.
type Selection struct {
	Upgrade    bool
	CombatExp  bool
	Shops      bool
	Borderless bool
}

func defaultBackupDir(gameDir string) string {
	return filepath.Join(gameDir, "kbtweak_backup")
}

// DetectCampaigns returns human-readable names of campaigns found in gameDir.
func DetectCampaigns(gameDir string) (campaigns []string, hasRedSands bool) {
	checks := []struct {
		name string
		rel  string
		rs   bool
	}{
		{"Принцесса", `sessions\addon\ses.kfs`, false},
		{"Орки", `sessions\orcs\orcs.kfs`, false},
		{"Чемпион", `sessions\champion\champion.kfs`, false},
		{"Защитник", `sessions\defender\defender.kfs`, false},
		{"Красные пески", `sessions\red_sands\red_sands_ses.kfs`, true},
		{"Princess Rise", `sessions\princess_rise\scripts\items_hint.lua`, false},
	}
	for _, c := range checks {
		if _, err := os.Stat(filepath.Join(gameDir, c.rel)); err == nil {
			campaigns = append(campaigns, c.name)
			if c.rs {
				hasRedSands = true
			}
		}
	}
	return campaigns, hasRedSands
}

// DetectInstalled checks which modules are currently installed in gameDir.
// Returns (installed, anyInstalled).
func DetectInstalled(gameDir string) (Selection, bool) {
	var sel Selection
	// Upgrade: check first available items_hint.lua
	for _, t := range upgradeTargets {
		if b, err := readTarget(gameDir, t); err == nil {
			if bytes.Contains(b, []byte(upgradeMarker)) {
				sel.Upgrade = true
			}
			break
		}
	}
	// CombatExp: check Red Sands exp_system.lua
	if b, err := readTarget(gameDir, combatExpSysTarget); err == nil {
		if bytes.Contains(b, []byte(combatExpPrefix)) {
			sel.CombatExp = true
		}
	}
	// Shops: check items_hint.lua OR kbshops.exe
	for _, t := range upgradeTargets {
		if b, err := readTarget(gameDir, t); err == nil {
			if bytes.Contains(b, []byte("-- kbtweak:shops")) {
				sel.Shops = true
			}
			break
		}
	}
	// Borderless: check d3d9.dll + kbtweak.ini
	sel.Borderless = isBorderlessInstalled(gameDir)

	any := sel.Upgrade || sel.CombatExp || sel.Shops || sel.Borderless
	return sel, any
}

// RunCheck inspects all 4 modules without modifying anything.
func RunCheck(gameDir string, logFn func(string)) bool {
	if !kbdata.IsGameDir(gameDir) {
		logFn("ОШИБКА: в указанной папке не найден kb.exe")
		return false
	}
	ok := true
	run := func(label string, t target, fn patchFunc) {
		st, err := applyTarget(gameDir, "", t, true, fn, "поставлено", "уже стоит", "не стоит")
		if err != nil {
			ok = false
			st = "ОШИБКА: " + err.Error()
		}
		logFn(fmt.Sprintf("%-14s %-32s %s", label, t.name, st))
	}
	for _, t := range upgradeTargets {
		run("улучшения", t, patchUpgradeLua)
	}
	for _, t := range upgradeTargets {
		run("магазины", t, patchShopLua)
	}
	keys := loadShopKeysFrom(gameDir)
	defined := collectShopDefinedHints(gameDir)
	for i, t := range shopLngTargets {
		run("магазины", t, patchShopLng(i == 1, keys, defined))
	}
	for _, t := range bigmapTargets {
		run("магазины", t, patchBigmapLng)
	}
	run("опыт в бою", combatExpSysTarget, patchCombatExpSys)
	run("опыт в бою", combatExpArenaTarget, patchCombatExpArena)
	run("опыт в бою", combatExpHintTarget, patchCombatExpHint)
	run("опыт в бою", combatExpAddonHintTarget, patchCombatExpHint)
	run("опыт в бою", combatExpMassTarget, patchCombatExpMassHint)
	run("опыт в бою", combatExpLngTarget, patchCombatExpLng)

	// Proxy DLL / Borderless status
	dllStatus := "не стоит"
	if b, err := os.ReadFile(filepath.Join(gameDir, "d3d9.dll")); err == nil {
		if isOurProxyDLL(b) {
			cfg, hasIni := readProxyIni(gameDir)
			src := "kbtweak.ini"
			if !hasIni {
				src = "старая версия"
			}
			dllStatus = fmt.Sprintf("стоит (%s: borderless=%v, shops=%v)", src, cfg.borderless, cfg.shops)
		} else {
			dllStatus = "сторонняя d3d9.dll"
		}
	}
	logFn(fmt.Sprintf("%-14s %-32s %s", "прокси d3d9", "d3d9.dll", dllStatus))
	logFn(fmt.Sprintf("%-14s %-32s %s", "без рамок", "game.ini", checkGameIniWindowed()))
	return ok
}

// RunApply enables checked modules and cleanly disables unchecked modules.
func RunApply(gameDir, backupDir string, sel Selection, logFn func(string)) bool {
	if !kbdata.IsGameDir(gameDir) {
		logFn("ОШИБКА: в указанной папке не найден kb.exe")
		return false
	}
	if isGameRunning() {
		logFn("ОШИБКА: игра (kb.exe) сейчас запущена. Закройте игру и попробуйте снова.")
		return false
	}
	if backupDir == "" {
		backupDir = defaultBackupDir(gameDir)
	}
	prevBorderless := isBorderlessInstalled(gameDir)

	ok := true
	applyOrRemove := func(label string, enable bool, t target, patchFn, unpatchFn patchFunc) {
		var st string
		var err error
		if enable {
			st, err = applyTarget(gameDir, backupDir, t, false, patchFn, "поставлено", "уже стоит", "")
		} else {
			st, err = applyTarget(gameDir, backupDir, t, false, unpatchFn, "удалено", "не стоит", "")
		}
		if err != nil {
			ok = false
			st = "ОШИБКА: " + err.Error()
		}
		logFn(fmt.Sprintf("%-14s %-32s %s", label, t.name, st))
	}

	// 1. Item upgrades
	for _, t := range upgradeTargets {
		applyOrRemove("улучшения", sel.Upgrade, t, patchUpgradeLua, unpatchUpgradeLua)
	}

	// 2. Shops (deploy kbshops.exe first when enabling so kbshops_data.lua exists for missing hints)
	if sel.Shops {
		if err := deployKBShops(gameDir, logFn); err != nil {
			ok = false
			logFn("магазины       ОШИБКА: " + err.Error())
		}
	}
	for _, t := range upgradeTargets {
		applyOrRemove("магазины", sel.Shops, t, patchShopLua, unpatchShopLua)
	}
	if sel.Shops {
		keys := loadShopKeysFrom(gameDir)
		defined := collectShopDefinedHints(gameDir)
		for i, t := range shopLngTargets {
			applyOrRemove("магазины", true, t, patchShopLng(i == 1, keys, defined), unpatchShopLng)
		}
	} else {
		for _, t := range shopLngTargets {
			applyOrRemove("магазины", false, t, nil, unpatchShopLng)
		}
	}
	for _, t := range bigmapTargets {
		applyOrRemove("магазины", sel.Shops, t, patchBigmapLng, unpatchBigmapLng)
	}
	if !sel.Shops {
		if err := removeKBShops(gameDir, logFn); err != nil {
			ok = false
			logFn("магазины       ОШИБКА: " + err.Error())
		}
	}

	// 3. Combat XP
	expPairs := []struct {
		t   target
		p   patchFunc
		unp patchFunc
	}{
		{combatExpSysTarget, patchCombatExpSys, unpatchCombatExpSys},
		{combatExpArenaTarget, patchCombatExpArena, unpatchCombatExpArena},
		{combatExpHintTarget, patchCombatExpHint, unpatchCombatExpHint},
		{combatExpAddonHintTarget, patchCombatExpHint, unpatchCombatExpHint},
		{combatExpMassTarget, patchCombatExpMassHint, unpatchCombatExpMassHint},
		{combatExpLngTarget, patchCombatExpLng, unpatchCombatExpLng},
	}
	for _, ep := range expPairs {
		applyOrRemove("опыт в бою", sel.CombatExp, ep.t, ep.p, ep.unp)
	}

	// 4. Borderless & proxy DLL
	if sel.Borderless {
		st, err := setGameIniWindowed(kbdata.GameIniPath(), backupDir, true)
		if err != nil {
			ok = false
			st = "ОШИБКА: " + err.Error()
		}
		logFn(fmt.Sprintf("%-14s %-32s %s", "без рамок", "game.ini", st))
	} else if prevBorderless {
		// Only reset ~windowed 0 if borderless was previously enabled by KBTweaks
		st, err := setGameIniWindowed(kbdata.GameIniPath(), backupDir, false)
		if err != nil {
			ok = false
			st = "ОШИБКА: " + err.Error()
		}
		logFn(fmt.Sprintf("%-14s %-32s %s", "без рамок", "game.ini", st))
	}

	if err := syncProxyDLL(gameDir, sel.Borderless, sel.Shops, logFn); err != nil {
		ok = false
		logFn("прокси d3d9    ОШИБКА: " + err.Error())
	}

	if ok {
		logFn("— Готово без ошибок.")
	} else {
		logFn("— Завершено с ошибками (см. выше).")
	}
	return ok
}

// RunUninstall disables all modules, removes helper files, and resets ~windowed 0.
func RunUninstall(gameDir, backupDir string, logFn func(string)) bool {
	if !kbdata.IsGameDir(gameDir) {
		logFn("ОШИБКА: в указанной папке не найден kb.exe")
		return false
	}
	if isGameRunning() {
		logFn("ОШИБКА: игра (kb.exe) сейчас запущена. Закройте игру и попробуйте снова.")
		return false
	}
	if backupDir == "" {
		backupDir = defaultBackupDir(gameDir)
	}
	ok := RunApply(gameDir, backupDir, Selection{}, logFn)
	// Ensure ~windowed 0 is restored even if d3d9.dll was already removed manually.
	if st, err := setGameIniWindowed(kbdata.GameIniPath(), backupDir, false); err == nil && !strings.HasPrefix(st, "уже") {
		logFn(fmt.Sprintf("%-14s %-32s %s", "без рамок", "game.ini", st))
	}
	return ok
}
