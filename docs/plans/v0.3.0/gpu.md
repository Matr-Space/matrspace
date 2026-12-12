# Implementation spec X4: GPU (exit criterion 4)

| | |
|---|---|
| Stream | X4 "GPU" (plan §7 X4 row; §12.2.6 fixed interfaces; §12.3 items X4.0–X4.2, refined here). E line |
| Exit criterion | **#4** "GPU 节点被自动识别，集群管理员在控制台能看到 GPU 用量" (design 11.4 阶段一). The metrics half (backend, fixed queries, console panel) is X2; the delivery vehicle is X3; X4 owns the GPU stack, detection, the `gpu` packages, GPU node preflight, the GPU node view and the acceptance procedure |
| Normative sources | design 4.9 C (GPU modes, `hami` default, phase one = discovery + monitoring, HAMi compat caveat and fallback rule), 7.3 (GPU node OS matrix and driver delivery), 7.5 (GPU Operator v26.7.x / HAMi v2.11.x row), 4.10 (`gpu` package, variants, NVIDIA terms), 10.6, 11.3 (C line: Rocky driver repo + GPU preflight; E line: discovery + monitoring), 11.4 #4, 11.5, 11.6 (trim rules), 13.1 #30; RFC 0003 §3.6 (image locations, `split` exception), §3.8, §5.12, §12.3 (stage-1 constraints), §12.4; RFC 0004 §6.1, §8.1 (containerd drop-in dir), §19 (G-01…G-06); RFC 0002 §6.2–§6.4, §6.6; decisions K-1…K-103 (in particular K-69 naming, K-99 registry, K-100 image names, K-101 base content, K-102 repo signing, K-103 anti-downgrade); plan §6, §7, §12 (XK1, XK5, XK7, XK9–XK11, XK19, XK22, XK23, §12.2.1–§12.2.6, XD-6, XD-7); specs `components.md` (X3), `observability.md` (X2), `supplychain.md` (SC) |
| Baseline | `main` @ `b965f73`. No GPU code exists. `internal/hostops` has `Check`/`Preflight`/`ProbeSystem`; `api/cluster/v1alpha1/clusterreport_types.go` already has `ReportProfile.Capacity` ("含 GPU 等扩展资源"); `charts/` has `matrspace` and `matr-agent` only |
| Read-only | Nothing in the repo was changed. Names are proposals, recorded as GX-* rows in the X0.0 supplement before code (H-11) |
| Size unit | person-days (pd): S = 2, M = 4, L = 8, XL = 13 |
| Lab | x86-64 server, 16 cores / 60 GiB, KVM VMs per `hack/lab` (Ubuntu 24.04 `release-20261017`, kernel `6.8.0-147-generic`; Rocky 9.8 `20260525.0`, kernel `5.14.0-687.10.1.el9_8.0.1.x86_64`; Debian 13 `20261111-2659`, kernel `6.12.116+deb13-cloud-amd64`; values from `hack/lab/remote.sh` `os_def`), ≤ 4 running VMs, `matr-offline` isolated network, kind for e2e. **No GPU host, no AlmaLinux VM.** No other resources are assumed |

Conventions: "MUST" = needed for criterion 4. "GX-n" = decision rows of §2. "S0…S3" = simulation levels of §10. "A1…A12" = owner acceptance steps of §13.

---

## 0. Summary (minimal subset that meets criterion 4)

1. **One built-in Component row, `gpu`** (`side: cluster`, `package: gpu`, `podSecurity: privileged`, `defaultEnabled: false`), materialized by X3 as Bundle `gpu`; on members it becomes release `gpu-cluster` in `matr-ext-gpu` (RFC 0003 §5.12; XK22). Admins enable it and select clusters by the Cluster label `gpu.matrspace.com/enabled: "true"` (row default selector, AM-2). The Hub cluster gets it only with the hub installer on (XK5).
2. **One wrapper chart, `charts/gpu`**, vendoring three pinned upstream charts as subcharts: **NVIDIA GPU Operator v26.7.3** (with its pinned **NFD 0.20.1** subchart) and **HAMi v2.11.1**. A small, mechanical patch set makes their image helpers emit `<matrspace.imageRegistry>/<canonical host>/<path>@sha256:<digest>` (X3 contract rules 3 and 8, RFC 0003 §12.3 #4). Mode **`hami`** per design 4.9 C: GPU Operator device plugin off; HAMi device plugin, scheduler (kube-scheduler + extender) and webhook on; **sharing off** by `deviceSplitCount: 1` with memory and core scaling 1 (each physical GPU is advertised once; whole-GPU containers run without HAMi-core interposition). The design's fallback mode `nvidia-device-plugin` is a documented values block, chosen only by the pre-registered rule of GX-13.
3. **Drivers** (design 7.3): the GPU Operator runs in **`NVIDIADriver` CRD mode** with one CR per supported OS family, selected by NFD OS labels: **Ubuntu 24.04 → precompiled driver images by tag** (design 7.3 "优先用预编译版本"; RFC 0003 §3.6 `split` exception, because upstream rejects digests with precompiled drivers), **Rocky 9 → driver container `595.91.07-rocky9` by digest, compiling against an offline kernel-matched package repo** served in-cluster from a `gpu-driver-repo-rocky9` image. **AlmaLinux 9 / Debian 13 → host-preinstalled driver only**; no CR selects them.
4. **Detection chain (all automatic, no manual node labels)**: NFD PCI source → `feature.node.kubernetes.io/pci-10de.present=true` → GPU Operator node labeller → `nvidia.com/gpu.present=true` and `nvidia.com/gpu.deploy.*` → operands (driver, toolkit, validator, GFD, dcgm-exporter) → GFD writes `nvidia.com/gpu.{product,count,memory}` through NFD's `features.d` → HAMi device plugin (selected by `nvidia.com/gpu.deploy.device-plugin=true`) advertises `nvidia.com/gpu` → the agent's existing `ClusterReport.status.profile.capacity` carries it to the hub.
5. **Usage**: dcgm-exporter (a ClusterPolicy operand) gets the X2 scrape annotations (`observability.matrspace.com/{scrape,port}`), so vmagent scrapes it in `matr-ext-gpu`; X2's fixed GPU queries (dual names, OB-10) feed X2's console GPU panel; X4 adds a **GPU node table** to that panel (Nodes read through `/clusters/<c>` with the user's own identity). No new hub API, no new CRD.
6. **GPU node preflight G-01…G-06** (RFC 0004 §19, filled in here): a host-local library `internal/hostops/gpucheck`, a standalone read-only `matrctl gpu preflight` (managed clusters, owner acceptance) and a hook for X1's `Preflight` task tier `GPU` (self-built hosts).
7. **Offline packages**: `matrspace-gpu-v0.3.0-amd64` (charts and all generic images), `matrspace-gpu-ubuntu24.04-v0.3.0-amd64` (precompiled driver images for the listed kernels), `matrspace-gpu-rocky9-v0.3.0-amd64` (driver container image + repo image). The signed manifest gains `gpuDriver` info per driver artifact (OS, mode, kernels), which G-03 reads. NVIDIA terms are accepted at enable time (`nvidia.licenseAccepted: true`, design 4.10).
8. **Simulation for CI/lab** (no GPU host): S0 the real stack on GPU-less clusters; S1 the real detection chain triggered by an NFD feature file (the stand-in for the PCI device); S2 the real driver containers on lab VMs (precompiled image pull, Rocky offline repo, module build) up to the module load that needs hardware; S3 a dev-only `e2e-gpu-sim` row with `matr-gpusim` (fake device plugin advertising `nvidia.com/gpu`, fake dcgm-exporter emitting the real 4.9/4.8 metric names) feeding X2 and the console.
9. **Evidence**: S0–S3 prove packaging, delivery, detection wiring, driver artifacts on real kernels, the metrics path and the console. **Real-hardware acceptance of criterion 4 cannot be proven here.** `hack/gpu/acceptance.sh` is the scripted procedure an owner with a GPU host runs; its pass criteria are pre-registered in §13. Criterion 4 stays **unmet** until that report exists (XD-6: `v0.3.0` stays untagged).

Size: **≈ 46 pd** in 10 items (§16) plus ≈ 3 pd of amendments to X3/P2.11/X1 items (§15). Plan §7 said 30–40 pd; the difference is the Rocky offline repo pipeline, the upstream-chart patch set and the simulator.

---

## 1. Facts checked for this spec (2026-12-10/11; re-verify only where marked)

| Fact | Source |
|---|---|
| GPU Operator releases: **v26.7.3** 2026-11-17 (latest), v26.7.2 2026-10-14; v26.3.x is the previous line | `NVIDIA/gpu-operator` GitHub releases API (fetched 2026-12-10) |
| Chart `gpu-operator` **v26.7.3** on NGC (`https://helm.ngc.nvidia.com/nvidia`, file `charts/gpu-operator-v26.7.3.tgz`), index digest `506898724dc23aa55bbc9cbe6f3e28d413c20867e76715e726b6fff6ef13d4c7`, dependency `node-feature-discovery` **0.20.1** from `oci://registry.k8s.io/nfd/charts`, condition `nfd.enabled` | NGC Helm index (fetched 2026-12-10); `deployments/gpu-operator/Chart.lock` @ v26.7.3 |
| v26.7.3 default operand versions: driver `595.91.07`; k8s-driver-manager `v0.12.1`; container-toolkit `v1.20.2`; k8s-device-plugin (device plugin and GFD) `v0.20.2`; dcgm-exporter `4.7.0-4.9.0-distroless`; standalone DCGM `4.7.0-ubuntu24.04` (disabled by default); mig-manager `v0.15.2`; `cdi.enabled: true`; `operator.runtimeClass: nvidia`; `operator.upgradeCRD: true` (pre-upgrade hook Job); `dcgmExporter.serviceMonitor.enabled: true`; `dcgmExporter.annotations: {}` | `deployments/gpu-operator/values.yaml` @ v26.7.3 |
| The chart's operator, validator and driver-manager images are rendered as `repository/image:version` (always `:`), so the upstream chart cannot emit `@sha256` for them | `templates/_helpers.tpl` (`gpu-operator.fullimage`, `validator.fullimage`, `driver-manager.fullimage`) @ v26.7.3 |
| ClusterPolicy and NVIDIADriver operand images accept a digest: `version: "sha256:…"` gives `repository/image@sha256:…` and no OS suffix is appended | `api/nvidia/v1/clusterpolicy_types.go` `imagePath`; `api/nvidia/v1alpha1/nvidiadriver_types.go` `GetImagePath` @ v26.7.3 |
| **Precompiled drivers reject digests**: `GetPrecompiledImagePath` returns "specifying image digest is not supported when precompiled is enabled" and builds `<repo>/<image>:<version>-<kernel>-<os>` | `nvidiadriver_types.go` @ v26.7.3 |
| `NVIDIADriver` has `nodeSelector`, `repoConfig.name`, `usePrecompiled`, `manager`, `imagePullSecrets`; a non-default CR may use `nodeSelector`; with no `nodeSelector` it selects `nvidia.com/gpu.present=true` | same file (`ValidateNodeSelector`, `GetNodeSelector`) |
| Driver image tags on nvcr.io include `595.91.07-ubuntu24.04`, `595.91.07-rocky9`, `595.91.07-rhel9.8`, and precompiled `595-6.8.0-147-generic-ubuntu24.04` (= the lab Ubuntu kernel) among other `595-<kernel>-ubuntu24.04` tags | nvcr.io tag list for `nvidia/driver` (fetched 2026-12-10) |
| Node labeller: a node is a GPU node if it has `feature.node.kubernetes.io/pci-10de.present`, `pci-0302_10de.present` or `pci-0300_10de.present` = `true`; the operator then sets `nvidia.com/gpu.present=true` and the static container-workload state labels `nvidia.com/gpu.deploy.{driver,gpu-feature-discovery,container-toolkit,device-plugin,dcgm,dcgm-exporter,node-status-exporter,operator-validator,client}=true` **regardless of which operands are enabled**; it **honours an existing non-empty value** (e.g. `false`); `nvidia.com/gpu.deploy.operands=false` removes all state labels | `controllers/state_manager.go` (`gpuNodeLabels`, `gpuStateLabels`, `addGPUStateLabels`, `hasOperandsDisabled`) at the research commit; **re-verify at the v26.7.3 tag in X4.1** (S1 asserts it) |
| dcgm-exporter DaemonSet asset: container port `metrics` 9400, `DCGM_EXPORTER_KUBERNETES=true`, mounts `/var/lib/kubelet/pod-resources`, nodeSelector `nvidia.com/gpu.deploy.dcgm-exporter: "true"`, pod label `app: nvidia-dcgm-exporter`; `ClusterPolicy.spec.dcgmExporter.annotations` are copied to the **pod template** | `assets/state-dcgm-exporter/0800_daemonset.yaml`; `controllers/object_controls.go` (`addExtraAnnotations`) at the research commit; ClusterPolicy template renders `dcgmExporter.annotations` @ v26.7.3 |
| Repo config mount paths by OS ID: `rocky` → `/etc/yum.repos.d`, `ubuntu`/`debian` → `/etc/apt/sources.list.d` (the ConfigMap volume masks the image's own files) | `object_controls.go` `RepoConfigPathMap` |
| Driver container prerequisites. RHEL9 family: `yum makecache` must succeed (else FATAL); then `elfutils-libelf`, `elfutils-libelf-devel`, `kernel-headers-<KV>`, `kernel-devel-<KV>`, `kernel-<KV>` (`kernel-64k` on 64k pages), `gcc-<version that built the kernel>`. Ubuntu 24.04: `apt-get update` must succeed; `linux-headers-<KV>`, download of `linux-image-<KV>` and `linux-modules-<KV>` | `NVIDIA/gpu-driver-container` `rhel9/nvidia-driver`, `ubuntu24.04/nvidia-driver` at the research commit |
| GFD labels at k8s-device-plugin **v0.20.2**: `nvidia.com/gpu.product`, `nvidia.com/gpu.count`, `nvidia.com/gpu.memory` (MiB), `nvidia.com/gpu.family`, `nvidia.com/cuda.driver-version.full`, …; GFD writes them to `/etc/kubernetes/node-feature-discovery/features.d/gfd` (NFD local source) | `docs/gpu-feature-discovery/README.md` @ v0.20.2 |
| NFD local source: lines `<ns>/<name>[=<value>]` in files under `/etc/kubernetes/node-feature-discovery/features.d/` become node labels; dot files ignored (write then rename); the GPU Operator's NFD config sets `master.config.extraLabelNs: ["nvidia.com"]` | NFD customization guide; v26.7.3 values `node-feature-discovery:` block |
| HAMi releases: **v2.11.1** 2026-12-01 (latest), v2.11.0 2026-11-04. Chart `hami` 2.11.1, index digest `b1fb80428e9ed12d8d6f0ec5be93a4ab3fa82013137d05dc70c8fa44e44f5ce4`, `kubeVersion >= 1.23.0-0` | GitHub releases; `Project-HAMi.github.io/HAMi` index (fetched 2026-12-10) |
| HAMi values: `devices.nvidia.{deviceSplitCount: 10, deviceMemoryScaling: 1, deviceCoreScaling: 1, resourceCountName: nvidia.com/gpu, runtimeClassName: "", createRuntimeClass: false}`; `devicePlugin.nvidiaNodeSelector: {gpu: "on"}`; `devicePlugin.gpuOperatorToolkitReady.enabled: false`; `devicePlugin.service.type` empty → NodePort 31992; `devicePlugin.monitor.disableHAMiCoreForWholeGPU: true`; `scheduler.service.type: ClusterIP`; `scheduler.kubeScheduler.image.tag: ""` → the cluster's Kubernetes version, "not pinned by digest"; webhook `failurePolicy: Ignore`, certgen Jobs (`registry.k8s.io/ingress-nginx/kube-webhook-certgen:v1.6.9@sha256:01038e7de14b78d702d2849c3aad72fd25903c4765af63cf16aa3398f5d5f2dd`) | `charts/hami/values.yaml` @ v2.11.1 |
| HAMi's image helper `common.images.image` renders `registry/repository:tag` (always `:`); `resolvedKubeSchedulerTag` uses `.Capabilities.KubeVersion` | `charts/hami/templates/{_commons.tpl,_helpers.tpl}` @ v2.11.1 |
| dcgm-exporter releases: 4.10.0 (2026-11-30), **4.9.0** (2026-11-06), 4.8.4. 4.9.0 renamed `DCGM_FI_DEV_GPU_UTIL` → `DCGM_FI_DEV_GPU_UTIL_RATIO`, `DCGM_FI_DEV_FB_{USED,FREE}` (MiB) → `…_BYTES`, plus `DCGM_FI_DEV_FB_CAPACITY_BYTES` | GitHub releases; X2 spec §1 (re-checked `etc/default-counters.csv`) |
| HAMi `mock-device-plugin` (v1.0.1, Apache-2.0) only registers `gpumem`/`gpucores` from a hand-written node annotation and needs `nvidia.com/gpu` capacity already present; it does not advertise `nvidia.com/gpu` | `Project-HAMi/mock-device-plugin` README |
| Licenses: GPU Operator, dcgm-exporter, k8s-device-plugin, container-toolkit, NFD, HAMi, kube-webhook-certgen, kube-scheduler: Apache-2.0 source. NVIDIA container images (driver, DCGM inside dcgm-exporter, …) are under NVIDIA's terms (design 10.6: "GPU Operator 只有 Helm chart 是 Apache-2.0，各镜像适用 NVIDIA 自己的条款") | LICENSE files; design 10.6 |
| `ReportProfile.Capacity map[string]resource.Quantity` exists ("按资源名汇总的节点容量（含 GPU 等扩展资源）") | `api/cluster/v1alpha1/clusterreport_types.go` @ `b965f73` |
| `hostops.Check{Name(); Run(ctx) Result}`, `Status ∈ {Pass, Warn, Fail, Info, Unsupported}` | `internal/hostops/preflight.go` @ `b965f73` |
| RFC 0004 §19: G-01 告警, G-02 拒绝, G-03 拒绝 + 提示导入, G-04 拒绝, G-05 拒绝, G-06 由 E 线定; §8.1 containerd "配置启用片段目录，供 GPU 的容器工具包写入" | RFC 0004 |
| container-toolkit edits the top-level containerd config to add the drop-in to `imports` (`ensureImports`) | `NVIDIA/nvidia-container-toolkit` `pkg/config/engine/containerd/config_drop_in.go` at the research commit |

Not verified (each has a verification step, never assumed in a pass criterion): NFD 0.20.1 image tag and chart image helper; NFD `system-os_release.VERSION_ID.major` label name (S1 asserts it); the base image and enabled repos inside `driver:595.91.07-rocky9` (X4.7 step 1); whether `nvidia-installer` builds modules without a device (S2 records it); `dcgmproftester12` inside `dcgm:4.7.0-ubuntu24.04` (X4.1 checks; A6 fallback); the GPU Operator's supported preinstalled-driver range (G-04 stays Info until filled from NVIDIA's platform support page with a source link).

---

## 2. Decisions to record before code (rows for the X0.0 supplement; "负责人授权编排者代定", H-11)

| # | Decision | Basis | Not chosen |
|---|---|---|---|
| GX-1 | **One row `gpu`** (extension name `gpu`, reserved in `policy.firstPartyExtensionNames` by X3-W9). Member release `gpu-cluster` in `matr-ext-gpu`; on the Hub `gpu-cluster` in `matr-ext-gpu-cluster`. NFD comes from the GPU Operator's own subchart (the version NVIDIA tests with v26.7.3). Clusters that already run NFD must not be selected unless the admin sets `gpu-operator.nfd.enabled: false` in the row's override values, which then applies to every selected cluster (documented) | Design 10.4 (a tested tuple ships and upgrades as a unit); X3-D15 row budget; RFC 0003 §5.12 names; XK22 | Separate rows for NFD, GPU Operator and HAMi (three releases to order, three namespaces, and `dependsOn` freezes when one is excluded); kept as the fallback of AM-1 |
| GX-2 | **Mode `hami` in phase one, sharing off.** GPU Operator `devicePlugin.enabled: false`; HAMi `deviceSplitCount: 1`, `deviceMemoryScaling: 1`, `deviceCoreScaling: 1`; no ResourceQuota, Kueue or HAMi quota objects. The mode is a row value (platform-wide); the per-cluster mode CRD (`ai.matrspace.com`) and admission-time exclusivity move to v0.6 with the compute suite (with one chart rendering exactly one mode, exclusivity holds structurally). Changing the mode on a cluster with GPU nodes requires draining them first (design 4.9 C "清空并重建") | Design 4.9 C ("阶段一即按 `hami` 模式安装，只交付发现与监控；共享与配额在阶段二打开"), 11.5 | `nvidia-device-plugin` as the phase-one default (would force a GPU node-pool rebuild at v0.6, which the design avoids) |
| GX-3 | **Opt-in by cluster.** `defaultEnabled: false`; row default member selector `gpu.matrspace.com/enabled: "true"` (AM-2). The Hub cluster only with `delivery.hubInstaller.enabled` and `includeHub` (XK5). Within a selected cluster, GPU nodes are detected automatically, also nodes added later | Plan §12.2.2/§12.2.6 #2, #4; a privileged stack should not land on every cluster | NFD on every cluster plus hub-side automatic cluster labelling (privileged DaemonSet everywhere by default; new reporter field and hub controller) |
| GX-4 | **Driver delivery.** `driver.nvidiaDriverCRD.enabled: true`, `deployDefaultCR: false`; CR `matr-ubuntu2404` (precompiled, `version: "595"`, nodeSelector OS ID `ubuntu`, VERSION_ID `24.04`) and CR `matr-rocky9` (compile, `version: sha256:<595.91.07-rocky9>`, `repoConfig: gpu-driver-repo-rocky9`, nodeSelector OS ID `rocky`, VERSION_ID.major `9`). AlmaLinux 9 and Debian 13 GPU nodes match no CR and must have a preinstalled driver (design 7.3) | Design 7.3, RFC 0004 §19 G-02; upstream facts in §1 | One ClusterPolicy driver image (a single digest cannot serve two OS families); compile path for Ubuntu with an apt repo (design prefers precompiled; deferred) |
| GX-5 | **Precompiled Ubuntu driver images are referenced by tag** through the hub registry (`<registry>/nvcr.io/nvidia/driver:595-<kernel>-ubuntu24.04`). This is RFC 0003 §3.6's `split` case ("不能的，只把仓库字段改写…保留原标签"), and the only exception to X3 contract rule 8 in `charts/gpu`. Integrity: the tag→digest pairs are in the root-signed manifest; `matrctl mirror verify` checks them; only `matr-import` can write the hub registry (K-99). The console/doc lists them as "镜像未钉 digest" | RFC 0003 §3.6; upstream rejects digests with precompiled drivers (§1) | Digest-pinned compile path on Ubuntu (needs a second offline repo pipeline; contradicts 7.3's preference) |
| GX-6 | **Rocky offline repo** = an image `registry.matrspace.invalid/matrspace/gpu-driver-repo-rocky9:<version>` (`FROM scratch`: `matr-reposerver` + `/repo` with vendor-signed RPMs and `createrepo_c` metadata), in package `matrspace-gpu-rocky9-<v>-amd64`, served by a Deployment + ClusterIP Service in `matr-ext-gpu`. The repo ConfigMap masks `/etc/yum.repos.d` in the driver container and enables `gpgcheck=1` with the Rocky key shipped in the same ConfigMap (K-102 rule: vendor signatures plus metadata digest in the signed manifest). Kernel coverage = the GA kernel of each Rocky 9 minor that SC's osrepo ships plus the latest errata kernel at freeze, always including the lab kernel `5.14.0-687.10.1.el9_8.0.1.x86_64` | Design 4.10 (driver repo in `gpu` with a distro variant), 7.3, 11.3 C line; K-102 | Serving an `osrepo` OCI artifact from inside the cluster (the server would need registry credentials and the registry CA, which component namespaces do not have); a host-path repo (the driver container cannot mount it) |
| GX-7 | **HAMi settings**: `devices.nvidia.runtimeClassName: nvidia` with `createRuntimeClass: false` (the GPU Operator creates RuntimeClass `nvidia`; design 4.9 C names this remedy for GPU Operator ≥ 25.10); `devicePlugin.gpuOperatorToolkitReady.enabled: true`; `devicePlugin.nvidiaNodeSelector: {nvidia.com/gpu.deploy.device-plugin: "true"}` (set automatically by the GPU Operator, which keeps the device plugin automatic and honours the operator's per-node opt-out); both Services `ClusterIP`; webhook skips `kube-system` and `matr-system`; kube-scheduler image **by digest per Kubernetes minor** (1.36 = the tuple's 1.36 patch, `v1.36.8` in the current tuple per the X1 draft L-6; 1.37 = the latest 1.37 patch at freeze), selected from `.Capabilities.KubeVersion`, unsupported minor → render `fail`; row `compatibility.kubernetesVersions: ">=1.36.0-0 <1.38.0-0"` | Design 4.9 C, 4.10 ("含 HAMi 调度器自带的 kube-scheduler 镜像…不按 digest 固定" → we pin); GPU Operator 26.7 validated K8s 1.33–1.37 (design 7.5) | HAMi default `gpu: "on"` (manual labelling contradicts "自动识别"); tag-by-cluster-version kube-scheduler (unpinned, not offline-safe) |
| GX-8 | **dcgm-exporter**: annotations `observability.matrspace.com/scrape: "true"`, `observability.matrspace.com/port: "9400"`; `serviceMonitor.enabled: false` (no Prometheus Operator); default counters; `enablePodLabels: false`, `enablePodUID: false` | X2 §5.2 contract, OB-8, OB-10; plan §12.2.6 #3 | Custom counters (X2 queries need only the defaults) |
| GX-9 | **GPU Operator components off in v0.3**: MIG manager, standalone DCGM, node-status-exporter, GDS, GDRCopy, vGPU manager/device manager, sandbox/kata/vfio/cc, DRA (`gpuCluster.deployCR: false`), `operator.upgradeCRD: false`, `operator.cleanupCRD: false`, `psa.enabled: false` (X3 sets PSA). Disabled components get empty `repository/image/version`, so the ClusterPolicy carries no unpinned image strings | Design 4.9 C (phase one = discovery + monitoring; DRA after 1.0); X3 rules 4, 8; tenancy guard 13.11 forbids changing namespace PSA labels | Upstream defaults (unused images in CRs, hook Jobs writing CRDs with a foreign field manager) |
| GX-10 | **Console**: X4 adds a GPU node table inside X2's monitoring module and extends the GPU panel's visibility to "GPU nodes exist or GPU series exist". Data: `GET /clusters/<c>/api/v1/nodes?labelSelector=nvidia.com/gpu.present=true` as the user (hard constraints 1, 5). Same audience as X2 (OB-5: platform admins and cluster admins) | Design 11.4 #4, 11.5 (内置模块按扩展点编写); X2 §8 | A hub-side GPU inventory API or a new ClusterReport field (not needed: Nodes and `profile.capacity` already carry it) |
| GX-11 | **Preflight**: G-01…G-06 as specified in §7, IDs stable. Self-built hosts: enforced by X1's `Preflight` task tier `GPU` (AM-8). Managed clusters: the platform runs no code on their hosts, so `matrctl gpu preflight` is advisory and documented; the owner acceptance runs it | RFC 0004 §6.1, §19; design 7.1 (纳管: 平台不改其节点配置) | Running host checks through a privileged in-cluster DaemonSet (a new privileged surface on managed clusters) |
| GX-12 | **Simulation is dev-only.** Row `e2e-gpu-sim` lives only in `components.dev.yaml` (X3 rejects `e2e-*` rows in release manifests); `matr-gpusim` is built only by `make release-dev`/e2e and never enters a release package; sim never runs a driver container in kind (shared host kernel) | X3 §5.2; safety | A sim switch inside `charts/gpu` (a production chart that can advertise fake GPUs) |
| GX-13 | **Evidence and pre-registered fallback.** Criterion 4 is reported "met" only from the owner acceptance report (§13) on real hardware. Pre-registered: if A5, A6 or A9 fail in `hami` mode and every step passes in `nvidia-device-plugin` mode on the same host, v0.3.0 ships `nvidia-device-plugin` as the row default and the release note states that moving to `hami` later requires rebuilding the GPU node pools (design 4.9 C, verbatim rule). Any other failure keeps criterion 4 unmet. No reading of results is decided after seeing them | Design 4.9 C; R-1; XD-6; the project's pre-registration practice (decisions S-1…S-5) | Declaring the criterion met from simulation |
| GX-14 | **NVIDIA terms at enable time.** The `gpu` packages carry the NVIDIA license texts under `licenses/nvidia/`; the chart renders `fail` unless `nvidia.licenseAccepted: true` is set in the row's override values (`delivery.builtinBundles.gpu.values`). The admin who enables the row is the person who accepts (design 4.10 "随包附协议，安装时由用户确认"; 13.1 #30 publish without waiting for the legal opinion) | Design 4.10, 10.6, 13.1 #30, 13.2 #5 | An import-time prompt in `matrctl mirror push` (import is not install, design 4.10) |
| GX-15 | **NetworkPolicy in `matr-ext-gpu`** (X3-D6 sets none by default; X4 adds pod-scoped ones): dcgm-exporter `:9400` only from vmagent; repo server `:8080` only from pods in `matr-ext-gpu`; HAMi device plugin Pods no ingress. No namespace-wide default-deny, because HAMi's webhook is called by kube-apiserver (host network) and HAMi's own docs warn that many CNIs do not match that traffic (`failurePolicy: Ignore` would then silently skip HAMi) | Design 4.1 ("指标后端没有绕过网关的访问入口"; dcgm-exporter exposes other tenants' pod names); HAMi values doc | Namespace default-deny (breaks the webhook on host-network apiservers) |

Dated notes queued for XD.6: design 7.3 (precompiled by tag, GX-5; Ubuntu without a precompiled kernel → unsupported in v0.3), 4.9 C (phase-one mode is platform-wide, GX-2), 4.10 (variant packages `gpu-ubuntu24.04`, `gpu-rocky9`, GX-6); RFC 0004 §19 (G-01…G-06 filled, §7 below); RFC 0003 §3.6 (`global.matrspace` copy for subcharts, AM-1).

---
## 3. Architecture and reused contracts

```
hub (matr-controller-manager)                              member cluster (selected by label gpu.matrspace.com/enabled=true)
┌───────────────────────────────────────┐                 ┌──────────────────────────────────────────────────────────────────────────┐
│ X3 materializer: row "gpu" → Bundle gpu│  BD component.gpu│ matr-agent (X3 engine, matr-installer = cluster-admin)                     │
│ X3 content ctrl → BD component.gpu    │ ───────────────▶ │  verify chart sig → SSA CRDs (ClusterPolicy, NVIDIADriver, NFD …)        │
│   + values Secret (matrspace.*,       │                  │  → Helm 4 install gpu-cluster in matr-ext-gpu (privileged PSA)            │
│     global.matrspace.* (AM-1),        │                  │                                                                          │
│     nvidia.licenseAccepted, mode)     │                  │ ns matr-ext-gpu                                                          │
└───────────────────────────────────────┘                  │  gpu-operator (Deployment) ── reads ──▶ ClusterPolicy "cluster-policy"     │
                                                           │       │  NVIDIADriver matr-ubuntu2404 (precompiled, by tag, GX-5)        │
X2 (hub): /ext/-/observability/query/{cluster.gpu.*}       │       │  NVIDIADriver matr-rocky9 (digest + repoConfig, GX-4/GX-6)        │
   ▲ VictoriaMetrics ◀── /agent/v1/metrics/write ◀──┐     │       ▼ labels nodes, creates operand DaemonSets in matr-ext-gpu         │
   │                                                │     │  NFD master/worker/gc ─ pci-10de ─▶ feature.node.kubernetes.io/pci-10de.present │
console (X2.10 GPU panel + X4.9 GPU node table)     │     │  operands on GPU nodes: driver, toolkit, validator, GFD, dcgm-exporter     │
   │ GET /clusters/<c>/api/v1/nodes?…gpu.present    │     │  HAMi: scheduler (kube-scheduler@digest + extender), webhook, device plugin│
   └────────────── (user identity, /clusters) ──────┼────▶│  gpu-driver-repo-rocky9 (matr-reposerver; ClusterIP :8080)               │
                                                    │     │ ns matr-ext-observability: vmagent ── scrape :9400 (annotated pods) ─────│
                                                    └─────│  matr-agent relay (X2.8)                                                 │
                                                          └──────────────────────────────────────────────────────────────────────────┘
```

| Need | Reused contract (owner) | X4 addition |
|---|---|---|
| Delivery of the stack | X3: manifest row (`components.yaml`), Bundle, BD `component.gpu`, agent Component engine, Helm 4 SDK, post-renderer, CRD SSA (`matr-extension`, `stage1:gpu`), drift/health | Row `gpu` (§4.3); chart contract compliance (§5) |
| Platform values | X3 `helmx.PlatformValues` (`matrspace.{imageRegistry,imagePullSecrets,bundle,cluster,namespace}`) | **AM-1**: the same block also as `global.matrspace` (subcharts cannot read the parent's top-level keys) |
| Registry, image names | SC-8/K-100 mapping `<prefix>/images/<canonical host>/<path>`; X3 `matrspace.imageRegistry = <endpoint>/images`; `matr-registry-pull` (XK9) | Patched upstream image helpers (§5.4) |
| Release data | SC manifest (`Artifact`, `Package{Category: gpu, Variant}`), images.lock 5-col, `fetch-images`, `assemble`, sign, SBOM, `mirror push/verify` | `Artifact.GPUDriver` info (§4.2); variant packages; driver-repo image build (§6) |
| Metrics | X2 vmagent scrape contract (§5.2 annotations, `matr-.*` namespaces), fixed queries `cluster.gpu.*`, `gpu.device.*` (OB-10), console GPU panel (X2.10) | dcgm-exporter annotations (GX-8); GPU node table (§8) |
| Hub-side detection signal | `ClusterReport.status.profile.capacity` (agent reporter, P2.5) | none (it already sums `nvidia.com/gpu`) |
| Host checks | `internal/hostops` `Check`/`Result`/`Status`; X1 `Preflight` task tiers (RFC 0004 §6.1) | `internal/hostops/gpucheck` (§7) |
| Names | plan §3.5, §12.2.3 | §3.1 below |

### 3.1 Names (additions to plan §12.2.3)

| Thing | Name |
|---|---|
| Extension / Bundle / BD | `gpu` / Bundle `gpu` / BD `component.gpu` in `matr-cluster-<c>`; release `gpu-cluster`; namespace `matr-ext-gpu` (Hub: `matr-ext-gpu-cluster`) |
| Cluster label (selection) | `gpu.matrspace.com/enabled: "true"` (set by the admin on the platform `Cluster`) |
| CRs | ClusterPolicy `cluster-policy` (upstream default name); NVIDIADriver `matr-ubuntu2404`, `matr-rocky9` |
| Workloads | upstream names from the three charts; `gpu-driver-repo-rocky9` (Deployment, Service, ConfigMap) |
| NetworkPolicies | `gpu-dcgm-exporter-ingress`, `gpu-driver-repo-ingress`, `gpu-device-plugin-ingress` |
| Packages | `matrspace-gpu-v0.3.0-amd64`; `matrspace-gpu-ubuntu24.04-v0.3.0-amd64`; `matrspace-gpu-rocky9-v0.3.0-amd64` (`Package{Category: gpu}` with `Variant` empty, `ubuntu24.04` or `rocky9`) |
| Own images | `registry.matrspace.invalid/matrspace/gpu-driver-repo-rocky9:<release version>`; dev only: `registry.matrspace.invalid/matrspace/matr-gpusim:<version>` |
| Image role | `component:gpu` (XK7) for every image of the row, in whichever `gpu*` package it lives |
| Dev row | `e2e-gpu-sim` (release `e2e-gpu-sim-cluster`, namespace `matr-ext-e2e-gpu-sim`) |
| Node labels read (never written by the platform) | `feature.node.kubernetes.io/pci-10de.present` (NFD), `nvidia.com/gpu.present`, `nvidia.com/gpu.deploy.*` (operator), `nvidia.com/gpu.{product,count,memory}`, `nvidia.com/cuda.driver-version.full` (GFD) |
| Preflight IDs | `G-01`…`G-06` (RFC 0004 §19), check names `gpu.device`, `gpu.driver-path`, `gpu.driver-artifacts`, `gpu.preinstalled-driver`, `gpu.containerd-dropin`, `gpu.kernel-conflicts` |
| Commands | `matrctl gpu preflight` (visible), `hack/gpu/acceptance.sh`, `hack/lab/e2e-gpu.sh` |

---

## 4. Release data: rows, images, packages, manifest

### 4.1 Images (all `linux/amd64`; images.lock 5-col rows appended by X4.1, digests resolved by `fetch-upstream.sh --update`, never hand-written, plan §12.2.5)

| Canonical ref | Package | Used by | Values path (digest written by the release tool) |
|---|---|---|---|
| `nvcr.io/nvidia/gpu-operator:v26.7.3` | `gpu` | operator Deployment, validator (env `VALIDATOR_IMAGE`), ClusterPolicy `validator` | `gpu-operator.operator.version`, `gpu-operator.validator.version` |
| `nvcr.io/nvidia/cloud-native/k8s-driver-manager:v0.12.1` | `gpu` | env `DRIVER_MANAGER_IMAGE`, NVIDIADriver `manager` | `gpu-operator.driver.manager.version`, `images.driverManager` |
| `nvcr.io/nvidia/k8s/container-toolkit:v1.20.2` | `gpu` | ClusterPolicy `toolkit` | `gpu-operator.toolkit.version` |
| `nvcr.io/nvidia/k8s/dcgm-exporter:4.7.0-4.9.0-distroless` | `gpu` | ClusterPolicy `dcgmExporter` | `gpu-operator.dcgmExporter.version` |
| `nvcr.io/nvidia/k8s-device-plugin:v0.20.2` | `gpu` | ClusterPolicy `gfd` (and `devicePlugin` in fallback mode) | `gpu-operator.gfd.version`, `gpu-operator.devicePlugin.version` |
| `registry.k8s.io/nfd/node-feature-discovery:<appVersion of chart 0.20.1>` | `gpu` | NFD master, worker, gc | `gpu-operator.node-feature-discovery.image.digest` (patched helper, §5.4) |
| `docker.io/projecthami/hami:v2.11.1` | `gpu` | HAMi extender, device plugin, monitor | `hami.scheduler.extender.image.digest`, `hami.devicePlugin.image.digest`, `hami.devicePlugin.monitor.image.digest` (patched helper) |
| `registry.k8s.io/kube-scheduler:<tuple 1.36 patch>` | `gpu` | HAMi scheduler on 1.36 clusters | `hami.scheduler.kubeScheduler.image.digests.v1_36` |
| `registry.k8s.io/kube-scheduler:<latest 1.37 patch at freeze>` | `gpu` | HAMi scheduler on 1.37 clusters | `hami.scheduler.kubeScheduler.image.digests.v1_37` |
| `registry.k8s.io/ingress-nginx/kube-webhook-certgen:v1.6.9` | `gpu` | HAMi certgen hook Jobs | `hami.scheduler.patch.imageNew.digest` |
| `nvcr.io/nvidia/cloud-native/dcgm:4.7.0-ubuntu24.04` | `gpu` | **acceptance load generator only** (§13 A6; `runtime`, no values path) | — (AM-3a) |
| `nvcr.io/nvidia/driver:595.91.07-rocky9` | `gpu:rocky9` | NVIDIADriver `matr-rocky9` | `driver.rocky9.digest` |
| `registry.matrspace.invalid/matrspace/gpu-driver-repo-rocky9:<version>` (own image, §6) | `gpu:rocky9` | repo server Deployment | `driver.rocky9.repoImageDigest` (AM-3b) |
| `nvcr.io/nvidia/driver:595-<kernel>-ubuntu24.04`, one row per kernel in `kernels.yaml` | `gpu:ubuntu24.04` | NVIDIADriver `matr-ubuntu2404` (by tag, GX-5) | — (runtime, AM-3a) |

`hack/release/gpu/kernels.yaml` (X4.1; consumed by X4.1 for the precompiled rows, by X4.7 for the repo, by the manifest builder for `GPUDriver`):

```yaml
apiVersion: release.matrspace.com/v1alpha1
kind: GPUDriverKernels
driverVersion: "595.91.07"          # = gpu-operator v26.7.3 driver default; precompiled branch "595"
ubuntu24.04:
  mode: precompiled
  kernels:                          # each MUST have a published 595-<kernel>-ubuntu24.04 tag (fetch fails otherwise)
  - 6.8.0-147-generic               # lab image kernel (hack/lab os_def)
  # + kernels chosen at freeze: GA kernel of the newest Ubuntu 24.04 cloud image, latest GA errata kernel
rocky9:
  mode: repo
  releasever: "9.8"
  kernels:
  - 5.14.0-687.10.1.el9_8.0.1.x86_64   # lab image kernel
  # + GA kernel of the previous tested minor and the latest 9.x errata kernel at freeze (design 7.2 "最新小版本与前一个")
```

Sizes of the three packages are measured by `matr-release` at the first dev build and recorded in the X4 lab report; no size is assumed here.

### 4.2 Manifest additions (X4.6; `internal/supplychain/manifest/gpudriver.go`)

```go
// In Artifact (types.go, one new field): GPUDriver *GPUDriverInfo `json:"gpuDriver,omitempty"`
type GPUDriverInfo struct {
    OS            string   `json:"os"`            // "ubuntu24.04" | "rocky9"  (NFD system-os_release ID + VERSION_ID[.major])
    Mode          string   `json:"mode"`          // "precompiled" | "container" | "repo"
    DriverVersion string   `json:"driverVersion"` // "595.91.07"
    Kernels       []string `json:"kernels"`       // exact `uname -r` values covered; precompiled: exactly one per artifact
}
func validateGPUDriver(m *Manifest) error
```
Rules (called from `Validate`): `GPUDriver` only on `kind: image` artifacts in packages of category `gpu` whose `Variant == GPUDriver.OS`; `precompiled` ⇒ `len(Kernels) == 1` and the image tag equals `"595-"+Kernels[0]+"-"+OS`; `repo` ⇒ ≥ 1 kernel, the repo image of that OS; `container` ⇒ no kernels (the generic driver image); per OS at most one `container` and one `repo` artifact; every kernel string matches `^[0-9A-Za-z._+-]{1,128}$`. The `gpu` category without variant must contain the chart artifact of row `gpu`. Unit tests with one failing vector per rule.

### 4.3 Row in `hack/release/components.yaml` (append, X4.1)

```yaml
- name: gpu
  chartDir: charts/gpu
  package: gpu
  side: cluster
  defaultEnabled: false
  targets: {members: true, hub: false, memberSelector: {matchLabels: {gpu.matrspace.com/enabled: "true"}}}   # memberSelector: AM-2
  podSecurity: privileged
  priority: 10
  timeout: 20m                    # NFD + operator + HAMi + certgen hooks; operands are not release objects
  healthChecks: Default
  compatibility: {kubernetesVersions: ">=1.36.0-0 <1.38.0-0"}
  images:                         # X3-W9 pins digests into charts/gpu values before `helm package`
  - {ref: nvcr.io/nvidia/gpu-operator:v26.7.3, valuesPath: gpu-operator.operator.version}
  - {ref: nvcr.io/nvidia/gpu-operator:v26.7.3, valuesPath: gpu-operator.validator.version}
  # … one entry per row of §4.1 (runtime entries without valuesPath, AM-3a; own image, AM-3b; variant package, AM-3c)
  values:
    mode: hami
    nvidia: {licenseAccepted: false}
```

Admin enables it (hub chart values, X3 §6.2; no kernel chart change needed):

```yaml
delivery:
  builtinBundles:
    gpu:
      enabled: true
      values: {nvidia: {licenseAccepted: true}}
      # clusterSelector defaults to the row's memberSelector; includeHub: true only with delivery.hubInstaller.enabled
```

### 4.4 Dev row (`hack/release/components.dev.yaml`, append, X4.8)

```yaml
- name: e2e-gpu-sim
  chartDir: hack/release/devcharts/e2e-gpu-sim
  package: base
  side: cluster
  defaultEnabled: false
  targets: {members: true, hub: false}
  podSecurity: privileged
  images: [{ref: "registry.matrspace.invalid/matrspace/matr-gpusim:<dev version>", valuesPath: image.digest}]
  values: {}
```

---

## 5. Chart `charts/gpu` (X4.1)

### 5.1 Layout

```
charts/gpu/
  Chart.yaml                 # apiVersion v2, name gpu, version = platform version (set by release tool), appVersion "v26.7.3+hami2.11.1"
                             # dependencies (vendored, no fetch at install, X3 rule 1):
                             #   gpu-operator v26.7.3 (file://charts/gpu-operator), hami 2.11.1 (file://charts/hami, condition: hami.enabled)
  values.yaml
  charts/gpu-operator/       # upstream tgz content + patches/gpu-operator/*.patch; contains charts/node-feature-discovery (0.20.1, patched)
  charts/hami/               # upstream tgz content + patches/hami/*.patch
  templates/
    _validate.tpl            # license gate, mode consistency, registry presence
    nvidiadriver-ubuntu2404.yaml
    nvidiadriver-rocky9.yaml
    driver-repo-rocky9.yaml  # Deployment, Service, ConfigMap (repo file + Rocky GPG key)
    networkpolicies.yaml
  files/RPM-GPG-KEY-Rocky-9  # copied from the SC osrepo vendor keyring input (byte-identical, checked by verify script)
  files/LICENSES.md          # pointers to licenses/nvidia/* in the package
hack/release/gpu/
  vendor.sh                  # fetch pinned tgz (sha256 in hack/release/upstream.sha256), unpack, apply patches, write charts/gpu/charts/*
  patches/{gpu-operator,nfd,hami}/*.patch
  kernels.yaml               # §4.1
hack/verify-gpu-chart.sh     # `vendor.sh --verify` (tree == upstream + patches) and `helm template` checks of §12.1
```

Vendored trees are committed (offline, reproducible builds). `vendor.sh --verify` runs in CI's `ci-helm` job when network is available and in `make verify` in offline mode it checks only the recorded tree hash.

### 5.2 `values.yaml` (wrapper; keys under `gpu-operator:` and `hami:` are passed to the subcharts)

```yaml
global:                                     # X3 adds global.matrspace (AM-1); HAMi reads imageSource/imageRegistry from here
  imageSource: upstream
  imageRegistry: ""                         # HAMi's own override stays empty; patched helpers use global.matrspace.imageRegistry
mode: hami                                  # hami | nvidia-device-plugin  (GX-2, GX-13)
nvidia:
  licenseAccepted: false                    # GX-14; render fails until true
driver:
  ubuntu2404: {enabled: true}               # precompiled by tag (GX-5); false → nodes need a preinstalled driver
  rocky9:
    enabled: true
    digest: ""                              # filled by the release tool (595.91.07-rocky9)
    repoImageDigest: ""                     # filled by the release tool (gpu-driver-repo-rocky9)
networkPolicy:
  enabled: true
  metricsFrom:                              # X2 vmagent (member and hub sides)
    namespaces: [matr-ext-observability, matr-ext-observability-cluster]
    podLabels: {app.kubernetes.io/instance: observability-cluster}
images:
  driverManager: ""                         # digest, filled by the release tool
gpu-operator:
  nfd: {enabled: true, nodefeaturerules: false}
  psa: {enabled: false}
  cdi: {enabled: true}
  operator:
    repository: nvcr.io/nvidia              # patched helper prefixes global.matrspace.imageRegistry (§5.4)
    image: gpu-operator
    version: ""                             # sha256:… (release tool)
    upgradeCRD: false
    cleanupCRD: false
    runtimeClass: nvidia
  validator: {repository: nvcr.io/nvidia, image: gpu-operator, version: ""}
  driver:
    enabled: true
    nvidiaDriverCRD: {enabled: true, deployDefaultCR: false}
    manager: {repository: nvcr.io/nvidia/cloud-native, image: k8s-driver-manager, version: ""}
  toolkit: {enabled: true, repository: nvcr.io/nvidia/k8s, image: container-toolkit, version: ""}
  devicePlugin: {enabled: false, repository: nvcr.io/nvidia, image: k8s-device-plugin, version: ""}   # true only in nvidia-device-plugin mode
  dcgm: {enabled: false, repository: "", image: "", version: ""}
  dcgmExporter:
    enabled: true
    repository: nvcr.io/nvidia/k8s
    image: dcgm-exporter
    version: ""
    annotations:
      observability.matrspace.com/scrape: "true"
      observability.matrspace.com/port: "9400"
    serviceMonitor: {enabled: false}
    enablePodLabels: false
    enablePodUID: false
  gfd: {enabled: true, repository: nvcr.io/nvidia, image: k8s-device-plugin, version: ""}
  migManager: {enabled: false, repository: "", image: "", version: ""}
  nodeStatusExporter: {enabled: false}
  gds: {enabled: false, repository: "", image: "", version: ""}
  gdrcopy: {enabled: false, repository: "", image: "", version: ""}
  vgpuManager: {enabled: false}
  vgpuDeviceManager: {enabled: false, repository: "", image: "", version: ""}
  vfioManager: {enabled: false, repository: "", image: "", version: ""}
  sandboxDevicePlugin: {enabled: false, repository: "", image: "", version: ""}
  kataSandboxDevicePlugin: {enabled: false, repository: "", image: "", version: ""}
  ccManager: {enabled: false, repository: "", image: "", version: ""}
  sandboxWorkloads: {enabled: false}
  gpuCluster: {deployCR: false}
  clusterPolicy: {deployCR: true}
  node-feature-discovery:
    image: {repository: registry.k8s.io/nfd/node-feature-discovery, digest: ""}   # patched helper (§5.4)
hami:
  enabled: true                             # false only in nvidia-device-plugin mode
  scheduler:
    kubeScheduler:
      image: {registry: registry.k8s.io, repository: kube-scheduler, digests: {v1_36: "", v1_37: ""}}   # patched (§5.4)
    extender: {image: {registry: docker.io, repository: projecthami/hami, digest: ""}}
    service: {type: ClusterIP}
    admissionWebhook:
      failurePolicy: Ignore
      namespaceSelector:
        matchExpressions: [{key: kubernetes.io/metadata.name, operator: NotIn, values: [kube-system, matr-system]}]
    patch: {enabled: true, imageNew: {registry: registry.k8s.io, repository: ingress-nginx/kube-webhook-certgen, digest: ""}}
    certManager: {enabled: false}
  devicePlugin:
    image: {registry: docker.io, repository: projecthami/hami, digest: ""}
    monitor: {image: {registry: docker.io, repository: projecthami/hami, digest: ""}}
    gpuOperatorToolkitReady: {enabled: true}
    nvidiaNodeSelector: {nvidia.com/gpu.deploy.device-plugin: "true"}
    service: {type: ClusterIP}
  devices:
    nvidia:
      deviceSplitCount: 1
      deviceMemoryScaling: 1
      deviceCoreScaling: 1
      runtimeClassName: nvidia
      createRuntimeClass: false
  mockDevicePlugin: {enabled: false}
```

The `nvidia-device-plugin` fallback is exactly three overrides, documented as one block: `{mode: nvidia-device-plugin, hami: {enabled: false}, gpu-operator: {devicePlugin: {enabled: true}}}`.

Pull secrets (X3 contract rule 5 with XK9's constant name `matr-registry-pull`): every Pod template and every CR image block gets it through the component's own key — `gpu-operator.{operator,validator,driver.manager,toolkit,dcgmExporter,gfd,devicePlugin}.imagePullSecrets: [matr-registry-pull]` (strings, as the ClusterPolicy type expects), `gpu-operator.node-feature-discovery.imagePullSecrets: [{name: matr-registry-pull}]`, `hami.{scheduler.kubeScheduler,scheduler.extender,devicePlugin,scheduler.patch.imageNew}.image.pullSecrets: [matr-registry-pull]`. A shared `global.imagePullSecrets` is not used because NFD and HAMi expect different shapes. C-6 checks every rendered Pod template and CR.

### 5.3 Templates owned by the wrapper

`_validate.tpl` (included from every wrapper template; Helm renders it first because each template `include`s it):
- `nvidia.licenseAccepted` must be `true`, else `fail "gpu: NVIDIA 组件适用 NVIDIA 自己的许可条款，见离线包 licenses/nvidia/；接受后在 delivery.builtinBundles.gpu.values 设 nvidia.licenseAccepted: true（总体设计 4.10）"`.
- mode consistency: `hami` ⇔ `hami.enabled && !gpu-operator.devicePlugin.enabled`; `nvidia-device-plugin` ⇔ the reverse; else `fail` naming the three keys.
- `.Values.matrspace.imageRegistry` non-empty and equal to `.Values.global.matrspace.imageRegistry` (X3 injects both, AM-1; dev installs pass both explicitly), else `fail "gpu: matrspace.imageRegistry missing"`. Wrapper templates use `.Values.matrspace.*` (XK1); only the patched subchart helpers use the `global` copy.

`nvidiadriver-ubuntu2404.yaml` (if `driver.ubuntu2404.enabled`):
```yaml
apiVersion: nvidia.com/v1alpha1
kind: NVIDIADriver
metadata: {name: matr-ubuntu2404}
spec:
  driverType: gpu
  usePrecompiled: true
  repository: {{ .Values.matrspace.imageRegistry }}/nvcr.io/nvidia
  image: driver
  version: "595"                            # → <registry>/nvcr.io/nvidia/driver:595-<kernel>-ubuntu24.04 (GX-5)
  kernelModuleType: auto
  nodeSelector:
    feature.node.kubernetes.io/system-os_release.ID: ubuntu
    feature.node.kubernetes.io/system-os_release.VERSION_ID: "24.04"
  manager: {repository: {{ .Values.matrspace.imageRegistry }}/nvcr.io/nvidia/cloud-native, image: k8s-driver-manager, version: {{ .Values.images.driverManager | quote }}}
  imagePullSecrets: [matr-registry-pull]
  tolerations: [{key: nvidia.com/gpu, operator: Exists, effect: NoSchedule}]
```
`nvidiadriver-rocky9.yaml` (if `driver.rocky9.enabled`): same shape with `usePrecompiled: false`, `version: {{ .Values.driver.rocky9.digest | quote }}` (`sha256:…`), `repoConfig: {name: gpu-driver-repo-rocky9}`, nodeSelector `system-os_release.ID: rocky`, `system-os_release.VERSION_ID.major: "9"`.

`driver-repo-rocky9.yaml` (if `driver.rocky9.enabled`):
- Deployment `gpu-driver-repo-rocky9`: 1 replica; image `{{ .Values.matrspace.imageRegistry }}/registry.matrspace.invalid/matrspace/gpu-driver-repo-rocky9@{{ .Values.driver.rocky9.repoImageDigest }}`; args `--root=/repo --listen=:8080`; `automountServiceAccountToken: false`; `runAsNonRoot: true`, `runAsUser: 65534`, `readOnlyRootFilesystem: true`, `allowPrivilegeEscalation: false`, `capabilities.drop: [ALL]`, `seccompProfile: RuntimeDefault` (restricted-compliant inside a privileged namespace); probes `httpGet /healthz :8080`; resources 10m/32Mi request, 128Mi limit; `imagePullSecrets` from `matrspace.imagePullSecrets`; label `app.kubernetes.io/name: gpu-driver-repo`.
- Service `gpu-driver-repo-rocky9`: ClusterIP, 8080.
- ConfigMap `gpu-driver-repo-rocky9`:
  ```ini
  # key matrspace-gpu-driver.repo
  [matrspace-gpu-driver]
  name=MatrSpace GPU driver prerequisites (rocky9)
  baseurl=http://gpu-driver-repo-rocky9.{{ .Release.Namespace }}.svc:8080/
  enabled=1
  gpgcheck=1
  repo_gpgcheck=0
  gpgkey=file:///etc/yum.repos.d/RPM-GPG-KEY-Rocky-9
  ```
  plus key `RPM-GPG-KEY-Rocky-9` (`.Files.Get "files/RPM-GPG-KEY-Rocky-9"`). Mounted by the operator at `/etc/yum.repos.d`, masking the image's own repo files (§1).

`networkpolicies.yaml` (if `networkPolicy.enabled`): standard `networking.k8s.io/v1` objects:
- `gpu-dcgm-exporter-ingress`: `podSelector {app: nvidia-dcgm-exporter}`, Ingress from `namespaceSelector kubernetes.io/metadata.name In metricsFrom.namespaces` ∧ `podSelector metricsFrom.podLabels`, port 9400/TCP.
- `gpu-driver-repo-ingress`: `podSelector {app.kubernetes.io/name: gpu-driver-repo}`, Ingress from `podSelector: {}` (same namespace), port 8080/TCP.
- `gpu-device-plugin-ingress`: `podSelector` = the HAMi device plugin pod labels (taken from the rendered DaemonSet in the chart test, §12.1), `policyTypes: [Ingress]`, no rules.
Node-originated traffic (kubelet probes) stays allowed by NetworkPolicy semantics. Enforcement needs a NetworkPolicy-enforcing CNI, the same limit X2 records.

### 5.4 Patch set (mechanical, reviewed, re-applied by `vendor.sh` on every upstream bump)

| Upstream file | Patch | Result |
|---|---|---|
| `gpu-operator/templates/_helpers.tpl` | `gpu-operator.fullimage`, `validator.fullimage`, `driver-manager.fullimage`: prefix `.Values.global.matrspace.imageRegistry` + `/` when set; separator `@` when `version` starts with `sha256:`, else `:` | `<reg>/nvcr.io/nvidia/gpu-operator@sha256:…` in the Deployment and in env `VALIDATOR_IMAGE`, `DRIVER_MANAGER_IMAGE` |
| `gpu-operator/templates/clusterpolicy.yaml` | for each operand block that renders `repository`, prefix the injected registry (one helper `gpu.operandRepo`) | ClusterPolicy operand images `<reg>/nvcr.io/…@sha256:…` (operator resolves digests natively, §1) |
| `node-feature-discovery/templates/_helpers.tpl` (image helper) | `<global.matrspace.imageRegistry>/<image.repository>@<image.digest>` when `image.digest` set | NFD master/worker/gc pinned |
| `hami/templates/_commons.tpl` `common.images.image` | if `.global.matrspace.imageRegistry`: `<reg>/<registry>/<repository>@<imageRoot.digest>`; `fail` if the digest is empty | HAMi extender, device plugin, monitor, certgen pinned; `global.imageSource=cn` path unreachable when the registry is injected |
| `hami/templates/_helpers.tpl` `hami.scheduler.kubeScheduler.image` | pick `image.digests["v1_" + Capabilities.KubeVersion.Minor]`; missing → `fail "gpu: Kubernetes 1.<minor> is not supported by this gpu package"` | kube-scheduler pinned per minor (GX-7) |

The image refs are byte-identical to the phase-2 rewrite form `<仓库地址>/<镜像路径>@<digest>` (RFC 0003 §12.3 #4), so a phase-2 adoption does not change Pod template hashes. The only tag-form refs left are the precompiled driver images inside `NVIDIADriver matr-ubuntu2404` (GX-5), which are not Pod templates of the release.

### 5.5 What the release contains (rendered objects, for review and the chart test golden)

Release objects (Helm health watches these): operator Deployment + its SA/RBAC; NFD master Deployment, worker DaemonSet (all nodes), gc Deployment + RBAC + ConfigMaps; ClusterPolicy; NVIDIADriver ×2; HAMi scheduler Deployment (kube-scheduler + extender), its ConfigMaps, Service, MutatingWebhookConfiguration, certgen hook Jobs/RBAC, HAMi device plugin DaemonSet (0 desired on non-GPU nodes), monitor Service; repo server Deployment/Service/ConfigMap; NetworkPolicies. CRDs (applied by X3 before Helm): ClusterPolicy, NVIDIADriver, GPUCluster, ComputeDomain(s), NFD's `nodefeatures`, `nodefeaturerules`, `nodefeaturegroups` (exact set taken from `chart.CRDObjects()` in the chart test). Operand DaemonSets are created by the operator and are **not** release objects, so a long driver install never trips the row timeout or `rollbackOnFailure` (X3 contract rule 7 holds on GPU-less clusters: DaemonSets with 0 desired are Current).

---
## 6. Rocky offline driver repo and `matr-reposerver` (X4.5, X4.7)

### 6.1 `cmd/matr-reposerver` (X4.5; own Go binary, ≈ 150 lines, `CGO_ENABLED=0`)

```
matr-reposerver --root=/repo --listen=:8080 [--read-header-timeout=10s]
```
- Serves files under `--root` with `http.FileServer(http.FS(os.DirFS(root)))` behind a wrapper: only `GET`/`HEAD` (else 405); a path that resolves to a directory → 404 (no listings; dnf needs none); `fs.ValidPath` on the cleaned path; symlinks are rejected at startup (walk `root`, exit 1 if any `Lstat` is a symlink, so the image cannot point outside `/repo`).
- `GET /healthz` → 200 `ok`.
- One JSON access-log line per request (`method, path, status, bytes, remote, durationMs`) on stdout; nothing else is logged.
- `http.Server{ReadHeaderTimeout: 10s, ReadTimeout: 30s, WriteTimeout: 10m, MaxHeaderBytes: 16 KiB}`; SIGTERM → `Shutdown` with 10 s.
- Unit tests: GET/HEAD of a file, 405 on POST, 404 on a directory and on `../`, symlink at startup → error, `/healthz`.

`hack/images/gpu-driver-repo.Dockerfile` (X4.5):
```dockerfile
FROM scratch
COPY matr-reposerver /matr-reposerver
COPY repo/ /repo/
USER 65534:65534
EXPOSE 8080
ENTRYPOINT ["/matr-reposerver", "--root=/repo", "--listen=:8080"]
```
Built like every own image (SC §9.3: `buildx --platform linux/amd64 --provenance=false --sbom=false --output type=oci`, `SOURCE_DATE_EPOCH`), image name `registry.matrspace.invalid/matrspace/gpu-driver-repo-rocky9:<release version>`, package `gpu:rocky9`, role `component:gpu` (AM-4).

### 6.2 Repo build (X4.7; `hack/release/gpu/build-driver-repos.sh`, run by `build.sh` step 3 on the online build host; network at build time only, like SC §9.4)

Inputs: `hack/release/gpu/kernels.yaml` (§4.1), `hack/release/gpu/driver-repo/rocky9.base` (vendor base URLs: Rocky BaseOS/AppStream/CRB for the `releasever`, with the vault URL as fallback), `hack/release/gpu/driver-repo/rocky9.lock` (generated; one line per RPM: `<NEVRA> <sha256> <repo-relative URL>`), the Rocky 9 vendor key (the same file SC's osrepo uses; `files/RPM-GPG-KEY-Rocky-9` in the chart must be byte-identical, checked by `hack/verify-gpu-chart.sh`).

1. **Inspect the driver image once per bump** (`--inspect`): run `driver@sha256:<595.91.07-rocky9>` with `--entrypoint /bin/sh -c 'cat /etc/os-release; dnf repolist --all; rpm -qa | sort'`, store the output in `hack/release/gpu/driver-repo/rocky9.image-facts.txt` (committed). The resolution in step 2 runs **inside this image** so that it resolves against the same installed package set the driver script will see.
2. **Resolve** (`--update` only; writes `rocky9.lock`): for each kernel `K`, in a throw-away container of the driver image with `/etc/yum.repos.d` replaced by `rocky9.base`:
   - `dnf -y --setopt=install_weak_deps=False --releasever=<releasever> install --downloadonly --downloaddir=/out/K elfutils-libelf elfutils-libelf-devel kernel-headers-K kernel-devel-K kernel-K` (this is the exact list of `_install_prerequisites` in `rhel9/nvidia-driver`, §1);
   - derive the GCC version the way the driver script does (`extract-vmlinux` on the downloaded kernel's `vmlinuz`, `grep 'Linux version'`, take `gcc (GCC) x.y.z`), then `dnf … install --downloadonly gcc-x.y.z`;
   - union all RPMs, write `rocky9.lock` sorted by NEVRA.
3. **Fetch** (default mode): download exactly the locked RPMs (vault fallback), check sha256; `rpm --import <vendor key>` and `rpm --checksig` every file — a missing or wrong vendor signature fails the build (SC §9.4 rule, K-102).
4. `createrepo_c --simple-md-filenames=false repo/` (pinned `createrepo_c` in the digest-pinned build container of SC's `osrepo/base-images.lock`); `metadataDigest = sha256(repodata/repomd.xml)`.
5. Build the image (§6.1) with the repo tree as context; record `GPUDriverInfo{OS: rocky9, Mode: repo, DriverVersion: 595.91.07, Kernels: [...]}` on its manifest artifact (§4.2) and the package list in `licenses/gpu-rocky9-packages.md` (`rpm -qp --qf '%{NAME} %{VERSION} %{LICENSE}\n'`).
6. Reproducibility: the lock fixes the inputs; layers are built with sorted entries and `SOURCE_DATE_EPOCH` (SC §9.5 step 8 covers this image too).

Completeness is not proven by this procedure but by lab level **S2** (§10.4): the unmodified driver container installs its prerequisites from the served repo on an offline Rocky 9.8 VM running the lab kernel.

### 6.3 Ubuntu precompiled images

No build step: one images.lock row per kernel of `kernels.yaml` (`nvcr.io/nvidia/driver:595-<kernel>-ubuntu24.04`, package `gpu:ubuntu24.04`, role `component:gpu`), digests resolved by `fetch-upstream.sh --update`. `fetch-images` fails the build when a listed kernel has no published tag, which is how kernel coverage is kept honest. Each artifact gets `GPUDriverInfo{OS: ubuntu24.04, Mode: precompiled, Kernels: [<kernel>]}`.

---

## 7. GPU node preflight G-01…G-06 (X4.3, X4.6; RFC 0004 §19 filled in)

### 7.1 Library `internal/hostops/gpucheck` (X4.3)

```go
package gpucheck

type Path string // "container" | "preinstalled" | "unsupported"

// Catalog is read from the verified release manifest (artifacts with GPUDriver info, §4.2).
type Catalog struct {
    DriverVersion   string              // "595.91.07"
    Precompiled     map[string][]string // os → kernels ("ubuntu24.04")
    Repo            map[string][]string // os → kernels ("rocky9")
    PreinstalledMin string              // minimum host driver version; "" until filled from NVIDIA's support page (then G-04 reports the version as Info)
}

type Inputs struct {
    Declared *bool                  // host declared as GPU node; nil = unknown (standalone without --declared/--not-declared)
    Root     fs.FS                  // host root; tests use fstest.MapFS
    Kernel   string                 // `uname -r`
    OS       hostops.SystemInfo     // ID, VERSION_ID from /etc/os-release (existing ProbeSystem)
    Catalog  *Catalog               // nil → G-03 is Warn "release manifest not available"
    Artifact func(ctx context.Context, os, kernel string) (bool, error) // optional registry HEAD for G-03; nil = manifest-only
    Exec     func(ctx context.Context, name string, args ...string) ([]byte, error) // runs nvidia-smi; tests fake it
}

func Checks(in Inputs) []hostops.Check // returns the six checks in ID order
func DriverPath(osID, versionID string) (path Path, osKey string)
```

| ID / name | Reads | Pass | Not pass (RFC 0004 §19 handling) |
|---|---|---|---|
| **G-01** `gpu.device` | `sys/bus/pci/devices/*/vendor` = `0x10de` and `class` prefix `0x0300` or `0x0302` | declared and ≥ 1 device, or not declared and 0 devices; Details `devices=<n>`, `pci=<addr,…>` | **Warn**: "declared GPU node has no NVIDIA device" / "NVIDIA device present but host not declared as GPU node". `Declared == nil` → Info with the count |
| **G-02** `gpu.driver-path` | `/etc/os-release` | `ubuntu 24.04`, `rocky 9.*` → container; `almalinux 9.*`, `debian 13` → preinstalled | **Fail**: any other OS ("GPU nodes on <os> are not supported in v0.3.0; design 7.3"); container path with a host driver loaded (`/sys/module/nvidia` or `/proc/driver/nvidia/version` present): "Ubuntu/Rocky GPU nodes use the driver container; remove the host driver" |
| **G-03** `gpu.driver-artifacts` (container path) | `uname -r`; `Catalog`; optional `Artifact` | kernel ∈ `Precompiled["ubuntu24.04"]` / `Repo["rocky9"]`, and the artifact is present when `Artifact != nil` | **Fail**: "no GPU driver artifacts for kernel <k> on <os>; covered: <list>; import matrspace-gpu-<variant>-<v>-amd64 or boot a covered kernel". Preinstalled path → Info "not applicable" |
| **G-04** `gpu.preinstalled-driver` (preinstalled path) | `/proc/driver/nvidia/version`; `nvidia-smi -L` | version parsed, ≥ 1 `GPU <n>:` line, version ≥ `PreinstalledMin` (when set) | **Fail**: driver absent, no GPU listed, or too old ("GPU 节点不入池"). Version reported as Info while `PreinstalledMin == ""`. Container path → Info "not applicable" |
| **G-05** `gpu.containerd-dropin` | `/etc/containerd/config.toml` (TOML), `containerd --version` | config parses, `version >= 2`, and either `imports` already covers `/etc/containerd/conf.d/*.toml` or the file is a regular root-owned file (the toolkit adds the import itself, §1) | **Fail**: no config, unparsable, containerd < 2, or `imports` points only elsewhere and the file is immutable (`chattr +i`) |
| **G-06** `gpu.kernel-conflicts` (E-line list) | `/sys/module/nouveau`; EFI var `SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c` | container path: nouveau not loaded and Secure Boot off; preinstalled path: Info only | **Fail** (container path): "nouveau is loaded: blacklist it and reboot"; "Secure Boot is on: the driver container's modules are not signed with an enrolled key" |

TOML parsing uses the TOML module already in `go.mod` if there is one; otherwise `github.com/pelletier/go-toml/v2` (MIT), added by X4.3 with the R-8 regeneration. Unit tests: one `fstest.MapFS` fixture per row and per outcome (≥ 20 cases), including a Rocky 9.8 host with the lab kernel (Pass), the same host with `6.0.0-foo` (G-03 Fail), Debian 13 without driver (G-04 Fail), Ubuntu with nouveau (G-06 Fail).

### 7.2 `matrctl gpu preflight` (X4.6; `cmd/matrctl/gpu.go`, registered through P0.2's `register()`)

```
matrctl gpu preflight [--declared | --not-declared]
                      [--from <package dir> | --from-registry HOST[:PORT]/PREFIX --registry-ca-file F --registry-username U --registry-password-file F]
                      [--version vX.Y.Z] [-o table|json]
```
- Read-only; runs on the host it checks (needs read access to `/sys`, `/proc`, `/etc/containerd`; root only for `nvidia-smi` on some systems).
- Catalog: `manifest.LoadVerified` with `matrctl`'s embedded roots from the package dir (offline) or from the hub registry; with `--from-registry`, `Artifact` does a HEAD per matching artifact.
- Exit status 0 = no Fail; 2 = at least one Fail; 1 = error. JSON output is `[]hostops.Result`.
- Docs (handed to XD.6): run it on every GPU host before joining a **managed** cluster; self-built hosts run it inside X1's `Preflight` task (AM-8).

### 7.3 X1 hook (AM-8; X1 lane files, not X4's)

This satisfies plan §12.2.6 #6 ("GPU node preflight checks go into X1's `internal/hostops/preflight` catalogue") by import rather than by editing X1's files: X1's catalogue registers the six checks with one call. X1's host agent runs `gpucheck.Checks` when the `Preflight` task tier includes `GPU` (RFC 0004 §6.1); `Declared` comes from X1's GPU declaration on `Host` (field or label, X1's choice); results merge into `Host.status.preflight` with the same IDs. G-03's `Artifact` uses the host agent's verified manifest and hub registry client (X1 `StageArtifacts` plumbing).

---

## 8. Console: GPU node table (X4.9; D line, after X2.10)

X2.10 builds the monitoring module and its GPU panel (count, average utilization, memory used/capacity, per-device table from `cluster.gpu.*`/`gpu.device.*`). X4.9 adds:

| File | Content |
|---|---|
| `console/apps/shell/src/modules/monitoring/gpu-nodes.tsx` (+ `gpu-nodes.test.tsx`) | Table of GPU nodes: name; model (`nvidia.com/gpu.product`); GPUs (`status.capacity["nvidia.com/gpu"]`, else `nvidia.com/gpu.count`); allocatable (`status.allocatable["nvidia.com/gpu"]`); memory per GPU (`nvidia.com/gpu.memory` MiB → GiB); driver (`nvidia.com/cuda.driver-version.full`); state (below); current utilization joined from `gpu.device.utilization` by `node` |
| edit `gpu-panel.tsx` | Visibility: shown when the node list is non-empty **or** `cluster.gpu.count > 0`; the table sits above X2's per-device table |
| edits `api/mock-gateway.ts`, `i18n/messages.ts` | Mock `/clusters/<c>/api/v1/nodes?labelSelector=…` fixtures: one ready node (2 GPUs), one detected node without allocatable, one disabled node; zh/en keys under `shell.monitoring.gpu.*` |
| `console/apps/shell/e2e/monitoring-gpu.spec.ts` | Playwright on the mock: table rows and states; panel visible with nodes but no series ("驱动安装中"); hidden when neither exists |

Data path: the SDK's existing Kubernetes list call against `/clusters/<c>/api/v1/nodes?labelSelector=nvidia.com%2Fgpu.present%3Dtrue` with the session (hard constraint 1: the user's own identity through the cluster proxy; hard constraint 5: the console renders only listed fields). Refresh with the panel (30 s while visible). A 403 on nodes hides the table and shows nothing else (the audience is already restricted by X2's access check).

State column (derived, no new API):

| Node labels / status | State (zh) |
|---|---|
| `nvidia.com/gpu.deploy.operands == "false"` | 已停用 |
| allocatable `nvidia.com/gpu` > 0 | 就绪 |
| `nvidia.com/gpu.present == "true"`, no allocatable, `nvidia.com/gpu.deploy.driver == "pre-installed"` absent | 已识别，驱动安装中 |
| otherwise with `gpu.present` | 已识别，设备插件未就绪 |

---

## 9. Metrics path (X2 contract; no X2 change)

- dcgm-exporter Pods run in `matr-ext-gpu` (matches X2's `^(kube-system|matr-.*)$`) with `observability.matrspace.com/scrape: "true"` and `…/port: "9400"` (GX-8), so X2's `platform-pods` job scrapes them with `honor_labels: false`: the target labels `namespace`, `pod`, `node` win; dcgm-exporter's own `namespace`/`pod`/`container` (GPU-to-pod mapping) arrive as `exported_namespace`/`exported_pod`/`exported_container`. X2's fixed queries use only the metric names, `gpu`, `modelName` and the target label `node`, and their `Labels` allowlists drop everything else from responses.
- The write path stamps `cluster_id` (OB-2, OB-9); the read path is X2's (SAR on `observability.matrspace.com/metrics` in `matr-cluster-<c>`, platform and cluster admins only, OB-5).
- Under `hami` with split 1 the GPU-to-pod attribution of dcgm-exporter depends on how HAMi device IDs appear in the kubelet pod-resources API; this affects only `exported_pod` and is a hardware-only check (A8 records it). Cluster-level usage does not depend on it.
- `ClusterReport.status.profile.capacity["nvidia.com/gpu"]` (existing reporter) gives the hub a per-cluster GPU count for the acceptance script and the docs; no UI depends on it in v0.3.

---

## 10. Simulation for CI and the lab (X4.4, X4.8, X4.2)

### 10.1 What is real and what is simulated at each level

| Level | Real | Simulated (stand-in) | Where |
|---|---|---|---|
| **S0** no-GPU cluster | the `gpu` row, chart, all `gpu` package images, X3 delivery, NFD, GPU Operator controller, HAMi scheduler/webhook/certgen, NetworkPolicies | nothing | kind (images via the e2e registry) and lab VMs (offline, hub registry) |
| **S1** detection chain | S0 + NFD worker/master labelling, the operator's node labeller | the PCI device: an NFD feature file with `feature.node.kubernetes.io/pci-10de.present=true` (NFD's documented local source, the same channel GFD uses) | kind, lab |
| **S2** driver artifacts | S1 + the real `NVIDIADriver` selection by OS labels, the real driver DaemonSet and image (offline pull: precompiled by tag on Ubuntu, digest on Rocky), the real Rocky repo served in-cluster, the driver script's prerequisite install and module build on the real lab kernel | the GPU is absent: module load fails as expected | **lab VMs only** (never kind: the driver container would load modules into the shared host kernel) |
| **S3** usage pipeline | X3 delivery of a dev row, kubelet device manager, pod-resources API, X2 vmagent → relay → gateway → VictoriaMetrics → fixed queries, console | `matr-gpusim device-plugin` (advertises `nvidia.com/gpu`), `matr-gpusim dcgm-exporter` (real 4.9/4.8 metric names and dcgm-exporter's label set), GFD labels written as an NFD feature file (GFD's own output channel) | kind (nightly), lab (dev bundle runs only) |

The stand-ins replace only hardware-facing parts. Every platform-side component on the path of criterion 4 is the real one at some level; HAMi scheduling and allocation, the toolkit, the validator, GFD and dcgm-exporter on hardware are covered only by the owner acceptance (§13, §14).

### 10.2 `matr-gpusim` (X4.4; `test/gpusim/**`, own dev image `registry.matrspace.invalid/matrspace/matr-gpusim`)

```
test/gpusim/
  cmd/matr-gpusim/main.go          # subcommands: device-plugin | dcgm-exporter
  deviceplugin/server.go           # k8s.io/kubelet/pkg/apis/deviceplugin/v1beta1
  dcgm/exposition.go               # text exposition, schemas "4.9" (default) and "4.8"
  dcgm/testdata/{4.9,4.8}.prom     # goldens; provenance comment: dcgm-exporter 4.9.0 / 4.8.4 counters and label builder
  podresources/client.go           # k8s.io/kubelet/pkg/apis/podresources/v1 List()
  profile/profile.go               # per-node profile from a mounted ConfigMap
  Dockerfile                       # FROM scratch, static binary, USER 65534 (device-plugin mode runs as root via securityContext)
```
New module dependency: `k8s.io/kubelet` at the repo's `k8s.io/*` version (v0.37.x; Apache-2.0), used only by `test/gpusim` (depguard: forbidden in `internal/**` and `cmd/**`).

**`device-plugin`** (DaemonSet, hostPath `/var/lib/kubelet/device-plugins`, root, no API token):
- Registers resource `nvidia.com/gpu` at `kubelet.sock` with endpoint `matr-gpusim.sock`; `ListAndWatch` sends `N` healthy devices with IDs `GPU-<uuidv5(nodeName, index)>`; `N` from the profile (default 2).
- `Allocate` returns `envs: {NVIDIA_VISIBLE_DEVICES: <ids>, MATR_GPUSIM: "1"}`, no device nodes or mounts; `GetDevicePluginOptions` all false; re-registers when `kubelet.sock` is recreated (kubelet restart).
- Never writes node labels or annotations (detection must come from NFD and the operator).

**`dcgm-exporter`** (DaemonSet, hostPath `/var/lib/kubelet/pod-resources` read-only, port 9400, annotations `observability.matrspace.com/{scrape: "true", port: "9400"}`, pod label `app: nvidia-dcgm-exporter` so GX-15's NetworkPolicy shape is exercised):
- `GET /metrics` renders, per simulated GPU `i` on this node: `DCGM_FI_DEV_GPU_UTIL_RATIO`, `DCGM_FI_DEV_FB_USED_BYTES`, `DCGM_FI_DEV_FB_FREE_BYTES`, `DCGM_FI_DEV_FB_CAPACITY_BYTES`, `DCGM_FI_DEV_GPU_TEMP_CELSIUS`, `DCGM_FI_DEV_BOARD_POWER_WATTS` (schema 4.9) or `DCGM_FI_DEV_GPU_UTIL` (0–100), `DCGM_FI_DEV_FB_USED`, `DCGM_FI_DEV_FB_FREE` (MiB), `DCGM_FI_DEV_GPU_TEMP`, `DCGM_FI_DEV_POWER_USAGE` (schema 4.8); labels `gpu, UUID, pci_bus_id, device, modelName, Hostname`, plus `namespace, pod, container` for devices that the pod-resources `List()` shows allocated (dcgm-exporter's `DCGM_EXPORTER_KUBERNETES` behaviour).
- Values come from the profile, so tests assert exact numbers. `GET /health` → 200.
- The goldens are derived from source reading; **A8 of the owner acceptance captures a real exposition**, and the goldens are updated from it (label names, value types) in the release that follows.

**Profile** ConfigMap `gpusim-profile` (mounted; key = node name, `*` = default):
```yaml
"*": {gpus: 2, model: "NVIDIA A100-SXM4-80GB", memoryMiB: 81920, util: [0.25, 0.75], usedMiB: [10240, 40960], schema: "4.9"}
```

### 10.3 Dev chart `hack/release/devcharts/e2e-gpu-sim` (X4.8)

Two DaemonSets (`gpusim-device-plugin`, `gpusim-dcgm-exporter`), the profile ConfigMap, the NetworkPolicy of GX-15 (same template text as `charts/gpu`), values `nodeSelector` (default `{nvidia.com/gpu.present: "true"}`, i.e. the real operator's verdict from S1; alternative `{gpusim.matrspace.dev/enabled: "true"}` for clusters without the real stack), `profile`, `image.digest`. Satisfies the X3 contract (digest image from `matrspace.imageRegistry`, no Namespace objects, `imagePullSecrets`).

### 10.4 Procedures

Node preparation helpers (`test/gpu/simnode` Go package used by the kind tests; the same steps as shell functions in `hack/lab/e2e-gpu.sh`):
- `SimulatePCI(node)`: write `/etc/kubernetes/node-feature-discovery/features.d/.matr-gpusim` then rename to `matr-gpusim` with the line `feature.node.kubernetes.io/pci-10de.present=true` (kind: `docker exec <node>`; lab: `lab.sh ssh`).
- `SimulateGFD(node, profile)`: same mechanism, file `matr-gpusim-gfd` with `nvidia.com/gpu.product=<model with spaces→->`, `nvidia.com/gpu.count=<n>`, `nvidia.com/gpu.memory=<MiB>` (GFD's own output format and channel, §1).
- `HoldHardwareOperands(node, keep...)`: label the node `nvidia.com/gpu.deploy.<x>=false` for every operand in {driver, container-toolkit, operator-validator, gpu-feature-discovery, dcgm, dcgm-exporter, device-plugin, node-status-exporter} except `keep` (the operator honours existing values, §1). Done **before** `SimulatePCI`, so no hardware operand is ever scheduled by accident.

**S0** (kind: member-1; lab: every member): enable the row for the cluster (label + `licenseAccepted`). Assert: Bundle `gpu` `Ready` for that cluster within the row timeout; release `gpu-cluster` in `matr-ext-gpu`; Pods of operator, NFD master/gc, NFD worker (one per node), HAMi scheduler Running; HAMi device plugin DaemonSet desired 0; every DaemonSet owned by the ClusterPolicy or an NVIDIADriver (ownerReferences) has `desiredNumberScheduled == 0`; no node has `nvidia.com/gpu.present`; every container image in `matr-ext-gpu` starts with `matrspace.imageRegistry` and has `@sha256:`; a busybox Pod in a tenant namespace still schedules (HAMi webhook does not affect non-GPU Pods); the agent's container `memory.peak` during the install (X3 R2, lab only).

**S1** (kind and lab): `HoldHardwareOperands(N)` → `SimulatePCI(N)`. Assert within 3 min: `feature.node.kubernetes.io/pci-10de.present=true` on N with `managedFields` manager `nfd-master`; `nvidia.com/gpu.present=true` with manager of the operator's ServiceAccount; the operator set `nvidia.com/gpu.deploy.device-plugin` etc. only where not pre-held (verifies the §1 labeller facts at v26.7.3); `feature.node.kubernetes.io/system-os_release.ID` and `…VERSION_ID.major` exist (verifies the NVIDIADriver selector keys); on kind the node image's `system-os_release.ID` is neither `ubuntu` nor `rocky` (asserted, not assumed), so neither NVIDIADriver CR selects N and no driver DaemonSet targets N; other nodes unchanged. Remove the feature file → NFD removes the PCI label (the operator's `gpu.present` handling on removal is recorded, not asserted).

**S2** (lab only; Ubuntu 24.04 member and Rocky 9.8 member): `HoldHardwareOperands(N, keep=driver)` → `SimulatePCI(N)`. Assert:
- Ubuntu: a driver DaemonSet from `matr-ubuntu2404` targets N; its Pod pulls `<hub registry>/matrspace/images/nvcr.io/nvidia/driver:595-6.8.0-147-generic-ubuntu24.04` offline (kubelet event `Pulled`); logs reach the module load step; the Pod fails there (no device). The exact last log lines are recorded.
- Rocky: a driver DaemonSet from `matr-rocky9` targets N with the digest image; the repo ConfigMap is mounted at `/etc/yum.repos.d`; logs show `yum makecache` success against `gpu-driver-repo-rocky9`, installation of `kernel-headers/kernel-devel/kernel/elfutils/gcc` for `5.14.0-687.10.1.el9_8.0.1.x86_64`, then the module build, then failure at load. The repo server's access log shows only GETs from the driver Pod. If the installer refuses to build without a device, the evidence stops at the completed prerequisite install, which is still the repo-completeness proof; the report says which happened.
- Negative: on the Debian 13 member, `matrctl gpu preflight --declared` reports G-02 → preinstalled, G-04 Fail; no NVIDIADriver CR selects it.

**S3** (kind nightly after X2.8 merges; lab in dev-bundle runs): on member-1 run S1 for N, then `SimulateGFD(N)`, enable `e2e-gpu-sim` for member-1. Assert:
- `status.allocatable["nvidia.com/gpu"] == 2` on N; `ClusterReport.status.profile.capacity["nvidia.com/gpu"] == 2` on the hub;
- a Pod requesting `nvidia.com/gpu: 1` with label `hami.io/webhook: ignore` (HAMi's documented skip; HAMi scheduling is not simulated) runs on N; pod-resources shows it; the fake exporter then labels that GPU with the Pod;
- as cluster-admin(member-1) through the gateway: `cluster.gpu.count = 2`, `cluster.gpu.utilization ≈ 0.5` (mean of the profile), `cluster.gpu.memory.used = 50 GiB`, `cluster.gpu.memory.capacity = 160 GiB`, `gpu.device.utilization` rows for (N, 0) and (N, 1); the same queries as cluster-admin(member-2) → 403; repeat with the profile switched to schema 4.8 (dual-name queries, OB-10);
- console (real-hub Playwright, P4.3's `e2e/real/*` list): the GPU panel and the node table show N as 就绪 with the model and 2 GPUs;
- NetworkPolicy: a tenant Pod on member-1 → fake exporter Pod IP:9400 times out; vmagent's scrape succeeds (`up{job="platform-pods"}=1` for it).

---

## 11. Security, RBAC, PSA, network

| Subject | Where | Rights | Source |
|---|---|---|---|
| `matr-system/matr-installer` | members (Full); Hub only with `hubInstaller` | `cluster-admin` (applies CRDs, chart, RBAC) | X3-D8, RFC 0002 §7.2 |
| GPU Operator SA | `matr-ext-gpu` | upstream ClusterRole (nodes get/list/watch/update/patch, daemonsets, runtimeclasses, RBAC for operands, NVIDIADriver/ClusterPolicy status, …) — cluster-wide and effectively privileged; listed in the docs and in the phase-2 declaration input (RFC 0003 §7.2 `clusterAdmin` candidate) | upstream chart |
| NFD master/gc SA | `matr-ext-gpu` | nodes patch (labels), `nodefeatures` CRUD | upstream chart |
| HAMi scheduler SA | `matr-ext-gpu` | pods/binding, nodes patch (annotations, locks), leases, events, webhook config patch (certgen) | upstream chart |
| `gpu-driver-repo-rocky9` | `matr-ext-gpu` | none (`automountServiceAccountToken: false`) | §6.1 |
| `matr-gpusim` (dev) | `matr-ext-e2e-gpu-sim` | none; hostPath sockets only | §10.2 |
| Users | hub | no new rules. Nodes are read on the member through `/clusters/<c>` with the user's identity (cluster admins and platform admins have it via compiled roles); GPU usage via X2's SAR (OB-5) | GX-10 |

- **PSA**: `matr-ext-gpu` is `privileged` (row `podSecurity`; X3 labels the namespace). Tenants have no rights in `matr-ext-*` (not environment namespaces; tenant ceiling, RFC 0002 B.9). Guard 13.11 is respected: the chart sets no namespace labels (`psa.enabled: false`) and no component edits chart-owned RBAC.
- **Tenant GPU Pods**: tenants request `nvidia.com/gpu` in their environment namespaces with their own RBAC; HAMi's webhook mutates only Pods that request devices. Quotas and sharing are phase two (GX-2).
- **Network**: GX-15. The repo server serves public vendor packages; its policy keeps it in-namespace anyway.
- **Hard constraints** (design 4.1): no new gateway route, no new credential, no new hub identity; the console reads only through `/clusters` and `/ext/-/observability`; the security suite rows (§12.3 N1–N5) extend P3.6/X2.7 style checks to the GPU namespace.
- **Supply chain**: every `gpu*` artifact is in the root-signed manifest, signed, with SBOM (SC); the chart signature is verified locally by members (X3-D4); precompiled driver tags are the recorded exception (GX-5).

---
## 12. Test plan

### 12.1 Unit (CI, every PR)

| Package / file | Cases |
|---|---|
| `internal/hostops/gpucheck` (X4.3) | ≥ 20 `fstest.MapFS` fixtures: each G row × outcome; OS table (Ubuntu 24.04, Rocky 9.7/9.8, Alma 9.6, Debian 13, Ubuntu 22.04 → Fail, Rocky 10 → Fail); host driver on the container path; nouveau; Secure Boot var with value 1/0; containerd config with/without `imports`, version 1, unparsable; `Declared` nil/true/false; G-03 with and without `Artifact` |
| `cmd/matr-reposerver` (X4.5) | GET/HEAD file, 405, directory 404, `..` 404, startup symlink rejection, `/healthz` |
| `internal/supplychain/manifest` `gpudriver.go` (X4.6) | one failing vector per rule of §4.2; a valid three-package fixture |
| `cmd/matrctl/gpu.go` (X4.6) | catalog from an `oci-layout:` fixture signed with dev keys; JSON output shape; exit codes 0/2/1 |
| `test/gpusim/...` (X4.4) | device plugin against a fake kubelet `Registration` server over a temp unix socket: registration request (`nvidia.com/gpu`, endpoint), `ListAndWatch` N healthy devices, `Allocate` env, re-register after socket recreation; exposition byte-equal to `testdata/4.9.prom` and `4.8.prom`; profile parsing; Pod labels from a fake pod-resources server |
| `test/gpu/chart` (X4.1; Helm v4 SDK from X3; X3's post-renderer; values from `helmx.PlatformValues` for a fake Managed cluster) | **C-1** license gate fails; **C-2** inconsistent mode fails; **C-3** `KubeVersion` 1.36 and 1.37 render distinct kube-scheduler digests, 1.35 and 1.38 fail; **C-4** X3 post-renderer passes (no `ImageNotPinned`, `NamespaceObject`, `NamespaceViolation`, `CRDInTemplates`); **C-5** CR image audit: every ClusterPolicy/NVIDIADriver image triple is empty or `<injected registry>/…` + `sha256:`, the only exception being `matr-ubuntu2404` (`usePrecompiled: true`, `version: "595"`); env `VALIDATOR_IMAGE`/`DRIVER_MANAGER_IMAGE` are digest form; **C-6** values snapshot of GX-2/7/8/9 keys in the rendered objects; **C-7** NetworkPolicy selectors match the rendered HAMi device-plugin and repo-server Pod labels; **C-8** golden list of rendered kinds/names (§5.5); **C-9** `chart.CRDObjects()` golden (incl. subcharts); **C-10** `driver.*.enabled=false` removes CRs and repo objects; **C-11** fallback block renders the GPU Operator device plugin and no HAMi objects; **C-12** golden list of `lookup` calls in vendored templates (expected empty; any entry must be reviewed against X3 contract rule 9) |
| `hack/verify-gpu-chart.sh` (X4.1) | vendored tree hash matches `upstream tgz + patches` (network job re-fetches; offline `make verify` checks the recorded hash); Rocky key file byte-identical to SC's osrepo key input |

### 12.2 envtest (kube-apiserver 1.37, `MATR_REQUIRE_ENVTEST=1`; X4.1)

`test/gpu/chart/engine_envtest_test.go`: X3's Component engine `Apply` with the packaged `charts/gpu` from an `oci-layout:` endpoint signed with dev keys, `healthChecks: None` (envtest runs no controllers). Assert: every chart CRD established with field manager `matr-extension` and annotation `stage1:gpu`; the ClusterPolicy and both NVIDIADriver CRs are **accepted by the real upstream CRD schemas** (catches field typos the template tests cannot); release objects carry `extension.matrspace.com/name=gpu` and `delivery.matrspace.com/owner=component.gpu`; uninstall keeps the CRDs.

### 12.3 kind (X4.8; `test/gpu/e2e/**`, build tag `e2e`, nightly; `matr-hub` + `matr-member-1` + `matr-member-2`, v1.37 and one weekly round on 1.36; X3's e2e registry framework; images fetched with `matr-release fetch-images` into the e2e zot)

| # | Steps → expected |
|---|---|
| K1 (S0) | Precondition: the CI host has no NVIDIA PCI device (scan of `/sys/bus/pci/devices`; otherwise the suite skips with that reason, because kind nodes share the host's sysfs). Enable `gpu` for member-1 only → §10.4 S0 assertions; member-2 has no BD; Hub has no BD (`HubNotNamed`). Record the agent container's `memory.peak` (cgroup of the agent container in the kind node) and put the number in the X4.1 PR (plan §12.2.6 #5, X3 R2). Variant: scale the HAMi scheduler to 0 and create a busybox Pod in a tenant namespace → admitted (webhook `failurePolicy: Ignore`); record the creation latency |
| K2 (S1) | §10.4 S1 on one member-1 worker node |
| K3 (S3) | §10.4 S3 (needs X2.5/X2.8 merged and vmagent delivered by X3); schema 4.9 then 4.8 |
| K4 | Disable the row → BD deleted, release uninstalled, CRDs and namespace kept (X3 C8 analogue), held/simulated node labels untouched by the platform |
| K5 | Upgrade path: a second dev manifest with a changed `gpu` values digest → Helm revision +1, Pods of operator/NFD not restarted unless their template changed (checks that values-only changes are rolled out by Helm, X3 C6 analogue) |
| N1 | Tenant Pod on member-1 → fake dcgm-exporter Pod IP:9400 times out; vmagent scrape `up == 1` (GX-15) |
| N2 | Tenant (project developer with an env on member-1): `/clusters/member-1/api/v1/namespaces/matr-ext-gpu/pods` → 403; `pods/exec`, `pods/proxy`, `pods/portforward` in `matr-ext-gpu` → 403 |
| N3 | cluster-admin(member-2): `/ext/-/observability/query/cluster.gpu.count?cluster=member-1` → 403; `/clusters/member-1/api/v1/nodes` → 403 |
| N4 | MCP reference client as the tenant: listing nodes on member-1 → `isError`; `tools/list` has no GPU tool |
| N5 | No Service of type NodePort/LoadBalancer in `matr-ext-gpu`; no `hostPort` in any release Pod template |

The driver container never runs in kind (GX-12): K2/K3 hold the driver operand on every simulated node.

### 12.4 Lab (X4.2; `hack/lab/e2e-gpu.sh`; ≤ 4 running VMs, all on `matr-offline`; kind not running during the session)

Topology (4 VMs): `ubuntu2404-off1` hub (4 vCPU, 8 GiB, disk sized from the measured package sizes), `<m-ubuntu>` (new VM, named when created; Ubuntu 24.04 kubeadm 1.36 single-node Managed member), `<m-rocky>` (new VM; Rocky 9.8 member), `<m-debian>` (new VM; Debian 13 member). Members are built with the plan checkpoint-3 L1 procedure from the bundle's host binaries, joined with `--registry-*` and `--trust-from` (X3 §9.2). Kernels are the pinned image kernels (§0 table), which are the ones in `kernels.yaml`.

| Step | Runs | Evidence recorded |
|---|---|---|
| L-X4-1 | Hub install (`install.sh`, XI.5) + `matrctl mirror push --packages gpu,gpu-ubuntu24.04,gpu-rocky9 --to hub` + `mirror verify` offline | package sizes, digests, verify output |
| L-X4-2 | `matrctl gpu preflight --declared --from <pkg> -o json` on the three members | Ubuntu: G-01 Warn (no device), G-02 container, G-03 Pass (6.8.0-147-generic); Rocky: G-03 Pass; Debian: G-02 preinstalled, G-04 Fail |
| L-X4-3 (S0) | enable `gpu` on all three members | §10.4 S0; agent `memory.peak` during install and idle (X3 R2) |
| L-X4-4 (S1) | on each member node | §10.4 S1; NFD OS labels per distro |
| L-X4-5 (S2) | Ubuntu and Rocky members | §10.4 S2 logs, kubelet pull events, repo-server access log |
| L-X4-6 (S3) | dev bundle runs only: `e2e-gpu-sim` on the Ubuntu member | §10.4 S3 incl. console screenshot through `ssh -L` and N1 under **Cilium 1.20.5** |
| L-X4-7 | stop the hub VM; delete a NFD worker Pod and the operator Pod on the Rocky member | Pods come back from the node's image store without pulling (component images are outside criterion 8, X3 R5; recorded, not a criterion) |
| L-X4-8 | disable the row | uninstall, CRDs kept |

Report: `docs/validations/x4-gpu-lab.md` with raw outputs per row; a row without output is not reported (plan §12.4 evidence rule). Mandatory at Checkpoint 5 (dev bundle, all steps) and Checkpoint 6 (RC bundle, L-X4-1…5, 7, 8; S3 needs dev rows and is not in an RC).

---

## 13. Owner acceptance on real GPU hardware (cannot be run in this lab)

`hack/gpu/acceptance.sh` (X4.2) automates everything below; `docs/validations/x4-gpu-acceptance.md` is generated from `hack/gpu/acceptance-report.md.tmpl` and committed by the owner with the raw outputs. The procedure, its thresholds and the verdict rule are fixed now (pre-registered, GX-13).

**Prerequisites (owner resource)**
- H1: one x86-64 host with ≥ 1 NVIDIA data-center GPU supported by driver branch 595 (NVIDIA's support matrix), Secure Boot off, `nouveau` not loaded, running **Ubuntu 24.04 with a kernel listed in `kernels.yaml`** (preferred; e.g. `6.8.0-147-generic`) or **Rocky 9.8 with a listed kernel**. Alma 9/Debian 13 with a preinstalled driver is an optional second run (A-alt).
- H2: a hub installed from the RC packages with `gpu` and the matching variant package imported; it may run on a lab VM reachable from the GPU host.
- H3: the GPU host is a node of a cluster registered to that hub — (a) a single-node kubeadm 1.36 Managed cluster built from the base package binaries and joined with registry and trust flags (recommended), (b) a SelfBuilt cluster through X1, or (c) the hub itself (then `delivery.hubInstaller.enabled=true`, `includeHub: true`).
- H4: two users: a cluster admin of that cluster (PAT, scope `read`), a tenant with an environment on it (PAT); optionally a cluster admin of another cluster.

**Invocation**
```
hack/gpu/acceptance.sh --hub-url https://hub.example:30443 --hub-kubeconfig hub-admin.kubeconfig \
  --cluster gpu-1 --member-kubeconfig gpu-1-admin.kubeconfig --gpu-node gpu-host-1 --ssh root@gpu-host-1 \
  --package-dir /srv/matrspace-gpu-v0.3.0-amd64 --pat-cluster-admin ca.pat --pat-tenant tenant.pat \
  [--pat-other-admin other.pat] [--mode hami|nvidia-device-plugin] [--load-image <ref>] --out ./x4-acceptance
```

| Step | Action | Pass criterion (pre-registered) |
|---|---|---|
| A0 | Record: `lspci -nn` (10de lines), `uname -r`, `/etc/os-release`, `mokutil --sb-state`, `lsmod`, `containerd --version`, server version, manifest version/digest | record only |
| A1 | `matrctl gpu preflight --declared --from <pkg> -o json` on the host | no Fail; G-01 Pass with N ≥ 1 devices |
| A2 | Label the Cluster `gpu.matrspace.com/enabled=true`; set `delivery.builtinBundles.gpu` (`enabled`, `nvidia.licenseAccepted: true`, fallback block when `--mode nvidia-device-plugin`) with `helm upgrade` of the hub release | action |
| A3 | Wait for BD `component.gpu` | ≤ 20 min: `phase=Applied`, `Verified=True`, `Ready=True`; no Bundle problem for the cluster |
| A4 | Detection (≤ 30 min after A3; the driver may take this long) | on the node: `feature.node.kubernetes.io/pci-10de.present=true` (manager `nfd-master`); `nvidia.com/gpu.present=true` (manager = GPU Operator SA); `nvidia.com/gpu.product` non-empty; `nvidia.com/gpu.count == N` (N from A0 `lspci`); `allocatable["nvidia.com/gpu"] == N`; hub `ClusterReport.status.profile.capacity["nvidia.com/gpu"] == N`; no `nvidia.com/*` or `gpu` label whose managedFields manager starts with `kubectl` |
| A5 | Stack health | `nvidia-operator-validator` Ready; host files `/run/nvidia/validations/{driver-ready,toolkit-ready,cuda-ready,plugin-ready}` exist; driver Pod Running (container path) or `nvidia.com/gpu.deploy.driver=pre-installed` (A-alt) |
| A6 | Load: Pod in the tenant's environment namespace, `nvidia.com/gpu: 1`, image `<registry>/…/nvcr.io/nvidia/cloud-native/dcgm@sha256:…` running `dcgmproftester12 --no-dcgm-validation -t 1004 -d 300` (fallback `--load-image`, recorded) | Pod Running; in `hami` mode `spec.schedulerName == hami-scheduler`; within 5 min, as the cluster admin through `/ext/-/observability/query/…`: `cluster.gpu.count == N`; max of `cluster.gpu.utilization` over the load window ≥ 0.30; `cluster.gpu.memory.used > 0`; `gpu.device.utilization` has a row with the node and the A4 model |
| A7 | Console: Playwright (P4.3 `e2e/real` harness, script `hack/gpu/console-check.spec.ts`) as the cluster admin opens `/console/clusters/<c>/monitoring` | GPU panel visible; node table shows the node as 就绪 with model and N; utilization chart has points; screenshot saved |
| A8 | Capture the real exposition: `kubectl -n matr-ext-gpu port-forward ds/nvidia-dcgm-exporter 19400:9400` with the member admin kubeconfig, `curl /metrics` | saved; `DCGM_FI_DEV_GPU_UTIL_RATIO` or `DCGM_FI_DEV_GPU_UTIL` present, and an FB used series present |
| A9 | Sharing off (`hami` mode): N+1 Pods each `nvidia.com/gpu: 1`; one Pod with only `nvidia.com/gpumem: 1024` | exactly N Running, the rest Pending with a scheduler message; the gpumem-only Pod gets a whole GPU or stays Pending, never shares one |
| A10 | Isolation | tenant PAT: `cluster.gpu.count` → 403, `/clusters/<c>/api/v1/namespaces/matr-ext-gpu/pods` → 403; other-cluster admin (if given) → 403 |
| A11 | Optional: disable the row | release uninstalled, CRDs kept |
| A12 | Report | PASS/FAIL table, raw outputs, versions, digests, mode, Kubernetes version |

**Verdict rule (GX-13).** Criterion 4 is **met in `hami` mode** iff A1, A3, A4, A5, A6, A7, A9 and A10 pass in `hami` mode. If A5, A6 or A9 fail in `hami` mode and the same host passes A1–A10 in `nvidia-device-plugin` mode, criterion 4 is **met in fallback mode**: the row default changes to the fallback block and the release note carries design 4.9 C's sentence about rebuilding GPU node pools. Any other outcome: **unmet**. A8 is required data in every case. The design's HAMi compatibility test names Kubernetes 1.37: if the owner can, the run is repeated on a 1.37 Managed cluster; the report states which versions were covered.

Owner effort: about half a day with a prepared hub (driver install dominates).

---

## 14. What can and cannot be proven with the available resources

| Claim | Provable here | Evidence | Not provable here (stated, not faked) |
|---|---|---|---|
| The GPU stack is packaged, signed, mirrored and installs offline | yes | SC verify, K1, L-X4-1/3 on three real distros with Cilium | — |
| Charts and CRs are digest-pinned to the cluster's registry (RFC 0003 §12.3 #4) | yes | C-4, C-5, S0 image audit | — |
| GPU-less clusters are unaffected (no operands, webhook harmless) | yes | K1, L-X4-3 | — |
| Detection wiring NFD → operator labels → operand placement (automatic) | yes, with the PCI device simulated by NFD's local source | K2, L-X4-4 | real PCI enumeration of an NVIDIA device |
| OS-specific driver selection and offline driver artifacts (Ubuntu precompiled by tag, Rocky repo) on the real lab kernels | yes, up to module load | L-X4-5 | module load, driver/GPU initialisation, the toolkit's runtime configuration with a working driver |
| `nvidia.com/gpu` advertised → allocatable → ClusterReport → hub | yes, with the fake device plugin | K3, L-X4-6 | HAMi's own device plugin (NVML), HAMi scheduling/allocation, `hami` vs fallback compatibility with GPU Operator 26.7 / containerd 2.3 / K8s 1.36–1.37 |
| GPU usage series → X2 → console for cluster admins only | yes, with the fake exporter emitting 4.9 and 4.8 names | K3, N1–N3, L-X4-6 | real dcgm-exporter values, its exact labels under GPU Operator v26.7.3, its GPU-to-Pod mapping under HAMi |
| GPU node preflight G-01…G-06 | logic fully (fixtures); real hosts for the negative cases G-01 Warn, G-02/G-04 (Debian), G-03 coverage | 12.1, L-X4-2 | G-01 Pass with a real device; G-06 Secure Boot on real firmware; G-04 Pass (needs a preinstalled driver) |
| AlmaLinux 9 GPU nodes | no | — | no VM, no GPU |
| **Criterion 4 as written** | **no** | — | needs §13 on a GPU host (owner). It stays **unmet**; `v0.3.0` stays untagged (XD-6) |

---

## 15. Interfaces requested from other items (each with a fallback)

| # | From | Request | pd | Fallback if not taken |
|---|---|---|---|---|
| AM-1 | X3-W3 (Batch 1→2) | `helmx.PlatformValues` also emits the same block as `global.matrspace` (subcharts cannot read the parent's top-level keys); RFC 0003 §3.6 dated note | 0.25 | X4.1 adds the line in Batch 4 (the `PlatformValues` file in `internal/delivery/helmx` has no Batch-4 owner); if refused, GX-1 falls back to three rows (GPU Operator with `nfd.enabled=false`, NFD, HAMi), each upstream chart as a top-level row chart (+3 pd) |
| AM-2 | X3-W4/W5 (Batch 2) | `BuiltinTargets.MemberSelector *metav1.LabelSelector`: used when no admin `clusterSelector` override exists (today the default is `{}`, i.e. all members) | 0.5 | X4.1 edits `internal/supplychain/manifest/builtin.go` and `internal/delivery/builtin/overrides.go` in Batch 4 (no owner then); until then the docs require a `clusterSelector` whenever the row is enabled |
| AM-3 | X3-W9 (Batch 3) | Row `images[]`: (a) entries without `valuesPath` (runtime images: packaged with the row's role, nothing written; RFC 0003 §3.6 `runtime: true`); (b) refs to own images built in the same release; (c) a `package` per image (`gpu:rocky9`) overriding the row's package | 0.5 | X4.2 edits `hack/tools/release/builtin.go` in Batch 5 (no owner then; X1 lane D owns `hack/tools/release/**` only in Batch 4) |
| AM-4 | P2.11 (Batch 2) | (a) images.lock column 4 accepts `<category>[:<variant>]`; (b) own images are declared in an append-only list (`hack/release/images.own`: name, Dockerfile, context script, package, roles) instead of a fixed list in code; (c) `assemble` emits a package per distinct (category, variant) present; (d) `assemble` places, under `licenses/nvidia/` of each `gpu*` package, the license files found in the layers of that package's NVIDIA images (paths listed in `hack/release/gpu/licenses.list`, extracted from the pinned images, so no URL is invented) | 1 | X4.7 implements (a)–(c) in Batch 5 in the release tool |
| AM-5 | P0.1/P4.3 | `make release` never builds `matr-gpusim`; `hack/verify-binaries` lists it as dev-only | 0 | X4.4's `mk/gpu.mk` only defines dev targets; verified by K1 against a release build |
| AM-6 | X2.4 | Keep the vmagent Pod label `app.kubernetes.io/instance: observability-cluster` stable (GX-15 selector) | 0 | C-7 renders X2's chart and fails on drift; the label is a values key in `charts/gpu` |
| AM-7 | X2.10 | Export the GPU panel as a component X4.9 can extend; GPU fixtures in the mock gateway keep the `cluster.gpu.*` ids | 0 | D-line serial stream: X4.9 edits the file after X2.10 |
| AM-8 | X1 lanes (A/C/E) | (a) GPU declaration on `Host` and `Preflight` tier `GPU` calling `gpucheck.Checks` (§7.3); (b) containerd config template keeps `imports = ["/etc/containerd/conf.d/*.toml"]` (RFC 0004 §8.1) and `ApplyNodeConfig` never removes `/etc/containerd/conf.d/*` or the import the toolkit adds; (c) host reset/re-entry leaves `/etc/kubernetes/node-feature-discovery/features.d/` to NFD/GFD | 1 | Self-built GPU hosts: admins run `matrctl gpu preflight` by hand (docs); criterion-4 evidence uses a Managed cluster (H3 a) |

---

## 16. Work items

Sizes in pd. "Files" are exclusive within the batch (plan §2.7, §12.2.5). Batches are the plan's (§12.3).

| ID | Title | Size | Batch | Depends on | Files |
|---|---|---|---|---|---|
| X4.0 | This spec; GX-1…GX-15 rows and the dated notes for the X0.0 supplement | S (1, orchestrator) | 1 | X0.0 | `docs/validations/decisions-<date>-v0.3-x.md` (rows appended by X0.0) |
| X4.3 | `internal/hostops/gpucheck` G-01…G-06 + fixtures (TOML module if needed, R-8 regeneration) | M (4) | 2 | P0.1 | `internal/hostops/gpucheck/**`, `go.mod`/`go.sum` (§2.7) |
| X4.4 | `matr-gpusim` (fake device plugin, fake dcgm-exporter 4.9/4.8, pod-resources mapping, profile) + goldens + dev image + `mk/gpu.mk` dev targets; `k8s.io/kubelet` dependency (test-only, depguard row) | M+ (5) | 2 | P0.1 | `test/gpusim/**`, `mk/gpu.mk`, `go.mod`/`go.sum`, one depguard rule in `.golangci.yml` (no Batch-2 owner) |
| X4.5 | `cmd/matr-reposerver` + `hack/images/gpu-driver-repo.Dockerfile` | S (2) | 2 | P0.1 | `cmd/matr-reposerver/**`, `hack/images/gpu-driver-repo.Dockerfile` |
| X4.6 | Manifest `GPUDriverInfo` + validation; `matrctl gpu preflight` (catalog from package dir or registry) | M (4) | 3 | P1.8, P2.11, X3-W4, X4.3 | `internal/supplychain/manifest/gpudriver.go` (+ tests), one field in `types.go`, one call in `validate.go` (no Batch-3 owner), `cmd/matrctl/gpu.go` |
| X4.1 | Chart `charts/gpu` (vendored + patched GPU Operator v26.7.3 / NFD 0.20.1 / HAMi v2.11.1; values; wrapper templates; license and mode gates); `vendor.sh`, patches, `kernels.yaml`; `hack/verify-gpu-chart.sh`; row in `components.yaml`; images.lock and upstream.sha256 rows (append); chart unit tests C-1…C-12; envtest with the X3 engine | L+ (10) | 4 | X3-W3 (+AM-1), X3-W9 (+AM-3), X3-W10, X2.4 (labels), X4.0 | `charts/gpu/**`, `hack/release/gpu/{vendor.sh,patches/**,kernels.yaml,licenses.list}`, `hack/verify-gpu-chart.sh`, appends to `hack/release/{components.yaml,images.lock,upstream.sha256}` and tuple keys `GPU_OPERATOR_VERSION=v26.7.3`, `HAMI_VERSION=v2.11.1`, `NVIDIA_DRIVER_VERSION=595.91.07` in `hack/release/versions.env` (SC §5.1 reserves `gpuOperator`, `hami`; design 10.4 tuple), `test/gpu/chart/**` |
| X4.7 | Rocky driver repo pipeline (inspect, resolve/lock, fetch + vendor signature check, createrepo_c, repo image), `GPUDriverInfo` emission, package variants (AM-4 if not taken), hook in `build.sh` | M+ (5) | 4 | P3.8, X4.5, X4.6, X4.1 (`kernels.yaml`) | `hack/release/gpu/{build-driver-repos.sh,driver-repo/**}`, one hook in `hack/release/build.sh` (no Batch-4 owner) |
| X4.8 | Dev chart and row `e2e-gpu-sim`; `test/gpu/simnode`; kind e2e K1–K5, N1–N5 | M+ (6) | 4 | X4.4, X4.1, X3-W10, X2.5, X2.8 (K3 only), P3.6 (N4 harness), P4.3 (`e2e/real` console harness) | `hack/release/devcharts/e2e-gpu-sim/**`, append to `hack/release/components.dev.yaml`, `test/gpu/{simnode,e2e}/**` |
| X4.9 | Console GPU node table, panel visibility, mock fixtures, Playwright | S+ (3) | 5 (D line after X2.10) | X2.10, P3.7 | `console/apps/shell/src/modules/monitoring/{gpu-nodes.tsx,gpu-nodes.test.tsx}`, edits to `gpu-panel.tsx`, `api/mock-gateway.ts`, `i18n/messages.ts`, `console/apps/shell/e2e/monitoring-gpu.spec.ts` |
| X4.2 | Lab script and runs (Checkpoints 5, 6), report; owner acceptance script, Playwright check, report template; docs content for XD.6 (GPU page: enable, license, supported OS/kernels, preflight, fallback mode, limitations) | M+ (6) | 5 | XI.5, X4.1, X4.7, X4.8, X4.9 | `hack/lab/e2e-gpu.sh`, `hack/gpu/{acceptance.sh,acceptance-report.md.tmpl,console-check.spec.ts}`, `docs/validations/x4-gpu-lab.md` |

Total ≈ 46 pd (X4.0 1, X4.3 4, X4.4 5, X4.5 2, X4.6 4, X4.1 10, X4.7 5, X4.8 6, X4.9 3, X4.2 6) plus amendments ≈ 3 pd in other items (§15). One E-line engineer from Batch 2, a second from Batch 4 (X4.1 ∥ X4.7/X4.8).

**Collision check.**
- Batch 2: P2.x and X3-W4/W5, X1 lane B own no path under `internal/hostops/gpucheck`, `test/gpusim`, `cmd/matr-reposerver`, `hack/images/gpu-driver-repo.Dockerfile`, `mk/gpu.mk`. `.golangci.yml`: owned by X2.1 in Batch 1 only. `internal/hostops/{images.go,registry/*}` (P1.8) and `internal/hostops/preflight/*` (X1 lane A) are not touched.
- Batch 3: `internal/supplychain/manifest/*` has no Batch-3 owner (X3-W4 is Batch 2); `cmd/matrctl/gpu.go` is new (Batch-3 `cmd/matrctl` owners: X1 lane C, X3-W7, X3-W11, P3.1 — different files).
- Batch 4: `charts/gpu/**`, `hack/release/gpu/**`, `test/gpu/**` are new; row files are append-only (§12.2.5); `hack/release/build.sh` has no Batch-4 owner (P3.8 finished in Batch 3; P4.1 owns the bundle files, X1 lane D `hack/tools/release/**`); `hack/release/devcharts/**` and `components.dev.yaml` belong to X3-W9 in Batch 3 only. X4.1 and X4.7 split `hack/release/gpu/` by file.
- Batch 5: console is the serial D-line stream; `hack/lab/e2e-gpu.sh` and `hack/gpu/**` are new files (X2.12 adds a different `hack/lab` file).

**Checkpoints.**
- 2: X4.3/X4.4/X4.5 unit tests green; license scan clean.
- 3: X4.6 unit tests; `matrctl gpu preflight` against a dev package fixture.
- 4: chart tests C-1…C-12 and envtest; K1, K2, K4, K5, N2–N5 nightly; K3/N1 as soon as X2.8 is merged; `make release-dev` contains the three `gpu*` packages; `fetch-upstream.sh --verify` accepts the appended rows.
- 5 (Batch 5): L-X4-1…8 on the dev bundle; X4.9 Playwright; acceptance script dry run against the kind environment with sim (it must report A1/A4/A5/A6/A9 as FAIL or N/A, proving it does not pass on simulation).
- 6: L-X4 on the RC; owner acceptance (§13) if the owner provides a GPU host; otherwise criterion 4 is reported unmet.

---

## 17. Risks

| # | Risk | Mitigation |
|---|---|---|
| R1 | HAMi v2.11.1 with GPU Operator 26.7.3 / containerd 2.3 / K8s 1.36–1.37 is unverified upstream (design 4.9 C) and cannot be tested here | Pre-registered fallback (GX-13); fallback block tested by C-11; acceptance A5/A6/A9 decide |
| R2 | Upstream chart patches drift on bumps | Patches are small and mechanical; `vendor.sh --verify`, golden C-8/C-9, CR audit C-5 fail loudly |
| R3 | Rocky repo incomplete for a kernel (driver script needs a package we did not resolve) | Resolution runs inside the pinned driver image with the script's own package list; S2 on the real lab kernel; G-03 rejects uncovered kernels before join |
| R4 | Precompiled Ubuntu images are tag-referenced (GX-5) | Tags written only by `matr-import`; digests in the signed manifest; `mirror verify`; listed as "镜像未钉 digest" in docs |
| R5 | Kernel coverage is narrow (only listed kernels) | G-03 tells users exactly which kernels are covered; documented; v0.6 may add an Ubuntu apt repo for the compile path |
| R6 | Agent memory with a GPU-Operator-sized chart (X3 R2) | Measured in L-X4-3 against design 9's 200 MiB target; if exceeded, report to X3 (worker pool 1 for large charts) |
| R7 | GPU Operator SA is cluster-wide privileged | Documented in §11; phase-2 declaration input; namespace has no tenant access |
| R8 | NVIDIA redistribution terms (legal opinion pending, 13.2 #5) | Separate optional packages, license files, enable-time acceptance (GX-14); proceed per 13.1 #30 |
| R9 | dcgm-exporter metric names change again (OB-10 covers 4.8/4.9 only) | A8 captures the real exposition; gpusim goldens and X2 catalog updated from it |
| R10 | `NVIDIADriver` selection by `VERSION_ID.major` label name | S1 asserts the label exists on all three distros before S2 |
| R11 | No GPU host ever arrives | Criterion 4 stays unmet and `v0.3.0` untagged (XD-6); everything else ships in `beta.2` |
| R12 | kstatus may judge an upstream CR (ClusterPolicy, NVIDIADriver) `InProgress` on GPU-less clusters and fail the Helm wait | K1 checks it at Checkpoint 4; if it happens, X4.1 asks X3 for a per-row health-exclusion list of GVKs (X3 §7.8 health is kstatus over release objects) rather than `healthChecks: None` |
| R13 | HAMi's webhook sees every Pod creation in selected clusters; an outage adds latency (`failurePolicy: Ignore`) | Scope limited by GX-3; K1 variant measures it; `kube-system` and `matr-system` excluded |
| R14 | A variant package (`gpu-rocky9`, `gpu-ubuntu24.04`) not imported → driver image pull fails on those nodes | G-03 with `--from-registry` (and X1's host agent) checks artifact presence before join; docs list the packages per OS |

## 18. Deferred (dated notes for XD.6)

- Per-cluster GPU mode CRD and admission exclusivity (`ai.matrspace.com`), GPU sharing and quotas (HAMi split > 1, Kueue), MIG, DRA modes, GDS/GDRCopy, vGPU: v0.6 or later (design 4.9 C, 11.3).
- Ubuntu compile path with an offline apt repo (for kernels without a precompiled image); Rocky 10 / Ubuntu 26.04 GPU nodes (tier 2 OS today): v0.6.
- Hub-side automatic cluster labelling from NFD results (GX-3 alternative): revisit with the compute suite.
- GPU metrics for tenants (project scope): phase two with X2's tenant queries (design 4.1, 11.5).
