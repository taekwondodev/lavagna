package diagram

import (
	"math"
	"slices"
	"sort"
)

const (
	pairOff = 8.0

	maxOrders = 50000
)

type point struct{ x, y float64 }

type rect struct{ x0, y0, x1, y1 float64 }

func (r rect) w() float64 { return r.x1 - r.x0 }
func (r rect) h() float64 { return r.y1 - r.y0 }

func overlaps(a, b rect) bool { return a.x0 < b.x1 && b.x0 < a.x1 && a.y0 < b.y1 && b.y0 < a.y1 }

func segmentHits(a, b point, r rect) bool {
	t0, t1 := 0.0, 1.0
	dx, dy := b.x-a.x, b.y-a.y
	for _, c := range [][2]float64{{-dx, a.x - r.x0}, {dx, r.x1 - a.x}, {-dy, a.y - r.y0}, {dy, r.y1 - a.y}} {
		p, q := c[0], c[1]
		if p == 0 {
			if q < 0 {
				return false
			}
			continue
		}
		if t := q / p; p < 0 {
			t0 = max(t0, t)
		} else {
			t1 = min(t1, t)
		}
	}
	return t0 < t1
}

type graph struct {
	nodes  []point
	edges  [][2]int
	labels []point
	group  []int
	groups int
}

type geometry struct {
	nodes  []rect
	paths  [][]point
	labels []rect
	groups []rect
}

type layered struct {
	g        *graph
	n        int
	group    []int
	layer    []int
	layers   [][]int
	pos      []int
	row      []int
	up, down [][]int
	reversed []bool

	groupOrder []int
	chains     [][]int
	origs      [][]int
	widen      []float64
}

func (l *layered) omega(a, b int) float64 {
	switch {
	case a >= l.n && b >= l.n:
		return 8
	case a >= l.n || b >= l.n:
		return 2
	}
	return 1
}

func layout(g *graph) *layered {
	l := &layered{g: g, n: len(g.nodes), group: slices.Clone(g.group)}
	l.breakCycles()
	succ, pred := l.merge()
	l.rank(succ, pred)
	l.addDummies()
	l.order()
	l.assignRows()
	return l
}

func (l *layered) breakCycles() {
	out := make([][]int, l.n)
	indeg := make([]int, l.n)
	for e, ed := range l.g.edges {
		out[ed[0]] = append(out[ed[0]], e)
		indeg[ed[1]]++
	}
	l.reversed = make([]bool, len(l.g.edges))
	state := make([]int, l.n)
	var dfs func(v int)
	dfs = func(v int) {
		state[v] = 1
		for _, e := range out[v] {
			switch w := l.g.edges[e][1]; state[w] {
			case 1:
				l.reversed[e] = true
			case 0:
				dfs(w)
			}
		}
		state[v] = 2
	}
	for _, sourcesOnly := range []bool{true, false} {
		for v := range l.n {
			if state[v] == 0 && (!sourcesOnly || indeg[v] == 0) {
				dfs(v)
			}
		}
	}
}

func (l *layered) merge() (succ, pred [][]int) {
	succ, pred = make([][]int, l.n), make([][]int, l.n)
	key := map[[2]int]int{}
	for e, ed := range l.g.edges {
		a, b := ed[0], ed[1]
		if l.reversed[e] {
			a, b = b, a
		}
		k, ok := key[[2]int{a, b}]
		if !ok {
			k = len(l.chains)
			key[[2]int{a, b}] = k
			l.chains = append(l.chains, []int{a, b})
			l.origs = append(l.origs, nil)
			succ[a], pred[b] = append(succ[a], b), append(pred[b], a)
		}
		l.origs[k] = append(l.origs[k], e)
	}
	return succ, pred
}

func (l *layered) rank(succ, pred [][]int) {
	l.layer = make([]int, l.n)
	indeg := make([]int, l.n)
	var queue []int
	for v := range l.n {
		if indeg[v] = len(pred[v]); indeg[v] == 0 {
			queue = append(queue, v)
		}
	}
	for head := 0; head < len(queue); head++ {
		v := queue[head]
		for _, w := range succ[v] {
			l.layer[w] = max(l.layer[w], l.layer[v]+1)
			if indeg[w]--; indeg[w] == 0 {
				queue = append(queue, w)
			}
		}
	}

	for changed, i := true, 0; changed && i < 4*l.n; i++ {
		changed = false
		for v := range l.n {
			switch {
			case len(succ[v]) > len(pred[v]):
				to := math.MaxInt
				for _, w := range succ[v] {
					to = min(to, l.layer[w]-1)
				}
				if to > l.layer[v] {
					l.layer[v], changed = to, true
				}
			case len(pred[v]) > len(succ[v]):
				to := 0
				for _, u := range pred[v] {
					to = max(to, l.layer[u]+1)
				}
				if to < l.layer[v] {
					l.layer[v], changed = to, true
				}
			}
		}
	}

	last := 0
	for _, r := range l.layer {
		last = max(last, r)
	}
	count := make([]int, last+1)
	for _, r := range l.layer {
		count[r]++
	}
	for v := range l.n {
		if len(pred[v]) != len(succ[v]) {
			continue
		}
		lo, hi := 0, last
		for _, u := range pred[v] {
			lo = max(lo, l.layer[u]+1)
		}
		for _, w := range succ[v] {
			hi = min(hi, l.layer[w]-1)
		}
		best := l.layer[v]
		for r := lo; r <= hi; r++ {
			if count[r] < count[best] {
				best = r
			}
		}
		count[l.layer[v]]--
		count[best]++
		l.layer[v] = best
	}
}

func (l *layered) addDummies() {
	for k, c := range l.chains {

		a, b := c[0], c[1]
		g := max(l.group[a], l.group[b])
		if l.group[a] >= 0 && l.group[b] >= 0 && l.group[a] != l.group[b] {
			g = -1
		}
		chain := []int{a}
		for r := l.layer[a] + 1; r < l.layer[b]; r++ {
			chain = append(chain, len(l.layer))
			l.layer = append(l.layer, r)
			l.group = append(l.group, g)
		}
		l.chains[k] = append(chain, b)
	}
	nv := len(l.layer)
	l.up, l.down = make([][]int, nv), make([][]int, nv)
	for _, c := range l.chains {
		for i := 0; i+1 < len(c); i++ {
			l.down[c[i]] = append(l.down[c[i]], c[i+1])
			l.up[c[i+1]] = append(l.up[c[i+1]], c[i])
		}
	}

	l.layers = make([][]int, slices.Max(l.layer)+1)
	seen := make([]bool, nv)
	var queue []int
	visit := func(v int) {
		if !seen[v] {
			seen[v] = true
			queue = append(queue, v)
		}
	}
	for v := range l.n {
		if l.layer[v] == 0 {
			visit(v)
		}
	}
	head := 0
	for v := range nv {
		visit(v)
		for head < len(queue) {
			u := queue[head]
			head++
			l.layers[l.layer[u]] = append(l.layers[l.layer[u]], u)
			for _, w := range l.down[u] {
				visit(w)
			}
		}
	}
	l.pos = make([]int, nv)
	for r := range l.layers {
		l.index(r)
	}
}

func (l *layered) index(r int) {
	for i, v := range l.layers[r] {
		l.pos[v] = i
	}
}

// crossingsAt counts edge crossings between layers r and r+1 using a Fenwick tree
// in O(|E_r| log |L_{r+1}|) time. All outgoing edges of a node are queried before
// being inserted so parallel edges sharing a source do not count as crossing.
func (l *layered) crossingsAt(r int) int {
	if r < 0 || r+1 >= len(l.layers) {
		return 0
	}
	ly := l.layers[r]
	m := len(l.layers[r+1])
	if len(ly) <= 1 || m <= 1 {
		return 0
	}
	var bitBuf [128]int
	var bit []int
	if m < len(bitBuf) {
		bit = bitBuf[:m+1]
	} else {
		bit = make([]int, m+1)
	}
	c, total := 0, 0
	for _, a := range ly {
		down := l.down[a]
		if len(down) == 0 {
			continue
		}
		if total > 0 {
			for _, x := range down {
				le := 0
				for idx := l.pos[x] + 1; idx > 0; idx -= idx & -idx {
					le += bit[idx]
				}
				c += total - le
			}
		}
		for _, x := range down {
			for idx := l.pos[x] + 1; idx <= m; idx += idx & -idx {
				bit[idx]++
			}
			total++
		}
	}
	return c
}

func (l *layered) crossings(from, to int) int {
	c := 0
	for r := from; r < to; r++ {
		c += l.crossingsAt(r)
	}
	return c
}

func (l *layered) total() int { return l.crossings(0, len(l.layers)) }

func medianInPlace(s []float64) float64 {
	slices.Sort(s)
	m := len(s) / 2
	if len(s)%2 == 1 {
		return s[m]
	}
	return (s[m-1] + s[m]) / 2
}

type weightedVal struct {
	val float64
	w   int
}

func weightedMedian(items []weightedVal) float64 {
	slices.SortFunc(items, func(a, b weightedVal) int {
		if a.val < b.val {
			return -1
		}
		if a.val > b.val {
			return 1
		}
		return 0
	})
	total := 0
	for _, it := range items {
		total += it.w
	}
	loIdx, hiIdx := (total-1)/2, total/2
	acc := 0
	var loVal, hiVal float64
	gotLo := false
	for _, it := range items {
		acc += it.w
		if !gotLo && acc > loIdx {
			loVal = it.val
			gotLo = true
		}
		if acc > hiIdx {
			hiVal = it.val
			break
		}
	}
	return (loVal + hiVal) / 2
}

func (l *layered) arrange(r int, w []float64, rank []int) {
	type block struct {
		key float64
		g   int
		vs  []int
	}
	var blocks []*block
	byGroup := map[int]*block{}
	for _, v := range l.layers[r] {
		g := l.group[v]
		if b := byGroup[g]; g >= 0 && b != nil {
			b.vs = append(b.vs, v)
			continue
		}
		b := &block{g: g, vs: []int{v}}
		blocks = append(blocks, b)
		if g >= 0 {
			byGroup[g] = b
		}
	}
	for _, b := range blocks {
		for _, v := range b.vs {
			b.key += w[v] / float64(len(b.vs))
		}
		sort.SliceStable(b.vs, func(i, j int) bool { return w[b.vs[i]] < w[b.vs[j]] })
	}
	sort.SliceStable(blocks, func(i, j int) bool { return blocks[i].key < blocks[j].key })
	var slots []int
	var gs []*block
	for i, b := range blocks {
		if b.g >= 0 {
			slots, gs = append(slots, i), append(gs, b)
		}
	}
	sort.SliceStable(gs, func(i, j int) bool { return rank[gs[i].g] < rank[gs[j].g] })
	for i, s := range slots {
		blocks[s] = gs[i]
	}
	ly := l.layers[r][:0]
	for _, b := range blocks {
		ly = append(ly, b.vs...)
	}
	l.index(r)
}

func (l *layered) groupRank() []int {
	score := make([]float64, l.g.groups)
	count := make([]float64, l.g.groups)
	for v, g := range l.group {
		if g >= 0 {
			score[g] += float64(l.pos[v]) / float64(len(l.layers[l.layer[v]]))
			count[g]++
		}
	}
	gs := make([]int, l.g.groups)
	for i := range gs {
		gs[i] = i
	}
	mean := func(g int) float64 {
		if count[g] == 0 {
			return 0
		}
		return score[g] / count[g]
	}
	sort.SliceStable(gs, func(i, j int) bool { return mean(gs[i]) < mean(gs[j]) })
	rank := make([]int, len(gs))
	for r, g := range gs {
		rank[g] = r
	}
	return rank
}

func (l *layered) positions() []float64 {
	w := make([]float64, len(l.pos))
	for v, p := range l.pos {
		w[v] = float64(p)
	}
	return w
}

func clone(layers [][]int) [][]int {
	out := make([][]int, len(layers))
	for i, ly := range layers {
		out[i] = slices.Clone(ly)
	}
	return out
}

func (l *layered) setLayers(layers [][]int) {
	l.layers = layers
	for r := range l.layers {
		l.index(r)
	}
}

func (l *layered) order() {
	fix := func() {
		w := l.positions()
		l.groupOrder = l.groupRank()
		for r := range l.layers {
			l.arrange(r, w, l.groupOrder)
		}
	}
	fix()
	best, bestOrder, bestC := clone(l.layers), l.groupOrder, l.total()
	for it := 0; it < 24 && bestC > 0; it++ {
		rank := l.groupRank()
		downward := it%2 == 0
		for k := range l.layers {
			r := k
			if !downward {
				r = len(l.layers) - 1 - k
			}
			w := l.positions()
			for _, v := range l.layers[r] {
				nb := l.up[v]
				if !downward {
					nb = l.down[v]
				}
				if len(nb) > 0 {
					ps := make([]float64, len(nb))
					for i, u := range nb {
						ps[i] = float64(l.pos[u])
					}
					w[v] = medianInPlace(ps)
				}
			}
			l.arrange(r, w, rank)
		}
		l.transpose()
		fix()
		if c := l.total(); c < bestC {
			best, bestOrder, bestC = clone(l.layers), l.groupOrder, c
		}
	}
	l.setLayers(best)
	l.groupOrder = bestOrder
	l.permute()
}

// swapDelta returns the exact change in crossings in layers r-1..r if adjacent
// nodes v (at i) and w (at i+1) on layer r are swapped.
func (l *layered) swapDelta(v, w int) int {
	delta := 0
	for _, u1 := range l.up[v] {
		p1 := l.pos[u1]
		for _, u2 := range l.up[w] {
			p2 := l.pos[u2]
			if p1 < p2 {
				delta++
			} else if p1 > p2 {
				delta--
			}
		}
	}
	for _, x1 := range l.down[v] {
		p1 := l.pos[x1]
		for _, x2 := range l.down[w] {
			p2 := l.pos[x2]
			if p1 < p2 {
				delta++
			} else if p1 > p2 {
				delta--
			}
		}
	}
	return delta
}

func (l *layered) transpose() {
	for improved := true; improved; {
		improved = false
		for _, ly := range l.layers {
			for i := 0; i+1 < len(ly); i++ {
				v, w := ly[i], ly[i+1]
				if l.group[v] != l.group[w] {
					continue
				}
				if l.swapDelta(v, w) < 0 {
					ly[i], ly[i+1] = w, v
					l.pos[v], l.pos[w] = i+1, i
					improved = true
				}
			}
		}
	}
}

func orders(sizes ...int) int {
	n := 1
	for _, size := range sizes {
		for i := 2; i <= size; i++ {
			if n *= i; n > maxOrders {
				return maxOrders + 1
			}
		}
	}
	return n
}

// permute refines layer orderings by exhaustive search over adjacent layer pairs
// whose combined permutation count fits maxOrders, stopping early at zero crossings.
func (l *layered) permute() {
	for improved := true; improved && l.total() > 0; {
		improved = false
		for r := range l.layers {
			window := []int{r}
			switch {
			case r+1 < len(l.layers) && orders(len(l.layers[r]), len(l.layers[r+1])) <= maxOrders:
				window = append(window, r+1)
			case orders(len(l.layers[r])) > maxOrders:
				continue
			}
			from, to := r-1, window[len(window)-1]+1
			bestC := l.crossings(from, to)
			if bestC == 0 {
				continue
			}
			var best [][]int
			var try func(k int)
			try = func(k int) {
				if bestC == 0 {
					return
				}
				if k == len(window) {
					if c := l.crossings(from, to); c < bestC {
						bestC = c
						best = [][]int{slices.Clone(l.layers[window[0]]), slices.Clone(l.layers[window[len(window)-1]])}
					}
					return
				}
				w := window[k]
				ly := l.layers[w]
				perms(slices.Clone(ly), 0, func(p []int) bool {
					if l.respectsGroups(p, l.groupOrder) {
						copy(ly, p)
						l.index(w)
						try(k + 1)
					}
					return bestC > 0
				})
			}
			saved := [][]int{slices.Clone(l.layers[window[0]]), slices.Clone(l.layers[window[len(window)-1]])}
			try(0)
			if best != nil {
				saved, improved = best, true
			}
			copy(l.layers[window[0]], saved[0])
			copy(l.layers[window[len(window)-1]], saved[1])
			for _, w := range window {
				l.index(w)
			}
		}
	}
}

func perms(p []int, k int, f func([]int) bool) bool {
	if k == len(p) {
		return f(p)
	}
	for i := k; i < len(p); i++ {
		p[k], p[i] = p[i], p[k]
		if !perms(p, k+1, f) {
			p[k], p[i] = p[i], p[k]
			return false
		}
		p[k], p[i] = p[i], p[k]
	}
	return true
}

func (l *layered) respectsGroups(ly []int, rank []int) bool {
	if l.g.groups == 0 {
		return true
	}
	var done uint64
	last := -1
	for i, v := range ly {
		g := l.group[v]
		if g < 0 || (i > 0 && l.group[ly[i-1]] == g) {
			continue
		}
		bit := uint64(1) << uint(g)
		if done&bit != 0 || rank[g] < last {
			return false
		}
		done |= bit
		last = rank[g]
	}
	return true
}

// assignRows assigns integer vertical rows via weighted median + pool-adjacent-violators
// isotonic regression (keeping intra-layer order), then enforces group box constraints.
func (l *layered) assignRows() {
	nv := len(l.layer)
	l.row = make([]int, nv)
	for _, ly := range l.layers {
		for i, v := range ly {
			l.row[v] = i
		}
	}
	cost := func(rows []int) float64 {
		c := 0.0
		for v := range rows {
			for _, w := range l.down[v] {
				c += l.omega(v, w) * math.Abs(float64(rows[v]-rows[w]))
			}
		}
		return c + 0.5*float64(slices.Max(rows)-slices.Min(rows))
	}
	l.constrain()
	best, bestC := slices.Clone(l.row), cost(l.row)
	for it := range 12 {
		for k := range l.layers {
			r := k
			if it%3 == 1 {
				r = len(l.layers) - 1 - k
			}
			ly := l.layers[r]
			d := make([]float64, len(ly))
			wt := make([]float64, len(ly))
			for i, v := range ly {
				nb := l.up[v]
				switch it % 3 {
				case 1:
					nb = l.down[v]
				case 2:
					nb = append(slices.Clone(l.up[v]), l.down[v]...)
				}
				d[i], wt[i] = float64(l.row[v]), 1
				if len(nb) > 0 {
					items := make([]weightedVal, len(nb))
					for idx, u := range nb {
						om := l.omega(u, v)
						items[idx] = weightedVal{val: float64(l.row[u]), w: int(om)}
						wt[i] = max(wt[i], om)
					}
					d[i] = weightedMedian(items)
				}
			}
			for i, z := range isotonic(d, wt) {
				l.row[ly[i]] = int(math.Round(z)) + i
			}
		}
		l.constrain()
		if c := cost(l.row); c < bestC {
			best, bestC = slices.Clone(l.row), c
		}
	}
	l.row = best
}

func isotonic(d, w []float64) []float64 {
	type pool struct {
		sum, wt float64
		n       int
	}
	var ps []pool
	for i := range d {
		ps = append(ps, pool{(d[i] - float64(i)) * w[i], w[i], 1})
		for len(ps) > 1 && ps[len(ps)-2].sum/ps[len(ps)-2].wt > ps[len(ps)-1].sum/ps[len(ps)-1].wt {
			a, b := ps[len(ps)-2], ps[len(ps)-1]
			ps = append(ps[:len(ps)-2], pool{a.sum + b.sum, a.wt + b.wt, a.n + b.n})
		}
	}
	var out []float64
	for _, p := range ps {
		for range p.n {
			out = append(out, p.sum/p.wt)
		}
	}
	return out
}

func (l *layered) constrain() {
	nv, groups := len(l.layer), l.g.groups
	if groups == 0 {
		if nv > 0 {
			lo := slices.Min(l.row)
			for v := range nv {
				l.row[v] -= lo
			}
		}
		return
	}
	type limit struct{ from, to, gap int }
	var limits []limit
	top := func(g int) int { return nv + 2*g }
	bottom := func(g int) int { return nv + 2*g + 1 }
	for _, ly := range l.layers {
		for i := 0; i+1 < len(ly); i++ {
			limits = append(limits, limit{ly[i], ly[i+1], 1})
		}
	}
	span := make([][2]int, groups)
	middle := make([]float64, groups)
	for g := range span {
		lo, hi, r0, r1 := math.MaxInt, -1, math.MaxInt, math.MinInt
		for v, vg := range l.group[:l.n] {
			if vg == g {
				lo, hi = min(lo, l.layer[v]), max(hi, l.layer[v])
				r0, r1 = min(r0, l.row[v]), max(r1, l.row[v])
			}
		}
		span[g], middle[g] = [2]int{lo, hi}, float64(r0+r1)/2
	}
	byRank := make([]int, groups)
	for g, r := range l.groupOrder {
		byRank[r] = g
	}
	for r, ly := range l.layers {
		floor := 0
		for k, g := range byRank {
			if r < span[g][0] || r > span[g][1] {
				continue
			}
			start := slices.IndexFunc(ly, func(v int) bool { return l.group[v] == g })
			end := start
			if start >= 0 {
				for end < len(ly) && l.group[ly[end]] == g {
					end++
				}
			} else {

				limit := slices.IndexFunc(ly, func(v int) bool {
					return l.group[v] >= 0 && l.groupOrder[l.group[v]] > k
				})
				if limit < 0 {
					limit = len(ly)
				}
				start = floor
				for start < limit && float64(l.row[ly[start]]) < middle[g] {
					start++
				}
				end = start
			}
			// Intra-layer chain edges guarantee transitivity across ly[:start] and ly[end:],
			// so only the two boundary edges adjacent to the group are needed.
			if start > 0 {
				limits = append(limits, limit{ly[start-1], top(g), 1})
			}
			for _, v := range ly[start:end] {
				limits = append(limits, limit{top(g), v, 0}, limit{v, bottom(g), 0})
			}
			if end < len(ly) {
				limits = append(limits, limit{bottom(g), ly[end], 1})
			}
			floor = end
		}
	}
	for i, g := range byRank {
		for _, h := range byRank[i+1:] {
			if span[g][0] <= span[h][1] && span[h][0] <= span[g][1] {
				limits = append(limits, limit{bottom(g), top(h), 1})
			}
		}
	}
	rows := append(slices.Clone(l.row), make([]int, 2*groups)...)
	for g := range groups {
		rows[top(g)], rows[bottom(g)] = math.MinInt/2, math.MinInt/2
	}
	out := make([][]limit, len(rows))
	indeg := make([]int, len(rows))
	for _, c := range limits {
		out[c.from] = append(out[c.from], c)
		indeg[c.to]++
	}
	var queue []int
	for v, d := range indeg {
		if d == 0 {
			queue = append(queue, v)
		}
	}
	for head := 0; head < len(rows); head++ {
		if head >= len(queue) {
			panic("diagram: the group constraints of a flow form a cycle")
		}
		v := queue[head]
		for _, c := range out[v] {
			rows[c.to] = max(rows[c.to], rows[v]+c.gap)
			if indeg[c.to]--; indeg[c.to] == 0 {
				queue = append(queue, c.to)
			}
		}
	}
	lo := slices.Min(rows[:nv])
	for v := range nv {
		l.row[v] = rows[v] - lo
	}
}

const (
	gapMin = 56.0

	labelInset = 20.0
	emptyColW  = 24.0
	labelClear = 4.0

	widenBy, widenTimes = 40.0, 3
	groupPadX           = 12.0
	groupPadY           = 10.0
)

func (l *layered) fit(rowGap float64, titles []float64, topDown bool) geometry {
	if l.widen == nil {
		l.widen = make([]float64, len(l.layers))
	}
	for try := 0; ; try++ {
		geo, crowded := l.place(rowGap, titles, topDown)
		if len(crowded) == 0 || try == widenTimes {
			return geo
		}
		for _, c := range crowded {
			l.widen[c] += widenBy
		}
	}
}

func (l *layered) place(rowGap float64, titles []float64, topDown bool) (geometry, []int) {
	g := l.g
	colW := make([]float64, len(l.layers))
	maxH := 0.0
	for v, size := range g.nodes {
		colW[l.layer[v]] = max(colW[l.layer[v]], size.x)
		maxH = max(maxH, size.y)
	}
	gap := make([]float64, len(l.layers))
	for k, c := range l.chains {
		for _, e := range l.origs[k] {
			gap[l.layer[c[0]]] = max(gap[l.layer[c[0]]], g.labels[e].x+2*labelInset)
		}
	}
	if topDown && g.groups > 0 {
		minLayer := make([]int, g.groups)
		for i := range minLayer {
			minLayer[i] = math.MaxInt
		}
		for v, gr := range g.group {
			if gr >= 0 {
				minLayer[gr] = min(minLayer[gr], l.layer[v])
			}
		}
		for gi, ml := range minLayer {
			if ml > 0 && ml < len(l.layers) {
				topPad := groupPadY
				if titles != nil && gi < len(titles) {
					topPad = max(topPad, titles[gi])
				}
				gap[ml-1] += topPad + groupPadY + 6
			}
		}
	}
	colX := make([]float64, len(l.layers))
	x := 0.0
	for c := range l.layers {
		if colW[c] == 0 {
			colW[c] = emptyColW
		}
		colX[c] = x + colW[c]/2
		x += colW[c] + max(gapMin, gap[c]) + l.widen[c]
	}
	rowH := maxH + rowGap
	rowY := func(r int) float64 { return float64(r)*rowH + maxH/2 }

	var geo geometry
	for v, size := range g.nodes {
		cx, cy := colX[l.layer[v]], rowY(l.row[v])
		geo.nodes = append(geo.nodes, rect{cx - size.x/2, cy - size.y/2, cx + size.x/2, cy + size.y/2})
	}
	geo.groups = make([]rect, g.groups)
	for i := range geo.groups {
		geo.groups[i] = rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	}
	for v, gr := range g.group {
		if gr >= 0 {
			r, b := geo.groups[gr], geo.nodes[v]
			geo.groups[gr] = rect{min(r.x0, b.x0), min(r.y0, b.y0), max(r.x1, b.x1), max(r.y1, b.y1)}
		}
	}
	for i, r := range geo.groups {
		title := 0.0
		if titles != nil {
			title = titles[i]
		}
		if topDown {
			topPad := max(groupPadY, title)
			geo.groups[i] = rect{r.x0 - topPad, r.y0 - groupPadX, r.x1 + groupPadY, r.y1 + groupPadX}
		} else {
			geo.groups[i] = rect{r.x0 - groupPadX, r.y0 - title, r.x1 + groupPadX, r.y1 + groupPadY}
		}
	}

	port := l.ports(geo.nodes)
	geo.paths = make([][]point, len(g.edges))
	type gapSegment struct {
		p, q  point
		lower bool
		gap   int
	}
	segments := make([]gapSegment, len(g.edges))
	for k, c := range l.chains {
		for j, e := range l.origs[k] {
			off := (float64(j) - float64(len(l.origs[k])-1)/2) * 2 * pairOff
			y := func(v int) float64 {
				switch v {
				case c[0]:
					return rowY(l.row[v]) + port[[2]int{e, 0}]
				case c[len(c)-1]:
					return rowY(l.row[v]) + port[[2]int{e, 1}]
				}
				return rowY(l.row[v]) + off
			}

			a, b := c[0], c[len(c)-1]
			ga, gb := 2.0, 3.0
			if l.reversed[e] {
				ga, gb = 3, 2
			}
			start, end := geo.nodes[a].x1+ga, geo.nodes[b].x0-gb
			p := []point{{start, y(a)}}
			for i := 0; i+1 < len(c); i++ {
				u, v := c[i], c[i+1]
				right := max(start, colX[l.layer[u]]+colW[l.layer[u]]/2)
				left := min(end, colX[l.layer[v]]-colW[l.layer[v]]/2)
				p = append(p, point{right, y(u)}, point{left, y(v)})
			}
			p = append(p, point{end, y(b)})
			segments[e] = gapSegment{p[1], p[2], off > 0, l.layer[c[0]]}
			if l.reversed[e] {
				slices.Reverse(p)
			}
			geo.paths[e] = slices.Compact(p)
		}
	}

	var titleRects []rect
	for i, r := range geo.groups {
		if titles != nil {
			if topDown {
				titleRects = append(titleRects, rect{r.x0, r.y0, r.x0 + titles[i], r.y1})
			} else {
				titleRects = append(titleRects, rect{r.x0, r.y0, r.x1, r.y0 + titles[i]})
			}
		}
	}
	geo.labels = make([]rect, len(g.edges))
	var crowded []int
	free := func(e int, c rect) bool {
		for _, r := range geo.nodes {
			if overlaps(c, r) {
				return false
			}
		}
		for _, r := range titleRects {
			if overlaps(c, r) {
				return false
			}
		}
		for _, r := range geo.labels {
			if overlaps(c, r) {
				return false
			}
		}
		for _, r := range geo.groups {
			if overlaps(c, r) && !(r.x0 <= c.x0 && c.x1 <= r.x1 && r.y0 <= c.y0 && c.y1 <= r.y1) {
				return false
			}
		}
		for other, p := range geo.paths {
			for i := 0; other != e && i+1 < len(p); i++ {
				if segmentHits(p[i], p[i+1], c) {
					return false
				}
			}
		}
		return true
	}
	for e, size := range g.labels {
		if size.x == 0 {
			continue
		}
		s := segments[e]
		var first rect
		for k, place := range labelPlaces(s.p, s.q, size, s.lower) {
			if k == 0 {
				first = place
			}
			if free(e, place) {
				geo.labels[e] = place
				break
			}
		}
		if geo.labels[e] == (rect{}) {
			geo.labels[e] = first
			crowded = append(crowded, s.gap)
		}
	}
	return geo, crowded
}

func labelPlaces(p, q, size point, lower bool) []rect {
	var out []rect
	for _, below := range []bool{lower, !lower} {
		for _, t := range []float64{0.5, 0.3, 0.7, 0.15, 0.85} {
			out = append(out, labelAt(p, q, size, below, t))
		}
	}
	return out
}

func labelAt(p, q, size point, lower bool, t float64) rect {
	mid := point{p.x + t*(q.x-p.x), p.y + t*(q.y-p.y)}
	x0 := mid.x - size.x/2
	if slope := q.y - p.y; math.Abs(slope) >= 12 {
		if (slope > 0) != lower {
			x0 = mid.x + labelClear
		} else {
			x0 = mid.x - labelClear - size.x
		}
	}
	x0 = max(p.x+labelInset, min(x0, q.x-labelInset-size.x))
	lineY := func(x float64) float64 {
		x = max(p.x, min(x, q.x))
		if q.x == p.x {
			return p.y
		}
		return p.y + (x-p.x)*(q.y-p.y)/(q.x-p.x)
	}
	if lower {
		y0 := max(lineY(x0), lineY(x0+size.x)) + labelClear
		return rect{x0, y0, x0 + size.x, y0 + size.y}
	}
	y1 := min(lineY(x0), lineY(x0+size.x)) - labelClear
	return rect{x0, y1 - size.y, x0 + size.x, y1}
}

func (l *layered) ports(boxes []rect) map[[2]int]float64 {
	type end struct {
		key    [2]int
		row, j int
		v      int
	}
	sides := map[[2]int][]end{}
	for k, c := range l.chains {
		for j, e := range l.origs[k] {
			a, b := c[0], c[len(c)-1]
			sides[[2]int{a, 1}] = append(sides[[2]int{a, 1}], end{[2]int{e, 0}, l.row[c[1]], j, a})
			sides[[2]int{b, 0}] = append(sides[[2]int{b, 0}], end{[2]int{e, 1}, l.row[c[len(c)-2]], j, b})
		}
	}
	out := map[[2]int]float64{}
	for _, es := range sides {
		sort.SliceStable(es, func(i, j int) bool {
			if es[i].row != es[j].row {
				return es[i].row < es[j].row
			}
			return es[i].j < es[j].j
		})
		step := 2.0 * pairOff
		if len(es) > 1 {
			step = min(step, (boxes[es[0].v].h()-16)/float64(len(es)-1))
		}
		for i, x := range es {
			out[x.key] = (float64(i) - float64(len(es)-1)/2) * step
		}
	}
	return out
}
