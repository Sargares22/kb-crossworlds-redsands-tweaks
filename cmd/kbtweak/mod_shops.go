package main

// Module "shops": displays current shop stock (items, scrolls, troops) on island map
// building hints. Reads kbshops_data.lua next to kb.exe, updated after each save by
// d3d9.dll -> kbshops.exe.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"unicode/utf16"

	"github.com/yuin/gopher-lua/parse"

	"kbtweak/kbdata"
)

const shopMarker = "-- kbtweak:shops v7"

const shopLua = `
-- kbtweak:shops v7
-- Shop stock under a building or castle hint (3D world and island map).
-- Data: kbshops_data.lua next to kb.exe, rewritten by kbshops.exe after every save.
-- The game's Lua has no file write: never use f:write / io.output / io.flush here.
kbshop_data=nil
kbshop_last_src=nil
kbshop_cache={}
kbshop_next_t=0
kbshop_calls=0
kbshop_next_c=0
function kbshop_load()
  if io==nil or io.open==nil or loadstring==nil then return end
  local f=io.open("kbshops_data.lua","r")
  if f==nil then return end
  local src=f:read("*a")
  f:close()
  if src==nil or src=="" or src==kbshop_last_src then return end
  local fn=loadstring(src)
  if fn==nil then return end
  KBSHOPS=nil
  if pcall(fn) and KBSHOPS~=nil then
    kbshop_data=KBSHOPS
    kbshop_last_src=src
    kbshop_cache={}
  end
end
function kbshop_tick()
  if os~=nil and os.clock~=nil then
    local now=os.clock()
    if now>=kbshop_next_t then
      kbshop_next_t=now+4
      kbshop_load()
    end
  else
    kbshop_calls=kbshop_calls+1
    if kbshop_calls>=kbshop_next_c then
      kbshop_next_c=kbshop_calls+200
      kbshop_load()
    end
  end
end
function kbshop_build(s,named)
  local limit=3850
  local t=""
  local full=false
  local function add(line)
    if full then return end
    if string.len(t)+string.len(line)>limit then
      full=true
      t=t.."<br>..."
      return
    end
    t=t..line
  end
  if named and s.k~=nil and s.k~="" then add("<label=kbshop_k_"..s.k..">") end
  local ni=table.getn(s.i)
  if ni>1 then
    add("<br><color=226,178,90><label=kbshop_items></color>")
    for j=1,ni-1,2 do
      local id=s.i[j]
      local c=s.i[j+1]
      local x=""
      if c~=nil and c~="1" then x=" x"..c end
      if string.sub(id,1,6)=="spell_" then
        add("<br><color=201,162,255><label=kbshop_scroll> <label="..id.."_name>"..x.."</color>")
      else
        add("<br><color=207,224,255><label=itm_"..id.."_name>"..x.."</color>")
      end
    end
  end
  local nu=table.getn(s.u)
  if nu>1 then
    add("<br><color=226,178,90><label=kbshop_units></color>")
    for j=1,nu-1,2 do
      local c=s.u[j+1]
      if c=="9999" then c="<label=kbshop_inf>" end
      add("<br><color=159,224,168><label=cpsn_"..s.u[j].."></color> "..c)
    end
  end
  if t~="" and KBSHOPS_TIME~=nil then
    t=t.."<br><color=150,140,120><label=kbshop_time> "..KBSHOPS_TIME.."</color>"
  end
  return t
end
kbshop_in_bm=false
kbshop_bm_t=-1
-- <gen=kbshop_bm,1>$<gen=kbshop_bm,0> in the island map template bigmaphint marks the map hint
function kbshop_bm(a,b)
  local v=(type(b)=="string" and b) or (type(a)=="string" and a) or ""
  if v=="1" then
    kbshop_in_bm=true
    if os~=nil and os.clock~=nil then kbshop_bm_t=os.clock() end
  else
    kbshop_in_bm=false
  end
  return ""
end
function kbshop(a,b)
  -- the list is only for the island map; the 3D world and castle windows keep the plain name
  if not kbshop_in_bm then return "" end
  if os~=nil and os.clock~=nil and kbshop_bm_t>=0 and (os.clock()-kbshop_bm_t)>0.2 then
    kbshop_in_bm=false
    return ""
  end
  local key=(type(b)=="string" and b) or (type(a)=="string" and a) or nil
  if key==nil or key=="" then return "" end
  local flag=string.sub(key,-1)
  local id=key
  if flag=="!" or flag=="@" then id=string.sub(key,1,-2) else flag="" end
  if flag=="@" and Game~=nil and Game.InsideBuilding~=nil and Game.InsideBuilding() then return "" end
  kbshop_tick()
  if kbshop_data==nil then return "" end
  local r=kbshop_cache[key]
  if r~=nil then return r end
  local s=kbshop_data[id]
  if s==nil then r="" else r=kbshop_build(s,flag=="!") end
  kbshop_cache[key]=r
  return r
end
`

var shopLngTargets = []target{
	{"тексты: Принцесса", `sessions\addon\loc_ses.kfs`, "rus_atoms_info.lng"},
	{"тексты: Красные пески", `sessions\red_sands\red_sands_ses.kfs`, "localization/rus/other/rus_atoms_info.lng"},
	{"тексты: Чемпион", `sessions\champion\champion.kfs`, "rus_atoms_info.lng"},
	{"тексты: Защитник", `sessions\defender\defender.kfs`, "rus_atoms_info.lng"},
	{"тексты: Орки", `sessions\orcs\orcs.kfs`, "rus_atoms_info.lng"},
	{"тексты: Princess Rise", "", `sessions\princess_rise\localization\rus\other\rus_atoms_info.lng`},
	{"тексты: Princess Rise (доп.)", "", `sessions\princess_rise\localization\rus\rus_unsport.lng`},
}

var bigmapTargets = []target{
	{"карта: Принцесса", `sessions\addon\loc_ses.kfs`, "templates.lng"},
	{"карта: Красные пески", `sessions\red_sands\red_sands_ses.kfs`, "localization/templates.lng"},
	{"карта: Орки", `sessions\orcs\orcs.kfs`, "templates.lng"},
	{"карта: Чемпион", `sessions\champion\champion.kfs`, "templates.lng"},
	{"карта: Princess Rise", "", `sessions\princess_rise\localization\templates.lng`},
}

var (
	reShopHint    = regexp.MustCompile(`^(itext_[A-Za-z0-9_]+_hint)=(.*)$`)
	reShopName    = regexp.MustCompile(`^(itext_[A-Za-z0-9_]+)_name=(.*)$`)
	reShopGenTag  = regexp.MustCompile(`<gen=kbshop,[^>]+>`)
	reShopSynth   = regexp.MustCompile(`^itext_[A-Za-z0-9_]+_hint=\^\?\^<gen=kbshop,`)
	reShopDataKey = regexp.MustCompile(`(?m)^\["(itext_[A-Za-z0-9_]+_hint)"\]`)
)

func decodeLng(b []byte) (lines []string, bom bool) {
	if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
		b, bom = b[2:], true
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return strings.Split(string(utf16.Decode(u)), "\n"), bom
}

func encodeLng(lines []string, bom bool) []byte {
	u := utf16.Encode([]rune(strings.Join(lines, "\n")))
	var out []byte
	if bom {
		out = []byte{0xff, 0xfe}
	}
	for _, c := range u {
		out = binary.LittleEndian.AppendUint16(out, c)
	}
	return out
}

func patchShopLua(src []byte) ([]byte, bool, error) {
	if bytes.Contains(src, []byte(shopMarker)) {
		return src, false, nil
	}
	if i := bytes.Index(src, []byte("-- kbtweak:shops")); i >= 0 {
		j := bytes.LastIndexByte(src[:i], '\n')
		src = src[:j+1]
	}
	code := shopLua
	if bytes.Contains(src, []byte("\r\n")) {
		code = strings.ReplaceAll(code, "\n", "\r\n")
	}
	out := append(append([]byte{}, src...), []byte(code)...)
	if _, err := parse.Parse(bytes.NewReader(out), "items_hint.lua"); err != nil {
		return nil, false, fmt.Errorf("lua syntax after patch: %w", err)
	}
	return out, true, nil
}

func unpatchShopLua(src []byte) ([]byte, bool, error) {
	i := bytes.Index(src, []byte("-- kbtweak:shops"))
	if i < 0 {
		return src, false, nil
	}
	j := bytes.LastIndexByte(src[:i], '\n')
	cut := src[:j+1]
	// Trim extra blank newline added before the appended block
	for bytes.HasSuffix(cut, []byte("\r\n\r\n")) {
		cut = cut[:len(cut)-2]
	}
	for bytes.HasSuffix(cut, []byte("\n\n")) {
		cut = cut[:len(cut)-1]
	}
	if _, err := parse.Parse(bytes.NewReader(cut), "items_hint.lua"); err != nil {
		return nil, false, fmt.Errorf("lua syntax after unpatch: %w", err)
	}
	return cut, true, nil
}

func loadShopKeysFrom(game string) []string {
	b, err := os.ReadFile(filepath.Join(game, "kbshops_data.lua"))
	if err != nil {
		return nil
	}
	var keys []string
	for _, m := range reShopDataKey.FindAllSubmatch(b, -1) {
		keys = append(keys, string(m[1]))
	}
	sort.Strings(keys)
	return keys
}

func collectShopDefinedHints(game string) map[string]bool {
	defined := map[string]bool{}
	for _, t := range shopLngTargets {
		b, err := readTarget(game, t)
		if err != nil {
			continue
		}
		lines, _ := decodeLng(b)
		for _, l := range lines {
			if m := reShopHint.FindStringSubmatch(strings.TrimRight(l, "\r")); m != nil {
				defined[m[1]] = true
			}
		}
	}
	return defined
}

func patchShopLng(addMissing bool, shopKeys []string, definedHints map[string]bool) patchFunc {
	return func(src []byte) ([]byte, bool, error) {
		lines, bom := decodeLng(src)
		cr := ""
		if len(lines) > 0 && strings.HasSuffix(lines[0], "\r") {
			cr = "\r"
		}
		changed := false
		have := map[string]bool{}
		hints := 0
		for i, l := range lines {
			body := strings.TrimRight(l, "\r")
			if k := strings.IndexByte(body, '='); k > 0 {
				have[body[:k]] = true
			}
			if m := reShopHint.FindStringSubmatch(body); m != nil {
				hints++
				if !strings.Contains(m[2], "<gen=kbshop,") {
					lines[i] = body + "<gen=kbshop," + m[1] + ">" + cr
					changed = true
				}
			} else if m := reShopName.FindStringSubmatch(body); m != nil && !strings.Contains(m[2], "<gen=kbshop,") {
				lines[i] = body + "<gen=kbshop," + m[1] + "_hint@>" + cr
				changed = true
			}
		}
		if hints == 0 {
			return nil, false, fmt.Errorf("no building hints found")
		}
		want := []string{
			"kbshop_items=Товары:",
			"kbshop_units=Отряды:",
			"kbshop_scroll=Свиток:",
			"kbshop_inf=без ограничений",
			"kbshop_time=Товар на момент сохранения",
		}
		for _, k := range kbdata.Kinds {
			want = append(want, "kbshop_k_"+k.Key+"="+k.Name)
		}
		if addMissing {
			for _, k := range shopKeys {
				if !definedHints[k] {
					want = append(want, k+"=^?^<gen=kbshop,"+k+"!>")
				}
			}
		}
		var add []string
		for _, w := range want {
			if !have[w[:strings.IndexByte(w, '=')]] {
				add = append(add, w)
			}
		}
		if len(add) > 0 {
			for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
				lines = lines[:len(lines)-1]
			}
			if !strings.Contains(strings.Join(lines, "\n"), "// kbtweak:shops") {
				lines = append(lines, "// kbtweak:shops"+cr)
			}
			for _, a := range add {
				lines = append(lines, a+cr)
			}
			lines = append(lines, "")
			changed = true
		}
		if !changed {
			return src, false, nil
		}
		return encodeLng(lines, bom), true, nil
	}
}

func unpatchShopLng(src []byte) ([]byte, bool, error) {
	lines, bom := decodeLng(src)
	changed := false
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		body := strings.TrimRight(l, "\r")
		if body == "// kbtweak:shops" || strings.HasPrefix(body, "kbshop_") || reShopSynth.MatchString(body) {
			changed = true
			continue
		}
		if strings.Contains(body, "<gen=kbshop,") {
			cr := ""
			if strings.HasSuffix(l, "\r") {
				cr = "\r"
			}
			cleaned := reShopGenTag.ReplaceAllString(body, "")
			out = append(out, cleaned+cr)
			changed = true
			continue
		}
		out = append(out, l)
	}
	if !changed {
		return src, false, nil
	}
	return encodeLng(out, bom), true, nil
}

func patchBigmapLng(src []byte) ([]byte, bool, error) {
	lines := bytes.Split(src, []byte("\n"))
	for i, l := range lines {
		if !bytes.HasPrefix(l, []byte("bigmaphint=")) {
			continue
		}
		if bytes.Contains(l, []byte("<gen=kbshop_bm,")) {
			return src, false, nil
		}
		if bytes.Count(l, []byte("$")) != 1 {
			return nil, false, fmt.Errorf("bigmaphint has %d $: %q", bytes.Count(l, []byte("$")), l)
		}
		lines[i] = bytes.Replace(l, []byte("$"), []byte("<gen=kbshop_bm,1>$<gen=kbshop_bm,0>"), 1)
		return bytes.Join(lines, []byte("\n")), true, nil
	}
	return nil, false, fmt.Errorf("no bigmaphint line")
}

func unpatchBigmapLng(src []byte) ([]byte, bool, error) {
	if !bytes.Contains(src, []byte("<gen=kbshop_bm,")) {
		return src, false, nil
	}
	out := bytes.ReplaceAll(src, []byte("<gen=kbshop_bm,1>$<gen=kbshop_bm,0>"), []byte("$"))
	if bytes.Equal(out, src) {
		return src, false, nil
	}
	return out, true, nil
}

func deployKBShops(gameDir string, logFn func(string)) error {
	exePath := filepath.Join(gameDir, "kbshops.exe")
	existing, err := os.ReadFile(exePath)
	state := "уже актуальна"
	if err != nil || !bytes.Equal(existing, embeddedKBShops) {
		tmp := exePath + ".kbtweak.tmp"
		if err := os.WriteFile(tmp, embeddedKBShops, 0o755); err != nil {
			return fmt.Errorf("запись kbshops.exe: %w", err)
		}
		if err := os.Rename(tmp, exePath); err != nil {
			os.Remove(tmp)
			return fmt.Errorf("kbshops.exe занят: %w", err)
		}
		state = "обновлена"
		if err != nil {
			state = "установлена"
		}
	}
	logFn(fmt.Sprintf("магазины       kbshops.exe (%s)", state))

	// Refresh kbshops_data.lua immediately if the user already has a save.
	dataPath := filepath.Join(gameDir, "kbshops_data.lua")
	cmd := exec.Command(exePath, "-noopen", "-lua", dataPath)
	cmd.Dir = gameDir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err == nil {
		logFn("магазины       kbshops_data.lua обновлён из последнего сохранения")
	}
	return nil
}

func removeKBShops(gameDir string, logFn func(string)) error {
	removed := false
	for _, name := range []string{"kbshops.exe", "kbshops_data.lua"} {
		p := filepath.Join(gameDir, name)
		if _, err := os.Stat(p); err == nil {
			if err := os.Remove(p); err != nil {
				return fmt.Errorf("удаление %s: %w", name, err)
			}
			removed = true
		}
	}
	if removed {
		logFn("магазины       kbshops.exe и kbshops_data.lua удалены")
	}
	return nil
}
