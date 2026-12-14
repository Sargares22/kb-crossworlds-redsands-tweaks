package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"

	"kbtweak/kbdata"
)

func readKfsEntry(t *testing.T, kfsPath, entry string) []byte {
	t.Helper()
	r, err := zip.OpenReader(kfsPath)
	if err != nil {
		t.Skipf("archive %s not accessible: %v", kfsPath, err)
	}
	defer r.Close()
	for _, f := range r.File {
		if strings.EqualFold(f.Name, entry) {
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open %s: %v", entry, err)
			}
			defer rc.Close()
			b, err := io.ReadAll(rc)
			if err != nil {
				t.Fatalf("read %s: %v", entry, err)
			}
			return b
		}
	}
	t.Fatalf("%s not found in %s", entry, kfsPath)
	return nil
}

// TestCombatExpLua502Compat ensures injected Lua is pure ASCII, Lua 5.0.2 compatible,
// and never calls tonumber() outside kbexp_num() (preventing 0-return C-binding crashes).
func TestCombatExpLua502Compat(t *testing.T) {
	check := func(name, src string, wantTonumber int) {
		for i, b := range []byte(src) {
			if b >= 0x80 {
				t.Fatalf("non-ASCII byte 0x%02x at offset %d in %s", b, i, name)
			}
		}
		tonumberCount := 0
		for lineNum, line := range strings.Split(src, "\n") {
			if idx := strings.Index(line, "--"); idx >= 0 {
				line = line[:idx]
			}
			// Strip double-quoted string literals so e.g. "<br>..." does not trigger vararg "..." check.
			var stripped strings.Builder
			inStr := false
			for i := 0; i < len(line); i++ {
				c := line[i]
				if c == '\\' && inStr && i+1 < len(line) {
					i++
					continue
				}
				if c == '"' {
					inStr = !inStr
					stripped.WriteByte(' ')
					continue
				}
				if !inStr {
					stripped.WriteByte(c)
				}
			}
			code := stripped.String()
			for _, forbidden := range []string{"string.match", "string.gmatch", "...", " % ", "#"} {
				if strings.Contains(code, forbidden) {
					t.Fatalf("%s line %d: forbidden Lua 5.1+ construct %q in %q", name, lineNum+1, forbidden, line)
				}
			}
			tonumberCount += strings.Count(code, "tonumber(")
		}
		if tonumberCount != wantTonumber {
			t.Fatalf("%s: expected exactly %d tonumber( call(s), found %d", name, wantTonumber, tonumberCount)
		}
	}
	check("combatExpLua", combatExpLua, 1)
	check("combatLogWrappers", combatLogWrappers, 0)
	check("shopLua", shopLua, 0)
}

// TestEmbeddedProxyDLL checks that the embedded d3d9.dll is 32-bit PE32 with exact 15 exports and our signature.
func TestEmbeddedProxyDLL(t *testing.T) {
	b := embeddedProxyDLL
	if len(b) < 1024 {
		t.Fatalf("embedded d3d9.dll too small: %d bytes", len(b))
	}
	if !isOurProxyDLL(b) {
		t.Fatalf("embedded d3d9.dll missing KBTWEAK signature")
	}
	peOff := int(binary.LittleEndian.Uint32(b[0x3C:]))
	if string(b[peOff:peOff+4]) != "PE\x00\x00" {
		t.Fatalf("invalid PE header")
	}
	machine := binary.LittleEndian.Uint16(b[peOff+4:])
	if machine != 0x14c {
		t.Fatalf("expected x86 PE32 (0x14c), got 0x%x", machine)
	}
	nsec := int(binary.LittleEndian.Uint16(b[peOff+6:]))
	optSize := int(binary.LittleEndian.Uint16(b[peOff+20:]))
	optOff := peOff + 24
	expRva := binary.LittleEndian.Uint32(b[optOff+96:])
	rva2off := func(rva uint32) int {
		for i := 0; i < nsec; i++ {
			so := optOff + optSize + i*40
			vsz := binary.LittleEndian.Uint32(b[so+8:])
			va := binary.LittleEndian.Uint32(b[so+12:])
			rsz := binary.LittleEndian.Uint32(b[so+16:])
			rp := binary.LittleEndian.Uint32(b[so+20:])
			sz := vsz
			if rsz > sz {
				sz = rsz
			}
			if rva >= va && rva < va+sz {
				return int(rp + (rva - va))
			}
		}
		t.Fatalf("unmapped RVA 0x%x", rva)
		return 0
	}
	eo := rva2off(expRva)
	nFuncs := binary.LittleEndian.Uint32(b[eo+20:])
	nNames := binary.LittleEndian.Uint32(b[eo+24:])
	if nFuncs != 15 || nNames != 15 {
		t.Fatalf("expected 15/15 exports, got %d/%d", nFuncs, nNames)
	}
}

// TestBorderlessIniAndProxyOwnership verifies game.ini editing, kbtweak.ini syncing,
// clean removal, and refusal to clobber a third-party d3d9.dll.
func TestBorderlessIniAndProxyOwnership(t *testing.T) {
	tmp := t.TempDir()
	gameDir := filepath.Join(tmp, "game")
	backupDir := filepath.Join(tmp, "backup")
	os.MkdirAll(gameDir, 0o755)
	iniPath := filepath.Join(tmp, "game.ini")

	origIni := "setf ~screenresoux 1920\r\nsetf ~windowed 0\r\nsetf ~sound 1\r\n"
	if err := os.WriteFile(iniPath, []byte(origIni), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := setGameIniWindowed(iniPath, backupDir, true)
	if err != nil || !strings.Contains(st, "1") {
		t.Fatalf("enable windowed failed: st=%q err=%v", st, err)
	}
	b, _ := os.ReadFile(iniPath)
	if !strings.Contains(string(b), "setf ~windowed 1") {
		t.Fatalf("expected ~windowed 1, got %q", string(b))
	}
	// Backup must preserve original ~windowed 0
	bk, err := os.ReadFile(filepath.Join(backupDir, "game.ini"))
	if err != nil || string(bk) != origIni {
		t.Fatalf("backup mismatch: err=%v got=%q", err, string(bk))
	}
	// Idempotent
	st2, err := setGameIniWindowed(iniPath, backupDir, true)
	if err != nil || !strings.HasPrefix(st2, "уже") {
		t.Fatalf("expected noop, got st=%q err=%v", st2, err)
	}
	// Disable restores ~windowed 0
	st3, err := setGameIniWindowed(iniPath, backupDir, false)
	if err != nil || !strings.Contains(st3, "0") {
		t.Fatalf("disable windowed failed: st=%q err=%v", st3, err)
	}
	b3, _ := os.ReadFile(iniPath)
	if string(b3) != origIni {
		t.Fatalf("expected exact original game.ini, got %q", string(b3))
	}

	// Proxy DLL install, update, and clean removal
	noopLog := func(string) {}
	if err := syncProxyDLL(gameDir, true, false, noopLog); err != nil {
		t.Fatalf("syncProxyDLL enable: %v", err)
	}
	if !isBorderlessInstalled(gameDir) {
		t.Fatalf("expected borderless installed")
	}
	cfg, ok := readProxyIni(gameDir)
	if !ok || !cfg.borderless || cfg.shops {
		t.Fatalf("unexpected ini: %+v ok=%v", cfg, ok)
	}
	if err := syncProxyDLL(gameDir, false, false, noopLog); err != nil {
		t.Fatalf("syncProxyDLL disable: %v", err)
	}
	if _, err := os.Stat(filepath.Join(gameDir, "d3d9.dll")); !os.IsNotExist(err) {
		t.Fatalf("expected d3d9.dll removed")
	}
	if _, err := os.Stat(filepath.Join(gameDir, "kbtweak.ini")); !os.IsNotExist(err) {
		t.Fatalf("expected kbtweak.ini removed")
	}

	// Third-party d3d9.dll protection
	foreign := []byte("THIRD_PARTY_DXVK_DLL")
	os.WriteFile(filepath.Join(gameDir, "d3d9.dll"), foreign, 0o644)
	if err := syncProxyDLL(gameDir, true, false, noopLog); err == nil {
		t.Fatalf("expected refusal to overwrite third-party d3d9.dll")
	}
	if err := syncProxyDLL(gameDir, false, false, noopLog); err != nil {
		t.Fatalf("disabling with third-party d3d9.dll should not fail: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(gameDir, "d3d9.dll"))
	if !bytes.Equal(got, foreign) {
		t.Fatalf("third-party d3d9.dll was modified!")
	}

	// End-to-end fresh install from red_sands.zip + adaptation + clean rollback in TempDir
	t.Run("RedSandsFreshInstallAndRollback", func(t *testing.T) {
		root := t.TempDir()
		fakeGame := filepath.Join(root, "game")
		os.MkdirAll(filepath.Join(fakeGame, "data"), 0o755)
		os.WriteFile(filepath.Join(fakeGame, "kb.exe"), []byte("MZ"), 0o644)
		origApp := "sets ~language \"rus\"\r\nsets ~session \"addon\"\r\nsets ~sessionadd \"\"\r\n"
		origDef := "setf ~r_shadowmap_landscape 0\r\n"
		os.WriteFile(filepath.Join(fakeGame, "data", "app.ini"), []byte(origApp), 0o644)
		os.WriteFile(filepath.Join(fakeGame, "data", "default.ini"), []byte(origDef), 0o644)

		// Build a minimal valid red_sands.zip containing a mini red_sands_ses.kfs (with config/camera.txt) + textures.sub
		var miniKfs bytes.Buffer
		zwKfs := zip.NewWriter(&miniKfs)
		fw, _ := zwKfs.Create("config/camera.txt")
		fw.Write([]byte("DIST=18             //23\r\nDIST_MIN=5\r\nDIST_MAX=18         //36\r\n"))
		zwKfs.Close()

		packZip := filepath.Join(root, "red_sands.zip")
		pf, err := os.Create(packZip)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(pf)
		w1, _ := zw.Create("sessions/red_sands/red_sands_ses.kfs")
		w1.Write(miniKfs.Bytes())
		w2, _ := zw.Create("data/mods/textures.sub")
		w2.Write([]byte("@HEAD alpha\r\n"))
		zw.Close()
		pf.Close()

		noop := func(string) {}
		if err := installRedSandsPack(fakeGame, filepath.Join(fakeGame, "kbtweak_backup"), packZip, noop); err != nil {
			t.Fatalf("installRedSandsPack: %v", err)
		}
		if !isRedSandsFilesPresent(fakeGame) {
			t.Fatalf("expected red_sands_ses.kfs unpacked")
		}
		if _, err := os.Stat(filepath.Join(fakeGame, "data", "mods", "textures.sub")); err != nil {
			t.Fatalf("expected textures.sub unpacked: %v", err)
		}

		// Patch app.ini, default.ini, camera.txt
		for _, tc := range []struct {
			tgt target
			p   patchFunc
			u   patchFunc
		}{
			{redSandsAppIniTarget, patchAppIni, unpatchAppIni},
			{redSandsDefaultIniTarget, patchDefaultIni, unpatchDefaultIni},
			{redSandsCameraTarget, patchRedSandsCamera, unpatchRedSandsCamera},
		} {
			st, err := applyTarget(fakeGame, filepath.Join(fakeGame, "kbtweak_backup"), tc.tgt, false, tc.p, "ok", "noop", "")
			if err != nil || st != "ok" {
				t.Fatalf("patch %s: st=%q err=%v", tc.tgt.name, st, err)
			}
			st2, err := applyTarget(fakeGame, filepath.Join(fakeGame, "kbtweak_backup"), tc.tgt, false, tc.p, "ok", "noop", "")
			if err != nil || st2 != "noop" {
				t.Fatalf("idempotent patch %s: st=%q err=%v", tc.tgt.name, st2, err)
			}
			st3, err := applyTarget(fakeGame, filepath.Join(fakeGame, "kbtweak_backup"), tc.tgt, false, tc.u, "un", "noop", "")
			if err != nil || st3 != "un" {
				t.Fatalf("unpatch %s: st=%q err=%v", tc.tgt.name, st3, err)
			}
		}
		gotApp, _ := os.ReadFile(filepath.Join(fakeGame, "data", "app.ini"))
		if string(gotApp) != origApp {
			t.Fatalf("app.ini not restored: %q", string(gotApp))
		}
		gotDef, _ := os.ReadFile(filepath.Join(fakeGame, "data", "default.ini"))
		if string(gotDef) != origDef {
			t.Fatalf("default.ini not restored: %q", string(gotDef))
		}
	})
}

// TestAllModulesRoundTrip runs unpatch -> patch -> idempotent -> unpatch -> idempotent unpatch
// in memory against the real game archives (if installed).
func TestAllModulesRoundTrip(t *testing.T) {
	gameDir := kbdata.DetectGameDir()
	if gameDir == "" {
		t.Skip("game directory not detected on this machine")
	}
	rsKfs := filepath.Join(gameDir, `sessions\red_sands\red_sands_ses.kfs`)
	if _, err := os.Stat(rsKfs); err != nil {
		t.Skip("Red Sands archive not present")
	}
	addonKfs := filepath.Join(gameDir, `sessions\addon\ses.kfs`)
	locKfs := filepath.Join(gameDir, `sessions\addon\loc_ses.kfs`)

	cases := []struct {
		name    string
		kfs     string
		entry   string
		patch   patchFunc
		unpatch patchFunc
	}{
		{"redsands/camera", rsKfs, "config/camera.txt", patchRedSandsCamera, unpatchRedSandsCamera},
		{"upgrade/red_sands", rsKfs, "scripts/items_hint.lua", patchUpgradeLua, unpatchUpgradeLua},
		{"upgrade/addon", addonKfs, "items_hint.lua", patchUpgradeLua, unpatchUpgradeLua},
		{"shops/lua", rsKfs, "scripts/items_hint.lua", patchShopLua, unpatchShopLua},
		{"shops/lng", locKfs, "rus_atoms_info.lng", patchShopLng(false, nil, nil), unpatchShopLng},
		{"shops/bigmap", rsKfs, "localization/templates.lng", patchBigmapLng, unpatchBigmapLng},
		{"exp/exp_system", rsKfs, "exp_system/exp_system.lua", patchCombatExpSys, unpatchCombatExpSys},
		{"exp/arena", rsKfs, "scripts/arena.lua", patchCombatExpArena, unpatchCombatExpArena},
		{"exp/combat_log_rs", rsKfs, "scripts/combat_log.lua", patchCombatExpHint, unpatchCombatExpHint},
		{"exp/combat_log_addon", addonKfs, "combat_log.lua", patchCombatExpHint, unpatchCombatExpHint},
		{"exp/hint_gen", rsKfs, "scripts/hint_gen_scripts.lua", patchCombatExpMassHint, unpatchCombatExpMassHint},
		{"exp/lng", rsKfs, "localization/rus/other/rus_blogs.lng", patchCombatExpLng, unpatchCombatExpLng},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := readKfsEntry(t, tc.kfs, tc.entry)
			clean, _, err := tc.unpatch(src)
			if err != nil {
				t.Fatalf("initial unpatch: %v", err)
			}
			// Patch from clean
			patched, ch, err := tc.patch(clean)
			if err != nil {
				t.Fatalf("patch: %v", err)
			}
			if !ch {
				t.Fatalf("expected changed=true patching clean input")
			}
			// Idempotent patch
			patched2, ch2, err := tc.patch(patched)
			if err != nil {
				t.Fatalf("second patch: %v", err)
			}
			if ch2 || !bytes.Equal(patched, patched2) {
				t.Fatalf("patch not idempotent (changed=%v)", ch2)
			}
			// Unpatch back to clean
			back, ch3, err := tc.unpatch(patched)
			if err != nil {
				t.Fatalf("unpatch: %v", err)
			}
			if !ch3 {
				t.Fatalf("expected changed=true unpatching patched input")
			}
			// Idempotent unpatch
			back2, ch4, err := tc.unpatch(back)
			if err != nil {
				t.Fatalf("second unpatch: %v", err)
			}
			if ch4 || !bytes.Equal(back, back2) {
				t.Fatalf("unpatch not idempotent (changed=%v)", ch4)
			}
			// Re-patching after unpatch must match first patched output
			repatched, ch5, err := tc.patch(back)
			if err != nil || !ch5 || !bytes.Equal(patched, repatched) {
				t.Fatalf("re-patch after unpatch differed (err=%v ch=%v)", err, ch5)
			}
		})
	}
}

// TestCombatExpRuntimeAccuracy runs the actual patched exp_system.lua + combat_log.lua
// under strict Lua 5.0.2 0-return C-binding semantics and verifies exact XP + read-only behavior.
func TestCombatExpRuntimeAccuracy(t *testing.T) {
	gameDir := kbdata.DetectGameDir()
	if gameDir == "" {
		t.Skip("game directory not detected")
	}
	kfs := filepath.Join(gameDir, `sessions\red_sands\red_sands_ses.kfs`)
	if _, err := os.Stat(kfs); err != nil {
		t.Skip("Red Sands archive not present")
	}

	expPatched, _, err := patchCombatExpSys(readKfsEntry(t, kfs, "exp_system/exp_system.lua"))
	if err != nil {
		t.Fatalf("patchCombatExpSys: %v", err)
	}
	clPatched, _, err := patchCombatExpHint(readKfsEntry(t, kfs, "scripts/combat_log.lua"))
	if err != nil {
		t.Fatalf("patchCombatExpHint: %v", err)
	}

	L := lua.NewState()
	defer L.Close()

	harness := `
	local _orig_tonumber = tonumber
	function tonumber(...)
		if select("#", ...) == 0 then
			error("bad argument #1 to 'tonumber' (value expected)", 2)
		end
		return _orig_tonumber(...)
	end
	if math.mod == nil then math.mod = math.fmod end

	mock_writes = 0
	mock_cfg = {
		["chp_expa_levels"] = "100,250,500,1000,1800,3000,4500,6300,8500,11000,14000,18000,23000,30000,39000,51000,63000,78000,93000,93000",
		["chp_expa_limits"] = "15,20,25,30,35,40,45,50,55,60,65,70,80,90,105,120,140,160,200,0",
		["chp_expa/params/hc_koeff_0"] = "20",
		["chp_expa/params/hc_koeff_1"] = "17",
		["chp_expa/params/hc_koeff_2"] = "15",
		["chp_expa/params/round_koeff_1"] = "7",
		["chp_expa/params/round_koeff_2"] = "15",
		["chp_expa/params/attacker_hero_lead_k_max"] = "2.0",
		["chp_expa/params/attacker_hero_lead_k_min"] = "0.7",
		["chp_expa/params/army_k_max"] = "1.5",
		["chp_expa/params/army_k_min"] = "0.5",
		["chp_expa/params/melee_class_koeff"] = "1",
		["chp_expa/params/shoot_class_koeff"] = "1.2",
		["chp_expa/params/cast_class_koeff"] = "1.4",
		["chp_expa/params/difficulty_k"] = "1,1.15,1.3,1.57",
		["chp_expa/params/expa_multy_stack_penalty"] = "0.7",
		["chp_expa/params/expa_heal_koeff"] = "20",
		["chp_expa/params/healer_bonus"] = "10",
		["chp_expa/types/base/list"] = "swordsman,kingthorn,priest2,skeleton,goblin",
		["arenacommon/exptable"] = "30,70,130,220,350,520,750,1050,1450,1950",
		["difficulty_k/spexp"] = "1.0|1.0|1.2|1.4",
		["exp_from_lead_k"] = "0.01",
	}

	mock_state = {
		loc_arena = true,
		hero_class = 0,
		difficulty = 1,
		hero_lead = 3000,
		learning_bonus = 20,
		gv = {},
		lu_vars = { rounds = "1", level = "10", expa_enabled = "true" },
		lu_items = {},
		obj_name = "spell_fire_arrow",
		obj_pars = {
			spell_fire_arrow = { typedmg = "fire" },
			runemage_runic = { rune_max = "3", rune_health_power = "25" },
		},
		dmg = { min_dmg = 120, max_dmg = 180, min_dead = 2, max_dead = 3, ret = 1 },
		dmg_results = {},
		atk_class = "moveattack",
		atk_name = "smash_hit",
		custom_params = {},
		target = nil,
		targets = {},
		adjacent = {},
		units = {},
		vals = {},
		dist = 1,
	}

	function text_par_count(s, sep)
		if s == nil or s == "" then return 0 end
		sep = sep or ","
		local n, i = 1, 1
		while true do
			local p = string.find(s, sep, i, true)
			if p == nil then break end
			n = n + 1; i = p + 1
		end
		return n
	end

	function text_dec(s, idx, sep)
		if s == nil or s == "" then return "" end
		sep = sep or ","
		local cur, i = 1, 1
		while true do
			local p = string.find(s, sep, i, true)
			if p == nil then
				if cur == idx then return string.sub(s, i) end
				return ""
			end
			if cur == idx then return string.sub(s, i, p - 1) end
			cur = cur + 1; i = p + 1
		end
	end

	function skill_power2(name, p)
		if Attack.act_belligerent() ~= 1 then return 0 end
		if name == "learning" then return mock_state.learning_bonus end
		if name == "accuracy" then return 10 end
		if name == "resurrection" then return 20 end
		return 0
	end
	function hero_item_count(name) return mock_state.lu_items[name] or 0 end
	function hero_item_count2(name)
		if Attack.act_belligerent() ~= 1 then return 0 end
		if name == "leadership" then return mock_state.hero_lead end
		return mock_state.lu_items[name] or 0
	end
	function actor_name(u) local unit = mock_state.units[u]; return unit and unit.name or "" end
	function pwr_fire_arrow() return 100, 140 end
	function calc_K() return 1.0 end
	function calc_pet_exp(raw) return raw end
	function exp_round(exp)
		if math.mod(exp * 10, 10) >= 5 then return math.ceil(exp) end
		return math.floor(exp)
	end

	Obj = { name = function() return mock_state.obj_name end, spell_level = function() return 1 end }
	Game = {
		LocIsArena = function() return mock_state.loc_arena end,
		Config = function(k) return mock_cfg[k] or "" end,
		HSP_class = function() return mock_state.hero_class end,
		HSP_difficulty = function() return mock_state.difficulty end,
		MapLocDifficulty = function() return 1 end,
		GVStr = function(k, v)
			if v ~= nil then mock_writes = mock_writes + 1; mock_state.gv[k] = v end
			return mock_state.gv[k] or ""
		end,
	}
	Logic = {
		dmg_params = function()
			local d = mock_state.dmg
			return d.min_dmg, d.max_dmg, d.min_dead, d.max_dead, d.ret
		end,
		hero_lu_var = function(k, v)
			if v ~= nil then mock_writes = mock_writes + 1; mock_state.lu_vars[k] = tostring(v) end
			if mock_state.lu_vars[k] == nil then return end
			return mock_state.lu_vars[k]
		end,
		hero_lu_item = function(name, field) return mock_state.lu_items[name] or 0 end,
		obj_par = function(obj, par)
			local t = mock_state.obj_pars[obj]
			return (t and t[par]) or ""
		end,
	}
	Attack = {
		act_count = function()
			local c = 1
			for k, _ in pairs(mock_state.units) do if type(k) == "number" and k >= c then c = k + 1 end end
			return c
		end,
		act_equal = function(a, b)
			local ua, ub = mock_state.units[a], mock_state.units[b]
			return ua ~= nil and ub ~= nil and ua.id == ub.id
		end,
		act_human = function(u) local x = mock_state.units[u]; return x ~= nil and x.human end,
		act_enemy = function(u, bel)
			local x = mock_state.units[u]
			if x == nil then return false end
			if bel ~= nil then return x.bel ~= bel end
			return not x.human
		end,
		act_ally = function(u, bel)
			local x = mock_state.units[u]
			if x == nil then return false end
			if bel ~= nil then return x.bel == bel end
			return x.human
		end,
		act_belligerent = function(u)
			if u == nil then u = 0 end
			local x = mock_state.units[u]
			return x and x.bel or 0
		end,
		act_temporary = function(u) local x = mock_state.units[u]; return x ~= nil and x.temp == true end,
		act_is_spell = function(u, sp) local x = mock_state.units[u]; return x ~= nil and x.spells ~= nil and x.spells[sp] == true end,
		act_feature = function(u, f)
			local x = mock_state.units[u]
			if x == nil or x.features == nil then return false end
			for part in string.gfind(f, "[^,]+") do if x.features[part] then return true end end
			return false
		end,
		act_pawn = function(u) local x = mock_state.units[u]; return x ~= nil and x.pawn == true end,
		act_takesdmg = function(u) return mock_state.units[u] ~= nil end,
		act_applicable = function(u) return mock_state.units[u] ~= nil end,
		act_level = function(u) local x = mock_state.units[u]; return x and x.level or 1 end,
		act_totalhp = function(u) local x = mock_state.units[u]; return x and x.totalhp or 0 end,
		act_hp = function(u) local x = mock_state.units[u]; return x and (x.hp or x.health or x.totalhp or 0) or 0 end,
		act_get_par = function(u, p) local x = mock_state.units[u]; return (x and p == "health") and (x.health or 100) or 0 end,
		act_size = function(u) local x = mock_state.units[u]; return x and x.size or 1 end,
		act_initsize = function(u) local x = mock_state.units[u]; return x and (x.initsize or x.size or 1) or 1 end,
		act_leadership = function(u) local x = mock_state.units[u]; return x and x.lead or 10 end,
		act_race = function(u) local x = mock_state.units[u]; return x and x.race or "elf" end,
		act_name = function(u) local x = mock_state.units[u]; return x and x.name or "" end,
		get_target = function(i)
			if i ~= nil then return mock_state.targets[i + 1] end
			return mock_state.target
		end,
		get_targets_count = function() return table.getn(mock_state.targets) end,
		get_caa = function(u) local x = mock_state.units[u]; return x and x.id or nil end,
		get_cell = function(caa) return caa end,
		cell_id = function(cell) return cell end,
		cell_dist = function(a, b) return mock_state.dist end,
		cell_adjacent = function(cell, dir) return mock_state.adjacent[dir] end,
		cell_present = function(cell) return cell ~= nil end,
		cell_is_empty = function(cell) return mock_state.units[cell] == nil end,
		cell_get_corpse = function(cell) return nil end,
		atk_class = function() return mock_state.atk_class end,
		atk_name = function() return mock_state.atk_name end,
		atk_set_damage = function() end,
		damage_results = function(u, mm)
			local r = mock_state.dmg_results[u]
			if r == nil then return 50, 1 end
			if mm == 1 then return r.d1, r.k1 end
			return r.d2, r.k2
		end,
		get_custom_param = function(k)
			if mock_state.custom_params[k] == nil then return end
			return mock_state.custom_params[k]
		end,
		val_restore = function(u, k)
			local x = mock_state.units[u]
			if x == nil then return end
			local t = mock_state.vals[x.id]
			if t == nil or t[k] == nil then return end
			return t[k]
		end,
		val_store = function(u, k, v)
			mock_writes = mock_writes + 1
			local x = mock_state.units[u]
			if x == nil then return end
			if mock_state.vals[x.id] == nil then mock_state.vals[x.id] = {} end
			mock_state.vals[x.id][k] = v
		end,
	}
	hero_enemy_army_k = 1.2
	`
	if err := L.DoString(harness); err != nil {
		t.Fatalf("harness: %v", err)
	}
	if err := L.DoString(string(expPatched)); err != nil {
		t.Fatalf("exp_system: %v", err)
	}
	if err := L.DoString(string(clPatched)); err != nil {
		t.Fatalf("combat_log: %v", err)
	}

	runLua := func(name, code string) {
		t.Helper()
		if err := L.DoString(code); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	runLua("melee_and_subturn_exact_match", `
		mock_state.units = {
			[0] = { id = 101, name = "swordsman", race = "human", human = true, bel = 1, level = 2, size = 10, lead = 120, totalhp = 500 },
			[1] = { id = 101, name = "swordsman", race = "human", human = true, bel = 1, level = 2, size = 10, lead = 120, totalhp = 500 },
			[2] = { id = 201, name = "skeleton", race = "undead", human = false, bel = 2, level = 3, size = 30, lead = 60, totalhp = 400 },
		}
		mock_state.gv["swordsman_expa_string"] = "62,1,0,0,0,0,0,0,0,0,0,0"
		mock_state.vals = {}
		mock_writes = 0
		expirienced_posthit(80, 0, 1, 2, 1, nil, false)
		expirienced_posthit(260, 0, 1, 2, 2, nil, false)
		local hint = gen_combat_hint(1)
		assert(mock_writes == 0, "preview mutated state!")

		-- Real Red Sands runs calc_expa_handler inside expirience_handler's subturn_modificators (unit 0 is neutral bel=0!)
		local saved0 = mock_state.units[0]
		mock_state.units[0] = { id = 999, name = "expirience_handler", human = false, bel = 0, pawn = true }
		mock_state.vals = {}
		expirienced_posthit(80, 0, 1, 2, 0, nil, false)
		calc_expa_handler(1)
		local rmin = Attack.val_restore(1, "expa_bonus") or 0
		mock_state.vals = {}
		expirienced_posthit(260, 0, 1, 2, 0, nil, false)
		calc_expa_handler(1)
		local rmax = Attack.val_restore(1, "expa_bonus") or 0
		mock_state.units[0] = saved0

		local want = (rmin == rmax) and ("+" .. rmin) or ("+" .. rmin .. "-" .. rmax)
		assert(string.find(hint, "<label=kbexp_unit> " .. want .. " (62/100,", 1, true) ~= nil, "subturn melee mismatch: hint=" .. hint .. " want=" .. want)
	`)

	runLua("kingthorn_screenshot_regression_and_familiar_filter", `
		-- Reproduces live screenshot: King Thorn (lvl 4, rank 4, 563/1000) shooting Goblins (lvl 1) for 83-124 dmg
		-- on Warrior + Impossible (1.57), army_k=1.0 -> real Red Sands awards +5 (NOT +8-12!).
		mock_state.hero_class = 0
		mock_state.difficulty = 3
		hero_enemy_army_k = 1.0
		mock_state.atk_class = "throw"
		mock_state.dist = 4
		mock_state.units = {
			[0] = { id = 110, name = "kingthorn", race = "neutral", human = true, bel = 1, level = 4, size = 3, lead = 380, totalhp = 1080 },
			[1] = { id = 110, name = "kingthorn", race = "neutral", human = true, bel = 1, level = 4, size = 3, lead = 380, totalhp = 1080 },
			[2] = { id = 210, name = "goblin", race = "orc", human = false, bel = 2, level = 1, size = 20, lead = 40, totalhp = 500 },
		}
		mock_state.gv["kingthorn_expa_string"] = "563,4,0,0,0,0,0,0,0,0,0,0"
		mock_state.vals = {}
		mock_writes = 0
		expirienced_posthit(83, 0, 1, 2, 1, nil, false)
		expirienced_posthit(124, 0, 1, 2, 2, nil, false)
		local hint = gen_combat_hint(1)
		assert(mock_writes == 0, "kingthorn preview mutated state!")
		assert(string.find(hint, "<label=kbexp_unit> +5 (563/1000, <label=kbexp_lvl> 4)</color>", 1, true) ~= nil, "kingthorn regression failed: " .. hint)

		-- Verify against real calc_expa_handler under expirience_handler (bel=0) for actual hit 87 dmg
		mock_state.units[0] = { id = 999, name = "expirience_handler", human = false, bel = 0, pawn = true }
		mock_state.vals = {}
		expirienced_posthit(87, 0, 1, 2, 0, nil, false)
		calc_expa_handler(1)
		assert(Attack.val_restore(1, "expa_bonus") == 5, "real kingthorn hit should award 5")

		-- Non-base unit (Asmadeo familiar_beh) must NOT display fake unit XP
		mock_state.units[0] = { id = 120, name = "familiar_beh", race = "neutral", human = true, bel = 1, level = 5, size = 1, lead = 500, totalhp = 1000 }
		assert(kbexp_combat_hint(100, 150) == "", "familiar_beh must be excluded from exp_system preview")
	`)

	runLua("pet_and_heal_and_magic", `
		mock_state.units = {
			[0] = { id = 401, name = "priest2", race = "human", human = true, bel = 1, level = 3, size = 10, initsize = 10, lead = 150, health = 60, hp = 60, totalhp = 600 },
			[2] = { id = 402, name = "skeleton", race = "undead", human = false, bel = 2, level = 2, size = 20, initsize = 20, lead = 60, health = 50, hp = 30, totalhp = 380 },
		}
		mock_state.gv["priest2_expa_string"] = "50,1,0,0,0,0,0,0,0,0,0,0"
		mock_state.target = 2
		mock_state.dmg_results[2] = { d1 = 100, k1 = 3, d2 = 150, k2 = 6 }
		mock_state.custom_params = { LV = "2", exp = "5", heal = "30", ["damage.physical.0"] = "100", ["damage.physical.1"] = "150" }
		mock_state.vals = {}
		mock_writes = 0
		local hs = spirit_attack_hint_gen()
		assert(mock_writes == 0 and string.find(hs, "<label=kbexp_pet> +7-9</color>", 1, true) ~= nil, "pet mismatch: " .. hs)
		local hm = magic_attack_hint_gen()
		assert(mock_writes == 0 and string.find(hm, "<label=kbexp_magic_none>", 1, true) ~= nil, "magic mismatch: " .. hm)
		local hr = respawn_hint()
		assert(mock_writes == 0 and string.find(hr, "<label=kbexp_unit> +", 1, true) ~= nil, "respawn mismatch: " .. hr)
	`)
}
