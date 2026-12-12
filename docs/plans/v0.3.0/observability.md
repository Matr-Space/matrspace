# Implementation spec X2: observability-min (exit criterion 7, plus the metrics that criterion 4 needs)

| | |
|---|---|
| Stream | X2 "observability-min" (`plan.md` §7, X2 row). Must land before the `v0.3.0` tag (plan §7, R-1 rule) |
| Exit criteria served | **#7** in full: "指标后端没有绕过网关的访问入口；租户用户经控制台、kubectl、MCP 任何一条路径都读不到其他租户或其他集群的指标" (design 11.4). **#4**, metrics half: the GPU usage series and the console panel a cluster admin uses. GPU discovery and the GPU operator belong to X4 |
| Normative sources | design 3.2 (delivery forms; "基础监控、GPU 监控 … 内置模块"), 3.3 ("可观测数据" row), 4.1 (hard constraint 5; "可观测访问代理"), 4.3 decision-point table, §5 (可观测 row, community-edition table), §6 (`observability.matrspace.com`), 7.5 (VictoriaMetrics row), 10.2 ("可观测隔离" test), 11.3 (A line, phase one), 11.4 #4 and #7, 11.5; RFC 0001 §3.1 (collector principal), §3.2, §4.1, §4.2, §5.5, §11.1, §11.3, §11.4 point 6, §12.1, §15 ("查询项目 B 的指标" row, v0.3); RFC 0002 §5.1, §5.5, §6.1–§6.4, §7.1 (decision H-5), §13.1; RFC 0003 §3.8, §5.12, §7.2, §12.3; decisions H-2, H-3, H-11, D-2, R-3, R-6, R-8; plan K16, K44, K55, K58, §2.7 |
| Baseline | `main` @ `300fa6f`. `internal/gateway/routes.go` already mounts `/ext/-/observability/`, and it returns 501 (`Handlers.Observability` is nil). There is no backend, collector, write path or console page |
| Read-only | Nothing in the repo was changed. Names below are proposals; the deviations go into the decision record (X2.0) before any code is written (H-11) |
| Size unit | person-days (pd): S = 2, M = 4, L = 8, XL = 13 (plan §0) |

Conventions: "§" means RFC 0001 unless prefixed. **MUST** means the item is needed for the exit criteria. "OB-n" refers to decision rows in §2.

---

## 0. Summary of the design (minimal subset)

1. **Backend.** VictoriaMetrics **single-node, community v1.158.0** (Apache-2.0; released 2026-12-07). It is the hub-side half of the future first-party extension `observability`: Helm release `observability` in `matr-ext-observability` (RFC 0003 §5.12, §12.3). Images are the upstream `-scratch` variants, referenced by digest. There is no operator and there are no CRDs.
2. **Collector.** **vmagent v1.158.0**, one per cluster, as the member-side half of the same extension: release `observability-cluster` in `matr-ext-observability` (on the hub cluster itself, `matr-ext-observability-cluster`). It is delivered as a built-in `Component` Bundle through X3 (RFC 0002 §6.2/§6.3). It scrapes kubelet `/metrics/resource` and `/metrics/cadvisor` (two allowlisted series), plus annotated Pods in platform namespaces only. The GPU exporter is one of those Pods.
3. **Write path (per-cluster credential, cluster label overwritten).** vmagent → **metrics relay** → gateway write proxy → VictoriaMetrics.
   - The relay authenticates vmagent with an audience-bound, Pod-bound projected ServiceAccount token, checked by TokenReview.
   - On a member, the relay runs inside `matr-agent` and forwards over connection (2) to the new machine endpoint `POST /agent/v1/metrics/write`. That endpoint is authenticated by the cluster's **agent machine certificate** (`matr:agent:<ID>`), which is the per-cluster credential.
   - On the hub cluster, the relay runs inside the gateway on a hub-internal port.
   - The write proxy deletes every reserved label the client sent and stamps **`cluster_id=<immutable cluster ID>`** (OB-2, OB-9).
4. **Read path (no user PromQL).**
   - `GET /ext/-/observability/query/{id}?cluster=<name>[&start&end&step]` runs only queries from a compiled-in fixed catalog. Clients cannot supply a query string.
   - The gateway resolves the cluster once. It then performs a **SubjectAccessReview on the hub** for `observability.matrspace.com/metrics` `get` in `matr-cluster-<name>`, using the K16 `selfsar` helper (placeholder user, trimmed groups, extras). The result is cached for 10 s (§11.1, §11.3, §11.4 point 6).
   - The cluster ID is re-checked after the SAR. The query is rendered with a `cluster_id` matcher on every selector and is sent with `extra_label=cluster_id=<ID>` as a second, independent filter.
   - The gateway re-serializes the backend's response into its own schema (hard constraint 5).
   - Phase one serves **cluster scope only**: platform admins and **cluster admins only** (design 4.1, 11.3; RFC 0001 §11.3), which needs the catalog change in OB-5.
5. **No bypass.** The backend namespaces get a default-deny NetworkPolicy for ingress and egress. Exactly one allow rule exists: gateway Pods → VictoriaMetrics `:8428`. On bootstrapped hubs Cilium 1.20.5 enforces it.
   - Defence in depth: the backend requires basic auth, held only by the gateway; vmagent's own HTTP endpoints require basic auth; the relay requires the vmagent token.
   - Services are ClusterIP only. There is no `hostNetwork`, no `hostPort`, and no Ingress or Route.
   - MCP has no observability tool, and MCP tokens are rejected on `/ext` (§3.2).
6. **Console.** The built-in module "基础监控" adds a cluster-scoped page `/console/clusters/<c>/monitoring` (CPU, memory, Pods, top namespaces, per node, collector freshness, and a GPU panel). It uses only `@matrspace/sdk` (RFC 0003 §12.3 rule 5) and a dependency-free SVG chart.
7. **Proof.**
   - kind (kube-network-policies enforces NetworkPolicy in kind v0.33.0) covers all logic, all three access paths and synthetic GPU series.
   - The lab covers the real offline install with Cilium, real agents on two member VMs, cross-cluster isolation and write spoofing.
   - **Not provable with available resources:** real GPU metrics (there is no GPU host) and Alma 9 (there is no VM). See §12.

Size: **≈50 pd** in 14 items (§13). The plan's estimate was 30–40 pd; the difference is explained in §13.

---

## 1. Facts checked for this spec (2026-12-10; do not re-derive)

| Fact | Source |
|---|---|
| Latest VictoriaMetrics community release is **v1.158.0** (GitHub release 2026-12-07; notes "Released at 2026-12-04"). LTS lines (v1.148.x, v1.136.x, v1.122.x) publish **enterprise-only** assets, so the design 5 table holds ("长期支持线 → 不依赖") | GitHub API `repos/VictoriaMetrics/VictoriaMetrics/releases`; v1.148.11 release body and assets |
| v1.158.0 security fixes: (a) **GHSA-4rq4-m962-f6vc**: multiple `extra_filters` were OR-merged, now AND-merged; setups enforcing **only `extra_label` were not affected**; (b) GHSA-xf94-7395-3395: state-changing endpoints reject GET and cross-origin requests; (c) base image Alpine 3.25.0 | v1.158.0 release notes |
| `extra_label=<name>=<value>` on query APIs "would automatically add `{…}` label filters to the given query", intended to be set by an auth proxy | `docs/victoriametrics/README.md` @ v1.158.0, "Prometheus querying API enhancements" |
| VictoriaMetrics HTTP server: `-httpAuth.username`/`-httpAuth.password` protect every path except `/health`, `/ping`, `/-/healthy`, `/-/ready`, `/robots.txt`. `/metrics`, `/flags` and `/debug/pprof` fall back to basic auth when their `*AuthKey` is unset. Password flags accept `file:///abs/path` and are re-read from the file | `lib/httpserver/httpserver.go`, `lib/flagutil/password.go` @ v1.158.0 |
| vmagent: `-remoteWrite.bearerTokenFile` "is re-read from the file every second" (projected-token rotation works); `-remoteWrite.forcePromProto`, `-remoteWrite.flushInterval` (default 1s), `-remoteWrite.maxBlockSize` (default 8388608), `-remoteWrite.tmpDataPath`, `-remoteWrite.maxDiskUsagePerURL`, `-httpAuth.*` all exist. vmagent uses the VictoriaMetrics protocol by default since v1.116.0 unless forced to Prometheus | `app/vmagent/remotewrite/client.go`, `docs/victoriametrics/vmagent.md`, `vmagent_common_flags.md` @ v1.158.0 |
| VictoriaMetrics flags used below exist: `-retentionPeriod`, `-storageDataPath`, `-search.maxQueryDuration`, `-search.maxConcurrentRequests`, `-search.maxUniqueTimeseries`, `-search.maxPointsPerTimeseries`, `-search.maxResponseSeries`, `-search.logSlowQueryDuration`, `-maxInsertRequestSize`, `-deleteAuthKey`, `-snapshotAuthKey`, `-forceMergeAuthKey`, `-search.resetCacheAuthKey`, `-denyQueryTracing`, `-loggerFormat` | `victoria_metrics_common_flags.md` @ v1.158.0 |
| `-scratch` images are built `FROM scratch` with CA certificates copied from `alpine:3.25.0`, Go 1.27.4, `--sbom=true` (so the index carries attestation manifests) | `deployment/docker/Makefile` @ v1.158.0 |
| Docker Hub digests observed 2026-12-10 (re-verified by `fetch-images`; never hand-edited, plan §2.7): `victoriametrics/victoria-metrics:v1.158.0-scratch` index `sha256:9f41a91a12e6e71405f6312110a2e1c624be056bc0438de351b86b3a8afaa93d`, linux/amd64 `sha256:35869f9e1eb02fe83698d5ce3b3b0e6b6af30496dce680bb5f168cec10fde0de`; `victoriametrics/vmagent:v1.158.0-scratch` index `sha256:0f1a603f7568dd7889d00bb3330513e1dde6ed2da46aca8db1411f29b96f6585`, linux/amd64 `sha256:cc6fa04fa9073c6966f7077d5589c467d6d495afd0577e3fed4e00f468cfccb8` | `hub.docker.com/v2/repositories/victoriametrics/{victoria-metrics,vmagent}/tags` |
| VictoriaMetrics LICENSE @ v1.158.0 is Apache-2.0; `github.com/VictoriaMetrics/metricsql` v0.87.6 is Apache-2.0 (deps: `VictoriaMetrics/metrics`, `valyala/*`, `x/sys`) | raw LICENSE files; metricsql tags and go.mod |
| GPU operator **v26.7.3** (2026-11-17) ships dcgm-exporter `4.7.0-4.9.0-distroless`. dcgm-exporter **4.9.0 renamed** metrics: `DCGM_FI_DEV_GPU_UTIL` (%) → `DCGM_FI_DEV_GPU_UTIL_RATIO`; `DCGM_FI_DEV_FB_USED`/`_FREE` (MiB) → `DCGM_FI_DEV_FB_USED_BYTES`/`_FREE_BYTES`, plus `DCGM_FI_DEV_FB_CAPACITY_BYTES`. 4.8.4 still has the old names | `NVIDIA/gpu-operator` v26.7.3 `deployments/gpu-operator/values.yaml`; `NVIDIA/dcgm-exporter` `etc/default-counters.csv` @ 4.8.4/4.9.0/4.10.0 |
| kind **v0.24.0+** default CNI enforces NetworkPolicy ("network policy support using sigs.k8s.io/kube-network-policies"); the repo pins kind v0.33.0 | kind GitHub releases; `Makefile` `KIND_VERSION ?= v0.33.0` |
| `github.com/klauspost/compress v1.19.0` and `google.golang.org/protobuf` are already in the module graph (`go.sum`/`go.mod` indirect) | repo `go.sum`, `go.mod` |
| The gateway ClusterRole already has `tokenreviews create` and `subjectaccessreviews create` | `charts/matrspace/templates/apiserver-rbac.yaml` |
| `matr-agent` has `tokenreviews`/`subjectaccessreviews create`, "只用于自身指标端点" (H-5) | `charts/matr-agent/templates/rbac.yaml`; RFC 0002 §7.1; MC-13 |
| Tenant ceiling (RFC 0002 App. B.9) and `matrspace.nonSensitiveRead` contain **no** `services/proxy`, `pods/proxy` or `nodes/proxy` | RFC 0002 B.9; `charts/matrspace/templates/_helpers.tpl` |
| Tenancy catalog: `cluster-view` hubRules = `observability.matrspace.com metrics get`, levels Global/Cluster; included by GlobalRole `platform-admin`, `platform-viewer` and MemberClusterRole `admin`, `viewer` | [`tenancy.md`](tenancy.md) §5 |
| MCP spec: the `observability.matrspace.com` virtual resources are deferred in the MCP read list (【延】; "随可观测扩展（阶段二）") | [`mcp.md`](mcp.md) §15.3 note, §20 table |
| No spike prototype covers observability (searched all `spike/*` branches; spike/07 has only a Perses embed lab, spike/06 only a comment) | `git grep` over spike branches |

---

## 2. Decisions to record before code (X2.0; "负责人授权编排者代定", H-11)

| # | Decision | Basis | Not chosen |
|---|---|---|---|
| OB-1 | **Backend and collector**: VictoriaMetrics single-node and vmagent, community **v1.158.0**, `-scratch` images, own minimal charts `charts/observability` and `charts/observability-cluster`. No VictoriaMetrics operator, no CRDs, no Grafana | design §5 (VictoriaMetrics; single-node + forced label filter, 13.1 #29); 7.5 (community); plan §7 X2 row; v1.158.0 is the first release with the extra-filter AND fix | `victoria-metrics-k8s-stack` (operator and CRDs, which RFC 0003 §12.3 rule 2 would complicate; Grafana is AGPL and excluded by design §5); OTel Collector as the phase-one collector (design §5 names it for the phase-two extension and §5 still leaves scraping open: "抓取方式…在可观测扩展设计里定"; the write path below is collector-agnostic remote-write, so the extension can swap collectors) |
| OB-2 | **Write credential and path.** RFC 0001 §3.1's collector principal `matr:collector:<ID>` is realized in phase one as "the agent writes on the collector's behalf". The credential is the cluster's agent machine certificate on the new machine endpoint `POST /agent/v1/metrics/write`; the gateway audits the subject `matr:collector:<ID>` with `via matr:agent:<ID>`. vmagent → relay authentication is a TokenReview of a projected token with audience `matrspace.com/metrics-relay`; the token must be Pod-bound and the expected SA is fixed. The write proxy removes reserved labels and stamps `cluster_id` (RFC 0001 §3.1 "待可观测扩展设计"; design 4.1 "写入：…按集群签发的凭据…覆盖写入…集群标签，丢弃客户端自带的同名…标签"). **Extends H-5**: the agent's TokenReview right now also authenticates the relay (RFC 0002 §7.1 note). Adds a row to RFC 0002 §6.1 (connection (2) carries metrics upload) and §5.1 (machine endpoint) | Reuses the existing per-cluster, revocable credential (no new certificate kind or issuance flow); RFC 0002 §5.1 "机器端点只接受机器证书" stays intact | A separate collector certificate (new enrollment kind, Secret distribution into the extension namespace); a bearer token per cluster in a Secret (generated content is ConfigMaps, RFC 0002 §6.4); vmagent writing directly to the backend with `-remoteWrite.label` (the client stamps its own identity, which contradicts design 4.1) |
| OB-3 | **Hub-internal metrics relay port** on the gateway (`:9440`, Service `matr-metrics-relay`, plain HTTP). It accepts only `POST /api/v1/write` from the hub cluster's vmagent (TokenReview, fixed SA). This is a third hub-internal port, next to the internal listener and the peer port of RFC 0001 §4.1 | Single-cluster mode has no agent certificate (RFC 0002 §13.1); a bearer token on a machine endpoint would break RFC 0002 §5.1 | Writing the hub's metrics directly to the backend (the backend NetworkPolicy would then have to admit a second client) |
| OB-4 | **Read API (phase one).**<br>• Three GETs under `/ext/-/observability/`: `query`, `query/{id}`, `access`.<br>• Fixed queries only, cluster scope only.<br>• Strict parameter allowlist; the response is re-serialized into an own schema.<br>• SAR on the hub: `observability.matrspace.com/metrics` `get` in `matr-cluster-<name>`, through `selfsar` (K16), cached 10 s allow and deny with the §11.4 point 6 key.<br>• Personal access tokens (PATs) need scope `read` or higher and must be unrestricted or `cluster:<that cluster>`.<br>• MCP tokens are rejected; there are no MCP tools (MCP spec 【延】).<br>• Project and workspace scope, the white-list rewrite of user PromQL, logs and alerts all move to phase two (design 4.1, 11.3) | RFC 0001 §11.1, §11.3; design 4.1 phase-one form | Passing user PromQL through a label-enforcing rewriter (phase two by design) |
| OB-5 | **Who may read metrics in phase one.** Only GlobalRole `platform-admin` (via `platform-manage` `*`) and MemberClusterRole `admin`. Concretely: remove `observability.matrspace.com metrics get` from RoleTemplate `cluster-view`; add RoleTemplate `cluster-metrics-view` {levels Global, Cluster; hubRules `[{apiGroups: [observability.matrspace.com], resources: [metrics], verbs: [get]}]`} and include it in MemberClusterRole `admin`. Platform viewers and cluster viewers lose metrics in v0.3 | design 4.1 "阶段一…只对平台管理员与集群管理员开放"; 11.3 A line; RFC 0001 §11.3 "阶段一只对平台管理员与集群管理员开放" | Keeping tenancy's `cluster-view` placement (viewers would see metrics, contrary to the phase-one text) |
| OB-6 | **Network.**<br>• `matr-ext-observability` (hub): NetworkPolicy default-deny for Ingress and Egress; one allow rule: Pods `app.kubernetes.io/name=matr-apiserver` in the kernel release namespace → VictoriaMetrics `:8428/TCP`.<br>• Member-side namespaces: default-deny Ingress.<br>• Standard `networking.k8s.io/v1` policies, which Cilium enforces.<br>• Backend basic auth (secret readable only by the gateway SA via a `resourceNames` Role); vmagent `-httpAuth`.<br>• ClusterIP only; no host networking<br>"CNI 执行 NetworkPolicy" stays an install prerequisite for Helm-on-existing hubs, as the design requires (design 4.1 网络; design §5 "mTLS … 用 NetworkPolicy 限定入站"). | design 4.1, §5 community table | CiliumNetworkPolicy (CNI-specific; the standard policy is enough) |
| OB-7 | **Names.**<br>• Extension name `observability` (RFC 0003 §3.8 first-party name).<br>• Hub release `observability`, namespace `matr-ext-observability`.<br>• Member release `observability-cluster`, namespace `matr-ext-observability`; on the hub cluster `matr-ext-observability-cluster`.<br>• Label `extension.matrspace.com/name: observability` on every object.<br>• Images `@sha256` in the phase-two rewrite form (RFC 0003 §12.3 rules 1, 3, 4).<br>• Hub storage: local PV on bootstrapped hubs (no provisioner exists on the hub) | RFC 0003 §5.12, §12.3; R-3 hub has no StorageClass | Packaging the backend inside the `matrspace` chart (release name `matrspace` cannot be adopted in phase two) |
| OB-8 | **Scrape scope.**<br>• kubelet `/metrics/resource` (all series) and `/metrics/cadvisor` (keep only `machine_cpu_cores`, `machine_memory_bytes`).<br>• Pods annotated `observability.matrspace.com/scrape: "true"`, **only** in namespaces matching `^(kube-system\|matr-.*)$`, with `honor_labels: false`.<br>• No node-exporter (it would need host access and break restricted PSA) and no kube-state-metrics.<br>• kubelet TLS: `insecure_skip_verify: true` by default, because kubeadm's default kubelet serving certificates are self-signed; chart value `kubelet.caFile` to verify when serving certificates are CA-signed. This is a known integrity limitation inside one cluster | design 4.1 "集群内由采集器按数据来源打命名空间等标签，不采信应用自报的同名属性"; minimal phase-one set | Scraping through the apiserver `nodes/proxy` (that permission allows kubelet exec) |
| OB-9 | **Series identity = immutable cluster ID only** (`cluster_id`). No `cluster` (name) label is stored. Names can be reused after deletion (RFC 0002 §4.1), so filtering by name would show a recreated cluster the old cluster's data. Data from deleted clusters ages out with retention and cannot be selected afterwards | hard constraint 3 (same cluster); RFC 0002 §4.1 | Storing name and ID |
| OB-10 | **GPU series**: fixed queries accept dcgm-exporter ≥ 4.9 names and fall back to the < 4.9 names with `or`. Proven in v0.3 only with synthetic series (no GPU host, an owner resource) | GPU operator v26.7.3 bundles dcgm-exporter 4.9.0 (§1) | Hard-coding one naming generation |
| OB-11 | **Retention and sizing**: `-retentionPeriod=15d`, PVC 20 GiB, 1 replica. No downsampling and no backup (community; design §5 "降采样 不提供", "vmbackupmanager 属企业版"). Loss on hub reinstall is accepted in phase one | design §5 | — |
| OB-12 | **Fallback if X3 (Component bundles) slips**: the hub's member side is installed by the X2 install glue with `helm upgrade --install observability-cluster` (same release name and namespace, so X3 can adopt it later); members use a documented `helm install` by the member cluster admin. Criterion 7 is unaffected, because the read and write paths do not depend on how vmagent got there | plan §7 (X3 is a prerequisite of X2) | Blocking X2 on X3 |
| OB-13 | **Fail closed.** If the backend is unconfigured, `Handlers.Observability` stays nil (existing 501). If the backend is unreachable, authorized callers get 503 and unauthorized callers still get 403 (the SAR runs first). If the write proxy cannot reach the backend it returns 503 with `Retry-After` (vmagent buffers on disk) | — | — |

Dated notes queued for P4.4 (or applied by X2.13):
- RFC 0001 §3.1 collector row (OB-2).
- RFC 0001 §4.1: the paths under `/ext/-/observability/`, and the third internal port (OB-3).
- RFC 0002 §5.1 and §6.1 rows; §7.1 H-5 extension (OB-2).
- Design 3.3 "可观测数据" row: storage on hub; write over connection (2) via agent or hub relay; read only via the gateway. Breaking it means no new samples while vmagent buffers up to 512 MB.
- Design §5 "抓取" bullet (OB-8).

---

## 3. Architecture

```
member cluster                                         hub cluster
┌──────────────────────────────────────┐             ┌───────────────────────────────────────────────────────────┐
│ ns matr-ext-observability            │             │ ns matr-platform                                          │
│  vmagent ──scrape──> kubelet :10250  │             │  matr-apiserver (gateway)                                 │
│   │  (annotated pods in kube-system, │  conn (2)   │   /agent/v1/metrics/write ─┐  (agent mTLS, OB-2)        │
│   │   matr-*)                        │  mTLS       │   :9440 hub relay ─────────┤  (TokenReview, OB-3)       │
│   │ POST /api/v1/write               │ ──────────> │                            ▼                            │
│   │ Bearer <projected token>         │             │   write proxy: strip reserved labels, set cluster_id     │
│   ▼                                  │             │                            │ basic auth                  │
│ ns matr-system                       │             │   /ext/-/observability/query/{id} ──SAR(hub)──┐         │
│  matr-agent :9440 relay ─────────────┼─────────────┘                            │                  │         │
│  (TokenReview, fixed SA)             │             │                            ▼                  ▼         │
└──────────────────────────────────────┘             │ ns matr-ext-observability (default-deny; only gateway→:8428) │
                                                     │  VictoriaMetrics single (release "observability")         │
                                                     │ ns matr-ext-observability-cluster: hub's own vmagent → :9440│
                                                     └───────────────────────────────────────────────────────────┘
```

Request paths and who decides:

| Path | Authenticated by | Authorized by | Code |
|---|---|---|---|
| vmagent → relay (member) | projected SA token, TokenReview on the member apiserver | fixed SA `matr-ext-observability/observability-cluster-vmagent`, audience, Pod-bound | `internal/observability/relay` in `matr-agent` |
| relay → `/agent/v1/metrics/write` | agent client certificate `matr:agent:<ID>` (P2.1 machine auth) | Cluster exists, is not deleting, has no ID conflict | `internal/observability/write` mounted by P2.1 |
| hub vmagent → `:9440` | projected SA token, TokenReview on the hub apiserver | fixed SA `matr-ext-observability-cluster/observability-cluster-vmagent` | `internal/observability/relay` in the gateway |
| write proxy → VictoriaMetrics | basic auth (Secret `observability-backend-auth`) | NetworkPolicy admits gateway Pods only | `internal/observability/backend` |
| user → `/ext/-/observability/*` | session, PAT, oidc access token (`aud` = platform API); MCP tokens and extension credentials rejected (§3.2) | hub SAR in `matr-cluster-<name>` (§11.3); PAT scope | `internal/observability/{query,access}` |

---

## 4. Go packages, APIs and behaviour

New tree `internal/observability/` (hub-side unless stated). Depguard rules (added to `.golangci.yml`; see X2.1):
- `internal/observability/{write,query,access,backend,catalog}` must not import `internal/agent`.
- `internal/observability/relay` must not import `internal/gateway`, `internal/authserver`, `internal/agent`, or `internal/observability/{write,query,access,backend}`. It is the only observability package `internal/agent` may import.

### 4.1 `internal/observability/backend` (X2.1)

```go
package backend

type Options struct {
    URL        *url.URL               // --observability-backend-url, e.g. http://observability-victoria-metrics.matr-ext-observability.svc:8428
    AuthSecret types.NamespacedName   // --observability-backend-auth-secret, e.g. matr-ext-observability/observability-backend-auth
    Timeout    time.Duration          // per request; query default 30s, write 10s
}
type Client struct{ /* base URL, *http.Client (no proxy env, MaxIdleConnsPerHost 16, no redirects), creds */ }
func New(o Options, secrets client.Reader /* uncached, get only */, log logr.Logger) (*Client, error)

// Credentials: GET the Secret (keys "username", "password") at start, then every 60 s and on any 401 from
// the backend (once per 10 s). If the Secret is missing, every call returns ErrUnavailable.
func (c *Client) Write(ctx context.Context, snappyBody []byte) (status int, err error)              // POST /api/v1/write
func (c *Client) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration, clusterID string) (*Result, error)
func (c *Client) Query(ctx context.Context, expr string, at time.Time, clusterID string) (*Result, error)
```

- The **only paths ever requested** are `/api/v1/write`, `/api/v1/query` and `/api/v1/query_range`. A unit test asserts this through a recording `RoundTripper`. There is no generic forwarding.
- Queries are `POST` with form body `query`, `start`, `end`, `step` (or `time`), `extra_label=cluster_id=<ID>` and `timeout=<seconds>s`. Header `Accept: application/json`. No client headers are copied.
- `Result` parsing: the response body is capped at 8 MiB. It is decoded into typed structs `{status, data:{resultType, result:[{metric map[string]string, value [2]any | values [][2]any}]}, warnings}`. Unknown fields are ignored and `status != "success"` is mapped to an error.
- Write: headers are exactly `Content-Type: application/x-protobuf`, `Content-Encoding: snappy`, `X-Prometheus-Remote-Write-Version: 0.1.0`, `Authorization: Basic …`.

### 4.2 `internal/observability/write` (X2.1)

```go
package write

type Limits struct {
    MaxBodyBytes    int64 // --observability-write-max-body-bytes, 4 MiB (compressed)
    MaxDecodedBytes int64 // --observability-write-max-decoded-bytes, 32 MiB (checked with snappy.DecodedLen before decoding)
    MaxSeries       int   // --observability-write-max-series, 100000 per request
    BytesPerSecond  int64 // --observability-write-cluster-bytes-per-second, 2 MiB/s per cluster (token bucket on compressed bytes)
    Burst           int64 // 8 MiB
}
type ClusterState interface { Writable(id assertion.ClusterID) error } // ErrUnknown, ErrDeleting, ErrIDConflict
type Proxy struct{ Backend *backend.Client; Clusters ClusterState; Limits Limits; Log logr.Logger }

type Result struct{ Code int; RetryAfter time.Duration; Reason string; Series, Relabeled int }
func (p *Proxy) Write(ctx context.Context, id assertion.ClusterID, h http.Header, body io.Reader) Result

type ClusterPrincipalFunc func(*http.Request) (assertion.ClusterID, bool) // from P2.1 machine auth (kind agent only)
func (p *Proxy) MachineHandler(principal ClusterPrincipalFunc) http.Handler   // mounted at POST /agent/v1/metrics/write

// Rewrite is pure. It copies samples, exemplars and histograms byte for byte, drops metadata (field 3),
// removes reserved labels, appends cluster_id and sorts labels by name.
func Rewrite(uncompressed []byte, clusterID string, maxSeries int) (out []byte, st Stats, err error)
var ReservedLabels = []string{"cluster_id", "cluster", "cluster_name", "tenant", "tenant_id", "workspace", "project",
    "__tenant_id__", "vm_account_id", "vm_project_id"} // plus every name with prefix "__" except "__name__"
```

Request checks, in this order, with their failure codes:

| # | Check | Failure |
|---|---|---|
| 1 | Method `POST` | 405 |
| 2 | `Content-Encoding: snappy` | 415 (`zstd`, the VictoriaMetrics protocol, is refused, so vmagent must run with `-remoteWrite.forcePromProto=true`) |
| 3 | `Content-Type` is `application/x-protobuf` (parameter `proto` absent or `prometheus.WriteRequest`) | 415 (Remote-Write 2.0 `io.prometheus.write.v2.Request` is refused) |
| 4 | Body ≤ `MaxBodyBytes` | 413 |
| 5 | Per-cluster token bucket | 429, `Retry-After: 5` |
| 6 | `snappy.DecodedLen` ≤ `MaxDecodedBytes` | 413 |
| 7 | Decode succeeds | 400 |
| 8 | `Clusters.Writable(id)` | 403 |

`Rewrite` walks `google.golang.org/protobuf/encoding/protowire`. It drops a series that is missing `__name__`, has a label name not matching `^[a-zA-Z_][a-zA-Z0-9_]*$`, or has a value that is not UTF-8 or longer than 4 KiB, and counts the drop in `st.Dropped`. It then re-encodes with snappy (`github.com/klauspost/compress/snappy`) and calls `Backend.Write`.

Protobuf field numbers used:
- `WriteRequest{timeseries=1, metadata=3}`
- `TimeSeries{labels=1, samples=2, exemplars=3, histograms=4}`
- `Label{name=1, value=2}`

Backend result mapping:

| Backend outcome | Returned to the caller |
|---|---|
| 2xx | 204 |
| 400 | 400 (logged) |
| 401 or 403 | 503 (credential problem: refresh the Secret) |
| 429, 5xx or timeout | 503 with `Retry-After: 10` |

Audit: one structured log line per request with `principal: matr:collector:<ID>`, `via: matr:agent:<ID>` (or `hub-relay`), bytes, series, relabeled and code. When `Relabeled > 0` it also emits a rate-limited (1/min/cluster) warning `observability.write.reservedLabelsOverwritten`. This is a spoofing indicator.

Metrics (controller-runtime registry, low-cardinality, no cluster label; longconn convention): `matr_observability_write_requests_total{code}`, `matr_observability_write_bytes_total`, `matr_observability_write_series_total`, `matr_observability_write_relabeled_total`, `matr_observability_write_dropped_total{reason}`.

### 4.3 `internal/observability/relay` (X2.3; shared by agent and gateway)

```go
package relay

type Options struct {
    BindAddress       string // --metrics-relay-bind-address; agent default ":9440"; gateway ":9440" when observability is enabled
    AllowedSA         string // --metrics-relay-allowed-serviceaccount "<ns>/<name>"
    Audience          string // --metrics-relay-audience, default "matrspace.com/metrics-relay"
    MaxBodyBytes      int64  // 4 MiB
    MaxInFlight       int    // 4; over the limit returns 429
}
type Authenticator interface{ Authenticate(ctx context.Context, bearer string) error }
func NewTokenReviewAuthenticator(c kubernetes.Interface /* TokenReview create */, o Options) Authenticator
// Requires: status.authenticated; Audience ∈ status.audiences; user.username == "system:serviceaccount:"+ns+":"+name;
// user.extra["authentication.kubernetes.io/pod-uid"] non-empty (Pod-bound projected token).
// Cache: sha256(token) → result; allow 60 s, deny 10 s, LRU 1024.

type Forwarder interface {
    Forward(ctx context.Context, h http.Header, body io.Reader) (code int, retryAfter time.Duration, err error)
}
type HTTPForwarder struct{ Client *http.Client; URL string } // member: agent's mTLS hub client + "<hub>/agent/v1/metrics/write"
type FuncForwarder func(ctx context.Context, h http.Header, body io.Reader) (int, time.Duration, error) // hub: calls write.Proxy.Write with the hub cluster ID

func NewServer(o Options, a Authenticator, f Forwarder, log logr.Logger) *Server // manager.Runnable; plain HTTP; only POST /api/v1/write
```

Forwarding rules:
- Only `Content-Type`, `Content-Encoding` and `X-Prometheus-Remote-Write-Version` are copied (allowlist, matching plan K8 `proxyhdr` style). The `Authorization` header is never forwarded.
- Status codes from upstream pass through when they are 204, 400, 413, 415, 429 or 503. Any other status becomes 503.
- On a member, the relay returns 503 until the agent's identity is ready.
- Other paths return 404; other methods return 405.

### 4.4 `internal/observability/catalog` (X2.2)

```go
package catalog
type Kind string // "range" | "instant"
type FixedQuery struct {
    ID           string        // ^[a-z0-9]+(\.[a-z0-9]+)+$
    Kind         Kind
    Expr         string        // MetricsQL; the only placeholder is "$CLUSTER_ID", always inside a quoted cluster_id matcher
    Unit         string        // cores | bytes | ratio | count | seconds
    Labels       []string      // output label allowlist (may be empty)
    DefaultRange time.Duration // range only
    MaxRange     time.Duration // range only, ≤ 7d
    MinStep      time.Duration // range only, ≥ 30s
    MaxSeries    int
}
func All() []FixedQuery
func Get(id string) (FixedQuery, bool)
func (q FixedQuery) Render(clusterID assertion.ClusterID) (string, error) // id must match ^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$
```

Catalog v0.3.0. `C` below stands for `cluster_id="$CLUSTER_ID"`.

| ID | Kind | Expr | Unit | Labels |
|---|---|---|---|---|
| `cluster.cpu.usage` | range | `sum(rate(node_cpu_usage_seconds_total{C}[5m]))` | cores | — |
| `cluster.cpu.capacity` | instant | `sum(max by (node) (machine_cpu_cores{C}))` | cores | — |
| `cluster.memory.usage` | range | `sum(node_memory_working_set_bytes{C})` | bytes | — |
| `cluster.memory.capacity` | instant | `sum(max by (node) (machine_memory_bytes{C}))` | bytes | — |
| `cluster.pods.running` | range | `count(count by (namespace, pod) (pod_memory_working_set_bytes{C}))` | count | — |
| `node.cpu.usage` | range | `sum by (node) (rate(node_cpu_usage_seconds_total{C}[5m]))` | cores | node |
| `node.memory.usage` | range | `sum by (node) (node_memory_working_set_bytes{C})` | bytes | node |
| `namespace.cpu.top` | instant | `topk(10, sum by (namespace) (rate(pod_cpu_usage_seconds_total{C}[5m])))` | cores | namespace |
| `namespace.memory.top` | instant | `topk(10, sum by (namespace) (pod_memory_working_set_bytes{C}))` | bytes | namespace |
| `collector.freshness` | instant | `time() - max(timestamp(up{C}))` | seconds | — |
| `collector.targets.down` | instant | `count by (job) (up{C} == 0)` | count | job |
| `cluster.gpu.count` | instant | `count(DCGM_FI_DEV_GPU_UTIL_RATIO{C}) or count(DCGM_FI_DEV_GPU_UTIL{C})` | count | — |
| `cluster.gpu.utilization` | range | `avg(DCGM_FI_DEV_GPU_UTIL_RATIO{C}) or avg(DCGM_FI_DEV_GPU_UTIL{C}) / 100` | ratio | — |
| `cluster.gpu.memory.used` | range | `sum(DCGM_FI_DEV_FB_USED_BYTES{C}) or sum(DCGM_FI_DEV_FB_USED{C}) * 1048576` | bytes | — |
| `cluster.gpu.memory.capacity` | instant | `sum(DCGM_FI_DEV_FB_CAPACITY_BYTES{C}) or sum(DCGM_FI_DEV_FB_USED{C} + DCGM_FI_DEV_FB_FREE{C}) * 1048576` | bytes | — |
| `gpu.device.utilization` | instant | `avg by (node, gpu, modelName) (DCGM_FI_DEV_GPU_UTIL_RATIO{C}) or avg by (node, gpu, modelName) (DCGM_FI_DEV_GPU_UTIL{C}) / 100` | ratio | node, gpu, modelName |
| `gpu.device.memory.used` | instant | `sum by (node, gpu, modelName) (DCGM_FI_DEV_FB_USED_BYTES{C}) or sum by (node, gpu, modelName) (DCGM_FI_DEV_FB_USED{C}) * 1048576` | bytes | node, gpu, modelName |

Range defaults: `DefaultRange 1h`, `MaxRange 168h`, `MinStep 30s`, `MaxSeries 200` (node and GPU device queries 500).

Static test (`catalog_test.go`, test-only dependency `github.com/VictoriaMetrics/metricsql v0.87.6`):
- Each `Expr` parses.
- **Every** metric selector carries exactly one `cluster_id` equality matcher with value `$CLUSTER_ID`, and there are no other `cluster_id` matchers.
- There is no `offset` or `@` modifier and no subquery.
- Every `Labels` entry appears in a `by (…)` clause.
- `Render` rejects IDs containing `"`, `\`, `}`, whitespace or upper case.

### 4.5 `internal/observability/query` (X2.2)

```go
package query
type Authorizer interface {   // impl: internal/observability/access (X2.5)
    // Allowed performs the hub SAR for (observability.matrspace.com, metrics, get, ns=matr-cluster-<name>).
    Allowed(ctx context.Context, id *identity.Identity, clusterName string) (bool, error)
}
type ClusterResolver interface { // impl: adapter over P2.8 cluster resolution (constraints.go ClusterResolver)
    Resolve(ctx context.Context, name string) (gateway.ResolvedCluster, error) // ErrNotFound, ErrIDConflict
}
type CredentialScope interface { // impl: adapter over P2.8 PAT scope (tenancy §12.4)
    AllowsCluster(id *identity.Identity, clusterName string) bool // false for scope workspace:<w>, or cluster:<other>
}
type Backend interface {
    QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration, clusterID string) (*backend.Result, error)
    Query(ctx context.Context, expr string, at time.Time, clusterID string) (*backend.Result, error)
}
type Options struct{ Timeout time.Duration; Concurrency int; UserQPS float64; UserBurst int; Retention time.Duration; Now func() time.Time }
func NewHandler(o Options, a Authorizer, r ClusterResolver, s CredentialScope, b Backend, log logr.Logger) http.Handler
```

**Routes.** The handler is mounted at `/ext/-/observability/`. Anything not listed returns 404 (via `filters.WriteStatus`). Methods other than GET return 405.

| Route | Params (strict allowlist; unknown or duplicate params → 400) | Response |
|---|---|---|
| `GET /ext/-/observability/query` | none | `QueryCatalog` |
| `GET /ext/-/observability/access` | `cluster` (required) | `AccessReview` |
| `GET /ext/-/observability/query/{id}` | `cluster` (required); range queries: `start`, `end`, `step` (unix seconds, optional); instant queries: `time` (optional) | `QueryResult` |

**Handling of `query/{id}`, in order:**
1. Require an `identity.Identity` with channel `console`; otherwise 401 or 403. MCP tokens never reach this point because authentication rejects them (§3.2).
2. Resolve the cluster and keep the result (or the not-found error).
3. If `CredentialScope.AllowsCluster` is false, return 403.
4. If `Authorizer.Allowed` is false, return **403**. This includes the not-found case, so an unauthorized caller learns nothing about which clusters exist.
5. If the cluster was not found, return 404. With an ID conflict, return 409.
6. Re-resolve and require the same ID; otherwise 409 (race with delete and recreate).
7. Look up the query ID; an unknown ID returns 404.
8. Validate time parameters: `end ≤ now+60s`; `start < end`; `end-start ≤ MaxRange`; `start ≥ now-Retention` (15d). The effective step is `max(MinStep, ceil((end-start)/240) rounded up to 30s, user step)` and must be ≤ 1h.
9. Apply the per-user token bucket (UserQPS 5, burst 20; key = user UID) and the global semaphore (`Concurrency` 8, wait ≤ 2s); otherwise 429.
10. Render and call the backend (timeout 30s); failures return 503 or 504.
11. Re-serialize (below).
12. Log the structured line `observability.query` with request ID, user, credential, cluster, cluster ID, query ID, range, decision and code.

**Wire formats.** All responses carry `Content-Type: application/json`, `X-Content-Type-Options: nosniff`, `Content-Security-Policy: sandbox; default-src 'none'`, `Cache-Control: no-store`, and no `Set-Cookie` (hard constraint 5, §5.5). The bytes are always produced by `encoding/json` from these structs; backend bytes are never copied.

```json
{"apiVersion":"observability.matrspace.com/v1alpha1","kind":"QueryCatalog",
 "items":[{"id":"cluster.cpu.usage","kind":"range","unit":"cores","labels":[],"defaultRange":"1h","maxRange":"168h","minStep":"30s"}]}

{"apiVersion":"observability.matrspace.com/v1alpha1","kind":"AccessReview","cluster":"prod-1","allowed":true}

{"apiVersion":"observability.matrspace.com/v1alpha1","kind":"QueryResult",
 "query":"node.cpu.usage","cluster":"prod-1","unit":"cores","resultType":"matrix",
 "start":1765353600,"end":1765357200,"step":30,
 "series":[{"labels":{"node":"n1"},"points":[[1765353600,"0.531"],[1765353630,"0.498"]]}],
 "truncated":false,"warnings":[]}
```

- `series[].labels` contains only that query's `Labels`. `cluster_id` never appears.
- Label values are cut to 253 bytes.
- Point values go through `strconv.ParseFloat` and are re-formatted with `strconv.FormatFloat(v,'g',-1,64)`; `NaN`, `+Inf` and `-Inf` are kept as strings.
- Instant results use `"resultType":"vector"` with one point per series.
- More than `MaxSeries` series sets `truncated: true`.
- Errors are a Kubernetes `Status` (`filters.WriteStatus`), so `kubectl get --raw` prints them.
- `access` uses the same steps 1–6. It answers `allowed:false` with 200 (not 403) for a denied caller, and 404 only for an allowed caller whose cluster does not exist.

### 4.6 `internal/observability/access` (X2.5)

```go
package access
// SAR adapts P2.8's K16 helper. Phase one has only the cluster scope.
type SAR struct {
    Check   func(ctx context.Context, id *identity.Identity, tg expand.TargetGroups, attrs authorizationv1.ResourceAttributes) (bool, error) // selfsar.Check
    Trim    func(id *identity.Identity, t expand.Target) (expand.TargetGroups, error)                                                         // expand.Index.TrimFor
    TTL     time.Duration // 10s for allow and deny (§11.1)
}
func (s *SAR) Allowed(ctx context.Context, id *identity.Identity, clusterName string) (bool, error)
```

- Attributes: `{Group: "observability.matrspace.com", Resource: "metrics", Verb: "get", Namespace: "matr-cluster-" + clusterName}`.
- Target for trimming: hub path, namespace `matr-cluster-<name>`. This yields the global groups plus `matr:cluster:<name>:*` (§10.4).
- The SAR subject follows K16: user `matr:proxy`, the trimmed groups, and the same extras as impersonation (D-2, H-7).
- Cache key per §11.4 point 6: `(user UID, user name, sha256(sorted groups), sha256(canonical extras), "observability.matrspace.com/metrics:get", namespace)`. LRU of 10,000 entries.
- An error is treated as a denial (fail closed) and the caller gets 503.
- mcp-channel checks (`impersonate-on`, §11.3) are **not implemented**: the handler refuses any channel other than `console` in step 1, and v0.3 has no MCP observability tools (OB-4).

### 4.7 Gateway wiring `cmd/matr-apiserver/wire_observability.go` (X2.5)

- **Flags** (`internal/observability/options.go`, bound from the wire file's flag hook):
  - `--observability-enabled` (default false; the chart sets true), `--observability-backend-url`, `--observability-backend-auth-secret`, `--observability-retention` (15d, must match the chart).
  - `--observability-query-{timeout,concurrency,user-qps,user-burst}`.
  - `--observability-write-{max-body-bytes,max-decoded-bytes,max-series,cluster-bytes-per-second,cluster-burst}`.
  - `--metrics-relay-{bind-address,allowed-serviceaccount,audience}`.
- **Builds:**
  - `backend.Client`, using the gateway's uncached client for the Secret GET.
  - `write.Proxy`, with `ClusterState` implemented over the gateway's Cluster cache.
  - `query.NewHandler`, using the adapters in §4.5 and §4.6.
  - Handler assignment `Handlers.Observability = query handler` when enabled.
  - `relay.NewServer` on `:9440` with `TokenReviewAuthenticator` (hub apiserver) and a `FuncForwarder` that calls `write.Proxy.Write(ctx, hubClusterID, …)`, labelled `via: hub-relay`.
  - Machine mount: `machine.Options.MetricsWrite = proxy.MachineHandler(machinePrincipal)` (interface request to P2.1, §11).
- Startup does not fail if the backend is absent. Writes return 503; queries for authorized callers return 503.

### 4.8 Agent integration (X2.8)

- `internal/agent/manager.go`: when `--metrics-relay-bind-address` ≠ "" (default `:9440`), add the runnable `relay.NewServer(opts, relay.NewTokenReviewAuthenticator(localClient, opts), relay.HTTPForwarder{Client: hubclient.HTTPClient() /* mTLS, P2.5 */, URL: hubURL + "/agent/v1/metrics/write"}, log)`.
- Default flags: `--metrics-relay-allowed-serviceaccount=matr-ext-observability/observability-cluster-vmagent`, `--metrics-relay-audience=matrspace.com/metrics-relay`. Because the defaults are on, the **Deployment does not change**. A container port declaration is optional; the Service targets port 9440 numerically.
- `internal/agent/install/metricsrelay.go` (renderer extra object, registered through P2.5's extra-objects hook) and `charts/matr-agent/templates/metrics-relay.yaml` produce the same Service: `matr-system/matr-agent-metrics`, ClusterIP, port 9440 → 9440, selector = agent selector labels.
- RBAC: unchanged. `tokenreviews create` is already in `matr:agent:self` (H-5, extended by OB-2).

---

## 5. Charts

### 5.1 `charts/observability` (hub side; release `observability`, namespace `matr-ext-observability`)

`Chart.yaml`: `name: observability`, `version: 0.3.0`, `appVersion: v1.158.0`, `kubeVersion: ">=1.36.0-0"`, license Apache-2.0. `values.schema.json` uses `additionalProperties: false` at every level.

```yaml
global:
  imageRegistry: ""        # "" → canonical upstream name; else "<host>/<prefix>" and the image is "<that>/images/docker.io/…@digest" (SC §4.1)
  imagePullSecrets: []
image:
  repository: docker.io/victoriametrics/victoria-metrics
  tag: v1.158.0-scratch    # informational; the reference is always by digest
  digest: sha256:35869f9e1eb02fe83698d5ce3b3b0e6b6af30496dce680bb5f168cec10fde0de   # linux/amd64 manifest (§1)
retentionPeriod: 15d
storage:
  mode: localPV            # localPV | storageClass | emptyDir (install glue sets localPV on bootstrapped hubs)
  size: 20Gi
  storageClassName: ""
  localPV: {path: /var/lib/matrspace/observability, node: ""}   # node required when mode=localPV
gateway:
  namespace: matr-platform
  podLabels: {app.kubernetes.io/name: matr-apiserver}
  serviceAccount: matr-apiserver
resources: {requests: {cpu: 200m, memory: 512Mi}, limits: {memory: 1Gi}}
search: {maxQueryDuration: 30s, maxConcurrentRequests: 8, maxUniqueTimeseries: 100000, maxPointsPerTimeseries: 600}
```

Templates (every object carries `extension.matrspace.com/name: observability` and the `app.kubernetes.io/*` labels):

| Template | Objects |
|---|---|
| `secret-auth.yaml` | Secret `observability-backend-auth` {`username: matr-gateway`, `password`: `randAlphaNum 40`, preserved on upgrade with `lookup`}; Secret `observability-admin-keys` (random values for `-deleteAuthKey`, `-snapshotAuthKey`, `-forceMergeAuthKey`, `-search.resetCacheAuthKey`; nobody holds them, so these endpoints are closed) |
| `gateway-rbac.yaml` | Role `observability:gateway-backend-auth` (`secrets` `get`, `resourceNames: [observability-backend-auth]`); RoleBinding → SA `{{gateway.namespace}}/{{gateway.serviceAccount}}` |
| `storage.yaml` | mode `localPV`: PersistentVolume `observability-victoria-metrics` (`local.path`, `nodeAffinity` on `kubernetes.io/hostname = storage.localPV.node`, `storageClassName: ""`, `persistentVolumeReclaimPolicy: Retain`) + PVC with `volumeName`; mode `storageClass`: PVC only; mode `emptyDir`: none (NOTES warn that data is lost on reschedule) |
| `statefulset.yaml` | StatefulSet `observability-victoria-metrics`, 1 replica, details below |
| `service.yaml` | Service `observability-victoria-metrics`, **type ClusterIP (hard-coded, no value)**, port 8428 |
| `networkpolicy.yaml` | see §6 |

StatefulSet details:
- Image `{{registry}}/images/docker.io/victoriametrics/victoria-metrics@{{digest}}`, `imagePullPolicy: IfNotPresent`.
- Args: `-storageDataPath=/storage`, `-retentionPeriod={{retentionPeriod}}`, `-httpListenAddr=:8428`, `-httpAuth.username=matr-gateway`, `-httpAuth.password=file:///etc/vm-auth/password`, `-deleteAuthKey=file:///etc/vm-keys/delete` (and the same for snapshot, forceMerge and resetCache), `-search.maxQueryDuration`, `-search.maxConcurrentRequests`, `-search.maxUniqueTimeseries`, `-search.maxPointsPerTimeseries`, `-search.logSlowQueryDuration=10s`, `-maxInsertRequestSize=33554432`, `-denyQueryTracing`, `-loggerFormat=json`.
- `securityContext`: runAsNonRoot, uid/gid 65534, fsGroup 65534, seccomp RuntimeDefault, readOnlyRootFilesystem, drop ALL.
- `automountServiceAccountToken: false`; probes `tcpSocket :8428`; no `hostNetwork` or `hostPort`.

### 5.2 `charts/observability-cluster` (member side; release `observability-cluster`)

```yaml
global: {imageRegistry: "", imagePullSecrets: []}
image:
  repository: docker.io/victoriametrics/vmagent
  tag: v1.158.0-scratch
  digest: sha256:cc6fa04fa9073c6966f7077d5589c467d6d495afd0577e3fed4e00f468cfccb8
relay:
  url: ""                  # "" → hub variant if .Release.Namespace ends with "-cluster":
                           #   http://matr-metrics-relay.matr-platform.svc:9440/api/v1/write
                           # else http://matr-agent-metrics.matr-system.svc:9440/api/v1/write
  audience: matrspace.com/metrics-relay
scrapeInterval: 30s
platformNamespacesRegex: "^(kube-system|matr-.*)$"
kubelet: {caFile: ""}      # "" → insecure_skip_verify (OB-8)
resources: {requests: {cpu: 50m, memory: 128Mi}, limits: {memory: 512Mi}}
```

Objects:
- ServiceAccount `observability-cluster-vmagent`. `automountServiceAccountToken: true`, because SD needs the API token.
- ClusterRole `observability-cluster:vmagent`, without a `matr:` prefix so it stays clear of the guard-protected names (RFC 0002 §7.2): `nodes`, `nodes/metrics` `get,list,watch`; `pods` `list,watch`. ClusterRoleBinding of the same name.
- Secret `observability-cluster-vmagent-auth` (`password`, random, kept on upgrade via `lookup`).
- ConfigMap `observability-cluster-vmagent-config` with `scrape.yaml` (below).
- Deployment `observability-cluster-vmagent`, 1 replica, `Recreate`:
  - Image by digest.
  - Args: `-promscrape.config=/etc/vmagent/scrape.yaml`, `-remoteWrite.url=<relay>`, `-remoteWrite.bearerTokenFile=/var/run/secrets/matrspace/relay/token`, `-remoteWrite.forcePromProto=true`, `-remoteWrite.flushInterval=10s`, `-remoteWrite.maxBlockSize=2MiB`, `-remoteWrite.tmpDataPath=/tmp/vmagent`, `-remoteWrite.maxDiskUsagePerURL=512MB`, `-httpListenAddr=:8429`, `-httpAuth.username=vmagent`, `-httpAuth.password=file:///etc/vmagent-auth/password`, `-loggerFormat=json`.
  - Projected volume: `serviceAccountToken {audience: matrspace.com/metrics-relay, expirationSeconds: 3600, path: token}` at `/var/run/secrets/matrspace/relay`.
  - `emptyDir` `/tmp` with `sizeLimit: 1Gi`.
  - Restricted PSA security context; probes `tcpSocket :8429`.
- NetworkPolicy `observability-cluster-default-deny` (`podSelector: {}`, `policyTypes: [Ingress]`, no rules). Egress stays open, because vmagent needs kubelet, the apiserver and the relay.

`scrape.yaml` (rendered; `$NS_RE` = `platformNamespacesRegex`):

```yaml
global: {scrape_interval: 30s}
scrape_configs:
- job_name: kubelet-resource
  scheme: https
  metrics_path: /metrics/resource
  bearer_token_file: /var/run/secrets/kubernetes.io/serviceaccount/token
  tls_config: {insecure_skip_verify: true}          # or ca_file: <kubelet.caFile>
  kubernetes_sd_configs: [{role: node}]
  relabel_configs:
  - {source_labels: [__meta_kubernetes_node_address_InternalIP], regex: "(.+)", target_label: __address__, replacement: "$1:10250"}
  - {source_labels: [__meta_kubernetes_node_name], target_label: node}
  - {action: labeldrop, regex: "__meta_.*"}
- job_name: kubelet-cadvisor
  # same as above with metrics_path /metrics/cadvisor, plus:
  metric_relabel_configs:
  - {source_labels: [__name__], regex: "machine_cpu_cores|machine_memory_bytes", action: keep}
- job_name: platform-pods
  honor_labels: false
  kubernetes_sd_configs: [{role: pod}]
  relabel_configs:
  - {source_labels: [__meta_kubernetes_namespace], regex: "$NS_RE", action: keep}
  - {source_labels: [__meta_kubernetes_pod_annotation_observability_matrspace_com_scrape], regex: "true", action: keep}
  - {source_labels: [__meta_kubernetes_pod_ip, __meta_kubernetes_pod_annotation_observability_matrspace_com_port], regex: "(.+);(\\d+)", replacement: "$1:$2", target_label: __address__}
  - {source_labels: [__meta_kubernetes_namespace], target_label: namespace}
  - {source_labels: [__meta_kubernetes_pod_name], target_label: pod}
  - {source_labels: [__meta_kubernetes_pod_node_name], target_label: node}
  - {action: labeldrop, regex: "__meta_.*"}
```

The contract for X4: the GPU exporter Pod (dcgm-exporter) carries the annotations `observability.matrspace.com/scrape: "true"` and `observability.matrspace.com/port: "<metrics port>"` and runs in a `matr-*` namespace.

### 5.3 Kernel chart rows (requested from the batch chart integrator P3.C; X2.5 owns only the new file)

- New file `charts/matrspace/templates/observability.yaml` (X2.5): Service `matr-metrics-relay` (ClusterIP, 9440 → gateway Pod port 9440, selector = `matr-apiserver` selector labels), rendered when `observability.enabled`.
- P3.C rows:
  - `values.yaml`: `observability: {enabled: true, backend: {url: "http://observability-victoria-metrics.matr-ext-observability.svc:8428", authSecret: "matr-ext-observability/observability-backend-auth"}, retention: 15d, relay: {port: 9440, allowedServiceAccount: "matr-ext-observability-cluster/observability-cluster-vmagent"}, write: {...§4.2 defaults}, query: {...§4.5 defaults}}`, plus schema.
  - `apiserver-deployment.yaml`: container port `metrics-relay` 9440 and the §4.7 flags when enabled.
  - No new RBAC: TokenReview and SAR are already present (§1); Secret access comes from the observability chart's Role.

---

## 6. Network policy (no bypass entry)

`charts/observability/templates/networkpolicy.yaml`:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: observability-default-deny, namespace: matr-ext-observability}
spec: {podSelector: {}, policyTypes: [Ingress, Egress]}
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: observability-backend-from-gateway, namespace: matr-ext-observability}
spec:
  podSelector: {matchLabels: {app.kubernetes.io/name: victoria-metrics, app.kubernetes.io/instance: observability}}
  policyTypes: [Ingress]
  ingress:
  - from:
    - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: "{{ .Values.gateway.namespace }}"}}
      podSelector: {matchLabels: {{ toJson .Values.gateway.podLabels }}}
    ports: [{port: 8428, protocol: TCP}]
```

Egress is denied for VictoriaMetrics, which needs none: there is no scraping and no DNS. Kubelet probes come from the node; NetworkPolicy semantics allow node-originated traffic, and Cilium's default host policy behaves the same way. The policy depends on the label `kubernetes.io/metadata.name`, which Kubernetes sets automatically since 1.22.

What is deliberately out of scope: processes running as root on a hub node can reach Pod IPs. Node root equals hub compromise (design 4.6), so this is not a tenant path.

---

## 7. Built-in Component Bundle (X2.6, with X3)

X2 registers one built-in Component with X3's built-in registry, which the content controller renders (X3 scope; plan §7). The contract X2 requires from X3:

| Field | Value |
|---|---|
| Bundle name / extension name | `observability` / `observability` (RFC 0002 §6.2: Bundle name ≤ 50 characters, no `component.` prefix) |
| `spec.class` | `Component` |
| `spec.source.oci` | `repository: charts/observability-cluster` (SC §4.1 chart repository), `digest`: from the signed release manifest (artifact `chart/observability-cluster`), `artifactType: helm-chart` |
| `spec.helm` | `releaseName: observability-cluster`; namespace: `matr-ext-observability` on non-Hub clusters and `matr-ext-observability-cluster` on the `Hub` cluster (X3 derives this per RFC 0003 §5.12 rule 3); values `{}`; X3 supplies `global.imageRegistry` and `global.imagePullSecrets` per cluster (RFC 0002 §6.4) |
| `spec.targets` | all Clusters, **including** the `Hub` type (built-in, not an Installation, so `includeHubCluster` does not apply) |
| Namespace creation | X3's installer creates the release namespace with labels `pod-security.kubernetes.io/enforce: restricted`, `extension.matrspace.com/name: observability` |
| `applyOptions` | `driftCorrection: Enabled`, `deletionPolicy: Delete`, `healthChecks: Default`, `rollbackOnFailure: true` |

Code: `internal/delivery/builtin/observability.go` (path per X3's registry; X2.6 owns only this file).

If X3 slips, OB-12 applies: the X2.11/X2.12 install glue runs `helm upgrade --install observability-cluster <chart> -n matr-ext-observability-cluster` on the hub, and the docs give the member command.

---

## 8. Console (X2.10; D-line stream after P3.7)

| File | Content |
|---|---|
| `console/packages/sdk/src/api/observability.ts` (+ export in `index.ts`) | `queryCatalog()`, `observabilityAccess(cluster)`, `observabilityQuery(cluster, id, {start?, end?, step?, time?})`; typed `QueryResult`; errors mapped from Kubernetes `Status` |
| `console/packages/ui/src/components/time-series-chart.tsx` (+ test) | Dependency-free SVG line or area chart: multiple series, unit formatting (cores, bytes, ratio, count), hover read-out, a table fallback (`<details>`) for accessibility. No inline `<script>` and no `eval`, so it works under the gateway CSP |
| `console/apps/shell/src/modules/monitoring/{index.ts,page.tsx,gpu-panel.tsx,format.ts,*.test.tsx}` | Built-in module "基础监控", written to the extension points: it registers a nav contribution of scope `cluster`, id `shell.cluster.monitoring`, path `/monitoring`, and imports only `@matrspace/sdk` and `@matrspace/ui` (RFC 0003 §12.3 rule 5) |
| `console/apps/shell/src/builtin.ts`, `router.tsx`, `i18n/messages.ts`, `api/mock-gateway.ts` | Registration, route `/console/clusters/$cluster/monitoring`, zh/en keys, mock endpoints with fixtures (including GPU series) |
| `console/apps/shell/e2e/monitoring.spec.ts` | Playwright against the mock: page renders for an admin, the nav is hidden when `access.allowed=false`, a 403 shows the "需要平台管理员或集群管理员" message, and the GPU panel appears only when `cluster.gpu.count > 0` |

Page contents:
- A range picker (1h, 6h, 24h, 7d).
- Cards for CPU usage/capacity, memory usage/capacity and Pods running, with sparklines.
- Per-node CPU and memory charts.
- Top-10 namespace tables for CPU and memory.
- A collector status line (freshness, down targets).
- A GPU panel: count, average utilization chart, memory used/capacity, per-device table.

The page refreshes every 30 s while visible. Nav visibility comes from `observabilityAccess(cluster)`, cached by React Query for 60 s.

---

## 9. Release, install, packaging (X2.11, X2.12)

- **`hack/release/images.lock`** (append two rows; 5-column format of SC §4.3): `docker.io/victoriametrics/victoria-metrics:v1.158.0-scratch <index> <amd64> base hub-extension:observability` and `docker.io/victoriametrics/vmagent:v1.158.0-scratch <index> <amd64> base hub-extension:observability`. Digests come from §1 and are verified by `fetch-images`.
- **Charts** `charts/observability` and `charts/observability-cluster` are packaged as `chart` artifacts into the `base` package (SC §4.1 "+ other specs' charts"). Request to P2.11/P3.8: package every `charts/*` directory listed in `hack/release/charts.list`. X2.11 appends two lines to that file in batch 4.
- **Licenses (R-8):**
  - Add the VictoriaMetrics `LICENSE` @ v1.158.0 to `hack/release/upstream.sha256` (sha256 computed at implementation) and to the generated `licenses/` index.
  - Note that the `-scratch` images contain the CA bundle copied from `alpine:3.25.0` (`ca-certificates`, MPL-2.0 data), listed in `licenses/SOURCES.md`.
  - Go deps of the VictoriaMetrics binaries fall under the existing follow-up #13 (per-dependency notices of upstream Go binaries).
  - New Go deps compiled into MatrSpace: `github.com/klauspost/compress` v1.19.0 (`snappy`; BSD-3-Clause and Apache-2.0/MIT parts) and `google.golang.org/protobuf` (BSD-3-Clause), both promoted from indirect. Test-only: `github.com/VictoriaMetrics/metricsql` v0.87.6 (Apache-2.0; not in any binary).
- **`hack/release/bundle/lib/observability.sh`** (new, X2.11), with functions `obs_install`, `obs_uninstall` and `obs_selfcheck`:
  1. Create namespaces `matr-ext-observability` and `matr-ext-observability-cluster` with labels `pod-security.kubernetes.io/enforce=restricted` and `extension.matrspace.com/name=observability`.
  2. Bootstrapped hub: `install -d -o 65534 -g 65534 -m 0700 /var/lib/matrspace/observability`. Then `helm upgrade --install observability <pkg chart> -n matr-ext-observability --set global.imageRegistry=<hub registry>/<prefix> --set storage.localPV.node=$(hostname)`. Existing-cluster mode (`--kubeconfig`): `--set storage.mode=storageClass` (or `emptyDir` with `--observability-storage emptyDir`).
  3. OB-12 fallback only: install `observability-cluster` into `matr-ext-observability-cluster`.
  4. Copy `matr-registry-reader` into both namespaces when the registry needs credentials (SC §12.5).
  5. `--no-observability` skips everything; the kernel is then installed with `observability.enabled=false`.
- **`hack/smoke-observability.sh`** (new), run by the install self-check:
  - VictoriaMetrics Ready; both NetworkPolicies present.
  - Services in `matr-ext-observability*` are ClusterIP only.
  - `GET /ext/-/observability/query/collector.freshness?cluster=<hub>` as the platform admin returns 200 within 3 min, with freshness < 120 s.
  - The same request without credentials returns 401.
  - `GET /ext/-/observability/query?query=up` returns 400 (no user PromQL).
- **Hooks** (X2.12, after P4.1/P4.2 land; batch 5): `install.sh` sources `lib/observability.sh` and calls `obs_install` after the kernel step and `obs_selfcheck` in the self-check; `uninstall.sh` calls `obs_uninstall` before kernel removal; `hack/smoke-hub.sh` calls `hack/smoke-observability.sh`.
- **Dev**: `mk/observability.mk` (P0.1 include pattern) provides `make deploy-observability-dev`, which runs helm for both charts on kind with `global.imageRegistry=""` and `storage.mode=emptyDir`.

---

## 10. Test plan

### 10.1 Unit and envtest (CI, every PR; `MATR_REQUIRE_ENVTEST=1`)

| Package | Tests |
|---|---|
| `write` | `Rewrite` golden vectors: reserved labels removed, `cluster_id` set, labels sorted, samples/exemplars/histograms byte-identical, metadata dropped. `FuzzRewrite` never panics, and its output always has exactly one `cluster_id` equal to the input ID. Check order and codes of §4.2 (405/415/413/429/400/403). Snappy decompression bomb (huge `DecodedLen`) gives 413 without allocating. RW2.0 or zstd gives 415. Backend mapping (401 → 503 plus credential refresh) |
| `backend` | Only the three paths are requested (recording transport). Query form contains `extra_label=cluster_id=<ID>`. Secret missing gives `ErrUnavailable`. Response > 8 MiB fails |
| `catalog` | §4.4 static checks with metricsql. `Render` rejects hostile IDs |
| `query` | Parameter allowlist (`query`, `match[]`, `extra_label`, `cluster_id`, duplicate `cluster` → 400). Status-code matrix with fake Authorizer/Resolver/Scope/Backend. Not-found is not revealed to unauthorized callers. ID re-check gives 409. Range clamping. Rate limits. Response headers. Output label allowlist. `cluster_id` never present. NaN/Inf kept |
| `relay` | TokenReview cases (wrong SA, wrong audience, not Pod-bound, unauthenticated) → 401. Cache TTLs. Header allowlist (the `Authorization` header is not forwarded). In-flight limit gives 429. Forwarder code mapping |
| `access` (envtest with the hub apiserver) | Hub RBAC as the compiler produces it (fixtures from P1.3 goldens: CRB `matr:hub:global:platform-admin`, RB `matr:hub:cluster:admin` in `matr-cluster-a`, and so on). SAR results: platform-admin is allowed everywhere; cluster-admin(a) is allowed for a and denied for b; cluster-viewer(a), platform-viewer, workspace admin and project admin/developer/viewer are denied (OB-5). The cache expires within 10 s after a RoleBinding is removed |
| charts (`hack/verify-observability-charts.sh`) | `helm template` with `ci/*.yaml`. Assertions: only ClusterIP Services; no `hostNetwork`, `hostPID` or `hostPort`; images contain `@sha256:`; a default-deny NetworkPolicy selects all Pods in each namespace; the only ingress allow rule targets 8428 from the gateway labels; every object has `extension.matrspace.com/name`; restricted PSA fields set; schema rejects unknown keys |

### 10.2 Security suite `test/security/observability/**` (X2.7; envtest plus in-process gateway using P3.6's harness)

Rows (ids are used in §12):

| Id | Assertion |
|---|---|
| A1–A5 | The role matrix of §10.1 `access`, end to end through `/ext/-/observability/query/{id}` with **session cookies**: admins get 200; viewers and tenant roles get 403 |
| A6 | Unauthenticated → 401. **A7** Nonexistent cluster: non-admin gets 403, admin gets 404. **A8** Unknown query ID → 404 |
| A9 | Extra params → 400. **A10** Path confusion: `/ext/-/observability/api/v1/query`, `/ext/-/observability/query/../api/v1/query`, `%2e%2e`, `//query`, `/ext/-%2Fobservability/query` (routes to `/ext/`, which is 501), POST/PUT/DELETE → 404/405/501. The backend double receives **zero** requests in every case |
| A11 | Response headers per hard constraint 5. `/query/*`-style schema: arbitrary HTML or JavaScript returned by the backend double appears only as JSON strings in label values, and only for allowlisted labels |
| A14 | PAT `read` unrestricted → admin 200; PAT scoped `cluster:a` used for b → 403; PAT scoped `workspace:w` → 403 |
| C1 | MCP access token (`aud` = MCP), extension-shaped token, cluster assertion, agent client certificate → 401 on every `/ext/-/observability/*` route (adds the row to the plan K17/K20 mis-delivery matrix) |
| C2 | Static: the MCP tool catalog (`internal/gateway/mcp/catalog`) contains no tool whose name or executor references `observability`, `/ext/` or `metrics` (except `matr.pods_top`/`nodes_top`, which use `metrics.k8s.io` on the target cluster, see B6) |
| E4 | `/agent/v1/metrics/write`: session, PAT or MCP token → 401 (machine endpoints accept machine certificates only); certificate of a revoked or deleting cluster → 401/403; host certificate `matr:host:` → 403 |
| E5 | Hub relay: no token, token of another SA, token without the audience, expired token → 401 |

### 10.3 kind e2e `test/e2e/observability/**` (X2.9; `matr-hub` + `matr-member-1` + `matr-member-2`, kind v0.33.0 with kindnet/kube-network-policies)

Setup: multicluster kind from checkpoint 2 (agents connected); `make deploy-observability-dev`; vmagent via X3 (or OB-12 helm); users and roles as in `tenancy_multicluster_test.go`.

| Id | Steps → expected |
|---|---|
| F1 | Within 3 min each cluster has `collector.freshness` < 120 s for the platform admin, and `cluster.cpu.usage` is non-empty for hub, member-1 and member-2 |
| A2' | cluster-admin(member-1) gets 200 on member-1 and 403 on member-2 and the hub. Repeated with a session cookie (console path) and a PAT via `kubectl get --raw` (kubectl path) |
| A5' | project admin with an env on member-1 → 403 on member-1 (covers RFC 0001 §15 "项目 A 的管理员…查询项目 B 的指标…被拒绝", v0.3 row: no project-scoped metric path exists, and the cluster path is denied) |
| A12 | Delete member-2's platform Cluster, re-register a new cluster under the same name (new UUID) → `cluster.cpu.usage` returns only series with the new ID. The old ID's data is still in the backend (checked by the admin port-forward of E1), yet it is not returned (OB-9) |
| B2 | PAT on `/clusters/<hub>/api/v1/namespaces/matr-ext-observability/services/http:observability-victoria-metrics:8428/proxy/api/v1/query?query=up` → 403 for every role, including platform-admin (no cluster-admin on the Hub type). Session cookie → 403 (hard constraint 5) |
| B3 | `pods/portforward`, `pods/exec` and `pods/proxy` in `matr-ext-observability` (hub) and `matr-ext-observability` (member-1) for tenant and viewer roles → 403 |
| B4 | `/clusters/member-1/…/services/matr-agent-metrics:9440/proxy/api/v1/write` as a tenant → 403 |
| B5 | `/apis/observability.matrspace.com/v1alpha1/metrics` → 404 |
| B6 (should) | metrics-server installed on member-1 (test-only): tenant `kubectl top pods -n <other env ns>` → 403; MCP `matr.pods_top` on another namespace → `isError` |
| C3 | MCP (Go SDK reference client from MCP e2e) as each role: `tools/list` has no observability tool; `matr.resources_get` for `observability.matrspace.com/v1alpha1` → `isError`; Secret `observability-backend-auth` → `isError` |
| D1 | A tenant Pod in an env namespace on the hub (test image `agnhost`, pinned by digest in the test) connects to the VictoriaMetrics Service IP and Pod IP on 8428 → timeout/refused, also with the correct basic-auth header |
| D2 | A Pod in `matr-ext-observability-cluster` (the hub vmagent namespace) → VictoriaMetrics blocked (writes are possible only through the gateway) |
| D3 | A gateway query works (positive control for the NetworkPolicy) |
| D4 | Every Service in `matr-ext-observability*` is ClusterIP; there are no Ingress, HTTPRoute or Gateway objects; no Pod has `hostNetwork` or `hostPort` |
| D5 | Tenant Pod on member-1 → vmagent:8429 blocked by NetworkPolicy. When the NetworkPolicy is deleted in a test variant, `POST /api/v1/write` without basic auth → 401 |
| D6 | Tenant Pod on member-1 → `matr-agent-metrics:9440` with no token, or with its own SA token (also when that SA is named `observability-cluster-vmagent`) → 401 |
| E1 | With a test-only vmagent configuration on member-1 (`-remoteWrite.label=cluster_id=<member-2 ID>,cluster=member-2` plus a synthetic series `matr_e2e_spoof`), the platform-admin port-forward to VictoriaMetrics (hub admin kubeconfig plus the basic-auth Secret; platform-admin local access is not a tenant path) shows `count(matr_e2e_spoof{cluster_id="<m2>"}) == 0` and `count(matr_e2e_spoof{cluster_id="<m1>"}) > 0`. The gateway emits `reservedLabelsOverwritten`. This is the design 10.2 test "集群 A 的凭据写入带集群 B 标签的数据被改写" |
| G1 | Synthetic GPU: in member-1 namespace `matr-ext-gpu-cluster`, an `agnhost porter` Pod serves `testdata/dcgm-4.9.prom` (2 GPUs, `DCGM_FI_DEV_GPU_UTIL_RATIO`, `_FB_USED_BYTES`, `_FB_CAPACITY_BYTES`) with the scrape annotations. Result: `cluster.gpu.count=2`, utilization and memory match the fixture; cluster-admin(member-2) gets 403. Variant with `testdata/dcgm-4.8.prom` (legacy names) gives the same answers |
| G2 | The same exporter in a tenant env namespace on member-1 is **not** scraped: `cluster.gpu.count` is unchanged (OB-8) |
| R1 | Cut the hub ↔ member-1 network for 10 min (docker network disconnect): the relay returns 503 and vmagent buffers. After reconnecting, the series for the gap appear (no hole longer than one scrape interval) |

### 10.4 Console (D line)

Vitest unit tests for `time-series-chart` and formatters; the Playwright mock spec of §8. The real-hub Playwright flow is added to P4.3's `e2e/real/*` list: an admin sees the monitoring page and a tenant has no nav item.

---

## 11. Interfaces required from plan items (requests; each has a fallback)

| From | Request | Fallback if not provided |
|---|---|---|
| P0.0 | Record OB-1…OB-13 (text in X2.0) | X2.0 writes `docs/validations/decisions-<date>-observability.md` itself |
| P0.2 | Add stub `cmd/matr-apiserver/wire_observability.go` (with flag hook) to the K55 list | X2.5 adds the file and a single call line in `hub.go` (no later item owns `hub.go`) |
| P0.3 | Add the two depguard rules of §4 | X2.1 edits `.golangci.yml` in batch 1 (unowned then) |
| P0.6 | OB-5 catalog change in `internal/rbac/builtin/catalog.yaml` | X2.5 edits the catalog in batch 3 and regenerates P1.3 goldens (`make generate`, §2.7) |
| P2.1 | `machine.Options.MetricsWrite http.Handler` mounted at `POST /agent/v1/metrics/write` (nil → 404); body limit ≥ 4 MiB on that path; exported principal accessor `machine.ClusterFrom(r) (assertion.ClusterID, bool)` (agent kind only) | X2.5 adds the mount (two lines) in batch 3 (no batch-3 owner of `internal/gateway/machine/*`) |
| P2.5 | `hubclient` exposes its mTLS `*http.Client` and the hub base URL; `manager` accepts extra runnables; `install` renderer has an extra-objects hook (P3.5 needs the same) | X2.8 edits `internal/agent/manager.go` and the renderer in batch 4 (no batch-4 owner of agent files) |
| P2.8 | `selfsar.Check`, `expand.Index.TrimFor(id, Target{Path: hub, Namespace})`, cluster resolver, PAT scope predicate | Adapters live only in `wire_observability.go`; signature drift is absorbed there |
| P3.6 | Exclude `test/security/observability/**` from its ownership (like `difftest`) | X2.7 moves to batch 4 (it is already planned there) |
| P3.C | Kernel chart rows of §5.3 | X2.12 applies them in batch 5 |
| P4.3 | Exclude `test/e2e/observability/**` from its `test/e2e/**` ownership in batch 4; wire `make test-e2e-observability` into the nightly job | X2.9 in batch 5 |
| P2.11/P3.8 | Package the charts listed in `hack/release/charts.list` | X2.11 edits the build script in batch 4 (unowned then) |
| P4.1/P4.2 | Source `lib/observability.sh`; call `smoke-observability.sh` | X2.12 adds the hook lines in batch 5 |
| X3 | §7 contract (Component BD, per-cluster namespace, `global.imageRegistry`, built-in registry) | OB-12 |
| X4 | dcgm-exporter Pod annotations of §5.2 in a `matr-*` namespace | GPU queries return empty; the console hides the GPU panel |

---

## 12. How exit criterion 7 (and the criterion-4 metrics) is demonstrated

| Clause of the criterion | Evidence | Where |
|---|---|---|
| "指标后端没有绕过网关的访问入口" | D1–D6, B2–B4, D4 (no exposure; NetworkPolicy blocks Pods; relay and vmagent require credentials) | kind (kube-network-policies) **and** lab L-X2-1/L-X2-2 (**Cilium 1.20.5**, real offline install) |
| Writes cannot impersonate another cluster | E1, E4, E5 | kind; lab L-X2-2 (real agent mTLS over connection (2)) |
| "经控制台…读不到其他租户或其他集群的指标" | A1–A14 with sessions; console Playwright (nav hidden, 403 message) | envtest + kind; lab L-X2-3 (browser over `ssh -L`) |
| "经 kubectl" | A14, A2' with PAT via `kubectl get --raw`; B2–B6 | envtest + kind; lab L-X2-3 |
| "经 MCP" | C1–C3 (+B6) | envtest + kind |
| Name reuse cannot leak data | A12 | kind |
| GPU usage metrics for cluster admins (criterion 4, metrics half) | G1, G2; console GPU panel against the mock and kind | kind only (synthetic) |

**Lab procedure** (`hack/lab/e2e-observability.sh`, X2.12). At most 3 VMs run at once, all on `matr-offline`, which allows VM-to-VM traffic but has no egress.

1. **L-X2-1 hub.** `lab.sh restore ubuntu2404-off1 clean --start`; copy the rc bundle; `sudo ./install.sh --yes …` (P4.1) with observability on. Then:
   - The self-check, including `smoke-observability.sh`, passes.
   - A tenant Pod in a hub env namespace, using a test-only `agnhost` image imported with `ctr` by the script (not part of the bundle), cannot reach VictoriaMetrics.
   - From the host, `ss -ltn` shows no 8428 or 8429 on the host network namespace.
   - From a second VM, `curl <hub-ip>:8428` is refused.
   - Reboot the hub VM: the data is still present (local PV).
2. **L-X2-2 members.** Two new offline VMs, `<m-debian>` and `<m-rocky>` (placeholders, named when created), are brought up as plain kubeadm 1.36 + Cilium single-node managed clusters using the MC L1 procedure (plan checkpoint 3), with images imported from the bundle. Join both. Then:
   - vmagent arrives via the Component Bundle (or OB-12).
   - Both clusters' series appear under their own `cluster_id`.
   - E1 spoof run on `<m-debian>`.
   - Stop `<m-rocky>`'s agent for 10 min, then confirm buffered data arrives (R1).
3. **L-X2-3 access.** Users: platform admin, cluster admin of each member, a project admin with an env on `<m-debian>`. Through `ssh -L 30443` from the operator's workstation: console checks in a browser, and the PAT matrix with `kubectl get --raw`.
4. Record VM sizes actually used. Hub is at least the default 2 vCPU/4 GiB; raise to 4/8 if the server allows, and lower the VictoriaMetrics `resources` otherwise. Report in `docs/validations/x2-observability.md` (X2.12): actual versions, digests, commands, raw outputs, and which rows passed. No row is reported without its output.

**Provable with the available lab** (owner adds nothing):
- No bypass with real Cilium 1.20.5 on Ubuntu 24.04 (hub), and on Debian 13 and Rocky 9 (members), fully offline.
- Write-path integrity over the real machine plane (agent mTLS) and TokenReview on real kubelets and apiservers.
- Cross-cluster isolation between two real member clusters for console and kubectl.
- Persistence over a hub reboot; buffering over a member outage.
- Zero egress (isolated network).
- All three access paths, including MCP, in kind with the real gateway and agents.

**Not provable now** (stated, not faked):
- Real GPU metrics: there is no GPU host (owner resource; plan §7 X4/X5). The DCGM path is proven only with synthetic exposition in the exporter's documented 4.9 and 4.8 formats. Real dcgm-exporter labels, Pod annotations under GPU operator v26.7.3, and real values need a GPU host. The same holds for criterion 4's "auto-detected" half (X4).
- Alma 9: no VM.
- Self-built 3-host HA members (X1 not landed); Restricted-profile members (deferred, DR).
- Member clusters whose CNI does not enforce NetworkPolicy. Only the credential layers (vmagent basic auth, relay TokenReview) can be shown, by deleting the policy in kind (D5 variant).
- Ingestion and query behaviour at 500 clusters.
- Browser matrix beyond macOS Chrome/Firefox (V-R3, owner).
- Real MCP clients asking for metrics: not needed, since no tool exists. Optional in the MCP conformance run.

---

## 13. Work items

Sizes: S = 2, M = 4, L = 8 pd. "Batch" is the plan batch in which the item may run; files are exclusive within that batch (checked against plan §5). Batch 5 is the X-integration slot after `v0.3.0-beta.1` and before `v0.3.0` (plan §7).

| ID | Title | Size | Batch | Depends on | Files (exclusive) |
|---|---|---|---|---|---|
| X2.0 | Decision record OB-1…13, RFC/design notes text, interface requests (§11) | S | 0 | P0.0 | `docs/validations/decisions-<date>-observability.md` (new) |
| X2.1 | Backend client and remote-write proxy (protowire rewrite, limits, metrics, fuzz); depguard rules | M | 1 | P0.1, P0.3 | `internal/observability/doc.go`, `internal/observability/backend/*`, `internal/observability/write/*`, `.golangci.yml` (depguard rows only) |
| X2.2 | Fixed-query catalog and `/ext/-/observability` handler (params, re-serialization, headers, limits, interfaces) | M | 1 | P0.1 | `internal/observability/catalog/*`, `internal/observability/query/*` |
| X2.3 | Metrics relay (TokenReview authenticator, forwarders, server) | S | 1 | P0.1 | `internal/observability/relay/*` |
| X2.4 | Charts `observability` (VictoriaMetrics, NetworkPolicy, auth, local PV) and `observability-cluster` (vmagent, scrape config, NetworkPolicy); chart verifier; dev make target | M | 1 | P0.1 | `charts/observability/**`, `charts/observability-cluster/**`, `hack/verify-observability-charts.sh`, `mk/observability.mk` |
| X2.5 | Gateway integration: hub SAR authorizer and cache, flags and options, wiring (query handler, hub relay `:9440`, machine write mount), kernel chart Service template; OB-5 catalog edit if P0.6 did not take it | M | 3 | P0.2, P0.4, P0.6, P2.1, P2.6, P2.8, X2.1, X2.2, X2.3 | `internal/observability/access/*`, `internal/observability/options.go`, `cmd/matr-apiserver/wire_observability.go`, `charts/matrspace/templates/observability.yaml` (new); fallback-only: `internal/rbac/builtin/catalog.yaml`, `internal/gateway/machine/options_metrics.go` (new) |
| X2.6 | Built-in Component Bundle `observability` registered with X3 | S | 3 | X3, P2.7, X2.4 | `internal/delivery/builtin/observability.go` (path per X3 registry) |
| X2.7 | Security suite rows A/C/E (envtest, in-process gateway) | M | 4 | P3.6, P3.1, X2.5 | `test/security/observability/**` |
| X2.8 | Agent integration: relay runnable, default flags, `matr-agent-metrics` Service in renderer and chart, manifest parity | S | 4 | P2.5, P3.5 (ordering), X2.3, X2.5 | `internal/agent/manager.go` (relay hook lines), `cmd/matr-agent/observability.go` (new flag file), `internal/agent/install/metricsrelay.go` (new), `charts/matr-agent/templates/metrics-relay.yaml` (new), `hack/verify-agent-manifests.sh` (fixture update) |
| X2.9 | kind e2e (F1, A2', A5', A12, B2–B6, C3, D1–D6, E1, G1–G2, R1) with test data | L | 4 | X2.5, X2.6, X2.8, P2.2, P2.4, P3.1, P2.8 | `test/e2e/observability/**` (carve-out from P4.3) |
| X2.10 | Console built-in module "基础监控": SDK client, SVG chart, monitoring page, GPU panel, mock, Playwright | M | 4 (D line after P3.7) | P3.7, X2.2 | `console/packages/sdk/src/api/observability.ts`, `console/packages/ui/src/components/time-series-chart.tsx`, `console/apps/shell/src/modules/monitoring/**`, `console/apps/shell/src/{builtin.ts,router.tsx,i18n/messages.ts,api/mock-gateway.ts}`, `console/apps/shell/e2e/monitoring.spec.ts` |
| X2.11 | Packaging and install glue: images.lock rows, chart list, license pins, `lib/observability.sh`, `smoke-observability.sh` | M | 4 | P3.8, P2.11, X2.4 | `hack/release/images.lock` (2 appended rows), `hack/release/charts.list`, `hack/release/upstream.sha256` (1 row), `hack/release/bundle/lib/observability.sh` (new), `hack/smoke-observability.sh` (new) |
| X2.12 | Install, uninstall and smoke hooks; kernel chart rows if P3.C skipped them; lab run L-X2-1…3 and validation report | M | 5 | P4.1, P4.2, X2.9, X2.11, X2.10 | `hack/release/bundle/{install.sh,uninstall.sh}` (hook lines), `hack/smoke-hub.sh` (1 line), `hack/lab/e2e-observability.sh` (new), `docs/validations/x2-observability.md` (new); fallback: `charts/matrspace/{values.yaml,values.schema.json}`, `templates/apiserver-deployment.yaml` |
| X2.13 | Docs: website pages (basic monitoring, access rules, prerequisites incl. NetworkPolicy-enforcing CNI, the documented RFC 0001 §11.3 inconsistency), apply the dated RFC and design notes | S | 5 | P4.4, X2.12 | `website/**/observability*` (new pages), `docs/rfcs/0001-api-identity-authz.md`, `docs/rfcs/0002-agent-tunnel-delivery.md` (notes only), `docs/design/00-overall-design.md` (3.3, §5 notes) |

Total: 2+4+4+2+4+4+2+4+2+8+4+4+4+2 = **50 pd** (critical path X2.1 → X2.5 → X2.8 → X2.9 → X2.12 ≈ 22 pd of work spread over batches 1–5). The plan's 30–40 pd did not count four things: the relay on both sides (OB-2/OB-3), the lab run, the install glue, and docs. Those items were assumed to sit inside P4.x, but P4.x own their files in batch 4.

**Collision check against plan items in the same batch:**
- Batch 1: X2.1–X2.4 create new directories only, plus `.golangci.yml` (P0.3 finished in batch 0; no batch-1 owner).
- Batch 3: X2.5's files are new, and its fallback files (`catalog.yaml`, the new machine options file) have no batch-3 owner. The kernel chart rows stay with P3.C in batch 3; if P3.C skips them, X2.12 applies them in batch 5. X2.6's file is new.
- Batch 4:
  - X2.7 `test/security/observability/**`: P3.6 finished.
  - X2.8 agent files: no batch-4 owner; ordered after P3.5.
  - X2.9 `test/e2e/observability/**`: needs P4.3's carve-out.
  - X2.10: D-line serial after P3.7.
  - X2.11 release files: P3.8 finished; P4.1 owns only `hack/release/bundle/{install.sh,uninstall.sh,README.md}`, and X2.11's `lib/` file is new.
- Batch 5: after P4.x.

---

## 14. Explicitly deferred (with the decision that defers it)

The following move to phase two (v0.6):
- Project and workspace scoped queries.
- User-submitted PromQL with the white-list rewrite.
- MCP observability tools (mcp channel `impersonate-on` check).
- Logs (VictoriaLogs ≥ v1.54.0, design 7.5), alerting (vmalert + Alertmanager), dashboards (Perses).
- Tenant application scraping.
- Hard tenancy via the cluster version (design 4.1, 11.3; OB-4).

Not in v0.3 at all:
- node-exporter and kube-state-metrics (OB-8).
- Backup, downsampling, multiple retention periods (community limits, design §5).
- Multi-replica VictoriaMetrics.
- A NetworkPolicy for the gateway's own namespace (chart README TODO; not needed for criterion 7, because the backend namespace policy is the boundary).

---

## 15. Risks

1. **X3 slips** → OB-12. Criterion 7 is unaffected; only automatic delivery to members is lost.
2. **Signature drift** of P2.1/P2.5/P2.8 helpers → isolated in `wire_observability.go` and the agent hook lines. Freeze the §11 requests with P0.0.
3. **OB-5 changes the tenancy catalog after P1.3 goldens exist** → regenerate per plan §2.7. Viewers losing metrics in v0.3 is intended by design and must be documented in release notes.
4. **The kubelet scrape skips TLS verification** (OB-8): anyone who can man-in-the-middle in-cluster traffic to the node IP can falsify that cluster's metrics. Integrity only, single cluster. Mitigation: `kubelet.caFile` when kubelet serving certificates are CA-signed (X1 can enable `serverTLSBootstrap` for self-built clusters).
5. **Write load through the gateway and agent.** About 1 request per 10 s per cluster at about 10–50 samples/s per small cluster. Fine for v0.3 scale; not measured beyond 3 clusters (lab). Re-evaluate a dedicated write proxy before 500-cluster work (1.0).
6. **Single gateway replica** (G10): a gateway restart interrupts writes. vmagent buffers up to 512 MB, so writes resume without loss for short outages (R1 test).
7. **Backend semantics.** The `extra_label` behaviour is relied on only as a second layer; templates carry the matcher themselves (catalog static test), and the v1.158.0 advisory concerned only `extra_filters`. Pin ≥ v1.158.0 and re-check advisories at each freeze (design 10.4).
8. **dcgm-exporter metric names may change again**: dual-name queries cover the 4.8 and 4.9 generations only; real-hardware validation is unavailable (owner GPU host).
9. **Helm-on-existing-cluster hubs whose CNI does not enforce NetworkPolicy** remain a documented prerequisite. Backend basic auth limits the exposure to holders of the gateway-only Secret, but in-cluster plaintext HTTP is visible to anyone sniffing node traffic.
10. **Hub storage.** The local PV pins VictoriaMetrics to one node; data is lost on hub reinstall (OB-11). A multi-node hub (phase two) needs a StorageClass.
11. **License scan.** `klauspost/compress` becomes a direct dependency compiled into the gateway; the R-8 notices must regenerate at the batch checkpoint (plan risk 4).
