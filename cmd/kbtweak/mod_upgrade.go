package main

// Module "upgrade": adds the bonuses of the next upgrade tier under its name
// inside the item tooltip (gen_itm_upgrade in items_hint.lua).

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/yuin/gopher-lua/parse"
)

const upgradeMarker = "-- kbtweak:upgrade"

var upgradeTargets = []target{
	{"Принцесса, Орки, Чемпион, Защитник", `sessions\addon\ses.kfs`, "items_hint.lua"},
	{"Красные пески", `sessions\red_sands\red_sands_ses.kfs`, "scripts/items_hint.lua"},
	{"Princess Rise", "", `sessions\princess_rise\scripts\items_hint.lua`},
}

var (
	reUpgFnt       = regexp.MustCompile(`(?m)^([ \t]*)local fnt=""[ \t]*\r?\n`)
	reUpgLine      = regexp.MustCompile(`(?m)^([ \t]*)mr=mr\.\."<br>"\.\.fnt\.\." - <label=itm_"\.\.text_dec\(upgrade,i\)\.\."_name>"[ \t]*(\r?\n)`)
	reUpgFindBlock = regexp.MustCompile(`(?m)^[ \t]*-- kbtweak:upgrade\r?\n[ \t]*local nxt=nil\r?\n[ \t]*for j=1,count do if Obj\.name\(\)==text_dec\(upgrade,j\) then nxt=j\+1 end end\r?\n`)
	reUpgAddLine   = regexp.MustCompile(`(?m)^[ \t]*if nxt~=nil and i==nxt then mr=mr\.\."<br><label=itm_"\.\.text_dec\(upgrade,i\)\.\."_hint><br>" end\r?\n`)
)

func patchUpgradeLua(src []byte) ([]byte, bool, error) {
	s := string(src)
	if strings.Contains(s, upgradeMarker) {
		return src, false, nil
	}
	start := strings.Index(s, "function gen_itm_upgrade()")
	if start < 0 {
		return nil, false, errors.New("gen_itm_upgrade not found")
	}
	end := strings.Index(s[start+10:], "\nfunction ")
	if end < 0 {
		end = len(s) - start - 10
	}
	end += start + 10
	body := s[start:end]

	nl := "\n"
	if strings.Contains(body, "\r\n") {
		nl = "\r\n"
	}
	m := reUpgFnt.FindStringSubmatchIndex(body)
	if m == nil || len(reUpgFnt.FindAllStringIndex(body, -1)) != 1 {
		return nil, false, errors.New(`'local fnt=""' not found exactly once`)
	}
	ind := body[m[2]:m[3]]
	find := ind + upgradeMarker + nl +
		ind + "local nxt=nil" + nl +
		ind + "for j=1,count do if Obj.name()==text_dec(upgrade,j) then nxt=j+1 end end" + nl
	body = body[:m[1]] + find + body[m[1]:]

	l := reUpgLine.FindStringSubmatchIndex(body)
	if l == nil || len(reUpgLine.FindAllStringIndex(body, -1)) != 1 {
		return nil, false, errors.New("upgrade name line not found exactly once")
	}
	ind2 := body[l[2]:l[3]]
	add := ind2 + `if nxt~=nil and i==nxt then mr=mr.."<br><label=itm_"..text_dec(upgrade,i).."_hint><br>" end` + nl
	body = body[:l[1]] + add + body[l[1]:]

	out := []byte(s[:start] + body + s[end:])
	if _, err := parse.Parse(bytes.NewReader(out), "items_hint.lua"); err != nil {
		return nil, false, fmt.Errorf("lua syntax after patch: %w", err)
	}
	return out, true, nil
}

func unpatchUpgradeLua(src []byte) ([]byte, bool, error) {
	s := string(src)
	if !strings.Contains(s, upgradeMarker) && !reUpgAddLine.MatchString(s) {
		return src, false, nil
	}
	s2 := reUpgFindBlock.ReplaceAllString(s, "")
	s2 = reUpgAddLine.ReplaceAllString(s2, "")
	if s2 == s {
		return src, false, nil
	}
	out := []byte(s2)
	if _, err := parse.Parse(bytes.NewReader(out), "items_hint.lua"); err != nil {
		return nil, false, fmt.Errorf("lua syntax after unpatch: %w", err)
	}
	return out, true, nil
}
