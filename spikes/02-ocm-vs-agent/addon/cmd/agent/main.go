// Command agent 是 matr-agent 作为 OCM addon 时的替身，跑在成员集群里。
//
// 它只做三件事，用来检验 addon 的下发与状态回报走的是哪条路：
//  1. 维护本 addon 的 Lease（addon-framework 的 Lease 健康探测；由 klusterlet 读它、回报到 hub）。
//  2. --tenant-content=true 时，处理平台自有 CRD TenantContent：建出其中列出的命名空间，
//     把 status.phase 写为 Applied、status.observedDigest 写为 spec.digest。
//     hub 一侧经 ManifestWork 的状态反馈规则读回这两个字段。
//  3. 给了 --hub-kubeconfig 时，每 10 秒在 hub 的集群命名空间里写一次心跳 ConfigMap，
//     成败都打日志：这是 addon 自己访问 hub 的路径。
package main

import (
	"context"
	"flag"
	"os"
	"os/signal"
	"syscall"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/klog/v2"

	"open-cluster-management.io/addon-framework/pkg/lease"
)

var tenantContentGVR = schema.GroupVersionResource{Group: "spike.v02.local", Version: "v1alpha1", Resource: "tenantcontents"}

func main() {
	addonName := flag.String("addon-name", "v02-agent", "")
	addonNS := flag.String("addon-namespace", "open-cluster-management-agent-addon", "")
	clusterName := flag.String("cluster-name", "", "")
	hubKubeconfig := flag.String("hub-kubeconfig", "", "addon 注册得到的 hub kubeconfig；空表示不连 hub")
	tenantContent := flag.Bool("tenant-content", true, "是否处理 TenantContent")
	klog.InitFlags(nil)
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	cfg, err := rest.InClusterConfig()
	if err != nil {
		klog.Fatal(err)
	}
	kube := kubernetes.NewForConfigOrDie(cfg)
	dyn := dynamic.NewForConfigOrDie(cfg)

	go lease.NewLeaseUpdater(kube, *addonName, *addonNS).Start(ctx)

	if *hubKubeconfig != "" {
		go heartbeat(ctx, *hubKubeconfig, *clusterName, *addonName)
	}

	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		if *tenantContent {
			reconcileTenantContent(ctx, kube, dyn)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func reconcileTenantContent(ctx context.Context, kube kubernetes.Interface, dyn dynamic.Interface) {
	list, err := dyn.Resource(tenantContentGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		klog.V(2).Infof("列 TenantContent 失败：%v", err)
		return
	}
	for i := range list.Items {
		tc := &list.Items[i]
		digest, _, _ := unstructured.NestedString(tc.Object, "spec", "digest")
		observed, _, _ := unstructured.NestedString(tc.Object, "status", "observedDigest")
		if digest == observed {
			continue
		}
		nss, _, _ := unstructured.NestedStringSlice(tc.Object, "spec", "namespaces")
		for _, ns := range nss {
			_, err := kube.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
				Name: ns, Labels: map[string]string{"spike.v02.local/owned-by": tc.GetName()},
			}}, metav1.CreateOptions{})
			if err != nil && !apierrors.IsAlreadyExists(err) {
				klog.Errorf("建命名空间 %s 失败：%v", ns, err)
				return
			}
		}
		_ = unstructured.SetNestedField(tc.Object, "Applied", "status", "phase")
		_ = unstructured.SetNestedField(tc.Object, digest, "status", "observedDigest")
		if _, err := dyn.Resource(tenantContentGVR).Namespace(tc.GetNamespace()).UpdateStatus(ctx, tc, metav1.UpdateOptions{}); err != nil {
			klog.Errorf("回写 %s/%s 状态失败：%v", tc.GetNamespace(), tc.GetName(), err)
			continue
		}
		klog.Infof("已应用 TenantContent %s/%s，摘要 %s，命名空间 %d 个", tc.GetNamespace(), tc.GetName(), digest, len(nss))
	}
}

func heartbeat(ctx context.Context, kubeconfig, clusterName, addonName string) {
	name := addonName + "-heartbeat"
	for {
		err := func() error {
			cfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
			if err != nil {
				return err
			}
			cfg.Timeout = 10 * time.Second
			hub := kubernetes.NewForConfigOrDie(cfg)
			cms := hub.CoreV1().ConfigMaps(clusterName)
			data := map[string]string{"at": time.Now().UTC().Format(time.RFC3339)}
			cm, err := cms.Get(ctx, name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				_, err = cms.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name}, Data: data}, metav1.CreateOptions{})
				return err
			}
			if err != nil {
				return err
			}
			cm.Data = data
			_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
			return err
		}()
		if err != nil {
			klog.Errorf("hub 心跳失败：%v", err)
		} else {
			klog.Infof("hub 心跳成功：%s/%s", clusterName, name)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}
