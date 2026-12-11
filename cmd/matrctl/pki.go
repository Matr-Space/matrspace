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

package main

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/pki/hubpki"
)

// 平台 PKI 的命令（RFC 0002 §4.3–§4.7；v0.3.0 计划 P0.7，决定 K-48、K-49、K-70）。
//
// init 只写文件、在建集群之前跑；publish 在内核 chart 建好命名空间之后把目录写进 hub；ingress-cert 与
// registry-cert 是续签命令；import 供用 Helm 装的 hub；fingerprint 打印入口信任锚的 SPKI 指纹。
//
// 与 install.sh 的衔接（交计划 P4.1；决定 K-50：P4.1 之前谁都不改 install.sh）
//
// 现状（v0.3.0-alpha.1 的 install.sh）在本项之后照常可用，不需要改：
//
//   - install.sh 调 `matrctl pki ingress-cert --out "${PKI_DIR}" --dns=… --ip=…`，再把 tls.crt、tls.key 写成
//     matr-platform/matr-apiserver-tls、chart 设 apiserver.tls.secretName。ingress-cert 保留 --out、--dns、--ip，
//     文件名不变；变化只在内容：入口证书改由服务端中间 CA 签发，tls.crt 是“叶子 + 服务端中间 CA”，所以
//     curl --cacert ca.crt（install.sh 的 verify_install 与 hack/smoke-hub.sh 的 --cacert）照样验得过；目录里另多出
//     server-ca.crt、server-ca.key。
//   - 在 alpha.1 装过的主机上重跑时，ca.crt（路径长度 0）用同一把私钥重签为路径长度 1：SPKI 指纹不变，
//     但浏览器要重新导入 ca.crt（决定 K-70，写进 v0.3.0 的发行说明）。
//
// P4.1 要改的（按顺序，均在 hack/release/bundle/install.sh 与 uninstall.sh 里）：
//
//  1. 全新主机模式：在 kubeadm init 之前（RFC 0004 §17.2 第 3 步）把 `pki ingress-cert --out "${PKI_DIR}" ${sans}`
//     换成 `"${MATRCTL}" pki init --dir "${PKI_DIR}" --archive-dir <归档目录> ${sans}`，其中 sans 的 --dns=/--ip=
//     改写为 --ingress-dns=/--ingress-ip=；认证源主机名（MCP 规格 W4 的 --auth-url）按是域名还是 IP 传
//     --auth-dns= 或 --auth-ip=；内置仓库（供应链规格 §12.3）传 --registry-dns=/--registry-ip=（或另跑
//     `pki registry-cert --out "${PKI_DIR}" …`，它写 registry.crt、registry.key）。已有集群模式同样，
//     PKI_DIR 为 ./matrspace-pki。
//  2. 删掉 `kubectl -n matr-platform create secret tls matr-apiserver-tls …`。内核 chart 装好（它建
//     matr-pki、matr-pki-server、matr-pki-ext、matr-registration、matr-gateway-certs 五个命名空间）之后跑
//     `"${MATRCTL}" pki publish --kubeconfig /etc/kubernetes/admin.conf --dir "${PKI_DIR}"`。publish 要求这些
//     命名空间已存在，所以 helm 不能带 --wait 一次装完：先 `helm upgrade --install … `（不带 --wait），再
//     publish，再 `kubectl rollout status` 等网关与控制器；或者先建好这些命名空间、chart 设
//     namespaces.create=false。
//  3. chart 取值：网关读 matr-pki-server/matr-ingress-tls 的参数随 P2.1（多集群规格 MC-06 的
//     --tls-secret、chart apiserver.tls.ingressSecret）落地后，把 --set apiserver.tls.secretName=matr-apiserver-tls
//     换成 --set apiserver.tls.ingressSecret=matr-pki-server/matr-ingress-tls；在此之前仍用 matr-apiserver-tls。
//  4. 安装摘要打印 `"${MATRCTL}" pki fingerprint --dir "${PKI_DIR}"` 的结果，标明是 --ingress-fingerprint
//     （成员集群 cluster join 要用）；它与发版签名根的 --root-fingerprint 是两回事（决定 K-53），两个都打印。
//     根证书一行照旧指向 ${PKI_DIR}/ca.crt。
//  5. uninstall.sh：删除命名空间时加上面五个（helm uninstall 本来就会删 chart 建的命名空间；脚本里的
//     kubectl delete namespace 列表只是兜底），并说明 ${PKI_DIR} 与 PKI 归档不删（根 CA 私钥在里面）。
//
// hack/smoke-hub.sh 只收 --cacert 文件，不调 matrctl pki，不需要改（决定 K-52 的 P4.2 照常整体改写）。
func init() { register(newPKICommand) }

// 默认目录：matrctl 引导的 hub 主机上的 PKI 目录；用 Helm 装的 hub 在执行 import 的当前目录下。
const (
	defaultPKIDir       = "/etc/matrspace/pki"
	defaultImportPKIDir = "matrspace-pki"
)

// newPKICommand 是平台 PKI 的签发、发布与换发（RFC 0002 §4.3、§4.7）。
func newPKICommand() *cobra.Command {
	return group("pki", "平台 PKI：根 CA 与五个中间 CA 的签发、发布、导入与换发",
		`平台 PKI：一个根 CA（只签中间 CA）与五个中间 CA（服务端、agent、主机、网关、扩展服务），以及入口证书与内置仓库证书。
init 只写文件、在建集群之前跑；publish 在内核 chart 建好命名空间之后把目录写进 hub；ingress-cert、registry-cert 续签服务端证书；
import 用于用 Helm 装在已有集群上的 hub（根 CA 由用户自备并离线保管）；fingerprint 打印入口信任锚的 SPKI 指纹。
设计依据：总体设计 4.6；RFC 0002 §4.3、§4.7；决定 K-48、K-70。`,
		newPKIInitCommand(),
		newPKIPublishCommand(),
		newPKIImportCommand(),
		newPKIFingerprintCommand(),
		newIngressCertCommand(),
		newRegistryCertCommand(),
		placeholder("rotate", "换发一个中间 CA",
			"在 hub 主机上用根 CA 签出新的中间 CA（服务端、agent、主机、网关、扩展服务五个之一），写进对应的 Secret 与 PKI 归档；新旧并存按 RFC 的时点。",
			"RFC 0002 §4.7"),
		group("root", "平台根 CA 的计划内更换",
			"没有泄漏时的根 CA 计划内更换，分准备、切换、收尾三个阶段，每一阶段执行完立即写入 PKI 归档。设计依据：RFC 0002 §4.7“根 CA 的更换”。",
			placeholder("rotate", "按阶段更换平台根 CA",
				"--stage prepare 生成新根并用它签出五个新的中间 CA，信任包里新旧根并列；--stage switch 在进入条件满足后改由新的中间 CA 签发，条件不满足时拒绝执行；--stage finish 让信任包只含新根与新的中间 CA，旧根的私钥归档后从 hub 删除。",
				"RFC 0002 §4.7“根 CA 的更换”"),
		),
	)
}

// sanFlags 是一组主体备用名参数：--<前缀>dns 与 --<前缀>ip，可重复或逗号分隔。
type sanFlags struct {
	dnsFlag, ipFlag string
	dns, ips        []string
}

func bindSANs(fs *pflag.FlagSet, prefix, what string) *sanFlags {
	f := &sanFlags{dnsFlag: prefix + "dns", ipFlag: prefix + "ip"}
	fs.StringSliceVar(&f.dns, f.dnsFlag, nil, what+"的 DNS 主体备用名（可重复或逗号分隔）")
	fs.StringSliceVar(&f.ips, f.ipFlag, nil, what+"的 IP 主体备用名（可重复或逗号分隔）")
	return f
}

// names 归类并校验。空值跳过；--<前缀>ip 必须是 IP 地址；--<前缀>dns 给的是 IP 地址时按 IP 收下
// （install.sh 只按“全是数字和点”区分，IPv6 地址会落到 --dns 里）。
func (f *sanFlags) names() (pki.Names, error) {
	for _, s := range f.ips {
		n, err := pki.ParseNames(s)
		if err != nil || len(n.DNS) != 0 {
			return pki.Names{}, fmt.Errorf("--%s：%q 不是 IP 地址", f.ipFlag, s)
		}
	}
	for _, s := range f.dns {
		if _, err := pki.ParseNames(s); err != nil {
			return pki.Names{}, fmt.Errorf("--%s：%q 不是 DNS 名", f.dnsFlag, s)
		}
	}
	return pki.ParseNames(append(append([]string{}, f.dns...), f.ips...)...)
}

// dirFlag 是 PKI 目录：--dir，ingress-cert 与 registry-cert 另认 alpha.1 起的 --out（同义）。
type dirFlag struct {
	dir, out string
	withOut  bool
	def      string
}

func bindDir(fs *pflag.FlagSet, def string, withOut bool) *dirFlag {
	d := &dirFlag{def: def, withOut: withOut}
	fs.StringVar(&d.dir, "dir", "", "PKI 目录（默认 "+def+"）")
	if withOut {
		fs.StringVar(&d.out, "out", "", "同 --dir（v0.3.0-alpha.1 的参数名，install.sh 在用）")
	}
	return d
}

func (d *dirFlag) value() (string, error) {
	switch {
	case d.dir != "" && d.out != "" && d.dir != d.out:
		return "", errors.New("--dir 与 --out 是同一个参数，只给一个")
	case d.dir != "":
		return d.dir, nil
	case d.out != "":
		return d.out, nil
	}
	return d.def, nil
}

func newPKIInitCommand() *cobra.Command {
	var archiveDir string
	var dir *dirFlag
	var ingress, auth, registry *sanFlags
	cmd := &cobra.Command{
		Use:   "init",
		Short: "在 hub 主机上生成平台 PKI（只写文件，建集群之前跑）",
		Long: `在 --dir 里读取或生成根 CA（ca.crt、ca.key），补齐五个中间 CA（<种类>-ca.crt、<种类>-ca.key），
再按参数签发入口证书（tls.crt、tls.key）与内置仓库证书（registry.crt、registry.key）。只写文件，不需要集群；
写进 hub 用 matrctl pki publish。

幂等：已有的根与中间 CA 只核对、不重签；服务端证书在主体备用名相同、仍由当前的服务端中间 CA 签发、剩余有效期
不少于三分之一时保持不变，否则重签。没给某张服务端证书的主体备用名时，目录里已有的照上面的规则续签，没有就不签。
v0.3.0-alpha.1 的根 CA（路径长度 0，签不了中间 CA）用同一把私钥重签为路径长度 1，SPKI 指纹不变，浏览器要重新导入 ca.crt。

入口证书的主体备用名是 --ingress-* 与 --auth-*（认证源的主机名，与入口共用一张证书）的并集。
给了 --archive-dir 时，根与中间 CA 有变化（或归档目录里还没有相同内容的归档）就写一份 pki-archive-<UTC>.tar。
设计依据：RFC 0002 §4.3、§4.7；RFC 0001 §6.10；决定 K-48、K-70。`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := dir.value()
			if err != nil {
				return err
			}
			var o pki.InitOptions
			if o.Ingress, err = ingress.names(); err != nil {
				return err
			}
			if o.AuthOrigin, err = auth.names(); err != nil {
				return err
			}
			if o.Registry, err = registry.names(); err != nil {
				return err
			}
			now := time.Now()
			res, err := pki.Init(d, o, now)
			if err != nil {
				return err
			}
			printResult(cmd.OutOrStdout(), d, res)
			return writeArchive(cmd.OutOrStdout(), d, archiveDir, now)
		},
	}
	dir = bindDir(cmd.Flags(), defaultPKIDir, false)
	ingress = bindSANs(cmd.Flags(), "ingress-", "入口证书")
	auth = bindSANs(cmd.Flags(), "auth-", "认证源（进入口证书）")
	registry = bindSANs(cmd.Flags(), "registry-", "内置仓库证书")
	cmd.Flags().StringVar(&archiveDir, "archive-dir", "", "PKI 归档目录（为空时不写归档；v0.3.0 只落盘，不加密）")
	return cmd
}

func newPKIPublishCommand() *cobra.Command {
	var kubeconfig string
	var dir *dirFlag
	cmd := &cobra.Command{
		Use:   "publish",
		Short: "把 PKI 目录写进 hub（内核命名空间建好之后跑）",
		Long: `把 --dir 里的五个中间 CA 写成 Secret（matr-pki 的 matr-ca-agent、matr-ca-host、matr-ca-gateway，
matr-pki-server 的 matr-ca-server，matr-pki-ext 的 matr-ca-ext；type kubernetes.io/tls，另带 ca.crt 为根），
入口证书与仓库证书写成 matr-pki-server 的 matr-ingress-tls、matr-registry-tls，根证书写成 ConfigMap
matr-pki/matr-root-ca。根 CA 的私钥不写进 hub。

先核对全部目标对象，有冲突就什么都不写：hub 里已有的中间 CA 与目录里的不同时拒绝覆盖（换发走 pki rotate），
已有的根证书只允许换成同一公钥的重签版本；服务端证书按目录里的更新。命名空间由内核 chart 建，不存在时报错。
设计依据：RFC 0002 §4.3；决定 K-48。`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if kubeconfig == "" {
				return errors.New("需要 --kubeconfig（hub 的管理员 kubeconfig）：publish 会写中间 CA 的私钥，不按默认的 kubeconfig 猜目标集群")
			}
			d, err := dir.value()
			if err != nil {
				return err
			}
			m, err := pki.Load(d)
			if err != nil {
				return err
			}
			c, err := hubClient(kubeconfig)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
			defer cancel()
			results, err := hubpki.Publish(ctx, c, m)
			for _, r := range results {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s %s/%s：%s\n", r.Kind, r.Namespace, r.Name, actionText(r.Action))
			}
			if err != nil {
				return err
			}
			if m.Ingress == nil {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "注意：%s 里没有入口证书，没有写 %s/%s\n", d, pki.NamespacePKIServer, pki.SecretIngressTLS)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&kubeconfig, "kubeconfig", "", "hub 的管理员 kubeconfig（必填）")
	dir = bindDir(cmd.Flags(), defaultPKIDir, false)
	return cmd
}

func newPKIImportCommand() *cobra.Command {
	var rootCert, rootKey, kubeconfig, archiveDir string
	var dir *dirFlag
	var ingress, auth, registry *sanFlags
	cmd := &cobra.Command{
		Use:   "import",
		Short: "用自备的根 CA 签出中间 CA（用 Helm 装的 hub）",
		Long: `没有 matrctl 引导的 hub 主机时（用 Helm 装在已有集群上），根 CA 由用户自备并离线保管：用 --root-cert、
--root-key 在 --dir 里签出缺少的五个中间 CA 与按参数要求的服务端证书。根私钥只在内存里用，不写进 --dir；
--dir 里只放根证书。--dir 里已有别的根时报错；根证书的路径长度为 0（签不了中间 CA）时报错。

给了 --kubeconfig 时随后执行 pki publish。给了 --archive-dir 时写一份 PKI 归档（含根私钥，按备份集的要求保管）。
设计依据：RFC 0002 §4.3 末“用 Helm 装在已有集群上的 hub”；决定 K-48。`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if rootCert == "" || rootKey == "" {
				return errors.New("需要 --root-cert 与 --root-key")
			}
			d, err := dir.value()
			if err != nil {
				return err
			}
			var o pki.InitOptions
			if o.Ingress, err = ingress.names(); err != nil {
				return err
			}
			if o.AuthOrigin, err = auth.names(); err != nil {
				return err
			}
			if o.Registry, err = registry.names(); err != nil {
				return err
			}
			certPEM, err := os.ReadFile(rootCert)
			if err != nil {
				return err
			}
			keyPEM, err := os.ReadFile(rootKey)
			if err != nil {
				return err
			}
			now := time.Now()
			res, err := pki.Import(d, certPEM, keyPEM, o, now)
			if err != nil {
				return err
			}
			printResult(cmd.OutOrStdout(), d, res)
			if archiveDir != "" {
				if err := writeImportArchive(cmd.OutOrStdout(), d, archiveDir, keyPEM, now); err != nil {
					return err
				}
			}
			if kubeconfig == "" {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "写进 hub：matrctl pki publish --kubeconfig <文件> --dir %s\n", d)
				return nil
			}
			m, err := pki.Load(d)
			if err != nil {
				return err
			}
			c, err := hubClient(kubeconfig)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
			defer cancel()
			results, err := hubpki.Publish(ctx, c, m)
			for _, r := range results {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s %s/%s：%s\n", r.Kind, r.Namespace, r.Name, actionText(r.Action))
			}
			return err
		},
	}
	cmd.Flags().StringVar(&rootCert, "root-cert", "", "根 CA 证书（PEM，必填）")
	cmd.Flags().StringVar(&rootKey, "root-key", "", "根 CA 私钥（PEM：PKCS#8、SEC 1 或 PKCS#1，不支持加密的私钥；必填）")
	cmd.Flags().StringVar(&kubeconfig, "kubeconfig", "", "给出时随后把目录写进这个 hub（同 pki publish）")
	cmd.Flags().StringVar(&archiveDir, "archive-dir", "", "PKI 归档目录（为空时不写归档）")
	dir = bindDir(cmd.Flags(), defaultImportPKIDir, false)
	ingress = bindSANs(cmd.Flags(), "ingress-", "入口证书")
	auth = bindSANs(cmd.Flags(), "auth-", "认证源（进入口证书）")
	registry = bindSANs(cmd.Flags(), "registry-", "内置仓库证书")
	return cmd
}

func newPKIFingerprintCommand() *cobra.Command {
	var kubeconfig, certFile string
	var dir *dirFlag
	cmd := &cobra.Command{
		Use:   "fingerprint",
		Short: "打印入口信任锚的 SPKI 指纹（--ingress-fingerprint）",
		Long: `打印入口信任锚公钥（SubjectPublicKeyInfo）的 SHA-256，格式 sha256:<64 位十六进制>。成员集群的安装命令
（matrctl cluster join --ingress-fingerprint）钉它；根证书用同一私钥重签时它不变。它与离线包发版签名根的
--root-fingerprint 是两回事（决定 K-53）。

来源三选一：--dir（默认 /etc/matrspace/pki，取 ca.crt）、--kubeconfig（取 hub 里的 ConfigMap matr-pki/matr-root-ca）、
--cert（任意一张证书，比如用户自带入口证书时的 CA）。设计依据：RFC 0002 §4.2 第 5 步、§4.3。`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			given := 0
			for _, s := range []string{dir.dir, kubeconfig, certFile} {
				if s != "" {
					given++
				}
			}
			if given > 1 {
				return errors.New("--dir、--kubeconfig、--cert 只能给一个")
			}
			var (
				cert *x509.Certificate
				err  error
			)
			switch {
			case kubeconfig != "":
				var c client.Client
				if c, err = hubClient(kubeconfig); err != nil {
					return err
				}
				ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
				defer cancel()
				cert, err = hubpki.RootCA(ctx, c)
			case certFile != "":
				var data []byte
				if data, err = os.ReadFile(certFile); err != nil {
					return err
				}
				var certs []*x509.Certificate
				if certs, err = pki.ParseCertsPEM(data); err == nil {
					cert = certs[0]
				}
			default:
				// 只读 ca.crt：路径长度 0 的 alpha.1 根也能打印，重签不改变指纹。
				d, _ := dir.value()
				var data []byte
				if data, err = os.ReadFile(filepath.Join(d, pki.RootCertFile)); err != nil {
					return err
				}
				var certs []*x509.Certificate
				if certs, err = pki.ParseCertsPEM(data); err == nil {
					cert = certs[0]
				}
			}
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), pki.SPKIFingerprint(cert))
			return nil
		},
	}
	dir = bindDir(cmd.Flags(), defaultPKIDir, false)
	cmd.Flags().StringVar(&kubeconfig, "kubeconfig", "", "从这个 hub 的 ConfigMap matr-pki/matr-root-ca 取根证书")
	cmd.Flags().StringVar(&certFile, "cert", "", "取这个 PEM 文件里的第一张证书")
	return cmd
}

// newIngressCertCommand 签发（续签）hub 入口证书。v0.3.0-alpha.1 的 install.sh 以
// `pki ingress-cert --out DIR --dns=… --ip=…` 调用它，这几个参数与产物的文件名保持不变。
func newIngressCertCommand() *cobra.Command {
	var kubeconfig string
	var dir *dirFlag
	var ingress, auth *sanFlags
	cmd := &cobra.Command{
		Use:   "ingress-cert",
		Short: "签发（续签）hub 入口证书，由服务端中间 CA 签发",
		Long: `在 --dir（或 --out）里读取或生成根 CA 与服务端中间 CA，然后重签 hub 入口证书，写出 tls.crt（叶子 + 服务端中间 CA）
与 tls.key。已有的根与中间 CA 保留，入口证书总是换新。没给 --dns、--ip、--auth-* 时沿用现有入口证书的主体备用名。
浏览器信任 ca.crt 后访问控制台不再告警。v0.3.0-alpha.1 的根 CA（路径长度 0）用同一把私钥重签，浏览器要重新导入 ca.crt。

给了 --kubeconfig 时另把新证书写进 hub 的 Secret matr-pki-server/matr-ingress-tls。
设计依据：RFC 0002 §4.3（入口证书由服务端中间 CA 签发，1 年）；RFC 0001 §6.10（认证源的主机名进入口证书）；决定 K-48、K-70。`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := dir.value()
			if err != nil {
				return err
			}
			in, err := ingress.names()
			if err != nil {
				return err
			}
			au, err := auth.names()
			if err != nil {
				return err
			}
			res, err := pki.IssueIngress(d, in, au, time.Now())
			if err != nil {
				return err
			}
			printResult(cmd.OutOrStdout(), d, res)
			if kubeconfig == "" {
				return nil
			}
			return publishLeafTo(cmd, kubeconfig, res.Material.Ingress, res.Material.Root.Cert, hubpki.PublishIngress)
		},
	}
	dir = bindDir(cmd.Flags(), defaultPKIDir, true)
	ingress = bindSANs(cmd.Flags(), "", "入口证书")
	auth = bindSANs(cmd.Flags(), "auth-", "认证源（进入口证书）")
	cmd.Flags().StringVar(&kubeconfig, "kubeconfig", "", "给出时另把证书写进这个 hub 的 matr-pki-server/matr-ingress-tls")
	return cmd
}

// newRegistryCertCommand 签发（续签）内置仓库的服务端证书（供应链规格 SC-W10、§12.3）。
func newRegistryCertCommand() *cobra.Command {
	var kubeconfig string
	var dir *dirFlag
	var names *sanFlags
	cmd := &cobra.Command{
		Use:   "registry-cert",
		Short: "签发（续签）内置仓库证书，由服务端中间 CA 签发",
		Long: `在 --dir（或 --out）里读取或生成根 CA 与服务端中间 CA，然后重签内置仓库的服务端证书，写出 registry.crt
（叶子 + 服务端中间 CA）与 registry.key。没给 --dns、--ip 时沿用现有仓库证书的主体备用名。仓库与 containerd 信任 ca.crt。

给了 --kubeconfig 时另把新证书写进 hub 的 Secret matr-pki-server/matr-registry-tls。
设计依据：RFC 0002 §4.3（内置仓库证书由服务端中间 CA 签发，1 年）；决定 K-48、K-49。`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := dir.value()
			if err != nil {
				return err
			}
			n, err := names.names()
			if err != nil {
				return err
			}
			res, err := pki.IssueRegistry(d, n, time.Now())
			if err != nil {
				return err
			}
			printResult(cmd.OutOrStdout(), d, res)
			if kubeconfig == "" {
				return nil
			}
			return publishLeafTo(cmd, kubeconfig, res.Material.Registry, res.Material.Root.Cert, hubpki.PublishRegistry)
		},
	}
	dir = bindDir(cmd.Flags(), defaultPKIDir, true)
	names = bindSANs(cmd.Flags(), "", "仓库证书")
	cmd.Flags().StringVar(&kubeconfig, "kubeconfig", "", "给出时另把证书写进这个 hub 的 matr-pki-server/matr-registry-tls")
	return cmd
}

func publishLeafTo(cmd *cobra.Command, kubeconfig string, leaf *pki.Leaf, root *x509.Certificate,
	publish func(context.Context, client.Client, *pki.Leaf, *x509.Certificate) (hubpki.Result, error)) error {
	c, err := hubClient(kubeconfig)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
	defer cancel()
	r, err := publish(ctx, c, leaf, root)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s %s/%s：%s\n", r.Kind, r.Namespace, r.Name, actionText(r.Action))
	return nil
}

// printResult 逐项打印做了什么。根被重签时提醒重新导入（决定 K-70）。
func printResult(w io.Writer, dir string, res *pki.Result) {
	m := res.Material
	_, _ = fmt.Fprintf(w, "根 CA：%s/%s（%s）\n  SPKI 指纹：%s\n", dir, pki.RootCertFile, changeText(res.Root), pki.SPKIFingerprint(m.Root.Cert))
	if _, err := os.Stat(filepath.Join(dir, pki.RootKeyFile)); errors.Is(err, fs.ErrNotExist) {
		_, _ = fmt.Fprintf(w, "  根 CA 私钥不在 %s（离线保管）\n", dir)
	}
	for _, k := range pki.Kinds {
		if ch, ok := res.Intermediates[k]; ok {
			_, _ = fmt.Fprintf(w, "%s 中间 CA：%s/%s（%s）\n", k, dir, pki.IntermediateCertFile(k), changeText(ch))
		}
	}
	for _, x := range []struct {
		what, file string
		ch         pki.Change
		leaf       *pki.Leaf
	}{{"入口证书", pki.IngressCertFile, res.Ingress, m.Ingress}, {"仓库证书", pki.RegistryCertFile, res.Registry, m.Registry}} {
		if x.leaf == nil {
			continue
		}
		_, _ = fmt.Fprintf(w, "%s：%s/%s（%s，到 %s，主体备用名：%s）\n", x.what, dir, x.file, changeText(x.ch),
			x.leaf.Cert.NotAfter.UTC().Format(time.DateOnly), pki.NamesOf(x.leaf.Cert))
	}
	if res.Root == pki.Resigned {
		_, _ = fmt.Fprintf(w, "注意：根 CA 原来的路径长度为 0，签不了中间 CA，已用同一把私钥重签（SPKI 指纹不变）。"+
			"浏览器或系统里导入过旧的 %s 的，要重新导入。\n", pki.RootCertFile)
	}
}

func writeArchive(w io.Writer, dir, archiveDir string, now time.Time) error {
	if archiveDir == "" {
		return nil
	}
	p, err := pki.WriteArchive(dir, archiveDir, now)
	if err != nil {
		return fmt.Errorf("写 PKI 归档：%w", err)
	}
	if p == "" {
		_, _ = fmt.Fprintf(w, "PKI 归档：%s 里已有内容相同的归档，未另写\n", archiveDir)
		return nil
	}
	_, _ = fmt.Fprintf(w, "PKI 归档：%s（含根与中间 CA 的私钥，按备份集的要求保管）\n", p)
	return nil
}

// writeImportArchive 给 import 写归档：根私钥不在目录里，临时放进一个只有属主可读的副本目录再归档，
// 这样归档里有完整的根与中间 CA（RFC 0002 §4.7）。
func writeImportArchive(w io.Writer, dir, archiveDir string, rootKeyPEM []byte, now time.Time) error {
	tmp, err := os.MkdirTemp("", "matrctl-pki-archive-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	files := []string{pki.RootCertFile}
	for _, k := range pki.Kinds {
		files = append(files, pki.IntermediateCertFile(k), pki.IntermediateKeyFile(k))
	}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(tmp, f), data, 0o600); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, pki.RootKeyFile), rootKeyPEM, 0o600); err != nil {
		return err
	}
	return writeArchive(w, tmp, archiveDir, now)
}

func changeText(c pki.Change) string {
	switch c {
	case pki.Created:
		return "新建"
	case pki.Resigned:
		return "已用同一私钥重签"
	case pki.Updated:
		return "已更新"
	case pki.Reissued:
		return "已重签"
	case pki.Skipped:
		return "跳过"
	}
	return "未变"
}

func actionText(a hubpki.Action) string {
	switch a {
	case hubpki.Created:
		return "已创建"
	case hubpki.Updated:
		return "已更新"
	}
	return "未变"
}
