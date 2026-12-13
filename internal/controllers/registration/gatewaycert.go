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

package registration

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"maps"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/recorder"

	"matrspace.com/matrspace/internal/pki"
)

// GatewayCertRotatorName 是隧道客户端证书轮换任务在登记表与日志里的名字。
const GatewayCertRotatorName = "registration-gateway-cert"

// GatewayCertRotator 签发并轮换网关的隧道客户端证书 matr-gateway-certs/matr-gateway-tunnel-tls（RFC 0002 §4.3 证书表；
// 多集群规格 MC-05“网关证书”）：网关中间 CA 签发，URI matr:gateway，30 天；剩一半时换新（新私钥），网关各副本热加载、
// 共用一张；剩不足三分之一仍未换成时写 Warning 事件。证书同时带服务端认证：网关副本之间拿它做双向 TLS（决定 K-75）。
//
// 半衰期与告警线按证书自己的 NotBefore、NotAfter 算，测试构建里压缩过的有效期因此不用再换算（internal/timescale）。
type GatewayCertRotator struct {
	// Client 写证书 Secret。
	Client client.Client
	// APIReader 不经缓存读证书 Secret 与网关中间 CA：注册控制器对这两个 Secret 都只有按名字的权限。
	APIReader client.Reader
	// Recorder 写 Warning 事件；为空时不写。
	Recorder recorder.EventRecorder
	// Interval 是两次检查之间的最长间隔；为 0 时取 1 小时。证书离换新点更近时提前检查。
	Interval time.Duration
	// Now 返回当前时刻；为空时用 time.Now。
	Now func() time.Time
}

// NeedLeaderElection 让轮换只在持有选主 Lease 的副本上运行。
func (g *GatewayCertRotator) NeedLeaderElection() bool { return true }

// Start 立即检查一次，之后在证书的换新点或 Interval（取早者）再查，出错时一分钟后重试，直到 ctx 结束。
func (g *GatewayCertRotator) Start(ctx context.Context) error {
	log := logf.FromContext(ctx).WithName(GatewayCertRotatorName)
	interval := g.Interval
	if interval <= 0 {
		interval = time.Hour
	}
	for {
		next, err := g.Rotate(ctx)
		switch {
		case errors.Is(err, errCANotPublished):
			log.V(1).Info("waiting for the gateway intermediate CA", "reason", err.Error())
			next = caRetry
		case err != nil:
			log.Error(err, "rotate the gateway tunnel certificate")
			next = caRetry
		}
		timer := time.NewTimer(min(max(next, time.Second), interval))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

// tunnelCertState 是现有证书的判定结果。
type tunnelCertState struct {
	// usable 为真表示证书由当前网关中间 CA 签发、身份是 matr:gateway、私钥成对、此刻在有效期内。
	usable bool
	// renewAt 是换新点（剩一半）；warnAt 是告警线（剩三分之一）。叶子解析得出就有，与签发者对不对无关：
	// 网关此刻用的就是这张，它快到期而换不成时要告警。
	renewAt, warnAt time.Time
	problem         string
}

// assessTunnelCert 判定 Secret s 里的隧道客户端证书；ca 为空（网关中间 CA 读不出）时只算时间点，不判定可用。
func assessTunnelCert(s *corev1.Secret, ca *pki.CA, now time.Time) tunnelCertState {
	certPEM, keyPEM := s.Data[pki.KeyTLSCert], s.Data[pki.KeyTLSKey]
	certs, err := pki.ParseCertsPEM(certPEM)
	if err != nil {
		return tunnelCertState{problem: err.Error()}
	}
	leaf := certs[0]
	life := leaf.NotAfter.Sub(leaf.NotBefore)
	st := tunnelCertState{
		renewAt: leaf.NotBefore.Add(life / 2),
		warnAt:  leaf.NotAfter.Add(-life / 3),
	}
	switch {
	case ca == nil:
		st.problem = "the gateway intermediate CA is unavailable"
	case leaf.CheckSignatureFrom(ca.Cert) != nil:
		st.problem = "not issued by the current gateway intermediate CA"
	case !isGatewayIdentity(leaf):
		st.problem = "not a matr:gateway certificate"
	case func() bool { _, err := tls.X509KeyPair(certPEM, keyPEM); return err != nil }():
		st.problem = "certificate and key do not form a pair"
	case now.Before(leaf.NotBefore):
		st.problem = "not yet valid"
	case !now.Before(leaf.NotAfter):
		st.problem = "expired"
	default:
		st.usable = true
	}
	return st
}

func isGatewayIdentity(c *x509.Certificate) bool {
	kind, _, err := pki.IdentityFromCert(c)
	return err == nil && kind == pki.KindGateway
}

// Rotate 检查一次，必要时签发新证书；返回距下一次检查的时长。
func (g *GatewayCertRotator) Rotate(ctx context.Context) (time.Duration, error) {
	log := logf.FromContext(ctx).WithName(GatewayCertRotatorName)
	now := time.Now()
	if g.Now != nil {
		now = g.Now()
	}
	var s corev1.Secret
	key := client.ObjectKey{Namespace: pki.NamespaceGatewayCerts, Name: pki.SecretGatewayTunnelTLS}
	exists := true
	switch err := g.APIReader.Get(ctx, key, &s); {
	case apierrors.IsNotFound(err):
		exists = false
	case err != nil:
		return 0, fmt.Errorf("get %s: %w", key, err)
	}

	ca, caErr := loadCA(ctx, g.APIReader, pki.KindGateway)
	var st tunnelCertState
	if exists {
		st = assessTunnelCert(&s, ca, now) // ca 读不出时为 nil，只算时间点
		if st.usable && now.Before(st.renewAt) {
			return st.renewAt.Sub(now), nil
		}
	}
	var leaf *x509.Certificate
	err := caErr
	if err == nil {
		leaf, err = g.issue(ctx, key, &s, exists, ca, now)
	}
	if err != nil {
		if exists && !st.warnAt.IsZero() && !now.Before(st.warnAt) && g.Recorder != nil {
			g.Recorder.Eventf(&s, nil, corev1.EventTypeWarning, EventTunnelCertNotRenewed, "Rotate",
				"the gateway tunnel certificate has less than a third of its lifetime left and could not be renewed: %v", err)
		}
		return 0, err
	}
	reason := "missing"
	switch {
	case st.problem != "":
		reason = st.problem
	case exists:
		reason = "past half of its lifetime"
	}
	log.Info("issued the gateway tunnel certificate", "reason", reason, "notAfter", leaf.NotAfter)
	return leaf.NotBefore.Add(leaf.NotAfter.Sub(leaf.NotBefore) / 2).Sub(now), nil
}

// issue 签一张新的隧道客户端证书（新私钥）写进 Secret，返回新证书。已有 Secret 时带 resourceVersion 更新。
func (g *GatewayCertRotator) issue(ctx context.Context, key client.ObjectKey, cur *corev1.Secret, exists bool, ca *pki.CA, now time.Time) (*x509.Certificate, error) {
	leaf, err := pki.IssueLeaf(ca, pki.GatewayTunnelTemplate(), now)
	if err != nil {
		return nil, fmt.Errorf("sign the gateway tunnel certificate: %w", err)
	}
	data, err := pki.LeafSecretData(leaf, ca.Chain[len(ca.Chain)-1])
	if err != nil {
		return nil, err
	}
	if exists && cur.Type == corev1.SecretTypeTLS {
		s := cur.DeepCopy()
		s.Data = data
		s.Labels = withLabels(s.Labels)
		if err := g.Client.Update(ctx, s, client.FieldOwner(FieldManager)); err != nil {
			return nil, fmt.Errorf("update %s: %w", key, err)
		}
		return leaf.Cert, nil
	}
	if exists {
		// type 不能改，换掉要先删；注册控制器对这个 Secret 没有 delete 权限（多集群规格 MC-03 按最小权限只给
		// create、get、update），由人删掉后重建。
		return nil, fmt.Errorf("%s has type %s, want %s; delete it and the controller recreates it", key, cur.Type, corev1.SecretTypeTLS)
	}
	s := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name, Labels: maps.Clone(publishedLabels)},
		Type:       corev1.SecretTypeTLS,
		Data:       data,
	}
	if err := g.Client.Create(ctx, s, client.FieldOwner(FieldManager)); err != nil {
		return nil, fmt.Errorf("create %s: %w", key, err)
	}
	return leaf.Cert, nil
}
