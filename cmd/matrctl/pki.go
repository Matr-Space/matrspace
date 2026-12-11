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
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"matrspace.com/matrspace/internal/pki"
)

func init() { register(newPKICommand) }

// newPKICommand 是平台 PKI 的换发与导入（RFC 0002 §4.3、§4.7）。
func newPKICommand() *cobra.Command {
	return group("pki", "平台 PKI：中间 CA 的换发与导入、根 CA 的更换",
		"平台 PKI 的换发与导入；每一步执行后立即写入 hub 之外的 PKI 归档。设计依据：总体设计 4.6；RFC 0002 §4.3、§4.7。",
		placeholder("rotate", "换发一个中间 CA",
			"在 hub 主机上用根 CA 签出新的中间 CA（服务端、agent、主机、网关、扩展服务五个之一），写进对应的 Secret 与 PKI 归档；新旧并存按 RFC 的时点。",
			"RFC 0002 §4.7"),
		placeholder("import", "为用 Helm 装的 hub 导入中间 CA",
			"没有 matrctl 引导的 hub 主机时，根 CA 由用户自备并离线保管，五个中间 CA 由用户导入。",
			"RFC 0002 §4.3"),
		newIngressCertCommand(),
		group("root", "平台根 CA 的计划内更换",
			"没有泄漏时的根 CA 计划内更换，分准备、切换、收尾三个阶段，每一阶段执行完立即写入 PKI 归档。设计依据：RFC 0002 §4.7“根 CA 的更换”。",
			placeholder("rotate", "按阶段更换平台根 CA",
				"--stage prepare 生成新根并用它签出五个新的中间 CA，信任包里新旧根并列；--stage switch 在进入条件满足后改由新的中间 CA 签发，条件不满足时拒绝执行；--stage finish 让信任包只含新根与新的中间 CA，旧根的私钥归档后从 hub 删除。",
				"RFC 0002 §4.7“根 CA 的更换”"),
		),
	)
}

// newIngressCertCommand 生成自签根 CA 与 hub 入口证书（v0.3.0-alpha.1 的一键部署用，决定 R-3）。
func newIngressCertCommand() *cobra.Command {
	var out string
	var dns, ips []string
	cmd := &cobra.Command{
		Use:   "ingress-cert",
		Short: "生成（或续签）hub 的入口证书与自签根 CA",
		Long: `在 --out 目录里读取（没有就生成）自签根 CA，再签一张 hub 入口证书，写出 ca.crt、ca.key、tls.crt、tls.key。
已有的根 CA 保留，入口证书覆盖。浏览器信任 ca.crt 后访问控制台不再告警。设计依据：RFC 0002 §4.3（v0.3.0-alpha.1 只做入口证书一段）。`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			req := pki.Request{DNSNames: dns}
			for _, s := range ips {
				ip := net.ParseIP(strings.TrimSpace(s))
				if ip == nil {
					return fmt.Errorf("--ip：%q 不是 IP 地址", s)
				}
				req.IPs = append(req.IPs, ip)
			}
			if len(req.DNSNames) == 0 && len(req.IPs) == 0 {
				return errors.New("至少给一个 --dns 或 --ip")
			}
			if err := pki.IssueIngress(out, req, time.Now()); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "根 CA：%s/%s\n入口证书：%s/%s\n", out, pki.CACertFile, out, pki.TLSCertFile)
			return nil
		},
	}
	cmd.Flags().StringVar(&out, "out", "/etc/matrspace/pki", "产物目录")
	cmd.Flags().StringSliceVar(&dns, "dns", nil, "DNS 主体备用名（可重复或逗号分隔）")
	cmd.Flags().StringSliceVar(&ips, "ip", nil, "IP 主体备用名（可重复或逗号分隔）")
	return cmd
}
