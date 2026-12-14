//go:build windows

package kbdata

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

var (
	shell32DLL            = syscall.NewLazyDLL("shell32.dll")
	procSHGetFolderPathW  = shell32DLL.NewProc("SHGetFolderPathW")
)

const csidlPersonal = 0x0005

// DocumentsDir returns the user's real Windows Documents folder via SHGetFolderPathW.
func DocumentsDir() string {
	var buf [syscall.MAX_PATH]uint16
	r, _, _ := procSHGetFolderPathW.Call(0, csidlPersonal, 0, 0, uintptr(unsafe.Pointer(&buf[0])))
	if r == 0 {
		if s := syscall.UTF16ToString(buf[:]); s != "" {
			return s
		}
	}
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return filepath.Join(h, "Documents")
	}
	return ""
}

// UserConfigDir returns Documents\My Games\Kings Bounty Crossworlds.
func UserConfigDir() string {
	docs := DocumentsDir()
	if docs == "" {
		return ""
	}
	return filepath.Join(docs, "My Games", "Kings Bounty Crossworlds")
}

// SaveDir returns the save folder ($save).
func SaveDir() string {
	dir := UserConfigDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "$save")
}

// GameIniPath returns Documents\My Games\Kings Bounty Crossworlds\game.ini.
func GameIniPath() string {
	dir := UserConfigDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "game.ini")
}

// IsGameDir checks whether dir contains kb.exe.
func IsGameDir(dir string) bool {
	if dir == "" {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, "kb.exe"))
	return err == nil && !st.IsDir()
}

var reVdfPath = regexp.MustCompile(`"path"\s+"([^"]+)"`)

// DetectGameDir tries exe folder, Steam registry + libraryfolders.vdf, and common paths.
func DetectGameDir() string {
	if exe, err := os.Executable(); err == nil {
		if d := filepath.Dir(exe); IsGameDir(d) {
			return d
		}
	}

	// 1. Direct Steam App 63910 Uninstall entry
	for _, keyPath := range []string{
		`SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\Steam App 63910`,
		`SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\Steam App 63910`,
	} {
		if k, err := registry.OpenKey(registry.LOCAL_MACHINE, keyPath, registry.QUERY_VALUE); err == nil {
			loc, _, err := k.GetStringValue("InstallLocation")
			k.Close()
			if err == nil && IsGameDir(loc) {
				return loc
			}
		}
	}

	// 2. SteamPath + libraryfolders.vdf
	var steamRoots []string
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam`, registry.QUERY_VALUE); err == nil {
		if sp, _, err := k.GetStringValue("SteamPath"); err == nil && sp != "" {
			steamRoots = append(steamRoots, filepath.Clean(sp))
		}
		k.Close()
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Valve\Steam`, registry.QUERY_VALUE); err == nil {
		if sp, _, err := k.GetStringValue("InstallPath"); err == nil && sp != "" {
			steamRoots = append(steamRoots, filepath.Clean(sp))
		}
		k.Close()
	}

	const sub = `steamapps\common\Kings Bounty Crossworlds`
	for _, root := range steamRoots {
		if p := filepath.Join(root, sub); IsGameDir(p) {
			return p
		}
		vdf, err := os.ReadFile(filepath.Join(root, "steamapps", "libraryfolders.vdf"))
		if err != nil {
			continue
		}
		for _, m := range reVdfPath.FindAllSubmatch(vdf, -1) {
			lib := strings.ReplaceAll(string(m[1]), `\\`, `\`)
			if p := filepath.Join(lib, sub); IsGameDir(p) {
				return p
			}
		}
	}

	// 3. Common fallback paths across C:..G:
	for _, drive := range []string{"C:", "D:", "E:", "F:", "G:"} {
		for _, rel := range []string{
			`Program Files (x86)\Steam\` + sub,
			`Program Files\Steam\` + sub,
			`SteamLibrary\` + sub,
			`Games\Kings Bounty Crossworlds`,
		} {
			if p := filepath.Join(drive+`\`, rel); IsGameDir(p) {
				return p
			}
		}
	}
	return ""
}
