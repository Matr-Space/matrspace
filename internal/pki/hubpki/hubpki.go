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

// Package hubpki 把 hub 主机上的 PKI 目录写进 hub（matrctl pki publish，决定 K-48）：
//
//   - matr-pki 里的 matr-ca-agent、matr-ca-host、matr-ca-gateway，matr-pki-server 里的 matr-ca-server，
//     matr-pki-ext 里的 matr-ca-ext（中间 CA，type kubernetes.io/tls，另带 ca.crt 为根）；
//   - matr-pki-server 里的 matr-ingress-tls 与 matr-registry-tls（服务端证书，tls.crt 为叶子加服务端中间 CA）；
//   - matr-pki 里的 ConfigMap matr-root-ca（根证书与服务端中间 CA 的证书；注册控制器由它与三个中间 CA 派生
//     matr-pki-public）。
//
// 根 CA 的私钥从不写进 hub（RFC 0002 §4.3）。目录是这些对象的来源：已有的中间 CA 与目录里的不同时拒绝覆盖
// （覆盖会让已签出的 agent 证书全部失效，中间 CA 的换发走 v0.6 的 pki rotate）；根证书只允许换成同一公钥的
// 重签版本（决定 K-70）；服务端证书按目录里的更新（续签），但只接受 hub 里那一套根与服务端中间 CA 签出的。
package hubpki

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"maps"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"matrspace.com/matrspace/internal/pki"
)

// Action 是对一个对象做了什么。
type Action string

const (
	Created   Action = "created"
	Updated   Action = "updated"
	Unchanged Action = "unchanged"
)

// Result 是一个对象的发布结果。
type Result struct {
	Kind      string // Secret 或 ConfigMap
	Namespace string
	Name      string
	Action    Action
}

func (r Result) String() string {
	return fmt.Sprintf("%s %s/%s: %s", r.Kind, r.Namespace, r.Name, r.Action)
}

// ErrConflict 表示 hub 里已有的对象与目录里的不是同一个 CA，拒绝覆盖。
var ErrConflict = errors.New("conflicts with the object already in the hub")

// ErrNotPublished 表示 hub 里还没有平台 PKI（单独续签服务端证书之前要先 pki publish）。
var ErrNotPublished = errors.New("the platform PKI has not been published to the hub; run matrctl pki publish first")

// 发布出去的对象都带这两个标签，便于查找与支持包采集。
var labels = map[string]string{
	"app.kubernetes.io/part-of":    "matrspace",
	"app.kubernetes.io/managed-by": "matrctl",
}

// Publish 把 m 写进 hub。五个中间 CA 必须都在；服务端证书有几张写几张。
//
// 分两步：先读出全部目标对象并逐个核对（命名空间都已存在、没有与目录冲突的对象），任何一项不过都在写入
// 之前报错；核对都过了才创建或更新。命名空间由内核 chart 建（templates/namespaces.yaml）。
func Publish(ctx context.Context, c client.Client, m *pki.Material) ([]Result, error) {
	var missing []pki.Kind
	for _, k := range pki.Kinds {
		if m.Intermediates[k] == nil {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("the PKI directory lacks intermediate CAs %v; run matrctl pki init first", missing)
	}
	if err := requireNamespaces(ctx, c, pki.NamespacePKI, pki.NamespacePKIServer, pki.NamespacePKIExt); err != nil {
		return nil, err
	}
	root, server := m.Root.Cert, m.Intermediates[pki.KindServer].Cert
	var ops []op
	for _, k := range pki.Kinds {
		ns, name := pki.CASecret(k)
		data, err := pki.CASecretData(m.Intermediates[k])
		if err != nil {
			return nil, err
		}
		ops = append(ops, caSecretOp(ns, name, data))
	}
	for _, x := range []struct {
		leaf *pki.Leaf
		name string
	}{{m.Ingress, pki.SecretIngressTLS}, {m.Registry, pki.SecretRegistryTLS}} {
		if x.leaf == nil {
			continue
		}
		o, err := leafSecretOp(x.name, x.leaf, root)
		if err != nil {
			return nil, err
		}
		ops = append(ops, o)
	}
	ops = append(ops, rootConfigMapOp(root, server))
	return apply(ctx, c, ops)
}

// PublishIngress 只写入口证书 matr-pki-server/matr-ingress-tls（续签命令 pki ingress-cert --kubeconfig）。
// root 是本地目录里的根；叶子还必须属于 hub 里的那一套 PKI，见 checkHubPKI。
func PublishIngress(ctx context.Context, c client.Client, l *pki.Leaf, root *x509.Certificate) (Result, error) {
	return publishLeaf(ctx, c, pki.SecretIngressTLS, l, root)
}

// PublishRegistry 只写仓库证书 matr-pki-server/matr-registry-tls（续签命令 pki registry-cert --kubeconfig）。
func PublishRegistry(ctx context.Context, c client.Client, l *pki.Leaf, root *x509.Certificate) (Result, error) {
	return publishLeaf(ctx, c, pki.SecretRegistryTLS, l, root)
}

func publishLeaf(ctx context.Context, c client.Client, name string, l *pki.Leaf, root *x509.Certificate) (Result, error) {
	if err := requireNamespaces(ctx, c, pki.NamespacePKIServer); err != nil {
		return Result{}, err
	}
	o, err := leafSecretOp(name, l, root)
	if err != nil {
		return Result{}, err
	}
	if err := checkHubPKI(ctx, c, l, root); err != nil {
		return Result{}, fmt.Errorf("refusing to write %s/%s: %w", pki.NamespacePKIServer, name, err)
	}
	out, err := apply(ctx, c, []op{o})
	if err != nil {
		return Result{}, err
	}
	return out[0], nil
}

// RootCA 读 hub 里的根证书（ConfigMap matr-pki/matr-root-ca），供 pki fingerprint --kubeconfig 用。
func RootCA(ctx context.Context, c client.Client) (*x509.Certificate, error) {
	var cm corev1.ConfigMap
	if err := c.Get(ctx, client.ObjectKey{Namespace: pki.NamespacePKI, Name: pki.ConfigMapRootCA}, &cm); err != nil {
		return nil, fmt.Errorf("read ConfigMap %s/%s: %w", pki.NamespacePKI, pki.ConfigMapRootCA, err)
	}
	certs, err := pki.ParseCertsPEM([]byte(cm.Data[pki.KeyCACert]))
	if err != nil {
		return nil, fmt.Errorf("ConfigMap %s/%s: %w", pki.NamespacePKI, pki.ConfigMapRootCA, err)
	}
	return certs[0], nil
}

// checkHubPKI 核对要单独写进 hub 的服务端证书属于 hub 里的那一套 PKI：root 与 hub 的根（ConfigMap
// matr-pki/matr-root-ca）是同一把公钥，叶子随附的中间 CA 正是 hub 的服务端中间 CA（matr-pki-server/matr-ca-server）。
//
// 只核对叶子链得到调用方给的 root 不够：续签命令在 --dir 指错的空目录里会生成一套新的根与服务端中间 CA，
// 叶子链得到它自己的根，却会换掉 hub 的入口证书，钉住入口指纹的 agent 与导入过 ca.crt 的浏览器都连不上。
// Publish 不需要它：那里中间 CA 与根的对象一起核对，任何一个与 hub 不同都整体不写。
func checkHubPKI(ctx context.Context, c client.Client, l *pki.Leaf, root *x509.Certificate) error {
	hubRoot, err := RootCA(ctx, c)
	switch {
	case apierrors.IsNotFound(err):
		return fmt.Errorf("%w (ConfigMap %s/%s not found)", ErrNotPublished, pki.NamespacePKI, pki.ConfigMapRootCA)
	case err != nil:
		return err
	case pki.SPKIFingerprint(hubRoot) != pki.SPKIFingerprint(root):
		return fmt.Errorf("%w: the certificate chains to root %s, but the hub's root is %s; point --dir at the PKI "+
			"directory that was published to this hub", ErrConflict, pki.SPKIFingerprint(root), pki.SPKIFingerprint(hubRoot))
	}
	ns, name := pki.CASecret(pki.KindServer)
	var s corev1.Secret
	err = c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &s)
	switch {
	case apierrors.IsNotFound(err):
		return fmt.Errorf("%w (Secret %s/%s not found)", ErrNotPublished, ns, name)
	case err != nil:
		return fmt.Errorf("read Secret %s/%s: %w", ns, name, err)
	}
	certs, err := pki.ParseCertsPEM(s.Data[pki.KeyTLSCert])
	if err != nil {
		return fmt.Errorf("%w: Secret %s/%s: its %s cannot be parsed (%w)", ErrConflict, ns, name, pki.KeyTLSCert, err)
	}
	if !l.Chain[0].Equal(certs[0]) {
		return fmt.Errorf("%w: the certificate is issued by server intermediate CA serial %x, but the hub's %s/%s is serial %x",
			ErrConflict, l.Chain[0].SerialNumber, ns, name, certs[0].SerialNumber)
	}
	return nil
}

func requireNamespaces(ctx context.Context, c client.Client, names ...string) error {
	var missing []string
	for _, n := range names {
		var ns corev1.Namespace
		err := c.Get(ctx, client.ObjectKey{Name: n}, &ns)
		switch {
		case apierrors.IsNotFound(err):
			missing = append(missing, n)
		case err != nil:
			return fmt.Errorf("read namespace %s: %w", n, err)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("namespaces %v do not exist yet; install the matrspace chart (namespaces.create=true) "+
			"or create them first", missing)
	}
	return nil
}

// op 是对一个对象的写入：desired 是要写成的样子，check 核对 hub 里已有的那个能不能被它替换。
type op struct {
	desired client.Object
	check   func(cur client.Object) error
	// same 报告已有对象的内容已经与 desired 相同（标签另行比较）。
	same func(cur client.Object) bool
	// copyInto 把 desired 的内容写进已有对象，保留它的其余字段（resourceVersion 等）。
	copyInto func(cur client.Object)
}

func kindOf(o client.Object) string {
	if _, ok := o.(*corev1.ConfigMap); ok {
		return "ConfigMap"
	}
	return "Secret"
}

// apply 先读出并核对全部对象，全部通过后才逐个创建或更新。
func apply(ctx context.Context, c client.Client, ops []op) ([]Result, error) {
	current := make([]client.Object, len(ops))
	for i, o := range ops {
		// 读进一个空对象：解码进带内容的对象时 map 字段会与旧内容合并。
		var cur client.Object = &corev1.Secret{}
		if _, ok := o.desired.(*corev1.ConfigMap); ok {
			cur = &corev1.ConfigMap{}
		}
		err := c.Get(ctx, client.ObjectKeyFromObject(o.desired), cur)
		switch {
		case apierrors.IsNotFound(err):
			continue
		case err != nil:
			return nil, fmt.Errorf("read %s %s: %w", kindOf(o.desired), client.ObjectKeyFromObject(o.desired), err)
		}
		if err := o.check(cur); err != nil {
			return nil, fmt.Errorf("%s %s: %w", kindOf(o.desired), client.ObjectKeyFromObject(o.desired), err)
		}
		current[i] = cur
	}
	out := make([]Result, 0, len(ops))
	for i, o := range ops {
		key := client.ObjectKeyFromObject(o.desired)
		res := Result{Kind: kindOf(o.desired), Namespace: key.Namespace, Name: key.Name}
		cur := current[i]
		switch {
		case cur == nil:
			if err := c.Create(ctx, o.desired); err != nil {
				return out, fmt.Errorf("create %s %s: %w", res.Kind, key, err)
			}
			res.Action = Created
		case o.same(cur) && hasLabels(cur.GetLabels()):
			res.Action = Unchanged
		default:
			o.copyInto(cur)
			cur.SetLabels(withLabels(cur.GetLabels()))
			if err := c.Update(ctx, cur); err != nil {
				return out, fmt.Errorf("update %s %s: %w", res.Kind, key, err)
			}
			res.Action = Updated
		}
		out = append(out, res)
	}
	return out, nil
}

func tlsSecretOp(ns, name string, data map[string][]byte, check func(*corev1.Secret) error) op {
	desired := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Labels: maps.Clone(labels)},
		Type:       corev1.SecretTypeTLS,
		Data:       data,
	}
	return op{
		desired: desired,
		check: func(cur client.Object) error {
			s := cur.(*corev1.Secret)
			if s.Type != corev1.SecretTypeTLS {
				return fmt.Errorf("%w: type is %q, want %q", ErrConflict, s.Type, corev1.SecretTypeTLS)
			}
			return check(s)
		},
		same:     func(cur client.Object) bool { return maps.EqualFunc(cur.(*corev1.Secret).Data, data, bytes.Equal) },
		copyInto: func(cur client.Object) { cur.(*corev1.Secret).Data = data },
	}
}

// caSecretOp 写中间 CA 的 Secret。已有的必须是同一张中间 CA 证书；只允许换掉随附的根证书（根重签）或私钥的
// 编码。覆盖成另一个中间 CA 会让它签出的证书全部失效，换发走 v0.6 的 pki rotate。
func caSecretOp(ns, name string, data map[string][]byte) op {
	want, _ := pki.ParseCertsPEM(data[pki.KeyTLSCert])
	return tlsSecretOp(ns, name, data, func(cur *corev1.Secret) error {
		curCerts, err := pki.ParseCertsPEM(cur.Data[pki.KeyTLSCert])
		if err != nil {
			return fmt.Errorf("%w: its %s cannot be parsed (%w)", ErrConflict, pki.KeyTLSCert, err)
		}
		if !curCerts[0].Equal(want[0]) {
			return fmt.Errorf("%w: it holds a different intermediate CA (serial %x, local serial %x); "+
				"intermediate CAs are rotated with matrctl pki rotate (v0.6), not overwritten",
				ErrConflict, curCerts[0].SerialNumber, want[0].SerialNumber)
		}
		return nil
	})
}

// leafSecretOp 写服务端证书的 Secret：续签时直接替换。
func leafSecretOp(name string, l *pki.Leaf, root *x509.Certificate) (op, error) {
	if len(l.Chain) == 0 {
		return op{}, fmt.Errorf("%s: certificate has no intermediate CA attached", name)
	}
	if err := l.Chain[0].CheckSignatureFrom(root); err != nil {
		return op{}, fmt.Errorf("%s: certificate does not chain to the root CA: %w", name, err)
	}
	data, err := pki.LeafSecretData(l, root)
	if err != nil {
		return op{}, err
	}
	return tlsSecretOp(pki.NamespacePKIServer, name, data, func(*corev1.Secret) error { return nil }), nil
}

// rootConfigMapOp 写 matr-pki/matr-root-ca：ca.crt 为根，server-intermediates.pem 为服务端中间 CA 的证书（注册
// 控制器由它填信任包的 serverIntermediates，见 pki.ConfigMapRootCA）。已有的根必须是同一把公钥（SPKI 指纹相同）：
// 根的更换是 v0.6 的三阶段流程（RFC 0002 §4.7），这里只接受同一私钥的重签（决定 K-70）。服务端中间 CA 不在这里
// 核对：同一次 Publish 里 matr-ca-server 的核对已经要求它与 hub 里的相同。
func rootConfigMapOp(root, server *x509.Certificate) op {
	data := map[string]string{
		pki.KeyCACert:              string(pki.EncodeCertsPEM(root)),
		pki.KeyServerIntermediates: string(pki.EncodeCertsPEM(server)),
	}
	desired := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: pki.NamespacePKI, Name: pki.ConfigMapRootCA, Labels: maps.Clone(labels)},
		Data:       data,
	}
	return op{
		desired: desired,
		check: func(cur client.Object) error {
			certs, err := pki.ParseCertsPEM([]byte(cur.(*corev1.ConfigMap).Data[pki.KeyCACert]))
			if err != nil {
				return fmt.Errorf("%w: its %s cannot be parsed (%w)", ErrConflict, pki.KeyCACert, err)
			}
			if pki.SPKIFingerprint(certs[0]) != pki.SPKIFingerprint(root) {
				return fmt.Errorf("%w: it holds a different root CA (%s, local %s); replacing the root is the staged "+
					"root rotation of RFC 0002 §4.7 (v0.6)", ErrConflict, pki.SPKIFingerprint(certs[0]), pki.SPKIFingerprint(root))
			}
			return nil
		},
		same:     func(cur client.Object) bool { return maps.Equal(cur.(*corev1.ConfigMap).Data, data) },
		copyInto: func(cur client.Object) { cur.(*corev1.ConfigMap).Data = data },
	}
}

func hasLabels(cur map[string]string) bool {
	for k, v := range labels {
		if cur[k] != v {
			return false
		}
	}
	return true
}

func withLabels(cur map[string]string) map[string]string {
	out := maps.Clone(cur)
	if out == nil {
		out = map[string]string{}
	}
	maps.Copy(out, labels)
	return out
}
