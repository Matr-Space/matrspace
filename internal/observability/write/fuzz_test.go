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
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

// FuzzRewrite：报文来自不可信的成员集群。对任意输入，Rewrite 不 panic；成功时输出是合法的
// WriteRequest（官方实现能解开），每条序列恰好一个 cluster_id 且等于输入的集群 ID、标签有序、
// 不含别的保留标签；序列计数对得上；再改写一次得到相同的字节。失败时只返回 ErrMalformed 或
// ErrTooManySeries（集群 ID 不合法的输入除外）。
func FuzzRewrite(f *testing.F) {
	seeds := [][]byte{
		nil,
		encodeWriteRequest(f, []tSeries{{
			Labels:  []tLabel{{"__name__", "up"}, {"cluster_id", "other"}, {"cluster", "x"}, {"job", "kubelet"}},
			Samples: []tSample{{1, 1765353600000}},
		}}, []tMetadata{{Family: "up", Help: "h"}}),
		encodeWriteRequest(f, []tSeries{
			{Labels: []tLabel{{"__name__", "a"}, {"a", "1"}, {"a", "2"}}},
			{Labels: []tLabel{{"x", "1"}}, Exemplars: []tExemplar{{Labels: []tLabel{{"trace_id", "t"}}, Value: 1}}},
			{Labels: []tLabel{{"__name__", "h"}}, Histograms: []tHistogram{{Count: 1, Sum: 2, Schema: 3, TS: 4}}},
		}, nil),
		wireRequest(wireSeries(wireField(1, wireLabel([]byte("__name__"), []byte{0xff})))),
		{0x0a, 0x05, 0x01},
		{0x1b},
		append(protowire.AppendTag(nil, 9, protowire.StartGroupType), protowire.AppendTag(nil, 9, protowire.EndGroupType)...),
	}
	for _, s := range seeds {
		f.Add(s, testClusterID)
	}
	f.Add(seeds[1], "c-0123456789ab")
	f.Add(seeds[1], "")

	f.Fuzz(func(t *testing.T, in []byte, id string) {
		const maxSeries = 64
		out, st, err := Rewrite(in, id, maxSeries)
		if err != nil {
			if out != nil {
				t.Fatal("output returned together with an error")
			}
			if !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrTooManySeries) {
				// 只有集群 ID 不合法时才有别的错误；合法的 ID 下不该出现。
				if _, _, err2 := Rewrite(nil, id, maxSeries); err2 == nil {
					t.Fatalf("unexpected error kind for a valid cluster ID: %v", err)
				}
			}
			return
		}
		if st.In > maxSeries || st.Series+st.DroppedTotal() != st.In || st.Relabeled > st.In {
			t.Fatalf("inconsistent stats %+v", st)
		}
		// 输出不超过预先算出的上限：Rewrite 只分配这一次，写入代理按它预留内存。
		in2, growable, err := countSeries(in, maxSeries)
		if err != nil || in2 != st.In || growable > in2 {
			t.Fatalf("countSeries = %d, %d, %v; Rewrite saw %d series", in2, growable, err, st.In)
		}
		if bound := outputBound(len(in), growable, id); len(out) > bound {
			t.Fatalf("output has %d bytes, over the bound %d", len(out), bound)
		}
		series := assertSingleClusterID(t, out, id)
		if len(series) != st.Series {
			t.Fatalf("output has %d series, stats say %d", len(series), st.Series)
		}
		again, st2, err := Rewrite(out, id, maxSeries)
		if err != nil || !bytes.Equal(again, out) || st2.Series != st.Series || st2.DroppedTotal() != 0 {
			t.Fatalf("Rewrite is not idempotent: %v, %+v", err, st2)
		}
	})
}
