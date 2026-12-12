# Implementation spec — Stream X3: Component bundles (v0.3.0)

| | |
|---|---|
| Milestone | v0.3.0 = design 11.4 "阶段一" exit. X3 has no exit criterion of its own: it is the delivery mechanism that X2 (criterion 7, and the metrics half of 4) and X4 (criterion 4) put their in-cluster components on (plan §6, §7) |
| Normative sources | RFC 0002 §6.1 (contract version), §6.2 (Bundle), §6.3 (BundleDeployment, four classes, fixed options, deletion), §6.4 (OCI carriage, registry per cluster, pull credentials), §6.6 (selectors, Hub excluded by default), §6.7 (in-cluster rollback, downgrade, CRD stored versions), §6.8 (order, Helm 4 SDK, readiness, drift, workers, inventory), §6.9 (disconnected autonomy), §6.10 (status), §7.1 (`matr-installer`), §7.2 (Full profile), §7.3 (local verification), §13.1–§13.3 (hub in-process, four identities, Hub type), App. B.3, B.5; RFC 0003 §3.6 (image registry injection, digest-only), §4.4–§4.5 (agent-side verification, time reference), §5.4 (Bundle mapping), §5.12 (hub as member-side target; no agent-side verification on the hub), §12.3 (stage-1 adoption constraints 1–4), App. A #8, #21 (Helm v4.3.2 facts); design 3.2 (delivery forms: "其余作为固定的内置 Bundle 经 agent 拉取"), 4.7 (baselines, image rule, CRD rules), 4.10 (registry topology), 7.5 (Helm 4.3.x), 9 (agent ≤ 200 MiB), 11.5 |
| Plan contracts reused | plan §3.4 (`internal/delivery/content` pattern, content controller as single BD renderer, K23), K21/K22 (inventory, `internal/agent/apply`, `internal/agent/pull`), K31 (hubagent in controller-manager), K34 (BD types owned by P0.5a), K35 (cluster-namespace guard), §3.5 names (`matr-system/matr-installer`, BD names); supply chain P0.8 (`internal/supplychain/{oci,sigverify,trust}`), P1.8 (`internal/supplychain/manifest`), SC §12.5 (`matr-platform/matr-release`, `matr-registry-reader`) |
| Baseline | `main` @ `300fa6f` (go directive 1.27.3, toolchain go1.27.5 per decision C-3 commit). `api/delivery/v1alpha1` Bundle/BundleDeployment are empty scaffolds; `internal/controllers/delivery/bundle_controller.go` is a skeleton; `internal/agent/pull.Applier` TODO says "chart 类用 Helm 4 SDK；脚手架不引入 Helm". No spike contains Helm SDK code (checked all `spike/*` branches); only `spike/10-oci-signing` is relevant |
| Upstream facts re-checked 2026-12-10 | `helm.sh/helm/v4` latest = v4.3.3 (Go proxy `@latest`, 2026-12-06); its go.mod: `go 1.26.0`, `k8s.io/* v0.37.2`, `sigs.k8s.io/controller-runtime v0.25.2`, `oras.land/oras-go/v2 v2.6.2`, `github.com/fluxcd/cli-utils v1.2.2`. v4.3.3 source: `Install{ServerSideApply bool (default true), ForceConflicts, SkipCRDs, SkipSchemaValidation, TakeOwnership, PostRenderer, PostRenderStrategy, WaitStrategy, WaitForJobs, Timeout, RollbackOnFailure, Labels}`, `Upgrade{ServerSideApply string ("auto"), ForceConflicts, MaxHistory, CleanupOnFail, ResetValues, RollbackOnFailure, …}`, `Uninstall{KeepHistory, IgnoreNotFound, DeletionPropagation, WaitStrategy, Timeout}`, `kube.WaitStrategy ∈ {watcher, legacy, hookOnly}`, `Configuration.Init(genericclioptions.RESTClientGetter, namespace, driver)`, `postrenderer.PostRenderer.Run(*bytes.Buffer)`, `chart/v2/loader.LoadArchive(io.Reader)`, `(*chart/v2.Chart).CRDObjects()`, global `kube.ManagedFieldsManager`; `pkg/storage/driver` contains `sql.go` (links SQL drivers) and `pkg/postrenderer` imports `internal/plugin` |
| Size | ≈43 pd (S = 2, M = 4, L = 8, XL = 13). Exceeds plan §7's 20–25 pd; see §14 for why and what can be cut |
| Read-only | Nothing in the repo was changed. Every name below is a proposal recorded through X3-W0 |

---

## 0. Summary — minimal subset in one page

v0.3.0 ships exactly this for `spec.class: Component`:

1. **Built-in list = signed release data.** The root-signed `ReleaseManifest` (SC §5) gains `builtinBundles[]`: each row names a chart artifact of the same release, its side (`cluster` = member-side release, `hub` = hub-side release), default targets, PSA level, values. X2/X4 add rows to `hack/release/components.yaml`; nobody edits controller code to add a component. This is design 3.2's "固定的内置 Bundle": fixed per platform version, and the chart digests come from the same signed manifest that `install.sh` verified.
2. **Hub: content controller renders them.** A loop in the content controller package (P2.7's package) loads the verified manifest named by `matr-platform/matr-release`, applies admin overrides (chart values → ConfigMap `matr-platform/matr-builtin-bundles`), and server-side-applies cluster-scoped `Bundle` objects (`class: Component`, `source.oci` by digest, `rollout.strategy: AllAtOnce`). The per-cluster content reconcile (K23) evaluates RFC 0002 §6.6 targeting and writes `component.<bundle>` BundleDeployments plus an immutable per-cluster values Secret (`spec.helm.valuesSecretRef`/`valuesDigest`). A status loop aggregates per-cluster results into `Bundle.status`. In v0.3.0 only `matr-controller-manager` may write Bundles (VAP); admin-authored Bundles wait for v0.6.
3. **Member: `matr-agent` applies them with the Helm 4 SDK (v4.3.3) as `matr-installer`.** Fetch chart by digest from the cluster's registry (agent-local `matr-system/matr-registry`), **verify the cosign v3 bundle signature locally** with `internal/supplychain/sigverify` against signers in `matr-system/matr-trust` (RFC 0002 §7.3; one verifier, RFC 0003 §4.4), enforce the stage-1 release identity (`<b>-cluster` in `matr-ext-<b>`, RFC 0003 §12.3), SSA CRDs first (field manager `matr-extension`, annotation `stage1:<b>`), then Helm install/upgrade with server-side apply, a post-renderer that requires `@sha256` images from the injected registry and adds the `extension.matrspace.com/name` and `delivery.matrspace.com/owner` labels, `rollbackOnFailure` (default true), kstatus readiness, 10-min presence drift check, uninstall on BD deletion (CRDs and namespace kept).
4. **Hub variant through hubagent.** The same engine runs in `matr-controller-manager` for `matr-cluster-<hub>` with the hub's `matr-system/matr-installer` token, **without** signature verification (RFC 0003 §5.12 rule 5), side `cluster` → `<b>-cluster` in `matr-ext-<b>-cluster`, side `hub` → `<b>` in `matr-ext-<b>`. Off by default (`delivery.hubInstaller.enabled=false`) because it lets the controller-manager mint a cluster-admin token.
5. **Status/health**: BD status (agent) → `Bundle.status.summary/problems` (hub) → console generic browser; metrics on both sides.

Not in v0.3.0 (each a dated deferral in X3-W0): `Extension` class, `spec.adopts`, Batched rollout and revision-record ConfigMaps, `overrides[]`, `valuesFrom[]`, `secretsFrom[]`, `clusterSets`, `source.inline`, `artifactType: manifests|extension`, `DigestOnly`, Restricted-profile allow-lists, field-level chart drift, default-deny NetworkPolicy in component namespaces, `matr-agent-local` switches (MC defers them).

---

## 1. Scope against the exit criteria and the RFC

### 1.1 Exit criteria

| Criterion | What X3 contributes | What X3 cannot show by itself |
|---|---|---|
| 4 GPU auto-detected, usage visible | The vehicle for NFD + GPU Operator (hami mode) on members and on the hub (single-cluster) | Anything GPU: no GPU host in the lab (owner resource). X4 owns rows, charts, CR image pinning (§5.4 rule 8) |
| 7 metrics isolation | The vehicle for vmagent (member side) and the hub-side backend (`side: hub`) | Isolation itself (X2) |
| 1 (SelfBuilt) | Built-in components reach SelfBuilt clusters with the hub registry as the pull source once X1 installs the agent with registry config | SelfBuilt path needs X1 (`internal/controllers/cluster/selfbuilt.go` must pass registry params, §9.1) |
| 8 | None. Component images are not "system Pods" (design 11.4 #8 list); see risk R5 | — |

### 1.2 RFC requirements → v0.3.0

| RFC requirement | v0.3.0 | Deferral / decision |
|---|---|---|
| `Bundle` with `class`, `source.oci`, `helm`, `targets`, `compatibility`, `applyOptions`, `rollout`, `dependsOn`, `priority`, `status` (RFC 0002 §6.2) | Yes; `class` ∈ {Component}; `rollout.strategy` ∈ {AllAtOnce}; targets without `clusterSets` | X3-D3 |
| Revision = hash of resolved input; revision records in `matr-delivery` (§6.2) | Hash computed and propagated (`status.rollout.updateRevision`, BD `spec.bundleRef.revision`); no ConfigMap records (only Batched rollout and console rollback need them) | X3-D3 |
| BD for Component: `bundleRef`, `source.oci`, `helm.{releaseName,namespace,valuesDigest,valuesSecretRef}`, `applyOptions`, `compatibility`, `dependsOn`, `priority`; status `appliedRevision`, `helmRevision`, conditions `Verified`/`Drifted` (§6.3) | Yes | — |
| Applied by `matr-installer` (§6.3 table, §7.1) | Yes (Full: `cluster-admin`) | Restricted deferred with MC (v0.6) |
| Registry address not in BD; agent completes it from cluster config (§6.4); `Cluster.spec.registry` required for Managed (§8.1) | Agent-local `matr-registry` Secret is the pull source; hub injects `matrspace.imageRegistry` from `Cluster.spec.registry.endpoint` (Managed) or the hub registry (Hub/SelfBuilt) per RFC 0003 §3.6; mismatch with the agent's reported endpoint blocks that cluster | X3-D10 |
| Values Secret immutable, by digest, two versions kept (§6.4) | Yes (`bdv-<b>-<12 hex>`) | — |
| Hub excluded from selectors; only by name (§6.6) | Yes | — |
| In-cluster `rollbackOnFailure`, downgrade allowed on Full, refuse when a stored CRD version disappears (§6.7) | Yes | — |
| Order System → Tenant → Component; priority, dependsOn; CRDs before chart; Helm 4 SDK; readiness per kind; drift every 10 min for charts (§6.8) | Yes; drift = presence + kstatus health (no field diff) | X3-D11 |
| Disconnected autonomy, deletion only via deletion timestamp (§6.9) | Inherited from the generic puller; drift correction stops after T = 15 days offline | — |
| Local verification, `Verified=False` with `SignatureUnavailable`/`SignatureInvalid`; `DigestOnly` opt-out on Full (§7.3) | Verification always on for members; `DigestOnly` deferred | X3-D4 |
| No verification on the hub cluster (RFC 0003 §5.12 #5) | Yes | — |
| Stage-1 constraints: release name/ns per side, CRDs via SSA `matr-extension` + `stage1:<name>`, `extension.matrspace.com/name` on all objects, digest image refs identical to the phase-2 rewrite (RFC 0003 §12.3) | Yes (post-renderer + CRD step + row contract §5.4) | — |
| `spec.adopts`, `Extension` class (RFC 0002 §6.3, RFC 0003 §12.3 phase 2) | No (agent: `Held/Unsupported` for `Extension`) | X3-D3 |

---

## 2. Decisions to record (X3-W0; "负责人授权编排者代定")

| ID | Decision | Rejected |
|---|---|---|
| X3-D1 | The built-in Component list lives in the root-signed `ReleaseManifest.builtinBundles[]` (new top-level field, schema §5.1). The hub renders only rows of the manifest named by `matr-platform/matr-release`; every row's chart digest is an artifact of the same manifest | Go table compiled into controller-manager (digests still need the manifest; dev/lab rows need build tags; X2/X4 would edit controller code) |
| X3-D2 | v0.3.0 `Bundle` objects are platform built-ins only: VAP `matr-bundle-writers` lets only `matr-controller-manager` (and `system:masters`) create/update/delete them. Admins configure through chart values → ConfigMap `matr-builtin-bundles` (enable, selector, include hub, exclude, values) | Admin-authored Bundles now (needs a trust story for non-release charts, Batched rollout, revision records) |
| X3-D3 | Deferred to v0.6 with the extension framework: `Extension` class, `spec.adopts`, Batched rollout (B-line phase 2, design 11.3; RFC 0002 §6.7), revision-record ConfigMaps, `overrides[]`, `valuesFrom[]`, `secretsFrom[]`, `clusterSets`, `source.inline`, `artifactType ∈ {manifests, extension}` | — |
| X3-D4 | Members always require a valid signature for Component charts; `Cluster.spec.agent.artifactVerification: DigestOnly` stays "stored, not used" in v0.3.0. Supported path to fill a managed cluster's registry is `matrctl mirror push` (carries referrers); Harbor replication is documented as producing `SignatureUnavailable` (validation 10) | Honour DigestOnly now (needs a new hub→agent channel for the flag) |
| X3-D5 | Release identity check on the agent, stricter than RFC 0002 §6.3 requires for Component: member → (`<b>-cluster`, `matr-ext-<b>`) only; hub → that pair with namespace `matr-ext-<b>-cluster`, or (`<b>`, `matr-ext-<b>`) for `side: hub`. Mismatch → `Verified=False/ReleaseIdentityMismatch`. "或该扩展将要申明的命名空间" (RFC 0003 §12.3 #1) is not offered in v0.3.0 | Trust `spec.helm` verbatim (a buggy hub could target `kube-system`) |
| X3-D6 | Namespace PSA level comes from the row (`podSecurity`, default `baseline`), delivered as platform-injected value `matrspace.namespace.podSecurity`; the agent creates/labels the release namespace itself; no default-deny NetworkPolicy for Component namespaces in v0.3.0 (component backends such as vmagent need ingress) | Chart-managed Namespace objects; Helm `CreateNamespace` (no labels) |
| X3-D7 | Helm SSA field manager is fixed to `matr-helm` (`kube.ManagedFieldsManager`, process-global, set in both binaries); CRD field manager `matr-extension` (RFC 0003 §12.3 #2). Both names are a phase-2 adoption contract | Helm's default (binary name: differs between agent and controller-manager) |
| X3-D8 | Hub `matr-system/matr-installer` is bound to `cluster-admin` (RFC 0002 §7.2 Full, §13.2) and rendered only when `delivery.hubInstaller.enabled=true` (default `false`); the controller-manager's token Role names only that SA. Hub-targeted BDs report `Held/InstallerUnavailable` when disabled | Always on (controller-manager compromise ⇒ hub cluster-admin by default); a hand-narrowed hub role (charts like GPU Operator need cluster-wide RBAC, i.e. effectively cluster-admin through escalation) |
| X3-D9 | Agent contract stays `1` (`/agent/v1/info` range `[1,1]`, MC). Component support is part of contract 1 because v0.3 carries no upgrade promise; pre-X3 agents report `Held/Unsupported`, which `Bundle.status.problems` surfaces | Bump to 2 |
| X3-D10 | Pull source = agent-local Secret `matr-system/matr-registry` (installed with the agent, RFC 0002 §6.4 "由 agent 按本集群的配置补上"; credentials "由成员集群管理员在安装 agent 时提供"). Image registry in values = hub-injected per cluster from `Cluster.spec.registry.endpoint` (Managed, required) / hub registry (Hub, SelfBuilt) per RFC 0003 §3.6. The agent reports its endpoint in `ClusterReport.status.agent.registryEndpoint`; when both are known and differ the content controller freezes that cluster (`RegistryMismatch`). `spec.registry.caBundle`/`pullSecretRef` remain informational | Agent reads `Cluster` (forbidden by RFC 0002 §5.4 x-04) |
| X3-D11 | Chart drift in v0.3.0 = every 10 min (±20 %), objects of the deployed release manifest are fetched; missing objects trigger a same-input Helm upgrade when `driftCorrection: Enabled`; field-level drift and label-watch correction deferred. Health is recomputed with kstatus at the same tick | SSA dry-run diff per object (more API calls, more edge cases) |
| X3-D12 | A release left in `pending-*` by a hard kill is never force-unlocked automatically (same rule as RFC 0003 §5.14 for the extension controller): `Failed/HelmPending`, message names the release; recovery is `helm rollback`/`helm uninstall` by the cluster admin. The agent writes an in-progress marker to its inventory before each Helm action so the message can say whether the agent itself was interrupted | Automatic rollback on restart |
| X3-D13 | Fact-based skips never delete an existing BD: `IncompatibleKubernetesVersion`, `ClusterFactsUnknown`, `RegistryNotConfigured`, `RegistryMismatch`, `DependencyNotTargeted` freeze the BD as-is. Only selection changes (not selected, excluded, Hub not named, Bundle removed or disabled) delete it (→ uninstall) | Delete on any skip (a transient report gap would uninstall components) |
| X3-D14 | Built-in charts must satisfy the Component chart contract (§5.4); the post-renderer enforces rules 2–4 and 6 | Per-chart exceptions |
| X3-D15 | At most 8 built-in rows per release (secrets quota 250 per cluster namespace, RFC 0002 §5.5, keeps ≥ 16 for 2 versions × 8) | — |

RFC dated notes queued for P4.4 (`docs/rfcs/*`): RFC 0002 §6.2/§6.3/§6.7/§7.3 (X3-D2/D3/D4/D5), RFC 0003 §12.3 (X3-D5/D7).

---

## 3. Contracts reused (no parallel ones)

| Need | Reused contract | X3 addition |
|---|---|---|
| BD/Bundle types | `api/delivery/v1alpha1` (P0.5a: `BundleClass`, `EpochRef`, `BundleSource{Generated}`, `Compatibility{AgentContract}`, status subset) | Fields in §4 |
| Who writes BDs | Content controller (K23, P2.7) | `components.Sync` called from its per-cluster reconcile; Bundle materializer and status loops in the same package |
| Generated-content pattern | `internal/delivery/content.Writer` (immutable, digest-named, owner-ref'd, 2 versions kept) | Same pattern for values Secrets (`bdv-…`); `content` itself is not used for Component |
| Puller, ordering, epoch, deletion timestamp, orphan rule, readiness gate | `internal/agent/pull` (P2.5, MC-11) | Component dispatch + separate worker pool |
| Inventory | `internal/agent/apply` inventory Secrets `matr-agent-inventory-<n>` / `matr-hubagent-inventory-<n>` (K22) | `Component *ComponentRecord` per entry |
| Hub in-process applier | `internal/controllers/hubagent` (P2.7, K31) | Component engine with hub options |
| Identity tokens | `internal/tokens.Source` (TokenRequest, 600 s) | Identity `matr-system/matr-installer` |
| OCI, signatures, roots, manifest | `internal/supplychain/{oci,sigverify,trust}` (P0.8), `internal/supplychain/manifest.LoadVerified` (P1.8) | `manifest.BuiltinBundle` (§5.1) |
| Hub registry handles | SC §12.5 ConfigMap `matr-platform/matr-release` (`version`, `manifestDigest`, `registryAddress`, `registryPrefix`, `registryCA`, `rootFingerprints`), Secret `matr-platform/matr-registry-reader` | Read by controller-manager (§6.8 RBAC) |
| Names | plan §3.5 (`matr-system/matr-installer`; BD `component.<b>`; label `delivery.matrspace.com/owner`) | §4.4 constants |
| Guards | Tenancy 13.11 `matr-guard-managed-objects` already allow-lists `matr-installer` (K27) | None |

---

## 4. API (`api/delivery/v1alpha1`, `api/cluster/v1alpha1`)

### 4.1 Bundle (`bundle_types.go`, cluster-scoped, short name `bdl`)

```go
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$') && size(self.metadata.name) <= 50 && !self.metadata.name.endsWith('-cluster')",message="Bundle names are DNS labels ≤ 50 chars, not ending in -cluster (RFC 0002 §6.2, RFC 0003 §3.8)"
type Bundle struct { metav1.TypeMeta; metav1.ObjectMeta; Spec BundleSpec; Status BundleStatus }

// +kubebuilder:validation:XValidation:rule="self.class == 'Component'",message="v0.3.0 serves class Component only (decision X3-D3)"
// +kubebuilder:validation:XValidation:rule="has(self.source.oci) && !has(self.source.generated)",message="Component bundles use source.oci"
// +kubebuilder:validation:XValidation:rule="!has(self.rollout) || self.rollout.strategy == 'AllAtOnce'",message="Batched rollout arrives in v0.6 (decision X3-D3)"
type BundleSpec struct {
    Class         BundleClass    `json:"class"`
    Source        BundleSource   `json:"source"`        // P0.5a type, X3 adds OCI
    Helm          BundleHelm     `json:"helm"`
    Targets       BundleTargets  `json:"targets"`       // all empty = no cluster (§6.2)
    Compatibility *Compatibility `json:"compatibility,omitempty"`
    ApplyOptions  *ApplyOptions  `json:"applyOptions,omitempty"`
    Rollout       *RolloutSpec   `json:"rollout,omitempty"`
    // +kubebuilder:validation:MaxItems=8
    DependsOn     []string       `json:"dependsOn,omitempty"` // Bundle names
    Priority      int32          `json:"priority,omitempty"`  // larger first
}
type BundleHelm struct {
    // +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
    ReleaseName string `json:"releaseName"`
    // +kubebuilder:validation:Pattern=`^matr-ext-[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
    Namespace   string `json:"namespace"`             // matr-ext-<b>; the per-cluster value (matr-ext-<b>-cluster for side=cluster on the Hub) is computed in §6.5
    // +kubebuilder:pruning:PreserveUnknownFields
    // +kubebuilder:validation:Schemaless
    // +kubebuilder:validation:Type=object
    Values *apiextensionsv1.JSON `json:"values,omitempty"` // ≤ 64 KiB, must not contain top-level "matrspace" (CEL)
}
type BundleTargets struct {
    ClusterSelector *metav1.LabelSelector `json:"clusterSelector,omitempty"` // nil = none; {} = every non-Hub cluster
    // +kubebuilder:validation:MaxItems=500
    Clusters        []string              `json:"clusters,omitempty"`        // only way to target the Hub (§6.6)
    ExcludeClusters []string              `json:"excludeClusters,omitempty"`
}
type RolloutSpec struct {
    // +kubebuilder:validation:Enum=AllAtOnce
    Strategy string `json:"strategy"`
}
type BundleStatus struct {
    ObservedGeneration int64              `json:"observedGeneration,omitempty"`
    Conditions         []metav1.Condition `json:"conditions,omitempty"` // listType=map key=type: Ready (status loop), Resolved (materializer)
    Rollout            *BundleRollout     `json:"rollout,omitempty"`    // {updateRevision string; phase: Progressing|Complete}
    Summary            *BundleSummary     `json:"summary,omitempty"`    // {targeted, updated, ready, failed, unreachable, skipped, held int32}
    // +kubebuilder:validation:MaxItems=50
    Problems           []BundleProblem    `json:"problems,omitempty"`   // {cluster; reason; message ≤ 256 B}, skipped/failed/held/unreachable only
}
```

### 4.2 BundleDeployment additions (`bundledeployment_types.go`, on top of P0.5a)

```go
// added to BundleDeploymentSpec
BundleRef    *BundleRef            `json:"bundleRef,omitempty"`    // {name; uid types.UID; revision string (10 hex)}
Helm         *BundleDeploymentHelm `json:"helm,omitempty"`         // {releaseName; namespace; valuesDigest "sha256:<64>"; valuesSecretRef string}
ApplyOptions *ApplyOptions         `json:"applyOptions,omitempty"`
DependsOn    []string              `json:"dependsOn,omitempty"`    // BD names component.<b>, same namespace
// added to BundleSource
OCI *OCISource `json:"oci,omitempty"`
// added to Compatibility
KubernetesVersions string `json:"kubernetesVersions,omitempty"` // Masterminds semver constraint, e.g. ">=1.36.0 <1.39.0"
// added to BundleDeploymentStatus
AppliedRevision string `json:"appliedRevision,omitempty"` // = spec.bundleRef.revision when applied
HelmRevision    int32  `json:"helmRevision,omitempty"`

// component_types.go (shared by Bundle and BD)
type OCISource struct {
    // +kubebuilder:validation:Pattern=`^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$`
    // +kubebuilder:validation:MaxLength=255
    Repository   string `json:"repository"`   // relative to the cluster's registry endpoint incl. prefix, e.g. charts/e2e-probe
    // +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
    Digest       string `json:"digest"`
    // +kubebuilder:validation:Enum=helm-chart
    ArtifactType string `json:"artifactType"`
}
type ApplyOptions struct {
    ForceConflicts    *bool            `json:"forceConflicts,omitempty"`    // Component default false (built-ins set true, §6.3)
    // +kubebuilder:validation:Enum=Enabled;Disabled
    DriftCorrection   string           `json:"driftCorrection,omitempty"`   // default Enabled
    // +kubebuilder:validation:Enum=Delete;Orphan
    DeletionPolicy    string           `json:"deletionPolicy,omitempty"`    // default Delete
    Timeout           *metav1.Duration `json:"timeout,omitempty"`           // default 10m, CEL ≤ 30m
    // +kubebuilder:validation:Enum=Default;None
    HealthChecks      string           `json:"healthChecks,omitempty"`      // default Default
    RollbackOnFailure *bool            `json:"rollbackOnFailure,omitempty"` // default true (§6.2)
}
```

BD CEL (added at spec level):
- `self.class != 'Component' || (has(self.source.oci) && has(self.helm) && has(self.bundleRef))`
- `!has(self.source.oci) || self.class == 'Component' || self.class == 'Extension'`
- `!has(self.helm) || self.helm.valuesSecretRef.matches('^bdv-[a-z0-9-]+$')`

Conditions used on Component BDs: `Verified`, `Applied`, `Ready`, `Drifted`, `Held` (RFC 0002 §6.3 list).

### 4.3 ClusterReport additions (`clusterreport_types.go`, `ReportAgent`)

`RegistryEndpoint string` (agent-local pull source, ≤ 255) and `TrustSigners []string` (fingerprints `sha256:<hex>` of `matr-trust` signers, ≤ 8). Used by X3-D10 and for troubleshooting.

### 4.4 Constants (`api/delivery/v1alpha1/component_types.go`)

```go
const (
    ComponentBDPrefix          = "component."                              // BD name component.<bundle>
    LabelBundle                = "delivery.matrspace.com/bundle"           // on BDs and values Secrets
    LabelBuiltin               = "delivery.matrspace.com/builtin"          // "true" on materialized Bundles
    AnnotationBundleSide       = "delivery.matrspace.com/side"             // cluster|hub (built-ins)
    AnnotationPodSecurity      = "delivery.matrspace.com/pod-security"     // restricted|baseline|privileged
    AnnotationReleaseVersion   = "delivery.matrspace.com/release-version"
    AnnotationManifestDigest   = "delivery.matrspace.com/manifest-digest"
    LabelExtensionName         = "extension.matrspace.com/name"            // RFC 0003 §12.3 #3
    AnnotationInstallationUID  = "extension.matrspace.com/installation-uid"// "stage1:<name>" (RFC 0003 §12.3 #2)
    LabelExtensionState        = "extension.matrspace.com/state"           // "uninstalled" after uninstall
    ValuesKey                  = "values.json"
    RegistryPullSecretName     = "matr-registry-pull"
    FieldManagerHelm           = "matr-helm"                               // X3-D7
    FieldManagerExtension      = "matr-extension"
    FieldManagerBuiltinBundles = "matr-builtin-bundles"
)
```

---

## 5. Built-in list in the signed release manifest

### 5.1 Types (`internal/supplychain/manifest/builtin.go`, field added to `Manifest`)

```go
// in Manifest: BuiltinBundles []BuiltinBundle `json:"builtinBundles,omitempty"`
type BuiltinBundle struct {
    Name           string          `json:"name"`           // future extension name: DNS label ≤ 40, !HasSuffix("-cluster"), ∈ Policy.FirstPartyExtensionNames
    Chart          string          `json:"chart"`          // Artifact.Name of kind "chart", e.g. "chart/e2e-probe"
    Side           string          `json:"side"`           // "cluster" | "hub"
    DefaultEnabled bool            `json:"defaultEnabled"`
    Targets        BuiltinTargets  `json:"targets"`        // {members bool; hub bool}
    PodSecurity    string          `json:"podSecurity"`    // restricted | baseline | privileged
    Priority       int32           `json:"priority,omitempty"`
    DependsOn      []string        `json:"dependsOn,omitempty"`
    Compatibility  *BuiltinCompat  `json:"compatibility,omitempty"` // {kubernetesVersions string; agentContract int32}
    Timeout        string          `json:"timeout,omitempty"`      // Go duration, default 10m, ≤ 30m
    HealthChecks   string          `json:"healthChecks,omitempty"` // Default | None
    Values         json.RawMessage `json:"values,omitempty"`       // JSON object ≤ 64 KiB, no top-level "matrspace"
}
```

### 5.2 Validation (`validateBuiltinBundles`, called from `Validate`)

≤ 8 rows; unique names; name rules above; `Chart` resolves to an artifact with `Kind == "chart"` whose `Package` exists; `Side == "hub"` ⇒ `Targets == {members:false, hub:true}`; `Side == "cluster"` ⇒ at least one target; `dependsOn` names exist, have the same side, no cycles; `kubernetesVersions` parses with `semver.NewConstraint`; duration ≤ 30 m; values decode to an object without key `matrspace`; rows named `e2e-*` are accepted only when the manifest `Version` has a prerelease starting with `dev.` or `e2e.` (what `make release-dev` and the e2e fixture produce), so a release manifest can never carry test components.

### 5.3 Pipeline input

`hack/release/components.yaml` (production; empty `items: []` when X3 lands, X2/X4 append) and `hack/release/components.dev.yaml` (read only with `--dev`, i.e. by `make release-dev`):

```yaml
apiVersion: release.matrspace.com/v1alpha1
kind: BuiltinBundleList
items:
- name: e2e-probe                         # dev only
  chartDir: hack/release/devcharts/e2e-probe
  package: base                           # package category: base | gpu | extensions
  side: cluster
  defaultEnabled: false
  targets: {members: true, hub: false}
  podSecurity: baseline
  images:                                 # pinned into the chart's values.yaml before `helm package`
  - {ref: registry.k8s.io/pause:3.10.1, valuesPath: pause.digest}
  values: {}
- name: e2e-probe-hub                     # dev only, hub-side release of the same chart
  chartDir: hack/release/devcharts/e2e-probe
  package: base
  side: hub
  defaultEnabled: false
  targets: {members: false, hub: true}
  podSecurity: baseline
  images: [{ref: registry.k8s.io/pause:3.10.1, valuesPath: pause.digest}]
```

`hack/tools/release` (X3-W9): for each row, copy `chartDir` to a temp dir, write each `images[].valuesPath` = platform digest of `ref` looked up in `images.lock` column 3 (fail if absent; the image gets role `component:<name>` in the manifest), `helm package` (deterministic, existing assemble path), store as `charts/<chart name>:<chart version>` artifact, add the row to `builtinBundles` and its name to `policy.firstPartyExtensionNames`. Release builds fail if any `e2e-*` row is present. The pause tag above is illustrative: it must equal the pause tag of the release tuple.

### 5.4 Component chart contract (rules X2/X4 must satisfy; enforced where marked)

1. `apiVersion: v2`; dependencies vendored under `charts/` (no fetch at install).
2. Every namespaced object in the release namespace (Helm fills the namespace); no `Namespace` objects (**post-renderer**).
3. Every container image (Pod, Deployment, ReplicaSet, StatefulSet, DaemonSet, Job, CronJob, ReplicationController; `containers`, `initContainers`, `ephemeralContainers`) rendered as `{{ .Values.matrspace.imageRegistry }}/<canonical host>/<path>@sha256:<digest>` with digests pinned in the chart's values by the release tool (**post-renderer**: must match `^<imageRegistry>/[^@]+@sha256:[0-9a-f]{64}$`). This is byte-identical to the phase-2 rewrite `<仓库地址>/<镜像路径>@<digest>` (RFC 0003 §3.6, §12.3 #4) given SC-8's registry mapping `<prefix>/images/<canonical host>/<path>`.
4. CRDs only under `crds/` (**post-renderer** rejects CRDs in templates: `CRDInTemplates`).
5. Pod specs use `imagePullSecrets: {{ toYaml .Values.matrspace.imagePullSecrets }}`.
6. Helm hooks allowed; they pass the same checks (Helm 4 default `PostRenderStrategyCombined` hands hooks to the post-renderer, RFC 0003 App. A #8).
7. Workloads must reach kstatus `Current` within the row timeout on clusters without special hardware (DaemonSets with node selectors and 0 desired are Current).
8. Images written inside custom resources (e.g. GPU Operator `ClusterPolicy`) are **not** checked by v0.3.0; the chart must still render them from `matrspace.imageRegistry` with digests (RFC 0003 §3.6 `locations` arrives with extension metadata in v0.6). X4 owns this.
9. No `lookup` dependence; no values schema reliance (Helm runs with `SkipSchemaValidation: true`, RFC 0003 §3.2).

---

## 6. Hub side (`matr-controller-manager`)

### 6.1 Resolver (`internal/delivery/builtin/resolve.go`)

```go
type Release struct {
    Version, ManifestDigest string
    Registry  RegistryRef            // {Address, Prefix string; CA []byte} from matr-release
    Rows      []manifest.BuiltinBundle
    Charts    map[string]manifest.Artifact // by artifact name
}
type Resolver struct{ Reader client.Reader; Roots func() []trust.PublicKey; Cache *lru (by manifest digest, size 2) }
func (r *Resolver) Resolve(ctx context.Context) (*Release, error)
```
1. Uncached GET `matr-platform/matr-release`; absent → `ErrNoRelease` (dev installs; nothing rendered, nothing deleted).
2. Endpoint `oci.ParseEndpoint(address+"/"+prefix, {CAPool: registryCA, Credential: from matr-platform/matr-registry-reader})`.
3. `manifest.LoadVerified(ctx, ep, "sha256:"+manifestDigest, trust.Roots())` (embedded roots; `trust.WithDevRoots` from env `MATR_DEV_TRUST_ROOTS` in dev builds only, SC §3.3). Cache by digest.
4. For each enabled row (after overrides, §6.2): `ep.Repo(artifact.Repository)` `Exists(desc)` (HEAD). Missing → that row is `Resolved=False/ArtifactNotInRegistry` (e.g. `gpu` package not imported) and keeps its previous Bundle spec if any.

### 6.2 Admin overrides (`internal/delivery/builtin/overrides.go`)

ConfigMap `matr-platform/matr-builtin-bundles`, key `overrides.yaml`, rendered by the hub chart from `delivery.builtinBundles`:

```yaml
gpu:                                   # row name
  enabled: true                        # default: row.defaultEnabled
  clusterSelector: {matchLabels: {gpu: "true"}}   # default: {} if row.targets.members
  includeHub: true                     # default: row.targets.hub (ignored for side hub)
  excludeClusters: [edge-3]
  values: {driver: {enabled: false}}   # merged over row.values; key "matrspace" rejected
```
Invalid entry → ignored for that row, `Resolved=False/InvalidOverride` on its Bundle.

### 6.3 Bundle materializer (`internal/controllers/delivery/builtin_bundles.go`)

Single-key reconciler (`builtin`), triggers: `matr-release` and `matr-builtin-bundles` ConfigMaps (cache `ByObject` on `matr-platform` ConfigMaps), Bundles with `delivery.matrspace.com/builtin=true`, the `Hub` Cluster (its name), resync 10 min.

```
rel, err := resolver.Resolve()
if err == ErrNoRelease: return                       // touch nothing
if err != nil: patch Resolved=False/ReleaseManifestUnavailable on existing builtin Bundles; requeue 1m; return
hub := the Cluster with spec.type Hub (none yet → requeue 30s)
for row in rel.Rows:
  ov := overrides[row.Name]; if !enabled(row, ov): delete Bundle row.Name if builtin; continue
  if !artifactPresent(row): Resolved=False/ArtifactNotInRegistry; continue   // keep old spec
  SSA Bundle (field manager matr-builtin-bundles, force):
    labels {builtin: "true"}; annotations {side, pod-security, release-version, manifest-digest}
    spec.class Component
    spec.source.oci {repository: art.Repository, digest: art.Digest, artifactType: helm-chart}
    spec.helm {releaseName: side==hub ? name : name+"-cluster", namespace: "matr-ext-"+name, values: merge(row.Values, ov.Values)}
    spec.targets: side==hub → {clusters:[hub]};
                  else {clusterSelector: ov.clusterSelector ?? ({} if row.targets.members), clusters: [hub] if includeHub, excludeClusters: ov.excludeClusters}
    spec.compatibility = row.compatibility
    spec.applyOptions = {forceConflicts: true, driftCorrection: Enabled, deletionPolicy: Delete, timeout: row.timeout|10m, healthChecks: row.healthChecks|Default, rollbackOnFailure: true}
    spec.rollout = {strategy: AllAtOnce}; spec.dependsOn = row.dependsOn; spec.priority = row.priority
  status SSA (field manager matr-builtin-bundles): Resolved=True
delete builtin Bundles whose name is not a row of rel                 // only after a verified manifest
```
`forceConflicts: true` for built-ins because the platform is their only writer (same reasoning as System in RFC 0002 §6.3).

### 6.4 Targeting (`internal/delivery/render/component/target.go`, pure)

```go
type Decision struct{ Target bool; Reason string; Delete bool } // Delete only for selection reasons (X3-D13)
func Target(c *clusterv1alpha1.Cluster, rep *clusterv1alpha1.ClusterReport, b *deliveryv1alpha1.Bundle, all map[string]*deliveryv1alpha1.Bundle) Decision
```
In order: deleting cluster → `{false, ClusterDeleting, false}` (MC deletion path handles BDs); no `spec.clusterID` → `ClusterIDPending`; name ∈ `excludeClusters` → `{false, Excluded, true}`; `Hub` type and name ∉ `clusters` → `{false, HubNotNamed, true}` (RFC 0002 §6.6); non-Hub: selected = name ∈ `clusters` ∨ (selector ≠ nil ∧ selector matches `metadata.labels`) else `{false, NotSelected, true}`; side `hub` annotation and type ≠ Hub → `NotSelected`; `kubernetesVersions` set and `status.kubernetesVersion` empty → `{false, ClusterFactsUnknown, false}`; constraint fails → `{false, IncompatibleKubernetesVersion, false}`; Managed and `spec.registry.endpoint` empty → `{false, RegistryNotConfigured, false}`; Managed and `rep.status.agent.registryEndpoint` ≠ "" and ≠ `spec.registry.endpoint` → `{false, RegistryMismatch, false}`; any `dependsOn` Bundle not targeted → `{false, DependencyNotTargeted, false}`. `Pending` clusters with an ID are targeted (§6.6 "入网后立即可取"). `agentContract` is checked by the agent (MC puller), not here.

### 6.5 Per-cluster render and write (`internal/delivery/render/component/render.go`, `internal/controllers/delivery/components.go`)

```go
type Desired struct{ BD *deliveryv1alpha1.BundleDeployment; Values *corev1.Secret }
func Render(c *clusterv1alpha1.Cluster, b *deliveryv1alpha1.Bundle, hubRegistry builtin.RegistryRef, epoch deliveryv1alpha1.EpochRef) (Desired, error)
func Revision(b *deliveryv1alpha1.Bundle) string // first 10 hex of sha256(canonicalJSON{source, helm.values, compatibility, applyOptions, dependsOn})
```
- Namespace and release: `componentname.Release(b, side, c.Spec.Type == Hub)` → member `(<b>-cluster, matr-ext-<b>)`; Hub + side cluster `(<b>-cluster, matr-ext-<b>-cluster)`; Hub + side hub `(<b>, matr-ext-<b>)` (RFC 0003 §5.12 table).
- Values = deep-merge(`b.spec.helm.values`) then platform keys last, not overridable (RFC 0003 §5.9 rule as applied in §5.4):
  ```json
  {"matrspace": {"imageRegistry": "<endpoint>/images", "imagePullSecrets": [{"name": "matr-registry-pull"}],
                 "bundle": "<b>", "cluster": {"name": "<c>", "id": "<clusterID>", "type": "Managed|SelfBuilt|Hub"},
                 "namespace": {"podSecurity": "<annotation pod-security>"}}}
  ```
  `<endpoint>` = `spec.registry.endpoint` (Managed) or `matr-release.registryAddress + "/" + registryPrefix` (Hub, SelfBuilt).
- Canonical bytes = `json.Marshal` of the merged map (decoded with `UseNumber`), `valuesDigest = "sha256:" + hex(sha256(bytes))`, ≤ 256 KiB.
- Secret `bdv-<b>-<first 12 hex of valuesDigest>` in `matr-cluster-<c>`: `immutable: true`, type Opaque, `data["values.json"]`, labels `{delivery.matrspace.com/bundle: <b>, delivery.matrspace.com/bundledeployment: component.<b>}`, ownerRef → BD (no `controller`, no `blockOwnerDeletion`).
- BD `component.<b>`: labels `{delivery.matrspace.com/bundle: <b>}`; finalizer `delivery.matrspace.com/agent-cleanup` on create; spec `{class: Component, epoch, bundleRef: {name, uid, revision}, source.oci (copied), helm: {releaseName, namespace, valuesDigest, valuesSecretRef}, applyOptions, compatibility, dependsOn: component.<dep>…, priority}`.

`components.Sync(ctx, c, ns, epoch)` (called once per cluster reconcile by P2.7's `clustercontent_controller.go`, after System/Tenant; skipped while `PrivilegeProfileMismatch=True` as for System content):
1. For each Bundle: `Target()`. Targeted → create values Secret if absent (it is immutable; same name ⇒ same bytes), then SSA the BD (field manager `matr-content-controller`). Not targeted and `Delete` → delete BD `component.<b>` if present (finalizer keeps it until the agent uninstalls). Not targeted and `!Delete` → leave BD untouched.
2. Delete `component.*` BDs whose Bundle no longer exists.
3. Values Secret GC: for each component BD with `status.appliedGeneration == metadata.generation` and phase `Applied`, delete `bdv-<b>-*` Secrets (label selector) other than `spec.helm.valuesSecretRef` (keeps applied + in-flight, RFC 0002 §6.4).

Watches added to the content controller: `Bundle` (map → all clusters), `ClusterReport` already watched by P2.7 if present (else add: map → its cluster).

### 6.6 Bundle status loop (`internal/controllers/delivery/bundle_controller.go`, replaces the skeleton)

For each Bundle (watch Bundles; BDs with label `delivery.matrspace.com/bundle` mapped to their Bundle; Clusters mapped to all Bundles; 2 s debounce): list Clusters (+ reports) and run `Target()`; list BDs by label. Per cluster: skipped (with reason) / held (`Held=True` or phase `Held`) / failed (phase `Failed`) / unreachable (Cluster phase `Disconnected`) / updated (`appliedRevision == revision` ∧ `appliedGeneration == generation`) / ready (updated ∧ `Ready=True`). Write `status.observedGeneration`, `rollout.updateRevision`, `rollout.phase` (`Complete` iff ready == targeted), `summary`, `problems[≤50]` (sorted by cluster), condition `Ready` (True iff Complete; reason `AllClustersReady|Progressing|ClustersFailed|NoTargets`). Field manager for status SSA: `matr-content-controller` (distinct entries from the materializer's `Resolved`; `conditions` is `listType=map` keyed by `type`). Metric `matr_delivery_bundle_clusters{bundle,state}`.

### 6.7 Hub-side semantics: upgrade, removal, failure

| Event | Effect |
|---|---|
| Kernel upgrade installs a newer release (`install.sh` updates `matr-release`) | Materializer resolves new rows; changed chart digest/values ⇒ new `spec`, new revision ⇒ every targeted BD regenerated (generation+1) ⇒ agents Helm-upgrade (AllAtOnce). Downgrade (older chart) is allowed on Full (RFC 0002 §6.7) |
| Row removed in the new release, or `enabled: false` | Bundle deleted ⇒ BDs deleted ⇒ agents uninstall (`Delete`), CRDs + namespace kept (design 4.7 rules 1, 3) |
| Cluster no longer selected (label change, exclude) | That BD deleted ⇒ uninstall on that cluster |
| Fact skip (version, registry, dependency) | BD frozen (X3-D13), problem listed |
| Registry or manifest unreachable | Nothing deleted; `Resolved=False`; existing BDs keep applying |
| Disconnected member | BD changes/deletions wait on the hub (finalizer), applied on reconnect (RFC 0002 §6.9); deletion never blocks Bundle deletion |
| Cluster deleted | MC deletion path (v0.3.0 `Orphan`): components stay on the member (documented with MC's message) |

### 6.8 RBAC and admission (hub chart, new files `templates/delivery.yaml`, `templates/admission-delivery.yaml`)

`+kubebuilder:rbac` markers in X3-W6 files (rendered into `charts/matrspace/files/controller-manager-rules.yaml` by `make generate`): `bundles` get/list/watch/create/update/patch/delete; `bundles/status` get/update/patch. Already granted by others and relied on: BD CRUD + status + finalizers (tenancy §9 / MC-03), Secrets in `matr-cluster-*` via `matr:controller-manager:cluster-ns` RoleBinding (MC-03), `clusters`, `clusterreports`, `hubepochs` reads.

`templates/delivery.yaml`:
- Role `matr:controller-manager:delivery` in `{{ .Release.Namespace }}` (`matr-platform`): `configmaps` get/list/watch; `secrets` get `resourceNames: [matr-registry-reader]`. RoleBinding to `matr-controller-manager`.
- ConfigMap `matr-builtin-bundles` from `.Values.delivery.builtinBundles` (`toYaml`).

`templates/admission-delivery.yaml` (VAP + binding, `validationActions: [Deny]`):
```yaml
name: matr-bundle-writers
matchConstraints: {resourceRules: [{apiGroups: [delivery.matrspace.com], apiVersions: ["*"], operations: [CREATE, UPDATE, DELETE], resources: [bundles]}]}
matchConditions: [{name: not-masters, expression: "!('system:masters' in request.userInfo.groups)"}]
validations:
- expression: "request.userInfo.username == 'system:serviceaccount:{{ .Release.Namespace }}:matr-controller-manager'"
  message: "v0.3.0: Bundles are platform built-ins written only by matr-controller-manager (decision X3-D2)"
```
BDs and values Secrets in `matr-cluster-*` are already restricted to `$cm` by `matr-cluster-namespace-guard` (MC-03, K35).

Values rows requested from the batch integrator (P3.C; shared files): `delivery.hubInstaller.enabled: false`, `delivery.builtinBundles: {}` (+ schema: object of objects with `enabled` bool, `clusterSelector` object, `includeHub` bool, `excludeClusters` string array, `values` object); controller-manager args `--hub-installer-enabled={{ .Values.delivery.hubInstaller.enabled }}`, `--builtin-bundles-configmap=matr-builtin-bundles`.

---

## 7. Member side (`matr-agent`)

### 7.1 Local configuration (`internal/agent/trust`, `internal/agent/component/registry.go`)

Secret `matr-system/matr-registry` (written at install, read by the agent; never written by the hub):

| Key | Content |
|---|---|
| `endpoint` | `host[:port]/prefix`, e.g. `hub.example.test:5000/matrspace` |
| `ca.crt` | optional PEM; else system roots |
| `.dockerconfigjson` | optional pull credentials (also copied as `matr-registry-pull` into each component namespace for kubelet) |
| `plainHTTP` | `"true"` only for test registries; logs a warning on every use |

```go
type RegistryConfig struct{ Endpoint string; CA, DockerConfigJSON []byte; PlainHTTP bool }
func LoadRegistry(ctx context.Context, c client.Reader, ns string) (RegistryConfig, error) // ErrRegistryNotConfigured if absent
func (r RegistryConfig) OCIEndpoint() (oci.Endpoint, error)                               // oci.ParseEndpoint(endpoint, {CAPool, Credential, PlainHTTP})
```

Secret `matr-system/matr-trust`, key `trust.json` (RFC 0002 §7.3 "信任根在安装 agent 时写入 matr-system 的 Secret matr-trust"):

```json
{"version": 1,
 "rootFingerprints": ["sha256:<hex>"],
 "signers": [{"id": "matrspace-release-2026", "kind": "publicKey", "pem": "-----BEGIN PUBLIC KEY-----…",
              "fingerprint": "sha256:<hex SPKI>", "names": ["*"]}]}
```
```go
type File struct{ Version int; RootFingerprints []string; Signers []Signer }
type Signer struct{ ID, Kind, PEM, Fingerprint string; Names []string }   // Kind: publicKey only in v0.3.0
func Load(ctx, c client.Reader, ns string) (*File, error)
func (f *File) Validate() error                                    // PEM parses as ECDSA P-256; fingerprint == sha256(SPKI); ≤ 8 signers
func (f *File) Material(bundle string) (sigverify.Material, error) // signers whose Names glob-match bundle
```
`rootFingerprints` records which embedded project roots `matrctl` used to derive the signers (§9.2); the agent does not use it for verification in v0.3.0.

### 7.2 Identity

SA `matr-system/matr-installer` (`automountServiceAccountToken: false`), CRB `matr:installer` → `cluster-admin` (Full, RFC 0002 §7.2). Separate Role + RoleBinding `matr:agent:installer-token` in `matr-system`: `serviceaccounts/token` create, `resourceNames: [matr-installer]`, subject `matr-agent` (does not touch P2.5's `matr-agent` Role). Only `internal/agent/component` may construct a client for `matr-installer` (RFC 0002 §7.1 static check: `hack/verify-agent-identities.sh` greps for the identity literal outside the allowed package list; wired via `mk/components.mk` into `make verify`).

### 7.3 Engine (`internal/agent/component`)

```go
type Side int // Member | Hub
type Verifier interface {
    Verify(ctx context.Context, ep oci.Endpoint, repo string, subject ocispec.Descriptor, bundle string) error // sigverify.ErrSignatureUnavailable | ErrSignatureInvalid
}
func NewTrustVerifier(load func(ctx context.Context) (*trust.File, error)) Verifier // sigverify.VerifySubject with File.Material(bundle)

type Options struct {
    Installer func(ctx context.Context) (*rest.Config, error) // matr-installer via tokens.Source
    Registry  func(ctx context.Context) (RegistryConfig, error)
    Verifier  Verifier                                       // nil on the hub (RFC 0003 §5.12 #5)
    Side      Side
    Values    func(ctx context.Context, secretName string) ([]byte, error) // hub client (agent) / local client (hubagent)
    Log       logr.Logger
    Metrics   *Metrics
}
type Engine struct{ /* … */ }
func New(o Options) (*Engine, error)
func (e *Engine) Apply(ctx context.Context, bd *deliveryv1alpha1.BundleDeployment, prev *apply.ComponentRecord) (Result, error)
func (e *Engine) Delete(ctx context.Context, bd *deliveryv1alpha1.BundleDeployment, rec *apply.ComponentRecord) error
func (e *Engine) Check(ctx context.Context, rec *apply.ComponentRecord, correct bool) (CheckResult, error) // drift + health
type Result struct {
    Phase string; Conditions []metav1.Condition; HelmRevision int32
    Summary deliveryv1alpha1.ApplySummary; Failures []deliveryv1alpha1.ApplyFailure; Record apply.ComponentRecord
}
```

`Apply` pipeline (each step maps failures to §7.7):
1. **Identity.** `b := componentname.BundleFromBD(bd.Name)`; `componentname.CheckRelease(b, bd.Spec.Helm.ReleaseName, bd.Spec.Helm.Namespace, e.Side)` (X3-D5).
2. **No-op check.** If `prev` has the same chart digest, values digest, release, namespace and options hash, and the Helm release's last status is `deployed` → return Applied with `prev.HelmRevision` (health is refreshed by `Check`).
3. **Fetch** (`fetch.go`): endpoint from `Registry()`; `repo.Resolve`/`Fetch` the manifest by `spec.source.oci.digest` (oras verifies digest + size); require image-manifest media type, `config.mediaType == application/vnd.cncf.helm.config.v1+json`, exactly one layer of `application/vnd.cncf.helm.chart.content.v1.tar+gzip` (a provenance layer is ignored), manifest ≤ 64 KiB, chart layer ≤ 10 MiB. Fetch the layer.
4. **Verify** (members): skip if `prev.Verified` contains the digest (RFC 0003 §4.5 "本集群装过的 digest 不重新验签"); else `Verifier.Verify(ep, repository, manifestDesc, b)`. sigverify runs with SC §3.5 parameters (DSSE in-toto, predicate `https://sigstore.dev/cosign/sign/v1`, Referrers API then fallback tag, no certificate chain). `matr-trust` keys carry no validity window, so the result does not depend on the member's clock, which satisfies RFC 0003 §4.5 ("只核对密码学上有效，不读本地时钟"). On the hub: condition `Verified=Unknown/NotRequiredOnHub`.
5. **Load chart**: `loader.LoadArchive(bytes.NewReader(layer))`; require `Metadata.APIVersion == "v2"`.
6. **Values**: `Values(spec.helm.valuesSecretRef)`; `sha256 == valuesDigest` else `ValuesDigestMismatch`; decode JSON (UseNumber) to `map[string]any`; `matrspace.bundle == b` else `ValuesInvalid`.
7. **Namespace** (`namespace.go`): SSA Namespace `spec.helm.namespace` (field manager `matr-extension`) with labels `extension.matrspace.com/name: <b>`, `pod-security.kubernetes.io/enforce` and `…/warn` = `matrspace.namespace.podSecurity` (restricted|baseline|privileged, default baseline), and remove label `extension.matrspace.com/state`. If `RegistryConfig.DockerConfigJSON` is set, SSA Secret `matr-registry-pull` (type `kubernetes.io/dockerconfigjson`) in that namespace. Without credentials the Secret is not created; the injected `imagePullSecrets` reference then points at nothing, kubelet records a warning event and pulls anonymously (registries that allow anonymous reads).
8. **CRDs** (`crds.go`, RFC 0003 §12.3 #2, design 4.7 "CRD 先于 chart"): for each document of `chart.CRDObjects()` (must be `apiextensions.k8s.io/v1` CRD): add label `extension.matrspace.com/name`, annotation `extension.matrspace.com/installation-uid: stage1:<b>`; if the CRD exists, every entry of `status.storedVersions` must still be a version in the new spec, else `CRDStoredVersionRemoved` (RFC 0002 §6.7); SSA with field manager `matr-extension`, force; wait `Established=True` (1 s poll, 60 s). CRDs are never deleted by the agent.
9. **Helm** (§7.4) with the post-renderer (§7.5).
10. **Record**: in-progress marker cleared; record `{chartDigest, valuesDigest, release, namespace, helmRevision, verified+=digest, crds[]}`.

### 7.4 Helm 4 SDK usage (`internal/agent/component/helmx`)

- `func init() { kube.ManagedFieldsManager = "matr-helm" }` (X3-D7).
- `Getter` implements `genericclioptions.RESTClientGetter`: `ToRESTConfig` (fresh `Installer()` config, QPS 20, burst 40, UserAgent `matr-agent/<ver> component`), `ToDiscoveryClient` (`memory.NewMemCacheClient`), `ToRESTMapper` (`restmapper.NewDeferredDiscoveryRESTMapper`), `ToRawKubeConfigLoader` (a `clientcmd.ClientConfig` returning the release namespace). **A new Getter per action**, so discovery sees CRDs installed in step 8.
- `cfg := action.NewConfiguration(action.ConfigurationSetLogger(logrSlogHandler))`; `cfg.Init(getter, ns, "secret")` (release records in the release namespace, Helm `secret` driver).
- Before any action: `action.NewHistory(cfg).Run(release)`; latest status `pending-install|pending-upgrade|pending-rollback` → `Failed/HelmPending` (X3-D12); not found → Install; else Upgrade.
- Inventory marker `{action, startedAt}` written (agent: inventory Secret; hubagent: hub inventory) before the call, cleared after.

```go
// install
i := action.NewInstall(cfg)
i.ReleaseName, i.Namespace = rel, ns
i.SkipCRDs, i.ServerSideApply, i.ForceConflicts = true, true, deref(opts.ForceConflicts)
i.PostRenderer = pr                          // PostRenderStrategy stays Combined (hooks included)
i.SkipSchemaValidation = true                // RFC 0003 §3.2
i.WaitStrategy, i.WaitForJobs = ws, ws == kube.StatusWatcherStrategy   // Default → watcher (kstatus); None → hookOnly
i.Timeout = opts.Timeout                     // default 10m
i.RollbackOnFailure = deref(opts.RollbackOnFailure, true) // Helm 4: failed install is uninstalled
i.Labels = map[string]string{"delivery.matrspace.com/bundledeployment": bd.Name}
i.CreateNamespace, i.TakeOwnership = false, false
r, err := i.RunWithContext(ctx, chart, vals)

// upgrade
u := action.NewUpgrade(cfg)
u.Namespace = ns; u.SkipCRDs = true; u.ServerSideApply = "true"; u.ForceConflicts = deref(opts.ForceConflicts)
u.PostRenderer = pr; u.SkipSchemaValidation = true; u.ResetValues = true
u.WaitStrategy, u.WaitForJobs, u.Timeout = ws, ws == kube.StatusWatcherStrategy, opts.Timeout
u.RollbackOnFailure = deref(opts.RollbackOnFailure, true); u.CleanupOnFail = true; u.MaxHistory = 10
r, err := u.RunWithContext(ctx, rel, chart, vals)

// uninstall (Delete policy)
un := action.NewUninstall(cfg)
un.KeepHistory = false; un.IgnoreNotFound = true; un.DeletionPropagation = "background"
un.WaitStrategy = kube.StatusWatcherStrategy; un.Timeout = opts.Timeout
_, err := un.Run(rel)
```
- Upgrade failure with rollback ⇒ `Failed`, reason `RolledBack`, `helmRevision` = the restored revision (RFC 0002 §6.7 "状态报告 Failed 并注明已回滚"). Without rollback ⇒ `Failed/HelmFailed`.
- Shutdown: the agent cancels in-flight actions on SIGTERM and waits ≤ 30 s (`terminationGracePeriodSeconds: 60` in the agent Deployment), so Helm records `failed` rather than `pending-*` in the normal restart case.

### 7.5 Post-renderer (`postrender.go`)

`Run(in *bytes.Buffer) (*bytes.Buffer, error)`: split the stream into documents, decode each to `unstructured`, and for each object:
1. `CustomResourceDefinition` → reject `CRDInTemplates`; `Namespace` → reject `NamespaceObject`.
2. `metadata.namespace` non-empty and ≠ release namespace → reject `NamespaceViolation`.
3. Pod-template images (§5.4 rule 3) must match `^<quoted matrspace.imageRegistry>/[^@]+@sha256:[0-9a-f]{64}$`; else reject `ImageNotPinned` (first five offenders in the message).
4. Add labels `extension.matrspace.com/name=<b>` and `delivery.matrspace.com/owner=component.<b>` to top-level `metadata.labels` only (Pod templates untouched, so phase-2 adoption keeps template hashes, RFC 0003 §12.3 #4).
5. Keep every other field and annotation, in particular Helm's `postrenderer.helm.sh/postrender-filename` annotation used to rebuild the manifest (Helm v4.3.3 `annotateAndMerge`).
Re-encode with `sigs.k8s.io/yaml` in the original order. Object count → `summary.objects`.

### 7.6 Deletion and removal

On a Component BD with deletion timestamp + `delivery.matrspace.com/agent-cleanup` (puller generic, RFC 0002 §6.9):
- `deletionPolicy: Delete` → uninstall (§7.4); label the namespace `extension.matrspace.com/state=uninstalled`; delete `matr-registry-pull`; keep CRDs, CR instances in remaining namespaces and the namespace itself (design 4.7 rule 1).
- `Orphan` → drop the inventory record only.
Then the puller removes the finalizer (allowed by `matr-hub-agent-finalizer`, App. B.5). A Component BD that vanished without a deletion timestamp is an orphan (not uninstalled, reported), as for every class.

### 7.7 Status mapping (BD `/status`, total ≤ 16 KiB)

| Situation | phase | Conditions (type=status/reason) |
|---|---|---|
| Queued | Pending | — |
| Waiting on `dependsOn` | Pending | Applied=False/WaitingForDependency |
| Helm running | Applying | Applied=Unknown/InProgress |
| Done, healthy | Applied | Verified=True/SignatureValid (or Unknown/NotRequiredOnHub), Applied=True/Applied, Ready=True/Ready |
| Done, health check None | Applied | Ready=True/HealthChecksDisabled |
| Signature missing / invalid | Failed | Verified=False/SignatureUnavailable / SignatureInvalid |
| Release identity / chart / values problems | Failed | Verified=False/ReleaseIdentityMismatch, ChartInvalid; Applied=False/ValuesDigestMismatch, ValuesInvalid |
| Registry | Failed | Applied=False/RegistryNotConfigured, ChartFetchFailed |
| Post-renderer | Failed | Applied=False/PostRenderRejected (message: CRDInTemplates, NamespaceObject, NamespaceViolation, ImageNotPinned) |
| CRD | Failed | Applied=False/CRDStoredVersionRemoved, CRDNotEstablished |
| Helm | Failed | Applied=False/HelmPending, HelmFailed, RolledBack |
| Installer token not available (hub disabled) | Held | Held=True/InstallerUnavailable |
| `Extension` class | Held | Held=True/Unsupported |
| Drift found | Applied | Drifted=True/ObjectsMissing (Corrected when fixed) |
| Unhealthy after apply | Applied | Ready=False/Degraded (first failing object) |
| Deleting | Deleting | — |

Fields: `observedGeneration`, `appliedGeneration`, `appliedEpoch`, `appliedRevision` (= `spec.bundleRef.revision`), `appliedDigest` (= chart digest), `helmRevision`, `summary{objects, ready, failed}`, `failures[≤10, ≤512 B each]`, `lastAppliedTime`. Retries after `Failed`: 5 m, 10 m, 20 m, then hourly; reset on generation change.

### 7.8 Drift, health, disconnected behaviour (`drift.go`, `health.go`)

Every 10 min ±20 % per applied Component record: `action.NewGet(cfg).Run(release)`; split the release manifest; GET each object with the installer client; compute `kstatus.Compute` (`github.com/fluxcd/cli-utils/pkg/kstatus/status`, already a Helm dependency) for health. Missing objects → `Drifted=True/ObjectsMissing`; if `driftCorrection: Enabled` and the cluster has been connected within T = 15 days (RFC 0002 §6.9 "只朝收紧的方向做": re-creating component objects, which may include RBAC, is not tightening, so it stops) → Helm upgrade with the release's own stored `Chart` and `Config` (no hub needed) → `Drifted=False/Corrected`. Field-level changes are not detected (X3-D11). Disconnected: no new desired state; drift/health continue from the Helm release record; statuses are reported on reconnect (puller generic).

### 7.9 Puller integration (`internal/agent/pull/component.go` + small edits)

- Dispatch: `Component` → `ComponentApplier` (the Engine), `Extension` → `Held/Unsupported`. Contract, epoch, generation-regression, deletion-timestamp and orphan rules stay generic (MC-11).
- Ordering (RFC 0002 §6.8): Component BDs start only after the current System/Tenant pass; among Component BDs by `priority` desc, then `dependsOn` (dependency BD in the same namespace must have `appliedGeneration == generation` and `Ready=True`, else requeue 30 s).
- Separate worker pool of size 2 for Component (Helm waits up to the timeout must not delay System/Tenant); same BD serial. The tunnel readiness gate (§6.9 step 4) depends on System/Tenant only.
- Inventory (`internal/agent/apply/inventory.go`): entry gains
  ```go
  Component *ComponentRecord `json:"component,omitempty"`
  type ComponentRecord struct {
      ChartDigest, ValuesDigest, Release, Namespace, OptionsHash string
      HelmRevision int32; Verified []string /* ≤ 20 */; CRDs []string
      InProgress *struct{ Action string; StartedAt metav1.Time } `json:",omitempty"`
  }
  ```
- Reporter (`internal/agent/report`): fills `ClusterReport.status.agent.registryEndpoint` and `trustSigners` (§4.3).
- Metrics: `matr_agent_component_apply_total{bundle,result}`, `matr_agent_component_apply_duration_seconds{bundle}`, `matr_agent_component_verify_failures_total{reason}`, `matr_agent_component_drift_corrections_total{bundle}`.

---

## 8. Hub variant (`internal/controllers/hubagent/component.go`)

- The hubagent's puller (P2.7) reads `matr-cluster-<hub>` directly; X3 registers the Engine with `Side: Hub`, `Verifier: nil`, `Values` = local Secret read, `Installer` = `tokens.Source` for `matr-system/matr-installer` (minted by `matr-controller-manager`).
- Registry for the hub: synthesized `RegistryConfig{Endpoint: registryAddress/registryPrefix, CA: registryCA, DockerConfigJSON: matr-registry-reader}` from `matr-platform` (SC §12.5). Hub nodes pull images through `/etc/containerd/certs.d/<addr>/hosts.toml` written by install (SC §12.3) using `matr-registry-pull` copied into the component namespace.
- `--hub-installer-enabled=false` → Hub Component BDs → `Held/InstallerUnavailable` (no token request is attempted).
- Inventory: `matr-hubagent-inventory-<n>` (K22). Drift/health ticks as §7.8 (the hub is never "disconnected").
- Hub chart, new `templates/installer.yaml` (rendered iff `delivery.hubInstaller.enabled`): SA `matr-system/matr-installer` (`automountServiceAccountToken: false`), CRB `matr:installer:hub` → `cluster-admin`, Role + RoleBinding `matr:controller-manager:installer-token` in `matr-system` (`serviceaccounts/token` create, `resourceNames: [matr-installer]`, subject `matr-platform/matr-controller-manager`). Tenancy's hub guard allow-list already names `matr-installer` (K27).

---

## 9. Install surfaces

### 9.1 Agent renderer and chart (`internal/agent/install`, `charts/matr-agent`)

`install.Params` gains:
```go
Registry *RegistryParams // {Endpoint string; CA []byte; Username, Password string; PlainHTTP bool}
Trust    *trust.File
Installer bool           // default true (Full)
```
New part `internal/agent/install/component_part.go` renders: SA `matr-installer`, CRB `matr:installer` → `cluster-admin`, Role/RoleBinding `matr:agent:installer-token`, Secret `matr-registry` (if `Registry`), Secret `matr-trust` (if `Trust`). **Contract request to P2.5**: `install.Render` assembles its objects from parts registered with `registerPart(func(Params) ([]*unstructured.Unstructured, error))` in `init()`, so X3 (and P3.5's `query_rbac.go`) add files only; if P2.5 lands a fixed list instead, X3-W7's one-line addition to that list is sequenced after P3.5 merges.

Chart: new templates `installer-rbac.yaml`, `registry-secret.yaml`, `trust-secret.yaml`; values (append-only top-level keys):
```yaml
installer: {enabled: true}
registry: {endpoint: "", caBundle: "", plainHTTP: false, username: "", password: "", existingSecret: ""}
trust: {signers: [], rootFingerprints: [], existingSecret: ""}   # signers: [{id, pem, fingerprint}]
```
A Helm template cannot compute an SPKI digest, so `trust.signers[].fingerprint` is a required value (`matrctl cluster join -o yaml` computes it); the agent's `trust.File.Validate` rejects a mismatch and reports `Verified=False/SignatureInvalid` with "trust file invalid" for every Component until it is fixed.
`values.schema.json`: `registry.endpoint` pattern `^[a-z0-9.-]+(:[0-9]+)?(/[a-z0-9._-]+)+$`; `trust.signers[].pem` string. `hack/verify-agent-manifests.sh` parity extended to the new objects.

### 9.2 `matrctl` (`cmd/matrctl/cluster.go` flags, new `cmd/matrctl/cluster_trust.go`)

```
matrctl cluster join … [--registry-endpoint HOST[:PORT]/PREFIX] [--registry-ca-file F]
                       [--registry-username U --registry-password-file F] [--registry-plain-http]
                       [--trust-from <package dir | oci-layout:DIR | HOST/PREFIX> [--trust-version vX]] [--trust-key FILE.pub]...
matrctl cluster trust show --kubeconfig MEMBER_KUBECONFIG
matrctl cluster trust set  --kubeconfig MEMBER_KUBECONFIG (--from SRC | --key FILE.pub...) [--replace]
```
`--trust-from` / `trust set --from`: `manifest.LoadVerified` with `matrctl`'s embedded roots (offline from a package dir), take `signers.artifacts[]` whose `uses` contains `artifacts`, write `matr-trust` (`names: ["*"]`, `rootFingerprints` = roots that verified), print fingerprints. `trust set` talks only to the member's apiserver (RFC 0003 §4.4 criterion 3: offline, no hub). `--trust-key` adds raw keys (dev/e2e).

### 9.3 Hub

Values and args in §6.8 (via P3.C). `install.sh` (P4.1) needs nothing new: it already writes `matr-release` and `matr-registry-reader` (SC §13 step 10). Docs content (Chinese) handed to P4.4: built-in components page (list, enable/disable, targeting, hub installer switch), managed-cluster registry + trust setup, troubleshooting (`SignatureUnavailable` after Harbor replication, `HelmPending` recovery commands, `RegistryNotConfigured`/`RegistryMismatch`, `ImageNotPinned`).

---

## 10. Wire formats (examples)

Bundle (materialized):
```yaml
apiVersion: delivery.matrspace.com/v1alpha1
kind: Bundle
metadata:
  name: e2e-probe
  labels: {delivery.matrspace.com/builtin: "true"}
  annotations: {delivery.matrspace.com/side: cluster, delivery.matrspace.com/pod-security: baseline,
                delivery.matrspace.com/release-version: v0.3.0-dev.7, delivery.matrspace.com/manifest-digest: "sha256:…"}
spec:
  class: Component
  source: {oci: {repository: charts/e2e-probe, digest: "sha256:…", artifactType: helm-chart}}
  helm: {releaseName: e2e-probe-cluster, namespace: matr-ext-e2e-probe, values: {}}
  targets: {clusterSelector: {}, clusters: [hub]}
  applyOptions: {forceConflicts: true, driftCorrection: Enabled, deletionPolicy: Delete, timeout: 10m, healthChecks: Default, rollbackOnFailure: true}
  rollout: {strategy: AllAtOnce}
status:
  rollout: {updateRevision: 3f9a1c07be, phase: Complete}
  summary: {targeted: 2, updated: 2, ready: 2, failed: 0, unreachable: 0, skipped: 1, held: 0}
  problems: [{cluster: edge-3, reason: Excluded, message: ""}]
```
BundleDeployment:
```yaml
apiVersion: delivery.matrspace.com/v1alpha1
kind: BundleDeployment
metadata:
  name: component.e2e-probe
  namespace: matr-cluster-lab-debian
  labels: {delivery.matrspace.com/bundle: e2e-probe}
  finalizers: [delivery.matrspace.com/agent-cleanup]
spec:
  class: Component
  epoch: {sequence: 1, id: 6c1f4b2e9a7d}
  bundleRef: {name: e2e-probe, uid: 8d1…, revision: 3f9a1c07be}
  source: {oci: {repository: charts/e2e-probe, digest: "sha256:…", artifactType: helm-chart}}
  helm: {releaseName: e2e-probe-cluster, namespace: matr-ext-e2e-probe,
         valuesDigest: "sha256:5b0e…", valuesSecretRef: bdv-e2e-probe-5b0e2a91c3d4}
  applyOptions: {forceConflicts: true, driftCorrection: Enabled, deletionPolicy: Delete, timeout: 10m, healthChecks: Default, rollbackOnFailure: true}
status:
  observedGeneration: 3
  appliedGeneration: 3
  appliedRevision: 3f9a1c07be
  appliedDigest: "sha256:…"
  helmRevision: 2
  phase: Applied
  conditions: [{type: Verified, status: "True", reason: SignatureValid}, {type: Applied, status: "True", reason: Applied},
               {type: Ready, status: "True", reason: Ready}]
  summary: {objects: 7, ready: 7, failed: 0}
```
Values Secret `bdv-e2e-probe-5b0e2a91c3d4`: `immutable: true`, `data.values.json` = canonical JSON of §6.5. `matr-registry`, `matr-trust`: §7.1. Manifest row: §5.1.

---

## 11. Upstream components

| Component | Version (pin) | License | Where | Notes |
|---|---|---|---|---|
| `helm.sh/helm/v4` | v4.3.3 (= R-6 tuple Helm v4.3.3; re-pick the 4.3.x patch at the v0.3.0 freeze, G-2) | Apache-2.0 | `matr-agent`, `matr-controller-manager` | go `1.26.0`, k8s `v0.37.2`, controller-runtime `v0.25.2`: same as the repo. Its `oras-go v2.6.2` is raised by MVS to SC's v2.7.1; X3-W3 must prove `go build ./...` and Helm's `pkg/registry` tests compile (we never call Helm's registry client) |
| New transitive modules via Helm | `k8s.io/cli-runtime`, `k8s.io/kubectl`, `k8s.io/apiextensions-apiserver` v0.37.2 (Apache-2.0); `github.com/fluxcd/cli-utils` v1.2.2 (Apache-2.0, kstatus); `sigs.k8s.io/kustomize/kyaml` v0.21.2 (Apache-2.0); `github.com/Masterminds/{sprig/v3 v3.3.0, semver/v3 v3.5.0}`; `dario.cat/mergo`; `github.com/cyphar/filepath-securejoin` v0.7.0; `github.com/santhosh-tekuri/jsonschema/v6`; SQL driver set linked by `pkg/storage/driver/sql.go` (`github.com/lib/pq`, `github.com/jmoiron/sqlx`, `github.com/rubenv/sql-migrate`, `github.com/Masterminds/squirrel`); Wasm plugin runtime linked through `pkg/postrenderer` → `internal/plugin` (`github.com/extism/go-sdk`, `github.com/tetratelabs/wazero`) | each per its repository; to be confirmed by the R-8 scan | both binaries | R-8 license regeneration (`hack/release/notices.py`) runs in X3-W3's PR; any MPL-2.0 or other file-level copyleft hit (check filepath-securejoin's subpackages if linked) goes to manual review before merge. Binary size grows; see R2 |
| `github.com/Masterminds/semver/v3` | v3.5.0 (direct use for `kubernetesVersions`) | MIT | controller-manager | already pulled by Helm |
| `internal/supplychain/{oci,sigverify,trust,manifest}` | in-repo (P0.8/P1.8: `oras.land/oras-go/v2` v2.7.1, `github.com/sigstore/sigstore-go` v1.4.1) | Apache-2.0 | agent (verify, fetch), controller-manager (manifest) | one verifier for all sides (RFC 0002 §7.3, RFC 0003 §4.4) |
| zot (e2e/lab registry) | v2.1.24 (SC pin) | Apache-2.0 | kind e2e container, lab hub | Referrers API path |
| distribution | 3.x image `registry:3` (CI only) | Apache-2.0 | kind e2e C14 | fallback-tag signature path (validation 10) |

---

## 12. What to port from spikes

- `spike/10-oci-signing:spikes/10-oci-signing/internal/oci/build.go` — `chart()` (Helm OCI config + chart layer) and `pushManifest`/`singleLayerArtifact` are already ported by P0.8 into `internal/supplychain/oci/build.go`; X3 tests use them to push test charts (signed and unsigned) into an `oci-layout:` endpoint and into the e2e registry.
- `spike/10-oci-signing:…/internal/oci/pki.go` — the 9 certificate-class fixtures are ported by P0.8 (`sigverify/testdata/pki`); X3 verifier tests reuse the public-key fixtures plus the "attestation with the same key" case (must fail: predicate check).
- No Helm code exists in any spike (checked `spike/01`, `02`, `03`, `05`, `07`, `10`); `spike/02-ocm-vs-agent` only pulls Helm v3 indirectly. Nothing from `spike/01-host-provider` applies to X3.

---

## 13. Test plan

### 13.1 Unit (`go test ./internal/agent/component/... ./internal/agent/trust/... ./internal/delivery/... ./internal/supplychain/manifest/...`)

- `componentname`: allowed (release, namespace) pairs per side; BD/values Secret naming (lengths ≤ 63 with 40-char names).
- `render/component.Target`: table over Hub/Managed/SelfBuilt × selector nil/{}/labels × `clusters`/`excludeClusters` × version constraint × registry set/unset/mismatch × dependsOn; `Delete` flag per reason (X3-D13).
- `render/component.Render`: platform keys win over row/admin values; canonical JSON stable across map orders; digest/name stable; Hub namespace suffix.
- `Revision`: changes with digest/values/options, not with per-cluster injection.
- `manifest.validateBuiltinBundles`: every rule of §5.2 with a failing vector; `e2e-*` rows rejected for a release version.
- `builtin` overrides: invalid YAML, `matrspace` key, unknown row.
- `postrender`: CRD in templates, Namespace object, foreign namespace, tag image, wrong registry prefix, digest image accepted, CronJob/initContainers/ephemeralContainers covered, hook documents checked, filename annotation preserved, labels added only at top level.
- `fetch`: wrong media types, two chart layers, oversize manifest/layer (oras digest check covered by oras).
- `verify` (oci-layout endpoint, dev keys): valid → nil; no referrer → `ErrSignatureUnavailable`; other key → `ErrSignatureInvalid`; same key but attestation predicate → invalid; signer `names` not matching bundle → invalid; fallback-tag-only layout → valid.
- `trust`: PEM not P-256, fingerprint mismatch, > 8 signers.
- `helmx.Getter`: new discovery per call; token transport wraps; namespace from `ToRawKubeConfigLoader`.
- status mapping table §7.7 (pure function from engine errors).

### 13.2 envtest (kube-apiserver 1.37, `MATR_REQUIRE_ENVTEST=1`)

- **CEL** (`internal/controllers/crds/delivery_cel_test.go`): Bundle name rules, `class` ≠ Component rejected, Batched rejected, `source.inline`/`generated` on Bundle rejected; BD Component without `helm`/`bundleRef` rejected; timeout > 30 m rejected.
- **Engine** (`internal/agent/component/engine_envtest_test.go`; chart with ConfigMap, ClusterRole + ClusterRoleBinding, a CRD under `crds/` and one CR instance, a post-install hook ConfigMap; `healthChecks: None` because envtest runs no controllers; registry = `oci-layout:` endpoint, `oci.ParseEndpoint` accepts it per SC §10): install → CRD has `matr-extension` manager and `stage1:` annotation, objects labelled, release secret in `matr-ext-e2e-probe`; upgrade (changed values) → revision 2; failing upgrade (v3 adds a ConfigMap whose `data` key contains `/`, which only the apiserver rejects, after other objects were applied) → `RolledBack`, live objects equal revision 2; stored-version removal → `CRDStoredVersionRemoved`, nothing applied; uninstall → release gone, CRD and namespace kept, namespace labelled `uninstalled`; drift: delete the ConfigMap → `Check(correct=true)` re-creates it; `pending-upgrade` release planted via the Helm storage driver → `HelmPending`, no action.
- **Hub controllers** (`internal/controllers/delivery/*_test.go`; the resolver takes an injectable `EndpointFor(*corev1.ConfigMap) (oci.Endpoint, error)` so tests use an `oci-layout:` endpoint; dev root key via `MATR_DEV_TRUST_ROOTS`): manifest with two rows → two Bundles with expected spec; disabling via ConfigMap deletes one; manifest unavailable → nothing deleted, `Resolved=False`; artifact missing → no Bundle created; clusters (Hub, Managed with/without registry, SelfBuilt) → BDs and values Secrets only where expected, Hub only when named, frozen BD on version mismatch, deleted BD on label change; values Secret GC after `appliedGeneration` catches up; Bundle status counts and problems; VAP denies a Bundle write by a non-controller user and allows it for `matr-controller-manager`.

### 13.3 kind e2e (`test/e2e/components_test.go`, build tag `e2e`; `matr-hub` + `matr-member-1` + `matr-member-2`, v1.37; `matrtesttime` images)

Setup (`test/e2e/framework/registry.go`): run `zot` v2.1.24 as a container on the `kind` docker network with a TLS cert for its container IP (test PKI) and htpasswd `matr-reader`; write `/etc/containerd/certs.d/<ip>:5000/hosts.toml` + CA into each node (kind configs get `containerdConfigPatches` setting `config_path = "/etc/containerd/certs.d"`); build a dev release fixture in-process (`internal/supplychain/oci` builders + `sign` with ephemeral root/release keys): `release/manifest:v0.3.0-e2e.1` with rows `e2e-probe` and `e2e-probe-hub`, the probe chart, the pause image; push; create `matr-release`/`matr-registry-reader`; controller-manager patched with `MATR_DEV_TRUST_ROOTS`; agents joined with `--registry-*` and `--trust-key <release.pub>`.

| # | Case | Pass condition |
|---|---|---|
| C1 | Enable `e2e-probe` (members) | Both member BDs `Applied/Ready` ≤ 5 min; Pod image `<reg>/matrspace/images/registry.k8s.io/pause@sha256:…`; release `e2e-probe-cluster` in `matr-ext-e2e-probe`; Bundle `summary.ready == 2`, hub listed as not targeted |
| C2 | BD (written as `system:masters`) points at an unsigned copy of the chart | `Verified=False/SignatureUnavailable`; no release created |
| C3 | Chart signed by a key not in `matr-trust` | `Verified=False/SignatureInvalid` |
| C4 | BD `helm.namespace: kube-system` (as `system:masters`) | `Verified=False/ReleaseIdentityMismatch`; nothing applied (RFC 0002 §16 release-identity row, Component analogue) |
| C5 | Release with a tag-form image (`e2e-probe-unpinned` chart) | `Failed/PostRenderRejected` (`ImageNotPinned`); previous revision still serving |
| C6 | Upgrade to chart v0.2 (new digest via a new e2e manifest) | Helm revision +1, Ready; Bundle `updateRevision` changes and completes |
| C7 | Upgrade to `e2e-probe-failing` (readiness never reached, row timeout 2 m) | `Failed/RolledBack`; Pods of the previous revision Running; `helmRevision` = restored |
| C8 | Disable via `matr-builtin-bundles` | BDs deleted; releases uninstalled; CRD `probes.e2e.matrspace.com` and namespace remain (label `uninstalled`); finalizer removed |
| C9 | Cut member-1 egress (iptables, as MC E-tests), delete the probe Deployment on member-1 | Re-created by drift correction within one tick (the 10-min interval is taken from `internal/timescale`, P0.1, so `matrtesttime` images tick every minute) with the hub unreachable; no image pull needed |
| C10 | `includeHub: true` for `e2e-probe`, enable `e2e-probe-hub`, `hubInstaller.enabled=true` | Hub releases `e2e-probe-cluster` in `matr-ext-e2e-probe-cluster` and `e2e-probe-hub` in `matr-ext-e2e-probe-hub`; `Verified=Unknown/NotRequiredOnHub`; with `hubInstaller.enabled=false` → `Held/InstallerUnavailable` |
| C11 | `clusterSelector: {}` only | Hub not selected (`HubNotNamed`) |
| C12 | Kill the agent Pod (`--grace-period=0`) during an install wait | After restart `Failed/HelmPending` naming the release; after `helm rollback` by the test, the next retry succeeds |
| C13 | `kubernetesVersions: "<1.37.0"` override on the row (new e2e manifest) | Members skipped `IncompatibleKubernetesVersion`, existing BDs frozen (not deleted) |
| C14 | Repeat C1 + C2 with `registry:3` (distribution, no Referrers API) as the member registry | Fallback-tag discovery verifies; unsigned still `SignatureUnavailable` |
| C15 | Managed cluster with `spec.registry.endpoint` ≠ agent's endpoint | `RegistryMismatch` in Bundle problems; BD frozen |

### 13.4 Lab VMs (`hack/lab/e2e-components.sh`; ≤ 4 running VMs; all on `matr-offline`, which is an isolated libvirt network: no forward, no default route, no DNS, VM↔VM traffic on the bridge)

Topology: `ubuntu2404-off1` (hub, `--memory 8192`), `<m-debian>` (a new offline VM, named when created; managed member, kubeadm 1.36 single node from the bundle's host binaries, same procedure as plan checkpoint 3 L1), optional `<m-rocky>` (a second new VM; second managed member). Names resolve through `/etc/hosts` (`hub.example.test`).

1. Build `make release-dev RELEASE_VERSION=v0.3.0-dev.N` (includes `components.dev.yaml`; ephemeral dev keys, dev-roots binaries).
2. Hub: install from the dev package. Until P4.1's `install.sh` lands, the script runs the old install, then `matrctl hub registry setup`, `matrctl mirror push --to hub`, creates `matr-release`/`matr-registry-reader` with the same contents SC §12.5 specifies, and `helm upgrade` with `delivery.hubInstaller.enabled=true`, `delivery.builtinBundles.e2e-probe.{enabled: true, includeHub: true}`, `delivery.builtinBundles.e2e-probe-hub.enabled=true`.
3. Members: containerd `hosts.toml` + CA for `hub.example.test:5000`; create `Cluster` (Managed, `spec.registry.endpoint: hub.example.test:5000/matrspace`); join token; `matrctl cluster join --registry-endpoint hub.example.test:5000/matrspace --registry-ca-file … --registry-username matr-reader --registry-password-file … --trust-from <package dir>`; approve.
4. Assert: Bundles Complete (hub + members); Pods running from `hub.example.test:5000/…@sha256` with zero egress (offline network); `ClusterReport.status.agent.{registryEndpoint,trustSigners}` filled.
5. Negative: as hub `system:masters`, point the member BD at an unsigned chart copy → `SignatureUnavailable`.
6. Hub down: `lab.sh stop ubuntu2404-off1`; on the member delete the probe Deployment → re-created within ≤ 12 min, no pull (`crictl` events); member reboot → Pods back from the node's image store.
7. Removal: disable → uninstall on members, CRD kept.
8. Measure agent container memory (`memory.peak` of its cgroup) during the probe install and idle; record against design 9's 200 MiB target.

### 13.5 What can and cannot be proven

Provable with available resources: every mechanism case C1–C15 on kind (CI/nightly); the offline end-to-end path on real kubeadm clusters from the bundle binaries on Ubuntu 24.04 (hub), Debian 13 and Rocky 9 (managed members) with zot as the registry; signature verification with dev keys (release keys only after the P4.5 ceremony, at checkpoint 4); hub-down behaviour for already-pulled images; agent memory with the probe chart.

Not provable by X3: GPU discovery/usage (no GPU host; X4 + owner resource); metrics isolation (X2); the SelfBuilt registry path (needs X1's host agent and agent install); AlmaLinux 9 (no VM); Harbor as a member registry in the lab (validation 10 covers its storage behaviour; CI covers distribution); behaviour with large real charts such as GPU Operator (memory, wait times) until X4 supplies them; Restricted profile (deferred); scale beyond 3 member clusters; image availability for component Pods scheduled onto nodes that never pulled the image while the hub registry is down (R5).

---

## 14. Work items

Sizes in pd (S = 2, M = 4, L = 8). Batches are the plan's; "files" are exclusive to the item within its batch except generated files and `go.mod`/`go.sum` (plan §2.7). Total ≈ 43 pd, two B-line engineers (or one B + one from the C line, which is idle until X1, plan §8), calendar ≈ 5 weeks spread over Batches 1–3. Plan §7 estimated 20–25 pd; the difference is the managed-cluster registry/trust plumbing (X3-W2, part of W7), manifest-driven built-ins (W4, W9) and e2e registry infrastructure (W10). If capacity forces cuts: render BDs directly from manifest rows without materialized Bundles/status loop (−4 pd; skip reasons go to Events) and drop `matrctl cluster trust` (keep `join --trust-from`, −1 pd).

| ID | Title | Size | Batch | Depends on | Files |
|---|---|---|---|---|---|
| X3-W0 | Decision record X3-D1…D15 + RFC note texts for P4.4 | S (1, orchestrator) | 1 | P0.0 | `docs/validations/decisions-<date>-x3.md` (new) |
| X3-W1 | API: Bundle, BD Component fields, ClusterReport agent fields, CEL, constants | M (3) | 1 | P0.5a | `api/delivery/v1alpha1/{bundle_types.go,bundledeployment_types.go,component_types.go}`, `api/cluster/v1alpha1/clusterreport_types.go`, generated `zz_generated.deepcopy.go` + `config/crd/bases/*`, `internal/controllers/crds/delivery_cel_test.go` |
| X3-W2 | Agent trust/registry config, chart fetch, signature verifier adaptor | M (3) | 1 | P0.8, P0.1 | `internal/agent/trust/*`, `internal/agent/component/{registry.go,fetch.go,verify.go}` + tests |
| X3-W3 | Component engine on Helm 4 SDK v4.3.3: getter, CRDs, namespace, post-renderer, install/upgrade/rollback/uninstall, pending detection, drift/health, status mapping; dependency + license regeneration | L (8) | 1→2 | X3-W1, X3-W2, P0.1 | `internal/agent/component/{engine.go,values.go,namespace.go,crds.go,postrender.go,drift.go,health.go,status.go,engine_envtest_test.go}`, `internal/agent/component/helmx/*`, `internal/delivery/componentname/*`, `go.mod`/`go.sum`, `hack/verify-agent-identities.sh`, `mk/components.mk` |
| X3-W4 | `builtinBundles` in the release manifest (types + validation) | S (2) | 2 | P1.8 | `internal/supplychain/manifest/builtin.go` (+ test), field/call added in `internal/supplychain/manifest/{types.go,validate.go}` |
| X3-W5 | Hub pure layer: resolver (LoadVerified, overrides), targeting, per-cluster render, revision | M (3) | 2 | X3-W1, X3-W4, P1.8, P0.8 | `internal/delivery/builtin/*`, `internal/delivery/render/component/*` |
| X3-W6 | Hub controllers: Bundle materializer, `components.Sync` in the content controller, Bundle status loop, values Secret GC, RBAC markers, VAP, `delivery.yaml`; values/args rows handed to P3.C | M+ (6) | 3 | P2.7, P1.1, X3-W5 | `internal/controllers/delivery/{builtin_bundles.go,components.go,bundle_controller.go}` + tests, edits to `internal/controllers/delivery/{clustercontent_controller.go,setup.go}`, `charts/matrspace/templates/{delivery.yaml,admission-delivery.yaml}` |
| X3-W7 | Agent wiring and member install surfaces: puller dispatch + worker pool + dependsOn, inventory record, manager wiring, reporter fields, install part, agent chart templates/values, `matrctl cluster join` flags, `matrctl cluster trust` | M+ (6) | 3 | P2.5, P1.5, X3-W3 | `internal/agent/pull/component.go` + edits in `internal/agent/pull/*`, edit `internal/agent/apply/inventory.go`, edit `internal/agent/manager.go`, edit `internal/agent/report/*`, `internal/agent/install/component_part.go` (registered part, §9.1), `charts/matr-agent/templates/{installer-rbac.yaml,registry-secret.yaml,trust-secret.yaml}`, edits `charts/matr-agent/{values.yaml,values.schema.json,ci/*}`, edit `hack/verify-agent-manifests.sh`, edit `cmd/matrctl/cluster.go`, `cmd/matrctl/cluster_trust.go` |
| X3-W8 | Hub variant: hubagent Component engine (no verification, hub registry synthesis, installer switch) + hub installer identity template | S+ (3) | 3 | P2.7, X3-W3, X3-W6 | `internal/controllers/hubagent/component.go` + one registration edit in the hubagent setup file, `charts/matrspace/templates/installer.yaml` |
| X3-W9 | Release tool: components.yaml rows, image digest pinning into charts, dev probe chart and dev rows | S (2) | 3 | P2.11, X3-W4 | `hack/tools/release/builtin.go` + call sites in its `assemble`/`manifest` subcommands, `hack/release/components.yaml`, `hack/release/components.dev.yaml`, `hack/release/devcharts/e2e-probe/**` |
| X3-W10 | kind e2e C1–C15, e2e registry framework, kind containerd patch, lab script and lab run, docs content for P4.4 | M+ (6) | 3 (lab run at checkpoint 3/4) | X3-W6, W7, W8, W9; P2.5, P2.7, P2.11 | `test/e2e/components_test.go`, `test/e2e/framework/registry.go`, `test/e2e/testdata/charts/{e2e-probe-unpinned,e2e-probe-failing,e2e-probe-v2}/**`, edits `test/e2e/kind/{hub,member-1,member-2}.yaml`, `hack/lab/e2e-components.sh` |

Collision check against plan batches: Batch 1 plan items do not own `api/delivery`, `api/cluster`, `internal/agent/{trust,component}`, `internal/delivery/componentname`; Batch 2 items do not own `internal/agent/component`, `internal/supplychain/manifest`, `internal/delivery/{builtin,render/component}` (P2.5 owns named `internal/agent/*` subpackages only; P2.7 owns `render/tenant/compiled.go` only); Batch 3 items do not own `internal/controllers/delivery`, `internal/controllers/hubagent`, `internal/agent/{pull,apply,report,manager.go}`, `charts/matr-agent`, `cmd/matrctl/cluster*.go`, `hack/tools/release`, `test/e2e`, `hack/lab` (P3.5 owns only `internal/agent/install/query_rbac.go` in that package; P3.8 owns named `hack/release/*` files, not `components*.yaml` or `devcharts/`; P3.C owns the shared hub chart files, which X3 does not edit). The only conditional overlap is the `install.Render` part list (§9.1).

Checkpoints: checkpoint 1 — W1 CEL tests, W2/W3 unit + envtest green, license scan clean; checkpoint 2 — W4/W5 unit green; checkpoint 3 — W6–W8 envtest, kind C1–C15 green (nightly), lab §13.4 run once; checkpoint 4 — lab rerun on the RC built with owner keys, X2/X4 rows present.

---

## 15. Risks

| # | Risk | Mitigation |
|---|---|---|
| R1 | Helm v4.3.3 compiled against oras-go v2.6.2 while SC pins v2.7.1 (MVS raises it) | X3-W3 gate: `go build ./... && go vet ./...` plus Helm's own `pkg/registry` package compiling; fallback: pin oras to the highest version both accept, recorded in X3-W0 |
| R2 | Agent footprint: Helm SDK links kubectl/cli-runtime, kyaml, SQL drivers and the wazero Wasm runtime; GPU-Operator-sized charts render in-process; design 9 target agent ≤ 200 MiB | Measure idle and peak RSS in the lab (§13.4 step 8) and in kind with the largest available chart; Component pool size 2 → 1 if needed; set `GOMEMLIMIT`; report numbers before X4 adds GPU Operator |
| R3 | License surface grows by tens of modules | R-8 regeneration and manual review of any non-permissive hit in X3-W3's PR (plan risk 4) |
| R4 | Hard kills leave `pending-*` releases that need manual `helm rollback` (X3-D12) | Graceful shutdown cancels actions; inventory marker in the status message; troubleshooting doc |
| R5 | The hub registry is the only image source for components on SelfBuilt and Hub clusters; with the hub down, a component Pod scheduled to a node that never pulled the image cannot start (outside criterion 8, which lists system Pods only) | Documented; per-cluster cache/Spegel decision stays a design 4.10 phase-2 item |
| R6 | `delivery.hubInstaller.enabled=true` lets the controller-manager mint a hub cluster-admin token | Default off; enabling recorded per deployment; X2/X4 must state in their DRs if they need it (X2's hub-side backend does) |
| R7 | Full profile: a compromised hub can deliver any release-signed chart with arbitrary values (including image refs under the registry prefix) — accepted by RFC 0002 §7.3 last bullet and §7.4 | Same as RFC; Restricted profile in v0.6 |
| R8 | Images embedded in CRs (GPU Operator `ClusterPolicy`) escape the post-renderer check | Contract rule 8 assigns it to X4; RFC 0003 §3.6 `locations` in v0.6 |
| R9 | Strict release-identity rule (X3-D5) may not fit upstream charts that expect fixed namespaces | Wrapper charts set namespaces from the release; X2/X4 raise a DR before shipping if impossible |
| R10 | Manifest schema coordination with P1.8 (strict decoding: binaries reject manifests with unknown fields) | X3-W4 lands in Batch 2 right after P1.8; v0.3 has no upgrade promise; release tool and binaries come from the same build |
| R11 | B-line overload (plan risk 1) | Staff X3 from the C line until X1 starts, or from the E line (X4 is the first consumer) |
| R12 | Lab capacity: hub at 8 GiB plus two members at 4 GiB each on the shared server | Run the third VM only for the two-member step; otherwise two VMs |

---

## 16. Deferred (v0.6 unless noted)

`Extension` class, Installation → Bundle mapping and `spec.adopts` ownership transfer (RFC 0002 §6.3, RFC 0003 §5.4, §12.3 phase 2); per-extension install identities `matr-install-<ext>` and callback identities; admin-authored Bundles; Batched rollout, revision records, console rollback from revisions (RFC 0002 §6.7); `overrides[]`, `valuesFrom[]`, `secretsFrom[]`/`secretRefs[]`, `clusterSets`; `source.inline`, `artifactType: manifests|extension`; `DigestOnly`; Restricted profile allow-lists and local downgrade switch (RFC 0002 §7.2–§7.3); `matr-agent-local` switches; field-level chart drift and label-watch correction; default-deny NetworkPolicy for component namespaces; `installedVersion`/`OutsideUpgradeWindow`; per-cluster image caching for components (design 4.10).
