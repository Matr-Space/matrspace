/*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package write

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const testClusterID = "3f2a9c1e-7b4d-4e8a-9c2f-1a2b3c4d5e6f"

func TestIsReserved(t *testing.T) {
	for _, name := range append(slices.Clone(ReservedLabels), "__meta_kubernetes_pod_name", "__address__", "__", "___x") {
		if !IsReserved(name) {
			t.Errorf("IsReserved(%q) = false", name)
		}
	}
	for _, name := range []string{"__name__", "job", "instance", "cluster_ids", "clusterid", "Cluster", "_cluster", "namespace", "tenant_name", "_"} {
		if IsReserved(name) {
			t.Errorf("IsReserved(%q) = true", name)
		}
	}
}

// TestRewriteGolden：改写的结果与“期望的报文”经官方实现确定性编码后的字节完全相同。期望报文里
// 标签按名字排序、带 cluster_id；样本、exemplar 与直方图与输入相同。
func TestRewriteGolden(t *testing.T) {
	cases := []struct {
		name     string
		in       []tSeries
		meta     []tMetadata
		want     []tSeries
		wantStat Stats
	}{
		{
			name: "reserved labels removed, cluster_id stamped, labels sorted",
			in: []tSeries{{
				Labels: []tLabel{
					{"job", "kubelet"}, {"__name__", "container_cpu_usage_seconds_total"},
					{"cluster_id", "spoofed-other-cluster"}, {"cluster", "member-2"}, {"cluster_name", "m2"},
					{"tenant", "t"}, {"tenant_id", "7"}, {"workspace", "w"}, {"project", "p"},
					{"__tenant_id__", "1"}, {"vm_account_id", "2"}, {"vm_project_id", "3"},
					{"__meta_kubernetes_namespace", "x"}, {"instance", "10.0.0.1:10250"}, {"Zone", "a"},
				},
				Samples: []tSample{{1.5, 1765353600000}, {2.5, 1765353630000}},
			}},
			want: []tSeries{{
				Labels: []tLabel{
					{"Zone", "a"}, {"__name__", "container_cpu_usage_seconds_total"}, {"cluster_id", testClusterID},
					{"instance", "10.0.0.1:10250"}, {"job", "kubelet"},
				},
				Samples: []tSample{{1.5, 1765353600000}, {2.5, 1765353630000}},
			}},
			wantStat: Stats{In: 1, Series: 1, Relabeled: 1},
		},
		{
			name: "metadata dropped, exemplars and histograms kept, empty values removed",
			in: []tSeries{
				{
					Labels:     []tLabel{{"__name__", "http_requests_total"}, {"code", "200"}, {"empty", ""}},
					Samples:    []tSample{{3, 1}},
					Exemplars:  []tExemplar{{Labels: []tLabel{{"trace_id", "abc"}, {"cluster_id", "inside-exemplar"}}, Value: 0.25, TS: 2}},
					Histograms: []tHistogram{{Count: 4, Sum: 1.25, Schema: -1, TS: 3}},
				},
				{Labels: []tLabel{{"__name__", "up"}}, Samples: []tSample{{1, 5}}},
			},
			meta: []tMetadata{{Family: "http_requests_total", Help: "<script>", Unit: "requests", Type: 1}},
			want: []tSeries{
				{
					Labels:     []tLabel{{"__name__", "http_requests_total"}, {"cluster_id", testClusterID}, {"code", "200"}},
					Samples:    []tSample{{3, 1}},
					Exemplars:  []tExemplar{{Labels: []tLabel{{"trace_id", "abc"}, {"cluster_id", "inside-exemplar"}}, Value: 0.25, TS: 2}},
					Histograms: []tHistogram{{Count: 4, Sum: 1.25, Schema: -1, TS: 3}},
				},
				{Labels: []tLabel{{"__name__", "up"}, {"cluster_id", testClusterID}}, Samples: []tSample{{1, 5}}},
			},
			wantStat: Stats{In: 2, Series: 2},
		},
		{
			name: "invalid series dropped, valid ones kept",
			in: []tSeries{
				{Labels: []tLabel{{"job", "x"}}, Samples: []tSample{{1, 1}}},
				{Labels: []tLabel{{"__name__", ""}, {"job", "x"}}, Samples: []tSample{{1, 1}}},
				{Labels: []tLabel{{"__name__", "a"}, {"1abc", "x"}}},
				{Labels: []tLabel{{"__name__", "a"}, {"a-b", "x"}}},
				{Labels: []tLabel{{"__name__", "a"}, {"ünïcode", "x"}}},
				{Labels: []tLabel{{"__name__", "a"}, {"v", strings.Repeat("x", MaxLabelBytes+1)}}},
				{Labels: []tLabel{{"__name__", "a"}, {"job", "x"}, {"job", "y"}}},
				{Labels: []tLabel{{"__name__", "a"}, {"__name__", "b"}}},
				{Labels: []tLabel{{"__name__", "kept"}, {"v", strings.Repeat("x", MaxLabelBytes)}, {"cluster", "spoof"}}},
			},
			want: []tSeries{
				{Labels: []tLabel{{"__name__", "kept"}, {"cluster_id", testClusterID}, {"v", strings.Repeat("x", MaxLabelBytes)}}},
			},
			wantStat: Stats{In: 9, Series: 1, Relabeled: 1, Dropped: [NumDropReasons]int{
				DropMissingName: 2, DropInvalidLabelName: 3, DropInvalidLabelValue: 1, DropDuplicateLabel: 2,
			}},
		},
		{
			name:     "label limit",
			in:       []tSeries{{Labels: manyLabels(MaxLabelsPerSeries - 1)}, {Labels: manyLabels(MaxLabelsPerSeries)}},
			want:     []tSeries{{Labels: withClusterID(manyLabels(MaxLabelsPerSeries - 1))}},
			wantStat: Stats{In: 2, Series: 1, Dropped: [NumDropReasons]int{DropTooManyLabels: 1}},
		},
		{
			name:     "empty request",
			wantStat: Stats{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := encodeWriteRequest(t, tc.in, tc.meta)
			out, st, err := Rewrite(in, testClusterID, 0)
			if err != nil {
				t.Fatalf("Rewrite: %v", err)
			}
			if st != tc.wantStat {
				t.Errorf("stats = %+v, want %+v", st, tc.wantStat)
			}
			if _, growable, err := countSeries(in, 0); err != nil || len(out) > outputBound(len(in), growable, testClusterID) {
				t.Errorf("output %d bytes over the bound (%v)", len(out), err)
			}
			want := encodeWriteRequest(t, tc.want, nil)
			if !bytes.Equal(out, want) {
				t.Fatalf("output differs from the expected encoding\n got %x\nwant %x\ngot labels %+v",
					out, want, decodeWriteRequest(t, out))
			}
			// 样本、exemplar、直方图逐字节等于输入里保留下来的那些序列的字节。
			inSeries, outSeries := rawSeries(t, in), decodeWriteRequest(t, out)
			if len(outSeries) > 0 && len(tc.in) == len(tc.want) {
				for i := range outSeries {
					if got, want := outSeries[i].Raw, rawNonLabelFields(t, inSeries[i]); !reflect.DeepEqual(got, want) {
						t.Errorf("series %d: non-label fields are not byte-identical", i)
					}
				}
			}
			// 幂等：再改写一次得到相同的字节；每条序列都带 cluster_id，所以都算“带了保留标签”。
			again, st2, err := Rewrite(out, testClusterID, 0)
			if err != nil || !bytes.Equal(again, out) || st2.Series != st.Series || st2.Relabeled != st.Series {
				t.Fatalf("Rewrite is not idempotent: %v, stats %+v", err, st2)
			}
		})
	}
}

func manyLabels(n int) []tLabel {
	labels := []tLabel{{"__name__", "m"}}
	for i := 1; i < n; i++ {
		labels = append(labels, tLabel{fmt.Sprintf("l%02d", i), "v"})
	}
	return labels
}

func withClusterID(labels []tLabel) []tLabel {
	out := append(slices.Clone(labels), tLabel{"cluster_id", testClusterID})
	slices.SortFunc(out, func(a, b tLabel) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// TestRewriteWireLevel 用手工拼的报文覆盖官方实现编不出来的输入。
func TestRewriteWireLevel(t *testing.T) {
	name := wireField(1, wireLabel([]byte("__name__"), []byte("up")))
	sample := wireField(2, []byte{0x09, 0, 0, 0, 0, 0, 0, 0xf0, 0x3f, 0x10, 0x01}) // value 1.0, timestamp 1
	unknownVarint := protowire.AppendVarint(protowire.AppendTag(nil, 9, protowire.VarintType), 42)
	unknownFixed := protowire.AppendFixed32(protowire.AppendTag(nil, 10, protowire.Fixed32Type), 7)
	unknownGroup := append(protowire.AppendTag(nil, 11, protowire.StartGroupType), protowire.AppendTag(nil, 11, protowire.EndGroupType)...)

	t.Run("non-UTF-8 value dropped", func(t *testing.T) {
		in := wireRequest(wireSeries(name, wireField(1, wireLabel([]byte("job"), []byte{0xff, 0xfe})), sample))
		out, st, err := Rewrite(in, testClusterID, 0)
		if err != nil || len(out) != 0 || st.Dropped[DropInvalidLabelValue] != 1 {
			t.Fatalf("Rewrite = %x, %+v, %v", out, st, err)
		}
	})
	t.Run("non-UTF-8 value of a reserved label is just removed", func(t *testing.T) {
		in := wireRequest(wireSeries(name, wireField(1, wireLabel([]byte("cluster"), []byte{0xff})), sample))
		out, st, err := Rewrite(in, testClusterID, 0)
		if err != nil || st.Series != 1 || st.Relabeled != 1 {
			t.Fatalf("Rewrite = %+v, %v", st, err)
		}
		decodeWriteRequest(t, out)
	})
	t.Run("unknown fields at every level are skipped", func(t *testing.T) {
		label := append(wireLabel([]byte("job"), []byte("x")), unknownVarint...)
		series := wireSeries(unknownFixed, name, wireField(1, label), unknownGroup, sample, unknownVarint)
		in := append(append(slices.Clone(unknownVarint), wireRequest(series)...), unknownFixed...)
		out, st, err := Rewrite(in, testClusterID, 0)
		if err != nil || st.Series != 1 {
			t.Fatalf("Rewrite = %+v, %v", st, err)
		}
		got := decodeWriteRequest(t, out)
		want := []tLabel{{"__name__", "up"}, {"cluster_id", testClusterID}, {"job", "x"}}
		if !reflect.DeepEqual(got[0].Labels, want) || !reflect.DeepEqual(got[0].Raw, [][]byte{sample}) {
			t.Fatalf("output = %+v", got)
		}
	})
	t.Run("repeated label fields: last one wins", func(t *testing.T) {
		label := slices.Concat(wireLabel([]byte("job"), []byte("first")), wireLabel([]byte("job"), []byte("second")))
		in := wireRequest(wireSeries(name, wireField(1, label)))
		out, _, err := Rewrite(in, testClusterID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := decodeWriteRequest(t, out)[0].Labels[2]; got != (tLabel{"job", "second"}) {
			t.Fatalf("label = %+v", got)
		}
	})
	t.Run("reserved label spelled through a repeated name field", func(t *testing.T) {
		// Label{name:"job", name:"cluster_id", value:"x"}：按 protobuf 语义名字是 cluster_id，必须删掉。
		label := slices.Concat(wireLabel([]byte("job"), []byte("x"))[:5], wireLabel([]byte("cluster_id"), []byte("other")))
		in := wireRequest(wireSeries(name, wireField(1, label)))
		out, st, err := Rewrite(in, testClusterID, 0)
		if err != nil || st.Relabeled != 1 {
			t.Fatalf("Rewrite = %+v, %v", st, err)
		}
		assertSingleClusterID(t, out, testClusterID)
	})
}

func TestRewriteErrors(t *testing.T) {
	good := encodeWriteRequest(t, []tSeries{{Labels: []tLabel{{"__name__", "up"}}}}, nil)
	cases := []struct {
		name    string
		in      []byte
		id      string
		max     int
		wantErr error
	}{
		{"truncated tag", []byte{0x80}, testClusterID, 0, ErrMalformed},
		{"field number zero", []byte{0x02, 0x00}, testClusterID, 0, ErrMalformed},
		{"truncated length", []byte{0x0a, 0x05, 0x01}, testClusterID, 0, ErrMalformed},
		{"length overflow", []byte{0x0a, 0xff, 0xff, 0xff, 0xff, 0x0f}, testClusterID, 0, ErrMalformed},
		{"timeseries as varint", []byte{0x08, 0x01}, testClusterID, 0, ErrMalformed},
		{"labels as varint", wireRequest([]byte{0x08, 0x01}), testClusterID, 0, ErrMalformed},
		{"samples as fixed64", wireRequest(protowire.AppendFixed64(protowire.AppendTag(nil, 2, protowire.Fixed64Type), 1)), testClusterID, 0, ErrMalformed},
		{"label name as varint", wireRequest(wireField(1, []byte{0x08, 0x01})), testClusterID, 0, ErrMalformed},
		{"truncated label", wireRequest(wireField(1, []byte{0x0a, 0x09, 'x'})), testClusterID, 0, ErrMalformed},
		{"unterminated group", []byte{0x1b}, testClusterID, 0, ErrMalformed},
		{"too many series", slices.Concat(good, good, good), testClusterID, 2, ErrTooManySeries},
		{"empty cluster ID", good, "", 0, nil},
		{"upper-case cluster ID", good, "C-1", 0, nil},
		{"cluster ID with quotes", good, `c-1"`, 0, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, _, err := Rewrite(tc.in, tc.id, tc.max)
			if err == nil || out != nil {
				t.Fatalf("Rewrite = %x, %v; want an error", out, err)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
		})
	}
	if _, st, err := Rewrite(slices.Concat(good, good), testClusterID, 2); err != nil || st.Series != 2 {
		t.Fatalf("exactly maxSeries: %+v, %v", st, err)
	}
}

// assertSingleClusterID 核对每条输出序列恰好一个 cluster_id 且值为 id，标签严格按名字递增，没有别的
// 保留标签，有 __name__，标签数不超过上限。标签用 protowire 解：样本等字段是逐字节复制的，客户端
// 送来的若本身不合法，官方实现会拒绝整个报文，但那不影响标签的核对。
func assertSingleClusterID(t testing.TB, out []byte, id string) []decodedSeries {
	t.Helper()
	series := wireDecodeLabels(t, out)
	for i, s := range series {
		n, hasName := 0, false
		for j, l := range s.Labels {
			if j > 0 && s.Labels[j-1].Name >= l.Name {
				t.Fatalf("series %d: labels not strictly sorted: %+v", i, s.Labels)
			}
			switch {
			case l.Name == "cluster_id":
				n++
				if l.Value != id {
					t.Fatalf("series %d: cluster_id = %q, want %q", i, l.Value, id)
				}
			case IsReserved(l.Name):
				t.Fatalf("series %d keeps reserved label %q", i, l.Name)
			case l.Name == "__name__":
				hasName = l.Value != ""
			}
			if l.Value == "" {
				t.Fatalf("series %d keeps empty label %q", i, l.Name)
			}
		}
		if n != 1 || !hasName || len(s.Labels) > MaxLabelsPerSeries {
			t.Fatalf("series %d: %d cluster_id labels, __name__ %v, %d labels", i, n, hasName, len(s.Labels))
		}
	}
	return series
}

// TestRewriteMemoryIsBoundedByOutput：一条序列里塞上几十万个几个字节的字段（空标签、空样本、互不
// 相同的标签），解析用的内存不随字段数放大：Rewrite 分配的全部内存不超过输出的上限加一点固定开销。
// 改之前每个标签记一个 48 字节的切片头、每个样本记一个 24 字节的，2 字节一个的字段能放大二十多倍。
func TestRewriteMemoryIsBoundedByOutput(t *testing.T) {
	const fields = 300000
	name := wireField(1, wireLabel([]byte("__name__"), []byte("up")))
	var distinct [][]byte
	for i := range fields {
		distinct = append(distinct, wireField(1, wireLabel(fmt.Appendf(nil, "l%06d", i), []byte("v"))))
	}
	cases := []struct {
		name       string
		series     []byte
		wantSeries int
		wantDrop   DropReason
	}{
		{"empty labels and empty samples", wireSeries(name, bytes.Repeat([]byte{0x0a, 0x00}, fields), bytes.Repeat([]byte{0x12, 0x00}, fields)), 1, 0},
		{"too many distinct labels", wireSeries(append([][]byte{name}, distinct...)...), 0, DropTooManyLabels},
		{"reserved labels repeated", wireSeries(name, bytes.Repeat(wireField(1, wireLabel([]byte("cluster"), []byte("x"))), fields)), 1, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := wireRequest(tc.series)
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			out, st, err := Rewrite(in, testClusterID, 0)
			runtime.ReadMemStats(&after)
			if err != nil || st.Series != tc.wantSeries || (tc.wantSeries == 0 && st.Dropped[tc.wantDrop] != 1) {
				t.Fatalf("Rewrite = %+v, %v", st, err)
			}
			if tc.wantSeries == 1 {
				assertSingleClusterID(t, out, testClusterID)
			}
			bound := uint64(outputBound(len(in), 1, testClusterID))
			if alloc := after.TotalAlloc - before.TotalAlloc; alloc > bound+64<<10 {
				t.Fatalf("Rewrite of %d bytes allocated %d, over the output bound %d", len(in), alloc, bound)
			}
		})
	}
}

// TestRewriteDoesNotAliasInput：输出不与输入共享内存（调用方会复用或释放输入）。
func TestRewriteDoesNotAliasInput(t *testing.T) {
	in := encodeWriteRequest(t, []tSeries{{Labels: []tLabel{{"__name__", "up"}, {"job", "x"}}, Samples: []tSample{{1, 2}}}}, nil)
	out, _, err := Rewrite(in, testClusterID, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Clone(out)
	for i := range in {
		in[i] = 0
	}
	if !bytes.Equal(out, want) {
		t.Fatal("output changed when the input buffer was overwritten")
	}
}

func BenchmarkRewrite(b *testing.B) {
	var series []tSeries
	for i := range 2000 {
		series = append(series, tSeries{
			Labels: []tLabel{
				{"__name__", "container_cpu_usage_seconds_total"}, {"container", "c"}, {"cpu", "total"},
				{"id", fmt.Sprintf("/kubepods/pod%04d", i)}, {"image", "registry/x@sha256:abc"}, {"instance", "10.0.0.1:10250"},
				{"job", "kubelet"}, {"namespace", "kube-system"}, {"pod", fmt.Sprintf("pod-%d", i)},
			},
			Samples: []tSample{{float64(i), 1765353600000}},
		})
	}
	in := encodeWriteRequest(b, series, nil)
	b.SetBytes(int64(len(in)))
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := Rewrite(in, testClusterID, 0); err != nil {
			b.Fatal(err)
		}
	}
}

// 确认测试里用的 prompb 描述符与改写里的字段号一致（防止两边一起写错）。
func TestPromDescriptorFieldNumbers(t *testing.T) {
	check := func(msg, field string, want protowire.Number) {
		fd := promDescriptors().Messages().ByName(protoreflect.Name(msg)).Fields().ByName(protoreflect.Name(field))
		if fd == nil || fd.Number() != want {
			t.Errorf("%s.%s is not field %d", msg, field, want)
		}
	}
	check("WriteRequest", "timeseries", fieldWriteRequestTimeseries)
	check("WriteRequest", "metadata", 3)
	check("TimeSeries", "labels", fieldTimeSeriesLabels)
	check("TimeSeries", "samples", fieldTimeSeriesSamples)
	check("TimeSeries", "exemplars", fieldTimeSeriesExemplars)
	check("TimeSeries", "histograms", fieldTimeSeriesHistograms)
	check("Label", "name", fieldLabelName)
	check("Label", "value", fieldLabelValue)
	if proto.Size(promMsg("WriteRequest")) != 0 {
		t.Error("empty WriteRequest should encode to nothing")
	}
}
