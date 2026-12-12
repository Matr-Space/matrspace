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

// 测试用的 Prometheus 远程写入 1.0 报文：按 prompb 的 types.proto 与 remote.proto 建描述符，用
// dynamicpb 编解码。它与被测的 protowire 改写互相独立：输入由官方的 protobuf 实现编码，输出也由它
// 解码（含 proto3 字符串的 UTF-8 校验），改写里的字段号或长度写错，这里就解不开或对不上。

import (
	"sync"
	"testing"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

var promDescriptors = sync.OnceValue(func() protoreflect.FileDescriptor {
	type f = descriptorpb.FieldDescriptorProto
	rep := descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum()
	opt := descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum()
	msgT := descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum()
	strT := descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum()
	dblT := descriptorpb.FieldDescriptorProto_TYPE_DOUBLE.Enum()
	i64T := descriptorpb.FieldDescriptorProto_TYPE_INT64.Enum()
	u64T := descriptorpb.FieldDescriptorProto_TYPE_UINT64.Enum()
	s32T := descriptorpb.FieldDescriptorProto_TYPE_SINT32.Enum()
	i32T := descriptorpb.FieldDescriptorProto_TYPE_INT32.Enum()
	field := func(name string, num int32, label *descriptorpb.FieldDescriptorProto_Label, typ *descriptorpb.FieldDescriptorProto_Type, typeName string) *f {
		fd := &f{Name: proto.String(name), Number: proto.Int32(num), Label: label, Type: typ, JsonName: proto.String(name)}
		if typeName != "" {
			fd.TypeName = proto.String(typeName)
		}
		return fd
	}
	msg := func(name string, fields ...*f) *descriptorpb.DescriptorProto {
		return &descriptorpb.DescriptorProto{Name: proto.String(name), Field: fields}
	}
	file := &descriptorpb.FileDescriptorProto{
		Name:    proto.String("matrspace_test/prompb.proto"),
		Package: proto.String("prometheus"),
		Syntax:  proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{
			msg("WriteRequest",
				field("timeseries", 1, rep, msgT, ".prometheus.TimeSeries"),
				field("metadata", 3, rep, msgT, ".prometheus.MetricMetadata")),
			msg("MetricMetadata",
				field("type", 1, opt, i32T, ""),
				field("metric_family_name", 2, opt, strT, ""),
				field("help", 4, opt, strT, ""),
				field("unit", 5, opt, strT, "")),
			msg("TimeSeries",
				field("labels", 1, rep, msgT, ".prometheus.Label"),
				field("samples", 2, rep, msgT, ".prometheus.Sample"),
				field("exemplars", 3, rep, msgT, ".prometheus.Exemplar"),
				field("histograms", 4, rep, msgT, ".prometheus.Histogram")),
			msg("Label",
				field("name", 1, opt, strT, ""),
				field("value", 2, opt, strT, "")),
			msg("Sample",
				field("value", 1, opt, dblT, ""),
				field("timestamp", 2, opt, i64T, "")),
			msg("Exemplar",
				field("labels", 1, rep, msgT, ".prometheus.Label"),
				field("value", 2, opt, dblT, ""),
				field("timestamp", 3, opt, i64T, "")),
			// 原生直方图只取几个字段：改写对它逐字节复制，不看内容。
			msg("Histogram",
				field("count_int", 1, opt, u64T, ""),
				field("sum", 3, opt, dblT, ""),
				field("schema", 4, opt, s32T, ""),
				field("zero_threshold", 5, opt, dblT, ""),
				field("timestamp", 15, opt, i64T, "")),
		},
	}
	fd, err := protodesc.NewFile(file, nil)
	if err != nil {
		panic(err)
	}
	return fd
})

func promMsg(name string) *dynamicpb.Message {
	return dynamicpb.NewMessage(promDescriptors().Messages().ByName(protoreflect.Name(name)))
}

// 测试里描述报文的结构。
type (
	tLabel  struct{ Name, Value string }
	tSample struct {
		Value float64
		TS    int64
	}
	tExemplar struct {
		Labels []tLabel
		Value  float64
		TS     int64
	}
	tHistogram struct {
		Count  uint64
		Sum    float64
		Schema int32
		TS     int64
	}
	tSeries struct {
		Labels     []tLabel
		Samples    []tSample
		Exemplars  []tExemplar
		Histograms []tHistogram
	}
	tMetadata struct {
		Family, Help, Unit string
		Type               int32
	}
)

func labelsMsg(list protoreflect.List, labels []tLabel) {
	for _, l := range labels {
		m := promMsg("Label")
		m.Set(m.Descriptor().Fields().ByName("name"), protoreflect.ValueOfString(l.Name))
		m.Set(m.Descriptor().Fields().ByName("value"), protoreflect.ValueOfString(l.Value))
		list.Append(protoreflect.ValueOfMessage(m))
	}
}

func seriesMsg(s tSeries) *dynamicpb.Message {
	ts := promMsg("TimeSeries")
	fields := ts.Descriptor().Fields()
	labelsMsg(ts.Mutable(fields.ByName("labels")).List(), s.Labels)
	samples := ts.Mutable(fields.ByName("samples")).List()
	for _, x := range s.Samples {
		m := promMsg("Sample")
		m.Set(m.Descriptor().Fields().ByName("value"), protoreflect.ValueOfFloat64(x.Value))
		m.Set(m.Descriptor().Fields().ByName("timestamp"), protoreflect.ValueOfInt64(x.TS))
		samples.Append(protoreflect.ValueOfMessage(m))
	}
	exemplars := ts.Mutable(fields.ByName("exemplars")).List()
	for _, x := range s.Exemplars {
		m := promMsg("Exemplar")
		labelsMsg(m.Mutable(m.Descriptor().Fields().ByName("labels")).List(), x.Labels)
		m.Set(m.Descriptor().Fields().ByName("value"), protoreflect.ValueOfFloat64(x.Value))
		m.Set(m.Descriptor().Fields().ByName("timestamp"), protoreflect.ValueOfInt64(x.TS))
		exemplars.Append(protoreflect.ValueOfMessage(m))
	}
	histograms := ts.Mutable(fields.ByName("histograms")).List()
	for _, x := range s.Histograms {
		m := promMsg("Histogram")
		hf := m.Descriptor().Fields()
		m.Set(hf.ByName("count_int"), protoreflect.ValueOfUint64(x.Count))
		m.Set(hf.ByName("sum"), protoreflect.ValueOfFloat64(x.Sum))
		m.Set(hf.ByName("schema"), protoreflect.ValueOfInt32(x.Schema))
		m.Set(hf.ByName("timestamp"), protoreflect.ValueOfInt64(x.TS))
		histograms.Append(protoreflect.ValueOfMessage(m))
	}
	return ts
}

// encodeWriteRequest 用 protobuf 的官方实现编码一个 WriteRequest（确定性编码：字段按编号排列）。
func encodeWriteRequest(t testing.TB, series []tSeries, metadata []tMetadata) []byte {
	t.Helper()
	wr := promMsg("WriteRequest")
	fields := wr.Descriptor().Fields()
	list := wr.Mutable(fields.ByName("timeseries")).List()
	for _, s := range series {
		list.Append(protoreflect.ValueOfMessage(seriesMsg(s)))
	}
	md := wr.Mutable(fields.ByName("metadata")).List()
	for _, x := range metadata {
		m := promMsg("MetricMetadata")
		mf := m.Descriptor().Fields()
		m.Set(mf.ByName("type"), protoreflect.ValueOfInt32(x.Type))
		m.Set(mf.ByName("metric_family_name"), protoreflect.ValueOfString(x.Family))
		m.Set(mf.ByName("help"), protoreflect.ValueOfString(x.Help))
		m.Set(mf.ByName("unit"), protoreflect.ValueOfString(x.Unit))
		md.Append(protoreflect.ValueOfMessage(m))
	}
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(wr)
	if err != nil {
		t.Fatalf("marshal WriteRequest: %v", err)
	}
	return b
}

// decodedSeries 是用官方实现解出的一条输出序列，外加它各字段的原始字节（逐字节比较用）。
type decodedSeries struct {
	Labels []tLabel
	// Raw 按出现顺序列出样本、exemplar、直方图字段的原始字节（含字段头）。
	Raw [][]byte
}

// decodeWriteRequest 用官方实现解码改写的输出，并核对它没有元数据；失败即测试失败。
func decodeWriteRequest(t testing.TB, b []byte) []decodedSeries {
	t.Helper()
	wr := promMsg("WriteRequest")
	if err := proto.Unmarshal(b, wr); err != nil {
		t.Fatalf("output is not a valid WriteRequest: %v", err)
	}
	if wr.GetUnknown() != nil {
		t.Fatalf("output carries unknown fields")
	}
	fields := wr.Descriptor().Fields()
	if wr.Get(fields.ByName("metadata")).List().Len() != 0 {
		t.Fatalf("output carries metadata")
	}
	list := wr.Get(fields.ByName("timeseries")).List()
	out := make([]decodedSeries, list.Len())
	for i := range list.Len() {
		ts := list.Get(i).Message()
		if ts.GetUnknown() != nil {
			t.Fatalf("output series %d carries unknown fields", i)
		}
		labels := ts.Get(ts.Descriptor().Fields().ByName("labels")).List()
		for j := range labels.Len() {
			l := labels.Get(j).Message()
			out[i].Labels = append(out[i].Labels, tLabel{
				Name:  l.Get(l.Descriptor().Fields().ByName("name")).String(),
				Value: l.Get(l.Descriptor().Fields().ByName("value")).String(),
			})
		}
	}
	// 原始字节另用 protowire 切出来：官方实现解码后再编码不保证与原字节相同。
	for i, ts := range rawSeries(t, b) {
		out[i].Raw = rawNonLabelFields(t, ts)
	}
	return out
}

// rawSeries 切出 WriteRequest 里每条 TimeSeries 的字节。
func rawSeries(t testing.TB, b []byte) [][]byte {
	t.Helper()
	var out [][]byte
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			t.Fatalf("bad tag")
		}
		b = b[n:]
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			t.Fatalf("bad field %d", num)
		}
		if num == 1 {
			v, _ := protowire.ConsumeBytes(b)
			out = append(out, v)
		}
		b = b[m:]
	}
	return out
}

// rawNonLabelFields 切出一条 TimeSeries 里字段 2、3、4 的原始字节（含字段头）。
func rawNonLabelFields(t testing.TB, ts []byte) [][]byte {
	t.Helper()
	var out [][]byte
	for len(ts) > 0 {
		field := ts
		num, typ, n := protowire.ConsumeTag(ts)
		if n < 0 {
			t.Fatalf("bad tag in series")
		}
		m := protowire.ConsumeFieldValue(num, typ, ts[n:])
		if m < 0 {
			t.Fatalf("bad field %d in series", num)
		}
		if num >= 2 && num <= 4 {
			out = append(out, field[:n+m])
		}
		ts = ts[n+m:]
	}
	return out
}

// 用 protowire 手工拼报文，造官方实现编不出来的输入（非 UTF-8 的值、错误的线类型、未知字段）。
func wireLabel(name, value []byte) []byte {
	var b []byte
	b = protowire.AppendTag(b, 1, protowire.BytesType)
	b = protowire.AppendBytes(b, name)
	b = protowire.AppendTag(b, 2, protowire.BytesType)
	b = protowire.AppendBytes(b, value)
	return b
}

func wireSeries(parts ...[]byte) []byte {
	var b []byte
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

func wireField(num protowire.Number, payload []byte) []byte {
	b := protowire.AppendTag(nil, num, protowire.BytesType)
	return protowire.AppendBytes(b, payload)
}

func wireRequest(series ...[]byte) []byte {
	var b []byte
	for _, s := range series {
		b = append(b, wireField(1, s)...)
	}
	return b
}

// wireDecodeLabels 只用 protowire 解出每条序列的标签，并要求标签部分的结构严格合法（每个 Label 恰好
// 一个名字字段与一个值字段、值是合法 UTF-8、没有别的字段）。
func wireDecodeLabels(t testing.TB, b []byte) []decodedSeries {
	t.Helper()
	var out []decodedSeries
	for _, ts := range rawSeries(t, b) {
		var s decodedSeries
		for len(ts) > 0 {
			num, typ, n := protowire.ConsumeTag(ts)
			if n < 0 {
				t.Fatalf("bad tag in output series")
			}
			m := protowire.ConsumeFieldValue(num, typ, ts[n:])
			if m < 0 {
				t.Fatalf("bad field %d in output series", num)
			}
			switch num {
			case 1:
				if typ != protowire.BytesType {
					t.Fatalf("label field has wire type %d", typ)
				}
				v, _ := protowire.ConsumeBytes(ts[n:])
				s.Labels = append(s.Labels, wireDecodeLabel(t, v))
			case 2, 3, 4:
				s.Raw = append(s.Raw, ts[:n+m])
			default:
				t.Fatalf("output series carries field %d", num)
			}
			ts = ts[n+m:]
		}
		out = append(out, s)
	}
	return out
}

func wireDecodeLabel(t testing.TB, b []byte) tLabel {
	t.Helper()
	var l tLabel
	seen := map[protowire.Number]int{}
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 || typ != protowire.BytesType || (num != 1 && num != 2) {
			t.Fatalf("output label has an unexpected field %d (wire type %d)", num, typ)
		}
		v, m := protowire.ConsumeBytes(b[n:])
		if m < 0 {
			t.Fatalf("output label field %d is truncated", num)
		}
		if !utf8.Valid(v) {
			t.Fatalf("output label field %d is not UTF-8", num)
		}
		seen[num]++
		if num == 1 {
			l.Name = string(v)
		} else {
			l.Value = string(v)
		}
		b = b[n+m:]
	}
	if seen[1] != 1 || seen[2] != 1 {
		t.Fatalf("output label has name x%d, value x%d", seen[1], seen[2])
	}
	return l
}
