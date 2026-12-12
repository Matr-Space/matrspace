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

package journal

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// Event 是记录的事件类型。
type Event string

// 事件（RFC 0004 §5.8 的事件表；实现规格 lifecycle §9.2.3）。
const (
	// EventOpStart 是操作开始（含收到）：序号、类型、参数的 SHA-256、前置条件与核对结果、发起者。
	EventOpStart Event = "op.start"
	// EventOpEnd 是操作结束：结果、原因、开始与结束时间、结果摘要。
	EventOpEnd Event = "op.end"
	// EventFileWrite 是操作写入的文件：路径与 digest。
	EventFileWrite Event = "file.write"
	// EventFileDelete 是操作删除的文件。
	EventFileDelete Event = "file.delete"
	// EventNetRule 是网络规则的变更：表名或链名。
	EventNetRule Event = "net.rule"
	// EventBinding 是绑定变化：待定、建立、解除（集群 ID、Machine UID、节点名）。
	EventBinding Event = "binding"
	// EventIdentity 是身份与连接：入网、证书轮换、hub 地址与信任锚指纹变化、信任包版本变化、hub
	// 纪元变化与放行、时钟偏差超限、hub 拒绝连接的原因、状态文件丢失。
	EventIdentity Event = "identity"
	// EventReject 是本地拒绝：拒绝的操作及原因。
	EventReject Event = "reject"
	// EventAdmin 是本机管理员经本地命令做的、影响判定的事（例如 allow-downgrade：RFC 0004 §7.3
	// 第 3 步，降级许可只来自本机管理员，这件事本身要留痕）。
	EventAdmin Event = "admin"
	// EventTruncated 只由本包写：截断或修复的说明。
	EventTruncated Event = "truncated"
)

// Events 是调用方可以写的事件；EventTruncated 不在其中。
var Events = []Event{EventOpStart, EventOpEnd, EventFileWrite, EventFileDelete, EventNetRule, EventBinding, EventIdentity, EventReject, EventAdmin}

// GenesisHash 是第一条记录的 prev。
const GenesisHash = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

// MaxRecordBytes 是一条记录（一行，含换行）的上限。操作的结果摘要不超过 4 KiB（RFC 0004 §5.5），
// 一条记录不应接近这个值；上限让读尾部、写 journald 都有界。
const MaxRecordBytes = 32 << 10

// Record 是一条审计记录。
type Record struct {
	Seq   int64           `json:"seq"`
	Time  time.Time       `json:"time"`
	Prev  string          `json:"prev"`
	Event Event           `json:"event"`
	Data  json.RawMessage `json:"data"`
}

// hashedRecord 是参与哈希的部分：Record 去掉 prev，字段顺序不变。
type hashedRecord struct {
	Seq   int64           `json:"seq"`
	Time  time.Time       `json:"time"`
	Event Event           `json:"event"`
	Data  json.RawMessage `json:"data"`
}

// Checkpoint 是链上一点：一条记录的序号与哈希。agent 随心跳上报最新的一个。
type Checkpoint struct {
	Seq  int64  `json:"seq"`
	Hash string `json:"hash"`
}

// recordHash 返回记录的哈希：SHA-256(prev ‖ 去掉 prev 的规范 JSON)。prev 定长（sha256: 加 64 位
// 十六进制），所以直接拼接没有歧义。记录只来自 parseRecord 与 build，Data 都已校验是合法 JSON。
func recordHash(r *Record) (string, error) {
	b, err := json.Marshal(hashedRecord{Seq: r.Seq, Time: r.Time, Event: r.Event, Data: r.Data})
	if err != nil {
		return "", fmt.Errorf("journal: encode record %d: %w", r.Seq, err)
	}
	h := sha256.New()
	_, _ = io.WriteString(h, r.Prev)
	_, _ = h.Write(b)
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

var (
	hashRE  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	eventRE = regexp.MustCompile(`^[a-z]+(\.[a-z]+)*$`)
)

// encodeLine 返回记录的规范编码（不含换行）。
func encodeLine(r *Record) ([]byte, error) {
	return json.Marshal(r)
}

// parseRecord 严格解析一行（不含换行）：未知字段、缺字段、非规范的写法都算错。
func parseRecord(line []byte) (*Record, error) {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	var r Record
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data after the record")
	}
	switch {
	case r.Seq < 1:
		return nil, fmt.Errorf("seq %d < 1", r.Seq)
	case !hashRE.MatchString(r.Prev):
		return nil, fmt.Errorf("prev %q is not sha256:<hex>", r.Prev)
	case !eventRE.MatchString(string(r.Event)):
		return nil, fmt.Errorf("event %q", r.Event)
	case len(r.Data) == 0 || r.Data[0] != '{':
		return nil, errors.New("data is not a JSON object")
	case r.Time.IsZero():
		return nil, errors.New("time is zero")
	}
	canon, err := encodeLine(&r)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(canon, line) {
		return nil, errors.New("not in canonical form")
	}
	return &r, nil
}

// parseWithHash 解析一行并算出它的哈希。
func parseWithHash(line []byte) (*Record, string, error) {
	r, err := parseRecord(line)
	if err != nil {
		return nil, "", err
	}
	h, err := recordHash(r)
	if err != nil {
		return nil, "", err
	}
	return r, h, nil
}

// encodeData 把调用方的 data 编码成 JSON 对象；nil 编为 {}。
func encodeData(data any) (json.RawMessage, error) {
	if data == nil {
		return json.RawMessage(`{}`), nil
	}
	b, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("journal: encode data: %w", err)
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, b); err != nil {
		return nil, fmt.Errorf("journal: encode data: %w", err)
	}
	b = buf.Bytes()
	if len(b) == 0 || b[0] != '{' {
		return nil, fmt.Errorf("journal: data must encode to a JSON object, got %s", truncate(string(b), 32))
	}
	return b, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}
