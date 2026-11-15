// Package harness 是两个原型共用的测试设施：envtest（真实的 kube-apiserver 与 etcd）、按 CRD 落点的命名空间与
// ResourceQuota、副本进程、OAuth 客户端、各场景与结果记录。它只讲协议，不认识任何一个库。
package harness

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"spike.local/authserverlib/internal/kstore"
	"spike.local/authserverlib/internal/spec"
)

// Env 是一套 envtest 控制面。
type Env struct {
	Cfg        *rest.Config
	Kubeconfig string
	Dir        string
	EtcdURL    string
	K          kubernetes.Interface
	te         *envtest.Environment
}

// 对象数上限（RFC 0001 §8.1 的容量预算）。
var DefaultQuota = map[string]string{
	"count/oauthgrants.iam.matrspace.com":             "20000",
	"count/oauthauthorizationcodes.iam.matrspace.com": "2000",
	"count/revocations.iam.matrspace.com":             "10000",
}

// SpikeRoot 返回原型根目录（含 config/crds.yaml）。
func SpikeRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// assets 找 envtest 资产：KUBEBUILDER_ASSETS，或仓库根目录的 bin/k8s/1.37.0-<os>-<arch>。
func assets(t testing.TB) string {
	if p := os.Getenv("KUBEBUILDER_ASSETS"); p != "" {
		return p
	}
	p := filepath.Join(SpikeRoot(), "..", "..", "bin", "k8s", fmt.Sprintf("1.37.0-%s-%s", runtime.GOOS, runtime.GOARCH))
	if _, err := os.Stat(filepath.Join(p, "kube-apiserver")); err != nil {
		t.Skipf("找不到 envtest 资产：设置 KUBEBUILDER_ASSETS（%v）", err)
	}
	return p
}

// EtcdFsync 为真时 envtest 的 etcd 不带 --unsafe-no-fsync（见 StartEnv）。
func EtcdFsync() bool { return os.Getenv("SPIKE_ETCD_FSYNC") == "1" }

// StartEnv 启动 envtest，装 CRD，建命名空间与 ResourceQuota。
func StartEnv(t testing.TB) *Env {
	t.Helper()
	te := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join(SpikeRoot(), "config")},
		ErrorIfCRDPathMissing: true,
		BinaryAssetsDirectory: assets(t),
	}
	// envtest 默认给 etcd 加 --unsafe-no-fsync=true（controller-runtime 的 controlplane/etcd.go），WAL 不落盘。
	// SPIKE_ETCD_FSYNC=1 时显式关掉它，etcd 按生产的方式 fsync。
	if EtcdFsync() {
		etcd := &envtest.Etcd{}
		etcd.Configure().Set("unsafe-no-fsync", "false")
		te.ControlPlane.Etcd = etcd
	}
	cfg, err := te.Start()
	if err != nil {
		t.Fatalf("envtest: %v", err)
	}
	t.Cleanup(func() { _ = te.Stop() })
	cfg.QPS, cfg.Burst = 2000, 4000
	dir := t.TempDir()
	kc := filepath.Join(dir, "kubeconfig")
	if err := writeKubeconfig(cfg, kc); err != nil {
		t.Fatal(err)
	}
	k := kubernetes.NewForConfigOrDie(cfg)
	ctx := context.Background()
	if _, err := k.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	qctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go runQuotaController(qctx, cfg, k)
	if err := SetQuota(ctx, k, DefaultQuota); err != nil {
		t.Fatal(err)
	}
	return &Env{Cfg: cfg, Kubeconfig: kc, Dir: dir, EtcdURL: te.ControlPlane.Etcd.URL.String(), K: k, te: te}
}

// SetQuota 创建或更新 matr-identity 里的 ResourceQuota，并等到 status 里出现新的上限。
func SetQuota(ctx context.Context, k kubernetes.Interface, hard map[string]string) error {
	rl := corev1.ResourceList{}
	for n, v := range hard {
		rl[corev1.ResourceName(n)] = resource.MustParse(v)
	}
	q := &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: "identity-objects", Namespace: spec.Namespace}, Spec: corev1.ResourceQuotaSpec{Hard: rl}}
	cur, err := k.CoreV1().ResourceQuotas(spec.Namespace).Get(ctx, q.Name, metav1.GetOptions{})
	if err != nil {
		_, err = k.CoreV1().ResourceQuotas(spec.Namespace).Create(ctx, q, metav1.CreateOptions{})
	} else {
		cur.Spec.Hard = rl
		_, err = k.CoreV1().ResourceQuotas(spec.Namespace).Update(ctx, cur, metav1.UpdateOptions{})
	}
	if err != nil {
		return err
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		cur, err := k.CoreV1().ResourceQuotas(spec.Namespace).Get(ctx, q.Name, metav1.GetOptions{})
		if err == nil {
			ok := true
			for n, v := range rl {
				if got, has := cur.Status.Hard[n]; !has || got.Cmp(v) != 0 {
					ok = false
				}
			}
			if ok {
				return nil
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("quota status not updated")
}

// runQuotaController 是 kube-controller-manager 里 ResourceQuota 控制器的替身（envtest 不带它）：
// 每秒按实际对象数重算 status.used，并把 spec.hard 抄到 status.hard。没有它，配额准入会因“status 未知”拒绝一切创建；
// 删除对象后 used 也不会回落。准入插件自己在每次创建时以比较并交换增加 used，这一部分是真实的。
// 计数用 limit=1 的 list 读 remainingItemCount，不搬对象；写 status 时冲突就立即重读重试，免得一直输给准入插件。
func runQuotaController(ctx context.Context, cfg *rest.Config, k kubernetes.Interface) {
	st, err := kstore.New(cfg, spec.Namespace)
	if err != nil {
		return
	}
	tk := time.NewTicker(time.Second)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
		used := corev1.ResourceList{
			"count/oauthgrants.iam.matrspace.com":             *resource.NewQuantity(int64(fastCount(ctx, st, &kstore.OAuthGrantList{})), resource.DecimalSI),
			"count/oauthauthorizationcodes.iam.matrspace.com": *resource.NewQuantity(int64(fastCount(ctx, st, &kstore.OAuthAuthorizationCodeList{})), resource.DecimalSI),
			"count/revocations.iam.matrspace.com":             *resource.NewQuantity(int64(fastCount(ctx, st, &kstore.RevocationList{})), resource.DecimalSI),
		}
		for i := 0; i < 20; i++ {
			q, err := k.CoreV1().ResourceQuotas(spec.Namespace).Get(ctx, "identity-objects", metav1.GetOptions{})
			if err != nil {
				break
			}
			q.Status.Hard = q.Spec.Hard
			q.Status.Used = used
			if _, err = k.CoreV1().ResourceQuotas(spec.Namespace).UpdateStatus(ctx, q, metav1.UpdateOptions{}); err == nil {
				break
			}
		}
	}
}

func writeKubeconfig(cfg *rest.Config, path string) error {
	c := clientcmdapi.NewConfig()
	c.Clusters["envtest"] = &clientcmdapi.Cluster{Server: cfg.Host, CertificateAuthorityData: cfg.CAData}
	c.AuthInfos["envtest"] = &clientcmdapi.AuthInfo{ClientCertificateData: cfg.CertData, ClientKeyData: cfg.KeyData, Token: cfg.BearerToken}
	c.Contexts["envtest"] = &clientcmdapi.Context{Cluster: "envtest", AuthInfo: "envtest"}
	c.CurrentContext = "envtest"
	return clientcmd.WriteToFile(*c, path)
}

// LoadKubeconfig 读副本进程用的 kubeconfig。
func LoadKubeconfig(path string) (*rest.Config, error) {
	cfg, err := clientcmd.BuildConfigFromFlags("", path)
	if err != nil {
		return nil, err
	}
	cfg.QPS, cfg.Burst = 2000, 4000
	return cfg, nil
}

// EtcdSize 先把 etcd 压缩到当前修订号，再返回数据库的总大小与在用大小（字节）。
func (e *Env) EtcdSize(ctx context.Context, compact bool) (dbSize, inUse int64, rev int64, err error) {
	cli, err := clientv3.New(clientv3.Config{Endpoints: []string{e.EtcdURL}, DialTimeout: 5 * time.Second})
	if err != nil {
		return 0, 0, 0, err
	}
	defer cli.Close()
	st, err := cli.Status(ctx, e.EtcdURL)
	if err != nil {
		return 0, 0, 0, err
	}
	rev = st.Header.Revision
	if compact {
		if _, err = cli.Compact(ctx, rev, clientv3.WithCompactPhysical()); err != nil {
			return 0, 0, 0, err
		}
		if st, err = cli.Status(ctx, e.EtcdURL); err != nil {
			return 0, 0, 0, err
		}
	}
	return st.DbSize, st.DbSizeInUse, rev, nil
}

// EtcdDefragSize 整理 etcd 碎片，返回之后的数据库大小（字节）。
func (e *Env) EtcdDefragSize(ctx context.Context) (int64, error) {
	cli, err := clientv3.New(clientv3.Config{Endpoints: []string{e.EtcdURL}, DialTimeout: 5 * time.Second})
	if err != nil {
		return 0, err
	}
	defer cli.Close()
	dctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if _, err := cli.Defragment(dctx, e.EtcdURL); err != nil {
		return 0, err
	}
	st, err := cli.Status(ctx, e.EtcdURL)
	if err != nil {
		return 0, err
	}
	return st.DbSize, nil
}

// EtcdPrefixBytes 统计某个前缀下全部键值的字节数与个数（不含 etcd 的页面开销）。
func (e *Env) EtcdPrefixBytes(ctx context.Context, prefix string) (bytes int64, count int64, err error) {
	cli, err := clientv3.New(clientv3.Config{Endpoints: []string{e.EtcdURL}, DialTimeout: 5 * time.Second})
	if err != nil {
		return 0, 0, err
	}
	defer cli.Close()
	resp, err := cli.Get(ctx, prefix, clientv3.WithPrefix())
	if err != nil {
		return 0, 0, err
	}
	for _, kv := range resp.Kvs {
		bytes += int64(len(kv.Key) + len(kv.Value))
	}
	return bytes, int64(len(resp.Kvs)), nil
}

// EtcdDiskMetrics 读 etcd 的 /metrics，取 WAL fsync 与后端提交两个直方图：次数、平均与按桶估的 P99（毫秒）。
// --unsafe-no-fsync=true 时 WAL 不做 fsync，etcd_disk_wal_fsync_duration_seconds 的次数为 0，可据此确认开关生效。
func (e *Env) EtcdDiskMetrics(ctx context.Context) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.EtcdURL+"/metrics", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	for _, name := range []string{"etcd_disk_wal_fsync_duration_seconds", "etcd_disk_backend_commit_duration_seconds"} {
		var count, sum float64
		type bucket struct{ le, n float64 }
		bs := []bucket{}
		for _, line := range strings.Split(string(body), "\n") {
			f := strings.Fields(line)
			if len(f) != 2 {
				continue
			}
			v, err := strconv.ParseFloat(f[1], 64)
			if err != nil {
				continue
			}
			switch {
			case f[0] == name+"_count":
				count = v
			case f[0] == name+"_sum":
				sum = v
			case strings.HasPrefix(f[0], name+`_bucket{le="`):
				le := strings.TrimSuffix(strings.TrimPrefix(f[0], name+`_bucket{le="`), `"}`)
				if le == "+Inf" {
					continue
				}
				if x, err := strconv.ParseFloat(le, 64); err == nil {
					bs = append(bs, bucket{x, v})
				}
			}
		}
		m := map[string]any{"count": count}
		if count > 0 {
			m["avg_ms"] = sum / count * 1000
			sort.Slice(bs, func(i, j int) bool { return bs[i].le < bs[j].le })
			for _, b := range bs {
				if b.n >= 0.99*count {
					m["p99_le_ms"] = b.le * 1000 // P99 落在这个桶的上界以内
					break
				}
			}
		}
		out[name] = m
	}
	return out, nil
}
