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

package kubeadm

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"matrspace.com/matrspace/internal/hostops/procgroup"
)

// maxCommandOutput 是保留的命令输出：kubeadm --v=2 的输出可能很长，只留末尾。
const maxCommandOutput = 256 << 10

// hostPath 是给 kubeadm 的 PATH：kubeadm 的预检在 PATH 里找 losetup、mount、cp 等（附录 A 第 31 条），
// systemd 服务的环境里 PATH 可能不含 /usr/local/bin 与 sbin 目录。
const hostPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// OSExecutor 用 os/exec 在本机运行命令，合并 stdout 与 stderr，只保留最后 256 KiB。
type OSExecutor struct{}

var _ Executor = OSExecutor{}

// Run 实现 Executor。ctx 取消或到期时杀掉进程，最多再等 10 秒收回输出。
func (OSExecutor) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(withoutPath(os.Environ()), "PATH="+hostPath)
	cmd.Stdin = nil
	out := &tailBuffer{max: maxCommandOutput}
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.WaitDelay = 10 * time.Second
	// 超时连同子进程一起杀掉（kubeadm 自己会起 systemctl 等子进程，见 procgroup 的说明）。
	procgroup.Apply(cmd)
	err := cmd.Run()
	return out.Bytes(), err
}

func withoutPath(env []string) []string {
	out := env[:0:0]
	for _, e := range env {
		if !strings.HasPrefix(e, "PATH=") {
			out = append(out, e)
		}
	}
	return out
}

// tailBuffer 只保留写入内容的最后 max 个字节。stdout 与 stderr 来自两个 goroutine，所以加锁。
type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - b.max; over > 0 {
		b.buf = append(b.buf[:0], b.buf[over:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf...)
}

var (
	// secretFlag 是 kubeadm 在输出里打印的加入命令中带机密的参数。
	secretFlag = regexp.MustCompile(`(--token|--discovery-token-ca-cert-hash|--certificate-key)(\s+|=)\S+`)
	// bootstrapToken 是 kubeadm 引导令牌的写法 [a-z0-9]{6}.[a-z0-9]{16}。
	bootstrapToken = regexp.MustCompile(`\b[a-z0-9]{6}\.[a-z0-9]{16}\b`)
	// tokenSecretField 是引导令牌 Secret 里的 token-id 与 token-secret 两个字段（JSON 或 YAML 写法，值是 base64
	// 或明文）。
	tokenSecretField = regexp.MustCompile(`("?token-(?:id|secret)"?\s*[:=]\s*"?)[^"\s,}]+`)
	// certificateKeyLine 是 kubeadm 上传证书时打印的 “Using certificate key:” 及下一行的密钥。
	certificateKeyLine = regexp.MustCompile(`(Using certificate key:\s*)[0-9a-fA-F]+`)
)

// redact 抹去命令输出里的引导令牌、CA 指纹与证书密钥：kubeadm init 在结尾打印带它们的加入命令，
// 输出要进本地审计与 HostTask 的状态消息。
//
// Run 固定 --v=2（executionVerbosity），这个级别下 client-go 不打印请求体，引导令牌 Secret 不会出现在输出里。
// 对 token-id/token-secret 字段与证书密钥行的抹除是另一道防线，不是支持更高级别的理由：更高级别的输出里还
// 有别的请求体，这里不保证都抹得掉。
func redact(out []byte) string {
	s := secretFlag.ReplaceAllString(string(out), "$1$2<redacted>")
	s = tokenSecretField.ReplaceAllString(s, "$1<redacted>")
	s = certificateKeyLine.ReplaceAllString(s, "$1<redacted>")
	return bootstrapToken.ReplaceAllString(s, "<redacted>")
}

// HTTPSProbe 按集群 CA 校验证书，GET https://<端点>/readyz，期望 200。kubeadm 的 apiserver 允许匿名访问
// 健康端点（system:public-info-viewer）。不走环境变量里的代理：端点在节点所在的二层网络上。
type HTTPSProbe struct {
	// Timeout 是单次请求的时限，默认 5 秒。
	Timeout time.Duration
}

var _ EndpointProbe = HTTPSProbe{}

// Readyz 实现 EndpointProbe。
func (p HTTPSProbe) Readyz(ctx context.Context, endpoint string, caPEM []byte) error {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return errors.New("readyz: no CA certificate to verify the endpoint")
	}
	host, _, err := net.SplitHostPort(endpoint)
	if err != nil {
		return fmt.Errorf("readyz: %w", err)
	}
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:             nil,
			TLSClientConfig:   &tls.Config{RootCAs: pool, ServerName: host, MinVersion: tls.VersionTLS12},
			DisableKeepAlives: true,
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+endpoint+"/readyz", nil)
	if err != nil {
		return fmt.Errorf("readyz: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("readyz: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("readyz: %s returned %s", endpoint, resp.Status)
	}
	return nil
}
