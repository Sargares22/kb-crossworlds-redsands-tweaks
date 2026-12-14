// kbshops: read the newest King's Bounty: Crossworlds save and build an HTML page
// or Lua data table with the current stock of every shop (items, scrolls, troops).
// Usage: kbshops [-save file.sav] [-out shops.html] [-lua kbshops_data.lua] [-noopen]
package main

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"flag"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"kbtweak/kbdata"
)

func newestSave() (string, error) {
	dir := kbdata.SaveDir()
	m, _ := filepath.Glob(filepath.Join(dir, "*.sav"))
	var best string
	var bt time.Time
	for _, f := range m {
		if strings.HasPrefix(filepath.Base(f), "$") {
			continue
		}
		st, err := os.Stat(f)
		if err == nil && st.ModTime().After(bt) {
			best, bt = f, st.ModTime()
		}
	}
	if best == "" {
		return "", fmt.Errorf("no saves in %s", dir)
	}
	return best, nil
}

func readSave(path string) ([]byte, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name != "savedata" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
		if len(b) > 12 && string(b[:4]) == "slcb" {
			r, err := zlib.NewReader(bytes.NewReader(b[12:]))
			if err != nil {
				return nil, err
			}
			return io.ReadAll(r)
		}
		return b, nil
	}
	return nil, fmt.Errorf("no savedata in %s", path)
}

// ---------- localization ----------

type loc map[string]string

func (l loc) addLng(data []byte) {
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0xfe {
		data = data[2:]
	}
	u := make([]uint16, len(data)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(data[2*i:])
	}
	for _, line := range strings.Split(string(utf16.Decode(u)), "\n") {
		line = strings.TrimRight(line, "\r")
		if i := strings.IndexByte(line, '='); i > 0 && !strings.HasPrefix(line, "//") {
			l[line[:i]] = line[i+1:]
		}
	}
}

func (l loc) addKfs(path string) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return
	}
	defer z.Close()
	for _, f := range z.File {
		n := strings.ToLower(f.Name)
		if !strings.HasPrefix(filepath.Base(n), "rus_") || !strings.HasSuffix(n, ".lng") || strings.Contains(n, "rus_chat") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		l.addLng(b)
	}
}

func (l loc) addDir(dir string) {
	filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && strings.HasSuffix(strings.ToLower(p), ".lng") &&
			strings.Contains(strings.ToLower(p), `rus`) && !strings.Contains(strings.ToLower(p), "rus_chat") {
			if b, err := os.ReadFile(p); err == nil {
				l.addLng(b)
			}
		}
		return nil
	})
}

var tagRe = regexp.MustCompile(`<[^>]*>|\^[^^]*\^`)
var labelRefRe = regexp.MustCompile(`^<label=([^>]+)>$`)

func (l loc) resolve(key string, depth int) (string, bool) {
	v, ok := l[key]
	if !ok || depth > 4 {
		return "", false
	}
	if m := labelRefRe.FindStringSubmatch(strings.TrimSpace(v)); m != nil {
		return l.resolve(m[1], depth+1)
	}
	v = tagRe.ReplaceAllString(v, "")
	return strings.TrimSpace(v), v != ""
}

func (l loc) get(def string, keys ...string) string {
	for _, k := range keys {
		if v, ok := l.resolve(k, 0); ok && v != "" {
			return v
		}
	}
	return def
}

// ---------- parsing ----------

type shop struct {
	Island, ObjID, Atom, Hint string
	Items                     [][2]string // id, count (scrolls are spell_*)
	Units                     [][2]string // name, count
	Opened                    bool
}

func main() {
	savePath := flag.String("save", "", "save file (default: newest)")
	gameFlag := flag.String("game", "", "game folder (default: auto-detect)")
	outPath := flag.String("out", "shops.html", "output HTML")
	noOpen := flag.Bool("noopen", false, "do not open the page")
	luaOut := flag.String("lua", "", "write the shop hint data (Lua) to this file instead of HTML")
	flag.Parse()

	if *savePath == "" {
		p, err := newestSave()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		*savePath = p
	}
	data, err := readSave(*savePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "save:", err)
		os.Exit(1)
	}
	root, err := parseTree(data)
	if err != nil {
		fmt.Fprintln(os.Stderr, "save tree:", err)
		os.Exit(1)
	}
	shops, err := liveShops(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *luaOut != "" {
		var ob strings.Builder
		st, _ := os.Stat(*savePath)
		ob.WriteString("-- written by kbshops from the newest save; read by the shop hint (kbtweak)\n")
		fmt.Fprintf(&ob, "KBSHOPS_TIME=%q\nKBSHOPS={\n", st.ModTime().Format("02.01 15:04"))
		ident := regexp.MustCompile(`^[a-zA-Z0-9_]+$`)
		for _, s := range shops {
			if s.Hint == "" || (len(s.Items) == 0 && len(s.Units) == 0) {
				continue
			}
			fmt.Fprintf(&ob, "[%q]={k=%q,i={", s.Hint, kbdata.KindKey(s.Atom))
			for _, it := range s.Items {
				if ident.MatchString(it[0]) {
					fmt.Fprintf(&ob, "%q,%q,", it[0], it[1])
				}
			}
			ob.WriteString("},u={")
			for _, u := range s.Units {
				if ident.MatchString(u[0]) {
					fmt.Fprintf(&ob, "%q,%q,", u[0], u[1])
				}
			}
			ob.WriteString("}},\n")
		}
		ob.WriteString("}\n")
		tmp := *luaOut + ".tmp"
		if err := os.WriteFile(tmp, []byte(ob.String()), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := os.Rename(tmp, *luaOut); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	gameDir := *gameFlag
	if gameDir == "" {
		gameDir = kbdata.DetectGameDir()
	}

	L := loc{}
	if gameDir != "" {
		L.addKfs(filepath.Join(gameDir, "data", "data.kfs"))
		L.addKfs(filepath.Join(gameDir, "sessions", "addon", "ses.kfs"))
		L.addKfs(filepath.Join(gameDir, "sessions", "addon", "loc_ses.kfs"))
		base := filepath.Base(*savePath)
		switch {
		case strings.HasPrefix(base, "red_sands"):
			L.addKfs(filepath.Join(gameDir, "sessions", "red_sands", "red_sands_data.kfs"))
			L.addKfs(filepath.Join(gameDir, "sessions", "red_sands", "red_sands_ses.kfs"))
		case strings.HasPrefix(base, "princess_rise"):
			L.addDir(filepath.Join(gameDir, "sessions", "princess_rise"))
		}
	}

	itemName := func(it [2]string) string {
		n := itemName1(L, it[0])
		if it[1] != "1" {
			n += " ×" + it[1]
		}
		return n
	}
	unitName := func(id string) string { return L.get(id, "cpsn_"+id, "cpn_"+id) }
	island := func(id string) string { return L.get(id, id+"_full", id) }
	shopName := func(s shop) string {
		if s.Hint != "" {
			if n := L.get("", s.Hint); n != "" {
				return n
			}
		}
		return s.Atom
	}

	type group struct {
		key, name string
		shops     []shop
	}
	gm := map[string]*group{}
	var order []string
	withStock, missingNames := 0, 0
	for _, s := range shops {
		if len(s.Items) == 0 && len(s.Units) == 0 {
			continue
		}
		withStock++
		ik := island(s.Island)
		g := gm[ik]
		if g == nil {
			g = &group{key: s.Island, name: ik}
			gm[ik] = g
			order = append(order, ik)
		}
		g.shops = append(g.shops, s)
	}
	sort.SliceStable(order, func(i, j int) bool { return gm[order[i]].name < gm[order[j]].name })
	var sb strings.Builder
	esc := html.EscapeString
	base := filepath.Base(*savePath)
	st, _ := os.Stat(*savePath)
	fmt.Fprintf(&sb, pageHead, esc(base), st.ModTime().Format("02.01.2006 15:04"), withStock, len(order))
	sb.WriteString(`<nav>`)
	for _, k := range order {
		fmt.Fprintf(&sb, `<a href="#i-%s">%s <span>%d</span></a>`, esc(gm[k].key), esc(gm[k].name), len(gm[k].shops))
	}
	sb.WriteString(`</nav><main>`)
	for _, k := range order {
		g := gm[k]
		fmt.Fprintf(&sb, `<section id="i-%s"><h2>%s</h2><div class="grid">`, esc(g.key), esc(g.name))
		for _, s := range g.shops {
			name := shopName(s)
			if name == s.Atom {
				missingNames++
				fmt.Fprintf(&sb, `<article><h3 class="gen">%s</h3>`, esc(kbdata.KindName(s.Atom)))
			} else {
				fmt.Fprintf(&sb, `<article><h3>%s</h3>`, esc(name))
			}
			if len(s.Items) > 0 {
				sb.WriteString(`<ul class="items">`)
				for _, it := range s.Items {
					cls := "it"
					if strings.HasPrefix(it[0], "spell_") {
						cls = "sc"
					}
					fmt.Fprintf(&sb, `<li class="%s">%s</li>`, cls, esc(itemName(it)))
				}
				sb.WriteString(`</ul>`)
			}
			if len(s.Units) > 0 {
				sb.WriteString(`<ul class="units">`)
				for _, u := range s.Units {
					cnt := u[1]
					if cnt == "9999" {
						cnt = "∞"
					}
					fmt.Fprintf(&sb, `<li>%s <b>%s</b></li>`, esc(unitName(u[0])), esc(cnt))
				}
				sb.WriteString(`</ul>`)
			}
			sb.WriteString(`</article>`)
		}
		sb.WriteString(`</div></section>`)
	}
	sb.WriteString(pageTail)
	if err := os.WriteFile(*outPath, []byte(sb.String()), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("save %s: %d shop objects, %d with stock, %d islands, %d without Russian name -> %s\n",
		base, len(shops), withStock, len(order), missingNames, *outPath)
	_ = strconv.Itoa
	if !*noOpen {
		exec.Command("rundll32", "url.dll,FileProtocolHandler", *outPath).Start()
	}
}

const pageHead = `<!DOCTYPE html><html lang="ru"><head><meta charset="utf-8"><title>Магазины — King's Bounty</title>
<meta name="viewport" content="width=device-width,initial-scale=1">
<style>
:root{--bg:#14110d;--card:#211b14;--line:#3a2f22;--ink:#efe3cc;--dim:#a8977b;--gold:#e2b25a;--item:#cfe0ff;--scroll:#c9a2ff;--unit:#9fe0a8}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--ink);font:15px/1.45 "Segoe UI",system-ui,sans-serif}
header{padding:20px 28px 8px;display:flex;flex-wrap:wrap;gap:12px 24px;align-items:baseline}
h1{margin:0;font:600 24px Georgia,serif;color:var(--gold)}.meta{color:var(--dim)}
#q{margin-left:auto;background:var(--card);border:1px solid var(--line);color:var(--ink);padding:8px 12px;border-radius:8px;width:min(340px,100%%);font:inherit}
nav{position:sticky;top:0;z-index:2;background:rgba(20,17,13,.95);backdrop-filter:blur(4px);padding:10px 28px;display:flex;flex-wrap:wrap;gap:6px;border-bottom:1px solid var(--line)}
nav a{color:var(--ink);text-decoration:none;padding:4px 10px;border:1px solid var(--line);border-radius:999px;font-size:13px}
nav a:hover{border-color:var(--gold)}nav a span{color:var(--dim)}
main{padding:8px 28px 40px}section{margin-top:22px;scroll-margin-top:60px}
h2{font:600 19px Georgia,serif;color:var(--gold);margin:0 0 10px;border-bottom:1px solid var(--line);padding-bottom:4px}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(250px,1fr));gap:12px}
article{background:var(--card);border:1px solid var(--line);border-radius:10px;padding:12px 14px}
h3{margin:0 0 8px;font-size:15px}h3.gen{color:var(--dim);font-style:italic}ul{list-style:none;margin:0;padding:0}li{padding:1px 0}
.items li.it{color:var(--item)}.items li.sc{color:var(--scroll)}.units{margin-top:6px;border-top:1px dashed var(--line);padding-top:6px}
.units li{color:var(--unit)}.units b{color:var(--ink);font-weight:600}
mark{background:#6b4f12;color:#fff;border-radius:3px}.hide{display:none}
.legend{color:var(--dim);font-size:13px}.legend i{font-style:normal}
</style></head><body>
<header><h1>Магазины</h1><span class="meta">сейв %s · %s · домиков с товаром: %d · островов: %d</span>
<span class="legend"><i style="color:var(--item)">предметы</i> · <i style="color:var(--scroll)">свитки</i> · <i style="color:var(--unit)">отряды</i></span>
<input id="q" placeholder="Найти предмет или отряд…" autofocus></header>
`

const pageTail = `</main>
<script>
const q=document.getElementById('q');
q.addEventListener('input',()=>{const t=q.value.trim().toLowerCase();
document.querySelectorAll('article').forEach(a=>{
 let hit=!t;a.querySelectorAll('li,h3').forEach(li=>{const s=li.dataset.t??(li.dataset.t=li.innerHTML);
  if(t&&li.textContent.toLowerCase().includes(t)){hit=true;li.innerHTML=s.replace(new RegExp('('+t.replace(/[.*+?^${}()|[\]\\]/g,'\\$&')+')','ig'),'<mark>$1</mark>')}else li.innerHTML=s});
 a.classList.toggle('hide',!hit)});
document.querySelectorAll('section').forEach(s=>s.classList.toggle('hide',!s.querySelector('article:not(.hide)')))});
</script></body></html>`

func itemName1(L loc, id string) string {
	if strings.HasPrefix(id, "spell_") {
		if n := L.get("", id+"_name"); n != "" {
			return "Свиток: " + n
		}
	}
	return L.get(id, "itm_"+id+"_name")
}
