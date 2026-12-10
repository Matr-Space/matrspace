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
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/authserver"
	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/scheme"
)

// newUserCommand 是本地用户的管理（v0.3.0-alpha.1，决定 R-2）：在 hub 主机上用管理员 kubeconfig 直接写
// User、全局角色绑定与口令 Secret，不经网关（与 RFC 0001 §9.5 “管理 hub 走本地的 matrctl 与管理员
// kubeconfig”一致）。
func newUserCommand() *cobra.Command {
	var kubeconfig string
	cmd := &cobra.Command{
		Use:   "user",
		Short: "本地用户：创建、改口令、授予全局角色",
		Long: `在 hub 主机上用管理员 kubeconfig 管理本地用户：User 对象、全局角色绑定（GlobalRoleBinding）与口令
（存在 matr-identity 命名空间的 Secret 里，PBKDF2-SHA256 哈希）。不经网关。设计依据：RFC 0001 §3.1、§8、§9.5。`,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.PersistentFlags().StringVar(&kubeconfig, "kubeconfig", "", "hub 的管理员 kubeconfig；为空时按 KUBECONFIG 与 ~/.kube/config")

	var displayName, email, passwordFile string
	var roles []string
	var passwordStdin bool
	create := &cobra.Command{
		Use:   "create <名>",
		Short: "创建本地用户（已存在时只补齐角色与口令）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := hubClient(kubeconfig)
			if err != nil {
				return err
			}
			password, err := readPassword(cmd.InOrStdin(), passwordFile, passwordStdin)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
			defer cancel()
			if err := ensureBuiltinRoles(ctx, c); err != nil {
				return err
			}
			if err := ensureUser(ctx, c, args[0], displayName, email); err != nil {
				return err
			}
			for _, r := range roles {
				if err := ensureGlobalRole(ctx, c, args[0], r); err != nil {
					return err
				}
			}
			if password != "" {
				if err := setPassword(ctx, c, args[0], password); err != nil {
					return err
				}
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "用户 %s 已就绪（全局角色：%s）\n", args[0], strings.Join(roles, ", "))
			return nil
		},
	}
	create.Flags().StringVar(&displayName, "display-name", "", "显示名")
	create.Flags().StringVar(&email, "email", "", "邮箱")
	create.Flags().StringSliceVar(&roles, "global-role", nil, "授予的全局角色：platform-admin、platform-viewer（可重复）")
	create.Flags().StringVar(&passwordFile, "password-file", "", "从文件读口令（只取第一行）")
	create.Flags().BoolVar(&passwordStdin, "password-stdin", false, "从标准输入读口令（只取第一行）")

	var pwFile string
	var pwStdin bool
	passwd := &cobra.Command{
		Use:   "passwd <名>",
		Short: "设置本地用户的口令",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := hubClient(kubeconfig)
			if err != nil {
				return err
			}
			password, err := readPassword(cmd.InOrStdin(), pwFile, pwStdin)
			if err != nil {
				return err
			}
			if password == "" {
				return errors.New("需要 --password-file 或 --password-stdin")
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
			defer cancel()
			var u iamv1alpha1.User
			if err := c.Get(ctx, client.ObjectKey{Name: args[0]}, &u); err != nil {
				return fmt.Errorf("读取用户 %s：%w", args[0], err)
			}
			if err := setPassword(ctx, c, args[0], password); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "已更新用户 %s 的口令\n", args[0])
			return nil
		},
	}
	passwd.Flags().StringVar(&pwFile, "password-file", "", "从文件读口令（只取第一行）")
	passwd.Flags().BoolVar(&pwStdin, "password-stdin", false, "从标准输入读口令（只取第一行）")

	cmd.AddCommand(create, passwd)
	return cmd
}

func hubClient(kubeconfig string) (client.Client, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	if kubeconfig != "" {
		rules.ExplicitPath = kubeconfig
	}
	cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("读取 kubeconfig：%w", err)
	}
	s, err := scheme.New()
	if err != nil {
		return nil, err
	}
	return client.New(cfg, client.Options{Scheme: s})
}

func readPassword(stdin io.Reader, file string, fromStdin bool) (string, error) {
	var r io.Reader
	switch {
	case file != "" && fromStdin:
		return "", errors.New("--password-file 与 --password-stdin 只能二选一")
	case file != "":
		f, err := os.Open(file)
		if err != nil {
			return "", err
		}
		defer func() { _ = f.Close() }()
		r = f
	case fromStdin:
		r = stdin
	default:
		return "", nil
	}
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func ensureBuiltinRoles(ctx context.Context, c client.Client) error {
	desc := map[string][2]string{
		iamv1alpha1.GlobalRolePlatformAdmin:  {"平台管理员", "管理全部平台资源；在 hub 的项目环境命名空间里可写，hub 的其余命名空间只读"},
		iamv1alpha1.GlobalRolePlatformViewer: {"平台只读", "只读全部平台资源与项目环境"},
	}
	for _, name := range iamv1alpha1.BuiltinGlobalRoles {
		r := &iamv1alpha1.GlobalRole{
			ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{"iam.matrspace.com/builtin": "true"}},
			Spec:       iamv1alpha1.GlobalRoleSpec{DisplayName: desc[name][0], Description: desc[name][1]},
		}
		if err := c.Create(ctx, r); err != nil && !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("创建内置全局角色 %s：%w", name, err)
		}
	}
	return nil
}

func ensureUser(ctx context.Context, c client.Client, name, displayName, email string) error {
	var u iamv1alpha1.User
	err := c.Get(ctx, client.ObjectKey{Name: name}, &u)
	if apierrors.IsNotFound(err) {
		u = iamv1alpha1.User{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec:       iamv1alpha1.UserSpec{DisplayName: displayName, Email: email},
		}
		return c.Create(ctx, &u)
	}
	if err != nil {
		return err
	}
	changed := false
	if displayName != "" && u.Spec.DisplayName != displayName {
		u.Spec.DisplayName, changed = displayName, true
	}
	if email != "" && u.Spec.Email != email {
		u.Spec.Email, changed = email, true
	}
	if changed {
		return c.Update(ctx, &u)
	}
	return nil
}

func ensureGlobalRole(ctx context.Context, c client.Client, user, role string) error {
	known := false
	for _, r := range iamv1alpha1.BuiltinGlobalRoles {
		known = known || r == role
	}
	if !known {
		return fmt.Errorf("未知的全局角色 %q（v0.3.0-alpha.1 只有 %s）", role, strings.Join(iamv1alpha1.BuiltinGlobalRoles, "、"))
	}
	b := &iamv1alpha1.GlobalRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: user + "-" + role},
		Spec: iamv1alpha1.GlobalRoleBindingSpec{
			RoleRef:  iamv1alpha1.GlobalRoleRef{Name: role},
			Subjects: []iamv1alpha1.Subject{{Kind: iamv1alpha1.SubjectUser, Name: user}},
		},
	}
	if err := c.Create(ctx, b); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("授予全局角色 %s：%w", role, err)
	}
	return nil
}

func setPassword(ctx context.Context, c client.Client, user, password string) error {
	hash, err := authserver.HashPassword(password)
	if err != nil {
		return err
	}
	s := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: iamv1alpha1.IdentityNamespace,
			Name:      iamv1alpha1.LocalPasswordSecretName(user),
			Labels:    map[string]string{iamv1alpha1.LabelLocalUser: user},
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{iamv1alpha1.LocalPasswordKey: []byte(hash)},
	}
	if err := c.Create(ctx, s); err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("写入口令：%w", err)
		}
		var cur corev1.Secret
		if err := c.Get(ctx, client.ObjectKeyFromObject(s), &cur); err != nil {
			return err
		}
		cur.Labels = s.Labels
		cur.Data = s.Data
		if err := c.Update(ctx, &cur); err != nil {
			return fmt.Errorf("更新口令：%w", err)
		}
	}
	return nil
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
