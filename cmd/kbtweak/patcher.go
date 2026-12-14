package main

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// target describes one file inside a .kfs archive or a loose file relative to the game folder.
type target struct {
	name  string // campaign label for logs
	kfs   string // archive path relative to game dir ("" for loose file)
	entry string // entry inside the archive, or loose file path relative to game dir
}

type patchFunc func(src []byte) (out []byte, changed bool, err error)

// isGameRunning returns true if kb.exe is currently running.
func isGameRunning() bool {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return false
	}
	for {
		name := windows.UTF16ToString(pe.ExeFile[:])
		if strings.EqualFold(name, "kb.exe") {
			return true
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return false
}

// readTarget returns the current content of a target file (loose or inside a .kfs).
func readTarget(game string, t target) ([]byte, error) {
	if t.kfs == "" {
		return os.ReadFile(filepath.Join(game, t.entry))
	}
	r, err := zip.OpenReader(filepath.Join(game, t.kfs))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	for _, f := range r.File {
		if strings.EqualFold(f.Name, t.entry) {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(rc)
		}
	}
	return nil, fmt.Errorf("%s not in archive", t.entry)
}

// backupOnce copies src to backupDir/rel if that backup does not already exist.
func backupOnce(src, backupDir, rel string) error {
	if backupDir == "" {
		return nil
	}
	dst := filepath.Join(backupDir, rel)
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

func applyTarget(game, backupDir string, t target, check bool, patch patchFunc, doneWord, noopWord, canDoWord string) (string, error) {
	if t.kfs == "" {
		return doLoose(game, backupDir, t, check, patch, doneWord, noopWord, canDoWord)
	}
	return doKfs(game, backupDir, t, check, patch, doneWord, noopWord, canDoWord)
}

func doLoose(game, backupDir string, t target, check bool, patch patchFunc, doneWord, noopWord, canDoWord string) (string, error) {
	p := filepath.Join(game, t.entry)
	src, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return "нет кампании, пропуск", nil
		}
		return "", err
	}
	out, changed, err := patch(src)
	if err != nil {
		return "", err
	}
	if !changed {
		return noopWord, nil
	}
	if check {
		return canDoWord, nil
	}
	if err := backupOnce(p, backupDir, t.entry); err != nil {
		return "", err
	}
	tmp := p + ".kbtweak.tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return doneWord, nil
}

func doKfs(game, backupDir string, t target, check bool, patch patchFunc, doneWord, noopWord, canDoWord string) (string, error) {
	p := filepath.Join(game, t.kfs)
	r, err := zip.OpenReader(p)
	if err != nil {
		if os.IsNotExist(err) {
			return "нет кампании, пропуск", nil
		}
		return "", err
	}
	var src []byte
	for _, f := range r.File {
		if strings.EqualFold(f.Name, t.entry) {
			rc, err := f.Open()
			if err != nil {
				r.Close()
				return "", err
			}
			src, err = io.ReadAll(rc)
			rc.Close()
			if err != nil {
				r.Close()
				return "", err
			}
			break
		}
	}
	if src == nil {
		r.Close()
		return "", fmt.Errorf("%s not in archive", t.entry)
	}
	out, changed, err := patch(src)
	if err != nil || !changed || check {
		r.Close()
		if err != nil {
			return "", err
		}
		if !changed {
			return noopWord, nil
		}
		return canDoWord, nil
	}

	tmp := p + ".kbtweak.tmp"
	if err := rewriteKfs(r, tmp, t.entry, out); err != nil {
		r.Close()
		os.Remove(tmp)
		return "", err
	}
	r.Close()
	if err := verifyKfs(p, tmp, t.entry); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := backupOnce(p, backupDir, t.kfs); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("архив занят (игра запущена?): %w", err)
	}
	return doneWord, nil
}

// rewriteKfs copies every entry raw except one, which is replaced by data.
func rewriteKfs(r *zip.ReadCloser, out, entry string, data []byte) error {
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	w := zip.NewWriter(f)
	if r.Comment != "" {
		w.SetComment(r.Comment)
	}
	for _, e := range r.File {
		if !strings.EqualFold(e.Name, entry) {
			raw, err := e.OpenRaw()
			if err != nil {
				w.Close()
				f.Close()
				return err
			}
			hw, err := w.CreateRaw(&e.FileHeader)
			if err != nil {
				w.Close()
				f.Close()
				return err
			}
			if _, err := io.Copy(hw, raw); err != nil {
				w.Close()
				f.Close()
				return err
			}
			continue
		}
		h := e.FileHeader
		h.CompressedSize64, h.UncompressedSize64, h.CRC32 = 0, 0, 0
		h.Flags &^= 0x8
		hw, err := w.CreateHeader(&h)
		if err != nil {
			w.Close()
			f.Close()
			return err
		}
		if _, err := hw.Write(data); err != nil {
			w.Close()
			f.Close()
			return err
		}
	}
	if err := w.Close(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// verifyKfs checks that every entry matches the original except the replaced entry,
// and that all entries decompress cleanly.
func verifyKfs(orig, patched, entry string) error {
	a, err := zip.OpenReader(orig)
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := zip.OpenReader(patched)
	if err != nil {
		return err
	}
	defer b.Close()
	if len(a.File) != len(b.File) {
		return fmt.Errorf("entry count %d -> %d", len(a.File), len(b.File))
	}
	for i, x := range a.File {
		y := b.File[i]
		if x.Name != y.Name {
			return fmt.Errorf("order changed at %s", x.Name)
		}
		if !strings.EqualFold(x.Name, entry) && x.CRC32 != y.CRC32 {
			return fmt.Errorf("unexpected change in %s", x.Name)
		}
		rc, err := y.Open()
		if err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, rc); err != nil {
			rc.Close()
			return fmt.Errorf("%s: %w", y.Name, err)
		}
		rc.Close()
	}
	return nil
}
