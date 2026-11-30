package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func fixture(t *testing.T, rs []record) string {
	t.Helper()
	var b bytes.Buffer
	for _, r := range rs {
		for _, v := range []uint32{r.Kind, r.Sec, r.NSec, r.TID} {
			if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
				t.Fatal(err)
			}
		}
		for _, v := range []uint64{r.A, r.B, r.C} {
			if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	p := filepath.Join(t.TempDir(), "ldb.data")
	if err := os.WriteFile(p, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}
func rec(kind, tid uint32, ns int64, a, b, c uint64) record {
	return record{Kind: kind, TID: tid, Sec: uint32(ns / 1_000_000_000), NSec: uint32(ns % 1_000_000_000), A: a, B: b, C: c}
}

func TestPercentileIncludesUnsampledRequests(t *testing.T) {
	var rs []record
	for i := int64(1); i <= 100; i++ {
		start := i * 1000
		rs = append(rs, rec(2, 7, start, uint64(i), 0, 0), rec(5, 7, start+i, 0, 0, 0))
	}
	// Only a short request has a stack observation. The 99th/100th requests still rank.
	rs = append(rs, rec(1, 7, 1001, 1, 0x400001, 1))
	p := fixture(t, rs)
	s := summary{}
	ss, err := indexSegments(p, 1000, &s)
	if err != nil {
		t.Fatal(err)
	}
	chosen, _, err := selectSegments(ss, options{Percentile: 99, Limit: 1}, &s)
	if err != nil {
		t.Fatal(err)
	}
	if s.P50 != 50 || s.P95 != 95 || s.P99 != 99 || s.Candidates != 2 || chosen[0].Tag != 100 || s.MedianExample.Tag != 50 {
		t.Fatalf("biased/wrong percentile: %+v chosen=%+v", s, chosen)
	}
	chosen, _, err = selectSegments(ss, options{Percentile: 99, Limit: 1, Tags: "50"}, &summary{})
	if err != nil || chosen[0].Tag != 50 {
		t.Fatalf("explicit median selection: %v %+v", err, chosen)
	}
}

func TestContextOrderingAndCensoring(t *testing.T) {
	// File buffer order is deliberately unrelated to source timestamp order.
	p := fixture(t, []record{
		rec(5, 1, 200, 0, 0, 0), rec(2, 1, 100, 1, 0, 0),
		rec(2, 1, 300, 2, 0, 0), rec(4, 1, 350, 2, 0, 0), rec(5, 1, 400, 0, 0, 0),
		rec(2, 2, 100, 3, 0, 0), rec(3, 2, 110, 3, 0, 0), rec(5, 2, 120, 0, 0, 0),
		rec(2, 3, 100, 4, 0, 0), rec(12, 3, 110, 0, 0, 0),
		rec(2, 4, 100, 5, 0, 0), rec(5, 4, 100, 0, 0, 0),
	})
	s := summary{}
	ss, err := indexSegments(p, 100, &s)
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 || ss[0].Tag != 1 || ss[0].Start != 100 || ss[0].End != 200 || ss[0].Index != 1 {
		t.Fatalf("segments: %+v", ss)
	}
	if s.Unclosed != 3 || s.UnmatchedClear != 2 || s.Ambiguous != 2 || s.Barriers != 3 {
		t.Fatalf("censor counts: %+v", s)
	}
}

func TestFullIntervalsAndSeparateLanes(t *testing.T) {
	p := fixture(t, []record{
		rec(2, 1, 100, 99, 0, 0), rec(5, 1, 200, 0, 0, 0),
		rec(1, 1, 250, 200, 0x400001, 1), // Full [50,250], crosses both boundaries.
		rec(1, 1, 180, 80, 0x400002, 2),  // [100,180], overlaps the previous observation.
		rec(1, 2, 150, 50, 0x400003, 3),  // Untagged activity on another thread.
		rec(1, 2, 500, 10, 0x400004, 4),  // Outside context, omitted.
		rec(7, 2, 140, 1234, 0, 0),
	})
	var stderr bytes.Buffer
	out := filepath.Join(t.TempDir(), "trace.json")
	if err := run([]string{"-ldb", p, "-out", out, "-context", "0s", "-limit", "1"}, &stderr); err != nil {
		t.Fatal(err)
	}
	var s summary
	if err := json.Unmarshal(stderr.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if s.OriginNS != 50 || s.EmittedFunctions != 3 || s.OmittedFunctions != 1 || s.EmittedInstants != 1 {
		t.Fatalf("summary %+v", s)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		TraceEvents []traceEvent `json:"traceEvents"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	last := make(map[int]int64)
	seen := make(map[string]bool)
	for _, e := range doc.TraceEvents {
		if e.Ph != "X" {
			continue
		}
		start, _ := strconv.ParseInt(e.Args["raw_start_ns"].(string), 10, 64)
		end, _ := strconv.ParseInt(e.Args["raw_end_ns"].(string), 10, 64)
		if old, ok := last[e.TID]; ok && old > start {
			t.Fatalf("overlapping lane %d: %d > %d", e.TID, old, start)
		}
		last[e.TID] = end
		seen[e.Args["record_index"].(string)] = true
		if e.Args["record_index"] == "2" && (start != 50 || end != 250 || e.Args["tag"] != nil) {
			t.Fatalf("crossing interval trimmed or falsely attributed: %+v", e)
		}
		if e.Args["record_index"] == "3" && e.Args["tag"] != "99" {
			t.Fatalf("contained observation lost context: %+v", e)
		}
	}
	if !seen["2"] || !seen["3"] || !seen["4"] || seen["5"] {
		t.Fatalf("wrong window membership %+v", seen)
	}
	if err := run([]string{"-ldb", p, "-out", out}, &bytes.Buffer{}); err == nil {
		t.Fatal("overwrote existing evidence")
	}
}

func TestNanosecondDecimalEncoding(t *testing.T) {
	for _, ns := range []int64{0, 1, 4119, 33722555, 1_000_000_001} {
		b, err := json.Marshal(micros(ns))
		if err != nil {
			t.Fatal(err)
		}
		// Read the decimal as integer thousandths, without a float roundtrip.
		parts := strings.Split(string(b), ".")
		if len(parts) != 2 || len(parts[1]) != 3 {
			t.Fatalf("bad µs number %s", b)
		}
		whole, _ := strconv.ParseInt(parts[0], 10, 64)
		fraction, _ := strconv.ParseInt(parts[1], 10, 64)
		if whole*1000+fraction != ns {
			t.Fatalf("lost precision: %d -> %s", ns, b)
		}
	}
}

func TestMalformedAndBoundedInput(t *testing.T) {
	for _, rs := range [][]record{{rec(1, 1, 10, 11, 0, 0)}, {{Kind: 2, NSec: 1_000_000_000}}} {
		if err := readRecords(fixture(t, rs), func(record) error { return nil }); err == nil {
			t.Fatal("accepted invalid record")
		}
	}
	p := fixture(t, []record{rec(2, 1, 10, 1, 0, 0), rec(5, 1, 20, 0, 0, 0)})
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := readRecords(p, func(record) error { return nil }); err == nil {
		t.Fatal("accepted truncated record")
	}
	p = fixture(t, []record{rec(2, 1, 10, 1, 0, 0), rec(5, 1, 20, 0, 0, 0)})
	if _, err := indexSegments(p, 1, &summary{}); err == nil {
		t.Fatal("unbounded context index")
	}
	err = run([]string{"-ldb", p, "-out", filepath.Join(t.TempDir(), "trace.json"), "-percentile", "NaN"}, &bytes.Buffer{})
	if err == nil {
		t.Fatal("accepted NaN percentile")
	}
	_, err = collect(p, []segment{{Start: 10, End: 20, TID: 1, Tag: 1}}, nil, []window{{0, 100}}, 0, &summary{})
	if err == nil {
		t.Fatal("unbounded selected event buffer")
	}
}
