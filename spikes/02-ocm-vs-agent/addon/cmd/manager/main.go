// Command manager 是验证 2 的 hub 侧 addon 管理器，用 OCM addon-framework v1.4.0 写成。
//
// 它注册两个 addon，用来分别检验 RFC 0002 §3.1 第 2 点里“addon 的安装与状态回报”的两种情形：
//
//   - v02-agent：不向 hub 注册任何凭据。安装经 ManifestWork 下发，健康经成员集群里的 Lease
//     由 klusterlet 代为回报。agent 自己不连 hub。
//   - v02-agent-reg：另声明一个 KubeClient 注册，agent 拿到一份 hub kubeconfig，
//     定期在 hub 的集群命名空间里写一个心跳 ConfigMap（matr-agent 若要自己访问 hub，就是这条路）。
//
// v02-agent 把一个平台自有 CRD（TenantContent，组 spike.v02.local）与 agent 替身一起装到成员集群；
// v02-agent-reg 只装 agent 替身（同一个镜像，另一组参数）。
// 在服务器上以进程方式运行，用 hub 的 kubeconfig；不进集群，不影响成员侧的占用统计。
package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/klog/v2"

	"open-cluster-management.io/addon-framework/pkg/addonfactory"
	"open-cluster-management.io/addon-framework/pkg/addonmanager"
	"open-cluster-management.io/addon-framework/pkg/agent"
	"open-cluster-management.io/addon-framework/pkg/utils"
	addonapiv1beta1 "open-cluster-management.io/api/addon/v1beta1"
	clusterv1 "open-cluster-management.io/api/cluster/v1"
)

//go:embed manifests
var fs embed.FS

const agentImage = "spike.local/v02-agent:dev"

func main() {
	kubeconfig := flag.String("kubeconfig", "", "hub 的 kubeconfig")
	klog.InitFlags(nil)
	flag.Parse()

	cfg, err := clientcmd.BuildConfigFromFlags("", *kubeconfig)
	if err != nil {
		klog.Fatal(err)
	}
	kubeClient := kubernetes.NewForConfigOrDie(cfg)

	mgr, err := addonmanager.New(cfg)
	if err != nil {
		klog.Fatal(err)
	}

	// 模板目录名不能互为前缀：addonfactory 按路径前缀收集模板文件。
	for _, a := range []struct {
		name string
		dir  string
		reg  bool
	}{{"v02-agent", "manifests/plain", false}, {"v02-agent-reg", "manifests/withreg", true}} {
		a := a
		f := addonfactory.NewAgentAddonFactory(a.name, fs, a.dir).
			WithGetValuesFuncs(func(c *clusterv1.ManagedCluster, addon *addonapiv1beta1.ManagedClusterAddOn) (addonfactory.Values, error) {
				return addonfactory.StructToValues(struct {
					AddonName        string
					ClusterName      string
					Image            string
					Registration     bool
					KubeConfigSecret string
				}{a.name, c.Name, agentImage, a.reg, fmt.Sprintf("%s-hub-kubeconfig", a.name)}), nil
			}).
			WithAgentHealthProber(&agent.HealthProber{Type: agent.HealthProberTypeLease})
		if a.reg {
			agentName := "v02"
			f = f.WithAgentRegistrationOption(&agent.RegistrationOption{
				Configurations:  agent.KubeClientSignerConfigurations(a.name, agentName),
				CSRApproveCheck: utils.DefaultCSRApprover(agentName),
				PermissionConfig: utils.NewRBACPermissionConfigBuilder(kubeClient).
					BindKubeClientRole(&rbacv1.Role{
						ObjectMeta: metav1.ObjectMeta{Name: "v02-agent-reg:heartbeat"},
						Rules: []rbacv1.PolicyRule{{
							APIGroups: []string{""}, Resources: []string{"configmaps"},
							Verbs: []string{"get", "create", "update"},
						}},
					}).Build(),
			})
		}
		addon, err := f.BuildTemplateAgentAddon()
		if err != nil {
			klog.Fatal(err)
		}
		if err := mgr.AddAgent(addon); err != nil {
			klog.Fatal(err)
		}
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := mgr.Start(ctx); err != nil {
		klog.Fatal(err)
	}
	klog.Info("addon 管理器已启动：v02-agent、v02-agent-reg")
	<-ctx.Done()
}
