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

package cluster

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
)

// 状态汇总（多集群规格 MC-04 第 7 步；RFC 0002 §8.2）。这里只有纯函数：调谐把读到的对象收进 observation，
// applyStatus 据此改写 Cluster 的 status，便于逐条表驱动测试。集群控制器只写自己的那几种条件；预算条件与
// MCPPolicyApplied 由别的控制器写，这里不碰（ClusterStatus 的说明）。

// identityRecord 是身份 Secret 里一条签发记录中集群控制器用到的字段。记录的格式归注册控制器（多集群规格 MC-05
// 第 8 步：serial、notBefore、notAfter、publicKeySHA256、publicKeyPEM、enrollment、type、issuedAt、
// firstSeenTime），这里只读前三项，多出的字段不管。
type identityRecord struct {
	Serial    string    `json:"serial"`
	NotBefore time.Time `json:"notBefore"`
	NotAfter  time.Time `json:"notAfter"`
}

// parseIdentityRecords 解析身份 Secret 里的签发记录。空值与空数组都是“还没签过”；格式不对、缺序列号或有效期
// 颠倒的记录是错误，不当作没签过：那样会把已入网的集群显示成待入网。
func parseIdentityRecords(data []byte) ([]identityRecord, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	var rs []identityRecord
	if err := json.Unmarshal(data, &rs); err != nil {
		return nil, fmt.Errorf("%s is not a JSON array of records: %w", IdentityRecordsKey, err)
	}
	for i, r := range rs {
		switch {
		case r.Serial == "":
			return nil, fmt.Errorf("record %d has no serial", i)
		case r.NotBefore.IsZero() || r.NotAfter.IsZero():
			return nil, fmt.Errorf("record %d (serial %s) has no validity period", i, r.Serial)
		case !r.NotAfter.After(r.NotBefore):
			return nil, fmt.Errorf("record %d (serial %s) expires before it becomes valid", i, r.Serial)
		}
	}
	return rs, nil
}

// latestRecord 返回生效时间最晚的那条记录，即最近签出的证书。不依赖数组的顺序。
func latestRecord(rs []identityRecord) (identityRecord, bool) {
	if len(rs) == 0 {
		return identityRecord{}, false
	}
	best := rs[0]
	for _, r := range rs[1:] {
		if r.NotBefore.After(best.NotBefore) {
			best = r
		}
	}
	return best, true
}

// hubProbe 是 hub 自身的一次探测（Hub 类型的 Ready 与 ImpersonationReady 的来源，见 Prober）。
type hubProbe struct {
	result Probe
	err    error
}

// observation 是一次调谐读到的、决定 status 的全部输入。
type observation struct {
	now time.Time

	// conflictWith 是声明同一集群 ID 的其他 Cluster；非空时置 ClusterIDConflict。
	conflictWith []string
	// residual 非空时，同名的命名空间属于别的（已删除的）集群，没有清完；值是给人看的说明。
	residual string

	// 以下三项只对非 Hub 类型有意义。
	lease      *coordinationv1.Lease
	records    []identityRecord
	recordsErr error

	report           *clusterv1alpha1.ClusterReport
	awaitingApproval bool

	// probe 只对 Hub 类型：为 nil 表示没有探测器（测试或无 rest 配置）。
	probe *hubProbe
}

// warning 是状态变化时要写的 Warning 事件。
type warning struct {
	reason, message string
}

// conditionSetter 记下本次写的条件，并按 observedGeneration 与统一的时钟写入。
type conditionSetter struct {
	conds *[]metav1.Condition
	gen   int64
	now   metav1.Time
}

func (s conditionSetter) set(typ string, status metav1.ConditionStatus, reason, msg string) {
	meta.SetStatusCondition(s.conds, metav1.Condition{
		Type: typ, Status: status, Reason: reason, Message: msg,
		ObservedGeneration: s.gen, LastTransitionTime: s.now,
	})
}

// applyStatus 按 o 改写 c.Status 里集群控制器负责的部分，返回要写的 Warning 事件（只在条件刚变成告警状态时）。
func applyStatus(c *clusterv1alpha1.Cluster, o observation) []warning {
	before := c.Status.DeepCopy()
	c.Status.ObservedGeneration = c.Generation
	s := conditionSetter{conds: &c.Status.Conditions, gen: c.Generation, now: metav1.NewTime(o.now.Truncate(time.Second))}

	setIDConflict(s, o)
	switch {
	case len(o.conflictWith) > 0:
		// 冲突期间不读命名空间里的对象（脚手架也不再改），其余条件保持上次的值，只把 Ready 置假。
		s.set(clusterv1alpha1.ClusterReady, metav1.ConditionFalse, ReasonDuplicateID, "the clusterID is declared by another Cluster")
	case c.Spec.Type == clusterv1alpha1.ClusterTypeHub:
		applyHubStatus(c, s, o)
	default:
		applyMemberStatus(c, s, o)
	}
	c.Status.Phase = phase(c, o)
	return transitions(before, &c.Status)
}

func setIDConflict(s conditionSetter, o observation) {
	if len(o.conflictWith) > 0 {
		s.set(clusterv1alpha1.ClusterIDConflict, metav1.ConditionTrue, ReasonDuplicateID,
			"the same clusterID is declared by "+strings.Join(o.conflictWith, ", ")+"; the gateway rejects certificates for this ID until only one Cluster declares it")
		return
	}
	s.set(clusterv1alpha1.ClusterIDConflict, metav1.ConditionFalse, ReasonUniqueID, "")
}

// applyHubStatus 写 Hub 类型的状态。hub 没有远端 agent、隧道与 agent 证书：Ready 来自对 hub 自身的探测；
// ImpersonationReady 优先取网关进程内 agent 写进 ClusterReport 的探测结果（决定 K-15），还没有时按版本判断。
func applyHubStatus(c *clusterv1alpha1.Cluster, s conditionSetter, o observation) {
	// hub 没有入网，Registered 只用来报告残留命名空间挡住了脚手架（与其他类型同一个原因）。
	if o.residual != "" {
		s.set(clusterv1alpha1.ClusterRegistered, metav1.ConditionFalse, ReasonResidualNamespace, o.residual)
	} else {
		meta.RemoveStatusCondition(s.conds, clusterv1alpha1.ClusterRegistered)
	}
	if o.probe != nil {
		t := metav1.NewTime(o.now.Truncate(time.Second))
		c.Status.LastProbeTime = &t
		if o.probe.err != nil {
			s.set(clusterv1alpha1.ClusterReady, metav1.ConditionFalse, "ProbeFailed", o.probe.err.Error())
		} else {
			p := o.probe.result
			c.Status.KubernetesVersion, c.Status.NodeCount, c.Status.ReadyNodeCount = p.Version, p.Nodes, p.Ready
			if p.Ready == 0 {
				s.set(clusterv1alpha1.ClusterReady, metav1.ConditionFalse, "NoReadyNodes", fmt.Sprintf("%d/%d nodes ready", p.Ready, p.Nodes))
			} else {
				s.set(clusterv1alpha1.ClusterReady, metav1.ConditionTrue, "Probed", fmt.Sprintf("%d/%d nodes ready", p.Ready, p.Nodes))
			}
		}
	}
	if probe := reportedProbe(o.report); probe != nil {
		setImpersonationFromReport(s, probe)
	} else if o.probe != nil && o.probe.err == nil {
		// 受限 impersonation 自 1.36 起 Beta、默认开启（总体设计术语表）。网关进程内的探测（K-15）接上之前只按版本判断。
		p := o.probe.result
		if p.MinorOkay {
			s.set(clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionTrue, clusterv1alpha1.ImpersonationReasonConstrained,
				"constrained impersonation is enabled by default since Kubernetes 1.36")
		} else {
			s.set(clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionFalse, clusterv1alpha1.ImpersonationReasonConstrainedUnavailable,
				"Kubernetes "+p.Version+" is older than 1.36; the gateway cannot proxy requests (RFC 0001 §9.3)")
		}
	}
	if o.report != nil && o.report.Status.Delivery != nil {
		setDeliveryHeld(s, o.report)
	}
}

// applyMemberStatus 写 Managed 与 SelfBuilt 的状态（多集群规格 MC-04 第 7 步的表）。
func applyMemberStatus(c *clusterv1alpha1.Cluster, s conditionSetter, o observation) {
	latest, registered := latestRecord(o.records)
	switch {
	case o.residual != "":
		s.set(clusterv1alpha1.ClusterRegistered, metav1.ConditionFalse, ReasonResidualNamespace, o.residual)
	case o.recordsErr != nil:
		s.set(clusterv1alpha1.ClusterRegistered, metav1.ConditionFalse, ReasonInvalidRecords, o.recordsErr.Error())
	case registered:
		s.set(clusterv1alpha1.ClusterRegistered, metav1.ConditionTrue, ReasonIssued, "agent certificate "+latest.Serial+" has been issued")
	default:
		s.set(clusterv1alpha1.ClusterRegistered, metav1.ConditionFalse, ReasonNotIssued, "no agent certificate has been issued yet; install the agent with a join token")
	}
	registered = registered && o.recordsErr == nil && o.residual == ""

	connected := setAgentConnected(s, o)
	setTunnelReachable(s, o)
	setCertificate(s, o, latest, registered)
	setReportConditions(c, s, o)

	switch {
	case registered && connected:
		s.set(clusterv1alpha1.ClusterReady, metav1.ConditionTrue, ReasonConnected, "")
	case !registered:
		s.set(clusterv1alpha1.ClusterReady, metav1.ConditionFalse, ReasonNotRegistered, "the agent has not been issued a certificate")
	default:
		s.set(clusterv1alpha1.ClusterReady, metav1.ConditionFalse, ReasonAgentDisconnected, "the agent heartbeat is missing or stale")
	}

	c.Status.Agent = agentStatus(o, latest, registered)
	if r := o.report; r != nil && r.Status.Profile != nil {
		c.Status.KubernetesVersion = r.Status.Profile.KubernetesVersion
		c.Status.NodeCount = r.Status.Profile.Nodes
		c.Status.ReadyNodeCount = r.Status.Profile.ReadyNodes
	}
}

// fromTheFuture 报告成员集群写的时刻 t 是否晚于 hub 的时钟 now 超过 ClockSkewTolerance。这样的时刻不当作新鲜：
// 否则 now.Sub(t) 是负数，永远落在窗口内。
func fromTheFuture(now, t time.Time) bool {
	return t.Sub(now) > ClockSkewTolerance
}

func setAgentConnected(s conditionSetter, o observation) bool {
	var renew *metav1.MicroTime
	if o.lease != nil {
		renew = o.lease.Spec.RenewTime
	}
	switch {
	case renew == nil:
		s.set(clusterv1alpha1.ClusterAgentConnected, metav1.ConditionFalse, ReasonNeverConnected, "the agent has never renewed its heartbeat lease")
		return false
	case fromTheFuture(o.now, renew.Time):
		s.set(clusterv1alpha1.ClusterAgentConnected, metav1.ConditionFalse, ReasonInvalidRenewTime,
			"the heartbeat lease was renewed at "+renew.UTC().Format(time.RFC3339)+", later than the hub's clock ("+
				o.now.UTC().Format(time.RFC3339)+"); the member cluster's clock is wrong or the lease was not written by a healthy agent")
		return false
	case o.now.Sub(renew.Time) <= HeartbeatWindow:
		s.set(clusterv1alpha1.ClusterAgentConnected, metav1.ConditionTrue, ReasonLeaseRenewed, "")
		return true
	default:
		s.set(clusterv1alpha1.ClusterAgentConnected, metav1.ConditionFalse, ReasonLeaseExpired,
			"the heartbeat lease was last renewed at "+renew.UTC().Format(time.RFC3339))
		return false
	}
}

// setTunnelReachable 只作展示：网关的请求路径用自己内存里的会话登记表（决定 K-72）。
func setTunnelReachable(s conditionSetter, o observation) {
	var last *metav1.Time
	if o.report != nil && o.report.Status.Tunnel != nil {
		last = o.report.Status.Tunnel.LastInboundProbeTime
	}
	switch {
	case last == nil:
		s.set(clusterv1alpha1.ClusterTunnelReachable, metav1.ConditionFalse, ReasonNotReported, "the agent has not reported a probe through the tunnel")
	case fromTheFuture(o.now, last.Time):
		s.set(clusterv1alpha1.ClusterTunnelReachable, metav1.ConditionFalse, ReasonInvalidProbeTime,
			"the agent reports a probe through the tunnel at "+last.UTC().Format(time.RFC3339)+", later than the hub's clock ("+
				o.now.UTC().Format(time.RFC3339)+")")
	case o.now.Sub(last.Time) <= TunnelProbeWindow:
		s.set(clusterv1alpha1.ClusterTunnelReachable, metav1.ConditionTrue, ReasonProbeReceived, "")
	default:
		s.set(clusterv1alpha1.ClusterTunnelReachable, metav1.ConditionFalse, ReasonNoRecentProbe,
			"the last probe through the tunnel arrived at "+last.UTC().Format(time.RFC3339))
	}
}

// setCertificate 写 CertificateExpiring 与 CertificateExpired（RFC 0002 §4.4）：依据 hub 一侧的签发记录，不依据
// agent 的上报。剩余不足有效期的三分之一为 Expiring，不足两天为 Critical。
func setCertificate(s conditionSetter, o observation, latest identityRecord, registered bool) {
	if !registered {
		s.set(clusterv1alpha1.ClusterCertificateExpiring, metav1.ConditionFalse, ReasonNoCertificate, "")
		s.set(clusterv1alpha1.ClusterCertificateExpired, metav1.ConditionFalse, ReasonNoCertificate, "")
		return
	}
	notAfter := latest.NotAfter.UTC().Format(time.RFC3339)
	remaining := latest.NotAfter.Sub(o.now)
	validity := latest.NotAfter.Sub(latest.NotBefore)
	switch {
	case remaining <= 0:
		s.set(clusterv1alpha1.ClusterCertificateExpired, metav1.ConditionTrue, ReasonCertificateExpired,
			"agent certificate "+latest.Serial+" expired at "+notAfter+"; recover the agent with a recovery token")
	default:
		s.set(clusterv1alpha1.ClusterCertificateExpired, metav1.ConditionFalse, ReasonCertificateValid, "")
	}
	switch {
	case remaining < CertificateCriticalWindow:
		s.set(clusterv1alpha1.ClusterCertificateExpiring, metav1.ConditionTrue, ReasonCertificateCritical,
			"agent certificate "+latest.Serial+" expires at "+notAfter+" and has not been renewed")
	case remaining < validity/3:
		s.set(clusterv1alpha1.ClusterCertificateExpiring, metav1.ConditionTrue, ReasonCertificateExpiring,
			"agent certificate "+latest.Serial+" expires at "+notAfter)
	default:
		s.set(clusterv1alpha1.ClusterCertificateExpiring, metav1.ConditionFalse, ReasonCertificateValid, "")
	}
}

// setReportConditions 写依据 ClusterReport 的几种条件。没有上报时为 Unknown：上报只进 status，不参与涉及授权的
// 选择（RFC 0002 §5.6），读条件的一方只认 True。
func setReportConditions(c *clusterv1alpha1.Cluster, s conditionSetter, o observation) {
	r := o.report
	if probe := reportedProbe(r); probe != nil {
		setImpersonationFromReport(s, probe)
	} else {
		s.set(clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionUnknown, ReasonNotReported, "the agent has not reported a constrained impersonation probe")
	}

	var agent *clusterv1alpha1.ReportAgent
	if r != nil {
		agent = r.Status.Agent
	}
	if agent == nil || agent.PrivilegeProfile == "" {
		s.set(clusterv1alpha1.ClusterPrivilegeProfileMismatch, metav1.ConditionUnknown, ReasonNotReported, "")
	} else if want := effectiveProfile(c); agent.PrivilegeProfile != want {
		s.set(clusterv1alpha1.ClusterPrivilegeProfileMismatch, metav1.ConditionTrue, ReasonMismatch,
			fmt.Sprintf("the agent reports privilege profile %s, the Cluster asks for %s; system content updates are paused", agent.PrivilegeProfile, want))
	} else {
		s.set(clusterv1alpha1.ClusterPrivilegeProfileMismatch, metav1.ConditionFalse, ReasonMatch, "")
	}

	switch {
	case agent == nil || agent.Contract == 0:
		s.set(clusterv1alpha1.ClusterContractUnsupported, metav1.ConditionUnknown, ReasonNotReported, "")
	case agent.Contract < SupportedContractMin || agent.Contract > SupportedContractMax:
		s.set(clusterv1alpha1.ClusterContractUnsupported, metav1.ConditionTrue, ReasonUnsupported,
			fmt.Sprintf("the agent speaks contract %d; this hub supports %d to %d", agent.Contract, SupportedContractMin, SupportedContractMax))
	default:
		s.set(clusterv1alpha1.ClusterContractUnsupported, metav1.ConditionFalse, ReasonSupported, "")
	}

	if r == nil || r.Status.Delivery == nil {
		s.set(clusterv1alpha1.ClusterDeliveryHeld, metav1.ConditionUnknown, ReasonNotReported, "")
	} else {
		setDeliveryHeld(s, r)
	}

	switch {
	case r == nil:
		s.set(clusterv1alpha1.ClusterAboutAPIConflict, metav1.ConditionUnknown, ReasonNotReported, "")
	case r.Status.AboutAPIConflict:
		s.set(clusterv1alpha1.ClusterAboutAPIConflict, metav1.ConditionTrue, ReasonConflict,
			"the member cluster's About API property cluster.clusterset.k8s.io holds another value; the agent did not overwrite it")
	default:
		s.set(clusterv1alpha1.ClusterAboutAPIConflict, metav1.ConditionFalse, ReasonNoConflict, "")
	}
}

func setDeliveryHeld(s conditionSetter, r *clusterv1alpha1.ClusterReport) {
	d := r.Status.Delivery
	if d.Paused {
		msg := "the agent paused delivery"
		if d.Reason != "" {
			msg += ": " + d.Reason
		}
		s.set(clusterv1alpha1.ClusterDeliveryHeld, metav1.ConditionTrue, ReasonPaused, msg)
		return
	}
	s.set(clusterv1alpha1.ClusterDeliveryHeld, metav1.ConditionFalse, ReasonDelivering, "")
}

func reportedProbe(r *clusterv1alpha1.ClusterReport) *clusterv1alpha1.ConstrainedImpersonationProbe {
	if r == nil || r.Status.Capabilities == nil {
		return nil
	}
	return r.Status.Capabilities.ConstrainedImpersonation
}

// setImpersonationFromReport 按 RFC 0001 §14 的原因写 ImpersonationReady。
func setImpersonationFromReport(s conditionSetter, p *clusterv1alpha1.ConstrainedImpersonationProbe) {
	switch p.Result {
	case clusterv1alpha1.ProbeAvailable:
		s.set(clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionTrue, clusterv1alpha1.ImpersonationReasonConstrained, "")
	case clusterv1alpha1.ProbeUnavailable:
		s.set(clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionFalse, clusterv1alpha1.ImpersonationReasonConstrainedUnavailable, p.Message)
	case clusterv1alpha1.ProbeMisconfigured:
		s.set(clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionFalse, clusterv1alpha1.ImpersonationReasonMisconfigured, p.Message)
	default:
		s.set(clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionUnknown, ReasonNotReported, "unknown probe result "+string(p.Result))
	}
}

// effectiveProfile 是 spec.agent.privilegeProfile 的生效值：不设时是完整档（CRD 默认值）。
func effectiveProfile(c *clusterv1alpha1.Cluster) clusterv1alpha1.PrivilegeProfile {
	if c.Spec.Agent != nil && c.Spec.Agent.PrivilegeProfile != "" {
		return c.Spec.Agent.PrivilegeProfile
	}
	return clusterv1alpha1.PrivilegeProfileFull
}

// agentStatus 汇总 status.agent：版本、契约与持有的公钥集、信任包版本取自上报；证书取自 hub 一侧的签发记录；
// 心跳取自 Lease（RFC 0002 §8.2）。什么都没有时为 nil。renewTime 晚于 hub 的时钟超过 ClockSkewTolerance 时不填
// lastHeartbeatTime：读它算“多久之前”的一方会得到同样的错觉；那个时刻写在 AgentConnected 的说明里。
func agentStatus(o observation, latest identityRecord, registered bool) *clusterv1alpha1.ClusterAgentStatus {
	var a clusterv1alpha1.ClusterAgentStatus
	if o.report != nil && o.report.Status.Agent != nil {
		r := o.report.Status.Agent
		a.Version, a.Contract, a.ReportedPrivilegeProfile = r.Version, r.Contract, r.PrivilegeProfile
		a.JWKSVersion, a.TrustBundleVersion = r.JWKSVersion, r.TrustBundleVersion
	}
	if registered {
		a.CertificateSerial = latest.Serial
		t := metav1.NewTime(latest.NotAfter.Truncate(time.Second))
		a.CertificateNotAfter = &t
	}
	if o.lease != nil && o.lease.Spec.RenewTime != nil && !fromTheFuture(o.now, o.lease.Spec.RenewTime.Time) {
		t := metav1.NewTime(o.lease.Spec.RenewTime.Truncate(time.Second))
		a.LastHeartbeatTime = &t
	}
	if equality.Semantic.DeepEqual(a, clusterv1alpha1.ClusterAgentStatus{}) {
		return nil
	}
	return &a
}

// phase 按 RFC 0002 §8.2 的优先级取第一个成立的：Deleting > Quarantined > CertificateExpired > Enrolling >
// Disconnected > Connected > Pending。Quarantined 依据 hub 恢复后的放行（§12），恢复流程在 v0.6，v0.3.0 不出现。
func phase(c *clusterv1alpha1.Cluster, o observation) clusterv1alpha1.ClusterPhase {
	conds := c.Status.Conditions
	switch {
	case c.DeletionTimestamp != nil:
		return clusterv1alpha1.ClusterPhaseDeleting
	case c.Spec.Type == clusterv1alpha1.ClusterTypeHub:
		// hub 没有入网与证书：探测成功即 Connected。
		if ready := meta.FindStatusCondition(conds, clusterv1alpha1.ClusterReady); ready != nil {
			if ready.Status == metav1.ConditionTrue {
				return clusterv1alpha1.ClusterPhaseConnected
			}
			return clusterv1alpha1.ClusterPhaseDisconnected
		}
		return clusterv1alpha1.ClusterPhasePending
	case meta.IsStatusConditionTrue(conds, clusterv1alpha1.ClusterCertificateExpired):
		return clusterv1alpha1.ClusterPhaseCertificateExpired
	case o.awaitingApproval:
		return clusterv1alpha1.ClusterPhaseEnrolling
	}
	registered := meta.IsStatusConditionTrue(conds, clusterv1alpha1.ClusterRegistered)
	switch {
	case registered && meta.IsStatusConditionTrue(conds, clusterv1alpha1.ClusterAgentConnected):
		return clusterv1alpha1.ClusterPhaseConnected
	case registered:
		return clusterv1alpha1.ClusterPhaseDisconnected
	default:
		return clusterv1alpha1.ClusterPhasePending
	}
}

// transitions 找出刚变成告警状态的条件，返回要写的 Warning 事件：证书进入 Critical、档位不一致、ID 冲突、残留
// 命名空间挡住注册。每次重排都会重算条件，只在变化的那一次写事件。
func transitions(before, after *clusterv1alpha1.ClusterStatus) []warning {
	var out []warning
	for _, w := range []struct {
		typ    string
		status metav1.ConditionStatus
		reason string
	}{
		{clusterv1alpha1.ClusterCertificateExpiring, metav1.ConditionTrue, ReasonCertificateCritical},
		{clusterv1alpha1.ClusterCertificateExpired, metav1.ConditionTrue, ReasonCertificateExpired},
		{clusterv1alpha1.ClusterPrivilegeProfileMismatch, metav1.ConditionTrue, ReasonMismatch},
		{clusterv1alpha1.ClusterIDConflict, metav1.ConditionTrue, ReasonDuplicateID},
		{clusterv1alpha1.ClusterRegistered, metav1.ConditionFalse, ReasonResidualNamespace},
	} {
		now := meta.FindStatusCondition(after.Conditions, w.typ)
		if now == nil || now.Status != w.status || now.Reason != w.reason {
			continue
		}
		if old := meta.FindStatusCondition(before.Conditions, w.typ); old != nil && old.Status == w.status && old.Reason == w.reason {
			continue
		}
		out = append(out, warning{reason: w.reason, message: now.Message})
	}
	return out
}

// statusEqual 判断两份 status 是否只差在粗粒度的时间上：lastProbeTime 与 status.agent.lastHeartbeatTime 的变化
// 不到 coarseStatusTime 时不算变化，免得每次重排都写 etcd。调用方据此决定写不写；要写时 next 里的这两项已换回
// 旧值，所以它们在 status 里的精度是 coarseStatusTime（是否在线看 AgentConnected 条件，它每次都按 Lease 重算）。
func statusEqual(prev, next *clusterv1alpha1.ClusterStatus) bool {
	carryCoarse(&prev.LastProbeTime, &next.LastProbeTime)
	if prev.Agent != nil && next.Agent != nil {
		carryCoarse(&prev.Agent.LastHeartbeatTime, &next.Agent.LastHeartbeatTime)
	}
	return equality.Semantic.DeepEqual(prev, next)
}

func carryCoarse(prev, next **metav1.Time) {
	if *prev == nil || *next == nil {
		return
	}
	if d := (*next).Sub((*prev).Time); d >= 0 && d < coarseStatusTime {
		*next = (*prev).DeepCopy()
	}
}

// errNoIdentitySecret 表示身份 Secret 不在：脚手架还没建好，或被删了。
var errNoIdentitySecret = errors.New("identity secret " + clusterv1alpha1.AgentIdentitySecret + " is missing")
