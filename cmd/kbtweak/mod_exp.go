package main

// Module "combat_exp": native combat hover XP preview for Red Sands (v3).
//
// Strictly Lua 5.0.2 safe (all numeric conversions go through kbexp_num(v, def))
// and strictly read-only during hover (zero state mutations).

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/yuin/gopher-lua/parse"
)

const (
	combatExpPrefix    = "-- kbtweak:combat_exp"
	combatExpMarker    = "-- kbtweak:combat_exp v4"
	combatExpWrapMark  = "-- kbtweak:combat_exp:wrappers v4"
	combatExpHookStart = "-- kbtweak:combat_exp:hook"
	combatExpHookEnd   = "-- /kbtweak:combat_exp:hook"
)

var (
	combatExpSysTarget       = target{"Красные пески (exp_system)", `sessions\red_sands\red_sands_ses.kfs`, "exp_system/exp_system.lua"}
	combatExpArenaTarget     = target{"Красные пески (arena)", `sessions\red_sands\red_sands_ses.kfs`, "scripts/arena.lua"}
	combatExpHintTarget      = target{"Красные пески (combat_log)", `sessions\red_sands\red_sands_ses.kfs`, "scripts/combat_log.lua"}
	combatExpAddonHintTarget = target{"Принцесса (combat_log)", `sessions\addon\ses.kfs`, "combat_log.lua"}
	combatExpMassTarget      = target{"Красные пески (hint_gen)", `sessions\red_sands\red_sands_ses.kfs`, "scripts/hint_gen_scripts.lua"}
	combatExpLngTarget       = target{"тексты: Красные пески (бой)", `sessions\red_sands\red_sands_ses.kfs`, "localization/rus/other/rus_blogs.lng"}
)

var (
	reExpPosthit   = regexp.MustCompile(`(?m)^([ \t]*)function expirienced_posthit\(damage,addrage,attacker,receiver,minmax,userdata(?:,hitbacking)?\)[ \t]*(\r?\n)`)
	reExpHookBlock = regexp.MustCompile(`(?ms)[ \t]*-- kbtweak:combat_exp:hook\r?\n.*?-- /kbtweak:combat_exp:hook\r?\n`)
	reCombatHintFn = regexp.MustCompile(`(?m)^([ \t]*)function gen_combat_hint[ \t]*\([ \t]*(?:kbexp_u)?[ \t]*\)[ \t]*(\r?\n)`)
	reCombatHintRt = regexp.MustCompile(`(?m)^([ \t]*)return damage\.\.dead\.\.ret[ \t]*(\r?\n)`)
	reApplyDmgRt   = regexp.MustCompile(`(?m)^([ \t]*)return sdmg,[ \t]*add_hero_rage,[ \t]*"",[ \t]*""[^\r\n]*(\r?\n)`)
	reMassHintRt   = regexp.MustCompile(`(?m)^([ \t]*)return res[ \t]*(\r?\n)`)
)

const combatExpLua = `
-- kbtweak:combat_exp v4
-- Read-only unit/pet/spell XP preview for combat hover tooltips in Red Sands.
-- Compatible with Lua 5.0.2 (no length operator, no modulo, no vararg,
-- and never passes a 0-return C call directly to tonumber).
kbexp_prev = nil
kbexp_last_err = nil
kbexp_in_spirit = false
kbexp_pet_min_lead = 0
kbexp_pet_max_lead = 0

function kbexp_num(v, def)
  if v == nil or v == "" then return def end
  local n = tonumber(v)
  if n == nil then return def end
  return n
end

function kbexp_safe_num(fn, a1, a2, def)
  if fn == nil then return def end
  local ok, v = pcall(fn, a1, a2)
  if not ok then return def end
  return kbexp_num(v, def)
end

function kbexp_ends_br(s)
  if s == nil then return false end
  local n = string.len(s)
  if n < 4 then return false end
  return string.sub(s, n - 3, n) == "<br>"
end

function kbexp_recv_id(receiver)
  if receiver == nil then return nil end
  if Attack ~= nil and Attack.get_caa ~= nil and Attack.get_cell ~= nil and Attack.cell_id ~= nil then
    local caa = Attack.get_caa(receiver)
    if caa ~= nil then
      local cell = Attack.get_cell(caa)
      if cell ~= nil then
        local cid = Attack.cell_id(cell)
        if cid ~= nil then return tostring(cid) end
      end
    end
  end
  return tostring(receiver)
end

function kbexp_hit_cdmg(damage, attacker, receiver)
  if receiver == nil then return 0, false, false end
  if Attack.act_is_spell(receiver, "spell_phantom") then
    return 0, false, true
  end
  local dmg = kbexp_num(damage, 0)
  if dmg < 0 then dmg = -dmg end
  local receiver_level = 1
  if dmg > 0 then
    if not (Attack.act_feature(receiver, "pawn") or Attack.act_pawn(receiver)) then
      receiver_level = kbexp_num(Attack.act_level(receiver), 1)
    end
    if Attack.act_feature(receiver, "boss") then receiver_level = 10 end
  end
  local attacker_level = kbexp_num(Attack.act_level(attacker), 1)
  if attacker_level <= 0 then attacker_level = 1 end
  local is_enemy_hit = false
  if dmg > 0 and Attack.act_enemy(receiver) then
    is_enemy_hit = true
  end

  local atk_class_koeff = nil
  local ac = Attack.atk_class()
  local dist = kbexp_num(Attack.cell_dist(attacker, receiver), 1)
  local p_throw = Attack.get_custom_param("throw_attack")
  local p_type = Attack.get_custom_param("atk_type")
  local p_mass = Attack.get_custom_param("mass_attack")
  if ac == "moveattack" or (ac == "scripted" and dist == 1 and p_throw == nil) or p_type == "melee" then
    atk_class_koeff = kbexp_num(Game.Config("chp_expa/params/melee_class_koeff"), 1)
  end
  if (ac == "scripted" and p_mass ~= nil) or p_type == "cast" then
    atk_class_koeff = kbexp_num(Game.Config("chp_expa/params/cast_class_koeff"), 1)
  end
  if dist > 1 and (ac == "throw" or (ac == "scripted" and p_throw ~= nil) or p_type == "shoot") then
    atk_class_koeff = kbexp_num(Game.Config("chp_expa/params/shoot_class_koeff"), 1)
  end
  if atk_class_koeff == nil or atk_class_koeff <= 0 then atk_class_koeff = 1 end

  local thp = kbexp_num(Attack.act_totalhp(receiver), 0)
  local eff_dmg = math.min(dmg, thp)
  if eff_dmg < 0 then eff_dmg = 0 end
  local cdmg = math.ceil(eff_dmg * receiver_level * 1.3 / (attacker_level * 0.7) / atk_class_koeff)
  return cdmg, is_enemy_hit, false
end

function kbexp_on_preview(damage, attacker, receiver, minmax, src_tag)
  if attacker == nil or receiver == nil then return end
  if Attack.get_caa ~= nil and Attack.get_caa(attacker) == nil then return end
  if not Attack.act_human(attacker) or Attack.act_temporary(attacker) then return end
  if Attack.act_feature(attacker, "pawn,boss") then return end
  if Attack.act_name(attacker) == "pet" then return end

  local src = kbexp_num(src_tag, 2)
  local now = nil
  if os ~= nil and os.clock ~= nil then now = os.clock() end
  local rid = kbexp_recv_id(receiver)
  if rid == nil then return end
  local atk_name = name_solver(attacker)
  local round = kbexp_num(Logic.hero_lu_var("rounds"), 1)

  local need_reset = false
  if kbexp_prev == nil or kbexp_prev.done then
    need_reset = true
  elseif kbexp_prev.atk_name ~= atk_name or kbexp_prev.round ~= round then
    need_reset = true
  elseif now ~= nil and kbexp_prev.clk ~= nil and (now - kbexp_prev.clk) > 0.05 then
    need_reset = true
  else
    local existing = kbexp_prev.targets[rid]
    if existing ~= nil then
      if minmax == 1 and existing.has1 and src <= (existing.src1 or 0) then
        need_reset = true
      elseif minmax == 2 and existing.has2 and src <= (existing.src2 or 0) then
        need_reset = true
      end
    end
  end

  if need_reset then
    kbexp_prev = {
      done = false,
      atk_name = atk_name,
      round = round,
      tars_avail = 1,
      targets = {},
      clk = now,
    }
  else
    kbexp_prev.clk = now
  end

  local ta = Attack.get_custom_param("tars_avail")
  local tan = kbexp_num(ta, 1)
  if tan > kbexp_prev.tars_avail then
    kbexp_prev.tars_avail = tan
  end

  local cdmg, is_enemy_hit, is_phantom = kbexp_hit_cdmg(damage, attacker, receiver)
  local entry = kbexp_prev.targets[rid]
  if entry == nil then
    entry = { has1 = false, has2 = false, src1 = 0, src2 = 0, c1 = 0, c2 = 0, e1 = false, e2 = false, phantom = is_phantom }
    kbexp_prev.targets[rid] = entry
  end
  if not is_phantom then entry.phantom = false end
  if minmax == 1 then
    entry.has1 = true
    entry.src1 = src
    entry.c1 = cdmg
    entry.e1 = is_enemy_hit
  elseif minmax == 2 then
    entry.has2 = true
    entry.src2 = src
    entry.c2 = cdmg
    entry.e2 = is_enemy_hit
  end
  kbexp_last_err = nil
end

kbexp_base_set = nil
function kbexp_in_base_list(name)
  if name == nil or name == "" then return false end
  if kbexp_base_set == nil then
    local list = Game.Config("chp_expa/types/base/list")
    if list == nil or list == "" then return true end
    local s = {}
    local cnt = kbexp_num(text_par_count(list), 0)
    for ln = 1, cnt do
      local item = text_dec(list, ln)
      if item ~= nil and item ~= "" then s[item] = true end
    end
    kbexp_base_set = s
  end
  return kbexp_base_set[name] == true
end

function kbexp_calc_gain(attacker, cdmg, tars, tars_avail, expa_lvl_limit, expa_bonus_prev, via_subturn)
  local hcls = Game.HSP_class()
  local expa_koeff = kbexp_num(Game.Config("chp_expa/params/hc_koeff_" .. tostring(hcls)), 0) / 100
  local round = kbexp_num(Logic.hero_lu_var("rounds"), 1)
  local r1 = kbexp_num(Game.Config("chp_expa/params/round_koeff_1"), 7)
  local r2 = kbexp_num(Game.Config("chp_expa/params/round_koeff_2"), 15)
  local k_max = kbexp_num(Game.Config("chp_expa/params/attacker_hero_lead_k_max"), 2.0)
  local k_min = kbexp_num(Game.Config("chp_expa/params/attacker_hero_lead_k_min"), 0.7)
  local skill_bonus = 0
  local lead_k = k_min
  -- In Red Sands, damaging attacks are awarded inside expirience_handler's subturn_modificators
  -- (common_subturn_refresh), where unit 0 is the neutral pawn expirience_handler (belligerent=0).
  -- Because hero_item_count2 and skill_power2 both check Attack.act_belligerent() ~= 1,
  -- Red Sands always gets skill_bonus=0 and hero_lead=0 -> lead_k=k_min for subturn attacks.
  -- Direct ability calls (heal/repair/respawn) run during the unit's own turn (belligerent=1).
  if not via_subturn then
    skill_bonus = kbexp_safe_num(skill_power2, "learning", 3, 0)
    local hero_lead = kbexp_safe_num(hero_item_count2, "leadership", nil, 1)
    local actor_lead = kbexp_num(Attack.act_size(attacker), 0) * kbexp_num(Attack.act_leadership(attacker), 0)
    lead_k = 1
    if actor_lead > 0 then
      lead_k = hero_lead / actor_lead
      if lead_k > k_max then
        lead_k = k_max
      elseif lead_k < k_min then
        lead_k = k_min
      end
    end
  end
  local diff_idx = kbexp_num(Game.HSP_difficulty(), 0) + 1
  local game_difficulty = kbexp_num(text_dec(Game.Config("chp_expa/params/difficulty_k"), diff_idx), 1)
  if game_difficulty <= 0 then game_difficulty = 1 end

  local army_k = hero_enemy_army_k
  if army_k == nil then army_k = kbexp_safe_num(calc_army_k, attacker, nil, 1) end
  if army_k == nil or army_k <= 0 then army_k = 1 end

  local denom = math.max(tars, tars_avail)
  if denom < 1 then denom = 1 end
  local pen = kbexp_safe_num(multy_stack_penalty, attacker, nil, 1)
  if pen <= 0 then pen = 1 end

  local calc = math.floor(cdmg / denom * army_k * expa_koeff * (1 + skill_bonus / 100) * lead_k / game_difficulty)
  local formula = math.floor(math.min(math.max(calc, 5), expa_lvl_limit) / pen)
  if cdmg == 0 then formula = 0 end

  local bonus = expa_bonus_prev or 0
  if round < r1 then
    bonus = bonus + formula
  elseif round >= r2 then
    bonus = 0
  else
    bonus = bonus + math.max(math.floor(formula / 2), 5)
  end
  return bonus, (round >= r2)
end

function kbexp_format_unit_xp(u, g1, g2, capped, expa, expa_rank, expa_lvl_cur_max, expa_lvl_abs_max, br)
  if capped then
    return br .. "<color=150,140,120><label=kbexp_unit> +0 (<label=kbexp_cap>)</color>"
  end
  if expa_lvl_abs_max > 0 then
    if expa + g1 > expa_lvl_abs_max then g1 = expa_lvl_abs_max - expa end
    if expa + g2 > expa_lvl_abs_max then g2 = expa_lvl_abs_max - expa end
  end
  if g1 < 0 then g1 = 0 end
  if g2 < 0 then g2 = 0 end
  if g1 > g2 then
    local tmp = g1
    g1 = g2
    g2 = tmp
  end

  local gain_txt = "+" .. tostring(g1)
  if g1 ~= g2 then
    gain_txt = "+" .. tostring(g1) .. "-" .. tostring(g2)
  end

  local up_txt = ""
  if expa + g1 >= expa_lvl_cur_max then
    up_txt = " <color=255,216,0><label=kbexp_up></color>"
  elseif expa + g2 >= expa_lvl_cur_max then
    up_txt = " <color=255,216,0><label=kbexp_up_maybe></color>"
  end

  return br .. "<color=159,224,168><label=kbexp_unit> " .. gain_txt .. " (" .. tostring(expa) .. "/" .. tostring(expa_lvl_cur_max) .. ", <label=kbexp_lvl> " .. tostring(expa_rank) .. ")</color>" .. up_txt
end

function kbexp_unit_state(u)
  if Game == nil or Attack == nil or Logic == nil then return nil end
  if not Game.LocIsArena() then return nil end
  local expa_enabled = Logic.hero_lu_var("expa_enabled")
  if expa_enabled ~= nil and expa_enabled ~= "" and expa_enabled ~= "true" then
    return nil
  end
  if not Attack.act_human(u) or Attack.act_temporary(u) then return nil end
  if kbexp_num(Attack.act_totalhp(u), 0) <= 0 then return nil end
  if Attack.act_feature(u, "pawn,boss") then return nil end
  if Attack.act_name(u) == "pet" then return nil end
  if not kbexp_in_base_list(name_solver(u)) then return nil end

  local levels_str = Game.Config("chp_expa_levels")
  local limits_str = Game.Config("chp_expa_limits")
  if levels_str == nil or levels_str == "" or limits_str == nil or limits_str == "" then
    return nil
  end

  local expa = kbexp_safe_num(gen_val_by_name, u, "expa", 0)
  local expa_rank = kbexp_safe_num(gen_val_by_name, u, "expa_rank", 1)
  if expa_rank < 1 then expa_rank = 1 end
  local expa_max_level = kbexp_num(text_par_count(levels_str), 20)
  local expa_lvl_abs_max = kbexp_num(text_dec(levels_str, expa_max_level), 0)
  if expa_rank > expa_max_level then expa_rank = expa_max_level end
  local expa_lvl_cur_max = kbexp_num(text_dec(levels_str, expa_rank), expa_lvl_abs_max)
  local expa_lvl_limit = kbexp_num(text_dec(limits_str, expa_rank), 0)
  local maxed = (expa_lvl_abs_max > 0 and (expa >= expa_lvl_abs_max or expa_rank >= expa_max_level))
  return {
    expa = expa,
    rank = expa_rank,
    cur_max = expa_lvl_cur_max,
    abs_max = expa_lvl_abs_max,
    limit = expa_lvl_limit,
    maxed = maxed,
  }
end

function kbexp_combat_hint(min_dmg, max_dmg, no_leading_br, hint_unit)
  if Game == nil or Attack == nil or Logic == nil then return "" end
  local u = 0
  local u_name = Attack.act_name(0)
  if (u_name == nil or u_name == "") and hint_unit ~= nil then
    u = hint_unit
  end

  local st = kbexp_unit_state(u)
  if st == nil then return "" end

  local br = "<br>"
  if no_leading_br then br = "" end

  if st.maxed then
    if kbexp_prev ~= nil then kbexp_prev.done = true end
    return br .. "<color=150,140,120><label=kbexp_unit> <label=kbexp_max> (<label=kbexp_lvl> " .. tostring(st.rank) .. ")</color>"
  end

  local atk_name = name_solver(u)
  local round = kbexp_num(Logic.hero_lu_var("rounds"), 1)

  local cdmg1, cdmg2 = 0, 0
  local tars1, tars2 = 0, 0
  local has1, has2 = false, false
  local tars_avail = 1
  local has_real = false
  local has_phantom = false
  local used_preview = false

  if kbexp_prev ~= nil and kbexp_prev.atk_name == atk_name and kbexp_prev.round == round then
    kbexp_prev.done = true
    tars_avail = kbexp_prev.tars_avail or 1
    for _, entry in pairs(kbexp_prev.targets) do
      used_preview = true
      if entry.phantom then
        has_phantom = true
      else
        has_real = true
        if entry.has1 then
          has1 = true
          cdmg1 = cdmg1 + entry.c1
          if entry.e1 then tars1 = tars1 + 1 end
        end
        if entry.has2 then
          has2 = true
          cdmg2 = cdmg2 + entry.c2
          if entry.e2 then tars2 = tars2 + 1 end
        end
      end
    end
  end

  if not used_preview then
    local tgt = Attack.get_target()
    if tgt == nil and global_current_target ~= nil and Attack.get_caa(global_current_target) ~= nil then
      tgt = global_current_target
    end
    if tgt == nil then
      if kbexp_last_err ~= nil then
        return br .. "<color=255,100,100>[kbexp: " .. tostring(kbexp_last_err) .. "]</color>"
      end
      return ""
    end
    local d1 = kbexp_num(min_dmg, -1)
    local d2 = kbexp_num(max_dmg, -1)
    if d1 < 0 and d2 < 0 then return "" end
    if d1 < 0 then d1 = d2 end
    if d2 < 0 then d2 = d1 end
    local c1, e1, ph1 = kbexp_hit_cdmg(d1, u, tgt)
    local c2, e2, ph2 = kbexp_hit_cdmg(d2, u, tgt)
    if ph1 or ph2 then
      has_phantom = true
    else
      has_real = true
      has1, has2 = true, true
      cdmg1, cdmg2 = c1, c2
      if e1 then tars1 = 1 end
      if e2 then tars2 = 1 end
    end
    local ta = Attack.get_custom_param("tars_avail")
    tars_avail = kbexp_num(ta, 1)
  end

  if not has_real then
    if has_phantom then
      return br .. "<color=150,140,120><label=kbexp_unit> +0 (<label=kbexp_phantom>)</color>"
    end
    return ""
  end

  if not has1 then
    cdmg1, tars1 = cdmg2, tars2
  elseif not has2 then
    cdmg2, tars2 = cdmg1, tars1
  end

  local raw_cdmg = Attack.val_restore(u, "common_damage")
  local raw_tars = Attack.val_restore(u, "tars")
  local raw_bonus = Attack.val_restore(u, "expa_bonus")
  local prev_cdmg = kbexp_num(raw_cdmg, 0)
  local prev_tars = kbexp_num(raw_tars, 0)
  local prev_bonus = kbexp_num(raw_bonus, 0)

  local g1, capped1 = kbexp_calc_gain(u, prev_cdmg + cdmg1, prev_tars + tars1, tars_avail, st.limit, prev_bonus, true)
  local g2, capped2 = kbexp_calc_gain(u, prev_cdmg + cdmg2, prev_tars + tars2, tars_avail, st.limit, prev_bonus, true)

  return kbexp_format_unit_xp(u, g1, g2, capped1 and capped2, st.expa, st.rank, st.cur_max, st.abs_max, br)
end

-- Unit heal / repair / resurrect ability XP preview (read-only).
function kbexp_heal_hint(target, heal_val, mult, existing_res)
  if target == nil or parameter_to_expa_calculator == nil then return "" end
  local st = kbexp_unit_state(0)
  if st == nil then return "" end
  local br = "<br>"
  if kbexp_ends_br(existing_res) then br = "" end
  if st.maxed then
    return br .. "<color=150,140,120><label=kbexp_unit> <label=kbexp_max> (<label=kbexp_lvl> " .. tostring(st.rank) .. ")</color>"
  end
  local t = target
  if Attack.get_caa(t) == nil and Attack.cell_get_corpse ~= nil then
    t = Attack.cell_get_corpse(t)
  end
  if t == nil or Attack.get_caa(t) == nil then return "" end
  local hv = kbexp_num(heal_val, 0)
  if hv <= 0 then return "" end
  local ok_f, base_f = pcall(parameter_to_expa_calculator, 0, t, hv, 1)
  if not ok_f then return "" end
  local param = kbexp_num(base_f, 0) * kbexp_num(mult, 1)
  local raw_bonus = Attack.val_restore(0, "expa_bonus")
  local prev_bonus = kbexp_num(raw_bonus, 0)
  local g, capped = kbexp_calc_gain(0, param, 1, 1, st.limit, prev_bonus, false)
  return kbexp_format_unit_xp(0, g, g, capped, st.expa, st.rank, st.cur_max, st.abs_max, br)
end

-- Dragon (pet) attack XP preview inside spirit_attack_hint_gen() (read-only).
function kbexp_pet_calc_gain(lead)
  if calc_pet_exp == nil or calc_K == nil or exp_round == nil then return nil end
  local raw_lv = Attack.get_custom_param("LV")
  local raw_exp = Attack.get_custom_param("exp")
  local lv = kbexp_num(raw_lv, 0)
  local base_exp = kbexp_num(raw_exp, 0)
  if lv <= 0 or base_exp <= 0 then return nil end
  local pettable = Game.Config("arenacommon/exptable")
  if pettable == nil or pettable == "" then return nil end
  local max_lv = kbexp_num(text_par_count(pettable), 0) + 1
  if lv >= max_lv then return nil end

  local k_ok, k_val = pcall(calc_K)
  local k = 1
  if k_ok then k = kbexp_num(k_val, 1) end
  local diff_k = kbexp_num(text_dec(Game.Config("difficulty_k/spexp"), kbexp_num(Game.HSP_difficulty(), 0) + 1, "|"), 1)
  local level_diff = 0
  if lv > 1 then
    level_diff = (kbexp_num(text_dec(pettable, lv), 0) - kbexp_num(text_dec(pettable, lv - 1), 0)) * diff_k
  else
    level_diff = kbexp_num(text_dec(pettable, lv), 0) * diff_k
  end
  local limit_kill = level_diff / (lv / 5 + 2)
  local killed_exp = math.min(limit_kill, kbexp_num(lead, 0) * kbexp_num(Game.Config("exp_from_lead_k"), 0))
  local reward_skill = 1 + kbexp_safe_num(Logic.hero_lu_item, "sp_addexp_spirit", "count", 0) / 100
  local raw_xp = math.min(exp_round(base_exp * reward_skill) * 3, exp_round(base_exp * reward_skill) * k + killed_exp)
  local ok_p, tot = pcall(calc_pet_exp, raw_xp)
  if not ok_p then return nil end
  local res_xp = exp_round(kbexp_num(tot, 0))
  if res_xp < 0 then res_xp = 0 end
  return res_xp
end

function kbexp_pet_hint(existing_res)
  if Game == nil or not Game.LocIsArena() then return "" end
  local g1 = kbexp_pet_calc_gain(kbexp_pet_min_lead)
  local g2 = kbexp_pet_calc_gain(kbexp_pet_max_lead)
  if g1 == nil or g2 == nil then return "" end
  if g1 > g2 then
    local tmp = g1
    g1 = g2
    g2 = tmp
  end
  local br = "<br>"
  if kbexp_ends_br(existing_res) then br = "" end
  local gain_txt = "+" .. tostring(g1)
  if g1 ~= g2 then gain_txt = "+" .. tostring(g1) .. "-" .. tostring(g2) end
  return br .. "<color=222,194,94><label=kbexp_pet> " .. gain_txt .. "</color>"
end

-- Hero spellbook combat targeting hint note (hero spells do not grant unit XP).
function kbexp_magic_hint(existing_res)
  if Game == nil or Logic == nil or not Game.LocIsArena() then return "" end
  local expa_enabled = Logic.hero_lu_var("expa_enabled")
  if expa_enabled ~= nil and expa_enabled ~= "" and expa_enabled ~= "true" then
    return ""
  end
  local br = "<br>"
  if kbexp_ends_br(existing_res) then br = "" end
  return br .. "<color=150,140,120><label=kbexp_magic_none></color>"
end
`

const combatLogWrappers = `
-- kbtweak:combat_exp:wrappers v4
if kbexp_wrap_installed == nil then
  kbexp_wrap_installed = true

  if add_target ~= nil then
    local orig_add_target = add_target
    function add_target(target, res, added_target_ids)
      local out = orig_add_target(target, res, added_target_ids)
      if kbexp_in_spirit and out ~= res and target ~= nil and Attack ~= nil and Attack.act_enemy(target) then
        local ok1, _, d1 = pcall(Attack.damage_results, target, 1)
        local ok2, _, d2 = pcall(Attack.damage_results, target, 2)
        local lead = kbexp_num and kbexp_num(Attack.act_leadership(target), 0) or 0
        if ok1 and d1 ~= nil then kbexp_pet_min_lead = kbexp_pet_min_lead + lead * d1 end
        if ok2 and d2 ~= nil then kbexp_pet_max_lead = kbexp_pet_max_lead + lead * d2 end
      end
      return out
    end
  end

  if main_target_hint ~= nil then
    local orig_main_target_hint = main_target_hint
    function main_target_hint(target, store)
      local out, tid = orig_main_target_hint(target, store)
      if kbexp_in_spirit and out ~= nil and out ~= "" and target ~= nil and Attack ~= nil and Attack.act_enemy(target) then
        local ok1, _, d1 = pcall(Attack.damage_results, target, 1)
        local ok2, _, d2 = pcall(Attack.damage_results, target, 2)
        local lead = kbexp_num and kbexp_num(Attack.act_leadership(target), 0) or 0
        if ok1 and d1 ~= nil then kbexp_pet_min_lead = kbexp_pet_min_lead + lead * d1 end
        if ok2 and d2 ~= nil then kbexp_pet_max_lead = kbexp_pet_max_lead + lead * d2 end
      end
      return out, tid
    end
  end

  if spirit_attack_hint_gen ~= nil then
    local orig_spirit_hint = spirit_attack_hint_gen
    function spirit_attack_hint_gen()
      local track = (kbexp_pet_hint ~= nil)
      if track then
        kbexp_in_spirit = true
        kbexp_pet_min_lead = 0
        kbexp_pet_max_lead = 0
      end
      local ok, res = pcall(orig_spirit_hint)
      if track then kbexp_in_spirit = false end
      if not ok then return "" end
      if track and res ~= nil and res ~= "" then
        local ok_p, ps = pcall(kbexp_pet_hint, res)
        if ok_p and ps ~= nil then res = res .. ps end
      end
      return res
    end
  end

  if magic_attack_hint_gen ~= nil then
    local orig_magic_hint = magic_attack_hint_gen
    function magic_attack_hint_gen()
      local res = orig_magic_hint()
      if res ~= nil and res ~= "" and kbexp_magic_hint ~= nil then
        local ok_m, ms = pcall(kbexp_magic_hint, res)
        if ok_m and ms ~= nil then res = res .. ms end
      end
      return res
    end
  end

  if genom_power_damage_cell_hint ~= nil then
    local orig_genom_hint = genom_power_damage_cell_hint
    function genom_power_damage_cell_hint()
      local res = orig_genom_hint()
      if res ~= nil and res ~= "" and kbexp_combat_hint ~= nil then
        local ok_e, es = pcall(kbexp_combat_hint, nil, nil, kbexp_ends_br(res))
        if ok_e and es ~= nil then res = res .. es end
      end
      return res
    end
  end

  if simple_heal_hint ~= nil then
    local orig_simple_heal = simple_heal_hint
    function simple_heal_hint()
      local res = orig_simple_heal()
      if res ~= nil and res ~= "" and kbexp_heal_hint ~= nil then
        local raw_h = Attack.get_custom_param("heal")
        local rh = math.floor(kbexp_num(raw_h, 0) * kbexp_num(Attack.act_size(0), 0))
        if common_expa_heal_power ~= nil then rh = kbexp_safe_num(common_expa_heal_power, rh, nil, rh) end
        local tgt = Attack.get_target()
        if tgt ~= nil and Attack.get_caa(tgt) ~= nil then
          local max_tot = kbexp_num(Attack.act_initsize(tgt), 0) * kbexp_num(Attack.act_get_par(tgt, "health"), 0)
          local miss = max_tot - kbexp_num(Attack.act_totalhp(tgt), 0)
          if miss >= 0 and rh > miss then rh = miss end
        end
        local ok_h, hs = pcall(kbexp_heal_hint, tgt, rh, 0.9, res)
        if ok_h and hs ~= nil then res = res .. hs end
      end
      return res
    end
  end

  if repair_hint ~= nil then
    local orig_repair = repair_hint
    function repair_hint()
      local res = orig_repair()
      if res ~= nil and res ~= "" and kbexp_heal_hint ~= nil then
        local sp = kbexp_safe_num(skill_power2, "accuracy", 3, 0) / 100
        local raw_h = Attack.get_custom_param("heal")
        local rh = math.floor(kbexp_num(raw_h, 0) * kbexp_num(Attack.act_size(0), 0) * (1 + sp))
        if common_expa_heal_power ~= nil then rh = kbexp_safe_num(common_expa_heal_power, rh, nil, rh) end
        local mult = 0.7
        if Attack.act_name(0) == "ingeneer" then mult = 0.77 end
        local ok_h, hs = pcall(kbexp_heal_hint, Attack.get_target(), rh, mult, res)
        if ok_h and hs ~= nil then res = res .. hs end
      end
      return res
    end
  end

  if respawn_hint ~= nil then
    local orig_respawn = respawn_hint
    function respawn_hint()
      local res = orig_respawn()
      if res ~= nil and res ~= "" and kbexp_heal_hint ~= nil then
        local sp = kbexp_safe_num(skill_power2, "resurrection", 2, 0) / 100
        local raw_h = Attack.get_custom_param("heal")
        local rh = math.floor(kbexp_num(raw_h, 0) * kbexp_num(Attack.act_size(0), 0) * (1 + sp))
        if common_expa_heal_power ~= nil then rh = kbexp_safe_num(common_expa_heal_power, rh, nil, rh) end
        local ok_h, hs = pcall(kbexp_heal_hint, Attack.get_target(), rh, 2, res)
        if ok_h and hs ~= nil then res = res .. hs end
      end
      return res
    end
  end

  if runemage_respawn_hint ~= nil then
    local orig_rm_respawn = runemage_respawn_hint
    function runemage_respawn_hint()
      local res = orig_rm_respawn()
      if res ~= nil and res ~= "" and kbexp_heal_hint ~= nil then
        local raw_h = Attack.get_custom_param("heal")
        local rm = kbexp_num(Attack.val_restore(0, "mind"), 0)
        local rmax = kbexp_num(Logic.obj_par("runemage_runic", "rune_max"), rm)
        if rm > rmax then rm = rmax end
        local rhp = kbexp_num(Logic.obj_par("runemage_runic", "rune_health_power"), 0)
        local sp = kbexp_safe_num(skill_power2, "resurrection", 2, 0) / 100
        local rh = math.floor(kbexp_num(raw_h, 0) * kbexp_num(Attack.act_size(0), 0) * (1 + sp) * (1 + rm * rhp / 100))
        if common_expa_heal_power ~= nil then rh = kbexp_safe_num(common_expa_heal_power, rh, nil, rh) end
        local ok_h, hs = pcall(kbexp_heal_hint, Attack.get_target(), rh, 1.1, res)
        if ok_h and hs ~= nil then res = res .. hs end
      end
      return res
    end
  end
end
`

func patchCombatExpSys(src []byte) ([]byte, bool, error) {
	if bytes.Contains(src, []byte(combatExpMarker)) && bytes.Contains(src, []byte(combatExpHookStart)) {
		return src, false, nil
	}
	s := string(src)
	s = reExpHookBlock.ReplaceAllString(s, "")
	if i := strings.Index(s, combatExpPrefix); i >= 0 {
		j := strings.LastIndexByte(s[:i], '\n')
		s = s[:j+1]
	}

	m := reExpPosthit.FindStringSubmatchIndex(s)
	if m == nil || len(reExpPosthit.FindAllStringIndex(s, -1)) != 1 {
		return nil, false, errors.New("expirienced_posthit not found exactly once")
	}
	ind := s[m[2]:m[3]]
	nl := s[m[4]:m[5]]
	hookInd := ind + "    "
	header := ind + "function expirienced_posthit(damage,addrage,attacker,receiver,minmax,userdata,hitbacking)" + nl
	hook := hookInd + combatExpHookStart + nl +
		hookInd + "if minmax == 0 then kbexp_prev = nil" + nl +
		hookInd + "elseif (minmax == 1 or minmax == 2) and not hitbacking and kbexp_on_preview ~= nil then local ok_p, er_p = pcall(kbexp_on_preview, damage, attacker, receiver, minmax, 2); if not ok_p then kbexp_last_err = er_p end end" + nl +
		hookInd + combatExpHookEnd + nl

	s = s[:m[0]] + header + hook + s[m[1]:]

	code := combatExpLua
	if nl == "\r\n" {
		code = strings.ReplaceAll(code, "\n", "\r\n")
	}
	if !strings.HasSuffix(s, "\n") {
		s += nl
	}
	out := []byte(s + code)
	if _, err := parse.Parse(bytes.NewReader(out), "exp_system.lua"); err != nil {
		return nil, false, fmt.Errorf("lua syntax after patch: %w", err)
	}
	return out, true, nil
}

func unpatchCombatExpSys(src []byte) ([]byte, bool, error) {
	s := string(src)
	if !strings.Contains(s, combatExpPrefix) && !strings.Contains(s, combatExpHookStart) {
		return src, false, nil
	}
	s = reExpHookBlock.ReplaceAllString(s, "")
	if i := strings.Index(s, combatExpPrefix); i >= 0 {
		j := strings.LastIndexByte(s[:i], '\n')
		s = s[:j+1]
	}
	for strings.HasSuffix(s, "\r\n\r\n") {
		s = s[:len(s)-2]
	}
	for strings.HasSuffix(s, "\n\n") {
		s = s[:len(s)-1]
	}
	out := []byte(s)
	if _, err := parse.Parse(bytes.NewReader(out), "exp_system.lua"); err != nil {
		return nil, false, fmt.Errorf("lua syntax after unpatch: %w", err)
	}
	return out, true, nil
}

func patchCombatExpArena(src []byte) ([]byte, bool, error) {
	if bytes.Contains(src, []byte(combatExpMarker)) {
		return src, false, nil
	}
	s := string(src)
	s = reExpHookBlock.ReplaceAllString(s, "")

	start := strings.Index(s, "function apply_damage(")
	if start < 0 {
		return nil, false, errors.New("apply_damage not found")
	}
	end := strings.Index(s[start+10:], "\nfunction ")
	if end < 0 {
		end = len(s) - start - 10
	}
	end += start + 10
	body := s[start:end]

	m := reApplyDmgRt.FindStringSubmatchIndex(body)
	if m == nil || len(reApplyDmgRt.FindAllStringIndex(body, -1)) != 1 {
		return nil, false, errors.New("return sdmg, add_hero_rage not found exactly once in apply_damage")
	}
	ind := body[m[2]:m[3]]
	nl := body[m[4]:m[5]]
	hook := ind + combatExpHookStart + nl +
		ind + combatExpMarker + nl +
		ind + "if minmax == 0 then kbexp_prev = nil" + nl +
		ind + "elseif (minmax == 1 or minmax == 2) and not hitbacking and kbexp_on_preview ~= nil then local ok_p, er_p = pcall(kbexp_on_preview, sdmg, attacker, receiver, minmax, 1); if not ok_p then kbexp_last_err = er_p end end" + nl +
		ind + combatExpHookEnd + nl

	body = body[:m[0]] + hook + body[m[0]:]
	out := []byte(s[:start] + body + s[end:])
	if _, err := parse.Parse(bytes.NewReader(out), "arena.lua"); err != nil {
		return nil, false, fmt.Errorf("lua syntax after patch: %w", err)
	}
	return out, true, nil
}

func unpatchCombatExpArena(src []byte) ([]byte, bool, error) {
	s := string(src)
	if !strings.Contains(s, combatExpHookStart) {
		return src, false, nil
	}
	s = reExpHookBlock.ReplaceAllString(s, "")
	out := []byte(s)
	if _, err := parse.Parse(bytes.NewReader(out), "arena.lua"); err != nil {
		return nil, false, fmt.Errorf("lua syntax after unpatch: %w", err)
	}
	return out, true, nil
}

func patchCombatExpHint(src []byte) ([]byte, bool, error) {
	if bytes.Contains(src, []byte(combatExpMarker)) && bytes.Contains(src, []byte(combatExpWrapMark)) {
		return src, false, nil
	}
	s := string(src)
	s = reExpHookBlock.ReplaceAllString(s, "")
	if i := strings.Index(s, "-- kbtweak:combat_exp:wrappers"); i >= 0 {
		j := strings.LastIndexByte(s[:i], '\n')
		s = s[:j+1]
	}

	start := strings.Index(s, "function gen_combat_hint")
	if start < 0 {
		return nil, false, errors.New("gen_combat_hint not found")
	}
	end := strings.Index(s[start+10:], "\nfunction ")
	if end < 0 {
		end = len(s) - start - 10
	}
	end += start + 10
	body := s[start:end]

	fm := reCombatHintFn.FindStringSubmatchIndex(body)
	if fm == nil {
		return nil, false, errors.New("gen_combat_hint header not matched")
	}
	body = body[:fm[0]] + body[fm[2]:fm[3]] + "function gen_combat_hint ( kbexp_u )" + body[fm[4]:fm[5]] + body[fm[1]:]

	m := reCombatHintRt.FindStringSubmatchIndex(body)
	if m == nil || len(reCombatHintRt.FindAllStringIndex(body, -1)) != 1 {
		return nil, false, errors.New("return damage..dead..ret not found exactly once in gen_combat_hint")
	}
	ind := body[m[2]:m[3]]
	nl := body[m[4]:m[5]]
	hook := ind + combatExpHookStart + nl +
		ind + combatExpMarker + nl +
		ind + `if kbexp_combat_hint ~= nil then local ok_e, exp_s = pcall(kbexp_combat_hint, min_damage, max_damage, false, kbexp_u); if ok_e and exp_s ~= nil then ret = ret .. exp_s elseif not ok_e then ret = ret .. "<br><color=255,100,100>[kbexp: " .. tostring(exp_s) .. "]</color>" end end` + nl +
		ind + combatExpHookEnd + nl

	body = body[:m[0]] + hook + body[m[0]:]
	s = s[:start] + body + s[end:]

	wrap := combatLogWrappers
	if nl == "\r\n" {
		wrap = strings.ReplaceAll(wrap, "\n", "\r\n")
	}
	if !strings.HasSuffix(s, "\n") {
		s += nl
	}
	out := []byte(s + wrap)
	if _, err := parse.Parse(bytes.NewReader(out), "combat_log.lua"); err != nil {
		return nil, false, fmt.Errorf("lua syntax after patch: %w", err)
	}
	return out, true, nil
}

func unpatchCombatExpHint(src []byte) ([]byte, bool, error) {
	s := string(src)
	if !strings.Contains(s, combatExpHookStart) && !strings.Contains(s, "-- kbtweak:combat_exp:wrappers") && !strings.Contains(s, "function gen_combat_hint ( kbexp_u )") {
		return src, false, nil
	}
	s = reExpHookBlock.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "function gen_combat_hint ( kbexp_u )", "function gen_combat_hint ()")
	if i := strings.Index(s, "-- kbtweak:combat_exp:wrappers"); i >= 0 {
		j := strings.LastIndexByte(s[:i], '\n')
		s = s[:j+1]
	}
	for strings.HasSuffix(s, "\r\n\r\n") {
		s = s[:len(s)-2]
	}
	for strings.HasSuffix(s, "\n\n") {
		s = s[:len(s)-1]
	}
	out := []byte(s)
	if _, err := parse.Parse(bytes.NewReader(out), "combat_log.lua"); err != nil {
		return nil, false, fmt.Errorf("lua syntax after unpatch: %w", err)
	}
	return out, true, nil
}

func patchCombatExpMassHint(src []byte) ([]byte, bool, error) {
	if bytes.Contains(src, []byte(combatExpMarker)) {
		return src, false, nil
	}
	s := string(src)
	s = reExpHookBlock.ReplaceAllString(s, "")

	start := strings.Index(s, "function mass_attack_hint_gen()")
	if start < 0 {
		return nil, false, errors.New("mass_attack_hint_gen not found")
	}
	body := s[start:]
	m := reMassHintRt.FindStringSubmatchIndex(body)
	if m == nil || len(reMassHintRt.FindAllStringIndex(body, -1)) != 1 {
		return nil, false, errors.New("return res not found exactly once in mass_attack_hint_gen")
	}
	ind := body[m[2]:m[3]]
	nl := body[m[4]:m[5]]
	hook := ind + combatExpHookStart + nl +
		ind + combatExpMarker + nl +
		ind + `if res ~= "" and kbexp_combat_hint ~= nil then local ok_e, exp_s = pcall(kbexp_combat_hint, nil, nil, true); if ok_e and exp_s ~= nil then res = res .. exp_s elseif not ok_e then res = res .. "<color=255,100,100>[kbexp: " .. tostring(exp_s) .. "]</color>" end end` + nl +
		ind + combatExpHookEnd + nl

	body = body[:m[0]] + hook + body[m[0]:]
	out := []byte(s[:start] + body)
	if _, err := parse.Parse(bytes.NewReader(out), "hint_gen_scripts.lua"); err != nil {
		return nil, false, fmt.Errorf("lua syntax after patch: %w", err)
	}
	return out, true, nil
}

func unpatchCombatExpMassHint(src []byte) ([]byte, bool, error) {
	s := string(src)
	if !strings.Contains(s, combatExpHookStart) {
		return src, false, nil
	}
	s = reExpHookBlock.ReplaceAllString(s, "")
	out := []byte(s)
	if _, err := parse.Parse(bytes.NewReader(out), "hint_gen_scripts.lua"); err != nil {
		return nil, false, fmt.Errorf("lua syntax after unpatch: %w", err)
	}
	return out, true, nil
}

func patchCombatExpLng(src []byte) ([]byte, bool, error) {
	lines, bom := decodeLng(src)
	cr := ""
	if len(lines) > 0 && strings.HasSuffix(lines[0], "\r") {
		cr = "\r"
	}
	have := map[string]bool{}
	for _, l := range lines {
		body := strings.TrimRight(l, "\r")
		if k := strings.IndexByte(body, '='); k > 0 {
			have[body[:k]] = true
		}
	}
	want := []string{
		"kbexp_unit=Опыт отряда:",
		"kbexp_lvl=ур.",
		"kbexp_max=макс.",
		"kbexp_cap=лимит раундов",
		"kbexp_phantom=фантом",
		"kbexp_up=[Уровень!]",
		"kbexp_up_maybe=[Уровень?]",
		"kbexp_pet=Опыт Дракончика:",
		"kbexp_magic_none=Опыт отрядам: нет (магия героя)",
	}
	var add []string
	for _, w := range want {
		key := w[:strings.IndexByte(w, '=')]
		if !have[key] {
			add = append(add, w)
		}
	}
	if len(add) == 0 {
		return src, false, nil
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if !strings.Contains(strings.Join(lines, "\n"), "// kbtweak:combat_exp") {
		lines = append(lines, "// kbtweak:combat_exp"+cr)
	}
	for _, a := range add {
		lines = append(lines, a+cr)
	}
	lines = append(lines, "")
	return encodeLng(lines, bom), true, nil
}

func unpatchCombatExpLng(src []byte) ([]byte, bool, error) {
	lines, bom := decodeLng(src)
	changed := false
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		body := strings.TrimRight(l, "\r")
		if body == "// kbtweak:combat_exp" || strings.HasPrefix(body, "kbexp_") {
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
