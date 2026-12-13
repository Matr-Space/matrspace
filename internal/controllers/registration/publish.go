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
	"crypto/x509"
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"matrspace.com/matrspace/internal/pki"
)

// PKIPublisherName 是公开 PKI 发布任务在登记表与日志里的名字。
const PKIPublisherName = "registration-pki-public"

// errPKINotPublished 表示 matr-pki 里还没有发布平台 PKI（matrctl pki publish 没跑）。
var errPKINotPublished = errors.New("the platform PKI has not been published to the hub (run matrctl pki publish)")

// publishedLabels 是注册控制器写的公开对象上的标签。
var publishedLabels = map[string]string{
	"app.kubernetes.io/part-of":    "matrspace",
	"app.kubernetes.io/managed-by": "matrspace",
}

// PKIPublisher 由 matr-pki 里的根证书（ConfigMap matr-root-ca）与 agent、主机、网关三个中间 CA 派生内核命名空间里
// 公开的 ConfigMap matr-pki-public（多集群规格 MC-02 的落点表、MC-05“公开 PKI”）：
//
//   - trust-bundle.json：信任包（RFC 0002 §4.3；agent 经 /agent/v1/bootstrap 与 /agent/v1/trust 取它）。入口信任锚
//     是平台根，serverIntermediates 列服务端中间 CA，gatewayIntermediates 列网关中间 CA；
//   - agent-intermediates.pem、host-intermediates.pem：网关的 ClientCAs 与机器证书的验证集合；
//   - root.pem：平台根证书（GET /.well-known/matrspace/ingress-ca.crt，决定 K-43）。
//
// 内容变了才升版本：版本取 max(上一版 + 1, 发布时的毫秒时间戳)（pki.NextTrustBundleVersion），所以只增不减，ConfigMap
// 被删掉、改坏或从旧快照恢复之后重新发布的版本也高于 agent 见过的。只有私钥的读者能派生它：网关读不到 matr-pki，
// 这份公开材料是它唯一的来源。
//
// 中间 CA 很少变（v0.6 的 pki rotate 之前只由 matrctl pki publish 写一次），所以按 Interval 轮询，不 watch：注册控制器
// 对 matr-pki 只有按名字的 get，建不了只看这几个名字的 informer。
type PKIPublisher struct {
	// Client 写 matr-pki-public。
	Client client.Client
	// APIReader 不经缓存读 matr-pki 里的对象与 matr-pki-public。
	APIReader client.Reader
	// Namespace 是内核命名空间（matr-pki-public 所在的命名空间）。
	Namespace string
	// Interval 是轮询间隔；为 0 时取 30 秒。
	Interval time.Duration
	// Now 返回当前时刻；为空时用 time.Now。
	Now func() time.Time

	mu sync.Mutex
	// lastVersion 是本进程发布过或见过的最高版本：ConfigMap 被改成更低的版本时，下一版仍高于它。
	lastVersion int64
}

// NeedLeaderElection 让发布只在持有选主 Lease 的副本上运行。
func (p *PKIPublisher) NeedLeaderElection() bool { return true }

// Start 立即发布一次，之后按 Interval 轮询，直到 ctx 结束。
func (p *PKIPublisher) Start(ctx context.Context) error {
	log := logf.FromContext(ctx).WithName(PKIPublisherName)
	interval := p.Interval
	if interval <= 0 {
		interval = 30 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		switch version, changed, err := p.Publish(ctx); {
		case errors.Is(err, errPKINotPublished):
			log.V(1).Info("waiting for the platform PKI", "reason", err.Error())
		case err != nil:
			log.Error(err, "publish matr-pki-public")
		case changed:
			log.Info("published matr-pki-public", "version", version)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// publicPKI 是 matr-pki-public 的内容（版本号之外）。
type publicPKI struct {
	bundle                     pki.TrustBundle
	agentPEM, hostPEM, rootPEM string
}

// Publish 发布一次：返回发布后的版本与这次是否写了 ConfigMap。
func (p *PKIPublisher) Publish(ctx context.Context) (int64, bool, error) {
	want, err := p.desired(ctx)
	if err != nil {
		return 0, false, err
	}
	now := time.Now()
	if p.Now != nil {
		now = p.Now()
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	var cur corev1.ConfigMap
	key := client.ObjectKey{Namespace: p.Namespace, Name: pki.ConfigMapPKIPublic}
	exists := true
	switch err := p.APIReader.Get(ctx, key, &cur); {
	case apierrors.IsNotFound(err):
		exists = false
	case err != nil:
		return 0, false, fmt.Errorf("get %s: %w", key, err)
	}
	prev := p.lastVersion
	if exists {
		if b, err := pki.ParseTrustBundle([]byte(cur.Data[pki.KeyTrustBundle])); err == nil {
			prev = max(prev, b.Version)
			if b.ContentDigest() == want.bundle.ContentDigest() && cur.Data[pki.KeyAgentIntermediates] == want.agentPEM &&
				cur.Data[pki.KeyHostIntermediates] == want.hostPEM && cur.Data[pki.KeyRootPEM] == want.rootPEM {
				p.lastVersion = prev
				return b.Version, false, nil
			}
		}
	}

	b := want.bundle
	b.Version = pki.NextTrustBundleVersion(prev, now)
	if err := b.Validate(); err != nil {
		return 0, false, fmt.Errorf("trust bundle: %w", err)
	}
	raw, err := b.Marshal()
	if err != nil {
		return 0, false, err
	}
	data := map[string]string{
		pki.KeyTrustBundle:        string(raw),
		pki.KeyAgentIntermediates: want.agentPEM,
		pki.KeyHostIntermediates:  want.hostPEM,
		pki.KeyRootPEM:            want.rootPEM,
	}
	if exists {
		cm := cur.DeepCopy()
		cm.Data = data
		cm.Labels = withLabels(cm.Labels)
		// 带读出时的 resourceVersion：另一个副本同时发布时只有一个写得进，另一个下一轮看到内容相同就不再写。
		if err := p.Client.Update(ctx, cm, client.FieldOwner(FieldManager)); err != nil {
			return 0, false, fmt.Errorf("update %s: %w", key, err)
		}
	} else {
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Namespace: p.Namespace, Name: pki.ConfigMapPKIPublic, Labels: maps.Clone(publishedLabels)},
			Data:       data,
		}
		if err := p.Client.Create(ctx, cm, client.FieldOwner(FieldManager)); err != nil {
			return 0, false, fmt.Errorf("create %s: %w", key, err)
		}
	}
	p.lastVersion = b.Version
	return b.Version, true, nil
}

// desired 读 matr-pki 里的公开部分，组装 matr-pki-public 应有的内容。根证书与服务端中间 CA 取自 matr-root-ca（注册
// 控制器读不到 matr-pki-server，hubpki 把服务端中间 CA 的证书一并写在这里）；三个中间 CA 只取证书，并核对它们由
// 这个根签发。主机中间 CA 可以没有（主机注册随生命周期扩展），agent 与网关中间 CA 必须有。
func (p *PKIPublisher) desired(ctx context.Context) (*publicPKI, error) {
	var root corev1.ConfigMap
	key := client.ObjectKey{Namespace: pki.NamespacePKI, Name: pki.ConfigMapRootCA}
	switch err := p.APIReader.Get(ctx, key, &root); {
	case apierrors.IsNotFound(err):
		return nil, fmt.Errorf("%s: %w", key, errPKINotPublished)
	case err != nil:
		return nil, fmt.Errorf("get %s: %w", key, err)
	}
	roots, err := pki.ParseCertsPEM([]byte(root.Data[pki.KeyCACert]))
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", key, pki.KeyCACert, err)
	}
	servers, err := pki.ParseCertsPEM([]byte(root.Data[pki.KeyServerIntermediates]))
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", key, pki.KeyServerIntermediates, err)
	}
	intermediate := func(k pki.Kind, required bool) (*x509.Certificate, error) {
		ca, err := loadCA(ctx, p.APIReader, k)
		switch {
		case errors.Is(err, errCANotPublished) && !required:
			return nil, nil
		case errors.Is(err, errCANotPublished):
			return nil, fmt.Errorf("%w: %w", errPKINotPublished, err)
		case err != nil:
			return nil, err
		}
		for _, r := range roots {
			if ca.Cert.CheckSignatureFrom(r) == nil {
				return ca.Cert, nil
			}
		}
		return nil, fmt.Errorf("the %s intermediate CA is not signed by the root in %s", k, key)
	}
	agent, err := intermediate(pki.KindAgent, true)
	if err != nil {
		return nil, err
	}
	gateway, err := intermediate(pki.KindGateway, true)
	if err != nil {
		return nil, err
	}
	host, err := intermediate(pki.KindHost, false)
	if err != nil {
		return nil, err
	}
	out := &publicPKI{
		bundle:   pki.NewTrustBundle(roots, servers, []*x509.Certificate{gateway}, nil),
		agentPEM: string(pki.EncodeCertsPEM(agent)),
		rootPEM:  string(pki.EncodeCertsPEM(roots...)),
	}
	if host != nil {
		out.hostPEM = string(pki.EncodeCertsPEM(host))
	}
	return out, nil
}

// withLabels 在已有标签上补齐 publishedLabels。
func withLabels(cur map[string]string) map[string]string {
	out := maps.Clone(cur)
	if out == nil {
		out = map[string]string{}
	}
	maps.Copy(out, publishedLabels)
	return out
}
