package main

// Module "redsands": installs Red Sands from red_sands.zip (if present next to kbtweak.exe)
// and adapts it for the current Steam version of King's Bounty: Crossworlds:
//   - data\app.ini: sets ~sessionadd "red_sands"
//   - data\default.ini: setf ~r_shadowmap_landscape 1 (landscape shadows)
//   - sessions\red_sands\red_sands_ses.kfs -> config/camera.txt: DIST=20, DIST_MAX=36

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	redSandsAppIniTarget     = target{"Steam-запуск (data/app.ini)", "", `data\app.ini`}
	redSandsDefaultIniTarget = target{"тени ландшафта (default.ini)", "", `data\default.ini`}
	redSandsCameraTarget     = target{"камера (Красные пески)", `sessions\red_sands\red_sands_ses.kfs`, "config/camera.txt"}

	reSessionAdd      = regexp.MustCompile(`(?m)^([ \t]*sets[ \t]+~sessionadd[ \t]+")([^"]*)("[ \t]*\r?$)`)
	reShadowLandscape = regexp.MustCompile(`(?m)^([ \t]*setf[ \t]+~r_shadowmap_landscape[ \t]+)([01])([ \t]*\r?$)`)
	reCamDist         = regexp.MustCompile(`(?m)^(DIST=)(\d+)([^\r\n]*)`)
	reCamDistMax      = regexp.MustCompile(`(?m)^(DIST_MAX=)(\d+)([^\r\n]*)`)
)

// findRedSandsPack looks for red_sands.zip next to kbtweak.exe or in the current directory.
func findRedSandsPack(override string) string {
	if override != "" {
		if st, err := os.Stat(override); err == nil && !st.IsDir() {
			return override
		}
		return ""
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "red_sands.zip"))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "red_sands.zip"))
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func isAllowedPackPath(rel string) bool {
	norm := strings.ToLower(strings.ReplaceAll(rel, `\`, `/`))
	if strings.HasPrefix(norm, "/") || strings.Contains(norm, "..") {
		return false
	}
	return strings.HasPrefix(norm, "sessions/red_sands/") || norm == "data/mods/textures.sub"
}

// installRedSandsPack extracts missing Red Sands files from packPath into gameDir safely.
func installRedSandsPack(gameDir, backupDir, packPath string, logFn func(string)) error {
	r, err := zip.OpenReader(packPath)
	if err != nil {
		return fmt.Errorf("не удалось открыть %s: %w", filepath.Base(packPath), err)
	}
	defer r.Close()

	absGame, err := filepath.Abs(gameDir)
	if err != nil {
		return err
	}
	extracted := 0
	skipped := 0
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if !isAllowedPackPath(f.Name) {
			return fmt.Errorf("неожиданный путь в архиве %s: %s", filepath.Base(packPath), f.Name)
		}
		rel := filepath.FromSlash(f.Name)
		dst := filepath.Join(absGame, rel)
		absDst, err := filepath.Abs(dst)
		if err != nil || !strings.HasPrefix(strings.ToLower(absDst), strings.ToLower(absGame+string(os.PathSeparator))) {
			return fmt.Errorf("небезопасный путь в архиве: %s", f.Name)
		}

		// Do not overwrite already-installed files (preserves existing kbtweak patches and avoids rewriting 296 MB).
		if st, err := os.Stat(absDst); err == nil && st.Size() > 0 {
			skipped++
			continue
		}

		if err := os.MkdirAll(filepath.Dir(absDst), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		tmp := absDst + ".kbtweak.tmp"
		out, err := os.Create(tmp)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		closeErr := out.Close()
		rc.Close()
		if copyErr != nil || closeErr != nil {
			os.Remove(tmp)
			if copyErr != nil {
				return copyErr
			}
			return closeErr
		}
		if err := os.Rename(tmp, absDst); err != nil {
			os.Remove(tmp)
			return fmt.Errorf("файл занят %s: %w", rel, err)
		}
		extracted++
	}
	if extracted > 0 {
		logFn(fmt.Sprintf("%-14s %-32s распаковано файлов: %d (пропущено: %d)", "Красные пески", filepath.Base(packPath), extracted, skipped))
	} else {
		logFn(fmt.Sprintf("%-14s %-32s файлы мода уже установлены (%d)", "Красные пески", filepath.Base(packPath), skipped))
	}
	return nil
}

func patchAppIni(src []byte) ([]byte, bool, error) {
	s := string(src)
	m := reSessionAdd.FindStringSubmatchIndex(s)
	if m == nil {
		nl := "\r\n"
		if !strings.Contains(s, "\r\n") && strings.Contains(s, "\n") {
			nl = "\n"
		}
		if !strings.HasSuffix(s, "\n") && s != "" {
			s += nl
		}
		s += `sets ~sessionadd "red_sands"` + nl
		return []byte(s), true, nil
	}
	if strings.EqualFold(s[m[4]:m[5]], "red_sands") {
		return src, false, nil
	}
	out := s[:m[4]] + "red_sands" + s[m[5]:]
	return []byte(out), true, nil
}

func unpatchAppIni(src []byte) ([]byte, bool, error) {
	s := string(src)
	m := reSessionAdd.FindStringSubmatchIndex(s)
	if m == nil || !strings.EqualFold(s[m[4]:m[5]], "red_sands") {
		return src, false, nil
	}
	out := s[:m[4]] + s[m[5]:]
	return []byte(out), true, nil
}

func patchDefaultIni(src []byte) ([]byte, bool, error) {
	s := string(src)
	m := reShadowLandscape.FindStringSubmatchIndex(s)
	if m == nil {
		return src, false, nil
	}
	if s[m[4]:m[5]] == "1" {
		return src, false, nil
	}
	out := s[:m[4]] + "1" + s[m[5]:]
	return []byte(out), true, nil
}

func unpatchDefaultIni(src []byte) ([]byte, bool, error) {
	s := string(src)
	m := reShadowLandscape.FindStringSubmatchIndex(s)
	if m == nil || s[m[4]:m[5]] == "0" {
		return src, false, nil
	}
	out := s[:m[4]] + "0" + s[m[5]:]
	return []byte(out), true, nil
}

func patchRedSandsCamera(src []byte) ([]byte, bool, error) {
	s := string(src)
	changed := false
	if m := reCamDist.FindStringSubmatchIndex(s); m != nil && s[m[4]:m[5]] != "20" {
		s = s[:m[4]] + "20" + s[m[5]:]
		changed = true
	}
	if m := reCamDistMax.FindStringSubmatchIndex(s); m != nil && s[m[4]:m[5]] != "36" {
		s = s[:m[4]] + "36" + s[m[5]:]
		changed = true
	}
	if !changed {
		return src, false, nil
	}
	return []byte(s), true, nil
}

func unpatchRedSandsCamera(src []byte) ([]byte, bool, error) {
	s := string(src)
	changed := false
	if m := reCamDist.FindStringSubmatchIndex(s); m != nil && s[m[4]:m[5]] == "20" {
		s = s[:m[4]] + "18" + s[m[5]:]
		changed = true
	}
	if m := reCamDistMax.FindStringSubmatchIndex(s); m != nil && s[m[4]:m[5]] == "36" {
		s = s[:m[4]] + "18" + s[m[5]:]
		changed = true
	}
	if !changed {
		return src, false, nil
	}
	return []byte(s), true, nil
}

func isRedSandsFilesPresent(gameDir string) bool {
	_, err := os.Stat(filepath.Join(gameDir, `sessions\red_sands\red_sands_ses.kfs`))
	return err == nil
}

func isRedSandsAdapted(gameDir string) bool {
	if !isRedSandsFilesPresent(gameDir) {
		return false
	}
	b, err := os.ReadFile(filepath.Join(gameDir, `data\app.ini`))
	if err != nil {
		return false
	}
	return bytes.Contains(bytes.ToLower(b), []byte(`~sessionadd "red_sands"`))
}
