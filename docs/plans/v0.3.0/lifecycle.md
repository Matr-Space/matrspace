# Implementation spec — Stream X1: C-line cluster lifecycle (exit criterion 1, criterion 8 for members)

| | |
|---|---|
| Milestone | v0.3.0 = design 11.4 阶段一 exit. X1 is the follow-up stream of `plan.md` §7 and §12 ("X1 C-line lifecycle"). `v0.3.0` is not tagged until X1 passes its lab gate (plan §0 item 1, §12.7 XD-6) |
| Criteria | **1**: offline hub, then a 3-control-plane HA cluster built from registered hosts, auto-registered as a member, one node scale-out/in, on all tier-1 OS; unfit hosts are stopped by preflight with reasons (RFC 0004 §6.2 is the acceptance basis). **8 (members)**: with the hub down, system Pods of a self-built cluster restart or reschedule without pulling |
| Normative inputs (precedence) | `docs/validations/decisions-2026-12-10-v0.3.md` (K-1…K-103) > `plan.md` (§2, §3, §12) > this spec. RFC 0004 §4–§11, §17, §21, §22; RFC 0002 §4.2–§4.4, §5.2–§5.4, §11, §12.1; RFC 0003 §3.6, §12.3; decisions A-1, A-3, A-4, S-1, S-3, S-5, T-1, T-2, T-4, H-2…H-8, H-11, C-3, G-2, R-3, R-6, R-8; design 4.5, 4.6, 4.10, 7.1, 7.2, 11.3, 11.4, 11.6; validation 01 and supplement S1 |
| Supersedes | an earlier partial draft (§0–§4 only; not in the repository). Its decisions L-1…L-20 are kept with the changes of plan §12.1 (XK4, XK21) and of §2 below; its facts F-1…F-6 were re-read against the upstream release assets saved during the research (the cluster-api v1.15.0 release from the GitHub releases API, its three `*-components.yaml` assets, and the kube-vip release list) |
| Baseline | `main` @ `b965f73`. On `main`: P0.5a merged (`api/cluster/v1alpha1/enrollment_types.go` has `EnrollmentSubject{Kind: Agent\|Host; ClusterID; HostID}` and a CEL rule that a Host subject names a `hostID`); `providers/host/**` is a scaffold (API types with TODO fields, 4 no-op reconcilers, `matr-host-provider` manager binary, controller-gen RBAC under role `matr:host-provider`); `cmd/matr-hostagent` has `run`/`preflight`/`version` only; `internal/hostops` has `Preflight`/`Check`/`ProbeSystem`. P0.2 (branch `v03/p0.2-seams`) has `cmd/matrctl/host.go` and `hub.go` placeholders and `internal/controllers/all/all.go`, but **no `wire_host.go`** (plan XK12 fallback X0.1 applies) |
| Size unit | person-days (pd): S = 2, M = 4, L = 8, XL = 13 (plan §0) |
| Read-only | Nothing in the repository was changed. Every name is a proposal, recorded through the X0.0 supplement (plan §12.7) |

---

## 0. Summary

1. **Minimal subset that genuinely meets criterion 1** (RFC 0004 is the contract; everything outside it is deferred with a decision, §2):
   - a self-written Cluster API v1beta2 infrastructure provider with seven installed CRDs (`Host`, `HostPool`, `HostAction`, `HostCluster`, `HostMachine`, `HostMachineTemplate`, `HostTask`; RFC 0004 §4);
   - host enrollment over the plan's machine plane: `/host/v1/*` on P2.1's mTLS listener, host certificates from P0.7's host intermediate, M1 hub identities `matr-hosts/host-<id>` created by a new kernel controller `hostregistration` (RFC 0002 §11.2–§11.4). SSH enrollment is the must; script enrollment is the first cut candidate (design 11.6 phase-1 #2);
   - `matr-hostagent` with an exactly-once typed task loop and seven operations: `Preflight`, `Remediate`, `StageArtifacts`, `Bootstrap`, `ApplyNodeConfig`, `Reset(Reentry|Reclaim)`, `Retire` (RFC 0004 §5.5, §5.8);
   - the full RFC 0004 §6.2 preflight table with stable IDs, host-local and hub-side halves (L-14);
   - kubeadm through the CABPK adapter (parse contract, constraint check, deterministic completion; the agent never executes `runcmd`, RFC 0004 §5.6), kube-vip ARP with the super-admin → admin switch and the pre-drain VIP handover (RFC 0004 §9.3);
   - Cilium 1.20.5 and an offline-safe CoreDNS Corefile applied by the provider over connection (1); `CNIReady` → P3.3 auto-registration (RFC 0004 §4.6 step 4);
   - scale-out/in of KubeadmControlPlane and MachineDeployment with reservation, `Reset(Reentry)`, `PendingReclaim`, `HostAction: ConfirmReclaim` (RFC 0004 §4.3, §4.4, §11.1, §11.2).
2. **How Cluster API v1.15 ships offline.** Cluster API **v1.15.0** core + CABPK + KCP plus `matr-host-provider` form the fixed built-in system extension `cluster-lifecycle` (RFC 0004 §17.2 step 7, §17.7; design 3.2 "固定的内置 Bundle"). It is a signed release-manifest row `{name: cluster-lifecycle, side: hub, bootstrap: true}` (plan §12.2.2), packaged as a Helm chart generated from the upstream YAMLs, installed on the hub at install time by X3-W11's `matrctl hub extension install` (Helm 4 SDK, plan §12.2.1, XK4), called from `install.sh` by XI.5. It is **not** a Component BundleDeployment: it never reaches members and is never materialized. Images are pulled from the hub registry by digest (RFC 0003 §12.3 rule 4). No cert-manager (L-2): X1's bootstrap hook issues the webhook serving certificates from the platform server intermediate.
3. **Criterion 8 for members** comes from `StageArtifacts`: the agent verifies the signed release manifest with the embedded root (P0.8), stages `host-images/<k8s>` from the hub registry with SC `stage.StageImages`, and imports it **pinned** with SC `hostops.ImportImages` (SC §14). The pack contains every image a member's system Pods reference: control plane ×3, etcd, CoreDNS, pause, Cilium ×3, kube-vip, `matr-agent`. Digest-referenced images are also named by digest (L-26).
4. **Lab proof within ≤ 4 running VMs** (§13.4): per tier-1 OS that has an image (Ubuntu 24.04, Rocky 9, Debian 13), on the isolated `matr-offline` network, 1 hub VM + 3 host VMs. **Gate A**: offline install, enrollment (SSH ×2, script ×1), 3-CP HA cluster, auto-registration, criterion-8 member test with the hub VM powered off. **Gate B** (same VMs, same cluster): KCP 3→1, reclaim, worker MD 0→1→0 with reclaim confirmation, KCP 1→3, same-host reentry of one CP. **Gate C**: every preflight rejection a VM can carry. **Not provable**: Alma 9 (no VM; criterion 1 stays formally unmet), `ExternalLB` end-to-end (no load balancer), a 3-CP cluster plus a concurrent 4th worker (5 VMs), real block-device wipe (deferred anyway, L-22), the five-consecutive-nights threshold without calendar time.
5. **Size ≈ 142 pd must + 8 pd should = 150 pd** (§14; plan §12.6 budgeted ≈ 135 on the incomplete draft). Cuttable without breaking the criterion, in order: kind hostsim e2e X1-15 (8), script enrollment X1-4c (4) → 138 pd. Critical path X1-1 → X1-6 → X1-9/X1-13 → X1-10 → XI.5 → X1-17 → X1-18 with 3 C-line engineers, ending at Checkpoint 5/6 (the lab gate needs XI.5's `install.sh`).

---

## 1. Exit criteria mapping and the minimal subset

### 1.1 What each part of the criteria needs

| Criterion text (design 11.4) | Delivered by X1 | Depends on |
|---|---|---|
| 1a "用离线包先装出 hub" | `cluster-lifecycle` chart + bootstrap hook (§8.1–§8.2); release rows (§11) | XI.5 (`install.sh`), X3-W11 (`hub extension install`), P3.8/P2.11 (package, manifest), P1.8 (zot), P0.7 (PKI) |
| 1b "在 3 台 x86_64 主机上建出高可用集群" | enrollment (§7.1–§7.3), provider (§8.4–§8.7), host agent (§9), kube-vip (§9.6), Cilium/CoreDNS (§8.6) | P2.1 (+XK13), P2.5 (+XK15 path prefix), P1.8 (`stage`, `ImportImages`) |
| 1c "并自动注册为成员集群" | `HostCluster` `CNIReady=True`; Role/RoleBinding `matr:cluster-controller:kubeconfig` from `matrctl host prepare-cluster` (§7.6); access-label sync (§7.5) | **P3.3** (MC-14: CAPI watch, conflict annotation, agent push on `CNIReady`, kube-system UID check), P2.5, P1.1 |
| 1d "并完成一次节点扩缩" | claim/reservation/reclaim (§8.5), `Reset` (§9.7), `HostAction` (§8.4) | — |
| 1e "一级系统…都通过" | Gates A–C per OS (§13.4); nightly lab script (§13.4.5) | hack/lab (existing), P4.3 slot or `test/lifecycle/lab` |
| 1f "不满足条件的主机被预检拦下并给出原因" | `internal/hostops/preflight` catalogue (§9.4), hub-side checks (§8.4.4), negative cases (Gate C + unit) | — |
| 8 (members) | pinned import by `StageArtifacts` (§9.7.3), reference discipline (§12), Gate A step A9 | P1.8, SC §14.2 |

### 1.2 In v0.3.0 vs deferred

| Area | v0.3.0 | Deferred (to) | Basis |
|---|---|---|---|
| CRDs installed | `Host`, `HostPool`, `HostAction`, `HostCluster`, `HostMachine`, `HostMachineTemplate`, `HostTask` | `HostClusterTemplate`, `HostRemediation`, `HostRemediationTemplate` CRDs not installed; Go types stay scaffolds; their reconciler is unregistered (v0.6) | design 11.3 C line phase 2 (templates, remediation); RFC 0004 §14, §18 |
| Enrollment | SSH (must), script (should, first cut) | `RecoveryWindow` + `/host/v1/recover`, `Adoption`, re-enroll keeping the host ID (v0.6) | design 11.6 phase-1 #2; RFC 0002 §11.3 (restricted renewal mirrors K-77) |
| Agent operations | `Preflight`, `Remediate`, `StageArtifacts`, `Bootstrap`, `ApplyNodeConfig`, `Reset`, `Retire` | `RestartService`, `RenewCertificates`, `KubeadmUpgrade`, `EtcdSnapshot`, `EtcdRestore`, `CollectDiagnostics`, `UpgradeHostAgent`: the agent answers `Rejected/Unsupported` (v0.6) | design 11.3 C phase 2 |
| Endpoint | `KubeVIPARP`, `ExternalLB` | `KubeVIPBGP` (enum present, CEL rejects) | design 11.6 phase-1 #1 |
| Time | T-01/T-02/T-03 measurement; `spec.time.source: None\|Site` | `Hub` time source | RFC 0004 §6.3 "默认不开启" |
| Bootstrap data | CABPK adapter, `allowCustomCommands=false` only (CEL) | user commands/files, `custom-bootstrap` label | RFC 0004 §5.6 defaults |
| Node config | kube-vip manifest; XK21 registry host entry (Batch 5) | audit policy, direct-mode auth config (`nodeConfig`), node-local proxy (not provided, S-3) | RFC 0004 §15.3 is phase 2 |
| Storage declarations | directory `dataPaths` | devices and volume groups with block wipe (L-22) | keeps unprovable code out of v0.3.0 |
| Lifecycle changes | create, scale (replicas), delete a Machine, delete the cluster | upgrades (`UpgradePlan`), template swaps, `rollout.after`, NodeGate `readinessGates` (L-19) | design 11.3 C phase 2; RFC 0004 §11.3, §12 |
| Remediation | none; a force-removed Machine sends its host to `PendingDecision` | MachineHealthCheck + `HostRemediation` | RFC 0004 §14 |
| Hub restore | epoch recorded and checked; `/host/v1/info` release computed fail-closed (L-27) | `Recovery` fence, `HostAction: ReleaseClaim`, lifecycle diff report | RFC 0002 §12 deferred (MC §8, K-77) |
| Access paths | hub admin kubeconfig + `matrctl host …` | `/apis` whitelist rows of RFC 0004 §21, console wizard, compiled hub RBAC in `matr-capi-*`, reauth on `HostAction` (L-11) | no plan item owns them |
| Hubs | fresh-host `install.sh` hub | `matrctl hub prepare --with-lifecycle` for Helm-installed hubs | RFC 0004 §17.2 second half; G9/K-67 |

### 1.3 Topology

```
            hub host (install.sh, XI.5)                                     member hosts (matr-offline L2)
┌───────────────────────────────────────────────────────────────┐   ┌──────────────────────────────────────────┐
│ zot matr-registry :5000 (P1.8)  ◄──── StageArtifacts (pull) ───┼───┤ matr-hostagent (systemd, root)           │
│ kube-apiserver (hub)                                            │   │  /var/lib/matr-hostagent/{state.json,    │
│ matr-apiserver :30443 ◄─ mTLS host cert ─────────────────────── ┼───┤   journal/,manifest.json,artifacts/,id/} │
│   /host/v1/{bootstrap,enroll,renew,info,time,trust,hub/…}       │   │  containerd 2.3.8, kubelet 1.36.8        │
│   /registration/v1/hostpools/{p}/enrollment-tokens              │   │  kubeadm init/join (CABPK adapter)       │
│ matr-controller-manager                                         │   │  kube-vip v1.3.2 static Pod (VIP)        │
│   hostregistration  lifecycle  cluster/selfbuilt (P3.3)         │   │  Cilium 1.20.5, CoreDNS (provider)       │
│ ns matr-ext-cluster-lifecycle (cluster-lifecycle release)       │   │  matr-agent (pushed by P3.3) ─► :30443   │
│   capi-controller-manager v1.15.0, CABPK v1.15.0, KCP v1.15.0   │   └──────────────────────────────────────────┘
│   matr-host-provider ── connection (1) ─► VIP:6443 ─────────────┼──► member kube-apiserver
│   matr-host-ssh-bootstrap ── SSH :22 (once per host) ───────────┼──► hosts
└───────────────────────────────────────────────────────────────┘
```

---

## 2. Decisions to record (X0.0 supplement; "L-n")

L-1…L-20 come from the draft; L-3, L-13 and L-19 are changed here; L-21…L-29 are new. "Clarification" = H-11 class "纠错与澄清直接改"; the rest are implementation choices or deferrals recorded before code (H-11 "要改先写决定").

| # | Decision | Basis |
|---|---|---|
| L-1 | Cluster API **v1.15.0** (core, CABPK, KCP; published 2026-12-08; management 1.34–1.37, workload 1.32–1.37) is the baseline; re-pick the latest v1.15.x at the freeze (G-2). Go code imports only the module `sigs.k8s.io/cluster-api/api` v1.15.0 (packages `core/v1beta2`, `bootstrap/kubeadm/v1beta2`, `controlplane/kubeadm/v1beta2`), never the root module | design 7.5; plan §11 risk 4 (dependency growth) |
| L-2 | **No cert-manager.** Upstream `Certificate`/`Issuer` objects and `cert-manager.io/inject-ca-from` annotations are dropped by the generator. X1's bootstrap hook issues the three webhook serving certificates (1 year) from `matr-pki-server/matr-ca-server` and sets `caBundle` (platform root) on the webhook configurations and CRD conversion stanzas. Renewal = rerunning `matrctl hub extension install` (renews when < 30 days remain); the self-check warns at < 30 days | plan §10 (cert-manager → v0.6); K-48; RFC 0004 §17.2 step 7 replaced by install.sh (R-3) |
| L-3 | (changed by XK4, XD-2) `cluster-lifecycle` is a release-manifest row `{side: hub, bootstrap: true, podSecurity: restricted}`, installed only by X3-W11's engine. Upstream namespaces `capi-system`, `capi-kubeadm-bootstrap-system`, `capi-kubeadm-control-plane-system` are rewritten to `matr-ext-cluster-lifecycle`; the generator fails on any (kind, namespace, name) collision after the rewrite. **No `matrctl hub lifecycle install` wrapper**: the registered hook does the certificate work, so plan §12.3 lane C's `hub_lifecycle.go` is dropped | RFC 0004 §17.2 step 7; RFC 0003 §12.3; plan §12.2.1 |
| L-4 | **Clarification.** RFC 0004 §5.6 "`imageRepository` 必须等于 hub 仓库里平台制品的路径" reads as "equals the canonical repository the signed manifest records for the system images" (`registry.k8s.io`). Member system images are imported pinned under canonical names like the hub's (SC §14.1–14.2). Members get no containerd mirror for system images; XK21 adds a registry host entry for component images only (Batch 5) | K-51, K-100; SC §14.2 |
| L-5 | Member Cilium is **pre-rendered at release build** from the same `chart/cilium` 1.20.5 the hub uses, with the S1 values (`kubeProxyReplacement: true`, `routingMode: tunnel`, `tunnelProtocol: vxlan`, plus sentinels `__MATR_K8S_SERVICE_HOST__`, `64999`, `__MATR_POD_CIDR__` for `k8sServiceHost`, `k8sServicePort`, `ipam.operator.clusterPoolIPv4PodCIDRList`), the image keys of SC §14.2 (`useDigest: false`, `pullPolicy: IfNotPresent`) and `hubble.enabled: false`. It ships gzip-compressed inside the `cluster-lifecycle` chart. The provider replaces the sentinels structurally (§8.6.2) and applies it by server-side apply. It is not a Helm release on members. Hubble is off because chart-generated Hubble TLS material would be baked once and shared by every cluster | RFC 0004 §10 adapter table "安装方式随实现写定", "Hubble…随实现写定"; H-6 keeps `write-cni-conf-when-ready` and the `agent-not-ready` taint at chart defaults |
| L-6 | Tuple: etcd **`3.6.17-0`** for members (KCP `etcd.local.imageTag`) and the hub (RFC 0004 §8.2 A requires ≥ 3.6.11; the alpha hub runs kubeadm's default 3.6.8-0); **kube-vip v1.3.2** (Apache-2.0; skips v1.3.0 per §8.1); Kubernetes v1.36.8, containerd 2.3.8, Cilium 1.20.5 unchanged (R-6). New tuple keys `clusterAPI`, `kubeVIP` (SC §5.1 reserves them) | RFC 0004 §8.1, §8.2; G-2 |
| L-7 | Host enrollment token **`mht1.<pool>.<id10>.<secret43>`** joins the K-3 prefix registry. Hash Secret `matr-registration/ht-<id10>`, type `matrspace.com/host-enrollment-token`, labels `registration.matrspace.com/kind: host`, `hosts.matrspace.com/mode: ssh\|script`, `hosts.matrspace.com/pool: <pool>`, `hosts.matrspace.com/host: <Host name>` (SSH only); data `secretHash`, `expiresAt`, `issuedBy`, `issuedAt`. Effective expiry of an SSH token = min(`expiresAt`, `creationTimestamp` + 15 min), enforced by the controller because a VAP cannot read the clock | RFC 0002 §11.2 "形态与 join token 相同"; K-3 |
| L-8 | System-extension exception **#8**: `matr-host-ssh-bootstrap` may CREATE host token Secrets in `matr-registration` (VAP: type, `ht-` prefix, `mode: ssh` label, bound host label). Exceptions touching protected namespaces (#4, #5, #8, and GET of the public `matr-platform/{matr-pki-public,matr-release}` ConfigMaps) are rendered by the **kernel** chart (`lifecycle-exceptions.yaml`), not by the extension chart | RFC 0004 §17.7 ("本文已经知道的部分"); RFC 0002 §11.2 |
| L-9 | **Clarification.** kube-vip on *joining* control planes is written right **after** `kubeadm join` succeeds (RFC 0004 §9.3 step 3 says before). Before join `/etc/kubernetes/admin.conf` does not exist and an untyped `hostPath` would create a directory there; validation 1 used the after-join order | spike/01 `manifests/files/v01-post-kubeadm.sh`; validation 01 §5.1 |
| L-10 | Deferrals of §1.2 | design 11.3/11.6; K-77 |
| L-11 | Lifecycle objects are written by platform admins with the **hub admin kubeconfig** (`matrctl host …` or `kubectl`). Deferred: `/apis` rows of RFC 0004 §21, console wizard, compiled hub RBAC in `matr-capi-*`, reauth on `HostAction` | no plan item owns them; criterion 1 names no UI; RFC 0004 §4.1 already uses the admin kubeconfig for `matr-capi-*` |
| L-12 | Re-enrollment = `HostAction: ConfirmRetire` (agent destroys its key and uninstalls) + delete the Retired `Host` + fresh enrollment with a new host ID | RFC 0004 §4.3 "Retired → 重新入网", §4.4; RFC 0002 §11.3 same-ID path deferred |
| L-13 | (revised) The gateway resolves a host certificate through a field index on `Host.spec.hostID` (it gets `hosts` get/list/watch). It never reads Secrets or ServiceAccounts in `matr-hosts` | least privilege (RFC 0001 §4.1); RFC 0002 §5.3 M1 |
| L-14 | Preflight split: host-local checks in `internal/hostops/preflight`; platform-wide or cluster-wide checks hub-side in the provider (I-01…I-05 uniqueness, N-05 uniqueness, N-08, N-10, T-02), merged into `Host.status.hubPreflight` | RFC 0004 §6.2 (I-* "全平台唯一"); a host cannot see other hosts |
| L-15 | D-01 is evaluated **per filesystem**: required free space = sum of the floors of the directories on that filesystem (CP with one root fs: 50 + 20 + 20 + 10 = 100 GiB; worker 80 GiB). Lab host VMs use `--disk 128` | RFC 0004 §6.2 D-01 is silent on co-located directories |
| L-16 | S-01 platform-own requirements (T-2): `iptables` (any backend; `CILIUM_` chain removal, §9.7.6) and `ip`/`tc` from iproute2. Remediable from the osrepo package | RFC 0004 §6.2 S-01, §11.2; T-2 |
| L-17 | SELinux `enforcing` and an active firewalld are accepted (C-02, C-03) but were not exercised by V1/S1. Pre-decided fallback if Gate A on Rocky 9 fails because of them: admin-authorizable fixes `C-02:permissive` and `C-03:disable`, never default | RFC 0004 §6.2; spike/01 `host/prep.sh` |
| L-18 | Test-only build tag **`matrhostsim`** (only if X1-15 is kept) lets `matr-hostagent` run in a privileged systemd container: kernel-module, swap, disk and `/proc` checks become `Warn`, kubeadm gets `--ignore-preflight-errors=SystemVerification,Swap`. P0.1's `hack/verify-binaries` symbol check keeps it out of release builds | plan P0.1 pattern for `matrtesttime` |
| L-19 | (extended) After creation only `spec.replicas` (and `metadata`) of `KubeadmControlPlane` and `MachineDeployment` may change; `spec.version`, `spec.kubeadmConfigSpec`, infrastructure/bootstrap template refs and `spec.rollout.after` are immutable (VAP; the three CAPI controller identities are exempt). Without rollouts there is nothing for `matrspace.com/NodeGate` to gate, so `readinessGates` are not used in v0.3.0 | RFC 0004 §12.2 rule 6 (strictest form); design 11.3 C phase 2 |
| L-20 | Kernel controller `internal/controllers/lifecycle` syncs `access.lifecycle.matrspace.com/*` labels from the platform `Cluster` to the CAPI `Cluster` and namespace `matr-capi-<c>`, and deletes `matr-capi-<c>` after the CAPI Cluster is gone | RFC 0004 §4.1, §4.6 delete step 5; P3.3 does neither |
| L-21 | **Clarification (host ID).** The P0.5a CEL rule requires `spec.subject.hostID` on a Host Enrollment, and the subject is immutable. The gateway therefore writes a fresh UUIDv4 there when it creates an Initial host Enrollment (retries with the same request ID return the same object, hence the same ID). It becomes the host's ID only when `hostregistration` approves and issues; this is RFC 0002 §11.2 step 6 "批准时分配" in effect | P0.5a on `main`; RFC 0002 §11.2 |
| L-22 | `Host.spec.storage.dataPaths[]` accepts directories only in v0.3.0; device and volume-group declarations with block wipe (RFC 0004 §11.2) are deferred to v0.6 (CEL rejects `device`) | the wipe cannot be proven in the lab (`hack/lab` cannot attach a second disk) |
| L-23 | Host read access to platform artifacts: a kernel Role/RoleBinding in `matr-platform` grants group `system:serviceaccounts:matr-hosts` `get` on Secret `matr-registry-reader` and ConfigMaps `matr-release`, `matr-pki-public` (`resourceNames`). The gateway's host whitelist allows exactly those three GETs | SC §12.5 leaves host credential delivery to this spec; the reader credential only reads signed public artifacts |
| L-24 | **Hub name resolution without DNS.** The agent config has `hub.url` (TLS name) and optional `hub.dialAddress` (`ip:port`), so a host reaches the hub without `/etc/hosts`. Member Pods (`matr-agent`) resolve hub names through a provider-managed CoreDNS `hosts` block from `HostCluster.spec.dns.hosts`; with `spec.dns.upstreams` empty CoreDNS gets no `forward` (it crashes offline with "no nameservers found", as the alpha's `fix_offline_dns` shows) | RFC 0004 §6.4; `hack/release/bundle/install.sh` `fix_offline_dns` |
| L-25 | kubeadm offline settings: `nodeRegistration.imagePullPolicy: Never` (the deterministic completion fills an empty value; any other value is rejected); `--ignore-preflight-errors=FileExisting-conntrack,FileExisting-socat,FileExisting-ethtool,FileExisting-tc,FileExisting-ebtables,FileExisting-iptables` (same list as the alpha hub); `initConfiguration.skipPhases` contains `addon/kube-proxy` and KCP carries annotation `controlplane.cluster.x-k8s.io/skip-kube-proxy` (VAP-required) | RFC 0004 §8.1, App. A #8, #27; alpha `install.sh` `kubeadm_init` |
| L-26 | **Digest references.** `ImportImages` names every image twice, `<repo>:<tag>` and `<repo>@<platform digest>`, both pinned. A Pod that references `name@digest` (`matr-agent` from P3.3 `--agent-image`) must hit the CRI image cache offline. Whether containerd 2.3.8's CRI resolves a digest reference to an image imported by tag only is **unverified**; the kind test `TestImportedDigestRefResolves` (§13.3 K0) decides. If it resolves anyway, the second name is harmless | K-51; SC §14.2 |
| L-27 | No hub restore in v0.3.0: `/host/v1/info.release` = `{epoch: HubEpoch/current, released: true}` unless any `Recovery` object exists, in which case `released: false` (fail closed). The agent implements the full epoch rule of RFC 0004 §5.5 regardless | K-77 (recovery family deferred); `Recovery.spec` is empty on `main` |
| L-28 | `StageArtifacts` installs the node runtime (containerd, runc, CNI plugins, crictl, kubeadm/kubelet/kubectl, units, containerd config), because a pinned import needs a running containerd. `Reset(Reclaim)` removes images and staged artifacts (RFC 0004 §11.2), so a reclaimed host is staged again before its next claim | RFC 0004 §5.5, §7.3, §11.2 |
| L-29 | Pre-staging: the provider keeps `Available` hosts preflighted (result age ≤ `--preflight-max-age`, default 1 h) and staged for the release's default Kubernetes version. A claim-time `Preflight` adds the peer probe (a joining CP probes running CPs on 2379, 2380, 6443) and the VIP ARP probe (first CP) | RFC 0004 §6.2 N-07, N-09 ("认领后、引导前"), §4.4 rule 2 |

---

## 3. Plan contracts reused, amendment requests, lane-window amendments

### 3.1 Reused packages and contracts (no parallel implementations)

| Need | Reused from | How X1 uses it |
|---|---|---|
| Host intermediate CA, `HostTemplate(hostID, validity)`, `SignLeaf`, `SPKIFingerprint`, `VerifyMachineChain(…, "host")`, trust bundle | P0.7 `internal/pki` (MC-02: host intermediate, URI SAN `matr:host:<id>`, EKU ClientAuth, 30 d) | `hostregistration` issues; the gateway verifies; the agent pins the ingress anchor |
| mTLS listener, `ClientCAs` = agent + host intermediates, `GetConfigForClient`, `ConnContext`, connection tracking | P2.1 `internal/gateway/server.go`, `internal/gateway/machine/*` with the XK13 hooks | `/host/v1/*` is `machine.Options.Host`; the host `Authenticator` is X1's |
| `tokens.Source` with `Bound{Kind: Secret}` (M1) | P2.1 `internal/tokens` | 600 s tokens for `matr-hosts/host-<id>`, bound to Secret `host-<id>-identity` |
| `selfsar.Check`, `authn.Chain{PAT, Session}` | P2.8 (K-16, K-17) | `/registration/v1/hostpools/{p}/enrollment-tokens` |
| Enrollment wire format (request ID, signed poll `Matr-Enroll-Time`/`Matr-Enroll-Signature`, renewal proof `"matr-renew\n"…`), `hubclock`, `hubclient` | MC-05/MC-06; P2.5 `internal/agent/{enroll,hubclock,hubclient}` with `PathPrefix`/`Kind` (XK15 amendment) | the host agent enrolls, renews, measures time and talks to `/host/v1/hub/` with the same code |
| Token wire format, constant-time compare, consume-once with `resourceVersion` precondition | P1.1 `internal/registration/token`, `registration.ValidateCSR`, `registration.VerifyRenewalProof` | new file `token/host.go` (`mht1.`) |
| `HubEpoch/current` | P0.5a type, P1.1 singleton | `HostTask.spec.epoch`, `HostAction.spec.epoch`, `/host/v1/info` |
| Release manifest `LoadVerified`, `CheckDowngrade`, embedded roots | P0.8 `internal/supplychain/{oci,trust,sigverify}`, P1.8 `internal/supplychain/manifest` | agent and SSH bootstrapper verify before using any artifact (RFC 0004 §7.3) |
| `stage.ExtractFiles`, `stage.StageImages`, `stage.ExtractOSRepo`, `hostops.ImportImages(Pin)` | P1.8 | `StageArtifacts`, `Remediate` (osrepo), SSH bootstrap (agent binary) |
| Helm 4 engine `internal/delivery/helmx`, `internal/delivery/bootstrap.Register/Install`, `matrctl hub extension install` | X3-W3, X3-W11 (plan §12.2.1) | `cluster-lifecycle` install; X1 registers one pre-hook |
| Release-manifest row with `bootstrap` | X3-W4 (plan §12.2.2) | row `cluster-lifecycle` |
| System-image audit | P1.8 `test/e2e/systemimages`; SC §14.3 | Gate A criterion-8 audit on members; the audit rule for `matr-ext-cluster-lifecycle` is amended (§11.2) |
| CNIReady contract, `<name>-kubeconfig`, Role/RB `matr:cluster-controller:kubeconfig`, `registration-conflict` annotation, label `cluster.matrspace.com/id` | P3.3 (MC-14 steps 1–6) | X1 provides the condition and the Role/RoleBinding; P3.3 registers |
| `install.sh` | XI.5 (plan §12.3 Batch 5) | runs `hub extension install` for bootstrap rows; X1 lists its requirements (§11.3) |

### 3.2 Amendment requests to plan items

| To | Request | pd | Fallback if not taken |
|---|---|---|---|
| P0.2 (in flight) | stub `wire_host.go` | — | X0.1 (plan XK12; the P0.2 branch has no such stub) |
| P0.5a (merged) | `EnrollmentFacts.Host *HostEnrollmentFacts`, `EnrollmentStatus.HostName` | — | X1-1 in Batch 1 (plan lane A already lists `enrollment_types.go`) |
| P1.1 | `EnrollmentReconciler` skips `spec.subject.kind == Host` (predicate); export `ValidateCSR(csrPEM, pubPEM, wantURISAN string) error` and `VerifyRenewalProof(pubPEM string, csrDER []byte, name, proofB64 string) error`; Role `matr:controller-manager:pki` keeps `matr-ca-host` in `resourceNames`; `token/doc.go` lists `mht1.`; its Enrollment-`decision` VAP (console channel + reauth) matches only namespaces `matr-cluster-*`, host Enrollments in `matr-hosts` are governed by X1's H5 | 0.5 | X1-4a adds the predicate in P1.1's `setup.go` (one line, Batch 2, no owner) and copies the two helpers (~80 lines, TODO to dedupe) |
| P1.8 | L-26 (second image name per image, both pinned; post-check `crictl inspecti <repo>@<digest>`); osrepo variants include the lab images' minors (`rocky9.8`, `ubuntu24.04`, `debian13`) | 0.5 | X1-3b edits `internal/hostops/images.go` in Batch 2 (P1.8 finished) |
| P2.1 | XK13: `machine.IdentityFrom(ctx)` with `Kind ∈ {agent, host}`; `Options.Host http.Handler` for `/host/v1/*`; one `Authenticator` per kind; `ConnTracker.CloseIdentity(kind, id)`; `registration.Handlers.HostPools http.Handler` | (plan: 1.5) | X1-4b re-implements the 40-line chain check over `pki.VerifyMachineChain` in its own package |
| P2.5 | XK15: `enroll.Options{PathPrefix, Kind}`; `hubclock`/`hubclient` take `PathPrefix`; `hubclient` takes a caller-supplied static RESTMapper | (plan: 1.5) | X1-3b forks the three clients under `internal/hostagent/hub` (~300 lines) |
| P2.11 | base package carries plain `bin/matr-hostagent` in the root-signed inner `SHA256SUMS`; file layers get `com.matrspace.file.sha256=<hex of uncompressed file>`; artifact kind `host-agent` (repo `host/agent`, SC §4.1) built from `bin/matr-hostagent` | 1 | X1-10 adds them in Batch 4 (`hack/tools/release/**` has no Batch-4 owner) |
| P3.3 | none beyond MC-14 (it reads `HostCluster` `CNIReady` via unstructured; the Role name is fixed in §7.6) | 0 | — |
| P3.8 | `versions.env`: `ETCD_IMAGE_TAG=3.6.17-0`; new keys `CLUSTER_API_VERSION=v1.15.0`, `KUBE_VIP_VERSION=v1.3.2`; matching `images.lock` rows | 0.3 | X1-10 in Batch 4 (P3.8 finished; append rule §12.2.5, except the one etcd value change, which X1-10 makes) |
| P3.C | kernel chart rows of §10.5 (values, flags) | 0.5 | XC.5 (Batch 5) |
| X3-W11 | (a) the extension pre-hook runs **after** `EnsureNamespace` and before `ApplyCRDs` (X2's backend-credential hook needs the same order); (b) `Hook` gets the admin `*rest.Config` (or a `client.Client` able to read `matr-pki-server`); (c) `Inputs.CRDs` is mutable by the hook | 0 | X1's hook calls `helmx.EnsureNamespace` itself (idempotent, same field manager) |
| X3-W4 | the `cluster-lifecycle` row validates with `side: hub`, `bootstrap: true`, role `hub-extension:cluster-lifecycle` | 0 | — |
| XI.5 | §11.3 (install steps, `lifecycle.enabled`, `install.env` keys, smoke rows) | (plan) | — |
| P4.3 | exclude `test/lifecycle/**` from nothing (it is outside `test/e2e/**`); a lab slot for X1-17 | 0 | X1 runs its nightly script from the lab server (§13.4.5) |

### 3.3 Amendments to the X1 lanes of plan §12.3 (XD-8)

| # | Change | Why | Collision check |
|---|---|---|---|
| AM-1 | Batch 1 also carries `internal/hostagent/{config,state,journal,inventory}/*`, `internal/hostops/{kubeadm,kubevip,cni,cleanup}/*` | no plan dependency; shortens the critical path | new directories; `internal/hostops/{images.go,registry/*}` stay with P1.8 |
| AM-2 | Lane C drops `cmd/matrctl/{cluster_selfbuilt,hub_lifecycle}.go`; X1 implements the P0.2 placeholder `cmd/matrctl/host.go` (sole owner from Batch 3) plus `cmd/matrctl/host_*.go` and `cmd/matrctl/bootstrap_lifecycle.go` (blank import of the hook package) | `cluster.go` has no sub-registration hook and X3-W7 edits it in Batch 3; L-3 drops the wrapper | `host.go` has no other owner after Batch 0 |
| AM-3 | Kernel chart gets `templates/lifecycle-hosts.yaml` in addition to `templates/lifecycle-exceptions.yaml` | separates kernel identities' host-plane RBAC from extension exceptions | new files (K-58) |
| AM-4 | `internal/controllers/all/all.go`: X1-4a appends one import line (Batch 2), X1-11 one line (Batch 3) | P0.2's registration pattern | merge rule: append-only import lines |
| AM-5 | `test/lifecycle/**` (envtest, kind, lab) owned by X1 in every batch | outside P4.3's `test/e2e/**` | — |
| AM-6 | `mk/lifecycle.mk`, `hack/release/lifecycle/**` (generator inputs), `charts/cluster-lifecycle/**` in Batch 2 (lane B) | the chart generator moves from Batch 4 to Batch 2; lane D only adds release rows | new files |

---

## 4. Upstream components

### 4.1 Shipped components

| Component | Version | License | Delivery | Manifest role |
|---|---|---|---|---|
| Cluster API core controller | v1.15.0 | Apache-2.0 | image `registry.k8s.io/cluster-api/cluster-api-controller:v1.15.0`; `core-components.yaml` (13 CRDs, all with conversion webhooks; Service `capi-webhook-service`; Secret `capi-webhook-service-cert`; SA `capi-manager`; ClusterRoles `capi-manager-role`, `capi-aggregated-manager-role`) | `hub-extension:cluster-lifecycle` |
| CABPK | v1.15.0 | Apache-2.0 | image `registry.k8s.io/cluster-api/kubeadm-bootstrap-controller:v1.15.0`; `bootstrap-components.yaml` (2 CRDs; `--bootstrap-token-ttl=15m`) | same |
| KCP | v1.15.0 | Apache-2.0 | image `registry.k8s.io/cluster-api/kubeadm-control-plane-controller:v1.15.0`; `control-plane-components.yaml` (2 CRDs) | same |
| Go module `sigs.k8s.io/cluster-api/api` | v1.15.0 (tag `api/v1.15.0`) | Apache-2.0 | compiled into `matr-host-provider` and `matrctl` | — |
| `golang.org/x/crypto/ssh` | the `x/crypto` version already in `go.sum` (SC bcrypt) | BSD-3-Clause | `matr-host-provider` (SSH bootstrap) | — |
| kube-vip | v1.3.2 (2026-11-20) | Apache-2.0 | image `ghcr.io/kube-vip/kube-vip:v1.3.2`, platform digest pinned by `fetch-upstream.sh --update` | `member-system` |
| etcd image | `registry.k8s.io/etcd:3.6.17-0` | Apache-2.0 | image (replaces `3.6.8-0`) | `hub-system`, `member-system` |
| Cilium chart and images | 1.20.5 (R-6, existing) | Apache-2.0 (+ GPL-2.0/BSD-2 BPF, R-8) | `chart/cilium` rendered at build (L-5); images existing | `member-system` (+ `hub-system`) |
| Kubernetes, containerd, runc, CNI plugins, crictl, CoreDNS, pause | existing tuple (v1.36.8, 2.3.8, v1.4.4, v1.10.0, v1.36.0, v1.14.2, 3.10.2) | existing R-8 notices | `host-binaries/v1.36.8`, images | `member-system` (+ hub) |
| `matr-host-provider` image | platform version | Apache-2.0 | `registry.matrspace.invalid/matrspace/matr-host-provider` (same `hack/images/Dockerfile`, binary arg) | `hub-extension:cluster-lifecycle` |
| `matr-hostagent` binary | platform version | Apache-2.0 | artifact `host-agent/<v>-amd64` + plain `bin/matr-hostagent` | kind `host-agent` |
| Helm | v4.3.3 (existing) | Apache-2.0 | SDK through X3 `helmx` at install; Helm SDK `engine` at release build for the Cilium render (§11.1) | — |

Not shipped: cert-manager (L-2); `clusterctl` (manifests are transformed directly); CAPD and test providers; k0smotron (RFC 0004 §3).

R-8: X1-10 regenerates `licenses/` (`notices.py`) with the upstream LICENSE/NOTICE of cluster-api v1.15.0 and kube-vip v1.3.2; Go module notices for `matr-host-provider` and `matr-hostagent` regenerate automatically.

### 4.2 CAPI feature gates (chart values `capi.featureGates`; the generator replaces the `${VAR:=default}` tokens with chart template expressions)

| Upstream variable | v0.3.0 value | Why |
|---|---|---|
| `EXP_MACHINE_POOL` (upstream default `true`) | `false` | `machinepools` unused (RFC 0004 §21) |
| `CLUSTER_TOPOLOGY` (upstream `true`), `EXP_CLUSTER_TOPOLOGY_WORKER_VERSION_PINNING`, `EXP_CLUSTERCLASS_INLINE_TEMPLATES` | `false` | ClusterClass is phase 2 (RFC 0004 §18) |
| `EXP_RUNTIME_SDK`, `EXP_IN_PLACE_UPDATES` | `false` | RFC 0004 §12.5 default off |
| `EXP_MACHINE_SET_PREFLIGHT_CHECKS` | `true` | RFC 0004 §11.1 step 3 relies on `ControlPlaneIsStable`, `KubeadmVersionSkew` |
| `EXP_MACHINE_TAINT_PROPAGATION`, `EXP_PRIORITY_QUEUE`, `EXP_RECONCILER_RATE_LIMITING` | `true` (upstream) | no reason to deviate; Machine `spec.taints` unused (RFC 0004 §11.4) |
| `EXP_KUBEADM_BOOTSTRAP_FORMAT_IGNITION` | `false` | the adapter rejects ignition (RFC 0004 §5.6 rule 1) |
| `CAPI_DIAGNOSTICS_ADDRESS`, `CAPI_INSECURE_DIAGNOSTICS` | `:8443`, `false` | upstream |
| `KUBEADM_BOOTSTRAP_TOKEN_TTL` | `15m` | upstream |

The generator refuses any `${…}` token not in this table, so a v1.15.x bump that adds a variable fails the build until the table is updated.

### 4.3 Facts used (re-read 2026-12-11 from the saved assets; anything not re-read is marked "unverified" where used)

| # | Fact | Source |
|---|---|---|
| F-1 | cluster-api `v1.15.0` published 2026-12-08T15:53Z; "Management Cluster: v1.34.x -> v1.37.x; Workload Cluster: v1.32.x -> v1.37.x"; v1beta1 "on track to be unserved in CAPI v1.16" | cluster-api `v1.15.0` release (GitHub releases API) |
| F-2 | Each of the three component YAMLs has exactly one `Certificate` + self-signed `Issuer`, a Service `<prefix>-webhook-service`, a Secret name `<prefix>-webhook-service-cert`; every CRD has a conversion stanza; the variables and images are those of §4.1–§4.2 | the v1.15.0 release assets `*-components.yaml` (core, kubeadm bootstrap, kubeadm control plane) |
| F-3 | module `sigs.k8s.io/cluster-api/api` (tag `api/v1.15.0`) requires k8s.io/* v0.37.3; the repo has v0.37.2 (patch bump) | draft F-3; root `go.mod` of v1.15.0 shows `replace sigs.k8s.io/cluster-api/api => ./api` |
| F-4 | `registry.k8s.io/etcd` has `3.6.11-0` … `3.6.17-0` | draft F-4 (registry tag list, 2026-12-10) |
| F-5 | kube-vip v1.3.2 published 2026-11-20; v1.3.1 2026-10-19; v1.3.0 2026-10-16; Apache-2.0 | `kube-vip/kube-vip` GitHub releases API |
| F-6 | KCP's validating webhook rejects an even `replicas` with stacked etcd, so control-plane scale-in from 3 goes to 1 (validation 01 §5.1 also ran 3 → 1 → 3) | CAPI KCP webhook behaviour as recalled; **unverified for v1.15.0**, the envtest in §13.2 asserts it |
| F-7 | the alpha offline hub runs kubeadm with `imagePullPolicy: Never`, `skipPhases: [addon/kube-proxy]`, the ignore list of L-25, and removes CoreDNS `forward` offline | `hack/release/bundle/install.sh` (`kubeadm_init`, `fix_offline_dns`) |
| F-8 | validation 01: scale-back on Rocky 9 took 1053 s because the released host still carried the VIP; cleanup must delete VIP addresses | validation 01 §5.1, §5.5 |

---

## 5. End-to-end flows

### 5.1 Enrollment (SSH; script differs only in steps 1–3)

1. Admin: `matrctl host ssh-credential <host> --key-file K [--enrollment-only]` writes Secret `matr-host-bootstrap/<host>-ssh`; then creates `Host{spec.bootstrap.method: SSH, ssh{address, port, user, hostKeyFingerprints, credentialsSecretRef}, pool, hostname}` (RFC 0004 §5.4 step 1).
2. `matr-host-ssh-bootstrap` (§8.7): SSH with host-key pinning → upload the verified agent binary → `matr-hostagent preflight --profile Install -o json` (read-only; written to `Host.status.preflight`) → no `Reject` → creates token Secret `ht-<id10>` (mode ssh, 15 min) → `matr-hostagent install` with the token on stdin.
   Script: admin `matrctl host enroll-command --pool P [--hostname H]` → the gateway endpoint issues `mht1.` (mode script, default 2 h, max 24 h) → admin copies `bin/matr-hostagent` from the package to the host and runs the printed one-liner.
3. Agent: key + request ID written first (RFC 0002 §11.2 step 1) → `GET /host/v1/bootstrap` (pinned SPKI) → `POST /host/v1/enroll`.
4. Gateway: creates `Enrollment` in `matr-hosts` (`subject{kind: Host, hostID: <new UUIDv4>}`, L-21; `reported.host` with `pool` from the token).
5. `hostregistration`: token verify/consume; approval (SSH: reported SSH fingerprint ∈ bound Host's `hostKeyFingerprints` → automatic; script: pool `approval`); uniqueness checks (I-01, I-02, I-03, I-05, N-05 name); creates identity objects; issues the 30-day host certificate.
6. Provider: links the Issued Enrollment to the `Host` (SSH: the bound Host; script: creates it) and writes `spec.hostID`, `spec.identity`; creates `HostTask` (same name, `matr-hosts`).
7. SSH bootstrapper: once the agent's Lease is renewed, deletes the credential Secret (and the authorized key when `--enrollment-only`), records it in `Host.status.ssh`.
8. Provider keeps the host ready (L-29): `Preflight(Install)` → `Remediate` (fixes ∩ `spec.preflight.allowedFixes`) → `Preflight` → `StageArtifacts`. `Host` reaches `Available` with `PreflightPassed=True`.
9. Admin: `matrctl host approve-control-plane <host>` prints the identity facts next to the enrollment source address, asks for confirmation, writes `spec.roles.controlPlane{enabled: true, identityDigest}` (RFC 0004 §5.3).

### 5.2 Cluster creation

1. `matrctl host prepare-cluster <c>`: refuses if a platform `Cluster <c>` or `matr-cluster-<c>` or `matr-capi-<c>` exists; creates namespace `matr-capi-<c>` (label `lifecycle.matrspace.com/managed: "true"`), Role + RoleBinding `matr:cluster-controller:kubeconfig` (`resourceNames: [<c>-kubeconfig]`, subject `matr-platform/matr-controller-manager`) (RFC 0004 §4.6 step 1; MC-14 step 6).
2. `matrctl host cluster-template <c> … | kubectl apply -f -` creates `Cluster`, `HostCluster`, `KubeadmControlPlane`, `MachineDeployment` (replicas may be 0), two `HostMachineTemplate`s, one `KubeadmConfigTemplate` (§7.6.3).
3. P3.3 registers the platform `Cluster` (`type: SelfBuilt`), labels the CAPI Cluster `cluster.matrspace.com/id`.
4. Admin: `kubectl label cluster.cluster.matrspace.com <c> access.lifecycle.matrspace.com/pool-<pool>=allowed`; `lifecycle` controller copies it to the CAPI Cluster and the namespace (L-20).
5. Provider `HostCluster`: creation checks (§8.6.1) → `status.initialization.provisioned=true`. CAPI copies the endpoint; KCP creates the first CP Machine.
6. Provider `HostMachine`: claim (rules §8.5.1) → claim-time `Preflight` with VIP probe → `StageArtifacts` if the host is not staged for `Machine.spec.version` → bootstrap grant + `Bootstrap` (kubeadm init, kube-vip) → `providerID`, `provisioned`.
7. Provider `HostCluster`: endpoint probe from the hub with the cluster CA → `EndpointReachable=True` → apply Cilium + Corefile over connection (1) → `CNIReady=True`.
8. P3.3 pushes `matr-agent` (image already imported pinned) → registration → `Connected`.
9. KCP scales to 3: each further CP `HostMachine` claims a host with a valid CP qualification (claim-time `Preflight` with peer probe) → `Bootstrap` (kubeadm join, kube-vip after join).

### 5.3 Scale-in / scale-out / reentry / delete

- **Scale-in** (`kubectl scale kcp/<c>-cp --replicas=1`, or an MD): CAPI picks a Machine; for a CP Machine in `KubeVIPARP` the provider's pre-drain hook first hands the VIP over (§8.6.4); KCP's pre-terminate hook removes the etcd member; CAPI deletes `HostMachine` → finalizer → `Reset(Reentry)` → host `Reserved` for that node pool (UID). After the pool has its desired replicas and no rollout for `--reservation-release-after` (30 min), or on `HostAction: ReleaseReservation`, the host goes `PendingReclaim`; with `reclaimPolicy: ConfirmWipe` it waits for `HostAction: ConfirmReclaim` → `Reset(Reclaim)` → `Available` → re-staged (L-28).
- **Scale-out**: new Machine → `HostMachine` claims a host reserved for that node pool if any (rule 1), else an `Available` one.
- **Same-host reentry** (`kubectl delete machine <m>` on a CP or worker): as scale-in, then the pool's replacement Machine claims the reserved host; node name and providerID are unchanged (RFC 0004 §11.3 invariant 1).
- **Delete the cluster** (`kubectl delete cluster.cluster.x-k8s.io <c> -n matr-capi-<c>`): P3.3/MC-04 deletes the platform Cluster; CAPI deletes Machines without draining; every host is `Reset(Reentry)` and reserved; pools are gone, so after 30 min the hosts are `PendingReclaim`; `lifecycle` deletes `matr-capi-<c>` when the CAPI Cluster is gone (RFC 0004 §4.6 table).

---

## 6. API (`providers/host/api/v1alpha1`, group `infrastructure.cluster.x-k8s.io`, version `v1alpha1`; work item X1-1)

All CRDs carry the contract label `cluster.x-k8s.io/v1beta2: v1alpha1` (RFC 0004 §4.1, §4.2; already on the scaffold). Common types:

```go
type EpochRef struct { Sequence int64 `json:"sequence"`; ID string `json:"id"` }        // = opsv1alpha1.EpochRef shape (HubEpoch)
type ObjectRef struct { Namespace, Name string; UID types.UID }                        // json: namespace,omitempty / name / uid
type ClusterRef struct { ID string `json:"id"`; UID types.UID `json:"uid"` }           // ID = platform clusterID; UID = CAPI Cluster uid (RFC 0004 §4.3 note)
type NodePoolRef struct { Kind string /* KubeadmControlPlane|MachineDeployment */; Name string; UID types.UID }
```

### 6.1 `Host` (cluster-scoped; short name `hst`; RFC 0004 §4.3, App. B.1)

```go
type HostSpec struct {
    // provider-written (VAP §10.4 P1: only system:serviceaccount:matr-ext-cluster-lifecycle:matr-host-provider)
    HostID      string          `json:"hostID,omitempty"`      // UUIDv4; CEL: immutable once set
    Identity    *HostIdentity   `json:"identity,omitempty"`    // written once from the Enrollment; cleared only by re-enrollment
    Claim       *HostClaim      `json:"claim,omitempty"`
    Reservation *HostReservation `json:"reservation,omitempty"`
    Reclaim     *HostReclaim    `json:"reclaim,omitempty"`
    LastCluster *ClusterRef     `json:"lastCluster,omitempty"`
    // admin-written
    Hostname string `json:"hostname"`                         // DNS-1123 label ≤63, lowercase; = node name; CEL immutable after hostID is set
    Pool     string `json:"pool"`                             // VAP: immutable while claim/reservation/reclaim set
    Roles    HostRoles `json:"roles,omitempty"`               // {controlPlane: {enabled bool; identityDigest string}}
    Network  *HostNetwork `json:"network,omitempty"`          // {nodeIP string (IPv4); interface string}
    Storage  *HostStorage `json:"storage,omitempty"`          // {dataPaths []DataPath{path string; class: LocalVolume|Containerd|Kubelet|Etcd}}; ≤16; CEL rejects device (L-22)
    NodeAttributes *NodeAttributes `json:"nodeAttributes,omitempty"` // {labels map[string]string; taints []corev1.Taint}; kubelet-settable prefixes only in v0.3.0
    Bootstrap HostBootstrap `json:"bootstrap"`                // {method: SSH|Script; ssh *SSHBootstrap}
    Preflight *HostPreflightSpec `json:"preflight,omitempty"` // {allowedFixes []string} each ∈ fixable check IDs (CEL enum list)
    Disposition HostDisposition `json:"disposition,omitempty"` // Active|Cordoned|Quarantined|Retired; default Active; Retired provider-only (VAP)
    CertificatesNotBefore *metav1.Time `json:"certificatesNotBefore,omitempty"` // RFC 0002 §11.3 revocation
}
type HostRoles struct { ControlPlane ControlPlaneRole `json:"controlPlane,omitempty"` }
type ControlPlaneRole struct {
    Enabled        bool   `json:"enabled,omitempty"`
    IdentityDigest string `json:"identityDigest,omitempty"` // "sha256:<hex>" of canonical JSON of spec.identity (§6.8)
}
// CEL: !self.enabled || (has(self.identityDigest) && size(self.identityDigest) > 0)
type SSHBootstrap struct {
    Address string `json:"address"`; Port int32 `json:"port,omitempty"` /* default 22 */; User string `json:"user"`
    HostKeyFingerprints []string `json:"hostKeyFingerprints,omitempty"` // "SHA256:<base64>", 1..4; required unless acceptOnFirstUse
    AcceptOnFirstUse bool `json:"acceptOnFirstUse,omitempty"`
    CredentialsSecretRef SecretNameRef `json:"credentialsSecretRef"`   // {name}; namespace is always matr-host-bootstrap
}
type HostIdentity struct {
    MachineID   string   `json:"machineID"`
    ProductUUID string   `json:"productUUID"`
    MACs        []string `json:"macs"`            // physical NICs at enrollment (veth/cilium_*/lxc*/vxlan*/br-*/virbr*/docker* excluded), lowercase
    SSHHostKeys []string `json:"sshHostKeys,omitempty"` // SHA256 fingerprints
}
type HostClaim struct {
    HostMachine ObjectRef   `json:"hostMachine"`
    MachineUID  types.UID   `json:"machineUID,omitempty"`  // filled once the owning Machine is resolved
    Cluster     ClusterRef  `json:"cluster"`
    NodePool    NodePoolRef `json:"nodePool"`
    ControlPlane bool       `json:"controlPlane,omitempty"`
}
type HostReservation struct {
    Cluster ClusterRef `json:"cluster"`; NodePool NodePoolRef `json:"nodePool"`
    Since metav1.Time `json:"since"`; ReleaseAfter *metav1.Time `json:"releaseAfter,omitempty"`
}
type HostReclaim struct {
    Reason       ReclaimReason   `json:"reason"`   // ReservationExpired|PoolDeleted|Released|MachineForceRemoved
    Since        metav1.Time     `json:"since"`
    Policy       ReclaimPolicy   `json:"policy"`   // copied from the pool at entry
    Confirmation *ObjectRef      `json:"confirmation,omitempty"` // the HostAction that confirmed (or nil for AutoWipe)
}

type HostStatus struct {
    ObservedGeneration int64              `json:"observedGeneration,omitempty"`
    Phase              HostPhase          `json:"phase,omitempty"`      // provider; derived, RFC 0004 §4.3 table
    Conditions         []metav1.Condition `json:"conditions,omitempty"` // provider: AgentConnected, IdentityVerified, PreflightPassed, ReuseAllowed, ClockInSync
    HubPreflight       []PreflightResult  `json:"hubPreflight,omitempty"` // provider (L-14)
    SSH                *HostSSHStatus     `json:"ssh,omitempty"`        // ssh bootstrapper: {phase; observedHostKey; credentialsDeletedTime; rotationRequired bool; message}
    // host-agent-written (VAP §10.4 H1: the host identity may change only these three)
    Agent     *HostAgentStatus    `json:"agent,omitempty"`
    Facts     *HostFacts          `json:"facts,omitempty"`
    Preflight *HostPreflightReport `json:"preflight,omitempty"`
}
type HostAgentStatus struct {
    Version string; Contract int32; CertificateNotAfter *metav1.Time; ClockSkewMillis int64; LastReportTime metav1.Time
    Epoch *EpochRef; Released bool                                 // what the agent last saw on /host/v1/info
    Binding *HostBinding                                          // {clusterID, machineUID, nodeName}
    Staged *StagedArtifacts                                       // {manifestDigest, version, kubernetes, artifacts []{name,digest}}
    Journal *JournalCheckpoint                                     // {sequence int64; hash "sha256:<hex>"} (RFC 0004 §5.8)
    VIPProbe *VIPProbeStatus                                      // {address; responderMAC; time} (RFC 0004 §9.1, CP + KubeVIPARP)
}
type HostFacts struct {
    OS OSFacts /* id, versionID, prettyName */; Kernel, Arch string; CPUs int32; MemoryBytes int64
    MachineID, ProductUUID string; Interfaces []InterfaceFacts /* ≤16: name, mac, mtu, addresses []string, virtual bool */
    SSHHostKeys []string; CgroupV2 bool; DefaultRoute bool
}
type HostPreflightReport struct {
    Profile PreflightProfile `json:"profile"` // Install|ControlPlane
    ObservedTime metav1.Time `json:"observedTime"`; AgentVersion string `json:"agentVersion"`
    Results []PreflightResult `json:"results"` // ≤ 80
}
type PreflightResult struct {
    ID     string          `json:"id"`     // "K-01" … "R-01" (RFC 0004 §6.2), stable
    Status PreflightStatus `json:"status"` // Pass|Warn|Reject|Fixable|Skipped|Error
    Reason string          `json:"reason,omitempty"` // ≤256 B, English, machine-parsable prefix "<code>: "
    Fix    string          `json:"fix,omitempty"`    // fix id (= check ID) when Fixable
}
```

Phases: `Enrolling`, `Available`, `Provisioning`, `Provisioned`, `Releasing`, `Reserved`, `PendingReclaim`, `PendingDecision`, `Reclaiming`, `Retired` (derivation in §8.4.2). Print columns: `Hostname`, `Pool`, `Phase`, `CP` (`.spec.roles.controlPlane.enabled`), `Agent` (condition), `Age`.

### 6.2 `HostPool` (cluster-scoped; short name `hpl`; RFC 0004 §4.4, App. B.2)

```go
type HostPoolSpec struct {
    AllowedClusters     *metav1.LabelSelector `json:"allowedClusters,omitempty"` // nil = none; keys must start with access.lifecycle.matrspace.com/ (CEL)
    Enrollment          PoolEnrollment       `json:"enrollment,omitempty"`      // {approval: Manual|Automatic, default Manual}
    ReuseAcrossClusters ReusePolicy          `json:"reuseAcrossClusters,omitempty"` // Reenroll|Direct, default Reenroll
    ReclaimPolicy       ReclaimPolicy        `json:"reclaimPolicy,omitempty"`   // ConfirmWipe|AutoWipe|Retain, default ConfirmWipe
    Bootstrap           PoolBootstrap        `json:"bootstrap,omitempty"`       // {allowCustomCommands bool}; CEL: must be false in v0.3.0
    Network             PoolNetwork          `json:"network,omitempty"`         // {vipRanges []string (IPv4 CIDR, ≤16)}; bgp absent (deferred)
    Preflight           PoolPreflight        `json:"preflight,omitempty"`       // {allowOutOfMatrix bool}
}
type HostPoolStatus struct {
    ObservedGeneration int64; Conditions []metav1.Condition
    Hosts PoolCounts `json:"hosts"` // {total, available, claimed, reserved, pendingReclaim, pendingDecision, retired int32}
}
```

### 6.3 `HostAction` (cluster-scoped; short name `hac`; RFC 0004 §4.3, App. B.7)

```go
type HostActionSpec struct {
    HostRef            HostRef        `json:"hostRef"`   // {name; uid}
    Action             HostActionType `json:"action"`    // ReleaseReservation|ConfirmReclaim|ConfirmRetire (ReleaseClaim: v0.6, CEL rejects)
    ObservedGeneration int64          `json:"observedGeneration"`
    Epoch              EpochRef       `json:"epoch"`
}
// CEL (spec level): self == oldSelf (immutable)
type HostActionStatus struct {
    Phase HostActionPhase `json:"phase,omitempty"` // Executed|Rejected
    Reason  string `json:"reason,omitempty"`        // GenerationMismatch|EpochMismatch|HostUIDMismatch|NotApplicable|HostUnreachable
    Message string; ExecutionTime *metav1.Time
}
```
The provider deletes `HostAction`s 7 days after `executionTime` (RFC 0004 §4.3 "执行后 7 天删除").

### 6.4 `HostCluster` (namespaced, `matr-capi-<c>`; RFC 0004 §4.5, §9; App. B.3)

```go
type HostClusterSpec struct {
    ControlPlaneEndpoint APIEndpoint  `json:"controlPlaneEndpoint"` // {host string; port int32 (default 6443)}; CEL: immutable; host is an IP or DNS name, not a Host node IP (VAP/provider)
    EndpointMode         EndpointMode `json:"endpointMode"`         // {type: ExternalLB|KubeVIPARP|KubeVIPBGP; kubeVIP *KubeVIPSpec{interface string}}; CEL: type != KubeVIPBGP (v0.3.0)
    Time                 ClusterTime  `json:"time,omitempty"`       // {source: None|Site (Hub rejected by CEL); servers []string ≤4}
    DNS                  ClusterDNS   `json:"dns,omitempty"`        // {upstreams []string (IP) ≤4; hosts []HostAlias{ip string; hostnames []string} ≤16}
}
type HostClusterStatus struct {
    Initialization ClusterInitialization `json:"initialization,omitempty"` // {provisioned *bool} (v1beta2 contract)
    Conditions     []metav1.Condition    `json:"conditions,omitempty"`     // Registered, EndpointValid, EndpointReachable, CNIReady, Paused, Ready
    Addons         *AddonsStatus         `json:"addons,omitempty"`         // {ciliumVersion; ciliumDigest; corefileDigest; lastAppliedTime}
    VIPHolder      *VIPHolderStatus      `json:"vipHolder,omitempty"`      // {nodeName; mac; observedTime} (RFC 0004 §9.1 continuous check)
}
```
`CNIReady` is the P3.3 contract: `status: "True"` with reason `CiliumReady` (§8.6.3).

### 6.5 `HostMachine`, `HostMachineTemplate` (namespaced; RFC 0004 §4.2, §4.5)

```go
type HostMachineSpec struct {
    ProviderID string        `json:"providerID,omitempty"` // matr-host://<hostID>; provider
    HostRef    *HostRef      `json:"hostRef,omitempty"`    // {name; uid}; provider
    Selector   HostSelector  `json:"selector"`             // {pool string; matchLabels map[string]string}; from the template
}
// CEL: providerID and hostRef immutable once set
type HostMachineStatus struct {
    Initialization MachineInitialization `json:"initialization,omitempty"` // {provisioned *bool}
    Addresses      []clusterv1.MachineAddress `json:"addresses,omitempty"`   // InternalIP = node IP, Hostname
    Conditions     []metav1.Condition    `json:"conditions,omitempty"`      // HostClaimed, BootstrapSucceeded, Ready
}
type HostMachineTemplateSpec struct { Template HostMachineTemplateResource `json:"template"` } // {metadata ObjectMeta; spec HostMachineSpec}
// CEL on the template: !has(self.template.spec.providerID) && !has(self.template.spec.hostRef); whole spec immutable (RFC 0004 §4.5)
```
`HostMachine` reasons for `HostClaimed=False`: `NoHostAvailable`, `PoolNotAllowed`, `ReenrollRequired`, `WaitingForEndpoint`, `WaitingForReservedHost`, `PreflightRejected`, `ClusterNotRegistered`.

### 6.6 `HostTask` (namespaced, `matr-hosts`, one per host with the `Host`'s name; RFC 0004 §5.5, App. B.4)

```go
type HostTaskSpec struct {
    HostID        string             `json:"hostID"`                  // = Host.spec.hostID
    Epoch         EpochRef           `json:"epoch"`
    Sequence      int64              `json:"sequence"`                // ≥ 0; 0 = no operation yet
    Operation     *HostOperation     `json:"operation,omitempty"`
    Preconditions *TaskPreconditions `json:"preconditions,omitempty"` // {clusterID; machineUID; nodeName}; CEL: required for Bootstrap, ApplyNodeConfig, Reset
    Origin        *TaskOrigin        `json:"origin,omitempty"`        // {kind; namespace; name; uid}
    Deadline      *metav1.Time       `json:"deadline,omitempty"`      // hub time
}
// CEL: exactly one member set and it matches type; hostID immutable
type HostOperation struct {
    Type            OperationType       `json:"type"` // Preflight|Remediate|StageArtifacts|Bootstrap|ApplyNodeConfig|Reset|Retire (others reserved, rejected)
    Preflight       *PreflightOp        `json:"preflight,omitempty"`       // {profile; peerProbe *PeerProbe{targets []ProbeTarget{address; tcpPorts []int32}}; vipProbe *VIPProbe{address}}
    Remediate       *RemediateOp        `json:"remediate,omitempty"`       // {fixes []string (⊆ Host.spec.preflight.allowedFixes); osrepo string (artifact name, optional); releaseManifestDigest string}
    StageArtifacts  *StageArtifactsOp   `json:"stageArtifacts,omitempty"`  // {releaseManifestDigest string; artifacts []string (manifest artifact names)}
    Bootstrap       *BootstrapOp        `json:"bootstrap,omitempty"`       // see below
    ApplyNodeConfig *ApplyNodeConfigOp  `json:"applyNodeConfig,omitempty"` // {kubeVIP *KubeVIPDesired{present bool; config KubeVIPConfig}; registryHost *RegistryHost (Batch 5, XK21)}
    Reset           *ResetOp            `json:"reset,omitempty"`           // {semantics: Reentry|Reclaim}
    Retire          *RetireOp           `json:"retire,omitempty"`          // {}
}
type BootstrapOp struct {
    DataSecret        ObjectRef      `json:"dataSecret"`        // Machine.spec.bootstrap.dataSecretName in matr-capi-<c>
    KubernetesVersion string         `json:"kubernetesVersion"` // Machine.spec.version (H-6)
    ControlPlane      bool           `json:"controlPlane"`
    NodeIP            string         `json:"nodeIP"`            // N-02 result recorded by the provider
    KubeVIP           *KubeVIPConfig `json:"kubeVIP,omitempty"` // {address; port; interface; image}; CP + KubeVIPARP only
}
type HostTaskStatus struct {
    Completed *CompletedOp `json:"completed,omitempty"` // {taskUID; epoch; sequence}
    Current   *CurrentOp   `json:"current,omitempty"`   // {sequence; type; phase: Running|Succeeded|Failed|Interrupted|Rejected; reason; step; startTime; completionTime}
    Messages  []string     `json:"messages,omitempty"`  // ≤10, each ≤256 B
    Artifacts []VerifiedArtifact `json:"artifacts,omitempty"` // ≤20 {name; digest}
}
```
Reject reasons (agent): `Stale` (preconditions vs binding), `EpochChanged`, `NotReleased`, `SequenceRegressed`, `TaskUIDChanged`, `Unsupported`, `DeadlineExceeded`, `InvalidParameters`, `StateLost` (§9.2). Printing: `Seq`, `Type`, `Phase`.

### 6.7 `api/cluster/v1alpha1/enrollment_types.go` additions (X1-1)

```go
type EnrollmentFacts struct { /* existing fields */ ; Host *HostEnrollmentFacts `json:"host,omitempty"` }
type HostEnrollmentFacts struct {
    Pool        string   `json:"pool"`        // gateway-derived from the token (not self-reported)
    Hostname    string   `json:"hostname"`
    MachineID, ProductUUID, OSID, OSVersionID, Kernel, Arch string
    MACs        []string `json:"macs,omitempty"`        // ≤16
    Addresses   []string `json:"addresses,omitempty"`   // ≤16
    SSHHostKeys []string `json:"sshHostKeys,omitempty"` // ≤8, "SHA256:…"
}
// EnrollmentStatus gains: HostName string `json:"hostName,omitempty"` (the Host this Enrollment belongs to; written by hostregistration)
// CEL (spec level, added): self.subject.kind != 'Host' || self.type != 'Initial' || (has(self.reported) && has(self.reported.host))
```
Enrollment names in `matr-hosts`: `host-initial-<hex10>` (hex10 = first 10 hex of sha256(tokenID+"/"+requestID)), `host-renewal-<hex10>` (sha256(hostID+"/"+requestID)).

### 6.8 Canonical identity digest

`identityDigest = "sha256:" + hex(sha256(json(Identity)))` with `MACs` and `SSHHostKeys` sorted and lowercased, fields in struct order, no insignificant whitespace (`encoding/json` of the normalized struct). Implemented once in `providers/host/api/v1alpha1/identity.go` and used by the VAP-free validator in the provider (CEL cannot hash), `matrctl host approve-control-plane`, and the claim rule 3 check.

### 6.9 Generated files

`make generate` (controller-gen) writes `providers/host/api/v1alpha1/zz_generated.deepcopy.go` and `providers/host/config/crd/bases/*.yaml` (existing pattern). The chart generator (§8.1) copies only the seven installed CRDs.

---

## 7. Hub kernel side

### 7.1 Host enrollment token (`internal/registration/token/host.go`; X1-4a)

```go
const HostPrefix = "mht1."
type HostToken struct{ Pool, ID, Secret string }                         // ID: 10 × [a-z0-9]; Secret: 32 random bytes, base64url, no padding (43 chars)
func NewHost(pool string) (HostToken, error)
func ParseHost(s string) (HostToken, error)                              // strict: prefix, pool DNS-1123 label ≤63, id, secret length
func (t HostToken) String() string                                       // "mht1.<pool>.<id>.<secret>"
func (t HostToken) Hash() string                                         // "sha256:" + hex(sha256(secret))
func HostSecretName(id string) string                                    // "ht-" + id
```
`doc.go` (P1.1) lists the prefix and the scanning regex `\bmht1\.[a-z0-9-]{1,63}\.[a-z0-9]{10}\.[A-Za-z0-9_-]{43}\b`.

### 7.2 `hostregistration` controller (`internal/controllers/hostregistration/*`; X1-4a)

Files: `setup.go` (`controllers.Register("hostregistration", …)`, enabled by `--host-registration`), `enrollment.go`, `tokens.go`, `identity.go`, `issuer.go`, `grants.go`, `retire.go`.

**Watches**: Enrollments in `matr-hosts` with `spec.subject.kind == Host`; Secrets in `matr-registration` with label `registration.matrspace.com/kind: host`; `Host` (cluster-scoped, read-only); Roles/RoleBindings with label `cluster.matrspace.com/bootstrap-grant` (all namespaces, label-selected cache).

**Initial Enrollment** (mirrors MC-05 steps 2–9):

1. Token Secret `ht-<tokenID>`: missing or expired (L-7 effective expiry) → `Denied/TokenInvalid`; label `hosts.matrspace.com/pool` ≠ `reported.host.pool` → `Denied/TokenMismatch`.
2. `subtle.ConstantTimeCompare(spec.tokenSecretHash, data.secretHash)`; mismatch → bump `registration.matrspace.com/failures` with a `resourceVersion` precondition, `Denied/TokenMismatch`; ≥ 5 failures → delete the token.
3. Consume: annotation `registration.matrspace.com/consumed-by` empty → write `spec.requestID` with a precondition (conflict → requeue); equal → continue; other → `Denied/TokenAlreadyUsed`.
4. CSR: `registration.ValidateCSR(csr, publicKey, "matr:host:"+subject.hostID)` (URI SAN empty or exactly that) → else `Denied/CSRInvalid`.
5. Bound Host: SSH tokens name a Host (label `hosts.matrspace.com/host`); it must exist, have no `hostID`, `bootstrap.method == SSH`, `pool` = token pool. Script tokens: Host name = `reported.host.hostname`; a Host with that name already existing → `Denied/HostNameConflict` (N-05).
6. Uniqueness against every other `Host` (index on `spec.identity.machineID`, `.productUUID`, each MAC): equal product_uuid → `Denied/ProductUUIDConflict` (I-02); equal MAC → `Denied/MACConflict` (I-03); equal machine-id → `Denied/MachineIDConflict` (I-01; the host can regenerate it and re-enroll); facts equal to a `Retired` Host → `Denied/RetiredHostMatch` (I-05, the admin deletes that Host first, L-12). Equal SSH host key: allowed, Warning event (I-04).
7. Approval: SSH → `reported.host.sshHostKeys ∩ Host.spec.bootstrap.ssh.hostKeyFingerprints ≠ ∅` → controller writes `spec.decision: Approved`; else `Denied/HostKeyMismatch`. Script → pool `spec.enrollment.approval`: `Automatic` → Approved; `Manual` → `AwaitingApproval` (the admin writes `decision` with the admin kubeconfig, L-11).
8. On `Approved`: create identity objects (below), then issue: `pki.SignLeaf(hostIntermediate, pki.HostTemplate(hostID, validity))` with `--host-certificate-validity` (default 720 h, RFC 0002 §11.3), `status.certificate` = leaf + host intermediate, `serialNumber`, `notAfter`, `hostName`, `phase: Issued`. Idempotent: an existing certificate is never re-issued.
9. Identity records Secret `matr-hosts/host-<id>-identity` (`records.json`, last 2 entries `{serial, notBefore, notAfter, publicKeySHA256, publicKeyPEM, enrollment, type, issuedAt, firstSeenTime}`), as MC-05 step 8.
10. Garbage: `Issued`/`Denied` Enrollments deleted 1 h after `completionTime`.

**Identity objects** (`identity.go`; all labelled `cluster.matrspace.com/host-identity: <hostID>`; RFC 0002 §11.4 table, 9 objects):

| Object | Content |
|---|---|
| SA `matr-hosts/host-<id>` | annotation `hosts.matrspace.com/host-name: <Host name>`; `automountServiceAccountToken: false` |
| Secret `matr-hosts/host-<id>-identity` | records (above); the bound object of the M1 token |
| Lease `matr-hosts/<Host name>` | `holderIdentity: <hostID>`, `leaseDurationSeconds: 900` |
| Role + RoleBinding `matr-hosts/matr:host:<id>` | `hosttasks` get/list/watch + `hosttasks/status` update/patch, `leases` get/list/watch/update; `resourceNames: [<Host name>]`; subject SA `host-<id>` |
| ClusterRole + ClusterRoleBinding `matr:host:<id>` | `hosts` get/list/watch, `hosts/status` update/patch; `resourceNames: [<Host name>]` |
| Role + RoleBinding `matr-hosts/matr:gateway-token:<id>` | `serviceaccounts/token` create, `resourceNames: [host-<id>]`; subject `matr-platform/matr-apiserver` |

**Renewal** (`POST /host/v1/renew` → `host-renewal-<hex10>`): proof verified with `registration.VerifyRenewalProof` against the last record's public key (or the previous one if the last was never seen); current certificate `NotBefore < Host.spec.certificatesNotBefore` → `Denied/CertificateRevoked`; otherwise auto-approve, issue, append record.

**Bootstrap-grant GC** (`grants.go`; RFC 0002 §11.4): every 60 s, delete Role/RoleBinding pairs labelled `cluster.matrspace.com/bootstrap-grant` whose annotation `cluster.matrspace.com/bootstrap-grant-expires` (RFC3339) is in the past, independently of the provider.

**Identity removal** (`retire.go`): when a `Host` with this host ID is deleted or reaches `spec.disposition: Retired`, delete the 9 identity objects (the gateway then answers `403 {"reason":"IdentityRemoved"}`, RFC 0002 §11.3); host token Secrets bound to a deleted Host are deleted.

**Flags** (`matr-controller-manager`): `--host-registration=false` (chart sets `lifecycle.enabled`), `--host-certificate-validity=720h`, `--host-ssh-token-ttl=15m`, `--bootstrap-grant-ttl=1h`.

### 7.3 Gateway host plane (`internal/gateway/hostplane/*`, `cmd/matr-apiserver/wire_host.go`; X1-4b, X1-4c)

Mounted through P2.1's `machine.Options.Host` (XK13) on the shared TLS listener; enabled by `--host-plane` (chart `lifecycle.enabled`); disabled → every `/host/` path returns 404 (RFC 0002 §11.6).

**Authenticator** (`auth.go`, kind `host`): `pki.VerifyMachineChain(peerCerts, hostIntermediates, roots, hubNow, "host")` cached per (connection, leaf digest); then per request: host ID → `Host` through the field index `spec.hostID` (L-13); none or `disposition: Retired` → `403 {"reason":"IdentityRemoved"}`; `leaf.NotBefore < spec.certificatesNotBefore` → `403 {"reason":"CertificateRevoked"}`; expired (hub clock) → 401. Context: `machine.Identity{Kind: "host", ID: hostID, Name: <Host name>, Namespace: "matr-hosts", Serial}`; audit principal `matr:host:<id>` (RFC 0001 §3.1). Agent certificates are rejected on `/host/*` and host certificates on `/agent/*` (RFC 0002 §11.3, different intermediates). `ConnTracker.CloseIdentity("host", id)` within 10 s of `certificatesNotBefore` changes, Retired, or deletion.

**Endpoints** (`handlers.go`):

| Endpoint | Auth | Behaviour |
|---|---|---|
| `GET /host/v1/bootstrap` | none | `trust-bundle.json` (same object as `/agent/v1/bootstrap`), `Cache-Control: no-store` |
| `POST /host/v1/enroll` | none; rate 10/min per source address (LRU 10k) | body §7.4; parse `mht1.` token (bad → `403 {"reason":"TokenInvalid"}`); `HostPool <pool>` must exist (else same 403); create `Enrollment` `matr-hosts/host-initial-<hex10>` with `subject{kind: Host, hostID: uuid.NewRandom()}` (L-21), `tokenID`, `tokenSecretHash`, `publicKey`, `csr`, `reported.host` (`pool` from the token, `sourceAddress` from the connection); existing → check `requestID` and public key, return it; 202 |
| `GET /host/v1/enroll/{pool}/{name}?wait=30s` | signed poll (`Matr-Enroll-Time`, `Matr-Enroll-Signature` over `"matr-enroll-poll\n"+name+"\n"+time`, ≤ 5 min skew) | waits ≤ 30 s on the informer; `{"phase","reason","message","hostID","hostName","certificateChain"}` |
| `POST /host/v1/renew` | host cert | `{"requestID","csr","proof"}` → Renewal Enrollment; poll as above (signature with the new key) |
| `GET /host/v1/info` | host cert | `{"hostID","hostName","hubEpoch":{"sequence","id"},"release":{"epoch":{…},"released":bool},"trustBundleVersion","hubTime","hostAgentContract":{"min":1,"max":1}}`; release per L-27 |
| `GET /host/v1/trust` | host cert | as `/agent/v1/trust` |
| `GET /host/v1/time` | host cert | header `Matr-Time-T1`; `{"t1","t2","t3"}` (ns) |
| `/host/v1/hub/…` | host cert | hub proxy below |
| `/host/v1/recover`, `/host/v1/uploads/*` | — | 404 (v0.6) |

**Hub proxy** (`hubproxy.go`; M1, RFC 0002 §5.3, §11.4): outbound headers from blank (`proxyhdr.Outbound` machine list: `Accept`, `Accept-Encoding`, `Content-Type`, `User-Agent`; K-8), `Authorization: Bearer <tokens.Source token for matr-hosts/host-<id>, Bound Secret host-<id>-identity, 600 s>`, `Audit-ID`. Rate 20 rps / burst 100 per host; ≤ 5 concurrent watches. Whitelist (`N` = identity's Host name; anything else 403):

| Path (after `/host/v1/hub`) | Methods |
|---|---|
| `/apis/infrastructure.cluster.x-k8s.io/v1alpha1/hosts` with `fieldSelector=metadata.name=N` | GET (list, `watch=true`) |
| `/apis/infrastructure.cluster.x-k8s.io/v1alpha1/hosts/N`, `…/hosts/N/status` | GET; status PATCH (`application/apply-patch+yaml`, `application/merge-patch+json`), PUT |
| `/apis/infrastructure.cluster.x-k8s.io/v1alpha1/namespaces/matr-hosts/hosttasks` with the name selector | GET (list, watch) |
| `…/namespaces/matr-hosts/hosttasks/N`, `…/hosttasks/N/status` | GET; status PATCH, PUT |
| `/apis/coordination.k8s.io/v1/namespaces/matr-hosts/leases` with the name selector; `…/leases/N` | GET; PUT |
| `/api/v1/namespaces/{ns}/secrets/{name}` | GET only when `ns` has prefix `matr-capi-`, `Host.spec.claim.hostMachine.namespace == ns`, and `release.released` (RFC 0002 §11.4); RBAC is the real gate (§8.5.3) |
| `/api/v1/namespaces/matr-platform/configmaps/{matr-release,matr-pki-public}`, `/api/v1/namespaces/matr-platform/secrets/matr-registry-reader` | GET (L-23) |

**Host-pool token endpoint** (`tokens.go`; X1-4c, the first cut): `POST /registration/v1/hostpools/{pool}/enrollment-tokens` through P2.1's `registration.Handlers.HostPools` hook. `authn.Chain{PAT(admin scope), Session}` (K-17); `selfsar.Check` with `resourceAttributes{group: infrastructure.cluster.x-k8s.io, resource: hostpools, subresource: enrollmenttokens, verb: create, name: pool}` (K-16); `admission.requireReauth` per K-39. Body `{"ttl":"2h","hostname":"<optional>"}` (TTL ≤ 24 h). The gateway generates the token and only creates the hash Secret (mode `script`). 201, `Cache-Control: no-store`:

```json
{"token":"mht1.general.k3x9p2ab0c.<secret43>","expiresAt":"…","pool":"general",
 "hubURL":"https://hub.example.test:30443","ingressFingerprint":"sha256:<hex>",
 "releaseManifestDigest":"sha256:<hex>","hostAgentDigest":"sha256:<hex of bin/matr-hostagent>"}
```
`releaseManifestDigest` and `hostAgentDigest` come from ConfigMap `matr-platform/matr-release` (keys `manifestDigest`, `hostAgentSHA256`; the latter is added by XI.5 from the verified package, §11.3).
`matrctl host enroll-command` turns it into the one-liner (§7.6.2).

### 7.4 Wire format of `POST /host/v1/enroll`

Request (`Content-Type: application/json`, ≤ 16 KiB, unknown fields rejected; header `Matr-Time-T1`):
```json
{"token":"mht1.<pool>.<id10>.<secret43>","requestID":"<uuid>","publicKey":"<PEM PKIX P-256>","csr":"<PEM PKCS#10, ≤4 KiB, CN matr:host, no SAN>",
 "facts":{"hostname":"rack3-node07","machineID":"…","productUUID":"…","osID":"rocky","osVersionID":"9.8","kernel":"5.14.0-…","arch":"amd64",
          "macs":["52:54:00:…"],"addresses":["10.70.2.21"],"sshHostKeys":["SHA256:…"]}}
```
Response 202: `{"enrollment":"host-initial-<hex10>","pool":"<pool>","t1":…,"t2":…,"t3":…}`.

### 7.5 `lifecycle` kernel controller (`internal/controllers/lifecycle/*`; X1-11; L-20)

- Watches platform `Cluster`s with `spec.type: SelfBuilt` and `spec.capiClusterRef`; computes the label subset with prefix `access.lifecycle.matrspace.com/`; SSA (field manager `matr-lifecycle-controller`) onto the CAPI Cluster (unstructured `cluster.x-k8s.io/v1beta2`) and namespace `matr-capi-<c>` (labels only).
- Deletes namespace `matr-capi-<c>` when it carries `lifecycle.matrspace.com/managed: "true"`, the CAPI Cluster `<c>` is absent, and the platform `Cluster <c>` is absent or deleting (RFC 0004 §4.6 step 5).
- RBAC rows (kernel `lifecycle-hosts.yaml`): `clusters.cluster.x-k8s.io` get/list/watch/patch; `namespaces` patch/delete (VAP: only `matr-capi-*` with the managed label).

### 7.6 `matrctl host …` (`cmd/matrctl/host.go`, `host_*.go`; X1-13)

All use the hub admin kubeconfig (`--kubeconfig`, default `/etc/kubernetes/admin.conf` on the hub) and never the gateway, except `enroll-command` (gateway, session or PAT).

| Command | Behaviour |
|---|---|
| `host ssh-credential <host> (--key-file F \| --password-file F) [--user U] [--sudo-password-file F] [--enrollment-only]` | writes Secret `matr-host-bootstrap/<host>-ssh` (`ssh-privatekey` or `password`, optional `sudo-password`), label `hosts.matrspace.com/enrollment-only: "true"` with `--enrollment-only` (RFC 0004 §5.4 step 1) |
| `host enroll-command --pool P [--hostname H] [--ttl 2h] [--hub-ip IP]` | calls the token endpoint; prints `sha256sum -c` of `./matr-hostagent` + `sudo ./matr-hostagent install --hub-url … [--hub-dial IP:port] --ingress-fingerprint … --release-manifest-digest … --token-file -` (token on stdin) |
| `host approve-control-plane <host> [--yes]` | prints `spec.identity`, enrollment source address and method; writes `spec.roles.controlPlane{enabled: true, identityDigest}` (§6.8) |
| `host prepare-cluster <c>` | §5.2 step 1 |
| `host cluster-template <c> --endpoint IP[:port] --mode KubeVIPARP\|ExternalLB [--kube-vip-interface IF] --pool P [--control-plane 3] [--workers 0] [--kubernetes v1.36.8] [--pod-cidr …] [--service-cidr …] [--dns-host IP=name,…] [--dns-upstream IP]…` | prints the objects of §7.6.3 (typed construction with CAPI v1beta2 types, so field names are compile-checked) |
| `host action <host> release-reservation\|confirm-reclaim\|confirm-retire` | reads `Host` generation and `HubEpoch/current`, creates the `HostAction` |
| `host allow-fixes <host> (ID… \| --current-fixable)` | writes `spec.preflight.allowedFixes` (the admin's explicit, per-host authorization of RFC 0004 §6.1); `--current-fixable` copies the IDs now reported `Fixable` after printing each fix |

#### 7.6.1 Bootstrap hook registration

`cmd/matrctl/bootstrap_lifecycle.go`: `import _ "matrspace.com/matrspace/providers/host/bootstrap"` (plan §12.2.5 "Bootstrap hooks live in each stream's own package").

#### 7.6.2 One-liner (script enrollment)

```sh
echo '<hostAgentDigest-hex>  matr-hostagent' | sha256sum -c - && sudo ./matr-hostagent install \
  --hub-url https://hub.example.test:30443 --hub-dial <hub-ip>:30443 --ingress-fingerprint sha256:<hex> \
  --release-manifest-digest sha256:<hex> --token-file - <<<'mht1.general.k3x9p2ab0c.<secret43>'
```
The installer stores `releaseManifestDigest` as `expectedManifestDigest`; the first `StageArtifacts` must load exactly that digest with `LoadVerified` (RFC 0004 §5.4 "安装器再核对…"; the anchor is the digest from the hub plus the root embedded in the binary).

#### 7.6.3 Rendered cluster objects (`cluster-template`)

| Object | Fields that matter |
|---|---|
| `Cluster <c>` | `clusterNetwork.pods.cidrBlocks`, `.services.cidrBlocks`; `controlPlaneRef` → KCP `<c>-cp`; `infrastructureRef` → `HostCluster <c>` |
| `HostCluster <c>` | endpoint, mode, `kubeVIP.interface`, `time.source: None`, `dns.hosts`, `dns.upstreams` |
| `HostMachineTemplate <c>-cp`, `<c>-md-0` | `selector.pool` |
| `KubeadmControlPlane <c>-cp` | annotation `controlplane.cluster.x-k8s.io/skip-kube-proxy: ""`; `replicas`; `version`; `rollout.strategy.rollingUpdate.maxSurge: 0`; `kubeadmConfigSpec.clusterConfiguration{imageRepository: registry.k8s.io, etcd.local.imageTag: <tuple etcd>}`; `initConfiguration{skipPhases: [addon/kube-proxy], nodeRegistration.imagePullPolicy: Never}`; `joinConfiguration.nodeRegistration.imagePullPolicy: Never`; no files, no commands |
| `KubeadmConfigTemplate <c>-md-0` | `joinConfiguration.nodeRegistration.imagePullPolicy: Never` |
| `MachineDeployment <c>-md-0` | `replicas`; `template.spec.version`; `rollout.strategy.rollingUpdate{maxSurge: 0, maxUnavailable: 1}` |

---

## 8. The `cluster-lifecycle` system extension

### 8.1 Chart and generator (`charts/cluster-lifecycle/**`, `hack/tools/gen-lifecycle/*`, `hack/release/lifecycle/**`, `mk/lifecycle.mk`; X1-8)

**Inputs** (`hack/release/lifecycle/`): `capi.env` (`CLUSTER_API_VERSION=v1.15.0`), `upstream.sha256` (sha256 of the three component YAMLs), `cilium-member-values.yaml` (L-5 values with sentinels). Upstream YAMLs are fetched by `make lifecycle-chart` into the release cache (`$(RELEASE_CACHE)/capi/<v>/`) and verified against `upstream.sha256`; they are not committed.

**Generator** `go run ./hack/tools/gen-lifecycle --capi-dir <cache> --cilium-chart <cache>/cilium-1.20.5.tgz --out charts/cluster-lifecycle`:

1. Parse the three YAMLs (multi-doc, `sigs.k8s.io/yaml`), drop `Namespace`, `Certificate`, `Issuer`; drop the `cert-manager.io/inject-ca-from` annotation.
2. Rewrite every `metadata.namespace`, `subjects[].namespace`, webhook `clientConfig.service.namespace`, CRD `spec.conversion.webhook.clientConfig.service.namespace` to `{{ .Release.Namespace }}`; fail on any (kind, namespace, name) collision (L-3).
3. Replace `${VAR:=default}` tokens by `{{ .Values.capi.… }}` expressions (§4.2 table; unknown token → fail).
4. Replace image refs `registry.k8s.io/cluster-api/<name>:v1.15.0` by `{{ include "lifecycle.image" (dict "canonical" "registry.k8s.io/cluster-api/<name>" "digest" .Values.images.<key>.digest "root" .) }}` — the helper renders `<matrspace.imageRegistry>/<canonical host>/<path>@<digest>` (XK1, RFC 0003 §3.6), or the canonical name when `imageRegistry` is empty (dev only).
5. Webhook configurations: `clientConfig.caBundle: {{ .Values.webhook.caBundle }}`; Deployments: keep the upstream security context; set `imagePullPolicy: IfNotPresent`; add `imagePullSecrets: {{ .Values.matrspace.imagePullSecrets }}` (XK9).
6. Add label `extension.matrspace.com/name: cluster-lifecycle` to every object (RFC 0004 §17.2 step 7).
7. CRDs (13 + 2 + 2 upstream, + the 7 provider CRDs from `providers/host/config/crd/bases`) go to `crds/` (applied by `helmx.ApplyCRDs`, not by Helm; conversion `caBundle` set by the hook).
8. Render the member Cilium manifest with the Helm 4 SDK engine (`chart/cilium` 1.20.5, `cilium-member-values.yaml`, `--namespace kube-system`, no CRDs; Kubernetes capabilities v1.36), keep only kinds in the allowlist (ServiceAccount, ConfigMap, Secret, ClusterRole(Binding), Role(Binding), Service, DaemonSet, Deployment), verify every sentinel occurs only in the paths of §8.6.2, write `files/cilium-member.yaml.gz` (deterministic gzip, mtime 0).
9. Write `generated.sha256` over all outputs; `make verify-lifecycle-chart` re-runs the generator in a temp dir and diffs.

Generated files (`templates/zz_capi-*.yaml`, `crds/*`, `files/cilium-member.yaml.gz`) are git-ignored; the hand-written parts are committed: `Chart.yaml` (`name: cluster-lifecycle`, version = platform version without `v`), `values.yaml`, `values.schema.json`, `templates/_helpers.tpl`, `templates/provider.yaml`, `templates/ssh-bootstrap.yaml`, `templates/rbac.yaml`, `templates/admission.yaml`, `templates/addons-configmap.yaml`.

**Values** (`values.yaml`; `matrspace` is injected by `helmx.PlatformValues`, never set by users, XK1):

```yaml
matrspace: {imageRegistry: "", imagePullSecrets: []}
images:   # digests filled by the release tool from images.lock (§11.1)
  clusterAPI: {digest: ""}; kubeadmBootstrap: {digest: ""}; kubeadmControlPlane: {digest: ""}; hostProvider: {digest: ""}
capi:
  featureGates: {MachinePool: false, ClusterTopology: false, RuntimeSDK: false, MachineSetPreflightChecks: true, PriorityQueue: true,
                 ReconcilerRateLimiting: true, InPlaceUpdates: false, MachineTaintPropagation: true, ClusterClassInlineTemplates: false,
                 ClusterTopologyWorkerVersionPinning: false, KubeadmBootstrapFormatIgnition: false}
  bootstrapTokenTTL: 15m
  diagnosticsAddress: ":8443"
provider:
  reservationReleaseAfter: 30m
  preflightMaxAge: 1h
  vipHandoverTimeout: 3m
  endpointProbeTimeout: 10s
  logLevel: info
  resources: {requests: {cpu: 50m, memory: 128Mi}, limits: {memory: 512Mi}}
sshBootstrap: {enabled: true}
webhook: {caBundle: ""}   # set by the bootstrap hook (L-2); schema: base64 PEM, required non-empty when installed by the engine
```
`podSecurity: restricted` (all upstream Deployments are non-root with `drop: [ALL]`, RuntimeDefault seccomp; F-2).

### 8.2 Bootstrap hook (`providers/host/bootstrap/hook.go`; X1-13)

```go
func init() { bootstrap.Register("cluster-lifecycle", Hook) }
func Hook(ctx context.Context, c client.Client, r helmx.Release, in *bootstrap.Inputs) error
```
1. (fallback for X3-W11 ordering) `helmx.EnsureNamespace(ctx, c, r, pullSecret)`.
2. Read `matr-pki-server/matr-ca-server` (`tls.crt`, `tls.key`) and `matr-pki/matr-root-ca` (root PEM).
3. For each webhook Service `capi-webhook-service`, `capi-kubeadm-bootstrap-webhook-service`, `capi-kubeadm-control-plane-webhook-service`: if Secret `<svc>-cert` in `r.Namespace` is absent, unparsable, issued by another CA, or expires in < 30 days → new P-256 key, `pki.ServerTemplate(dnsNames: <svc>.<ns>.svc, <svc>.<ns>.svc.cluster.local; validity 365 d)` signed by the server intermediate; SSA the Secret (`kubernetes.io/tls`, `tls.crt` = leaf + intermediate, `tls.key`, label `extension.matrspace.com/name`), field manager `matr-extension`.
4. `in.Values["webhook"] = {"caBundle": base64(rootPEM)}`; for every CRD in `in.CRDs` with `spec.conversion.strategy: Webhook`, set `spec.conversion.webhook.clientConfig.caBundle` to the same value.
5. Returns an error (install fails) if the server intermediate is missing, so a hub without P0.7's PKI never gets a half-installed extension.

The upstream Deployments mount `<svc>-cert` at `/tmp/k8s-webhook-server/serving-certs` (F-2), so no template change is needed beyond the generator steps.

### 8.3 Provider process and identities

One binary (`providers/host/cmd/manager`, image `matr-host-provider`), two Deployments in `matr-ext-cluster-lifecycle`:

| Deployment | Flags | SA | Purpose |
|---|---|---|---|
| `matr-host-provider` (1 replica, leader election) | `--mode=controllers --reservation-release-after --preflight-max-age --vip-handover-timeout --endpoint-probe-timeout --addons-dir=/etc/matr-host-provider/addons --release-configmap=matr-platform/matr-release` | `matr-host-provider` | §8.4–§8.6 controllers |
| `matr-host-ssh-bootstrap` (1 replica, leader election) | `--mode=ssh-bootstrap` | `matr-host-ssh-bootstrap` | §8.7; the only Pod that opens port 22 egress (RFC 0004 §17.7 exception 7) |

`providers/host/controllers/manager.go` (existing) registers the reconcilers by mode; `HostRemediationReconciler` is removed from registration (CRD not installed, §1.2). The CAPI aggregation rule is a ClusterRole `matr:host-provider:capi` labelled `cluster.x-k8s.io/aggregate-to-manager: "true"` granting `infrastructure.cluster.x-k8s.io` `*` (RFC 0004 §4.2 contract row 1).

### 8.4 Host lifecycle (`providers/host/controllers/{host,hostaction,enrollment}_controller.go`, `providers/host/tasks/*`, `providers/host/preflight/*`; X1-6)

#### 8.4.1 Task writer (`providers/host/tasks`)

```go
type Writer struct{ Client client.Client; Epoch func(context.Context) (EpochRef, error); Now func() time.Time }
// Next writes op as the next operation. Preconditions: the previous op is terminal (status.current.phase ∈ {Succeeded, Failed,
// Interrupted, Rejected} for status.current.sequence == spec.sequence) or spec.sequence == 0; the same origin+type is not already the
// current op (idempotence across restarts, RFC 0004 §4.4 invariant 2). Writes sequence = max(spec.sequence, status.completed.sequence)+1,
// epoch = HubEpoch/current, deadline = now + d. Optimistic concurrency on resourceVersion; returns ErrBusy when an op is running.
func (w *Writer) Next(ctx context.Context, host string, op HostOperation, pre *TaskPreconditions, origin TaskOrigin, d time.Duration) (int64, error)
// Result returns the state of the op written for origin+type, or NotIssued.
func Result(t *HostTask, origin TaskOrigin, typ OperationType) OpResult // {State: NotIssued|Running|Succeeded|Failed|Interrupted|Rejected; Reason; Sequence}
```
Default deadlines: Preflight 10 min, Remediate 20 min, StageArtifacts 30 min, Bootstrap 30 min, ApplyNodeConfig 5 min, Reset 15 min, Retire 5 min. A running op past its deadline + 5 min with no status change is reported `Interrupted` by nobody; the provider marks the driving object's condition and does not retry automatically (RFC 0004 §5.5 "`Failed` 与 `Interrupted` 同样不自动重试"), except Preflight/Remediate/StageArtifacts, which the keep-ready loop reissues after 10 min.

#### 8.4.2 Phase derivation (`HostReconciler`, RFC 0004 §4.3 table)

`Retired` if disposition Retired → else `Enrolling` if no hostID or identity → `Reclaiming` if current op is `Reset(Reclaim)` running → `PendingDecision` if reclaim.reason = MachineForceRemoved → `PendingReclaim` if reclaim → `Reserved` if reservation → claim: `Releasing` if the claimed HostMachine is deleting or gone, `Provisioned` if it is provisioned, else `Provisioning` → `Available`.

Conditions: `AgentConnected` (Lease `matr-hosts/<name>` `renewTime` within 15 min; reason `LeaseExpired`); `IdentityVerified` (`status.facts` machine-id, product_uuid, node-NIC MAC ∈ `spec.identity.macs`; mismatch → `FingerprintMismatch`, revoke CP qualification by clearing `spec.roles.controlPlane.enabled`, Warning event, no new ops except `Preflight`); `PreflightPassed` (no `Reject`/`Fixable`/`Error` in `status.preflight` of age ≤ `--preflight-max-age` and no `Reject` in `hubPreflight`; reason `Rejected` with IDs); `ReuseAllowed`; `ClockInSync` (|skew| < 0.5 s; warn 0.5–5 s; ≥ 5 s `SkewExceeded`).

#### 8.4.3 Keep-ready loop (L-29; only when no claim, reservation or reclaim, disposition Active, `AgentConnected`, `IdentityVerified`)

1. No preflight or older than `preflightMaxAge/2` → `Preflight{profile: ControlPlane if roles.controlPlane.enabled else Install}`.
2. Fixable results whose fix ∈ `spec.preflight.allowedFixes` → `Remediate{fixes, osrepo: <artifact for the host's distro/minor> if any fix needs packages, releaseManifestDigest}`, then `Preflight` again. Fixable results not allowed stay as reasons (admin decision).
3. Passed and `status.agent.staged` ≠ (current release manifest digest, default Kubernetes version) → `StageArtifacts{releaseManifestDigest: matr-release.manifestDigest, artifacts: ["host-binaries/<k8s>", "host-images/<k8s>"]}`.
Default Kubernetes version = the single `host-images` artifact of the manifest (v0.3.0 ships one, K-101).

#### 8.4.4 Hub-side preflight (`providers/host/preflight/hub.go`, L-14)

| ID | Rule | Disposition |
|---|---|---|
| I-01, I-02, I-03, I-05 | uniqueness of `status.facts` against every other Host (indexes) and against `Retired` Hosts | I-01 Fixable (regenerate machine-id before enrollment), I-02/I-03 Reject, I-05 Reject |
| I-04 | SSH host key equal to another Host's | Warn |
| N-05 | `status.facts` hostname = `spec.hostname`; `spec.hostname` unique among Hosts (also enforced at enrollment) | mismatch Fixable, duplicate Reject |
| N-08 | cluster level (HostCluster check): pod/service CIDRs vs node subnets of claimed hosts, hub ingress/auth/registry addresses | Reject (HostCluster `EndpointValid=False/CIDROverlap`) |
| N-10 | MTU of the node NIC equal across a cluster's claimed hosts | Warn (event) |
| T-02 | skews of a cluster's CP hosts differ by < 0.5 s | Reject (blocks CP claims and destructive ops, RFC 0004 §6.3) |

#### 8.4.5 Enrollment linkage (`enrollment_controller.go`)

Watches Issued host Enrollments in `matr-hosts` (read-only, exception #4): SSH → bound Host (`status.hostName`) gets `spec.hostID`, `spec.identity` from `reported.host` (only if empty); script → create `Host{name: hostName, hostname, pool, bootstrap.method: Script, hostID, identity}`. Then create `HostTask` `matr-hosts/<name>` `{hostID, epoch: current, sequence: 0}` with an owner-less label `hosts.matrspace.com/host-id`.

#### 8.4.6 `HostAction` (`hostaction_controller.go`)

Validate: Host exists with `uid == hostRef.uid`; `observedGeneration == Host.generation`; `epoch == HubEpoch/current` (both fields); else `Rejected` with reason. Execute by writing Host spec (provider identity):

| Action | Precondition | Host spec change |
|---|---|---|
| `ReleaseReservation` | phase `Reserved` | clear `reservation`; set `reclaim{reason: Released, policy: pool's}` |
| `ConfirmReclaim` | phase `PendingReclaim` or `PendingDecision`; `AgentConnected` | `reclaim.confirmation = <action ref>` |
| `ConfirmRetire` | no claim | if connected: write `Retire` op (origin = action), wait for `Succeeded`, then `disposition: Retired`; if not connected for > 15 min: `disposition: Retired` directly (status message "agent not reached; local cleanup required") |

#### 8.4.7 Reclaim

`reclaim` set and (`policy == AutoWipe` or `confirmation != nil`) and connected → `Reset{semantics: Reclaim}` (origin = Host, or the HostAction); `Succeeded` → clear `reclaim`, clear `lastCluster` only on re-enrollment (kept, RFC 0004 §4.3), host `Available` → keep-ready loop re-stages. `Retain` never wipes.

### 8.5 Machines (`providers/host/controllers/hostmachine_controller.go`, `providers/host/claim/*`; X1-6)

#### 8.5.1 Claim (`claim.Select`)

Inputs: the HostMachine, its owning Machine (owner reference), the CAPI Cluster, the node pool (KCP or MD via Machine labels `cluster.x-k8s.io/control-plane` / `cluster.x-k8s.io/deployment-name` → owner object UID), HostCluster. Gates before selection: cluster not paused (contract pause; condition `Paused`); CAPI Cluster labelled `cluster.matrspace.com/id` without `registration-conflict` (else `ClusterNotRegistered`); not the first CP and `HostCluster` `EndpointReachable != True` → `WaitingForEndpoint`.

Rules, in order (RFC 0004 §4.4): (1) hosts with `reservation.nodePool.uid == pool UID` — only those; if any is still `Reset`ting, wait (`WaitingForReservedHost`). (2) else hosts with pool = `selector.pool`, labels ⊇ `selector.matchLabels`, `disposition: Active`, phase `Available`, `PreflightPassed=True`, staged or stageable. (3) CP Machine → `roles.controlPlane.enabled` and `identityDigest == digest(spec.identity)`. (4) pool `allowedClusters` matches the CAPI Cluster labels, else `PoolNotAllowed`. (5) `lastCluster.uid` ≠ this cluster's UID and pool `reuseAcrossClusters: Reenroll` → skip host, set its `ReuseAllowed=False/ReenrollRequired`. Ties: lowest Host name. Write `Host.spec.claim` (optimistic concurrency; conflict → reselect), `lastCluster`, then `HostMachine.spec.hostRef`. Hosts excluded for 10 min after a claim-time preflight rejection (annotation `hosts.matrspace.com/excluded-until.<host>` on the HostMachine).

#### 8.5.2 Bootstrap sequence (after claim)

1. Claim-time `Preflight{profile, peerProbe: {targets: running CP node IPs, tcpPorts: [2379, 2380, 6443] (CP) or [6443] (worker)}, vipProbe: {address: VIP} (first CP in KubeVIPARP)}` (L-29). `Reject` → clear claim and hostRef, exclude, `HostClaimed=False/PreflightRejected`.
2. Staged version ≠ `Machine.spec.version` → `StageArtifacts`.
3. Wait for `Machine.spec.bootstrap.dataSecretName` (CABPK).
4. Create the bootstrap grant (§8.5.3).
5. `Bootstrap{dataSecret, kubernetesVersion: Machine.spec.version, controlPlane, nodeIP: facts node IP (N-02), kubeVIP (CP + KubeVIPARP: VIP, 6443, interface, image = the canonical kube-vip ref of the release)}` with `preconditions{clusterID, machineUID, nodeName: spec.hostname}`, origin = HostMachine.
6. `Succeeded` → `spec.providerID = matr-host://<hostID>`, `status.addresses`, `status.initialization.provisioned = true`, `BootstrapSucceeded=True`; delete the grant. `Failed`/`Interrupted` → `BootstrapSucceeded=False/<reason>`, grant deleted, no retry (RFC 0004 §5.5; the admin deletes the Machine, which triggers `Reset(Reentry)`).

#### 8.5.3 Bootstrap-data grant (RFC 0004 §5.1, §5.6; RFC 0002 §11.4)

Role and RoleBinding `matr:bootstrap-grant:<Host name>` in `matr-capi-<c>`; labels `cluster.matrspace.com/bootstrap-grant: <hostID>`, `extension.matrspace.com/name: cluster-lifecycle`; annotation `cluster.matrspace.com/bootstrap-grant-expires: <now + 1h, RFC3339>`; rule `{apiGroups: [""], resources: [secrets], verbs: [get], resourceNames: [<dataSecretName>]}`; subject `ServiceAccount matr-hosts/host-<hostID>`. Created only when: claim points to this Machine, HostMachine not provisioned, and for a CP Machine the qualification is valid (RFC 0004 §5.3 three conditions). Deleted on provisioned, claim release, or by the 1 h expiry (`hostregistration` GC, independent).

#### 8.5.4 Deletion (finalizer `hostmachine.infrastructure.cluster.x-k8s.io/host`)

- No `hostRef` and no Host claims it → remove the finalizer (invariant 3).
- A Host claims it but no `hostRef` (half-written claim) → clear the claim, remove the finalizer.
- Bootstrap running → wait for terminal.
- Host connected → `Reset{semantics: Reentry}` with preconditions (origin = HostMachine; issued once, invariant 2) → `Succeeded`: remove the finalizer. The Host keeps its `claim` (phase `Releasing`) until the Machine with `claim.machineUID` is gone — CAPI deletes the Machine only after its InfraMachine is gone, so the HostMachine must not wait for it — and then `HostReconciler` replaces `claim` with `reservation{cluster, nodePool, since: now}` (RFC 0004 §11.1 step 8). `Failed`/`Interrupted` → keep the finalizer, stay `Releasing`, condition and event, no reservation (invariant 1).
- Host not connected → keep the finalizer, Warning event "host unreachable; deletion waits" (no cleanup without the agent, RFC 0004 §11.2 last bullet). If an admin removes the finalizer by hand, the Host controller sees a claim whose HostMachine is gone **without** a `Succeeded` `Reset(Reentry)` from that HostMachine on the `HostTask`, and sets `reclaim{reason: MachineForceRemoved}` → `PendingDecision` (RFC 0004 §4.3).

#### 8.5.5 Reservation expiry

`HostReconciler`, for `Reserved` hosts: node pool object gone (UID) → `releaseAfter = since(pool deleted) + reservationReleaseAfter`, reason `PoolDeleted`; node pool at desired replicas (`status.readyReplicas == spec.replicas`, no Machine with deletionTimestamp, KCP/MD `status.upToDateReplicas == replicas`) → `releaseAfter = since(observed) + reservationReleaseAfter`, reason `ReservationExpired`; at `releaseAfter` → clear reservation, set `reclaim`.

### 8.6 Clusters (`providers/host/controllers/hostcluster_controller.go`, `providers/host/addons/*`, `providers/host/viphandover/*`; X1-7)

#### 8.6.1 Creation checks → `provisioned` (RFC 0004 §9.1)

1. CAPI Cluster (owner reference of HostCluster) labelled `cluster.matrspace.com/id`, no `registration-conflict` → `Registered=True`.
2. Endpoint: host is an IPv4 address or DNS name (no DNS site: IP required when `spec.dns.upstreams` is empty); not equal to any Host node IP, any other HostCluster endpoint, the hub ingress/auth/registry hosts (from `matr-release` and `--hub-addresses` flag fed from install.env); for `KubeVIPARP` inside some pool `spec.network.vipRanges` of the pools the HostMachineTemplates select → `EndpointValid`.
3. N-08 CIDR overlap (§8.4.4).
4. `ExternalLB` → one TCP dial to host:port (timeout `endpointProbeTimeout`).
5. All pass → `spec.controlPlaneEndpoint` unchanged (contract), `status.initialization.provisioned = true`.

#### 8.6.2 Addons over connection (1)

Client: `matr-capi-<c>/<c>-kubeconfig` (`value`), dialing the endpoint. After the first CP is provisioned:

1. **Endpoint probe**: GET `https://<endpoint>/readyz` with `RootCAs` = `<c>-ca` `tls.crt`, `ServerName` = endpoint host → `EndpointReachable` (RFC 0004 §9.1 "首个控制面起来后的检查"); failure keeps other claims blocked.
2. **Cilium**: read `/etc/matr-host-provider/addons/cilium-member.yaml.gz` (ConfigMap `matr-host-provider-addons`, `binaryData`, from the chart), decode, substitute sentinels structurally (table below), SSA every object with field manager `matr-host-provider`, `force: true`. Any sentinel left after substitution → error (`CNIReady=False/RenderError`). Re-applied every 10 min and on HostCluster change (drift).

| Sentinel | Object paths (only these are rewritten) | Value |
|---|---|---|
| `__MATR_K8S_SERVICE_HOST__` | ConfigMap `kube-system/cilium-config` `data[k8s-service-host]` if present; DaemonSet `cilium`, Deployment `cilium-operator`, DaemonSet `cilium-envoy` container env `KUBERNETES_SERVICE_HOST` | endpoint host |
| `64999` (port sentinel, rendered as the string `"64999"`) in the same places (`k8s-service-port`, `KUBERNETES_SERVICE_PORT`) | as above | endpoint port |
| `__MATR_POD_CIDR__` | ConfigMap `cilium-config` `data[cluster-pool-ipv4-cidr]` | CAPI Cluster `clusterNetwork.pods.cidrBlocks[0]` |

   The exact paths are fixed by the generator's verification step (§8.1 step 8) against the real 1.20.5 render; the table above is the expected set, adjusted by that test if the chart places the values elsewhere.
3. **CoreDNS** (L-24): SSA ConfigMap `kube-system/coredns` `data.Corefile` (field manager `matr-host-provider`, force):
   ```
   .:53 {
       errors
       health { lameduck 5s }
       ready
       kubernetes <serviceDomain> in-addr.arpa ip6.arpa { pods insecure; fallthrough in-addr.arpa ip6.arpa; ttl 30 }
       hosts { <ip> <name> …; fallthrough }        # only when spec.dns.hosts is non-empty
       prometheus :9153
       forward . <upstream> …                       # only when spec.dns.upstreams is non-empty
       cache 30
       loop
       reload
       loadbalance
   }
   ```
   KCP reconciles CoreDNS only when its version changes (immutable here, L-19); whether KCP rewrites a provider-managed Corefile in steady state is RFC 0004 §23 V5 and is asserted in Gate A (Corefile digest unchanged after 30 min and after KCP 1→3).
4. **CNIReady=True** (reason `CiliumReady`) when DaemonSet `cilium` `numberReady == desiredNumberScheduled ≥ 1`, Deployment `cilium-operator` available, Deployment `coredns` available, and the Corefile digest matches; otherwise `False` with the missing part. P3.3 reacts to the transition (MC-14 step 3).

#### 8.6.3 Continuous VIP check (RFC 0004 §9.1 last bullet)

- Agent side: a CP host whose state records a kube-vip manifest sends one ARP request for the VIP every 5 min (the same raw-socket code as the N-09 probe) and reports `status.agent.vipProbe{address, responderMAC, time}`.
- Provider side: every 5 min it also reads the kube-vip lease `kube-system/plndr-cp-lock` over connection (1) and records `status.vipHolder{nodeName, mac, observedTime}` (`mac` = the responder MAC reported by any CP host). A responder MAC that is not the node-NIC MAC of a CP host of this cluster → Warning event `ForeignVIPResponder` (RFC 0004 §9.1). The lease holder is what §8.6.4 uses.

#### 8.6.4 VIP handover before planned removal (`providers/host/viphandover`; RFC 0004 §9.3 H-6)

- The provider adds the pre-drain hook annotation `pre-drain.delete.hook.machine.cluster.x-k8s.io/matr-host-provider: vip-handover` to every CP Machine of a `KubeVIPARP` cluster while there are ≥ 2 CP Machines.
- On a CP Machine with `deletionTimestamp` and the hook: if `status.vipHolder.nodeName != node` → remove the annotation. Else `ApplyNodeConfig{kubeVIP: {present: false}}` on that host, then wait until the lease holder is another CP node and the endpoint probe passes, then remove the annotation. Timeout (`vipHandoverTimeout`) or probe failure → `ApplyNodeConfig{kubeVIP: {present: true}}`, keep the hook, Warning event; the Machine stays deleting until an admin acts (RFC 0004 §9.3).
- Single CP left → no hook (nothing to hand over to).

### 8.7 SSH bootstrapper (`providers/host/sshbootstrap/*`; X1-9; RFC 0004 §5.4)

Reconciles Hosts with `bootstrap.method: SSH` and no `hostID`, one at a time per host, with `Host.status.ssh.phase` ∈ `Connecting`, `AwaitingHostKeyConfirmation`, `PreflightRejected`, `Installing`, `Enrolling`, `Enrolled`, `Failed`:

1. Read Secret `matr-host-bootstrap/<credentialsSecretRef.name>` (get only).
2. Dial `address:port` (timeout 10 s); `ssh.ClientConfig.HostKeyCallback` compares `ssh.FingerprintSHA256(key)` to `hostKeyFingerprints`; mismatch → `Failed/HostKeyMismatch`, stop; `acceptOnFirstUse` and none configured → write `status.ssh.observedHostKey`, phase `AwaitingHostKeyConfirmation`, stop until the admin copies it into spec.
3. Resolve the agent artifact: `manifest.LoadVerified(ep, matr-release.manifestDigest, trust.Roots())` (endpoint = `matr-release` registry + CA, credentials from Secret `matr-registry-pull` in its own namespace, XK9) → artifact `host-agent/<version>-amd64` → `stage.ExtractFiles` to memory (size cap 200 MiB) → sha256 must equal the layer annotation `com.matrspace.file.sha256` (P2.11 amendment).
4. Upload over the SSH session (no SFTP): `sudo -n sh -c 'install -d -m 0700 /var/lib/matr-hostagent/bin && cat > /var/lib/matr-hostagent/bin/.upload'` with the binary on stdin, then `sudo -n sha256sum` on the host must match, then rename to `matr-hostagent` (mode 0755). Password sudo: `sudo -S` with the Secret's `sudo-password` on stdin.
5. `sudo …/matr-hostagent preflight --profile Install -o json` → patch `Host.status.preflight` (field manager `matr-host-ssh-bootstrap`). Any `Reject` → `PreflightRejected`, stop.
6. Create the token Secret (`mht1.`, mode ssh, label `hosts.matrspace.com/host: <name>`, `expiresAt = now + 15m`); run `sudo …/matr-hostagent install --hub-url <externalURL> --hub-dial <hub address from --hub-addresses> --ingress-fingerprint <from matr-pki-public> --release-manifest-digest <digest> --token-file -` with the token on stdin. The plaintext token exists only in memory and on the SSH channel (RFC 0002 §11.2 "hub 上不留明文").
7. Wait for the agent's Lease renewal (Host `AgentConnected`). Token expired and not enrolled → new token (only one valid at a time); 2 h total → delete the credential Secret, `Failed/EnrollmentTimeout`.
8. After enrollment: delete the credential Secret; with label `enrollment-only`, remove the matching public key line from `~<user>/.ssh/authorized_keys` before closing; password or non-dedicated key → `status.ssh.rotationRequired: true` and Warning event (RFC 0004 §5.4 "撤销" table). Phase `Enrolled`.

### 8.8 Extension RBAC (`charts/cluster-lifecycle/templates/rbac.yaml`; exceptions in the kernel chart §10.3)

- `matr-host-provider`: `infrastructure.cluster.x-k8s.io` `*`; `cluster.x-k8s.io` clusters/machines/machinesets/machinedeployments get/list/watch, machines patch (hook annotations); `controlplane.cluster.x-k8s.io` kubeadmcontrolplanes get/list/watch; `bootstrap.cluster.x-k8s.io` kubeadmconfigs get/list/watch; events create/patch; `ops.matrspace.com` hubepochs, recoveries get/list/watch; leader-election Lease in its namespace.
- `matr-host-ssh-bootstrap`: `hosts` get/list/watch, `hosts/status` patch; events create; leader Lease; Secret `matr-registry-pull` get in its namespace.
- Generated by controller-gen markers into `config/rbac/host-provider` (existing Makefile target) and copied by the generator.

---

## 9. Host agent (`cmd/matr-hostagent`, `internal/hostagent/**`, `internal/hostops/**`)

### 9.1 Layout on the host

| Path | Mode | Content |
|---|---|---|
| `/usr/local/bin/matr-hostagent` → `/var/lib/matr-hostagent/bin/matr-hostagent` | 0755 root | the verified binary (symlink so `Retire` can remove one file) |
| `/etc/systemd/system/matr-hostagent.service` | 0644 | `Type=simple`, `ExecStart=/usr/local/bin/matr-hostagent run --config /etc/matr-hostagent/config.json`, `Restart=always`, `RestartSec=5`, `After=network-online.target`, no sandboxing (root ops on the host by design, RFC 0004 §5.9) |
| `/etc/matr-hostagent/config.json` | 0600 | §9.2.1 |
| `/var/lib/matr-hostagent/id/{key.pem,cert.pem,pending.key,pending.json}` | 0600, dir 0700 | identity (RFC 0002 §11.2 step 1) |
| `/var/lib/matr-hostagent/state.json` | 0600 | §9.2.2 |
| `/var/lib/matr-hostagent/journal/{000001.log,…}` | 0600 | §9.2.3 |
| `/var/lib/matr-hostagent/manifest.json` | 0600 | install manifest §9.2.4 |
| `/var/lib/matr-hostagent/artifacts/<digest>/` | 0700 | staged files and image layouts (RFC 0004 §7.3 step 4) |
| `/etc/kubernetes/matrspace/` | 0755 | reserved platform config dir (RFC 0004 §15.3; empty in v0.3.0) |

### 9.2 Local state (`internal/hostagent/{config,state,journal,inventory}`; X1-3a)

#### 9.2.1 Config

```go
type Config struct {
    Hub struct{ URL, DialAddress, IngressFingerprint string }         // L-24; fingerprint "sha256:<hex>" of the SPKI (K-53 --ingress-fingerprint)
    ExpectedManifestDigest string                                    // from the install command (§7.6.2)
    HostsEntries []HostsEntry                                        // optional {ip, names}; written by Remediate N-04 only
    RootFingerprintsOverride []string `json:",omitempty"`            // only with build tag matrdevroots (dev keys, P0.8 pattern)
}
```

#### 9.2.2 State file (RFC 0004 §5.8; write = temp file, `fsync`, `rename`, `fsync(dir)`)

```go
type State struct {
    Version int                                // 1
    HostID, HostName string
    TaskUID types.UID                          // baseline task object
    Epoch EpochRef; Released bool              // last seen epoch and whether this host was released for it
    Completed int64                            // last completed sequence for (TaskUID, Epoch)
    InProgress *InProgress                     // {taskUID, epoch, sequence, type, preconditions, startTime}
    Binding *Binding                           // {clusterID, machineUID, nodeName} — set only by Bootstrap success, cleared only by Reset success
    PendingBinding *Binding                    // set at Bootstrap start; Reset accepts preconditions matching Binding or PendingBinding (§9.7.6)
    KubeVIP *KubeVIPConfig                     // present while this host runs kube-vip (VIP probe, handover)
    HighestVersion, PreviousVersion string     // anti-downgrade (RFC 0004 §7.3 step 3; manifest.CheckDowngrade struct)
    Staged *StagedArtifacts
    Baseline *SystemBaseline                   // systemd unit names + loaded module names digest at enrollment (S-06)
}
```
Missing or corrupt → fail closed: only `Preflight` is accepted (no `CollectDiagnostics` in v0.3.0), every other op `Rejected/StateLost`, journal entry, `Host.status.agent` message (RFC 0004 §5.8).

#### 9.2.3 Journal (RFC 0004 §5.8)

JSON lines `{"seq":n,"time":"…","prev":"sha256:<hex>","event":"op.start|op.end|file.write|file.delete|net.rule|binding|identity|reject|truncated","data":{…}}`; `hash_n = sha256(prev ‖ canonical JSON of the record without prev)`. Files rotate at 16 MiB, total cap 256 MiB (oldest dropped, a `truncated` record written). Every record is also written to journald (`SYSLOG_IDENTIFIER=matr-hostagent`). The latest `(seq, hash)` goes to `Host.status.agent.journal` on each heartbeat. Verification helper `journal.Verify(dir, checkpoint)` (support-bundle use is v0.6).

#### 9.2.4 Install manifest (RFC 0004 §5.8, §11.2)

```go
type Item struct {
    Kind     string // File|Dir|SystemdUnit|Sysctl|ModulesLoad|Package|NetIface|NetRule|Mount|HostsBlock|NMConfig|FirewallRule|Image
    Path     string // or unit name, package name, interface pattern, chain name, image ref
    Category string // KubeadmGenerated|EtcdData|KubeletData|CNI|NodeConfig|Runtime|StagedArtifact|PreflightFix|OSPackage|Agent
    Digest   string `json:",omitempty"`
    Op       string // origin: "<type>#<sequence>"
}
```
Cleanup (§9.7.6) deletes only registered items plus what `kubeadm reset` owns (whitelist, design 4.5). The CNI adapter (§9.8) registers Cilium's names as patterns at `Bootstrap` time.

### 9.3 Hub connection and task loop (`internal/hostagent/{hub,agent,tasks}`; X1-3b)

- **Clients**: P2.5's `enroll`, `hubclock`, `hubclient` with `PathPrefix: "/host/v1"`, `Kind: "host"` (XK15), outer TLS pinned to the ingress anchor (RFC 0002 §11.2 step 2), dialer honouring `Hub.DialAddress` with `ServerName` from `Hub.URL` (L-24). Static RESTMapper: `Host`, `HostTask`, `Lease`, `Secret`, `ConfigMap`.
- **Enrollment** (`run` without a certificate): MC-10 enroll state machine with the host facts (§7.4); `Issued` → check the certificate's URI SAN `matr:host:<id>` and the chain to the trust bundle's root → write `cert.pem`; state `HostID`, `HostName`; journal `identity`.
- **Renewal** at half-life (hub clock) via `POST /host/v1/renew`; 403 `CertificateRevoked` → stop executing ops except `Preflight`, keep kubelet/containerd running; 403 `IdentityRemoved` → stop and disable kubelet and containerd, keep data, journal entry (RFC 0004 §5.2 table); `IdentityUnknown` is not produced in v0.3.0.
- **Heartbeat**: PUT Lease `matr-hosts/<name>` every 5 min (`holderIdentity: hostID`, `renewTime`); `GET /host/v1/info` every 60 s and on reconnect; `GET /host/v1/time` every 10 min (skew → `status.agent.clockSkewMillis`); `GET /host/v1/trust` when `trustBundleVersion` grows.
- **Facts**: on start and every 30 min, SSA `Host.status.facts` and `status.agent` (field manager `matr-hostagent`).
- **Task loop** (`tasks.Loop`): watch `HostTask` with `fieldSelector=metadata.name=<name>` (rebuild ≤ 60 min, RFC 0002 §11.5). For each event, `Admit(task, state, info)`:

| Check (in order) | Result |
|---|---|
| `spec.hostID != state.HostID` | `Rejected/InvalidParameters` |
| `task.UID != state.TaskUID` (first time after enrollment: baseline = (UID, current epoch, 0)) | `Rejected/TaskUIDChanged`, journal + event |
| `spec.epoch != state.Epoch` (either field) | not released for the new epoch (`info.release`) → `Rejected/EpochChanged` except `Preflight`; released → reset baseline (UID, new epoch, 0) and continue |
| `spec.sequence <= state.Completed` | `Rejected/SequenceRegressed` (once per sequence) |
| `deadline` passed (hub clock) | `Rejected/DeadlineExceeded` |
| unknown type, unknown field, member mismatch (strict decode) | `Rejected/Unsupported` or `InvalidParameters` |
| state lost | only `Preflight` |
| preconditions (ops bound to a cluster) ≠ `Binding` (`Reset` also accepts `PendingBinding`; `Bootstrap` instead requires no `Binding` and `machineUID` = `Host.spec.claim.machineUID`, §9.7.4) | `Rejected/Stale` |

  Admitted → write `InProgress`, journal `op.start`, status `current{phase: Running}`; run the op; write `Completed = sequence`, clear `InProgress`, journal `op.end` (argument SHA-256, result summary), status `completed`, `current{phase: Succeeded|Failed}`, messages ≤ 10. On start with `InProgress` set: per RFC 0004 §5.5 "中断后的处理" — `Preflight`, `Remediate`, `StageArtifacts`, `ApplyNodeConfig` rerun from the start; `Reset(Reentry)` re-checks preconditions and epoch, then reruns (idempotent); `Bootstrap`, `Reset(Reclaim)` → `Interrupted`, no rerun; `Retire` re-checks and continues.

### 9.4 Preflight catalogue (`internal/hostops/preflight/*`; X1-2; RFC 0004 §6.2)

```go
type Profile string // Install | ControlPlane | Hub (matrctl, later)
type Env struct {
    FS fs.FS; Root string; Exec Runner; Now func() time.Time; OSRelease OSInfo; Hub HubProbe /* TLS dial, registry dial */
    Params Params // node IP override, declared storage, staged kubelet path, peer probe, VIP probe, release manifest (osrepo list, tested minors)
}
type Check interface{ ID() string; Profiles() []Profile; Run(ctx context.Context, e *Env) Result }
func Catalogue() []Check                    // ordered, stable IDs; unit test asserts the ID set equals RFC 0004 §6.2 host-local IDs
func Run(ctx context.Context, e *Env, p Profile) []Result
```
Every check is testable against a fake root filesystem and a fake `Runner`. Host-local checks (hub-side ones are §8.4.4):

| ID | Implementation | Disposition |
|---|---|---|
| K-01 | `statfs("/sys/fs/cgroup").Type == CGROUP2_SUPER_MAGIC` | Reject (guidance: kernel parameter) |
| K-02 | `uname -r` ≥ 5.10 (version compare; T-2, Cilium adapter value) | Reject |
| K-03 | EL10 only: CPU flags for x86-64-v3 (`avx2 bmi1 bmi2 fma movbe f16c lzcnt`) | Reject |
| K-04 | Cilium adapter config list (§9.8): `/boot/config-$(uname -r)` or `/proc/config.gz` `=y\|=m`; loadable via `modules.dep`/`modules.builtin`; loaded via `/proc/modules`; plus `overlay`, `br_netfilter` (kubeadm) | loadable-not-loaded Fixable; absent Reject (EL: `kernel-modules-extra` guidance); socket-LB group Warn |
| K-05 | `/proc/sys/net/ipv4/ip_forward`, `net/bridge/bridge-nf-call-iptables`, `…-ip6tables` = 1 | Fixable |
| K-06 | EL: `rpm -q kernel-modules-extra-$(uname -r)` when K-04 needs it | Reject with guidance |
| O-01 | `/etc/os-release` (`ID`, `VERSION_ID`) against design 7.2 table; out-of-matrix → `allowOutOfMatrix` | tier 1/2 Pass; best-effort Warn; unsupported Reject; out-of-matrix Reject or Warn |
| O-02 | EL minor ∈ the two tested minors (from the manifest's osrepo variants) | Warn |
| O-03 | a needed package (any Fixable needing packages) and no `osrepo` artifact for (distro, versionID) in the verified manifest | Reject |
| O-04 | vendor keyring from the manifest's `OSRepo.vendorKeyring` exists; EL `gpgcheck` not globally disabled | Reject |
| O-05 | `/proc/1/comm == systemd` | Reject |
| S-01 | `losetup`, `mount`, `cp`, `iptables`, `ip`, `tc` in PATH (L-16) | Fixable (osrepo) |
| S-02 | staged `kubelet --version` executes (after `StageArtifacts`; before → `Skipped`) | Reject |
| S-03 | kubelet unit active and not ours; `/etc/kubernetes`, `/var/lib/kubelet`, `/var/lib/etcd` non-empty and not in the install manifest; 6443/10250/2379 listening by a non-platform process | Reject |
| S-04 | `/run/docker.sock`, `/var/run/crio/crio.sock`, a containerd socket not from our unit | occupying Reject; present Warn |
| S-05 | install manifest vs reality (files exist with digests) | Warn |
| S-06 | systemd units and loaded modules vs `Baseline` minus manifest; files in `/etc/kubernetes/manifests/` not in the manifest | Warn (lists the diff) |
| C-01 | `/proc/swaps` empty | Fixable (`swapoff -a`, comment fstab swap lines, mask `*.swap` units) |
| C-02 | EL: `/sys/fs/selinux/enforce`; `rpm -q container-selinux` | missing package Fixable; disabled Warn |
| C-03 | firewalld active → each N-06 port `firewall-cmd --query-port`; ufw active → `ufw status`; nftables-only hosts with a drop input policy → rules accepting the ports | Fixable (firewalld zone service `matrspace`, ufw rules, nft table `inet matrspace`; registered) |
| C-04 | NetworkManager active → unmanaged config covers `cilium_*`, `lxc*` | Fixable (`/etc/NetworkManager/conf.d/90-matrspace.conf`) |
| C-05 | `HTTP_PROXY` etc. in `/etc/environment` or systemd `DefaultEnvironment` without `NO_PROXY` coverage | Warn |
| N-01 | default route exists | info only (Pass with reason) |
| N-02 | `Host.spec.network.nodeIP` present on an interface, else the source address of the route to `Hub.DialAddress` | none Reject; DHCP lease not static Warn |
| N-03 | TLS dial to the hub with the pinned anchor + server intermediates | Reject |
| N-04 | registry host and endpoint host resolve (or are IPs) | Fixable with `HostsEntries` (managed `/etc/hosts` block) |
| N-05 | hostname is a lowercase DNS-1123 label and equals `spec.hostname` | Fixable (`hostnamectl set-hostname`) |
| N-06 | listening sockets (`/proc/net/{tcp,tcp6,udp}`) on 6443, 2379–2380, 10250, 10257, 10259 (CP), 30000–32767, 8472/udp, 4240/tcp | Reject |
| N-07 | `peerProbe`: TCP connect to each target port, 3 s | worker Warn; CP to CP 2379/2380 Reject |
| N-09 | `vipProbe`: ARP request on the node NIC (raw `AF_PACKET` via `golang.org/x/sys/unix`), 3 tries; VIP in the node NIC's subnet | answered Reject; other subnet Reject |
| N-11 | TLS dial to the registry with the platform root, `GET /v2/` expects 401 | Reject |
| I-01 | `/etc/machine-id` non-empty (uniqueness hub-side) | empty Fixable (`systemd-machine-id-setup`) |
| T-01 | skew from the last `/host/v1/time` | 0.5–5 s Warn; ≥ 5 s Reject (Fixable only with `time.source: Site`) |
| T-03 | `timedatectl show -p NTPSynchronized` or `chronyc tracking` | Warn |
| D-01 | per filesystem (L-15) | below floor Reject; below 2× Warn |
| D-02 | mount options of those filesystems: not `ro`, not `noexec` | Reject |
| D-03 | functional overlay mount in a temp dir under the containerd root | Reject |
| D-04 | declared `dataPaths`: exist; not `/`, `/etc`, `/usr`, `/var`, `/boot`, `/home`; containerd/kubelet/etcd paths are standard or mount points | Reject |
| D-05 | CP: 100 × 8 KiB write + `fdatasync` in the etcd dir, P99 < 10 ms | Warn |
| R-01 | `/proc/meminfo` ≥ 2 GiB; CP: ≥ 2 CPUs | Reject |

`matr-hostagent preflight [--profile P] [-o text|json]` prints the same results; exit 1 when any `Reject`.

### 9.5 Remediation (`internal/hostops/remedy/*`; X1-2)

One function per fixable ID, idempotent, registering every change in the install manifest under category `PreflightFix` (kept by reentry and reclaim, RFC 0004 §11.2): `K-04` (`modprobe` + `/etc/modules-load.d/90-matrspace.conf`), `K-05` (`/etc/sysctl.d/90-matrspace.conf` + `sysctl --system`), `C-01`, `C-02` (package), `C-03`, `C-04`, `S-01` (packages), `N-04` (hosts block between `# BEGIN matrspace-managed` / `# END matrspace-managed`), `N-05`, `I-01`, `T-01` (`Site`: chrony or timesyncd config with `servers`, `makestep` disabled after first sync, RFC 0004 §6.3), plus L-17's opt-in `C-02:permissive`, `C-03:disable`.

Packages: `stage.ExtractOSRepo` of the requested osrepo artifact into `/var/lib/matrspace/osrepo/<id>`; EL: temporary repo file (`gpgcheck=1`, vendor key) + `dnf --disablerepo='*' --enablerepo=matrspace-osrepo install -y`; Debian/Ubuntu: `deb [signed-by=<vendor keyring> check-valid-until=no] file:…` + `apt-get -o Dir::Etc::sourcelist=… install -y` (SC §9.4); temporary files removed after. Package names per (distro, fix) in `internal/hostops/remedy/packages.go`:

| Fix | Ubuntu 24.04 / Debian 13 | Rocky 9 / Alma 9 |
|---|---|---|
| S-01 iptables | `iptables` | `iptables-nft` |
| S-01 ip, tc | `iproute2` | `iproute`, `iproute-tc` |
| C-02 | — | `container-selinux` |
| T-01/T-03 (Site) | `chrony` | `chrony` |

X1-10 appends these to the osrepo lists of P2.11 (append-only).

### 9.6 Bootstrap: CABPK adapter, kubeadm, kube-vip (`internal/hostops/{kubeadm,kubevip}`; X1-5a)

**Adapter** `kubeadm.ParseCloudConfig(value []byte, format string, opts AdapterOptions) (*Plan, error)` (RFC 0004 §5.6):
1. `format == "cloud-config"` else reject (ignition rejected).
2. Top-level keys ⊆ {`write_files`, `runcmd`} (`bootcmd` only when `allowCustomCommands`, never in v0.3.0); any other key (`ntp`, `users`, `disk_setup`, `fs_setup`, `mounts`, …) → reject.
3. `write_files` entries: keys ⊆ {`path`, `owner`, `permissions`, `content`, `encoding`, `append`, `defer`} (`defer` accepted and ignored: v1.15 "write_files defer support", F-1; files are written before kubeadm in any case); paths must be in the RFC table (`/run/kubeadm/kubeadm.yaml`, `/run/kubeadm/kubeadm-join-config.yaml`, `/run/cluster-api/placeholder`, `/etc/kubernetes/pki/{ca,etcd/ca,front-proxy-ca}.{crt,key}`, `/etc/kubernetes/pki/sa.{pub,key}`); external etcd paths rejected; forbidden prefixes `/etc/kubernetes/manifests/`, `/etc/kubernetes/matrspace/` always rejected. `encoding` ∈ {"", `b64`, `base64`, `gz+b64`}.
4. `runcmd` exactly one entry matching `^kubeadm (init --config /run/kubeadm/kubeadm.yaml|join --config /run/kubeadm/kubeadm-join-config.yaml)( --v=\d+)? && echo success > /run/cluster-api/bootstrap-success\.complete$`; never executed (rule 5).
5. Template headers (`## template: jinja`) ignored; no rendering.

**Constraints** on the parsed kubeadm documents (`kubeadm.k8s.io/v1beta4`, parsed as unstructured, unknown kinds rejected): `imageRepository == registry.k8s.io` (L-4); `etcd.local.imageTag` empty or the tuple value; `etcd.external` absent; `apiServer/controllerManager/scheduler.extraArgs` names ⊆ allowlist (empty in v0.3.0 except names the golden CABPK output proves KCP adds); `extraVolumes` absent; `skipPhases` of init contains `addon/kube-proxy`.

**Deterministic completion** (only empty fields; a different explicit value → reject): `nodeRegistration.name = Host.spec.hostname`; `kubeletExtraArgs` `node-ip`, `provider-id = matr-host://<hostID>`, node labels/taints from `nodeAttributes` (kubelet-settable only); `localAPIEndpoint.advertiseAddress` and join `controlPlane.localAPIEndpoint.advertiseAddress` = node IP; `nodeRegistration.imagePullPolicy = Never` (L-25); `nodeRegistration.criSocket = unix:///run/containerd/containerd.sock`.

**Golden tests**: three captured CABPK v1.15.0 outputs (init CP, join CP, join worker) produced by `test/lifecycle/capture-cabpk` on a kind hub with the chart installed (§13.3); regenerated when the CAPI minor changes.

**Execution** (`kubeadm.Run`): write files (modes, owner root), record in the manifest; for an init CP in `KubeVIPARP`, write `/etc/kubernetes/manifests/kube-vip.yaml` referencing `super-admin.conf` (RFC 0004 §9.3 step 1); run `/usr/local/bin/kubeadm init|join --config <completed file> --ignore-preflight-errors=<L-25 list> --v=2` with a 20 min timeout; init: rewrite the manifest to `admin.conf`, wait ≤ 120 s until the VIP answers `readyz` locally or another node holds the lease (step 2); CP join: write the `admin.conf` manifest after join (L-9); write `/run/cluster-api/bootstrap-success.complete`; set `Binding`.

**kube-vip manifest** (`internal/hostops/kubevip/manifest.go`, port of spike `manifests/kube-vip.yaml`): Pod `kube-system/kube-vip`, image from the op (canonical `ghcr.io/kube-vip/kube-vip:v1.3.2`, `imagePullPolicy: IfNotPresent`), args `manager`, env `vip_arp=true`, `port`, `vip_nodename` (fieldRef), `vip_interface`, `vip_subnet=32`, `cp_enable=true`, `cp_namespace=kube-system`, `vip_leaderelection=true`, `vip_leasename=plndr-cp-lock`, `vip_leaseduration=15`, `vip_renewdeadline=10`, `vip_retryperiod=2`, `address`; capabilities `NET_ADMIN`, `NET_RAW`, drop ALL; `hostNetwork: true`; `hostAliases` `kubernetes → 127.0.0.1`; `hostPath` `File` type for the kubeconfig (prevents directory creation). No `prometheus_server` (port not in N-06).

### 9.7 Other operations (`internal/hostagent/ops/*`, `internal/hostops/{runtime,cleanup}`; X1-3b, X1-5b)

#### 9.7.1 `Preflight` — runs §9.4 with the op's profile and probes; SSA `Host.status.preflight`.

#### 9.7.2 `Remediate` — fixes ⊆ the op list ∩ `Host.spec.preflight.allowedFixes` read through the hub proxy (double check); §9.5.

#### 9.7.3 `StageArtifacts` (RFC 0004 §7.3, §7.4; L-28)

1. Read `matr-platform/matr-release` and `matr-registry-reader` through the hub proxy (L-23); build `oci.Endpoint{Registry, Prefix, CAPool: registryCA, Credential}`.
2. `manifest.LoadVerified(ep, op.releaseManifestDigest, trust.Roots())`; first time: must equal `ExpectedManifestDigest`; `manifest.CheckDowngrade(state.HighestVersion, m.Version)` (no `--allow-downgrade` from the hub; local only via `matr-hostagent allow-downgrade`, RFC 0004 §7.3 step 3).
3. Each artifact name must exist in the manifest with kind `host-binaries` or `host-images` (digests come only from the manifest, RFC 0004 §5.5).
4. `host-binaries`: `stage.ExtractFiles` → `artifacts/<digest>/`; install via `hostops/runtime.Install(dir)`: `/usr/local/bin/{kubeadm,kubelet,kubectl,crictl,runc}`, `/usr/local/bin/containerd*` and `ctr`, `/opt/cni/bin/*`; `/etc/containerd/config.toml` (systemd cgroup, `sandbox = registry.k8s.io/pause:<tuple>`, `config_path = /etc/containerd/certs.d`), `containerd.service`, `kubelet.service` + `10-kubeadm.conf` (ported from the alpha `install.sh`); `systemctl enable --now containerd`, `systemctl enable kubelet`; each file registered with digest.
5. `host-images`: `stage.StageImages(ctx, ep, m, name, artifacts/<digest>)` → `hostops.ImportImages(ctx, layout, refs, ImportOptions{Pin: true})` (L-26 double names) → post-check `crictl images -o json` `pinned: true` for every ref.
6. Re-verify digests of installed files before each `Bootstrap` (RFC 0004 §7.3 step 5).
7. `state.Staged`, `Host.status.agent.staged`, `HighestVersion`; keep current and target only (RFC 0004 §7.3 step 4).

#### 9.7.4 `Bootstrap` — §9.6; preconditions: no `Binding`, op `machineUID` = claim (from `Host` read through the hub proxy); records `PendingBinding` first; GETs the data Secret through `/host/v1/hub/api/v1/namespaces/<ns>/secrets/<name>`; status steps `FetchData`, `Validate`, `WriteFiles`, `KubeVIP`, `Kubeadm`, `Finalize`.

#### 9.7.5 `ApplyNodeConfig` — `kubeVIP.present=false` → move the manifest to `artifacts/kube-vip.removed` and wait until kubelet removes the mirror Pod; `true` → restore; `registryHost` (Batch 5, XK21) → `/etc/containerd/certs.d/<registry>/hosts.toml` + `ca.crt` (SC §12.3 format), registered as `NodeConfig`.

#### 9.7.6 `Reset` (RFC 0004 §11.2; port of spike cleanup v4 restricted to the whitelist)

Order: `crictl rmp -fa` (60 s) → `kubeadm reset -f --cleanup-tmp-dir` → `systemctl stop kubelet` → kill/remove remaining `k8s.io` containers → network namespaces `cni-*`, `cilium-*` → tc filters with `cil_`/`cilium` and XDP programs on all links → `/sys/fs/bpf/tc/globals/cilium_*`, `/sys/fs/bpf/cilium` → unmount `/run/cilium/cgroupv2` (≤ 5 tries; keep `/run/cilium` if it stays mounted) → `ip rule del pref 9`, `pref 10`; flush route tables 2004, 2005 → delete links `cilium_*`, `lxc*` → VIP addresses: any `<VIP>/32` from `state.KubeVIP` on any link (F-8) → `/var/run/cilium`, `/var/lib/cilium`, `/opt/cni/bin/cilium-cni`, `/etc/sysctl.d/99-zzz-override_cilium.conf`, CNI configs registered under `/etc/cni/net.d/` (only files Cilium wrote: `05-cilium.conflist` and `*.cilium_bak`, from the adapter) → iptables (both `iptables-nft` and `-legacy` when present): delete chains `CILIUM_*` and the jump rules to them, and kubelet chains `KUBE-FIREWALL`, `KUBE-KUBELET-CANARY` if present; never flush whole tables (RFC 0004 §11.2 whitelist) → `/etc/kubernetes` (except `matrspace/`), `/var/lib/kubelet` (except declared local-volume paths), `/var/lib/etcd`, `/run/kubeadm`, `/run/cluster-api` → `systemctl restart containerd`.
`Reclaim` additionally: images (`ctr -n k8s.io images rm` for every `Image` item), staged artifacts, declared `LocalVolume` directories' contents (after the D-04 re-check, RFC 0004 §11.2 "路径校验"). Never: `PreflightFix` and `OSPackage` items, agent, identity, journal.
Success → clear `Binding`, `PendingBinding`, `KubeVIP`; residue scan (`cleanup.Residue()`, port of `host/hostcheck.sh` Cilium/kubeadm sections) must be empty, else `Failed` with the list.

#### 9.7.7 `Retire` — report `Succeeded` with message "retiring", then disable and remove the unit and binary, shred `id/*.pem`, keep journal and state (state marked `retired`), exit; data untouched (RFC 0004 §5.2).

### 9.8 CNI adapter (`internal/hostops/cni/cilium`; X1-5a; RFC 0004 §10 adapter table)

```go
type Adapter interface {
    KernelMin() string; KernelConfig() []ConfigGroup /* Base, iptables masquerade, tunnel/routing, L7/FQDN, socket-LB (warn) */
    Sysctls() map[string]string; Ports() []Port /* 8472/udp, 4240/tcp */; NMUnmanaged() []string /* interface-name:cilium_*, interface-name:lxc* */
    CleanupNames() CleanupSpec /* §9.7.6 Cilium items */; HostBinaries() []string /* none */
}
```
Values are the RFC 0004 §10 / App. A #30 lists for Cilium 1.20.x; a unit test pins them.

### 9.9 `matr-hostagent install` (X1-3b)

`install --hub-url U [--hub-dial A] --ingress-fingerprint F --release-manifest-digest D (--token-file F|-)`: requires root; refuses if `/var/lib/matr-hostagent/id/cert.pem` exists (already enrolled; re-enrollment = L-12); copies itself to `/var/lib/matr-hostagent/bin/`, writes config, unit, state baseline (S-06 baseline), token to `id/token` (0600, deleted after enrollment); `systemctl enable --now matr-hostagent`; waits ≤ 60 s for the first enrollment request and prints the Enrollment name. Prints the root fingerprints it embeds (K-53).

### 9.10 Build

`matr-hostagent` is a static `CGO_ENABLED=0` binary (existing Makefile `BINARIES`); imports `providers/host/api/v1alpha1`, `internal/hostops/**`, `internal/hostagent/**`, `internal/supplychain/{oci,manifest,stage,trust,sigverify}`, `internal/agent/{enroll,hubclock,hubclient}`. depguard (XK16 allowlist) gains a row: `internal/hostagent/**` may not import `internal/gateway/**` or `internal/controllers/**`.

---

## 10. RBAC, admission policies, chart values

### 10.1 Namespaces (kernel `lifecycle-hosts.yaml`, when `lifecycle.enabled`)

`matr-hosts`, `matr-host-bootstrap` (labels `matrspace.com/protected: "true"`, PSA `restricted`; listed in the manifest's `policy.protectedNamespaces`, RFC 0004 §21, RFC 0001 §14). `matr-ext-cluster-lifecycle` is created by `helmx.EnsureNamespace` (XK10). `matr-capi-<c>` by `matrctl host prepare-cluster`.

### 10.2 Kernel identities (kernel `lifecycle-hosts.yaml`; flags via P3.C/XC.5)

| Identity | Rules |
|---|---|
| `matr-platform/matr-controller-manager` (hostregistration, lifecycle) | ClusterRole `matr:controller-manager:hosts`: `hosts` get/list/watch, `hosts/status` update/patch; `hosttasks` get/list/watch, `hosttasks/status` update/patch (anti-escalation for the per-host Roles); `clusterroles`, `clusterrolebindings` create/get/list/watch/delete (VAP R1); `roles`, `rolebindings` list/watch/delete (grant GC, label-selected); `clusters.cluster.x-k8s.io` get/list/watch/patch; `namespaces` patch/delete (VAP R2). Role in `matr-hosts`: `enrollments`, `enrollments/status` get/list/watch/update/patch; `serviceaccounts`, `secrets`, `leases`, `roles`, `rolebindings` create/get/list/watch/update/delete; `serviceaccounts/token` create. Role in `matr-registration`: `secrets` get/list/watch/update/delete. Role `matr:controller-manager:pki` (P1.1) includes `matr-ca-host` |
| `matr-platform/matr-apiserver` (host plane) | ClusterRole `matr:apiserver:hosts`: `hosts` get/list/watch; `hostpools` get. Role in `matr-hosts`: `enrollments` create/get/list/watch, `enrollments/status` patch (`firstSeenTime`). Role in `matr-registration`: `secrets` create (host tokens, script mode). `configmaps` get `[matr-release]` in `matr-platform`. Per-host `matr:gateway-token:<id>` (§7.2) |
| group `system:serviceaccounts:matr-hosts` | Role/RoleBinding `matr-platform/matr:hosts:release-read`: `secrets` get `[matr-registry-reader]`, `configmaps` get `[matr-release, matr-pki-public]` (L-23) |

### 10.3 Extension exceptions (kernel `lifecycle-exceptions.yaml`; RFC 0004 §17.7 table; L-8)

| # | Grant | Identity |
|---|---|---|
| 1 | ClusterRole `matr:ext:cluster-lifecycle:secrets-read`: `secrets` get/list/watch cluster-wide (upstream CAPI needs it; provider needs `get` for `<c>-kubeconfig`, `<c>-ca`, bootstrap data to create grants) | `capi-manager`, `capi-kubeadm-bootstrap-manager`, `capi-kubeadm-control-plane-manager`, `matr-host-provider` |
| 1w | upstream Secret writes are allowed only in `matr-capi-*` (VAP X1 below) | CAPI identities |
| 2 | ClusterRole `matr:ext:cluster-lifecycle:grants`: `roles`, `rolebindings` create/get/list/watch/delete (VAP X2) | `matr-host-provider` |
| 4 | Role `matr-hosts/matr:ext:host-provider`: `hosttasks` (`infrastructure.cluster.x-k8s.io`) create/get/list/watch/update/patch/delete, `leases` get/list/watch, `enrollments` get/list/watch | `matr-host-provider` |
| 5 | Role `matr-host-bootstrap/matr:ext:ssh-bootstrap`: `secrets` get, delete (no list) | `matr-host-ssh-bootstrap` |
| 6 | ClusterRole read of `hubepochs`, `recoveries` (`ops.matrspace.com`) | `matr-host-provider` |
| 8 | Role `matr-registration/matr:ext:ssh-bootstrap`: `secrets` create (VAP X3) | `matr-host-ssh-bootstrap` |
| — | Role `matr-platform/matr:ext:cluster-lifecycle:public`: `configmaps` get `[matr-release, matr-pki-public]` | `matr-host-provider`, `matr-host-ssh-bootstrap` |

Exception 7 (egress) is not enforced in phase 1 (RFC 0003 §7.3 not applied, RFC 0004 §17.2 step 7 last bullet).

### 10.4 Admission policies (VAP + binding, CEL, `failurePolicy: Fail`)

Kernel (`lifecycle-hosts.yaml`, `lifecycle-exceptions.yaml`):

| Name | Rule |
|---|---|
| H1 `matr-host-identity-status` | requests by `system:serviceaccount:matr-hosts:host-*` on `hosts/status`: `object.status` equals `oldObject.status` outside `agent`, `facts`, `preflight` (RFC 0002 §11.4 "只能写自己对象的 status"); on `hosttasks/status`: `status.completed.taskUID == object.metadata.uid` when set |
| H2 `matr-host-lease-holder` | UPDATE of `leases` in `matr-hosts` by `host-*`: `object.spec.holderIdentity == request.userInfo.username.split(':')[3].substring(5)` (RFC 0002 §11.4) |
| H3 `matr-hosts-writers` | CREATE/UPDATE/DELETE of `serviceaccounts`, `secrets`, `roles`, `rolebindings` in `matr-hosts` only by `matr-controller-manager` |
| H4 `matr-host-bootstrap-writers` | `secrets` in `matr-host-bootstrap`: CREATE/UPDATE only by `system:masters` (admin kubeconfig, L-11); DELETE by `system:masters` or `matr-host-ssh-bootstrap` |
| H5 `matr-host-enrollment-decision` | `enrollments` in `matr-hosts`: `spec.decision` may change from `Pending` only by `matr-controller-manager` (SSH and `Automatic`) or `system:masters` (`Manual`, L-11) |
| R1 `matr-host-identity-rbac` | `clusterroles`/`clusterrolebindings` written by `matr-controller-manager` must be named `matr:host:*` and labelled `cluster.matrspace.com/host-identity`; rules only `hosts`, `hosts/status` with exactly one `resourceNames` |
| R2 `matr-capi-namespace-delete` | DELETE `namespaces` by `matr-controller-manager` only for `matr-capi-*` with label `lifecycle.matrspace.com/managed: "true"` |
| X1 `matr-capi-secret-writes` | `secrets` CREATE/UPDATE/DELETE by the three CAPI identities only in namespaces `matr-capi-*` (RFC 0004 §17.7 exception 1 "写入另由 hub 准入策略限定") |
| X2 `matr-bootstrap-grant-shape` | `roles`/`rolebindings` by `matr-host-provider`: namespace `matr-capi-*`; Role has exactly one rule `{apiGroups:[""], resources:["secrets"], verbs:["get"], resourceNames: size 1}`; label `cluster.matrspace.com/bootstrap-grant` and annotation `cluster.matrspace.com/bootstrap-grant-expires` present; RoleBinding has exactly one subject, a ServiceAccount in `matr-hosts` named `host-*`, and `roleRef` to a Role of the same name (exceptions 2, 3) |
| X3 `matr-host-token-create` | `secrets` CREATE in `matr-registration` by `matr-host-ssh-bootstrap`: type `matrspace.com/host-enrollment-token`, name `ht-*`, labels `registration.matrspace.com/kind: host`, `hosts.matrspace.com/mode: ssh`, `hosts.matrspace.com/host` present |
| A1 `matr-access-label-writers` | label keys with prefix `access.lifecycle.matrspace.com/`: on platform `clusters.cluster.matrspace.com` only `system:masters`/platform-admin group may add/change/remove; on `clusters.cluster.x-k8s.io` and namespaces `matr-capi-*` only `matr-controller-manager` (RFC 0004 §4.1) |

Extension (`charts/cluster-lifecycle/templates/admission.yaml`; own API groups only, RFC 0003 §7.2):

| Name | Rule |
|---|---|
| P1 `matr-host-provider-fields` | `hosts` UPDATE: `spec.{hostID, identity, claim, reservation, reclaim, lastCluster}` change only by `matr-host-provider`; `spec.disposition` to `Retired` only by `matr-host-provider`; `spec.pool`, `spec.storage` unchanged while claim/reservation/reclaim set; `spec.roles.controlPlane`: set `enabled=true` only when `spec.identity` set; provider may only clear `enabled`; no change of `roles.controlPlane` while claimed by a CP Machine except clearing by the provider (RFC 0004 §5.3) |
| P2 `matr-hosttask-writer` | `hosttasks` CREATE/UPDATE/DELETE (main resource) only by `matr-host-provider` (RFC 0004 §5.5) |
| P3 `matr-hostpool-selector` | `allowedClusters` keys (matchLabels and matchExpressions) start with `access.lifecycle.matrspace.com/` (RFC 0004 §4.4) |
| P4 `matr-hostaction-create` | `hostactions` CREATE by `system:masters` only (L-11); spec immutable |
| P5 `matr-hostcluster-fields` | `controlPlaneEndpoint`, `endpointMode` immutable; `time.source != Hub`; `endpointMode.type != KubeVIPBGP` (also CEL) |
| P6 `matr-templates-immutable` | `hostmachinetemplates.spec`, `kubeadmconfigtemplates.spec`, `kubeadmcontrolplanetemplates.spec` immutable (RFC 0004 §4.5) |
| P7 `matr-kubeadm-config` | `kubeadmcontrolplanes`, `kubeadmconfigtemplates`, `kubeadmconfigs` (user writes; CAPI identities exempt for `kubeadmconfigs`): no `format: ignition`, `users`, `ntp`, `diskSetup`, `mounts`, `preKubeadmCommands`, `postKubeadmCommands`, `bootCommands`, `files`; `clusterConfiguration.imageRepository` ∈ {"", `registry.k8s.io`}; `etcd.external` absent; `etcd.local.imageTag` ∈ {"", tuple value from chart value `kubeadm.etcdImageTag`}; `extraArgs`/`extraVolumes` per the §9.6 allowlist (RFC 0004 §5.6 hub side) |
| P8 `matr-kcp-offline` | KCP CREATE: annotation `controlplane.cluster.x-k8s.io/skip-kube-proxy` present and `initConfiguration.skipPhases` contains `addon/kube-proxy` (L-25) |
| P9 `matr-scale-only` | KCP and MD UPDATE by non-CAPI identities: everything except `spec.replicas` and `metadata` unchanged (L-19) |
| P10 `matr-capi-cluster-placement` | `clusters.cluster.x-k8s.io` CREATE only in namespaces `matr-capi-*` and `metadata.name == namespace.substring(10)` (RFC 0004 §4.1) |

Tests: §13.2 admission matrix (every policy × allowed identity × denied identity × CREATE/UPDATE).

### 10.5 Kernel chart values and flags (rows for P3.C / XC.5)

```yaml
lifecycle:
  enabled: false                 # XI.5 sets true when it installs cluster-lifecycle
  hostCertificateValidity: 720h
  bootstrapGrantTTL: 1h
  hostSSHTokenTTL: 15m
  hubAddresses: []               # IPs/names of hub ingress, auth, registry (from install.env); used by the provider's endpoint check (§8.6.1)
```
`apiserver-deployment.yaml`: `--host-plane={{ .Values.lifecycle.enabled }}`. `controller-manager-deployment.yaml`: `--host-registration`, `--host-certificate-validity`, `--bootstrap-grant-ttl`, `--host-ssh-token-ttl`. Templates `lifecycle-hosts.yaml` and `lifecycle-exceptions.yaml` render only when enabled. The extension's `provider.hubAddresses` gets the same list through `matrctl hub extension install --set cluster-lifecycle.provider.hubAddresses=…` (XI.5).

---

## 11. Release artifacts and install integration

### 11.1 Release pipeline additions (X1-10, Batch 4; append-only rows, plan §12.2.5)

| File | Rows |
|---|---|
| `hack/release/versions.env` | `CLUSTER_API_VERSION=v1.15.0`, `KUBE_VIP_VERSION=v1.3.2`; `ETCD_IMAGE_TAG=3.6.17-0` (value change; P3.8 or X1-10) |
| `hack/release/images.lock` (5 columns, SC §4.3) | `registry.k8s.io/cluster-api/cluster-api-controller:v1.15.0 … base hub-extension:cluster-lifecycle`; same for `kubeadm-bootstrap-controller`, `kubeadm-control-plane-controller`; `ghcr.io/kube-vip/kube-vip:v1.3.2 … base member-system`; `registry.k8s.io/etcd:3.6.17-0 … base hub-system,member-system` (replaces 3.6.8-0); `registry.matrspace.invalid/matrspace/matr-host-provider:<v>` (own image, `hub-extension:cluster-lifecycle`) |
| `hack/release/upstream.sha256` | the three CAPI component YAMLs; kube-vip LICENSE; cluster-api LICENSE |
| `hack/release/components.yaml` | `{name: cluster-lifecycle, side: hub, bootstrap: true, chartDir: charts/cluster-lifecycle, podSecurity: restricted, priority: 10, roles: [hub-extension:cluster-lifecycle]}` (field names per X3-W4) |
| `hack/release/osrepo/*` (P2.11 lists) | §9.5 package table, per distro |
| `hack/tools/release/**` | `host-agent/<v>-amd64` artifact from `bin/matr-hostagent` (file layer with `com.matrspace.file.sha256`), plain `bin/matr-hostagent` in the package and the inner `SHA256SUMS` (if P2.11 did not take it); `make lifecycle-chart` before chart packaging; chart values `images.*.digest` from `images.lock` |
| `mk/lifecycle.mk` (X1-8) | `lifecycle-chart`, `verify-lifecycle-chart`, `image-host-provider` (same Dockerfile, `BINARY=matr-host-provider`), `test-lifecycle-envtest`, `test-lifecycle-kind` |

`host-images/v1.36.8` (member pack, SC §4.1) = kube-apiserver, kube-controller-manager, kube-scheduler, etcd 3.6.17-0, coredns, pause, cilium, operator-generic, cilium-envoy, kube-vip, matr-agent (role `member-system`).

### 11.2 Audit rule amendment (SC §14.3)

`tools/check-system-images.sh` and `test/e2e/systemimages`: Pods in `matr-ext-cluster-lifecycle` must reference role `hub-extension:cluster-lifecycle` images **by digest** from the hub registry with `imagePullPolicy != Always`; they are not required to be pinned (they are not criterion-8 system Pods: design 11.4 #8 lists control plane, CNI, `matr-agent`, pause). Member audit (Gate A9): every Pod in `kube-system` and `matr-system` of the member references a `member-system` image and `crictl images -o json` shows it `pinned: true`.

### 11.3 Requirements on XI.5 (install integrator, Batch 5)

1. After the kernel step: `matrctl hub extension install --dir . --only cluster-lifecycle --set cluster-lifecycle.provider.hubAddresses=<HUB_IP>,<REGISTRY host>` (or all bootstrap rows).
2. Kernel `helm upgrade` with `--set lifecycle.enabled=true --set lifecycle.hubAddresses={…}`.
3. `install.env` records `HUB_IP` and `REGISTRY_ADDRESS` (plan X1-13 row).
4. `--no-lifecycle` skips steps 1–2 (managed-only hubs).
5. `uninstall.sh`: before `matrctl hub extension uninstall cluster-lifecycle`, refuse (unless `--force`) while `kubectl get clusters.cluster.x-k8s.io -A` or `kubectl get hosts` with `spec.disposition != Retired` returns anything (the two "阻止" rows of RFC 0004 §17.7 that exist in v0.3.0; the Installation-based deletion protection is phase 2).
6. Self-check (`hack/smoke-hub.sh` lifecycle segment): 5 Deployments Available (`capi-controller-manager`, `capi-kubeadm-bootstrap-controller-manager`, `capi-kubeadm-control-plane-controller-manager`, `matr-host-provider`, `matr-host-ssh-bootstrap`); 24 CRDs Established; webhook certificates valid > 30 days; `/host/v1/bootstrap` returns the trust bundle; `/host/v1/info` without a certificate → 401.
7. ConfigMap `matr-platform/matr-release` gains `hostAgentSHA256` (sha256 of `bin/matr-hostagent` from the verified inner `SHA256SUMS`).

---

## 12. Criterion 8 for members (mechanics)

| System Pod on a member | Image reference | Present offline because |
|---|---|---|
| kube-apiserver, kube-controller-manager, kube-scheduler, etcd (static) | `registry.k8s.io/<name>:<tag>` (kubeadm, `imageRepository: registry.k8s.io`, etcd tag pinned) | `host-images` import, pinned, canonical names (L-4) |
| CoreDNS | `registry.k8s.io/coredns/coredns:v1.14.2` | same |
| pause (sandbox) | containerd `sandbox = registry.k8s.io/pause:3.10.2` | same |
| Cilium agent, operator, envoy | tags (`useDigest: false`), `IfNotPresent` (L-5) | same |
| kube-vip (static) | `ghcr.io/kube-vip/kube-vip:v1.3.2`, `IfNotPresent` | same |
| `matr-agent` | `registry.matrspace.invalid/matrspace/matr-agent@sha256:<platform digest>` (P3.3 `--agent-image`, K-51) | same, plus the digest-named entry (L-26) |

kubelet image GC skips pinned images (RFC 0004 App. A #22). No member pulls from the hub registry for system images (no mirror, L-4), so with the hub down nothing changes for these Pods. Component images (X3) are outside criterion 8 (X3 R5).

---

## 13. Test plan

### 13.1 Unit (CI `ci-go`, every PR)

| Package | Cases |
|---|---|
| `providers/host/api/v1alpha1` | CEL: hostID immutable; HostAction spec immutable; HostCluster endpoint immutable, `KubeVIPBGP`/`Hub` rejected; HostMachineTemplate without providerID/hostRef; HostTask one-member union; storage `device` rejected; identity digest canonicalization (order, case) |
| `internal/registration/token` | `mht1.` parse/format round trip, bad pool/id/secret lengths, hash |
| `internal/hostops/preflight` | every check on a fake root: pass, each failing disposition, reason prefix; catalogue ID set = RFC 0004 §6.2 host-local IDs; D-01 per-filesystem sums; O-01 table incl. EL8/Ubuntu 20.04/Debian 11 rejects; K-02 < 5.10 reject; K-03 v2-only CPU on EL10 reject; N-09 ARP with a fake socket |
| `internal/hostops/remedy` | idempotence (run twice, one manifest entry); package table per distro; hosts block rewrite keeps foreign lines |
| `internal/hostops/kubeadm` | adapter: CABPK v1.15.0 goldens (init CP, join CP, join worker) accepted; extra top-level key, second `runcmd`, path outside the table, `/etc/kubernetes/manifests/x.yaml`, ignition, external etcd, `imageRepository` other than `registry.k8s.io`, wrong etcd tag, an `extraArgs` key, explicit `imagePullPolicy: Always` → each rejected with a reason; completion output golden |
| `internal/hostops/kubevip` | manifest golden for super-admin and admin variants; `hostPath` type `File` |
| `internal/hostops/cleanup` | plan for Reentry vs Reclaim over a fake manifest: images kept/removed, local volumes kept/removed, preflight fixes kept, never whole-table flushes; residue scan parser on captured `hostcheck` output of S1 (`spike/01` results) |
| `internal/hostagent/{state,journal,inventory}` | atomic write under injected crash points; corrupt state → `StateLost` mode; journal chain verify, tamper in the middle detected against a checkpoint, truncation record |
| `internal/hostagent/tasks` | `Admit` table of §9.3 (every row), replay of the same sequence, UID change, epoch change released/not released, baseline reset, deadline by hub clock, interrupted-op handling per type, `PendingBinding` accepted for `Reset` |
| `providers/host/claim` | rules 1–5 table, ties, exclusion window, CP qualification digest mismatch |
| `providers/host/tasks` | `Next` sequencing (max of spec and completed + 1), ErrBusy, idempotence by origin+type |
| `providers/host/addons` | sentinel substitution on the real rendered 1.20.5 manifest fixture; leftover sentinel → error; Corefile with and without hosts/upstreams |
| `hack/tools/gen-lifecycle` | namespace rewrite, collision detection, unknown `${VAR}` fails, no cert-manager kinds left, every object labelled, image helper output with and without `imageRegistry`; deterministic output (twice, same bytes) |
| `providers/host/bootstrap` | hook issues three certs from a test server intermediate, keeps valid certs, renews at < 30 days, sets CRD `caBundle` |
| `internal/gateway/hostplane` | path table default-deny; three 403 reasons; agent cert on `/host/*` → 401; whitelist (other host's name, other namespace, secret outside `matr-capi-*`, unselected list/watch) → 403; enroll idempotence and signed poll window; rate limits |
| `internal/hostops/images.go` (L-26) | the generated `index.json` has both names per image |

### 13.2 envtest (kube-apiserver 1.37, `MATR_REQUIRE_ENVTEST=1`; `test/lifecycle/envtest/**` and per-package `*_envtest_test.go`)

- **Admission matrix** (`test/lifecycle/envtest/admission_test.go`): render both kernel templates and the extension `admission.yaml` (Helm SDK render in-test), apply, then for each policy of §10.4: allowed identity succeeds, every other identity is denied, CREATE and UPDATE (impersonated SAs and `system:masters`). Includes K-35-style exemptions for CAPI identities (P7, P9).
- **CRDs**: install the 7 provider CRDs + CAPI CRDs (subset from `dl-capi`, committed under `test/lifecycle/envtest/testdata/crds/` with version and sha256 noted); CEL cases on the real apiserver.
- **KCP even replicas** (F-6): with the CAPI KCP webhook not running in envtest, this is checked in kind (§13.3), not here.
- **hostregistration** (`internal/controllers/hostregistration`): 100 Initial Enrollments with distinct request IDs on one token → exactly 1 `Issued`; SSH fingerprint match → auto-approve, mismatch → `Denied/HostKeyMismatch`; script `Manual` stays `AwaitingApproval`; I-01/I-02/I-03/I-05/name conflicts → the right `Denied` reasons; 9 identity objects created with the expected rules; Retired → objects deleted; renewal with an old key, a revoked cert (`certificatesNotBefore`) → denied; grant GC deletes expired pairs while the provider is not running; SSH token effective TTL uses `creationTimestamp`.
- **Provider controllers** (`providers/host/controllers`, fake agent goroutine that watches `HostTask` and answers per a script; fake CAPI objects created by the test since CAPI controllers do not run in envtest): every row of the RFC 0004 §4.3 transition table; two HostMachines racing for one host → exactly one claim; invariants of §4.4 (Reset failed → stays `Releasing`; provider restart → no second Reset; half-written claim cleared); reservation timer and `ReleaseReservation`; `ConfirmReclaim` with stale `observedGeneration` or epoch → `Rejected`; force-removed HostMachine → `PendingDecision`; keep-ready loop ordering; CP claim requires the qualification; `Reenroll` pool skips a host from another cluster; paused cluster → no ops.
- **HostCluster**: provisioned only with the id label and without the conflict annotation (RFC 0004 §22.3 "同名冲突"); endpoint checks (VIP outside ranges, equal to a node IP, CIDR overlap); `CNIReady` with a second envtest acting as the member (addons applied, DaemonSet/Deployment status patched by the test).
- **Gateway two-layer** (`internal/gateway/hostplane/integration_envtest_test.go`, in-process gateway + envtest): host A's certificate reads its own Host/HostTask/Lease; reading host B's objects is denied by the gateway and, with the gateway bypassed by impersonating `host-A`, by apiserver RBAC (RFC 0004 §22.3 "引导数据的授权"); bootstrap Secret readable only while the grant exists.
- **Bootstrap hook + engine** (`providers/host/bootstrap`, with X3-W11's envtest harness and the hub VAPs loaded, XK11): install the chart into envtest (Deployments do not run), CRDs established with `caBundle`, rerun idempotent.

### 13.3 kind (nightly; `test/lifecycle/kind/**`, build tag `e2e`)

- **K0 digest references** (`TestImportedDigestRefResolves`, L-26): on a kind node (containerd 2.3.8 from the release tuple), import an image with `hostops.ImportImages` once with only the tag name and once with both names; `crictl inspecti <repo>@<digest>` and a Pod referencing `<repo>@<digest>` with `imagePullPolicy: IfNotPresent` and no registry reachable: record which variant starts without a pull. Owned by X1-3b (fallback edit) or P1.8.
- **K1 chart on a real hub** (required): `matr-hub` kind cluster with P0.7 PKI published; `matrctl hub extension install --only cluster-lifecycle` from a dev bundle layout; the 5 Deployments Available; CAPI webhooks answer (create a KCP with replicas 2 → rejected: F-6); `kubectl explain` on v1beta2 kinds works through conversion webhooks; rerun idempotent; webhook certs renewed when forced near expiry.
- **K2 CABPK golden capture** (`test/lifecycle/capture-cabpk`): on K1's hub, create a registered `Cluster` + `HostCluster` (provider running) + KCP (replicas 1) + MD (replicas 1) without hosts; dump the three bootstrap data Secrets once CABPK renders them (init CP; then scale KCP to 3 to get a join-CP one; MD for the join worker); compare with the committed goldens (the X1-5a unit tests use them). Run when the CAPI version changes.
- **K3 hostsim end-to-end** (X1-15, should): three privileged systemd containers (Ubuntu 24.04 base, `/lib/modules` mounted, on the `kind` Docker network) run `matr-hostagent` built with `matrhostsim` (L-18); enroll (SSH into one container, script for the others), 3-CP cluster with kube-vip on the Docker bridge, CNIReady, P3.3 registration, KCP 3→1→3, MD 0→1→0 with `ConfirmReclaim`. Proves the controllers and the agent together on every night; does not replace the lab (no real kernel modules, no real offline network).

### 13.4 Lab (hack/lab; ≤ 4 running VMs; kind clusters down during lab windows)

#### 13.4.1 Topology per OS (`<os>` ∈ `ubuntu2404`, `rocky9`, `debian13`)

| VM | Create | Role |
|---|---|---|
| `<xhub>` | `lab.sh create <xhub> <os> --net offline --cpus 4 --memory 8192 --disk 128` | hub (`install.sh`) |
| `<xh1>`, `<xh2>`, `<xh3>` | `lab.sh create … --net offline --cpus 2 --memory 4096 --disk 128` | hosts |

`<xhub>` and `<xh1>`…`<xh3>` are placeholders: a VM gets its name when it is created (`hack/lab/README.md` names only the VMs that already exist). Total 10 vCPU, 20 GiB (server: 16 vCPU, the README's 30 GB convention). `matr-offline` has no gateway and no DNS (README), which is the RFC 0004 §22.2 "强制断网" environment. All four get a `clean` snapshot after `lab.sh check`. Names resolve through the hub VM's `/etc/hosts` (`hub.example.test`, `auth.example.test` → hub IP) and, for hosts, through `--hub-dial` (L-24). VIP: an address of `10.70.2.0/24` outside the DHCP reservations (.10–.99) and the dynamic pool (.100–.254), e.g. `.5`; HostPool `vipRanges: [<VIP>/32]`. Member pod CIDR `10.245.0.0/16`, service CIDR `10.120.0.0/16`: distinct from the hub's install defaults (`10.244.0.0/16`, `10.96.0.0/12`) so hub and member addresses never look alike in evidence, and no overlap with `10.70.0.0/16` (N-08).

Bundle: `make release` with dev keys (`v0.3.0-alpha.1.<n>` / `beta.<k>.<n>` naming, K-69) plus the osrepo package for the OS; copied through the lab server.

#### 13.4.2 Gate A (criterion 1 build + criterion 8 members)

| Step | Action | Pass when (evidence recorded raw) |
|---|---|---|
| A1 | restore `clean` on all four; verify no default route, no DNS (`lab.sh check`) | check output |
| A2 | `sudo ./install.sh --yes --root-fingerprint <F> --external-url https://hub.example.test:30443 --auth-url https://auth.example.test:30443`; `matrctl mirror push --from <osrepo pkg> --to hub` | self-check green incl. the lifecycle segment (§11.3 item 6) |
| A3 | HostPool `general` (`approval: Automatic`, `vipRanges`, `reclaimPolicy: ConfirmWipe`); add a dedicated enrollment key to `<xh1>`, `<xh2>` `authorized_keys`; `matrctl host ssh-credential --enrollment-only`; Hosts `<xh1>`, `<xh2>` (SSH, fingerprints from `lab.sh known-hosts`); `<xh3>` by `enroll-command` + copied `bin/matr-hostagent` | 3 Hosts `Available`, `PreflightPassed=True` (after `Remediate` with `allowedFixes` listed in the run log), staged; credential Secrets deleted; dedicated key gone from `authorized_keys` |
| A4 | `approve-control-plane` ×3; `prepare-cluster x1`; `cluster-template x1 --control-plane 3 --workers 0 --mode KubeVIPARP --endpoint <VIP> --dns-host <hub ip>=hub.example.test` \| `kubectl apply`; label the platform Cluster with the pool access label | — |
| A5 | wait ≤ 45 min | 3 Machines `Running`, nodes `Ready`; etcd 3 voting members; apiserver cert SAN contains the VIP; no kube-proxy DaemonSet or ConfigMap; `HostCluster` `CNIReady=True`; platform Cluster `Connected`, `ImpersonationReady` (P3.3); proxy access through `/clusters/x1` with a platform-admin session works (criterion 6 path on a SelfBuilt member) |
| A6 | system-image audit on each node (§11.2) | every system Pod image pinned; `journalctl -u containerd` has no `PullImage` since A2; capture on the lab server's `virbr-matroff` shows only hub, registry and cluster addresses (RFC 0004 §22.2 zero egress) |
| A7 | Corefile digest after 30 min and after A5's scale-up | unchanged (RFC 0004 §23 V5) |
| A8 | export the member admin kubeconfig to `<xh1>` | — |
| A9 | **criterion 8**: `lab.sh stop --force <xhub>`; on the members: delete every Pod in `kube-system` and `matr-system`; `crictl stop` every static-Pod container on each node; reboot `<xh2>`, then `<xh1>`, then `<xh3>` (one at a time); then set `imageGCHighThresholdPercent: 1` / `imageGCLowThresholdPercent: 0` on `<xh3>`'s kubelet, wait 10 min, restore | all Pods `Running` again; zero `PullImage` / "Pulling image" in containerd and kubelet journals since the hub stopped; `crictl images` unchanged and pinned after the GC window; endpoint reachable throughout except kube-vip leader changes (logged) |
| A10 | start the hub VM | platform Cluster back to `Connected` within 10 min |

#### 13.4.3 Gate B (scale-out/in on the same 4 VMs)

| Step | Action | Pass when |
|---|---|---|
| B1 | `kubectl -n matr-capi-x1 scale kcp/x1-cp --replicas=1` | 2 hosts `Releasing` → `Reserved`; etcd 1 member; endpoint outage per removal ≤ 5 s when the VIP holder is removed (handover, §8.6.4; measured with a 1 s `readyz` probe from the lab server) |
| B2 | `matrctl host action <h> release-reservation` ×2, then `confirm-reclaim` ×2 | `PendingReclaim` → `Reclaiming` → `Available`; residue scan empty (Cilium names, VIP address, kubeadm dirs, etcd dir); re-staged |
| B3 | `kubectl scale md/x1-md-0 --replicas=1` | a reclaimed host joins as a worker; a test Deployment pinned to it runs |
| B4 | `--replicas=0` on the MD; `release-reservation`; `confirm-reclaim` | host back to `Available`; data under a declared `LocalVolume` dir deleted by Reclaim (created before B3) |
| B5 | KCP `--replicas=3` | 3 CP nodes, etcd 3 members |
| B6 | `kubectl delete machine <one CP>` | the same host is re-claimed (reserved for the KCP UID); node name and providerID unchanged; an idle `Available` host would not be taken (none exists here; the rule is covered by envtest) |
| B7 | delete the CAPI Cluster | platform Cluster deleted (P3.3/MC-04); all hosts `Reserved` then `PendingReclaim` after `release-reservation`; `matr-capi-x1` deleted |

#### 13.4.4 Gate C (preflight rejections a VM can carry; before or between Gates A/B on `<xh3>`, restoring `clean` after each destructive case)

| ID | Manufactured condition | Expected |
|---|---|---|
| K-01 | Ubuntu 24.04 and Rocky 9: kernel cmdline `systemd.unified_cgroup_hierarchy=0`, reboot | Reject K-01 (Debian 13 ships a systemd that needs an extra override to boot cgroup v1: not attempted there, unit test only) |
| O-01 | edit `/etc/os-release` to `ID=centos VERSION_ID=8` (simulated) | Reject O-01 |
| O-03 | a fixable package is missing and the osrepo package is not imported | Reject O-03 |
| S-03 | `mkdir -p /var/lib/etcd && touch /var/lib/etcd/member` | Reject S-03 |
| S-04 | `systemd-socket-activate -l /run/docker.sock cat &` | Reject S-04 |
| N-03 | nft rule dropping output to the hub port | Reject N-03 |
| N-05 | second host with the same hostname as an enrolled one (script enrollment) | `Denied/HostNameConflict` |
| N-06 | `systemd-socket-activate -l 10250 cat &` | Reject N-06 |
| N-07 | nft rule on `<xh2>` dropping input 2379 during a CP join of `<xh2>` | claim released, `PreflightRejected` N-07 |
| N-08 | `cluster-template --pod-cidr 10.70.0.0/16` | `HostCluster` `EndpointValid=False/CIDROverlap`; no claims |
| N-09 | `--endpoint` = `<xh2>`'s address; and a VIP outside `vipRanges` | Reject N-09 / `EndpointValid=False` |
| N-11 | nft rule dropping output to the registry port | Reject N-11 |
| I-03 | `ip link set <nic> address <MAC-of-xh1>` on `<xh3>` before enrollment | `Denied/MACConflict` |
| I-05 | `ConfirmRetire` `<xh3>`, then enroll it again without deleting the Retired Host | `Denied/RetiredHostMatch`; after deleting the Host, enrollment succeeds with a new host ID (L-12) |
| T-01 | stop time sync, `date -s '+10 seconds'` | Reject T-01 |
| D-01 | `<xh3>` recreated with the default `--disk 40` (destroy, create, test, recreate with 128) | Reject D-01 |
| D-02 | `mount -t tmpfs -o noexec tmpfs /var/lib/containerd` | Reject D-02 |
| D-04 | declare `dataPaths: [{path: /var, class: LocalVolume}]` | Reject D-04 (also P-CEL) |
| R-01 | `<xh3>` recreated with `--cpus 1`, CP-qualified | Reject R-01 (ControlPlane profile) |
| C-01, K-04 (loadable), K-05, S-01, C-02, C-03, C-04, N-04 | defaults of the cloud images and `swapon` of a swap file | Fixable, then remediated when listed in `allowedFixes` |

Unit-only (not manufacturable on these VMs): K-02, K-03, K-04 absent config, K-06, O-04, O-05, S-02, I-02, D-03, T-02.

#### 13.4.5 Nightly lab script

`test/lifecycle/lab/run.sh <os> [gates]` drives Gates A–C with `hack/lab/lab.sh` (env `MATR_LAB_SSH`, `MATR_LAB_KEY`), writes raw evidence under `test/lifecycle/lab/out/<date>-<os>/` (not committed), and a summary. It is started nightly by the lab operator (cron on the operator's machine, one OS per night in rotation) or by P4.3's lab slot; it never runs while kind e2e is running (shared server).

### 13.5 What can and cannot be proven

| Claim | Provable here | Not provable (stated, not faked) |
|---|---|---|
| Criterion 1, Ubuntu 24.04 / Rocky 9 / Debian 13 | Gates A–C on each, fully offline, with raw evidence | **Alma 9**: no VM and no image in `hack/lab` (decision record "只能由负责人办的事" #5): criterion 1 stays formally unmet (plan §12.5, XD-6) |
| "一次节点扩缩" | KCP 3→1→3 and worker MD 0→1→0 on one HA cluster with 3 hosts | the RFC 0004 §22.2 literal "另入网 1 台主机作为工作节点加入" next to a 3-CP cluster needs 5 VMs (cap 4); B3 uses a reclaimed host instead |
| Preflight blocks unfit hosts | Gate C rows; unit tests for the rest | real K-02/K-03/O-05/I-02/D-03 hosts |
| Endpoint modes | `KubeVIPARP` end to end | `ExternalLB` end to end (no load balancer in the lab; validation + unit only); `KubeVIPBGP` deferred |
| Criterion 8 members | Gate A9 with the hub VM powered off, incl. reboots and a GC window | Alma 9 |
| Nightly threshold (RFC 0004 §22.2: 5 consecutive nights per path on 3 OS) | only if the nightly script runs 5 nights per OS before the gate; one OS per night means ≥ 15 nights | otherwise reported as "N nights", not as met |
| SELinux enforcing + firewalld on Rocky | Gate A on the Rocky cloud image as shipped | if the image ships firewalld inactive, the active-firewalld path is only unit-tested (reported) |
| Block wipe, NodeGate, upgrades, remediation | — | deferred (L-19, L-22, §1.2) |

---

## 14. Work items

Sizes in pd (S = 2, M = 4, L = 8, XL = 13). "Files" are exclusive within the batch except generated files, `go.mod`/`go.sum` and the append-only rules (plan §2.7, §12.2.5, §3.3 AM-4). Dependencies name plan items (P*, X*) and X1 items.

| ID | Batch (lane) | Scope | Size | Depends on | Files |
|---|---|---|---|---|---|
| X1-1 | 1 (A) | API types of §6 with CEL, printer columns, identity digest; enrollment additions (§6.7); `make generate` | L (8) | P0.5a (merged), P0.1 | `providers/host/api/v1alpha1/**`, `providers/host/config/crd/bases/*` (gen), `api/cluster/v1alpha1/enrollment_types.go` (+ gen deepcopy, CRD) |
| X1-2 | 1 (A) | Preflight catalogue §9.4 and remediation §9.5; refactor existing `hostops.Preflight`/`ProbeSystem` into it | L+ (10) | P0.1 | `internal/hostops/preflight/*`, `internal/hostops/remedy/*`, `internal/hostops/{preflight,sysinfo,doc}.go` |
| X1-3a | 1 (AM-1) | Agent config, state, journal, install manifest §9.2 | M (4) | P0.1 | `internal/hostagent/{config,state,journal,inventory}/*` |
| X1-5a | 1 (AM-1) | CABPK adapter, kubeadm runner, kube-vip manifest, Cilium adapter §9.6, §9.8 (goldens added by X1-14) | L (8) | P0.1 | `internal/hostops/{kubeadm,kubevip,cni}/*` |
| X1-5b | 1 (AM-1) | Reset whitelist cleanup and residue scan §9.7.6 | M (4) | X1-3a, X1-5a | `internal/hostops/cleanup/*` |
| X1-4a | 2 (B) | `hostregistration` controller §7.2, `token/host.go` §7.1; P1.1 predicate fallback | L+ (10) | P1.1, P0.7, X1-1 | `internal/controllers/hostregistration/*`, `internal/registration/token/host.go`, `internal/controllers/all/all.go` (+1 line), fallback 1 line in `internal/controllers/registration/setup.go` |
| X1-3b | 2 (B) | Agent core §9.3, ops §9.7 (except cleanup), runtime install, `install` subcommand §9.9; L-26 fallback | XL (13) | P2.5 (+XK15), P1.8, X1-2, X1-3a, X1-5a, X1-5b | `internal/hostagent/{hub,agent,tasks,ops}/*`, `internal/hostops/runtime/*`, `cmd/matr-hostagent/**`, fallback `internal/hostops/images.go` |
| X1-6 | 2 (B) | Provider: task writer, Host/HostAction/enrollment linkage, keep-ready loop, hub-side preflight, claim, HostMachine bootstrap/deletion/reservation/reclaim §8.4–§8.5; manager modes §8.3 | XL (13; 2 engineers) | X1-1 | `providers/host/controllers/{manager,host_controller,hostaction_controller,enrollment_controller,hostmachine_controller,hostremediation_controller}.go`, `providers/host/{tasks,claim,preflight}/*`, `providers/host/cmd/manager/*` |
| X1-7 | 2 (B) | HostCluster checks, endpoint probe, addons (Cilium, Corefile), CNIReady, VIP checks and handover §8.6 | L (8) | X1-1, X1-6 (task writer API) | `providers/host/controllers/hostcluster_controller.go`, `providers/host/{addons,viphandover}/*` |
| X1-8 | 2 (B, AM-6) | Chart generator, hand-written chart parts, extension VAPs §8.1, §8.8, §10.4 P1–P10; `mk/lifecycle.mk` | L (8) | X1-1, X3-W3 (Helm v4.3.3 in `go.mod`) | `hack/tools/gen-lifecycle/*`, `hack/release/lifecycle/**`, `charts/cluster-lifecycle/**`, `mk/lifecycle.mk` |
| X1-4b | 3 (C) | Gateway host plane §7.3 (auth, endpoints, info, hub proxy) | L (8) | P2.1 (+XK13), X0.1, X1-4a | `internal/gateway/hostplane/{auth,handlers,info,hubproxy}.go`, `cmd/matr-apiserver/wire_host.go` |
| X1-4c | 3 (C) | Script enrollment: host-pool token endpoint and `host enroll-command` (**first cut**, design 11.6 #2) | M (4) | P2.8, X1-4b | `internal/gateway/hostplane/tokens.go`, `cmd/matrctl/host_enroll.go` |
| X1-9 | 3 (C) | SSH bootstrapper §8.7 | M+ (6) | X1-3b, X1-4a, X1-6 | `providers/host/sshbootstrap/*` |
| X1-11 | 3 (C) | `lifecycle` kernel controller §7.5 | S (2) | X1-1 | `internal/controllers/lifecycle/*`, `internal/controllers/all/all.go` (+1 line) |
| X1-12 | 3 (C, AM-3) | Kernel templates §10.1–§10.4 (namespaces, kernel RBAC, exceptions, kernel VAPs); envtest admission matrix and two-layer test | M (4) | X1-4a, X1-8 | `charts/matrspace/templates/{lifecycle-hosts,lifecycle-exceptions}.yaml`, `test/lifecycle/envtest/**` |
| X1-13 | 3 (C, AM-2) | `matrctl host …` §7.6 (all but `enroll-command`), bootstrap hook §8.2, blank import | M+ (6) | X3-W11, X1-8 | `cmd/matrctl/host.go`, `cmd/matrctl/host_{credential,cluster,action,approve}.go`, `cmd/matrctl/bootstrap_lifecycle.go`, `providers/host/bootstrap/*` |
| X1-14 | 3 (C) | kind K1 (chart on a real hub) and K2 (CABPK golden capture) §13.3 | M (4) | X1-8, X1-13, X3-W11, P0.7 | `test/lifecycle/kind/{k1,k2}/**`, `test/lifecycle/capture-cabpk/*`, `internal/hostops/kubeadm/testdata/cabpk-v1.15/*` |
| X1-15 | 3 (C) | kind hostsim K3 (**should; cut first**), `matrhostsim` tag (L-18) | L (8) | X1-3b, X1-6, X1-7, X1-9, P3.3 | `test/lifecycle/kind/hostsim/**`, `internal/hostagent/hostsim_*.go` |
| X1-10 | 4 (D) | Release rows and artifacts §11.1; audit amendment §11.2 rows in the release tool; R-8 notices | M+ (6) | P2.11, P3.8, X1-8 | `hack/release/{versions.env,images.lock,upstream.sha256,components.yaml}` (append), `hack/release/osrepo/*` (append), `hack/tools/release/**` (Batch-4 unowned), `licenses/` (regen) |
| X1-16 | 5 (E) | XK21: `ApplyNodeConfig.registryHost`; `selfbuilt.go` passes `install.Params.{Registry,Trust}` | S (2) | P3.3, X3-W7 | `internal/controllers/cluster/selfbuilt.go`, `internal/hostagent/ops/nodeconfig_registry.go`, `providers/host/controllers/hostcluster_registry.go` |
| X1-17 | 5 (E) | Lab driver and nightly script §13.4.5 | M+ (6) | XI.5, X1-10 | `test/lifecycle/lab/**` |
| X1-18 | 5→6 (E) | Gates A–C on Ubuntu 24.04, Rocky 9, Debian 13; report with raw evidence | L (8) | X1-17, XC.5 | `docs/validations/x1-lifecycle.md` |

**Totals**: Batch 1 34, Batch 2 52, Batch 3 42 (34 without X1-15), Batch 4 6, Batch 5–6 16 → **150 pd with the "should" item, 142 must, 138 after cutting script enrollment**. Plan §12.6 budgeted ≈ 135 for X1 on an incomplete draft; the difference is the full preflight catalogue with remediation (X1-2) and the two-layer test harness. Cut order if the C line is short: X1-15 (8), X1-4c (4), then defer N-07/N-09 probes to manual lab checks (−2, needs a decision).

**Staffing and critical path** (3 C-line engineers, plan §12.6): X1-1 → X1-6 → X1-9 / X1-13 → X1-10 → XI.5 → X1-17 → X1-18. Batch 2 is the tight one (52 pd ≈ 3 engineers × 3.5 weeks): X1-6 starts in the second week of Batch 1 against X1-1's draft types if needed.

**Checkpoint additions** (plan §12.4): CP1: X1-1/X1-2/X1-3a/X1-5a/X1-5b unit tests. CP2: hostregistration and provider envtest; generator goldens. CP3: admission matrix, two-layer test, kind K1/K2 (and K3 if kept), nightly. CP5: Gates A–C on the three OS (L5-b). CP6: rerun on the RC.

---

## 15. Risks

| # | Risk | Mitigation / pre-decided fallback |
|---|---|---|
| R1 | CRI does not resolve `name@digest` for images imported by tag (L-26); `matr-agent` would try to pull offline | §13.3 K0 at CP2 (as soon as P1.8's `ImportImages` exists); the double naming is implemented regardless |
| R2 | KCP or kubeadm rewrites the provider's Corefile (RFC 0004 §23 V5) | Gate A7 asserts; fallback: annotate KCP `controlplane.cluster.x-k8s.io/skip-coredns` (RFC 0004 App. A #8) since v0.3.0 has no upgrades |
| R3 | CABPK v1.15.0 output differs from the RFC's v1.14.4 description (e.g. `write_files` `defer`, extra kubeadm args) | goldens captured from the real controller (K2) before X1-5a's allowlists are frozen; allowlists change only with a golden |
| R4 | Rocky 9 cloud image with SELinux enforcing/firewalld breaks Cilium or kubeadm (not exercised by V1/S1) | L-17 opt-in fixes; reported per OS |
| R5 | osrepo package for the lab's Rocky minor (9.8) missing | P1.8/P2.11 amendment; Gate C O-03 doubles as the check |
| R6 | Even-replica rejection by KCP (F-6) absent in v1.15 | then Gate B may also use 3→2→3; the provider logic does not depend on it |
| R7 | Batch-2 load (52 pd) and P2.5's XK15 amendment landing late | fork the three clients (fallback in §3.2); X1-3b starts with a fake hub |
| R8 | `ExternalLB` unproven end to end | stated in §13.5; the mode stays in the API because the RFC makes it one of the two phase-1 modes |
| R9 | Hub restore during v0.3.0 (none supported) would leave hosts trusting a rolled-back hub | L-27 fail-closed release; `matrctl restore` remains a placeholder in v0.3.0 |
| R10 | Lab time: ≈ 1 day per OS per full run; kind and lab share the server | one OS per night; kind nightly outside lab windows (plan §12.4) |

---

## 16. Deferred to v0.6 (with this spec's references)

`UpgradePlan` and reentry upgrades, NodeGate `readinessGates`, `forbidReplace` (L-19); MachineHealthCheck and `HostRemediation` (§1.2); `HostClusterTemplate`/ClusterClass; `KubeVIPBGP`; `Hub` time source; custom bootstrap commands and files; `nodeConfig` (audit, direct auth); device/volume-group storage and block wipe (L-22); `RecoveryWindow`, `Adoption`, same-ID re-enrollment, `/host/v1/recover`, uploads, `ReleaseClaim`, lifecycle diff report (L-27); `RestartService`, `RenewCertificates`, `KubeadmUpgrade`, `EtcdSnapshot`, `EtcdRestore`, `CollectDiagnostics`, `UpgradeHostAgent`; `/apis` whitelist rows, console wizard, compiled hub RBAC in `matr-capi-*`, reauth on `HostAction` (L-11); `matrctl hub prepare --with-lifecycle`; Installation-based uninstall protection; Alma 9 weekly run (needs an owner VM).

---

## 17. What to port

| Source | Target | Change |
|---|---|---|
| `spike/01-host-provider:spikes/01-host-provider/manifests/kube-vip.yaml` | `internal/hostops/kubevip/manifest.go` | Go template; VIP, interface, image from the op; `hostPath` type `File`; no Prometheus port |
| `…/manifests/files/v01-pre-kubeadm.sh`, `v01-post-kubeadm.sh` | `internal/hostops/kubeadm/run.go` | super-admin → admin switch for init; after-join manifest for CP joins (L-9); node IP from the op, not from the default route (offline hosts have none) |
| `…/manifests/files/v01-cleanup.v4.sh` | `internal/hostops/cleanup/*` | same order and Cilium names; whole-table iptables flushes and `rm -rf /etc/cni/net.d/*` replaced by registered names (RFC 0004 §11.2 whitelist); VIP from state, not a constant |
| `…/host/hostcheck.sh` | `internal/hostops/cleanup/residue.go` | Cilium and kubeadm sections as a structured scan |
| `…/host/prep.sh` | `internal/hostops/remedy/*` | modules, sysctls, swap as Fixable remediations; SELinux and firewalld handled per C-02/C-03, not disabled by default |
| `…/supplement/cilium/values.yaml` | `hack/release/lifecycle/cilium-member-values.yaml` | plus image keys, `hubble.enabled: false`, sentinels (L-5) |
| `…/manifests/render.sh` | `cmd/matrctl/host_cluster.go` | CAPI object shapes without RemoteMachine, probes and custom files |
| `…/run/lifecycle.sh` | `test/lifecycle/lab/run.sh` | step structure and wait helpers |
| `…/s3/hook.sh` | (pattern only) `providers/host/viphandover` | lifecycle-hook annotation handling |
| `hack/release/bundle/install.sh` (alpha) `kubeadm_init`, containerd/kubelet units, `fix_offline_dns` | `internal/hostops/runtime/*`, provider Corefile | units and configs as Go templates; ignore list (L-25) |
| `spike/10-oci-signing` | via P0.8/P1.8 packages | nothing direct |
