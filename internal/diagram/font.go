package diagram

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
)

// missingEm is the fallback advance (in ems) for code points absent from the font cmap.
const missingEm = 1.1

var be = binary.BigEndian

// Font holds parsed OpenType metrics for single-axis (wght) variable or static fonts:
// cmap, hmtx advances, fvar/avar weight normalization, HVAR/GDEF deltas, and GPOS PairPos kerning.
type Font struct {
	unitsPerEm float64
	ascii      [128]int32
	cmap       map[rune]uint16
	advances   []uint16
	axis       [3]float64
	avar       [][2]float64
	hvar       *varStore
	hvarMap    []uint32
	gdef       *varStore
	kern       [][]pairSubtable
}

func ParseFont(b []byte) (*Font, error) {
	tables, err := directory(b)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"head", "cmap", "hhea", "hmtx", "maxp"} {
		if tables[name] == nil {
			return nil, fmt.Errorf("font: no %s table", name)
		}
	}
	if len(tables["head"]) < 20 || len(tables["hhea"]) < 36 || len(tables["maxp"]) < 6 {
		return nil, errors.New("font: truncated required table")
	}
	upem := be.Uint16(tables["head"][18:])
	metrics := int(be.Uint16(tables["hhea"][34:]))
	glyphs := int(be.Uint16(tables["maxp"][4:]))
	if upem == 0 || metrics == 0 || glyphs == 0 || len(tables["hmtx"]) < 4*metrics {
		return nil, errors.New("font: invalid metrics tables")
	}
	f := &Font{unitsPerEm: float64(upem)}
	if err := f.parseCmap(tables["cmap"]); err != nil {
		return nil, err
	}
	f.advances = make([]uint16, glyphs)
	for g := range glyphs {
		f.advances[g] = be.Uint16(tables["hmtx"][4*min(g, metrics-1):])
	}
	if fv := tables["fvar"]; len(fv) >= 12 {
		off, count, size := int(be.Uint16(fv[4:])), int(be.Uint16(fv[8:])), int(be.Uint16(fv[10:]))
		for i := range count {
			if size < 16 || off+(i+1)*size > len(fv) {
				break
			}
			a := fv[off+i*size:]
			if string(a[:4]) == "wght" {
				f.axis = [3]float64{fixed(a[4:]), fixed(a[8:]), fixed(a[12:])}
			}
		}
	}
	// avar maps normalized coordinates for the single wght axis (segment map 0).
	if av := tables["avar"]; len(av) >= 10 {
		n := int(be.Uint16(av[8:]))
		for i := range n {
			if 10+4*(i+1) > len(av) {
				break
			}
			p := av[10+4*i:]
			f.avar = append(f.avar, [2]float64{f2dot14(p), f2dot14(p[2:])})
		}
	}
	if hv := tables["HVAR"]; hv != nil {
		if f.hvar, err = parseVarStore(hv, int(be.Uint32(hv[4:]))); err != nil {
			return nil, fmt.Errorf("font: HVAR: %w", err)
		}
		if off := int(be.Uint32(hv[8:])); off != 0 {
			f.hvarMap = parseDeltaSetIndexMap(hv[off:])
		}
	}
	if gd := tables["GDEF"]; gd != nil && be.Uint16(gd[2:]) >= 3 {
		if off := int(be.Uint32(gd[14:])); off != 0 {
			if f.gdef, err = parseVarStore(gd, off); err != nil {
				return nil, fmt.Errorf("font: GDEF: %w", err)
			}
		}
	}
	if gp := tables["GPOS"]; gp != nil {
		f.kern = parseKern(gp)
	}
	return f, nil
}

func (f *Font) glyph(r rune) (uint16, bool) {
	if uint32(r) < 128 {
		g := f.ascii[r]
		return uint16(g), g >= 0
	}
	g, ok := f.cmap[r]
	return g, ok
}

func (f *Font) measureRun(s string, norm float64, units float64, prev uint16, kerned bool) (float64, uint16, bool) {
	for _, r := range s {
		g, ok := f.glyph(r)
		if !ok {
			units += missingEm * f.unitsPerEm
			kerned = false
			continue
		}
		units += f.advance(g, norm)
		if kerned {
			units += f.kerning(prev, g, norm)
		}
		prev, kerned = g, true
	}
	return units, prev, kerned
}

func (f *Font) measureRune(r rune, norm float64, units float64, prev uint16, kerned bool) (float64, uint16, bool) {
	g, ok := f.glyph(r)
	if !ok {
		return units + missingEm*f.unitsPerEm, prev, false
	}
	units += f.advance(g, norm)
	if kerned {
		units += f.kerning(prev, g, norm)
	}
	return units, g, true
}

func (f *Font) Width(label string, size, weight float64) float64 {
	n := f.normalize(weight)
	units, _, _ := f.measureRun(label, n, 0, 0, false)
	return units * size / f.unitsPerEm
}

func directory(b []byte) (map[string][]byte, error) {
	if len(b) < 12 {
		return nil, errors.New("font: short file")
	}
	n := int(be.Uint16(b[4:]))
	if len(b) < 12+16*n {
		return nil, errors.New("font: short table directory")
	}
	t := map[string][]byte{}
	for i := range n {
		r := b[12+16*i:]
		off, ln := be.Uint32(r[8:]), be.Uint32(r[12:])
		if uint64(off)+uint64(ln) > uint64(len(b)) {
			return nil, fmt.Errorf("font: table %q exceeds the file", r[:4])
		}
		t[string(r[:4])] = b[off : off+ln]
	}
	return t, nil
}

func fixed(b []byte) float64   { return float64(int32(be.Uint32(b))) / 65536 }
func f2dot14(b []byte) float64 { return float64(int16(be.Uint16(b))) / 16384 }

func (f *Font) parseCmap(c []byte) error {
	var best []byte
	format := 0
	for i := range int(be.Uint16(c[2:])) {
		r := c[4+8*i:]
		pid, eid := be.Uint16(r), be.Uint16(r[2:])
		if pid != 0 && (pid != 3 || eid != 1 && eid != 10) {
			continue
		}
		st := c[be.Uint32(r[4:]):]
		if v := int(be.Uint16(st)); (v == 12 || v == 4) && v > format {
			best, format = st, v
		}
	}
	for i := range f.ascii {
		f.ascii[i] = -1
	}
	f.cmap = map[rune]uint16{}
	setGlyph := func(cp rune, gid uint16) {
		if uint32(cp) < 128 {
			f.ascii[cp] = int32(gid)
		} else {
			f.cmap[cp] = gid
		}
	}
	switch format {
	case 12:
		for i := range int(be.Uint32(best[12:])) {
			g := best[16+12*i:]
			start, end, gid := be.Uint32(g), be.Uint32(g[4:]), be.Uint32(g[8:])
			for cp := start; cp <= end; cp++ {
				setGlyph(rune(cp), uint16(gid+cp-start))
			}
		}
	case 4:
		segX2 := int(be.Uint16(best[6:]))
		for s := 0; s < segX2/2; s++ {
			end, start := int(be.Uint16(best[14+2*s:])), int(be.Uint16(best[16+segX2+2*s:]))
			delta := be.Uint16(best[16+2*segX2+2*s:])
			ro := int(be.Uint16(best[16+3*segX2+2*s:]))
			for cp := start; cp <= end && cp != 0xFFFF; cp++ {
				gid := uint16(cp) + delta
				if ro != 0 {
					if gid = be.Uint16(best[16+3*segX2+2*s+ro+2*(cp-start):]); gid != 0 {
						gid += delta
					}
				}
				if gid != 0 {
					setGlyph(rune(cp), gid)
				}
			}
		}
	default:
		return errors.New("font: no Unicode cmap subtable of format 4 or 12")
	}
	return nil
}

func (f *Font) normalize(wght float64) float64 {
	lo, def, hi := f.axis[0], f.axis[1], f.axis[2]
	if lo == 0 && def == 0 && hi == 0 {
		return 0
	}
	v := 0.0
	switch {
	case wght < def && def > lo:
		v = -(def - max(wght, lo)) / (def - lo)
	case wght > def && hi > def:
		v = (min(wght, hi) - def) / (hi - def)
	}
	for i := 1; i < len(f.avar); i++ {
		a, b := f.avar[i-1], f.avar[i]
		if v <= b[0] {
			if b[0] > a[0] {
				v = a[1] + (b[1]-a[1])*(v-a[0])/(b[0]-a[0])
			} else {
				v = b[1]
			}
			break
		}
	}
	return math.Round(v*16384) / 16384
}

func (f *Font) advance(g uint16, n float64) float64 {
	adv := float64(f.advances[g])
	if f.hvar == nil {
		return adv
	}
	idx := uint32(g)
	if f.hvarMap != nil {
		idx = f.hvarMap[min(int(g), len(f.hvarMap)-1)]
	}
	return adv + f.hvar.delta(idx, n)
}

func (f *Font) kerning(left, right uint16, n float64) float64 {
	sum := 0.0
	for _, lookup := range f.kern {
		for _, st := range lookup {
			if v, ok := st.lookup(left, right, f.gdef, n); ok {
				sum += v
				break
			}
		}
	}
	return sum
}

type varStore struct {
	regions [][3]float64
	data    []varData
}

type varData struct {
	regions []int
	deltas  [][]float64
}

func parseVarStore(table []byte, off int) (*varStore, error) {
	s := table[off:]
	if be.Uint16(s) != 1 {
		return nil, errors.New("unknown ItemVariationStore format")
	}
	vs := &varStore{}
	rl := s[be.Uint32(s[2:]):]
	if axes := int(be.Uint16(rl)); axes != 1 {
		return nil, fmt.Errorf("expected one axis, got %d", axes)
	}
	for i := range int(be.Uint16(rl[2:])) {
		r := rl[4+6*i:]
		vs.regions = append(vs.regions, [3]float64{f2dot14(r), f2dot14(r[2:]), f2dot14(r[4:])})
	}
	for i := range int(be.Uint16(s[6:])) {
		d := s[be.Uint32(s[8+4*i:]):]
		items, wc, ri := int(be.Uint16(d)), int(be.Uint16(d[2:])), int(be.Uint16(d[4:]))
		long, words := wc&0x8000 != 0, wc&0x7FFF
		vd := varData{}
		for j := range ri {
			vd.regions = append(vd.regions, int(be.Uint16(d[6+2*j:])))
		}
		p := 6 + 2*ri
		for range items {
			row := make([]float64, ri)
			for k := range ri {
				switch {
				case long && k < words:
					row[k] = float64(int32(be.Uint32(d[p:])))
					p += 4
				case long || k < words:
					row[k] = float64(int16(be.Uint16(d[p:])))
					p += 2
				default:
					row[k] = float64(int8(d[p]))
					p++
				}
			}
			vd.deltas = append(vd.deltas, row)
		}
		vs.data = append(vs.data, vd)
	}
	return vs, nil
}

func (vs *varStore) delta(idx uint32, n float64) float64 {
	outer, inner := int(idx>>16), int(idx&0xFFFF)
	if outer >= len(vs.data) || inner >= len(vs.data[outer].deltas) {
		return 0
	}
	vd := vs.data[outer]
	sum := 0.0
	for k, r := range vd.regions {
		sum += regionScalar(vs.regions[r], n) * vd.deltas[inner][k]
	}
	return sum
}

func regionScalar(r [3]float64, n float64) float64 {
	start, peak, end := r[0], r[1], r[2]
	switch {
	case start > peak || peak > end, start < 0 && end > 0 && peak != 0, peak == 0:
		return 1
	case n < start || n > end:
		return 0
	case n == peak:
		return 1
	case n < peak:
		return (n - start) / (peak - start)
	default:
		return (end - n) / (end - peak)
	}
}

func parseDeltaSetIndexMap(m []byte) []uint32 {
	format, entry := m[0], m[1]
	count, p := int(be.Uint16(m[2:])), 4
	if format != 0 {
		count, p = int(be.Uint32(m[2:])), 6
	}
	size := int(entry&0x30>>4) + 1
	innerBits := uint(entry&0x0F) + 1
	out := make([]uint32, count)
	for i := range count {
		var e uint32
		for k := range size {
			e = e<<8 | uint32(m[p+i*size+k])
		}
		out[i] = e>>innerBits<<16 | e&(1<<innerBits-1)
	}
	return out
}

type pairSubtable struct {
	t        []byte
	format   int
	vf1, vf2 uint16
	s1, s2   int
	cov      []byte
}

// parseKern extracts GPOS PairPos (type 2) and Extension (type 9 wrapping type 2)
// subtables for the "kern" feature in LookupList order.
func parseKern(gp []byte) [][]pairSubtable {
	features := gp[be.Uint16(gp[6:]):]
	lookupList := gp[be.Uint16(gp[8:]):]
	var lookups []int
	for i := range int(be.Uint16(features)) {
		r := features[2+6*i:]
		if string(r[:4]) != "kern" {
			continue
		}
		feature := features[be.Uint16(r[4:]):]
		for j := range int(be.Uint16(feature[2:])) {
			if li := int(be.Uint16(feature[4+2*j:])); !slices.Contains(lookups, li) {
				lookups = append(lookups, li)
			}
		}
	}
	slices.Sort(lookups)
	var out [][]pairSubtable
	for _, li := range lookups {
		l := lookupList[be.Uint16(lookupList[2+2*li:]):]
		typ := be.Uint16(l)
		var subs []pairSubtable
		for k := range int(be.Uint16(l[4:])) {
			st := l[be.Uint16(l[6+2*k:]):]
			if typ == 9 {
				if be.Uint16(st[2:]) != 2 {
					continue
				}
				st = st[be.Uint32(st[4:]):]
			} else if typ != 2 {
				continue
			}
			vf1, vf2 := be.Uint16(st[4:]), be.Uint16(st[6:])
			subs = append(subs, pairSubtable{
				t: st, format: int(be.Uint16(st)),
				vf1: vf1, vf2: vf2, s1: valueSize(vf1), s2: valueSize(vf2),
				cov: st[be.Uint16(st[2:]):],
			})
		}
		out = append(out, subs)
	}
	return out
}

// coverageIndex looks up glyph g in a sorted OpenType Coverage table (Format 1 or 2)
// via binary search directly on the raw bytes without allocating a map.
func coverageIndex(c []byte, g uint16) (int, bool) {
	n := int(be.Uint16(c[2:]))
	if be.Uint16(c) == 1 {
		lo, hi := 0, n
		for lo < hi {
			mid := int(uint(lo+hi) >> 1)
			v := be.Uint16(c[4+2*mid:])
			switch {
			case g < v:
				hi = mid
			case g > v:
				lo = mid + 1
			default:
				return mid, true
			}
		}
		return 0, false
	}
	lo, hi := 0, n
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		r := c[4+6*mid:]
		start, end := be.Uint16(r), be.Uint16(r[2:])
		switch {
		case g < start:
			hi = mid
		case g > end:
			lo = mid + 1
		default:
			return int(be.Uint16(r[4:])) + int(g-start), true
		}
	}
	return 0, false
}

func classOf(c []byte, g uint16) int {
	if be.Uint16(c) == 1 {
		start, n := be.Uint16(c[2:]), be.Uint16(c[4:])
		if g >= start && g < start+n {
			return int(be.Uint16(c[6+2*int(g-start):]))
		}
		return 0
	}
	// OpenType ClassDef Format 2 ranges are sorted by startGlyphID.
	lo, hi := 0, int(be.Uint16(c[2:]))
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		r := c[4+6*mid:]
		start, end := be.Uint16(r), be.Uint16(r[2:])
		switch {
		case g < start:
			hi = mid
		case g > end:
			lo = mid + 1
		default:
			return int(be.Uint16(r[4:]))
		}
	}
	return 0
}

func valueSize(vf uint16) int {
	n := 0
	for b := vf; b != 0; b >>= 1 {
		n += int(b & 1)
	}
	return 2 * n
}

func xAdvance(base, v []byte, vf uint16, store *varStore, n float64) float64 {
	if vf&0x0004 == 0 {
		return 0
	}
	p := 2*int(vf&0x1) + 2*int(vf>>1&0x1)
	x := float64(int16(be.Uint16(v[p:])))
	if vf&0x0040 == 0 || store == nil {
		return x
	}

	q := p + 2 + 2*int(vf>>3&0x1) + 2*int(vf>>4&0x1) + 2*int(vf>>5&0x1)
	if off := be.Uint16(v[q:]); off != 0 {
		if d := base[off:]; be.Uint16(d[4:]) == 0x8000 {
			x += store.delta(uint32(be.Uint16(d))<<16|uint32(be.Uint16(d[2:])), n)
		}
	}
	return x
}

func (ps pairSubtable) lookup(l, r uint16, store *varStore, n float64) (float64, bool) {
	ci, ok := coverageIndex(ps.cov, l)
	if !ok {
		return 0, false
	}
	s1, s2 := ps.s1, ps.s2
	st := ps.t
	if ps.format == 1 {
		set := st[be.Uint16(st[10+2*ci:]):]
		rec := 2 + s1 + s2
		// OpenType PairSet records are sorted by secondGlyph.
		lo, hi := 0, int(be.Uint16(set))
		for lo < hi {
			mid := int(uint(lo+hi) >> 1)
			pr := set[2+rec*mid:]
			second := be.Uint16(pr)
			switch {
			case r < second:
				hi = mid
			case r > second:
				lo = mid + 1
			default:
				return xAdvance(set, pr[2:], ps.vf1, store, n), true
			}
		}
		return 0, false
	}
	c1 := classOf(st[be.Uint16(st[8:]):], l)
	c2 := classOf(st[be.Uint16(st[10:]):], r)
	classes2 := int(be.Uint16(st[14:]))
	return xAdvance(st, st[16+(c1*classes2+c2)*(s1+s2):], ps.vf1, store, n), true
}
