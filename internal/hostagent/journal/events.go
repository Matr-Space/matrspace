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
	"time"

	"k8s.io/apimachinery/pkg/types"

	"matrspace.com/matrspace/internal/hostagent/state"
)

// 下面是各事件 data 的形状（RFC 0004 §5.8 的事件表）。Append 接受任何能编码为 JSON 对象的值；
// agent 写这些类型，审计的字段因此在一处定义，支持包与人读到的是同一套字段名。

// Op 是 op.start、op.end 与 reject 共同的部分：操作的标识与参数。
type Op struct {
	TaskUID  types.UID       `json:"taskUID,omitempty"`
	Epoch    *state.EpochRef `json:"epoch,omitempty"`
	Sequence int64           `json:"sequence"`
	Type     string          `json:"type"`
	// Semantics 是 Reset 的语义（Reentry、Reclaim）。
	Semantics string `json:"semantics,omitempty"`
	// ParamsSHA256 是操作参数（spec.operation 的规范 JSON）的 SHA-256。
	ParamsSHA256 string `json:"paramsSHA256,omitempty"`
	// Preconditions 是操作带的前置条件。
	Preconditions *state.Binding `json:"preconditions,omitempty"`
	// Origin 是发起者（spec.origin）。
	Origin *Origin `json:"origin,omitempty"`
}

// Origin 是发起操作的对象（HostTask spec.origin）。
type Origin struct {
	Kind      string    `json:"kind"`
	Namespace string    `json:"namespace,omitempty"`
	Name      string    `json:"name"`
	UID       types.UID `json:"uid,omitempty"`
}

// OpStart 是 op.start 的 data。
type OpStart struct {
	Op
	// PreconditionCheck 是前置条件的核对结果（如 "binding"、"pendingBinding"、"none"）。
	PreconditionCheck string    `json:"preconditionCheck,omitempty"`
	StartTime         time.Time `json:"startTime"`
}

// OpEnd 是 op.end 的 data。
type OpEnd struct {
	Op
	// Phase 是结果：Succeeded、Failed、Interrupted。
	Phase string `json:"phase"`
	// Reason 是机器可读的原因。
	Reason    string    `json:"reason,omitempty"`
	Message   string    `json:"message,omitempty"`
	StartTime time.Time `json:"startTime"`
	EndTime   time.Time `json:"endTime"`
	// Summary 是结果摘要（不超过 4 KiB，RFC 0004 §5.5）。
	Summary string `json:"summary,omitempty"`
}

// Reject 是 reject 的 data：本地拒绝的操作及原因（TaskUIDChanged、EpochChanged、NotReleased、
// SequenceRegressed、Stale、Unsupported、DeadlineExceeded、InvalidParameters、StateLost，以及
// 解析契约之外的引导数据、低于已接受版本的清单等）。
type Reject struct {
	Op
	Reason  string `json:"reason"`
	Message string `json:"message,omitempty"`
}

// FileChange 是 file.write 与 file.delete 的 data。
type FileChange struct {
	Path string `json:"path"`
	// Digest 是写入内容的 sha256:<hex>（file.write）。
	Digest string `json:"digest,omitempty"`
	// Mode 是写入的权限（八进制字符串，如 "0644"）。
	Mode string `json:"mode,omitempty"`
	// Op 是来源操作，形如 "<类型>#<序号>"（与安装清单的 Item.Op 相同）。
	Op string `json:"op"`
}

// NetRule 是 net.rule 的 data。
type NetRule struct {
	// Action 是 add 或 delete。
	Action string `json:"action"`
	// Kind 是规则的种类（iptables-chain、nft-table、ip-rule、route-table、link、address 等）。
	Kind string `json:"kind"`
	// Name 是表名、链名、接口名或地址。
	Name string `json:"name"`
	Op   string `json:"op"`
}

// 绑定变化的动作。
const (
	BindingPending     = "pending"
	BindingEstablished = "established"
	BindingCleared     = "cleared"
)

// BindingChange 是 binding 的 data。
type BindingChange struct {
	// Action 是 BindingPending、BindingEstablished 或 BindingCleared。
	Action  string         `json:"action"`
	Binding *state.Binding `json:"binding,omitempty"`
	Op      string         `json:"op"`
}

// 身份与连接事件的种类。
const (
	IdentityEnrolled           = "enrolled"
	IdentityRenewed            = "renewed"
	IdentityHubAddress         = "hub-address"
	IdentityTrustAnchor        = "trust-anchor"
	IdentityTrustBundle        = "trust-bundle"
	IdentityEpochChanged       = "epoch-changed"
	IdentityEpochRegressed     = "epoch-regressed"
	IdentityReleased           = "released"
	IdentityClockSkew          = "clock-skew"
	IdentityConnectionRejected = "connection-rejected"
	IdentityStateLost          = "state-lost"
	IdentityRetired            = "retired"
)

// Identity 是 identity 的 data。
type Identity struct {
	// Kind 是上面的一种。
	Kind string `json:"kind"`
	// Detail 是与种类相关的值（主机 ID、证书序列号与有效期、旧与新的地址或指纹、信任包版本、纪元、
	// 偏差毫秒数、hub 给出的拒绝原因等）。
	Detail map[string]string `json:"detail,omitempty"`
}

// Admin 是 admin 的 data：本机管理员的命令。
type Admin struct {
	// Command 是子命令（如 allow-downgrade）。
	Command string `json:"command"`
	// Detail 是命令的参数与结果。
	Detail map[string]string `json:"detail,omitempty"`
}
