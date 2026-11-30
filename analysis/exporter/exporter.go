// LDB's standalone offline Perfetto/Chrome Trace Event JSON converter.
// Run: go run analysis/exporter/exporter.go -ldb RUN/ldb.data -out RUN/tail.json
package main

import (
	"bufio"
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type record struct {
	Kind, Sec, NSec, TID uint32
	A, B, C              uint64
	Index                uint64
}

func (r record) ns() int64 { return int64(r.Sec)*1_000_000_000 + int64(r.NSec) }

func readRecords(path string, visit func(record) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 256*1024)
	var b [40]byte
	for index := uint64(0); ; index++ {
		_, err := io.ReadFull(r, b[:])
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("record %d: %w", index, err)
		}
		u32 := func(i int) uint32 { return binary.LittleEndian.Uint32(b[i : i+4]) }
		u64 := func(i int) uint64 { return binary.LittleEndian.Uint64(b[i : i+8]) }
		x := record{u32(0), u32(4), u32(8), u32(12), u64(16), u64(24), u64(32), index}
		if x.NSec >= 1_000_000_000 {
			return fmt.Errorf("record %d: invalid nanoseconds", index)
		}
		if x.Kind == 1 && x.A > uint64(x.ns()) {
			return fmt.Errorf("record %d: invalid observed duration", index)
		}
		if err := visit(x); err != nil {
			return fmt.Errorf("record %d: %w", index, err)
		}
	}
}

type segment struct {
	Start, End           int64
	TID                  uint32
	Tag, Index, EndIndex uint64
}
type interval struct {
	Start, End int64
	TID        uint32
	Kind       string
	Name       string
	Args       map[string]any
}
type window struct{ Start, End int64 }
type selection struct {
	Tag         uint64 `json:"tag"`
	TID         uint32 `json:"tid"`
	RecordIndex uint64 `json:"record_index"`
	DurationNS  int64  `json:"duration_ns"`
}
type summary struct {
	Records          uint64      `json:"records"`
	Functions        uint64      `json:"function_records"`
	UnknownKinds     uint64      `json:"unknown_kinds"`
	Complete         int         `json:"complete_segments"`
	Unclosed         uint64      `json:"unclosed_segments"`
	Replaced         uint64      `json:"replaced_segments"`
	UnmatchedClear   uint64      `json:"unmatched_clears"`
	Ambiguous        uint64      `json:"ambiguous_transitions"`
	Barriers         uint64      `json:"context_barriers"`
	P50              int64       `json:"p50_ns"`
	P95              int64       `json:"p95_ns"`
	P99              int64       `json:"p99_ns"`
	MedianExample    selection   `json:"median_example"`
	Percentile       float64     `json:"selection_percentile"`
	ThresholdNS      int64       `json:"selection_threshold_ns"`
	Candidates       int         `json:"candidate_segments"`
	Selected         []selection `json:"selected"`
	OriginNS         int64       `json:"origin_raw_ns"`
	Scale            int         `json:"time_scale"`
	EmittedSegments  int         `json:"emitted_segments"`
	EmittedFunctions int         `json:"emitted_functions"`
	EmittedInstants  int         `json:"emitted_instants"`
	OmittedFunctions uint64      `json:"functions_outside_windows"`
	SymbolizedPCs    int         `json:"symbolized_pcs"`
	Completeness     string      `json:"completeness"`
}
type options struct {
	Input, Binary, Out, Tags   string
	Percentile                 float64
	Limit, MaxEdges, MaxEvents int
	Context                    time.Duration
}

func indexSegments(path string, maxEdges int, s *summary) ([]segment, error) {
	edges := make(map[uint32][]record)
	n := 0
	err := readRecords(path, func(r record) error {
		s.Records++
		if r.Kind == 1 {
			s.Functions++
		}
		if r.Kind < 1 || r.Kind > 12 {
			s.UnknownKinds++
		}
		if r.Kind >= 2 && r.Kind <= 5 || r.Kind == 11 || r.Kind == 12 {
			n++
			if n > maxEdges {
				return fmt.Errorf("context index exceeds -max-edges %d", maxEdges)
			}
			edges[r.TID] = append(edges[r.TID], r)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var out []segment
	for tid, es := range edges {
		sort.Slice(es, func(i, j int) bool {
			if es[i].ns() != es[j].ns() {
				return es[i].ns() < es[j].ns()
			}
			return es[i].Index < es[j].Index
		})
		var active *record
		for i := 0; i < len(es); i++ {
			e := &es[i]
			j := i + 1
			for j < len(es) && es[j].ns() == e.ns() {
				j++
			}
			if j > i+1 {
				s.Ambiguous += uint64(j - i)
				if active != nil {
					s.Unclosed++
				}
				active = nil
				i = j - 1
				continue
			}
			switch e.Kind {
			case 2:
				if active != nil {
					s.Replaced++
				}
				active = e
			case 5:
				if active == nil {
					s.UnmatchedClear++
					continue
				}
				if active.A != 0 && e.ns() > active.ns() {
					out = append(out, segment{active.ns(), e.ns(), tid, active.A, active.Index, e.Index})
				}
				active = nil
			default:
				s.Barriers++
				if active != nil {
					s.Unclosed++
				}
				active = nil
			}
		}
		if active != nil {
			s.Unclosed++
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Start != out[j].Start {
			return out[i].Start < out[j].Start
		}
		if out[i].TID != out[j].TID {
			return out[i].TID < out[j].TID
		}
		return out[i].Index < out[j].Index
	})
	s.Complete = len(out)
	return out, nil
}

func percentile(sorted []int64, p float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(p/100*float64(len(sorted)))) - 1
	if i < 0 {
		i = 0
	}
	return sorted[i]
}
func selectSegments(ss []segment, opt options, s *summary) ([]segment, []window, error) {
	durations := make([]int64, len(ss))
	for i, x := range ss {
		durations[i] = x.End - x.Start
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	s.P50, s.P95, s.P99 = percentile(durations, 50), percentile(durations, 95), percentile(durations, 99)
	for _, x := range ss {
		if x.End-x.Start == s.P50 {
			s.MedianExample = selection{x.Tag, x.TID, x.Index, x.End - x.Start}
			break
		}
	}
	s.ThresholdNS = percentile(durations, opt.Percentile)
	tags := make(map[uint64]bool)
	if opt.Tags != "" {
		for _, v := range strings.Split(opt.Tags, ",") {
			t, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			if err != nil || t == 0 {
				return nil, nil, fmt.Errorf("invalid -tags entry %q", v)
			}
			tags[t] = true
		}
	}
	var chosen []segment
	for _, x := range ss {
		if len(tags) > 0 && tags[x.Tag] || len(tags) == 0 && x.End-x.Start >= s.ThresholdNS {
			chosen = append(chosen, x)
		}
	}
	sort.SliceStable(chosen, func(i, j int) bool { return chosen[i].End-chosen[i].Start > chosen[j].End-chosen[j].Start })
	s.Candidates = len(chosen)
	if len(chosen) > opt.Limit {
		chosen = chosen[:opt.Limit]
	}
	if len(chosen) == 0 {
		return nil, nil, fmt.Errorf("no complete nonzero request segments selected")
	}
	var ws []window
	for _, x := range chosen {
		s.Selected = append(s.Selected, selection{x.Tag, x.TID, x.Index, x.End - x.Start})
		start := x.Start - int64(opt.Context)
		if start < 0 {
			start = 0
		}
		if x.End > math.MaxInt64-int64(opt.Context) {
			return nil, nil, fmt.Errorf("context end overflow")
		}
		ws = append(ws, window{start, x.End + int64(opt.Context)})
	}
	sort.Slice(ws, func(i, j int) bool { return ws[i].Start < ws[j].Start })
	merged := ws[:0]
	for _, w := range ws {
		if len(merged) > 0 && w.Start <= merged[len(merged)-1].End {
			if w.End > merged[len(merged)-1].End {
				merged[len(merged)-1].End = w.End
			}
		} else {
			merged = append(merged, w)
		}
	}
	return chosen, merged, nil
}
func intersects(ws []window, start, end int64) bool {
	i := sort.Search(len(ws), func(i int) bool { return ws[i].End > start })
	return i < len(ws) && (end > ws[i].Start || end == start && start >= ws[i].Start)
}

func collect(path string, ss, selected []segment, ws []window, maxEvents int, s *summary) ([]interval, error) {
	byTID := make(map[uint32][]segment)
	selectedIndex := make(map[uint64]bool)
	for _, x := range selected {
		selectedIndex[x.Index] = true
	}
	var out []interval
	add := func(x interval) error {
		if len(out) >= maxEvents {
			return fmt.Errorf("selected events exceed -max-events %d", maxEvents)
		}
		out = append(out, x)
		return nil
	}
	for _, x := range ss {
		byTID[x.TID] = append(byTID[x.TID], x)
		if intersects(ws, x.Start, x.End) {
			if err := add(interval{x.Start, x.End, x.TID, "request", fmt.Sprintf("request %d", x.Tag), map[string]any{"tag": strconv.FormatUint(x.Tag, 10), "record_index": strconv.FormatUint(x.Index, 10), "end_record_index": strconv.FormatUint(x.EndIndex, 10), "selected": selectedIndex[x.Index]}}); err != nil {
				return nil, err
			}
			s.EmittedSegments++
		}
	}
	names := map[uint32]string{3: "TAG_BLOCK", 4: "TAG_UNSET", 6: "mutex wait call", 7: "mutex lock returned", 8: "mutex unlock returned", 9: "join wait", 10: "join returned", 11: "thread create", 12: "thread exit"}
	err := readRecords(path, func(r record) error {
		end := r.ns()
		if r.Kind == 1 {
			start := end - int64(r.A)
			if !intersects(ws, start, end) {
				s.OmittedFunctions++
				return nil
			}
			args := map[string]any{"record_index": strconv.FormatUint(r.Index, 10), "return_pc": fmt.Sprintf("%#x", r.B), "generation": strconv.FormatUint(r.C, 10), "context_relation": "not wholly contained"}
			tss := byTID[r.TID]
			i := sort.Search(len(tss), func(i int) bool { return tss[i].End > start })
			if i < len(tss) && start >= tss[i].Start && end <= tss[i].End {
				args["tag"] = strconv.FormatUint(tss[i].Tag, 10)
				args["context_relation"] = "wholly contained"
			}
			if err := add(interval{start, end, r.TID, "observation", fmt.Sprintf("PC %#x", r.B), args}); err != nil {
				return err
			}
			s.EmittedFunctions++
		} else if name, ok := names[r.Kind]; ok && intersects(ws, end, end) {
			if err := add(interval{end, end, r.TID, "event", name, map[string]any{"record_index": strconv.FormatUint(r.Index, 10), "native_kind": r.Kind, "arg1": strconv.FormatUint(r.A, 10), "arg2": strconv.FormatUint(r.B, 10), "arg3": strconv.FormatUint(r.C, 10)}}); err != nil {
				return err
			}
			s.EmittedInstants++
		}
		return nil
	})
	return out, err
}

func symbolize(xs []interval, binaryPath string) (int, error) {
	if binaryPath == "" {
		return 0, nil
	}
	f, err := elf.Open(binaryPath)
	if err != nil {
		return 0, err
	}
	typ, machine := f.Type, f.Machine
	f.Close()
	if typ != elf.ET_EXEC || machine != elf.EM_X86_64 {
		return 0, fmt.Errorf("-binary currently requires x86-64 non-PIE ELF; omit it to retain PCs")
	}
	pcs := make(map[uint64]bool)
	for _, x := range xs {
		if x.Kind == "observation" {
			pc, _ := strconv.ParseUint(x.Args["return_pc"].(string), 0, 64)
			if pc > 0 {
				pcs[pc] = true
			}
		}
	}
	addresses := make([]uint64, 0, len(pcs))
	for pc := range pcs {
		addresses = append(addresses, pc)
	}
	sort.Slice(addresses, func(i, j int) bool { return addresses[i] < addresses[j] })
	symbols := make(map[uint64]string)
	for start := 0; start < len(addresses); start += 4096 {
		end := start + 4096
		if end > len(addresses) {
			end = len(addresses)
		}
		var input bytes.Buffer
		for _, pc := range addresses[start:end] {
			fmt.Fprintf(&input, "%#x\n", pc-1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		cmd := exec.CommandContext(ctx, "addr2line", "-a", "-f", "-C", "-e", binaryPath)
		cmd.Stdin = &input
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		b, err := cmd.Output()
		cancel()
		if err != nil {
			return 0, fmt.Errorf("addr2line: %w: %s", err, stderr.String())
		}
		r := bufio.NewScanner(bytes.NewReader(b))
		r.Buffer(make([]byte, 4096), 1024*1024)
		for _, pc := range addresses[start:end] {
			var lines [3]string
			for i := range lines {
				if !r.Scan() {
					return 0, fmt.Errorf("truncated addr2line result for %#x: %v", pc, r.Err())
				}
				lines[i] = strings.TrimSpace(r.Text())
			}
			got, err := strconv.ParseUint(lines[0], 0, 64)
			if err != nil || got != pc-1 {
				return 0, fmt.Errorf("unexpected addr2line address %q", lines[0])
			}
			if lines[1] != "??" {
				name := lines[1]
				if !strings.HasPrefix(lines[2], "??:") {
					name += " (" + filepath.Base(lines[2]) + ")"
				}
				symbols[pc] = name
			}
		}
		if r.Scan() || r.Err() != nil {
			return 0, fmt.Errorf("extra or invalid addr2line output")
		}
	}
	for i := range xs {
		if xs[i].Kind == "observation" {
			pc, _ := strconv.ParseUint(xs[i].Args["return_pc"].(string), 0, 64)
			if name, ok := symbols[pc]; ok {
				xs[i].Name = name
			}
		}
	}
	return len(symbols), nil
}

// Chrome Trace Event JSON requires microseconds, including fractional values.
// Format from integers after subtracting the origin; never float-convert an epoch.
func micros(ns int64) json.Number { return json.Number(fmt.Sprintf("%d.%03d", ns/1000, ns%1000)) }

type traceEvent struct {
	Name  string         `json:"name"`
	Cat   string         `json:"cat,omitempty"`
	Ph    string         `json:"ph"`
	PID   int            `json:"pid"`
	TID   int            `json:"tid"`
	TS    json.Number    `json:"ts,omitempty"`
	Dur   json.Number    `json:"dur,omitempty"`
	Scope string         `json:"s,omitempty"`
	Args  map[string]any `json:"args,omitempty"`
}
type lane struct {
	TID  uint32
	Kind string
	End  int64
	ID   int
}

func writeTrace(w io.Writer, xs []interval, s *summary) error {
	sort.SliceStable(xs, func(i, j int) bool {
		if xs[i].Start != xs[j].Start {
			return xs[i].Start < xs[j].Start
		}
		if xs[i].End != xs[j].End {
			return xs[i].End < xs[j].End
		}
		if xs[i].TID != xs[j].TID {
			return xs[i].TID < xs[j].TID
		}
		return xs[i].Kind < xs[j].Kind
	})
	if len(xs) == 0 {
		return fmt.Errorf("no events")
	}
	s.OriginNS = xs[0].Start
	bw := bufio.NewWriter(w)
	if _, err := io.WriteString(bw, "{\"displayTimeUnit\":\"ns\",\"traceEvents\":[\n"); err != nil {
		return err
	}
	first := true
	emit := func(e traceEvent) error {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if !first {
			if _, err := bw.WriteString(",\n"); err != nil {
				return err
			}
		}
		first = false
		_, err = bw.Write(b)
		return err
	}
	if err := emit(traceEvent{Name: "process_name", Ph: "M", PID: 1, TID: 0, Args: map[string]any{"name": "LDB (relative CLOCK_MONOTONIC_RAW; scale 1)"}}); err != nil {
		return err
	}
	var lanes []lane
	for _, x := range xs {
		li := -1
		for i, l := range lanes {
			if l.TID == x.TID && l.Kind == x.Kind && (x.Kind == "event" || l.End <= x.Start) {
				li = i
				break
			}
		}
		if li < 0 {
			li = len(lanes)
			id := li + 1
			n := 1
			for _, l := range lanes {
				if l.TID == x.TID && l.Kind == x.Kind {
					n++
				}
			}
			lanes = append(lanes, lane{x.TID, x.Kind, 0, id})
			if err := emit(traceEvent{Name: "thread_name", Ph: "M", PID: 1, TID: id, Args: map[string]any{"name": fmt.Sprintf("TID %d / %s / lane %d", x.TID, x.Kind, n)}}); err != nil {
				return err
			}
		}
		lanes[li].End = x.End
		x.Args["native_tid"] = x.TID
		x.Args["raw_start_ns"] = strconv.FormatInt(x.Start, 10)
		x.Args["raw_end_ns"] = strconv.FormatInt(x.End, 10)
		x.Args["duration_ns"] = strconv.FormatInt(x.End-x.Start, 10)
		ph := "X"
		scope := ""
		if x.Kind == "event" {
			ph = "i"
			scope = "t"
		}
		e := traceEvent{x.Name, "ldb." + x.Kind, ph, 1, lanes[li].ID, micros(x.Start - s.OriginNS), micros(x.End - x.Start), scope, x.Args}
		if ph == "i" {
			e.Dur = ""
		}
		if err := emit(e); err != nil {
			return err
		}
	}
	meta := map[string]any{"origin_raw_ns": strconv.FormatInt(s.OriginNS, 10), "time_scale": 1, "clock": "CLOCK_MONOTONIC_RAW", "interpretation": "Caller return-PC observations, not exact call durations or reconstructed call hierarchy. Synthetic lane IDs; native_tid is retained.", "summary": s}
	b, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(bw, "\n],\"ldb\":%s}\n", b); err != nil {
		return err
	}
	return bw.Flush()
}

func run(args []string, stderr io.Writer) error {
	var opt options
	f := flag.NewFlagSet("ldb-export", flag.ContinueOnError)
	f.SetOutput(stderr)
	f.StringVar(&opt.Input, "ldb", "", "closed native ldb.data capture")
	f.StringVar(&opt.Binary, "binary", "", "optional x86-64 non-PIE ELF for caller symbolization")
	f.StringVar(&opt.Out, "out", "", "new output trace.json (never overwritten)")
	f.StringVar(&opt.Tags, "tags", "", "explicit comma-separated tags instead of percentile selection")
	f.Float64Var(&opt.Percentile, "percentile", 99, "nearest-rank percentile across all complete segments, 0..100")
	f.IntVar(&opt.Limit, "limit", 20, "maximum selected requests, longest first")
	f.DurationVar(&opt.Context, "context", time.Millisecond, "surrounding time on every captured thread")
	f.IntVar(&opt.MaxEdges, "max-edges", 2_000_000, "maximum indexed context/lifecycle transitions")
	f.IntVar(&opt.MaxEvents, "max-events", 1_000_000, "maximum retained events in selected windows")
	if err := f.Parse(args); err != nil {
		return err
	}
	if opt.Input == "" || opt.Out == "" || f.NArg() != 0 || opt.Limit <= 0 || opt.MaxEdges <= 0 || opt.MaxEvents <= 0 || opt.Context < 0 || math.IsNaN(opt.Percentile) || opt.Percentile < 0 || opt.Percentile > 100 {
		return fmt.Errorf("require -ldb, -out, positive limits, nonnegative context and percentile 0..100")
	}
	s := summary{Percentile: opt.Percentile, Scale: 1, Completeness: "unknown; complete tag pairs do not establish loss-free sampling or shutdown drain"}
	ss, err := indexSegments(opt.Input, opt.MaxEdges, &s)
	if err != nil {
		return err
	}
	selected, ws, err := selectSegments(ss, opt, &s)
	if err != nil {
		return err
	}
	xs, err := collect(opt.Input, ss, selected, ws, opt.MaxEvents, &s)
	if err != nil {
		return err
	}
	s.SymbolizedPCs, err = symbolize(xs, opt.Binary)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(opt.Out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	err = writeTrace(out, xs, &s)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return json.NewEncoder(stderr).Encode(s)
}
func main() {
	if err := run(os.Args[1:], os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "ldb-export:", err)
		os.Exit(1)
	}
}
