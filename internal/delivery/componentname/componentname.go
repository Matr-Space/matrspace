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

// Package componentname 是组件类内容（内置 Bundle，阶段一的扩展形态）的名字规则：Bundle 名到
// BundleDeployment 名、values Secret 名、Helm release 名与命名空间的对应。
//
// 依据：RFC 0003 §5.12（hub 这个集群作为成员侧目标时的 release 与命名空间表）、§12.3 第 1 条（阶段一的
// release 身份：成员侧 <名>-cluster、hub 侧 <名>）；实现规格 X3 §6.5、决定 X3-D5；集成计划 §12.2.3。
//
// 只有纯函数，不读集群。hub 一侧（content controller 生成 BD、matrctl hub extension install）与成员集群
// 一侧（agent 核对 BD 给的 release 身份）用同一份规则，两边算出的名字因此一定一致。agent 一侧的核对
// （CheckRelease）比 RFC 0002 §6.3 对组件类的要求更严：只接受本表里的组合，hub 写错或被攻破时也不能把
// release 装进 kube-system 之类的命名空间（决定 X3-D5）。
package componentname

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// 名字的前缀与后缀（集成计划 §12.2.3）。
const (
	// BDPrefix 是组件类 BundleDeployment 的名字前缀：component.<Bundle 名>（RFC 0002 §6.3 四类表）。
	BDPrefix = "component."
	// NamespacePrefix 是扩展命名空间的前缀：matr-ext-<名>（RFC 0003 §5.12）。
	NamespacePrefix = "matr-ext-"
	// ClusterSuffix 是成员侧 release 名与 hub 这个集群上成员侧命名空间的后缀（RFC 0003 §5.12）。
	ClusterSuffix = "-cluster"
	// ValuesSecretPrefix 是 hub 上 per-cluster values Secret 的名字前缀：bdv-<Bundle 名>-<values 摘要前 12 位>
	// （实现规格 X3 §6.5）。
	ValuesSecretPrefix = "bdv-"
	// InstallationUIDPrefix 是阶段一 CRD 上 extension.matrspace.com/installation-uid 注解值的前缀：
	// stage1:<扩展名>（RFC 0003 §12.3 第 2 条）。
	InstallationUIDPrefix = "stage1:"
)

// MaxNameLength 是 Bundle（也就是将来的扩展）名的上限。发布清单 builtinBundles[].name 的规则是
// DNS label 且不超过 40 个字符（实现规格 X3 §5.1）。由它推出的名字都在 Kubernetes 的限制之内：
// hub 上的命名空间 matr-ext-<名>-cluster 不超过 57 个字符（上限 63），成员侧 release 名 <名>-cluster
// 不超过 48 个字符（Helm 的上限 53），归属标签值 component.<名> 不超过 50 个字符（标签值上限 63）。
const MaxNameLength = 40

// valuesDigestHexLen 是 values Secret 名里取的摘要位数。
const valuesDigestHexLen = 12

// Side 是发布清单一行的一侧（builtinBundles[].side）。
type Side string

const (
	// SideCluster 是成员侧 release：装在成员集群上，Hub 类型的集群只在被点名时也装（RFC 0002 §6.6）。
	SideCluster Side = "cluster"
	// SideHub 是 hub 侧 release：只装在 hub 这个集群上（RFC 0003 §5.12）。
	SideHub Side = "hub"
)

var (
	// ErrInvalidName 表示 Bundle 名或由它派生的名字不合规则。
	ErrInvalidName = errors.New("componentname: invalid name")
	// ErrReleaseIdentity 表示 BundleDeployment 给的 (release 名, 命名空间) 不是本表允许的组合（决定 X3-D5）。
	ErrReleaseIdentity = errors.New("componentname: release identity not allowed")
)

var (
	dnsLabelRE = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	digestRE   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// Identity 是一个组件在某个集群上的 release 身份。
type Identity struct {
	// Bundle 是 Bundle 名，也是阶段一的扩展名（extension.matrspace.com/name 的值）。
	Bundle string
	// Side 是这个 release 属于哪一侧。
	Side Side
	// Release 是 Helm release 名。
	Release string
	// Namespace 是 release 所在的命名空间。
	Namespace string
}

// ValidateName 检查 Bundle 名：DNS label，不超过 MaxNameLength 个字符，不以 -cluster 结尾（否则成员侧
// release 名会与另一个 Bundle 的 hub 侧 release 名相同；RFC 0003 §3.8）。
func ValidateName(bundle string) error {
	switch {
	case bundle == "":
		return fmt.Errorf("%w: empty bundle name", ErrInvalidName)
	case len(bundle) > MaxNameLength:
		return fmt.Errorf("%w: bundle name %q is longer than %d characters", ErrInvalidName, bundle, MaxNameLength)
	case !dnsLabelRE.MatchString(bundle):
		return fmt.Errorf("%w: bundle name %q is not a DNS label", ErrInvalidName, bundle)
	case strings.HasSuffix(bundle, ClusterSuffix):
		return fmt.Errorf("%w: bundle name %q must not end in %q", ErrInvalidName, bundle, ClusterSuffix)
	}
	return nil
}

// Release 返回 Bundle 在某个集群上的 release 身份（RFC 0003 §5.12 的表）：
//
//	side    集群        release          命名空间
//	cluster 成员集群    <名>-cluster     matr-ext-<名>
//	cluster Hub 类型    <名>-cluster     matr-ext-<名>-cluster
//	hub     Hub 类型    <名>             matr-ext-<名>
//
// hub 侧的 release 只装在 Hub 类型的集群上，对成员集群返回 ErrReleaseIdentity。
func Release(bundle string, side Side, onHub bool) (Identity, error) {
	if err := ValidateName(bundle); err != nil {
		return Identity{}, err
	}
	switch side {
	case SideCluster:
		ns := NamespacePrefix + bundle
		if onHub {
			ns += ClusterSuffix
		}
		return Identity{Bundle: bundle, Side: side, Release: bundle + ClusterSuffix, Namespace: ns}, nil
	case SideHub:
		if !onHub {
			return Identity{}, fmt.Errorf("%w: hub-side release of %q targets a member cluster", ErrReleaseIdentity, bundle)
		}
		return Identity{Bundle: bundle, Side: side, Release: bundle, Namespace: NamespacePrefix + bundle}, nil
	default:
		return Identity{}, fmt.Errorf("%w: unknown side %q", ErrReleaseIdentity, side)
	}
}

// CheckRelease 核对 BundleDeployment 给的 release 名与命名空间是否是 Bundle 在本集群上允许的组合，返回
// 它属于哪一侧。成员集群只接受 (<名>-cluster, matr-ext-<名>)；Hub 类型的集群接受
// (<名>-cluster, matr-ext-<名>-cluster) 与 (<名>, matr-ext-<名>)（决定 X3-D5）。release 与 namespace
// 来自 hub 写的对象，所以按不可信输入处理：除了这几种组合一律拒绝。
func CheckRelease(bundle, release, namespace string, onHub bool) (Side, error) {
	if err := ValidateName(bundle); err != nil {
		return "", err
	}
	sides := []Side{SideCluster}
	if onHub {
		sides = append(sides, SideHub)
	}
	for _, s := range sides {
		id, err := Release(bundle, s, onHub)
		if err != nil {
			return "", err
		}
		if id.Release == release && id.Namespace == namespace {
			return s, nil
		}
	}
	where := "a member cluster"
	if onHub {
		where = "the hub cluster"
	}
	return "", fmt.Errorf("%w: release %q in namespace %q is not an allowed identity for bundle %q on %s",
		ErrReleaseIdentity, release, namespace, bundle, where)
}

// BDName 返回 Bundle 的组件类 BundleDeployment 名 component.<名>。它同时是成员集群上
// delivery.matrspace.com/owner 标签的值。
func BDName(bundle string) string { return BDPrefix + bundle }

// BundleFromBD 从组件类 BundleDeployment 名 component.<名> 取出 Bundle 名，并检查 Bundle 名。
func BundleFromBD(name string) (string, error) {
	b, ok := strings.CutPrefix(name, BDPrefix)
	if !ok {
		return "", fmt.Errorf("%w: bundle deployment %q is not named %s<bundle>", ErrInvalidName, name, BDPrefix)
	}
	if err := ValidateName(b); err != nil {
		return "", err
	}
	return b, nil
}

// ValuesSecretName 返回 hub 上 per-cluster values Secret 的名字 bdv-<名>-<values 摘要的前 12 位十六进制>；
// valuesDigest 形如 sha256:<64 位十六进制>。同名必同内容，所以这个 Secret 可以不可变（RFC 0002 §6.4）。
func ValuesSecretName(bundle, valuesDigest string) (string, error) {
	if err := ValidateName(bundle); err != nil {
		return "", err
	}
	if !digestRE.MatchString(valuesDigest) {
		return "", fmt.Errorf("%w: values digest %q is not sha256:<64 hex>", ErrInvalidName, valuesDigest)
	}
	return ValuesSecretPrefix + bundle + "-" + valuesDigest[len("sha256:"):len("sha256:")+valuesDigestHexLen], nil
}

// CheckValuesSecret 核对 BundleDeployment 引用的 values Secret 名就是 Bundle 与 values 摘要推出的名字。
// agent 经 hub 读这个 Secret；名字对不上时不去读，免得按 hub 给的任意名字读本集群命名空间里的别的 Secret。
func CheckValuesSecret(bundle, valuesDigest, secretName string) error {
	want, err := ValuesSecretName(bundle, valuesDigest)
	if err != nil {
		return err
	}
	if secretName != want {
		return fmt.Errorf("%w: values secret %q does not match bundle %q and values digest (want %q)", ErrInvalidName, secretName, bundle, want)
	}
	return nil
}

// InstallationUID 返回阶段一 CRD 上 extension.matrspace.com/installation-uid 注解的值 stage1:<扩展名>
// （RFC 0003 §12.3 第 2 条）。阶段二由扩展控制器按 Installation 的 UID 接管时改写它。
func InstallationUID(extension string) string { return InstallationUIDPrefix + extension }
