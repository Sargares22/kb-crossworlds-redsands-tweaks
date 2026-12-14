package main

// Module "borderless": enables windowed mode (~windowed 1 in game.ini) and configures
// our d3d9.dll proxy (via kbtweak.ini) to strip borders and snap to the full monitor.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"kbtweak/kbdata"
)

var reWindowed = regexp.MustCompile(`(?m)^([ \t]*setf[ \t]+~windowed[ \t]+)([01])([ \t]*\r?$)`)

type proxyConfig struct {
	borderless bool
	shops      bool
}

func readProxyIni(gameDir string) (cfg proxyConfig, exists bool) {
	iniPath := filepath.Join(gameDir, "kbtweak.ini")
	b, err := os.ReadFile(iniPath)
	if err != nil {
		// Legacy layout (before kbtweak.ini): d3d9.dll present without kb_borderless.off
		dllBytes, derr := os.ReadFile(filepath.Join(gameDir, "d3d9.dll"))
		if derr == nil && isOurProxyDLL(dllBytes) {
			_, offErr := os.Stat(filepath.Join(gameDir, "kb_borderless.off"))
			_, shopsErr := os.Stat(filepath.Join(gameDir, "kbshops.exe"))
			return proxyConfig{
				borderless: offErr != nil,
				shops:      shopsErr == nil,
			}, false
		}
		return proxyConfig{}, false
	}
	cfg = proxyConfig{borderless: true, shops: true}
	for _, raw := range strings.Split(string(b), "\n") {
		line := strings.TrimSpace(strings.TrimRight(raw, "\r"))
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "[") {
			continue
		}
		kv := strings.SplitN(line, "=", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(kv[0]))
		v := strings.TrimSpace(kv[1])
		switch k {
		case "borderless":
			cfg.borderless = (v != "0")
		case "shops":
			cfg.shops = (v != "0")
		}
	}
	return cfg, true
}

func writeProxyIni(gameDir string, cfg proxyConfig) error {
	b2i := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	content := fmt.Sprintf("; KBTweaks settings (edit 1/0 to toggle without re-running installer)\r\n[kbtweak]\r\nborderless=%d\r\nshops=%d\r\nlog=1\r\n",
		b2i(cfg.borderless), b2i(cfg.shops))
	return os.WriteFile(filepath.Join(gameDir, "kbtweak.ini"), []byte(content), 0o644)
}

func syncProxyDLL(gameDir string, needBorderless, needShops bool, logFn func(string)) error {
	dllPath := filepath.Join(gameDir, "d3d9.dll")
	iniPath := filepath.Join(gameDir, "kbtweak.ini")
	offPath := filepath.Join(gameDir, "kb_borderless.off")

	// Clean up legacy off-flag if present
	_ = os.Remove(offPath)

	existing, readErr := os.ReadFile(dllPath)
	if readErr == nil && !isOurProxyDLL(existing) {
		if needBorderless || needShops {
			return fmt.Errorf("в папке игры уже лежит сторонняя d3d9.dll (не KBTweaks) — не перезаписываю")
		}
		logFn("прокси d3d9    сторонняя d3d9.dll оставлена без изменений")
		return nil
	}

	if !needBorderless && !needShops {
		removed := false
		if readErr == nil {
			if err := os.Remove(dllPath); err != nil {
				return fmt.Errorf("не удалось удалить d3d9.dll (игра запущена?): %w", err)
			}
			removed = true
		}
		_ = os.Remove(iniPath)
		_ = os.Remove(filepath.Join(gameDir, "kbtweak.log"))
		_ = os.Remove(filepath.Join(gameDir, "expbar.log"))
		if removed {
			logFn("прокси d3d9    d3d9.dll и kbtweak.ini удалены")
		}
		return nil
	}

	// Write or upgrade our clean d3d9.dll
	dllState := "уже актуальна"
	if readErr != nil || string(existing) != string(embeddedProxyDLL) {
		tmp := dllPath + ".kbtweak.tmp"
		if err := os.WriteFile(tmp, embeddedProxyDLL, 0o644); err != nil {
			return fmt.Errorf("запись d3d9.dll: %w", err)
		}
		if err := os.Rename(tmp, dllPath); err != nil {
			os.Remove(tmp)
			return fmt.Errorf("d3d9.dll занята (игра запущена?): %w", err)
		}
		dllState = "обновлена"
		if readErr != nil {
			dllState = "установлена"
		}
	}
	if err := writeProxyIni(gameDir, proxyConfig{borderless: needBorderless, shops: needShops}); err != nil {
		return fmt.Errorf("запись kbtweak.ini: %w", err)
	}
	// Remove old expbar.log if upgrading from legacy build
	_ = os.Remove(filepath.Join(gameDir, "expbar.log"))
	logFn(fmt.Sprintf("прокси d3d9    d3d9.dll (%s), kbtweak.ini (borderless=%v, shops=%v)", dllState, needBorderless, needShops))
	return nil
}

// setGameIniWindowed updates `setf ~windowed 0/1` in game.ini (creating a one-time backup).
func setGameIniWindowed(iniPath, backupDir string, windowed bool) (string, error) {
	if iniPath == "" {
		return "game.ini не найден, пропуск", nil
	}
	src, err := os.ReadFile(iniPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "game.ini ещё не создан (запустите игру 1 раз)", nil
		}
		return "", err
	}
	want := "0"
	if windowed {
		want = "1"
	}
	s := string(src)
	m := reWindowed.FindStringSubmatchIndex(s)
	if m == nil {
		// Append if missing
		nl := "\r\n"
		if !strings.Contains(s, "\r\n") && strings.Contains(s, "\n") {
			nl = "\n"
		}
		if !strings.HasSuffix(s, "\n") && s != "" {
			s += nl
		}
		s += "setf ~windowed " + want + nl
	} else {
		cur := s[m[4]:m[5]]
		if cur == want {
			return "уже ~windowed " + want, nil
		}
		s = s[:m[4]] + want + s[m[5]:]
	}
	if err := backupOnce(iniPath, backupDir, "game.ini"); err != nil {
		return "", err
	}
	tmp := iniPath + ".kbtweak.tmp"
	if err := os.WriteFile(tmp, []byte(s), 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, iniPath); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return "установлено ~windowed " + want, nil
}

func isBorderlessInstalled(gameDir string) bool {
	dllBytes, err := os.ReadFile(filepath.Join(gameDir, "d3d9.dll"))
	if err != nil || !isOurProxyDLL(dllBytes) {
		return false
	}
	cfg, _ := readProxyIni(gameDir)
	return cfg.borderless
}

func checkGameIniWindowed() string {
	p := kbdata.GameIniPath()
	b, err := os.ReadFile(p)
	if err != nil {
		return "нет game.ini"
	}
	if m := reWindowed.FindStringSubmatch(string(b)); m != nil {
		return "~windowed " + m[2]
	}
	return "~windowed не задан"
}
