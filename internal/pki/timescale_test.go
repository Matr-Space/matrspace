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

package pki

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/timescale"
)

// 测试构建的时间压缩（P1.1b 跟进项；RFC 0002 §4.4 末，internal/timescale）：范围检查对原值做，签进证书的是
// timescale.Scale(原值)，只限 agent、主机 agent 与网关隧道三种；服务端证书不压缩。本用例在两种构建里都成立：
// 生产构建里 Scale 是恒等，期望值与原值逐字相同；go test -tags matrtesttime 时期望值是压缩后的值。
func TestIssuedValidityFollowsTimescale(t *testing.T) {
	p := newTestPKI(t, testNow)
	key, err := newKey()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		tmpl       LeafTemplate
		validity   time.Duration
		compressed bool
	}{
		{"agent default", AgentTemplate(testClusterID, DefaultAgentValidity), DefaultAgentValidity, true},
		// 7 天与 90 天两端按原值过范围检查，测试构建里同样签得出（默认系数下 140 秒与 30 分钟）。
		{"agent lower bound", AgentTemplate(testClusterID, MinAgentValidity), MinAgentValidity, true},
		{"agent upper bound", AgentTemplate(testClusterID, MaxAgentValidity), MaxAgentValidity, true},
		{"host default", HostTemplate("node-1", DefaultHostValidity), DefaultHostValidity, true},
		{"host lower bound", HostTemplate("node-1", MinAgentValidity), MinAgentValidity, true},
		{"gateway tunnel", GatewayTunnelTemplate(), GatewayTunnelValidity, true},
		{"ingress", IngressTemplate(mustNames(t, "hub.example.test"), Names{}), IngressValidity, false},
		{"registry", RegistryTemplate(mustNames(t, "registry.example.test")), RegistryValidity, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 模板里始终是原值：范围检查对着它做。
			if tt.tmpl.Validity != tt.validity {
				t.Fatalf("template validity %s, want the unscaled %s", tt.tmpl.Validity, tt.validity)
			}
			want := tt.validity
			if tt.compressed {
				want = timescale.Scale(tt.validity)
			}
			if got := tt.tmpl.IssuedValidity(); got != want {
				t.Fatalf("IssuedValidity() = %s, want %s", got, want)
			}
			switch {
			case !tt.compressed || timescale.Factor() == 1:
				if want != tt.validity {
					t.Fatalf("issued validity %s differs from %s without compression", want, tt.validity)
				}
			case want >= tt.validity:
				t.Fatalf("test build (factor %d) did not compress %s: got %s", timescale.Factor(), tt.validity, want)
			}
			c, err := SignLeaf(p.ints[tt.tmpl.Issuer], key.Public(), tt.tmpl, testNow)
			if err != nil {
				t.Fatal(err)
			}
			// 生效时间往前 5 分钟不压缩；NotAfter 从签发时刻起算。
			if !c.NotBefore.Equal(wantNotBefore(testNow)) || !c.NotAfter.Equal(testNow.Add(want).Truncate(time.Second)) {
				t.Fatalf("validity %s–%s, want %s–%s", c.NotBefore, c.NotAfter, wantNotBefore(testNow), testNow.Add(want).Truncate(time.Second))
			}
		})
	}
}

// 探针（testdata/timescaleprobe）的输出：生产构建与测试时间构建（默认系数 4320）。
const (
	probeProdOutput = `timescale false 1
agent-default 720h0m0s -5m0s
agent-min 168h0m0s -5m0s
agent-max 2160h0m0s -5m0s
agent-prescaled 720h0m0s -5m0s
agent-6d rejected
agent-91d rejected
host-default 720h0m0s -5m0s
host-6d rejected
gateway-tunnel 720h0m0s -5m0s
ingress 8760h0m0s -5m0s
renew-after 359h57m30s`

	// 30 天压到 10 分钟，7 天与 90 天压到 140 秒与 30 分钟；先压缩再传进来的 10 分钟被拒；入口证书不压缩。
	// 续期点在签发后 (10 分钟 − 5 分钟)/2 = 2 分 30 秒（internal/timescale 包文档“不经过 Scale”第一项）。
	probeTestTimeOutput = `timescale true 4320
agent-default 10m0s -5m0s
agent-min 2m20s -5m0s
agent-max 30m0s -5m0s
agent-prescaled rejected
agent-6d rejected
agent-91d rejected
host-default 10m0s -5m0s
host-6d rejected
gateway-tunnel 10m0s -5m0s
ingress 8760h0m0s -5m0s
renew-after 2m30s`
)

// 用真实的构建核对两种构建里签进证书的有效期：go test 默认不带 matrtesttime，带这个构建约束的文件又只能在
// internal/timescale 里，所以测试构建这一侧靠把探针真的带标签编译一次来测。顺带核对这样的二进制（同注册控制器
// 一样导入 internal/pki）被 hack/verify-binaries.sh 拒绝，生产构建通过。
func TestTimescaleBuilds(t *testing.T) {
	if testing.Short() {
		t.Skip("要构建两个探针程序，-short 时跳过")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("找不到 go 命令")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("找不到 bash")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "hack", "verify-binaries.sh")
	outDir := t.TempDir()
	// 探针按默认系数运行，不受外面的环境变量影响。
	env := withoutEnv(os.Environ(), timescale.TestFactorEnv)

	build := func(t *testing.T, name string, flags ...string) string {
		t.Helper()
		bin := filepath.Join(outDir, name)
		args := append(append([]string{"build"}, flags...), "-o", bin, "./testdata/timescaleprobe")
		cmd := exec.Command(goBin, args...)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %s：%v\n%s", strings.Join(args, " "), err, out)
		}
		return bin
	}
	run := func(t *testing.T, bin string, extraEnv ...string) string {
		t.Helper()
		cmd := exec.Command(bin)
		cmd.Env = append(append([]string(nil), env...), extraEnv...)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("运行探针：%v\n%s", err, stderr.String())
		}
		return strings.TrimSpace(string(out))
	}
	verify := func(bin string) (string, error) {
		cmd := exec.Command(bash, script, filepath.Dir(bin), filepath.Base(bin))
		cmd.Env = append(append([]string(nil), env...), "GO="+goBin, "ROOT_DIR="+root)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	prod := build(t, "prod", "-trimpath")
	testTime := build(t, "testtime", "-trimpath", "-tags", "matrtesttime")

	t.Run("生产构建签出原值，不读压缩系数", func(t *testing.T) {
		if got := run(t, prod, timescale.TestFactorEnv+"=60"); got != probeProdOutput {
			t.Errorf("探针输出：\n%s\n期望：\n%s", got, probeProdOutput)
		}
	})
	t.Run("测试构建按默认系数压缩机器身份证书", func(t *testing.T) {
		if got := run(t, testTime); got != probeTestTimeOutput {
			t.Errorf("探针输出：\n%s\n期望：\n%s", got, probeTestTimeOutput)
		}
	})
	t.Run("测试构建系数为 1 时与生产构建签出的相同", func(t *testing.T) {
		got := run(t, testTime, timescale.TestFactorEnv+"=1")
		want := strings.Replace(probeProdOutput, "timescale false 1", "timescale true 1", 1)
		if got != want {
			t.Errorf("探针输出：\n%s\n期望：\n%s", got, want)
		}
	})
	t.Run("verify-binaries 放行生产构建", func(t *testing.T) {
		if report, err := verify(prod); err != nil {
			t.Fatalf("脚本应通过：%v\n%s", err, report)
		}
	})
	t.Run("verify-binaries 拒绝测试构建", func(t *testing.T) {
		report, err := verify(testTime)
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			t.Fatalf("脚本应以状态 1 失败，得到 %v\n%s", err, report)
		}
		for _, p := range []string{"带构建标签 matrtesttime", "含有符号 timescale.testScale"} {
			if !strings.Contains(report, p) {
				t.Errorf("脚本输出里没有 %q：\n%s", p, report)
			}
		}
	})
}

func withoutEnv(env []string, key string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, key+"=") {
			out = append(out, kv)
		}
	}
	return out
}
