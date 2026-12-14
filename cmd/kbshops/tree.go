package main

// The save's "savedata" is a tree of typed nodes. Live shop stock of every visited island
// is in root -> session -> lus -> lubodies -> <actor> -> vars.

import (
	"encoding/binary"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

type node struct {
	Key  string
	Type uint32
	Kids []*node
	Raw  []byte // leaf value bytes (types 0, 3, 4..7)
	Str  string // types 2 and 3
}

func (n *node) child(k string) *node {
	if n == nil {
		return nil
	}
	for _, c := range n.Kids {
		if c.Key == k {
			return c
		}
	}
	return nil
}

// str is the string value, "" for a missing node.
func (n *node) str() string {
	if n == nil {
		return ""
	}
	return n.Str
}

func (n *node) path(ks ...string) *node {
	for _, k := range ks {
		n = n.child(k)
	}
	return n
}

// num returns an integer leaf value (types 4 and 5; 6 is a float).
func (n *node) num() (int, bool) {
	if n == nil || len(n.Raw) != 4 {
		return 0, false
	}
	v := binary.LittleEndian.Uint32(n.Raw)
	switch n.Type {
	case 4:
		return int(int32(v)), true
	case 5:
		return int(v), true
	case 6:
		return int(math.Float32frombits(v)), true
	}
	return 0, false
}

type reader struct {
	b   []byte
	pos int
}

func (r *reader) u32() (uint32, error) {
	if r.pos+4 > len(r.b) {
		return 0, fmt.Errorf("eof at %d", r.pos)
	}
	v := binary.LittleEndian.Uint32(r.b[r.pos:])
	r.pos += 4
	return v, nil
}

func (r *reader) bytes(n uint32) ([]byte, error) {
	if uint64(r.pos)+uint64(n) > uint64(len(r.b)) {
		return nil, fmt.Errorf("eof at %d (need %d)", r.pos, n)
	}
	v := r.b[r.pos : r.pos+int(n)]
	r.pos += int(n)
	return v, nil
}

func (r *reader) key(named bool) (string, error) {
	if !named {
		return "", nil
	}
	l, err := r.u32()
	if err != nil {
		return "", err
	}
	k, err := r.bytes(l)
	return string(k), err
}

func (r *reader) node(typ uint32, named bool) (*node, error) {
	n := &node{Type: typ}
	if typ == 1 {
		flags, err := r.u32()
		if err != nil {
			return nil, err
		}
		if n.Key, err = r.key(named); err != nil {
			return nil, err
		}
		cnt, err := r.u32()
		if err != nil {
			return nil, err
		}
		if uint64(cnt)*4 > uint64(len(r.b)-r.pos) {
			return nil, fmt.Errorf("bad child count %d at %d", cnt, r.pos)
		}
		types := make([]uint32, cnt)
		for i := range types {
			types[i], _ = r.u32()
		}
		for _, t := range types {
			c, err := r.node(t, flags&4 == 0)
			if err != nil {
				return nil, err
			}
			n.Kids = append(n.Kids, c)
		}
		return n, nil
	}
	var err error
	if n.Key, err = r.key(named); err != nil {
		return nil, err
	}
	switch typ {
	case 0, 3:
		l, err := r.u32()
		if err != nil {
			return nil, err
		}
		if n.Raw, err = r.bytes(l); err != nil {
			return nil, err
		}
		if typ == 3 {
			n.Str = string(n.Raw)
		}
	case 2:
		l, err := r.u32()
		if err != nil {
			return nil, err
		}
		b, err := r.bytes(l * 2)
		if err != nil {
			return nil, err
		}
		u := make([]uint16, l)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(b[2*i:])
		}
		n.Str = strings.TrimRight(string(utf16.Decode(u)), "\x00")
	case 4, 5, 6:
		if n.Raw, err = r.bytes(4); err != nil {
			return nil, err
		}
	case 7:
		if n.Raw, err = r.bytes(8); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown node type %d at %d", typ, r.pos)
	}
	return n, nil
}

func parseTree(b []byte) (*node, error) {
	r := &reader{b: b}
	root, err := r.node(1, true)
	if err != nil {
		return nil, err
	}
	if r.pos != len(b) {
		return root, fmt.Errorf("tree ends at %d of %d bytes", r.pos, len(b))
	}
	return root, nil
}

var hintKeyRe = regexp.MustCompile(`^itext_([a-z0-9_]+?)_(\d+)_hint$`)

// liveShops reads the current stock of every shop on visited islands from lubodies.
func liveShops(root *node) ([]shop, error) {
	lb := root.path("session", "lus", "lubodies")
	if lb == nil {
		return nil, fmt.Errorf("no session/lus/lubodies in the save")
	}
	var out []shop
	seen := map[string]int{}
	for _, a := range lb.Kids {
		if a.Key == "hero" || strings.HasPrefix(a.Key, "hero@") {
			continue
		}
		vars := a.child("vars")
		if vars == nil || vars.Type != 1 {
			continue
		}
		hint := vars.path("hint", "strg").str()
		if !strings.HasPrefix(hint, "itext_") {
			continue
		}
		sh := shop{Hint: hint, ObjID: a.Key, Atom: strings.SplitN(a.Key, "@", 2)[0]}
		if m := hintKeyRe.FindStringSubmatch(hint); m != nil {
			sh.Island = m[1]
		}
		if st := vars.path(".items", "strg"); st != nil {
			for _, it := range st.Kids {
				sl := it.child("slruck")
				if sl == nil {
					continue
				}
				p := strings.SplitN(sl.str(), ",", 2)
				if len(p) != 2 {
					continue
				}
				c, err := strconv.Atoi(strings.TrimSpace(p[1]))
				if err != nil || c <= 0 {
					continue
				}
				sh.Items = addCount(sh.Items, it.Key, c)
			}
		}
		if s := vars.path(".spells", "strg", "s"); s != nil {
			for _, sp := range s.Kids {
				if c, ok := sp.num(); ok && c > 0 && (sp.Type == 4 || sp.Type == 5) {
					sh.Items = addCount(sh.Items, sp.Key, c)
				}
			}
		}
		if su := vars.path(".shopunits", "strg"); su != nil && su.Str != "" {
			p := strings.Split(su.Str, "/")
			for j := 0; j+1 < len(p); j += 2 {
				if p[j] != "" && p[j+1] != "0" {
					sh.Units = append(sh.Units, [2]string{p[j], p[j+1]})
				}
			}
		}
		if len(sh.Items) == 0 && len(sh.Units) == 0 {
			continue
		}
		if i, ok := seen[hint]; ok {
			// the same hint on two actors: keep both stocks under one key
			out[i].Items = append(out[i].Items, sh.Items...)
			out[i].Units = append(out[i].Units, sh.Units...)
			continue
		}
		seen[hint] = len(out)
		out = append(out, sh)
	}
	return out, nil
}

// addCount adds (id, count); the same id in two slots is summed.
func addCount(items [][2]string, id string, c int) [][2]string {
	for i := range items {
		if items[i][0] == id {
			old, _ := strconv.Atoi(items[i][1])
			items[i][1] = strconv.Itoa(old + c)
			return items
		}
	}
	return append(items, [2]string{id, strconv.Itoa(c)})
}
