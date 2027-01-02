package review

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type benchFile struct {
	name string
	stem string
	ext  string
	data []byte
}

var (
	goBenchLineRE = regexp.MustCompile(`^Benchmark(\S+?)(?:-(\d+))?\s+\d+\s+(.+)$`)
	seqVersionRE  = regexp.MustCompile(`^v?\d+\.\d+`)
	parenUnitRE   = regexp.MustCompile(`^(.+?)\s*\(([^()]+)\)\s*$`)

	baselineNames = map[string]bool{"baseline": true, "base": true, "control": true, "old": true, "before": true}
	lowerUnits    = map[string]bool{
		"ns/op": true, "b/op": true, "allocs/op": true,
		"ms": true, "us": true, "µs": true, "μs": true, "ns": true, "s": true, "sec": true,
		"mb": true, "kb": true, "gb": true, "b": true, "$": true, "usd": true,
	}
	higherUnits = map[string]bool{"fps": true, "rps": true, "qps": true}
	lowerTokens = map[string]bool{
		"latency": true, "duration": true, "time": true, "stddev": true,
		"mem": true, "memory": true, "alloc": true, "allocs": true, "tokens": true,
		"cost": true, "price": true, "error": true, "errors": true, "fail": true,
		"retry": true, "retries": true, "loss": true, "p50": true, "p95": true, "p99": true,
	}
	higherTokens = map[string]bool{
		"pass": true, "accuracy": true, "acc": true, "fps": true,
		"throughput": true, "rps": true, "qps": true, "success": true,
	}
	hyperfineCols = map[string]bool{
		"mean": true, "stddev": true, "median": true, "user": true, "system": true, "min": true, "max": true,
	}
	unitSuffixes = []struct{ suffix, unit string }{
		{"_ms", "ms"}, {"_us", "us"}, {"_ns", "ns"}, {"_mb", "MB"}, {"_kb", "KB"}, {"_gb", "GB"},
		{"_usd", "USD"}, {"_sec", "s"}, {"_s", "s"}, {"_pct", "%"},
	}
)

func listBenchDir(dir string) ([]string, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("symlinks are not allowed: %q", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("symlinks are not allowed in benchmark directory: %q", e.Name())
		}
		if e.IsDir() {
			continue
		}
		if ext := strings.ToLower(filepath.Ext(e.Name())); benchExts[ext] || ext == ".txt" {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no benchmark files found in %q", dir)
	}
	if len(out) > MaxBenchFiles {
		return nil, fmt.Errorf("benchmark directory %q has %d files (max %d)", dir, len(out), MaxBenchFiles)
	}
	return out, nil
}

func loadBench(targets []string, stdin io.Reader) (*BenchView, error) {
	if len(targets) > MaxBenchFiles {
		return nil, fmt.Errorf("too many benchmark files (%d, max %d)", len(targets), MaxBenchFiles)
	}
	files := make([]benchFile, 0, len(targets))
	totalBytes := 0
	for _, t := range targets {
		if t == "-" {
			b, err := readBenchStdin(stdin)
			if err != nil {
				return nil, err
			}
			totalBytes += len(b)
			if totalBytes > MaxBenchTotalBytes {
				return nil, fmt.Errorf("benchmark inputs exceed %d total bytes", MaxBenchTotalBytes)
			}
			files = append(files, benchFile{name: "stdin", stem: "stdin", data: b})
			continue
		}
		info, err := os.Lstat(t)
		if err != nil {
			return nil, fmt.Errorf("bench file %q: %w", t, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("symlinks are not allowed: %q", t)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("bench target %q is not a regular file", t)
		}
		f, err := os.Open(t)
		if err != nil {
			return nil, fmt.Errorf("bench file %q: %w", t, err)
		}
		b, rerr := io.ReadAll(io.LimitReader(f, MaxBenchBytes+1))
		_ = f.Close()
		if rerr != nil {
			return nil, fmt.Errorf("bench file %q: %w", t, rerr)
		}
		if len(b) > MaxBenchBytes {
			return nil, fmt.Errorf("bench file %q exceeds %d bytes", t, MaxBenchBytes)
		}
		totalBytes += len(b)
		if totalBytes > MaxBenchTotalBytes {
			return nil, fmt.Errorf("benchmark inputs exceed %d total bytes", MaxBenchTotalBytes)
		}
		base := filepath.Base(t)
		files = append(files, benchFile{
			name: base,
			stem: strings.TrimSuffix(base, filepath.Ext(base)),
			ext:  strings.ToLower(filepath.Ext(base)),
			data: b,
		})
	}
	if len(files) == 0 {
		return nil, errors.New("no benchmark inputs provided")
	}

	var (
		bv  *BenchView
		err error
	)
	if len(files) > 1 {
		for _, f := range files {
			if !looksLikeGoBench(f.data) {
				return nil, fmt.Errorf("multiple benchmark files are only supported for go test -bench text output (%q is not go-bench)", f.name)
			}
		}
		bv, err = parseGoBench(files)
	} else {
		f := files[0]
		switch f.ext {
		case ".json":
			bv, err = parseBenchJSON(f.data)
		case ".jsonl", ".ndjson":
			bv, err = parseBenchJSONL(f.data)
		case ".csv":
			bv, err = parseBenchCSV(f.data, ',')
		case ".tsv":
			bv, err = parseBenchCSV(f.data, '\t')
		default:
			trimmed := bytes.TrimSpace(f.data)
			line := firstLine(trimmed)
			switch {
			case looksLikeGoBench(f.data):
				bv, err = parseGoBench(files)
			case len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '['):
				bv, err = parseBenchJSON(trimmed)
				if (err != nil || bv == nil || len(bv.Runs) == 0 || len(bv.Metrics) == 0) && trimmed[0] == '{' {
					if jlv, jlerr := parseBenchJSONL(trimmed); jlerr == nil && jlv != nil && len(jlv.Runs) > 0 && len(jlv.Metrics) > 0 {
						bv, err = jlv, nil
					}
				}
			case len(trimmed) > 0 && strings.Contains(line, "\t"):
				bv, err = parseBenchCSV(trimmed, '\t')
			case len(trimmed) > 0 && strings.Contains(line, ","):
				bv, err = parseBenchCSV(trimmed, ',')
			default:
				return nil, fmt.Errorf("unrecognized benchmark format in %q (supported: JSON, JSONL, CSV, TSV, go test -bench)", f.name)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	return finalizeBench(bv)
}

func readBenchStdin(r io.Reader) ([]byte, error) {
	if r == nil {
		return nil, errors.New("no stdin available")
	}
	b, err := io.ReadAll(io.LimitReader(r, MaxBenchBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxBenchBytes {
		return nil, fmt.Errorf("stdin exceeds %d bytes", MaxBenchBytes)
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, errors.New("stdin is empty")
	}
	return b, nil
}

func firstLine(b []byte) string {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return string(b[:i])
	}
	return string(b)
}

func finalizeBench(b *BenchView) (*BenchView, error) {
	if b == nil || len(b.Runs) == 0 || len(b.Metrics) == 0 {
		return nil, errors.New("benchmark data must contain at least one run and one metric")
	}
	runIDs := make(map[string]bool, len(b.Runs))
	for _, r := range b.Runs {
		runIDs[r.ID] = true
	}
	if !runIDs[b.Baseline] {
		b.Baseline = ""
		for _, r := range b.Runs {
			if baselineNames[strings.ToLower(r.ID)] || baselineNames[strings.ToLower(r.Label)] {
				b.Baseline = r.ID
				break
			}
		}
		if b.Baseline == "" {
			allSeq := len(b.Runs) >= 2
			for _, r := range b.Runs {
				if !seqVersionRE.MatchString(r.ID) && !seqVersionRE.MatchString(r.Label) {
					allSeq = false
					break
				}
			}
			if allSeq {
				b.Baseline = b.Runs[len(b.Runs)-2].ID
			} else {
				b.Baseline = b.Runs[0].ID
			}
		}
	}
	if !runIDs[b.Compare] {
		switch {
		case b.Winner != "" && runIDs[b.Winner]:
			b.Compare = b.Winner
		case b.Runs[len(b.Runs)-1].ID != b.Baseline:
			b.Compare = b.Runs[len(b.Runs)-1].ID
		default:
			b.Compare = b.Runs[0].ID
			for _, r := range b.Runs {
				if r.ID != b.Baseline {
					b.Compare = r.ID
					break
				}
			}
		}
	}
	usedMetrics := make(map[string]bool, len(b.Metrics))
	for i := range b.Metrics {
		m := &b.Metrics[i]
		base := strings.TrimSpace(m.ID)
		if base == "" {
			base = strings.TrimSpace(m.Label)
		}
		if base == "" {
			base = fmt.Sprintf("metric-%d", i+1)
		}
		id := base
		if usedMetrics[id] {
			if su := slugBenchUnit(m.Unit); su != "" && !usedMetrics[base+"_"+su] {
				id = base + "_" + su
			} else {
				for n := 2; usedMetrics[id]; n++ {
					id = fmt.Sprintf("%s_%d", base, n)
				}
			}
		}
		usedMetrics[id] = true
		m.ID = id
		if m.Label == "" {
			m.Label = id
		}
	}
	usedCases := make(map[string]bool, len(b.Cases))
	for i := range b.Cases {
		c := &b.Cases[i]
		base := strings.TrimSpace(c.ID)
		if base == "" {
			base = fmt.Sprintf("case-%d", i+1)
		}
		id := base
		for n := 2; usedCases[id]; n++ {
			id = fmt.Sprintf("%s_%d", base, n)
		}
		usedCases[id] = true
		c.ID = id
		if c.Label == "" {
			c.Label = id
		}
	}
	return b, nil
}

func slugBenchUnit(u string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(u)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && b.String()[b.Len()-1] != '_' {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

func normalizeBetter(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "higher", "up", "max":
		return "higher"
	case "lower", "down", "min":
		return "lower"
	default:
		return ""
	}
}

func inferBetter(name, unit string) string {
	u := strings.ToLower(strings.TrimSpace(unit))
	if lowerUnits[u] {
		return "lower"
	}
	if higherUnits[u] {
		return "higher"
	}
	norm := strings.NewReplacer("-", "_", " ", "_", ".", "_").Replace(strings.ToLower(strings.TrimSpace(name)))
	switch {
	case strings.Contains(norm, "error_rate"), strings.Contains(norm, "fail_rate"):
		return "lower"
	case strings.Contains(norm, "pass_rate"), strings.Contains(norm, "success_rate"), strings.Contains(norm, "win_rate"):
		return "higher"
	}
	for _, tok := range strings.Split(norm, "_") {
		if lowerTokens[tok] {
			return "lower"
		}
		if higherTokens[tok] {
			return "higher"
		}
	}
	return ""
}

func isHyperfineCSV(cols []string) bool {
	seen := make(map[string]bool, len(cols))
	for _, c := range cols {
		seen[strings.ToLower(c)] = true
	}
	if !seen["command"] {
		return false
	}
	for k := range hyperfineCols {
		if !seen[k] {
			return false
		}
	}
	return true
}

func parseMetricHeader(raw string) (id, label, unit string) {
	label = strings.TrimSpace(raw)
	if m := parenUnitRE.FindStringSubmatch(label); m != nil {
		label = strings.TrimSpace(m[1])
		unit = strings.TrimSpace(m[2])
		id = strings.ToLower(strings.NewReplacer(" ", "_", "-", "_").Replace(label))
		return id, label, unit
	}
	low := strings.ToLower(label)
	for _, s := range unitSuffixes {
		if strings.HasSuffix(low, s.suffix) {
			return label, label, s.unit
		}
	}
	return label, label, ""
}

func parseNumber(s string) (float64, string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || s == "-" || strings.EqualFold(s, "null") || strings.EqualFold(s, "na") || strings.EqualFold(s, "n/a") {
		return 0, "", false
	}
	var unit string
	if strings.HasPrefix(s, "$") {
		unit = "$"
		s = strings.TrimSpace(s[1:])
	} else if strings.HasSuffix(s, "%") {
		unit = "%"
		s = strings.TrimSpace(s[:len(s)-1])
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, "", false
	}
	return v, unit, true
}

func parseBenchJSON(data []byte) (*BenchView, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("empty JSON benchmark input")
	}
	if trimmed[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, fmt.Errorf("bench json array: %w", err)
		}
		if len(items) == 0 {
			return nil, errors.New("empty JSON benchmark array")
		}
		return buildBenchFromRawObjects(items, "json")
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &top); err != nil {
		return nil, fmt.Errorf("bench json: %w", err)
	}
	bv := &BenchView{
		Source:   "json",
		Title:    rawString(top["title"]),
		Summary:  rawString(top["summary"]),
		Baseline: rawString(top["baseline"]),
		Compare:  rawString(top["compare"]),
		Winner:   rawString(top["winner"]),
	}

	inlineVals := map[string]map[string]float64{}
	if rawRuns, ok := top["runs"]; ok {
		var items []json.RawMessage
		if err := json.Unmarshal(rawRuns, &items); err != nil {
			return nil, fmt.Errorf("bench json runs: %w", err)
		}
		seenRunIDs := make(map[string]bool, len(items))
		for _, item := range items {
			it := bytes.TrimSpace(item)
			if len(it) > 0 && it[0] == '"' {
				s := rawString(it)
				if s == "" {
					return nil, errors.New("bench json run id must not be empty")
				}
				if seenRunIDs[s] {
					return nil, fmt.Errorf("duplicate bench json run id %q", s)
				}
				seenRunIDs[s] = true
				bv.Runs = append(bv.Runs, BenchRun{ID: s, Label: s})
				continue
			}
			var obj map[string]any
			if err := json.Unmarshal(it, &obj); err != nil {
				return nil, fmt.Errorf("bench json run object: %w", err)
			}
			id := firstString(obj, "id", "label", "name")
			if id == "" {
				return nil, errors.New("bench json run object missing id or label")
			}
			if seenRunIDs[id] {
				return nil, fmt.Errorf("duplicate bench json run id %q", id)
			}
			seenRunIDs[id] = true
			bv.Runs = append(bv.Runs, BenchRun{ID: id, Label: firstString(obj, "label", "id", "name"), Note: firstString(obj, "note")})
			for k, v := range obj {
				if k == "id" || k == "label" || k == "name" || k == "note" {
					continue
				}
				if num, ok := asFloat(v); ok {
					if inlineVals[id] == nil {
						inlineVals[id] = map[string]float64{}
					}
					inlineVals[id][k] = num
				}
			}
		}
	}

	if rawMetrics, ok := top["metrics"]; ok {
		mt := bytes.TrimSpace(rawMetrics)
		if len(mt) > 0 && mt[0] == '[' {
			var list []json.RawMessage
			if err := json.Unmarshal(mt, &list); err != nil {
				return nil, fmt.Errorf("bench json metrics: %w", err)
			}
			for _, item := range list {
				m, err := parseJSONMetric("", item, bv.Runs, inlineVals)
				if err != nil {
					return nil, err
				}
				bv.Metrics = append(bv.Metrics, m)
			}
		} else if len(mt) > 0 && mt[0] == '{' {
			keys, vals, err := decodeOrderedObject(mt)
			if err != nil {
				return nil, fmt.Errorf("bench json metrics map: %w", err)
			}
			for _, k := range keys {
				m, err := parseJSONMetric(k, vals[k], bv.Runs, inlineVals)
				if err != nil {
					return nil, err
				}
				bv.Metrics = append(bv.Metrics, m)
			}
		}
	}

	if rawCases, ok := top["cases"]; ok && len(bytes.TrimSpace(rawCases)) > 0 && string(bytes.TrimSpace(rawCases)) != "null" {
		var list []map[string]json.RawMessage
		if err := json.Unmarshal(rawCases, &list); err != nil {
			return nil, fmt.Errorf("bench json cases: %w", err)
		}
		for _, cobj := range list {
			id := firstRawString(cobj, "id", "name", "label")
			bc := BenchCase{ID: id, Label: firstRawString(cobj, "label", "name", "id")}
			rs := bytes.TrimSpace(cobj["status"])
			if len(rs) == 0 {
				rs = bytes.TrimSpace(cobj["results"])
			}
			if len(rs) > 0 {
				if rs[0] == '[' {
					var arr []json.RawMessage
					if json.Unmarshal(rs, &arr) == nil {
						bc.Status = make(map[string]string, len(arr))
						for i, rv := range arr {
							if s := rawCaseStatus(rv); i < len(bv.Runs) && s != "" {
								bc.Status[bv.Runs[i].ID] = s
							}
						}
					}
				} else if rs[0] == '{' {
					var mp map[string]json.RawMessage
					if json.Unmarshal(rs, &mp) == nil {
						bc.Status = make(map[string]string, len(mp))
						for k, rv := range mp {
							if s := rawCaseStatus(rv); s != "" {
								bc.Status[k] = s
							}
						}
					}
				}
			}
			if rn := bytes.TrimSpace(cobj["note"]); len(rn) > 0 {
				if rn[0] == '"' {
					if s := rawString(rn); s != "" {
						bc.Note = map[string]string{"": s}
					}
				} else if rn[0] == '{' {
					_ = json.Unmarshal(rn, &bc.Note)
				}
			}
			bv.Cases = append(bv.Cases, bc)
		}
	}
	return bv, nil
}

func parseJSONMetric(key string, raw json.RawMessage, runs []BenchRun, inlineVals map[string]map[string]float64) (BenchMetric, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return BenchMetric{}, fmt.Errorf("bench json metric %q: %w", key, err)
	}
	id := firstRawString(obj, "id", "name", "label")
	if id == "" {
		id = key
	}
	if id == "" {
		return BenchMetric{}, errors.New("bench json metric missing id, name, or label")
	}
	label := firstRawString(obj, "label", "name")
	if label == "" {
		label = id
	}
	unit := rawString(obj["unit"])
	better := ""
	if b, has := obj["better"]; has {
		better = normalizeBetter(rawString(b))
	} else if d, has := obj["dir"]; has {
		better = normalizeBetter(rawString(d))
	} else if d, has := obj["direction"]; has {
		better = normalizeBetter(rawString(d))
	} else {
		better = inferBetter(id+" "+label, unit)
	}
	var target *float64
	if rt := bytes.TrimSpace(obj["target"]); len(rt) > 0 && string(rt) != "null" {
		var f float64
		if json.Unmarshal(rt, &f) == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			target = &f
		}
	}
	m := BenchMetric{
		ID:          id,
		Label:       label,
		Unit:        unit,
		Better:      better,
		Target:      target,
		TargetLabel: firstRawString(obj, "targetLabel", "target_label"),
		Values:      map[string]float64{},
	}
	if rv := bytes.TrimSpace(obj["values"]); len(rv) > 0 {
		if rv[0] == '[' {
			var arr []*float64
			if err := json.Unmarshal(rv, &arr); err != nil {
				return BenchMetric{}, fmt.Errorf("bench json metric %q values: %w", id, err)
			}
			for i, vp := range arr {
				if vp != nil && i < len(runs) && !math.IsNaN(*vp) && !math.IsInf(*vp, 0) {
					m.Values[runs[i].ID] = *vp
				}
			}
		} else if rv[0] == '{' {
			var mp map[string]*float64
			if err := json.Unmarshal(rv, &mp); err != nil {
				return BenchMetric{}, fmt.Errorf("bench json metric %q values map: %w", id, err)
			}
			for k, vp := range mp {
				if vp != nil && !math.IsNaN(*vp) && !math.IsInf(*vp, 0) {
					m.Values[k] = *vp
				}
			}
		}
	} else {
		for _, r := range runs {
			if rm := inlineVals[r.ID]; rm != nil {
				if v, ok := rm[id]; ok {
					m.Values[r.ID] = v
				} else if v, ok := rm[key]; ok {
					m.Values[r.ID] = v
				}
			}
		}
	}
	return m, nil
}

func decodeOrderedObject(data []byte) ([]string, map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, nil, errors.New("expected JSON object")
	}
	var keys []string
	vals := map[string]json.RawMessage{}
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		k, _ := kTok.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, nil, err
		}
		keys = append(keys, k)
		vals[k] = v
	}
	return keys, vals, nil
}

func buildBenchFromRawObjects(items []json.RawMessage, source string) (*BenchView, error) {
	rows := make([]map[string]any, 0, len(items))
	var cols []string
	seen := map[string]bool{}
	for i, raw := range items {
		keys, vals, err := decodeOrderedObject(raw)
		if err != nil {
			return nil, fmt.Errorf("%s record %d: %w", source, i+1, err)
		}
		row := make(map[string]any, len(keys))
		for _, k := range keys {
			if !seen[k] {
				seen[k] = true
				cols = append(cols, k)
			}
			var v any
			if err := json.Unmarshal(vals[k], &v); err != nil {
				return nil, fmt.Errorf("%s record %d key %q: %w", source, i+1, k, err)
			}
			row[k] = v
		}
		rows = append(rows, row)
	}
	return buildBenchFromCols(cols, rows, source)
}

func parseBenchJSONL(data []byte) (*BenchView, error) {
	var items []json.RawMessage
	for _, raw := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if line := strings.TrimSpace(raw); line != "" {
			items = append(items, json.RawMessage(line))
		}
	}
	if len(items) == 0 {
		return nil, errors.New("jsonl input has no records")
	}
	return buildBenchFromRawObjects(items, "jsonl")
}

func parseBenchCSV(data []byte, sep rune) (*BenchView, error) {
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = sep
	recs, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("bench csv: %w", err)
	}
	if len(recs) < 2 || len(recs[0]) < 2 {
		return nil, errors.New("csv/tsv benchmark data requires a header and at least one data row")
	}
	headers := make([]string, len(recs[0]))
	for i, h := range recs[0] {
		headers[i] = strings.TrimSpace(h)
	}
	rows := make([]map[string]any, 0, len(recs)-1)
	for _, rec := range recs[1:] {
		row := make(map[string]any, len(headers))
		for i, h := range headers {
			if i < len(rec) {
				row[h] = rec[i]
			}
		}
		rows = append(rows, row)
	}
	return buildBenchFromCols(headers, rows, "csv")
}

func buildBenchFromCols(cols []string, rows []map[string]any, source string) (*BenchView, error) {
	findCol := func(exclude string, names ...string) string {
		for _, want := range names {
			for _, c := range cols {
				if c != exclude && strings.EqualFold(c, want) {
					return c
				}
			}
		}
		return ""
	}
	runKey := findCol("", "variant", "run", "model", "config", "command", "name", "id", "version", "tag", "branch")
	if runKey == "" && len(cols) > 0 {
		runKey = cols[0]
	}
	caseKey := findCol(runKey, "task", "case", "case_id", "task_id", "benchmark", "eval", "test", "id")
	passKey := ""
	if cand := findCol(runKey, "pass", "passed", "ok", "success", "status"); cand != "" {
		sawStatus, sawNonStatus := false, false
		for _, row := range rows {
			v := row[cand]
			if v == nil {
				continue
			}
			if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
				continue
			}
			if _, _, _, isStatus := parseCaseStatus(v); isStatus {
				sawStatus = true
			} else if _, _, isNum := parseAnyNumber(v); isNum {
				sawNonStatus = true
				break
			}
		}
		if sawStatus && !sawNonStatus {
			passKey = cand
		}
	}
	noteKey := findCol(runKey, "note", "notes", "failure_note", "reason", "comment")
	hyperfine := source == "csv" && isHyperfineCSV(cols)

	type acc struct {
		sum   float64
		count int
		unit  string
	}
	bv := &BenchView{Source: source}
	runSeen := map[string]bool{}
	caseIdx := map[string]int{}
	passAcc := map[string]*acc{}
	metricAcc := map[string]map[string]*acc{}
	var metricCols []string
	for _, c := range cols {
		if c != runKey && c != caseKey && c != passKey && c != noteKey {
			metricCols = append(metricCols, c)
		}
	}

	for _, row := range rows {
		runID := strings.TrimSpace(fmt.Sprint(row[runKey]))
		if row[runKey] == nil || runID == "" {
			continue
		}
		if !runSeen[runID] {
			runSeen[runID] = true
			bv.Runs = append(bv.Runs, BenchRun{ID: runID, Label: runID})
		}
		var bc *BenchCase
		if caseKey != "" && row[caseKey] != nil {
			if cid := strings.TrimSpace(fmt.Sprint(row[caseKey])); cid != "" {
				idx, ok := caseIdx[cid]
				if !ok {
					idx = len(bv.Cases)
					caseIdx[cid] = idx
					bv.Cases = append(bv.Cases, BenchCase{ID: cid, Label: cid})
				}
				bc = &bv.Cases[idx]
			}
		}
		if passKey != "" {
			if status, passed, counted, ok := parseCaseStatus(row[passKey]); ok {
				if counted {
					if passAcc[runID] == nil {
						passAcc[runID] = &acc{}
					}
					passAcc[runID].count++
					if passed {
						passAcc[runID].sum++
					}
				}
				if bc != nil {
					if bc.Status == nil {
						bc.Status = map[string]string{}
					}
					bc.Status[runID] = status
				}
			} else if s, ok := row[passKey].(string); ok && bc != nil {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					if bc.Status == nil {
						bc.Status = map[string]string{}
					}
					bc.Status[runID] = trimmed
				}
			}
		}
		if noteKey != "" && bc != nil && row[noteKey] != nil {
			if n := strings.TrimSpace(fmt.Sprint(row[noteKey])); n != "" {
				if bc.Note == nil {
					bc.Note = map[string]string{}
				}
				bc.Note[runID] = n
			}
		}
		for _, c := range metricCols {
			val, detUnit, ok := parseAnyNumber(row[c])
			if !ok {
				continue
			}
			if metricAcc[c] == nil {
				metricAcc[c] = map[string]*acc{}
			}
			if metricAcc[c][runID] == nil {
				metricAcc[c][runID] = &acc{unit: detUnit}
			}
			metricAcc[c][runID].sum += val
			metricAcc[c][runID].count++
		}
	}

	if len(passAcc) > 0 {
		vals := make(map[string]float64, len(passAcc))
		for r, a := range passAcc {
			vals[r] = 100 * a.sum / float64(a.count)
		}
		bv.Metrics = append(bv.Metrics, BenchMetric{ID: "pass_rate", Label: "pass_rate", Unit: "%", Better: "higher", Values: vals})
	}
	for _, c := range metricCols {
		rm := metricAcc[c]
		if len(rm) == 0 {
			continue
		}
		id, label, unit := parseMetricHeader(c)
		if unit == "" {
			for _, r := range bv.Runs {
				if a := rm[r.ID]; a != nil && a.unit != "" {
					unit = a.unit
					break
				}
			}
		}
		better := inferBetter(id+" "+label, unit)
		if hyperfine && hyperfineCols[strings.ToLower(c)] {
			unit, better = "s", "lower"
		}
		vals := make(map[string]float64, len(rm))
		for r, a := range rm {
			vals[r] = a.sum / float64(a.count)
		}
		bv.Metrics = append(bv.Metrics, BenchMetric{ID: id, Label: label, Unit: unit, Better: better, Values: vals})
	}
	return bv, nil
}

func looksLikeGoBench(data []byte) bool {
	for _, raw := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if m := goBenchLineRE.FindStringSubmatch(strings.TrimSpace(raw)); m != nil && len(parseGoBenchPairs(m[3])) > 0 {
			return true
		}
	}
	return false
}

func parseGoBenchPairs(rest string) []struct {
	val  float64
	unit string
} {
	fields := strings.Fields(rest)
	var out []struct {
		val  float64
		unit string
	}
	for i := 0; i+1 < len(fields); i += 2 {
		v, err := strconv.ParseFloat(fields[i], 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			break
		}
		out = append(out, struct {
			val  float64
			unit string
		}{val: v, unit: fields[i+1]})
	}
	return out
}

func parseGoBench(files []benchFile) (*BenchView, error) {
	type sample struct {
		sum   float64
		count int
	}
	type parsedFile struct {
		runID     string
		names     []string
		units     []string
		nameUnits map[string][]string
		values    map[string]map[string]*sample
	}
	parsed := make([]parsedFile, 0, len(files))
	usedRuns := map[string]bool{}
	for _, f := range files {
		base := f.stem
		if base == "" {
			base = f.name
		}
		runID := base
		for n := 2; usedRuns[runID]; n++ {
			runID = fmt.Sprintf("%s-%d", base, n)
		}
		usedRuns[runID] = true
		pf := parsedFile{
			runID:     runID,
			nameUnits: map[string][]string{},
			values:    map[string]map[string]*sample{},
		}
		nameSeen, unitSeen := map[string]bool{}, map[string]bool{}
		for _, raw := range strings.Split(strings.ReplaceAll(string(f.data), "\r\n", "\n"), "\n") {
			m := goBenchLineRE.FindStringSubmatch(strings.TrimSpace(raw))
			if m == nil {
				continue
			}
			pairs := parseGoBenchPairs(m[3])
			if len(pairs) == 0 {
				continue
			}
			name := m[1]
			if !nameSeen[name] {
				nameSeen[name] = true
				pf.names = append(pf.names, name)
			}
			if pf.values[name] == nil {
				pf.values[name] = map[string]*sample{}
			}
			for _, p := range pairs {
				if !unitSeen[p.unit] {
					unitSeen[p.unit] = true
					pf.units = append(pf.units, p.unit)
				}
				s := pf.values[name][p.unit]
				if s == nil {
					s = &sample{}
					pf.values[name][p.unit] = s
					pf.nameUnits[name] = append(pf.nameUnits[name], p.unit)
				}
				s.sum += p.val
				s.count++
			}
		}
		if len(pf.names) == 0 {
			return nil, fmt.Errorf("no go benchmark lines found in %q", f.name)
		}
		parsed = append(parsed, pf)
	}

	bv := &BenchView{Source: "go-bench"}
	if len(parsed) > 1 {
		metricIdx := map[string]int{}
		for _, pf := range parsed {
			bv.Runs = append(bv.Runs, BenchRun{ID: pf.runID, Label: pf.runID})
			for _, name := range pf.names {
				for _, unit := range pf.nameUnits[name] {
					s := pf.values[name][unit]
					if s == nil {
						continue
					}
					key := name + " " + unit
					idx, ok := metricIdx[key]
					if !ok {
						idx = len(bv.Metrics)
						metricIdx[key] = idx
						bv.Metrics = append(bv.Metrics, BenchMetric{ID: key, Label: name, Unit: unit, Better: inferBetter(name, unit), Values: map[string]float64{}})
					}
					bv.Metrics[idx].Values[pf.runID] = s.sum / float64(s.count)
				}
			}
		}
		return bv, nil
	}

	pf := parsed[0]
	var subs []string
	subSeen := map[string]bool{}
	metricIdx := map[string]int{}
	for _, name := range pf.names {
		if _, sub, ok := strings.Cut(name, "/"); ok && sub != "" {
			if !subSeen[sub] {
				subSeen[sub] = true
				subs = append(subs, sub)
			}
		}
	}
	if len(subs) >= 2 {
		for _, sub := range subs {
			bv.Runs = append(bv.Runs, BenchRun{ID: sub, Label: sub})
		}
		for _, name := range pf.names {
			pre, sub, ok := strings.Cut(name, "/")
			if !ok || sub == "" {
				continue
			}
			for _, unit := range pf.nameUnits[name] {
				s := pf.values[name][unit]
				if s == nil {
					continue
				}
				key := pre + " " + unit
				idx, exists := metricIdx[key]
				if !exists {
					idx = len(bv.Metrics)
					metricIdx[key] = idx
					bv.Metrics = append(bv.Metrics, BenchMetric{ID: key, Label: pre, Unit: unit, Better: inferBetter(pre, unit), Values: map[string]float64{}})
				}
				bv.Metrics[idx].Values[sub] = s.sum / float64(s.count)
			}
		}
		return bv, nil
	}
	for _, name := range pf.names {
		bv.Runs = append(bv.Runs, BenchRun{ID: name, Label: name})
		for _, unit := range pf.nameUnits[name] {
			s := pf.values[name][unit]
			if s == nil {
				continue
			}
			idx, exists := metricIdx[unit]
			if !exists {
				idx = len(bv.Metrics)
				metricIdx[unit] = idx
				bv.Metrics = append(bv.Metrics, BenchMetric{ID: unit, Label: unit, Unit: unit, Better: inferBetter("", unit), Values: map[string]float64{}})
			}
			bv.Metrics[idx].Values[name] = s.sum / float64(s.count)
		}
	}
	return bv, nil
}

func rawString(raw json.RawMessage) string {
	var s string
	if len(raw) > 0 && json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	return ""
}

func firstRawString(obj map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		if s := rawString(obj[k]); s != "" {
			return s
		}
	}
	return ""
}

func rawCaseStatus(raw json.RawMessage) string {
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		if b {
			return "pass"
		}
		return "fail"
	}
	return rawString(raw)
}

func firstString(obj map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := obj[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func asFloat(v any) (float64, bool) {
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func parseAnyNumber(v any) (float64, string, bool) {
	if f, ok := asFloat(v); ok {
		return f, "", true
	}
	if s, ok := v.(string); ok {
		return parseNumber(s)
	}
	return 0, "", false
}

func parseCaseStatus(v any) (status string, passed, counted, ok bool) {
	switch b := v.(type) {
	case bool:
		if b {
			return "pass", true, true, true
		}
		return "fail", false, true, true
	case float64:
		if b == 1 {
			return "pass", true, true, true
		}
		if b == 0 {
			return "fail", false, true, true
		}
	case string:
		low := strings.ToLower(strings.TrimSpace(b))
		switch low {
		case "true", "pass", "passed", "ok", "yes", "1":
			return "pass", true, true, true
		case "false", "fail", "failed", "no", "0":
			return "fail", false, true, true
		case "error", "err", "timeout", "timed_out":
			return low, false, true, true
		case "skip", "skipped", "na", "n/a":
			return low, false, false, true
		}
	}
	return "", false, false, false
}
