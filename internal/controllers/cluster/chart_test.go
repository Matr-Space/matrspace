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
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/pki"
)

// 内核 chart 里多集群的两个模板（admission-multicluster.yaml、multicluster-rbac.yaml）在 envtest 里以渲染结果
// testdata/multicluster.yaml 为输入。改了模板之后重新渲染（要本机有 helm，或设 HELM 指向它）：
//
//	go test ./internal/controllers/cluster -run TestChartTestdata -update
//
// 渲染参数：release 名 matrspace，命名空间 matr-platform，ci/minimal-values.yaml；去掉随版本号变化的两个标签行，
// 免得每次改 chart 版本都要重新渲染。
//
// CI 的 Go job 里没有 helm，所以另有一项不需要 helm 的核对（TestChartTemplateLinesRendered）：模板里每一行不含
// 模板动作的文本（CEL 表达式、规则、YAML 注释）都必须原样出现在 testdata 里。改了 CEL 却忘了重新渲染，它就失败。

var update = flag.Bool("update", false, "rewrite testdata/multicluster.yaml from the chart (needs helm)")

const chartTestdata = "testdata/multicluster.yaml"

var chartTemplates = []string{"templates/admission-multicluster.yaml", "templates/multicluster-rbac.yaml"}

// versionLabel 匹配随 chart 与应用版本变化的标签行。
var versionLabel = regexp.MustCompile(`(?m)^\s*(helm\.sh/chart|app\.kubernetes\.io/version): .*\n`)

func renderChart(t *testing.T) []byte {
	t.Helper()
	return versionLabel.ReplaceAll(helmTemplate(t, "minimal-values.yaml", chartTemplates...), nil)
}

// helmTemplate 以 ci/<values> 渲染内核 chart 的模板 templates；找不到 helm 时跳过（带 -update 时失败）。
func helmTemplate(t *testing.T, values string, templates ...string) []byte {
	t.Helper()
	helm := os.Getenv("HELM")
	root := envtestutil.RootDir(t)
	if helm == "" {
		if p := filepath.Join(root, "bin", "helm"); fileExists(p) {
			helm = p
		} else if p, err := exec.LookPath("helm"); err == nil {
			helm = p
		}
	}
	if helm == "" {
		if *update {
			t.Fatal("-update needs helm: install it or set HELM")
		}
		t.Skip("helm not found (set HELM or put it on PATH); TestChartTemplateLinesRendered still checks the template text")
	}
	chart := filepath.Join(root, "charts", "matrspace")
	args := []string{"template", "matrspace", chart, "--namespace", "matr-platform",
		"-f", filepath.Join(chart, "ci", values)}
	for _, tpl := range templates {
		args = append(args, "--show-only", tpl)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(helm, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}
	return stdout.Bytes()
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// TestChartTestdataUpToDate 重新渲染两个模板，与 testdata 比对；带 -update 时改写 testdata。
func TestChartTestdataUpToDate(t *testing.T) {
	got := renderChart(t)
	if *update {
		if err := os.WriteFile(chartTestdata, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(chartTestdata)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale; re-render it with: go test ./internal/controllers/cluster -run TestChartTestdata -update", chartTestdata)
	}
}

// templateAction 匹配一个模板动作 {{ … }}（含注释 {{/* … */}}），可跨行。
var templateAction = regexp.MustCompile(`(?s)\{\{.*?\}\}`)

// TestChartTemplateLinesRendered 不需要 helm：模板里不含模板动作的每一行，都要出现在 testdata 里。
func TestChartTemplateLinesRendered(t *testing.T) {
	rendered, err := os.ReadFile(chartTestdata)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(rendered), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	root := envtestutil.RootDir(t)
	for _, tpl := range chartTemplates {
		src, err := os.ReadFile(filepath.Join(root, "charts", "matrspace", tpl))
		if err != nil {
			t.Fatal(err)
		}
		checked := 0
		for i, l := range strings.Split(templateAction.ReplaceAllStringFunc(string(src), markLines), "\n") {
			l = strings.TrimSpace(l)
			if l == "" || strings.Contains(l, actionMark) {
				continue
			}
			checked++
			if !have[l] {
				t.Errorf("%s:%d is not in %s (re-render it): %s", tpl, i+1, chartTestdata, l)
			}
		}
		if checked < 50 {
			t.Fatalf("%s: only %d literal lines checked; the comparison is broken", tpl, checked)
		}
	}
}

// actionMark 标出模板动作经过的行：这些行渲染后的文本取决于取值，不逐字核对。
const actionMark = "\x00"

// markLines 把一个模板动作换成它跨过的每一行上的标记，行号不变。
func markLines(s string) string {
	return strings.Repeat(actionMark+"\n", strings.Count(s, "\n")) + actionMark
}

// renderedPolicies 读 testdata 里的准入策略与绑定，按名字索引。
func renderedPolicies(t *testing.T) (map[string]*admissionregistrationv1.ValidatingAdmissionPolicy, map[string]*admissionregistrationv1.ValidatingAdmissionPolicyBinding) {
	t.Helper()
	data, err := os.ReadFile(chartTestdata)
	if err != nil {
		t.Fatal(err)
	}
	policies := map[string]*admissionregistrationv1.ValidatingAdmissionPolicy{}
	bindings := map[string]*admissionregistrationv1.ValidatingAdmissionPolicyBinding{}
	for _, doc := range strings.Split(string(data), "\n---\n") {
		var meta metav1.TypeMeta
		if err := yaml.Unmarshal([]byte(doc), &meta); err != nil {
			t.Fatalf("%s: %v", chartTestdata, err)
		}
		switch meta.Kind {
		case "ValidatingAdmissionPolicy":
			p := &admissionregistrationv1.ValidatingAdmissionPolicy{}
			if err := yaml.UnmarshalStrict([]byte(doc), p); err != nil {
				t.Fatalf("%s: %v", chartTestdata, err)
			}
			policies[p.Name] = p
		case "ValidatingAdmissionPolicyBinding":
			b := &admissionregistrationv1.ValidatingAdmissionPolicyBinding{}
			if err := yaml.UnmarshalStrict([]byte(doc), b); err != nil {
				t.Fatalf("%s: %v", chartTestdata, err)
			}
			bindings[b.Name] = b
		}
	}
	if len(policies) < 14 {
		t.Fatalf("%s: only %d policies parsed; the split is broken", chartTestdata, len(policies))
	}
	return policies, bindings
}

// localAdminCondition 是放行本地管理员的 matchCondition（决定 XK-48）：system:masters 与 kubeadm 的 admin.conf 所在的
// kubeadm:cluster-admins。
const localAdminCondition = "!has(request.userInfo.groups) || !('system:masters' in request.userInfo.groups || 'kubeadm:cluster-admins' in request.userInfo.groups)"

// agentOnlyPolicies 只按身份匹配 agent，不需要本地管理员的豁免。
var agentOnlyPolicies = map[string]bool{"matr-hub-agent-finalizer": true, "matr-hub-agent-lease": true}

// TestMulticlusterPoliciesBoundAndLocalAdmin 核对每条多集群准入策略：有同名的 Deny 绑定，failurePolicy 是 Fail；除只管
// agent 的两条之外，都以同一个 matchCondition 放行本地管理员的两个组（决定 XK-48：这里没有只认 system:masters 的破窗
// 策略）。新加的策略漏了绑定或只放行 system:masters，这里失败。
func TestMulticlusterPoliciesBoundAndLocalAdmin(t *testing.T) {
	policies, bindings := renderedPolicies(t)
	for name, p := range policies {
		b := bindings[name]
		if b == nil || b.Spec.PolicyName != name || !slices.Equal(b.Spec.ValidationActions, []admissionregistrationv1.ValidationAction{admissionregistrationv1.Deny}) {
			t.Errorf("%s: want a binding of the same name with validationActions [Deny], got %+v", name, b)
		}
		if p.Spec.FailurePolicy == nil || *p.Spec.FailurePolicy != admissionregistrationv1.Fail {
			t.Errorf("%s: failurePolicy must be Fail", name)
		}
		var exempt []string
		for _, c := range p.Spec.MatchConditions {
			if strings.Contains(c.Expression, "system:masters") || strings.Contains(c.Expression, localAdminGroup) {
				exempt = append(exempt, c.Name+": "+c.Expression)
			}
		}
		want := []string{"not-local-admin: " + localAdminCondition}
		if agentOnlyPolicies[name] {
			want = nil
		}
		if !slices.Equal(exempt, want) {
			t.Errorf("%s: local-admin exemption is %q, want %q", name, exempt, want)
		}
	}
	for name := range bindings {
		if policies[name] == nil {
			t.Errorf("binding %s has no policy", name)
		}
	}
}

// variable 返回策略 p 里名为 name 的变量的表达式。
func variable(t *testing.T, p *admissionregistrationv1.ValidatingAdmissionPolicy, name string) string {
	t.Helper()
	for _, v := range p.Spec.Variables {
		if v.Name == name {
			return v.Expression
		}
	}
	t.Fatalf("%s has no variable %s", p.Name, name)
	return ""
}

// TestApprovalPolicyMatchesEnrollmentDecision 核对把批准方式改离 Manual 与批准 Enrollment 要求的身份逐字相同
// （Checkpoint-1 审计 S5）：两处的 consoleAdmin 与 requireReauth 一样，批准方式的生效值在不设时是 Manual，与注册控制器
// 的 approvalMode 相同；判断的是“离开 Manual”，与注册控制器“只有 Manual 才等人工批准”同形，不点名 Automatic——CRD 的
// 枚举以后加了取值，策略照样拦得住改成它。
func TestApprovalPolicyMatchesEnrollmentDecision(t *testing.T) {
	policies, _ := renderedPolicies(t)
	approval, writes := policies["matr-cluster-registration-approval"], policies["matr-enrollment-writes"]
	if approval == nil || writes == nil {
		t.Fatal("matr-cluster-registration-approval or matr-enrollment-writes is missing")
	}
	for _, v := range []string{"consoleAdmin", "requireReauth", "extra", "cm"} {
		if a, w := variable(t, approval, v), variable(t, writes, v); a != w {
			t.Errorf("variable %s differs:\n%s\n%s", v, a, w)
		}
	}
	for _, v := range []string{"newApproval", "oldApproval"} {
		if e := variable(t, approval, v); !strings.HasSuffix(e, ": '"+string(clusterv1alpha1.ApprovalManual)+"'") {
			t.Errorf("%s must default to Manual like the registration controller: %s", v, e)
		}
	}
	if len(approval.Spec.Validations) != 1 {
		t.Fatalf("matr-cluster-registration-approval has %d validations, want 1", len(approval.Spec.Validations))
	}
	e := approval.Spec.Validations[0].Expression
	manual := "'" + string(clusterv1alpha1.ApprovalManual) + "'"
	for _, want := range []string{"variables.newApproval == " + manual, "variables.oldApproval != " + manual} {
		if !strings.Contains(e, want) {
			t.Errorf("the validation must test leaving Manual (%s): %s", want, e)
		}
	}
	if strings.Contains(e, string(clusterv1alpha1.ApprovalAutomatic)) {
		t.Errorf("the validation must not name Automatic; any value other than Manual is auto-approval: %s", e)
	}
}

// enrollmentStatusFields 返回 EnrollmentStatus 各字段的 JSON 名。
func enrollmentStatusFields(t *testing.T) []string {
	t.Helper()
	var fields []string
	typ := reflect.TypeFor[clusterv1alpha1.EnrollmentStatus]()
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if name == "" || name == "-" {
			t.Fatalf("EnrollmentStatus.%s has no JSON name", typ.Field(i).Name)
		}
		fields = append(fields, name)
	}
	return fields
}

// TestEnrollmentStatusPolicyCoversAllFields 核对 matr-enrollment-status 的“网关只写 firstSeenTime”逐个比较了
// EnrollmentStatus 除 firstSeenTime 之外的每个字段，envtest 的 statusMutations 也逐个有改法。CEL 不能整体比较去掉一个
// 字段的对象，策略只能列字段；给 EnrollmentStatus 加了字段而策略没跟上，网关就能改写新字段，这里失败。
func TestEnrollmentStatusPolicyCoversAllFields(t *testing.T) {
	policies, _ := renderedPolicies(t)
	p := policies["matr-enrollment-status"]
	if p == nil {
		t.Fatal("matr-enrollment-status is missing")
	}
	var unchanged string
	for _, v := range p.Spec.Validations {
		if strings.Contains(v.Message, "may only write status.firstSeenTime") {
			unchanged = v.Expression
		}
	}
	if unchanged == "" {
		t.Fatal("matr-enrollment-status has no validation that keeps the other status fields unchanged")
	}
	cmp := func(f string) string { return "object.?status.?" + f + " == oldObject.?status.?" + f }
	fields := enrollmentStatusFields(t)
	if !slices.Contains(fields, "firstSeenTime") {
		t.Fatal("EnrollmentStatus has no firstSeenTime")
	}
	var want []string
	for _, f := range fields {
		if f == "firstSeenTime" {
			if strings.Contains(unchanged, cmp(f)) {
				t.Errorf("the policy must not keep firstSeenTime unchanged")
			}
			continue
		}
		want = append(want, f)
		if !strings.Contains(unchanged, cmp(f)) {
			t.Errorf("matr-enrollment-status does not keep status.%s unchanged for the gateway", f)
		}
	}
	if got := slices.Sorted(maps.Keys(statusMutations)); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
		t.Errorf("statusMutations covers %v, want %v", got, slices.Sorted(slices.Values(want)))
	}
	if n := strings.Count(unchanged, " == oldObject.?status.?"); n != len(want) {
		t.Errorf("the policy compares %d status fields, EnrollmentStatus has %d besides firstSeenTime", n, len(want))
	}
}

// chartValues 读内核 chart 的 values.yaml 或 ci 下的一份取值文件。
func chartValues(t *testing.T, rel string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(envtestutil.RootDir(t), "charts", "matrspace", rel))
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := yaml.Unmarshal(data, &v); err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	return v
}

// TestAgentCertificateValidityValue 核对 controllerManager.agentCertificateValidity 与注册控制器、internal/pki 一致：默认值
// 等于 pki.DefaultAgentValidity；schema 的模式恰好收 [pki.MinAgentValidity, pki.MaxAgentValidity] 里的整小时，且都能被
// Go 的 time.ParseDuration 解析（--agent-certificate-validity 是 Go 的时长）；ci/full-values.yaml 给一个合法的非默认值。
func TestAgentCertificateValidityValue(t *testing.T) {
	cm, _ := chartValues(t, "values.yaml")["controllerManager"].(map[string]any)
	def, _ := cm["agentCertificateValidity"].(string)
	if d, err := time.ParseDuration(def); err != nil || d != pki.DefaultAgentValidity {
		t.Fatalf("default agentCertificateValidity %q = %v (%v), want %v", def, d, err, pki.DefaultAgentValidity)
	}

	raw, err := os.ReadFile(filepath.Join(envtestutil.RootDir(t), "charts", "matrspace", "values.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties struct {
			ControllerManager struct {
				Required   []string `json:"required"`
				Properties struct {
					AgentCertificateValidity struct {
						Type    string `json:"type"`
						Pattern string `json:"pattern"`
					} `json:"agentCertificateValidity"`
				} `json:"properties"`
			} `json:"controllerManager"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	cms := schema.Properties.ControllerManager
	if !slices.Contains(cms.Required, "agentCertificateValidity") || cms.Properties.AgentCertificateValidity.Type != "string" {
		t.Fatalf("controllerManager.agentCertificateValidity must be a required string: %+v", cms)
	}
	re := regexp.MustCompile(cms.Properties.AgentCertificateValidity.Pattern)
	for h := range 3000 {
		v := fmt.Sprintf("%dh", h)
		d := time.Duration(h) * time.Hour
		want := d >= pki.MinAgentValidity && d <= pki.MaxAgentValidity
		if got := re.MatchString(v); got != want {
			t.Errorf("schema accepts %s = %v, want %v", v, got, want)
		}
	}
	for _, v := range []string{"", "720", "30d", "720h0m0s", "0720h", "720H", " 720h", "720h ", "-720h", "720.5h", "43200m"} {
		if re.MatchString(v) {
			t.Errorf("schema accepts %q", v)
		}
	}

	full, _ := chartValues(t, filepath.Join("ci", "full-values.yaml"))["controllerManager"].(map[string]any)
	if v, _ := full["agentCertificateValidity"].(string); v == def || !re.MatchString(v) {
		t.Errorf("ci/full-values.yaml must set a valid non-default agentCertificateValidity, got %q", v)
	}
}

// TestAgentCertificateValidityRendered 渲染 controller-manager 的 Deployment，核对取值原样传给
// --agent-certificate-validity（参数加引号）。没有 helm 时跳过，同 TestChartTestdataUpToDate。
func TestAgentCertificateValidityRendered(t *testing.T) {
	for values, want := range map[string]string{"minimal-values.yaml": "720h", "full-values.yaml": "336h"} {
		out := helmTemplate(t, values, "templates/controller-manager-deployment.yaml")
		if line := `- "--agent-certificate-validity=` + want + `"`; !strings.Contains(string(out), line) {
			t.Errorf("%s: the deployment does not pass %s:\n%s", values, line, out)
		}
	}
}
