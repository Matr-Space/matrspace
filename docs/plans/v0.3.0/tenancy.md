# Implementation spec: tenancy, RBAC compilation and API tokens for v0.3.0 (phase-one exit)

| | |
|---|---|
| Area | A line: IAM, Workspace/Project, RBAC compilation, group expansion, personal access tokens (PAT), kubectl via `/clusters/{name}` |
| Target | v0.3.0 (design 11.4 phase one). Baseline: `v0.3.0-alpha.1` (`17e93d2`) |
| Exit criteria served | #2 "租户用户经控制台与经 kubectl（走网关的 `/clusters/{name}` 路径）得到相同的权限结果" (permission parity part); #6 "纳管集群…RBAC 编译可用" (compile + member-side apply; the proxy/agent/tunnel part is B line); #7 partially (hub-side virtual-resource rules `observability.matrspace.com/metrics` so the access proxy's SAR denies tenants; RFC 0001 §11.3); supports #4 (a real "cluster admin" role) and #3 (group shards bind the mcp impersonators too) |
| Normative sources | design 4.3; RFC 0001 §3.1, §4.2, §6.1, §6.3, §6.9, §6.10, §8.3, §9.1–§9.5, §10.1–§10.6, §11.1, §11.3, §14, §15, App. B.2; RFC 0002 §6.3–§6.5, §7.1–§7.2, §13.1–§13.3, App. B.4/B.7/B.9; RFC 0003 §7.6; decisions D-1..D-5, H-2, H-3, H-6, H-7, H-8, R-2, R-5 |
| Read-only inputs | `internal/authserver/directory.go` (static builtin roles only), `internal/controllers/tenant/*`, `internal/gateway/{hubproxy,clusterproxy,identity,filters}`, `internal/agent/impersonation/proxy.go`, `charts/matrspace/templates/{impersonation,platform-roles,admission,apiserver-rbac}.yaml`, `api/iam`, `api/tenant` |

Conventions: "§" = RFC 0001 unless prefixed. "MUST" = needed for the exit criteria. Every identifier below is normative for implementation; where the RFC left a name open, this spec picks one and says so ("named here").

---

## 0. TL;DR of the design choices (minimal subset)

1. **One compiler, two outputs.** A pure library `internal/rbac/compile` flattens `RoleTemplate`s into roles once; a hub controller writes the *hub-side* RBAC directly (identity `matr-rbac-compiler`); a cluster renderer writes the *member-side* RBAC as `Tenant`/`System` `BundleDeployment`s per cluster (RFC 0002 §6.3–§6.5) – **including the hub cluster**, applied in-process by `matr-controller-manager` (RFC 0002 §13.1 "下发的机制只有一套"). This retires the alpha.1 deviation #3/#4 (static roles, project controller writing RoleBindings directly).
2. **Four scopes, four role kinds, four binding kinds** exactly as §10.1/§14, groups exactly as §10.2. Bindings only to groups on member clusters (design 4.3 constraint 1). Tenants only create bindings (H-2 §17#2). Built-in catalog shipped in the binary.
3. **Group expansion in the gateway** (§4.2 step 11, §10.4): full set from an informer-backed index → trim by target → intersect with the *applied* impersonator group list (hub side in gateway, member side in agent) → soft 100 / hard 256 / 64 KiB (D-4, temporary values).
4. **Impersonator "可模拟谁" group lists are compiled and sharded per workspace** (§10.3, App. B.2), separately for hub-role and member-role impersonators.
5. **kubectl = PAT bearer token on `/clusters/{name}`** (§6.3). `matrctl login` (OIDC exec plugin, DPoP) is deferred to v0.6. PAT format `matr_pat_<id>_<secret>`, `AccessToken` in `matr-identity`, scope `read|write|admin` × {unrestricted | `workspace:<w>` | `cluster:<c>`}, enforced at gateway step 10 *and* by a `scope=read` admission policy on hub and members.
6. **Tenant-visible console needs**: members tabs (workspace/project/cluster), access-token page with kubeconfig download, tenant navigation from `/oauth/userinfo` memberships. The full "租户视角" stays v0.6 (design 11.3 D line).
7. **Deferred**: WorkspaceQuota/ResourceQuota, default NetworkPolicy, PlatformServiceAccount, `matrctl login`, restricted agent profile, namespace import, tenant-defined roles, upstream group mapping (unless IdP area lands it), bucket doubling.

---

## 1. Baseline and gaps (alpha.1 → v0.3.0)

| Topic | alpha.1 (code) | v0.3.0 (this spec) |
|---|---|---|
| Roles | 2 hard-coded GlobalRoles (`iamv1alpha1.BuiltinGlobalRoles`); hub rules static in `charts/matrspace/templates/platform-roles.yaml`; `GlobalRole/WorkspaceRole/ProjectRole/MemberClusterRole/RoleTemplate` specs are `TODO` | Typed specs, built-in catalog, compiled hub + member RBAC |
| Bindings | Only `GlobalRoleBinding` typed; WRB/PRB/MCRB specs empty | All four typed; bind-escalation VAP (§10.1) |
| Group expansion | `authserver.Directory.Groups`: lists **all** GRBs per request, only builtin roles, no trimming, no intersection, no limits | Index + trim + intersect + limits (§10.4), groups of all four scopes, `Group` members |
| Impersonator groups | Static `ClusterRole matr:impersonator:groups:platform` (3 names) bound to both hub and member console impersonators | Compiled shards `matr:hub-impersonator:groups:*` / `matr:impersonator:groups:*` |
| Env namespaces | `ProjectReconciler` creates namespace + RoleBindings to k8s `admin`/`view` + impersonator RB directly | `NamespaceClaim` → tenant shard BD → in-process tenant syncer with `matr-applier-tenant` |
| Project hub ns | none | `matr-proj-<project UID>` (§10.1, H-2 §17#15) |
| API tokens | none (`/oauth/*` 501 except login/logout/userinfo) | PAT issuance/list/revoke, PAT authenticator on `/apis` `/clusters` |
| kubectl | only via admin kubeconfig on host | `kubectl --server https://<hub>/clusters/<c> --token matr_pat_…` |

---

## 2. Contradictions and gaps found (RFC ↔ code, RFC ↔ RFC) and the resolution used here

| # | Finding | Resolution in this spec |
|---|---|---|
| C1 | `api/iam/v1alpha1/globalrolebinding_types.go`: `SubjectKind` enum is `User;Group`; §10.1 allows `PlatformServiceAccount` subjects. | Keep `User;Group` in v0.3.0 (PSA has no credentials until v0.6); add `PlatformServiceAccount` to the enum in v0.6 together with client-credentials. Documented deviation. |
| C2 | Chart `platform-roles.yaml` installs hub-side `ClusterRoleBinding matr:global:platform-admin`; §10.3 reserves `matr:global:<角色>` for the **member-side** CRB name. In single-cluster mode both live in the same apiserver → collision. | Hub-side compiled objects use prefix `matr:hub:` (§5). The static chart objects are deleted. |
| C3 | §10.3 "hub 上角色仍按模板聚合（RoleTemplate 带平台聚合标签）". Writing an aggregated ClusterRole requires `*`/`*` or `escalate` (RFC 0002 App. A #13), i.e. the compiler would need `escalate`. | Flatten on the hub too (same code path as member side). The compiler identity then only needs to *hold* the platform-group rules it writes (§9). No platform aggregation label exists; the §15 test "聚合标签受保护" becomes "compiled objects (label `iam.matrspace.com/compiled=hub`) writable only by `matr-rbac-compiler`". Deliberate deviation, least-privilege motivated. |
| C4 | RFC 0002 §7.2 restricted profile: `matr-applier-system` may only **update** two chart-created impersonator ClusterRoles; §10.3 requires dynamic per-workspace shards `matr:impersonator:<通道>:groups:<分片>`. Not satisfiable together. | v0.3.0 supports **Full** profile only for Managed clusters (restricted deferred). Proposal for v0.6: chart pre-creates N=32 fixed shards `matr:impersonator:groups:h00..h31`, workspaces hashed into them, restricted applier updates them under `resourceNames`. |
| C5 | RFC 0002 §13.3 ④ delivers guard 5 ("被模拟的平台用户…不能写集群级资源、不能写无归属标签命名空间") to the hub. On the hub `/apis` also impersonates a `matr:`-prefixed user (`matr:proxy`, D-2/H-7) and writes cluster-scoped `Workspace` and objects in unlabelled `matr-ws-*` → guard 5 as written blocks all `/apis` writes. | Hub instance of guard 5 adds `matchConditions`: `extra['matrspace.com/path'] == ['member']`. |
| C6 | Tenant ceiling (RFC 0002 App. B.9) gives `namespaces: get,list,watch,create,patch` (no `delete`), but RFC 0002 §6.5 lets the tenant applier delete a namespace marked `matrspace.com/deletion: Requested`. | Add `delete` on `namespaces` to the ceiling; guard 1 allows DELETE only when `oldObject` carries `matrspace.com/owner` **and** annotation `matrspace.com/deletion: Requested`. |
| C7 | RFC 0002 §7.2 says guard 3 ("`matr:role:global:`/`matr:role:cluster:` only get/list/watch, non-sensitive") is also delivered on **Full** profile, while §7.1 table puts within-ceiling global/cluster roles (which may have writes) into `tenant.cluster` on Full. | Compiler routes **any** global/cluster role with a write verb or sensitive resource to `system.admin` on Full (applied by `matr-applier-system`), so `tenant.cluster` is read-only/non-sensitive on every profile and guard 3 is uniform. |
| C8 | §10.4: hub cluster-scoped requests carry only `matr:authenticated` + global groups. A workspace admin therefore cannot even `GET` its own `Workspace` (cluster-scoped). §10.4 allows "hub 上集群级绑定引用的其他组" but says there are none. | Add per-(scope object, role) cluster-scoped grants (`matr:hub:workspace:<ws>:<role>` on `workspaces` with `resourceNames:[ws]`, same for `clusters`), and trim *named* cluster-scoped requests on `workspaces/<ws>` / `clusters/<c>` to include that scope's groups only. Collection lists stay global-only (console uses userinfo memberships). Mirrors §10.1's per-(project, role) Role for `Project`. |
| C9 | `clusterv1alpha1.HubClusterName = "host"`; RFC 0002 §13.3 says default `hub`. | Out of scope to rename (installed base); group names use whatever name is configured. Noted for B line. |
| C10 | Console `WORKSPACE_NAME_MAX = 55` (`routes/workspaces.tsx`) but CRD rejects > 40 (`workspace_types.go` XValidation). Project likewise ≤ 40. | Console limit → 40 (group name length budget in §10.2 relies on it). |
| C11 | §9.1 "impersonator 令牌一律带绑定对象" – not possible (R-5). | Not this area; the new identities (`matr-rbac-compiler`, `matr-applier-*`) use the same `internal/tokens` 600 s unbound tokens until A-line follow-up #1 resolves R-5. |
| C12 | `AccessToken` namespace not specified (§9.1 "所在命名空间"; code comment says TBD). | `matr-identity` (named here). Quota-capped, only gateway writes, hubproxy refuses `/apis` access to it (§12.6). |
| C13 | §6.3/§6.10: PAT issuance needs per-operation reauth via the independent auth origin (H-2), which is A-line follow-up #2 (not in alpha.1). | Use the §6.10 `Matr-Reauth` flow if the auth-server work item lands it; otherwise fallback "session `auth_time` ≤ 5 min" (forced re-login `/login?prompt=login`). Fallback is a flagged deviation that must be removed before any same-origin plugin runtime ships (v0.6). |
| C14 | alpha.1 env namespaces bind k8s built-in `admin`/`view`; guard 2 (B.7) only allows `roleRef` `matr:role:*`. | Replaced by compiled `matr:role:*` roles. alpha.1 namespaces are migrated (§8.6). |
| C15 | Alpha.1 group list `matr:impersonator:groups:platform` is channel-less and shared hub/member; §10.3/App. B.2 name per channel `matr:impersonator:<通道>:groups:<分片>`. | Keep **channel-less** shards bound to both channel SAs of the same side (content is identical per channel; halves objects and the 5,000-name budget is counted once). Deliberate simplification of the name pattern. |
| C16 | RFC 0002 §7.2: on Full profile guards are delivered via `system.guards` (hub-updatable). | v0.3.0 ships guards 1/3/§10.5#6/scope statically in `charts/matr-agent` (stricter: hub cannot weaken them). `system.guards` deferred. |
| C17 | `safeContentType` (clusterproxy) whitelists only OpenAPI **v2** protobuf. kubectl `explain` uses OpenAPI v3; JSON works today, protobuf v3 would be rewritten to an octet-stream attachment. | Add `application/com.github.proto-openapi.spec.v3@v1.0+protobuf` to the whitelist; the kubectl workflow test (§15) covers `explain`. |

---

## 3. API changes (module `api/`, `v1alpha1`, regenerate with `make generate`)

All "immutable" rules use `x-kubernetes-validations: self == oldSelf` (§14 last paragraph). All role names are DNS labels ≤ 63 (§10.2): add to the four role kinds:
`+kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$') && size(self.metadata.name) <= 63"`.
Not to `RoleTemplate` (DR K-105, 2026-12-11): extension templates are named `<扩展名>.<名>` (RFC 0003 §10.1), and template names never reach group names or member-cluster object names; they stay DNS subdomains (≤ 253). The `<扩展名>.` prefix is checked by the RFC 0003 §7.6 controller and admission policy.

### 3.1 `iam.matrspace.com`

```go
// roletemplate_types.go
type RoleLevel string // +kubebuilder:validation:Enum=Global;Cluster;Workspace;Project
const (RoleLevelGlobal RoleLevel = "Global"; RoleLevelCluster = "Cluster"; RoleLevelWorkspace = "Workspace"; RoleLevelProject = "Project")

type RoleTemplateSpec struct {
    DisplayName string `json:"displayName,omitempty"` // ≤128
    Description string `json:"description,omitempty"` // ≤1024
    // Levels lists the role levels allowed to include this template. Required, 1..4, listType=set.
    Levels []RoleLevel `json:"levels"`
    // AggregateTo: roles this template is merged into (RFC 0003 §7.6 spec.aggregateTo[]). ≤32.
    AggregateTo []RoleTemplateTarget `json:"aggregateTo,omitempty"`
    // HubRules: rules on hub platform resources (§10.1 "对 hub 平台资源的规则"). ≤64.
    HubRules []rbacv1.PolicyRule `json:"hubRules,omitempty"`
    // MemberRules: rules on member-cluster Kubernetes resources (§10.1). ≤64.
    MemberRules []rbacv1.PolicyRule `json:"memberRules,omitempty"`
}
type RoleTemplateTarget struct {
    Kind string `json:"kind"` // Enum=GlobalRole;MemberClusterRole;WorkspaceRole;ProjectRole
    Name string `json:"name"` // DNS label
}
type RoleTemplateStatus struct { ObservedGeneration int64; Conditions []metav1.Condition } // Ready: Valid|Invalid
```
CRD CEL on `RoleTemplateSpec` (§10.3 forbidden list; RFC 0002 §7.2 guard 3):
- `self.memberRules.all(r, !has(r.nonResourceURLs) && r.apiGroups.all(g, g != '*') && r.resources.all(x, x != '*') && r.verbs.all(v, v != '*' && v != 'escalate' && v != 'bind' && v != 'impersonate' && !v.startsWith('impersonate:') && !v.startsWith('impersonate-on:')))`
- `self.hubRules.all(r, !has(r.nonResourceURLs) && r.verbs.all(v, v != 'impersonate' && !v.startsWith('impersonate:') && !v.startsWith('impersonate-on:')) && r.apiGroups.all(g, g in ['iam.matrspace.com','tenant.matrspace.com','cluster.matrspace.com','extension.matrspace.com','delivery.matrspace.com','ops.matrspace.com','observability.matrspace.com']))` (Cluster API resources per RFC 0004 §21 and `*.ext.matrspace.com` are added when C line / extension framework land).
- `self.levels.exists(l, l == 'Workspace' || l == 'Project') || ...` – no extra rule; level filtering is done by the compiler.

```go
// four role kinds share:
type RoleSpec struct {
    DisplayName string `json:"displayName,omitempty"`
    Description string `json:"description,omitempty"`
    // Templates are RoleTemplate names; content = Templates ∪ {t | t.aggregateTo ∋ this role}. ≤64, listType=set.
    Templates []string `json:"templates,omitempty"`
}
type GlobalRoleSpec struct {
    RoleSpec `json:",inline"`
    // BindClusterAdmin: on Full-profile member clusters also bind the group to cluster-admin via system.admin
    // (§10.3 "平台内置的集群管理员角色是唯一例外"). Ignored on Hub-type and Restricted clusters (§9.5, RFC 0002 §13.3).
    BindClusterAdmin bool `json:"bindClusterAdmin,omitempty"`
}
type MemberClusterRoleSpec = same as GlobalRoleSpec
type WorkspaceRoleSpec struct {
    RoleSpec `json:",inline"`
    // GlobalRoleSubjects: global roles whose group (matr:global:<r>) is added as an extra subject of this role's
    // RoleBinding in every environment namespace (member side only). Named here; see §6 note.
    GlobalRoleSubjects []string `json:"globalRoleSubjects,omitempty"` // ≤8
}
type ProjectRoleSpec struct { RoleSpec `json:",inline"` }

type RoleStatus struct { // embedded in all four *Status types
    ObservedGeneration int64
    Conditions []metav1.Condition          // Ready: Compiled | TemplateNotFound | TemplateLevelMismatch | InvalidRules
    EffectiveTemplates []string            // sorted
    HubRuleCount, MemberRuleCount int32
    // Clusters where the role is not delivered (exceeds tenant ceiling / Hub / Restricted), ≤50, then truncated.
    UndeliveredClusters []UndeliveredCluster // {name, reason: ExceedsTenantCeiling|NotReadOnlyOnHub|ClusterAdminNotOnHub}
}
```
Remove `iamv1alpha1.BuiltinGlobalRoles` gating from expansion; keep constants `GlobalRolePlatformAdmin/Viewer` and `GlobalRoleGroup` (the canonical name functions move to `internal/rbac/names`, §5; a unit test asserts both agree).

Bindings (GRB exists; add the same spec to WRB, PRB, MCRB):
```go
type RoleBindingSpec struct {
    // RoleRef names the role of the matching kind (GlobalRole for GRB, ...). Immutable.
    RoleRef RoleRef `json:"roleRef"`     // {name}, DNS label
    Subjects []Subject `json:"subjects"`  // 1..256; Subject{Kind User|Group, Name}
}
type RoleBindingStatus struct {
    ObservedGeneration int64
    Conditions []metav1.Condition // Ready; SubjectsResolved (reason UnknownSubjects, message lists ≤10)
    // MemberClusterRoleBinding only: platform Cluster metadata.uid seen at first reconcile (§10.2). Expansion only
    // trusts the binding while this equals the current Cluster UID.
    ClusterUID string `json:"clusterUID,omitempty"`
}
```
Printer columns: `Role` (`.spec.roleRef.name`), `Subjects` (count via JSONPath not possible → omit), Age.

`Group`:
```go
type GroupSpec struct {
    DisplayName, Description string
    Members []string `json:"members,omitempty"` // User names, ≤1000, listType=set   (local membership)
    ExternalGroups []ExternalGroup `json:"externalGroups,omitempty"` // {identityProvider, name}; §8.4. Field added now,
    // honoured by expansion only when User.spec.identities exists (auth-server area); else ignored.
}
```

`User` (add; the auth-server area adds `spec.identities[]` per §8.4):
```go
// LastInteractiveLoginTime: written only by the gateway (VAP §13.5) on interactive login, at most once per hour.
// Drives PAT suspension (§6.3, §8.4: 30 days). spec, not status, because restore drops status (design 4.6).
LastInteractiveLoginTime *metav1.Time `json:"lastInteractiveLoginTime,omitempty"`
```
Add finalizer constant `UserCleanupFinalizer = "iam.matrspace.com/user-cleanup"`.

`AccessToken` (namespaced, always in `matr-identity`; spec immutable):
```go
type AccessTokenSpec struct {
    Owner AccessTokenOwner `json:"owner"`      // {kind: User, name, uid}; kind enum User (PlatformServiceAccount in v0.6)
    SecretHash string `json:"secretHash"`      // "sha256:<64 hex>", see §12.1
    Scope AccessTokenScope `json:"scope"`
    ExpiresAt metav1.Time `json:"expiresAt"`
    HubEpochSequence int64 `json:"hubEpochSequence"` // HubEpoch/current spec.sequence at issuance (§7.4); 0 if absent
    Description string `json:"description,omitempty"` // ≤256
}
type AccessTokenScope struct {
    Operation string `json:"operation"`            // Enum=read;write;admin (§6.3, no "all" default)
    Workspaces []string `json:"workspaces,omitempty"` // ≤16 DNS labels
    Clusters []string `json:"clusters,omitempty"`     // ≤16
}
```
Labels set by the gateway: `iam.matrspace.com/owner-uid: <uid>`, `iam.matrspace.com/owner: <user name>`. Printer columns: Owner, Operation, Expires.

### 3.2 `tenant.matrspace.com`

`Workspace`:
```go
// Clusters authorised for this workspace's environments (design 4.3 constraint 3; §10.5 #3). Names of platform
// Clusters, ≤256, listType=set. Writable only by holders of update on workspaces (platform admin; tenant roles do
// not get it, §6). Selector form (RFC 0002 §6.6) deferred.
Clusters []string `json:"clusters,omitempty"`
// status:
Clusters []WorkspaceClusterStatus `json:"clusters,omitempty"` // {name, uid, authorized bool, reason}
```
`Project` (spec):
```go
// EnvironmentDeletionPolicy: what happens to environment namespaces when an environment is removed or the project
// is deleted. Retain (default) → namespace kept and marked matrspace.com/state=disabled (RFC 0002 §6.5);
// Delete → rendered with matrspace.com/deletion=Requested until reported deleted (explicit op, §12.3 reference).
EnvironmentDeletionPolicy string `json:"environmentDeletionPolicy,omitempty"` // Enum=Retain;Delete, default Retain
```
Add XValidation on `ProjectSpec` (env cluster/namespace immutable, already documented in the type comment):
`oldSelf.environments.all(o, !self.environments.exists(e, e.name == o.name) || self.environments.exists(e, e.name == o.name && e.cluster == o.cluster && (has(e.namespace) ? e.namespace : '') == (has(o.namespace) ? o.namespace : '')))` (transition rule, `optionalOldSelf: false`).

`Project` status additions: `HubNamespace string` (`matr-proj-<uid>`, §10.1/§14); per env `Claim string` (NamespaceClaim name), `Phase` adds `Disabled`; conditions `NamespacesClaimed` (reason `Conflict`), `EnvironmentsConfirmed` (reason `ClusterUIDChanged`), per §14 condition table.

`NamespaceClaim` (cluster-scoped, name `<clusterID>.<namespace>`, spec immutable; §10.5 #1):
```go
type NamespaceClaimSpec struct {
    Cluster ClaimCluster `json:"cluster"`   // {name, clusterID, uid}
    Namespace string `json:"namespace"`
    Project ClaimProject `json:"project"`   // {workspace, name, uid}
    Imported bool `json:"imported,omitempty"` // v0.3.0: VAP rejects true (import deferred)
}
```
`WorkspaceQuota`: unchanged (deferred, §16).

### 3.3 `cluster.matrspace.com` (fields owned by B line; needed here)

- `ClusterSpec.Tenancy *ClusterTenancy{AllowNewEnvironments *bool}` (RFC 0002 §13.3; no CRD default, H-2).
- `ClusterSpec.Agent.PrivilegeProfile` (`Full|Restricted`, RFC 0002 §7.2) – if B line has not added it, the renderer treats non-Hub clusters as `Full`.
- `ClusterStatus.RBAC *ClusterRBACStatus{RoleBindings, RoleBindingBudget, GroupNames, GroupNameBudget int32}`; conditions `RoleBindingBudget`, `GroupListBudget` with reasons `NearLimit`, `Exhausted` (§14), writer = cluster renderer.

### 3.4 `delivery.matrspace.com` / `ops.matrspace.com` (B line owns; minimum fields this area relies on)

`BundleDeployment`: `spec.class` (`System|Tenant|Component|Extension`), `spec.epoch{sequence,id}`, `spec.source.generated{digest, encoding: "gzip+json", parts[]{configMapName, digest, size}}`; `status{observedGeneration, appliedEpoch, appliedGeneration, appliedDigest, phase, conditions, summary{objects,ready,failed}, failures[], namespaces{deleting[],deleted[]}, lastAppliedTime}`; finalizer `delivery.matrspace.com/agent-cleanup` (RFC 0002 §6.3, App. B.4). `HubEpoch` singleton `current`: `spec.sequence int64`, `spec.id string` (RFC 0002 §12.1). If B line has not landed these when this work starts, A line adds exactly these fields (no others) and creates `HubEpoch/current{sequence:1,id:<12 hex>}` at first controller start.

---

## 4. Names (single source of truth: new package `internal/rbac/names`)

Pure Go, no k8s deps besides `strings`; used by gateway, agent, compiler, tests and (via `make generate`) the chart.

| Object | Name | Where | Source |
|---|---|---|---|
| all-users group | `matr:authenticated` | assertion/impersonation | §10.2 |
| global group | `matr:global:<role>` | | §10.2 |
| cluster group | `matr:cluster:<cluster name>:<role>` | | §10.2 |
| workspace group | `matr:workspace:<ws>:<role>` | | §10.2 |
| project group | `matr:project:<ws>:<project>:<role>` | | §10.2 (≤ 13+40+1+40+1+63 = 158 B) |
| member role ClusterRole | `matr:role:<global\|cluster\|workspace\|project>:<role>` | member, `tenant.roles` / `system.admin` | §10.3 |
| member CRB | `matr:global:<role>`, `matr:cluster:<role>` | member, `tenant.cluster` / `system.admin` | §10.3 |
| member RB (per env ns) | `matr:workspace:<role>`, `matr:project:<role>` | env namespaces, `tenant.ws.<ws>.<bucket>` | §10.3 |
| cluster-admin CRB | `matr:admin:global:<role>`, `matr:admin:cluster:<role>` → `cluster-admin` | member Full only, `system.admin` | named here |
| member group shards | ClusterRole + CRB `matr:impersonator:groups:platform`, `matr:impersonator:groups:ws:<ws>`, `…:ws:<ws>:<n>` (n≥1) | member, `system.impersonation`; label `iam.matrspace.com/impersonator-groups=member` | §10.3 (C15) |
| Hub-type env impersonator RB | `matr:impersonator:console:environment` → ClusterRole of same name (chart) | env ns on Hub cluster, `system.impersonation` | §9.2, RFC 0002 §13.3 ③ |
| hub role ClusterRole | `matr:hub:role:<level>:<role>` | hub; label `iam.matrspace.com/compiled=hub` | named here (C2) |
| hub CRB (global) | `matr:hub:global:<role>` | hub | named here |
| hub RB (cluster) | `matr:hub:cluster:<role>` in `matr-cluster-<c>` (and `matr-capi-<c>` when it exists, §10.3) | hub | named here |
| hub RB (workspace) | `matr:hub:workspace:<role>` in `matr-ws-<ws>` and every `matr-proj-<uid>` of ws | hub | §10.1/§10.3 |
| hub RB (project) | `matr:hub:project:<role>` in `matr-proj-<uid>` | hub | §10.1 |
| scope-object grants | ClusterRole+CRB `matr:hub:workspace:<ws>:<role>`; ClusterRole+CRB `matr:hub:cluster:<c>:<role>`; Role+RB `matr:hub:project:<p>:<role>` in `matr-ws-<ws>` | hub | §10.1 (project) + C8 |
| hub group shards | ClusterRole + CRB `matr:hub-impersonator:groups:platform`, `matr:hub-impersonator:groups:ws:<ws>[:<n>]`; label `iam.matrspace.com/impersonator-groups=hub` | hub | §10.3, §10.4 |
| static hub self-service | ClusterRole+CRB `matr:hub:authenticated` (role catalogue read); ClusterRole `matr:hub:self-service-tokens` + RB of same name in `matr-identity` | chart | named here |
| BDs | `tenant.roles`, `tenant.cluster`, `tenant.ws.<ws>.<bucket>`, `system.impersonation`, `system.admin` in `matr-cluster-<c>` | hub | RFC 0002 §6.3 |
| owner label (applied objects) | `delivery.matrspace.com/owner: tenant.ws.<ws UID>` / `tenant.roles` / `tenant.cluster` / `system.<use>` | member | RFC 0002 §6.5 |
| env ns owner | `matrspace.com/owner: <NamespaceClaim UID>` | member | RFC 0002 §6.5 |
| env ns state | `matrspace.com/state: disabled`; annotation `matrspace.com/deletion: Requested` | member | RFC 0002 §6.5 |
| hub ns scope label | `tenant.matrspace.com/scope: workspace\|project\|cluster` on `matr-ws-*`, `matr-proj-*`, `matr-cluster-*` | hub | named here |
| authorised cluster label | `clusters.tenant.matrspace.com/<cluster name>: <cluster UID>` on `matr-ws-<ws>` | hub | §10.5 #3 (key by name for CEL lookup, value UID) |

Functions: `Authenticated`, `Global(role)`, `Cluster(c, role)`, `Workspace(ws, role)`, `Project(ws, p, role)`, `Parse(group) (Scope{Level, Cluster, Workspace, Project, Role}, ok)`, `MemberRole(level, role)`, `HubRole(level, role)`, `ShardName(side, ws string, n int)`, `ProjectHubNamespace(uid)`. Unit tests: round-trip, every segment rejects `:`, max length ≤ 200 B (§10.2).

---

## 5. Built-in catalog (`internal/rbac/builtin/catalog.yaml`, `//go:embed`)

Applied by `matr-controller-manager` at start (server-side apply, field manager `matr-builtin`, `force: true`), label `iam.matrspace.com/builtin: "true"`. Admin edits to built-ins are overwritten on restart (documented, "内置角色随版本发布", §10.1). `matrctl user create` stops creating GlobalRoles (`ensureBuiltinRoles` removed) and instead waits ≤ 60 s for `GlobalRole/<role>` to exist.

Resource lists for member rules live in Go (`internal/rbac/ceiling`): `NamespacedWorkload` (B.9 namespaced list), `NonSensitiveRead` (= current `matrspace.nonSensitiveRead` helper), `Sensitive` = {`secrets`, `pods/exec`, `pods/attach`, `pods/portforward`, `serviceaccounts/token`, `nodes/proxy`} (RFC 0002 §7.2 guard 3). `make generate` renders the chart helper and the agent-chart tenant ceiling from the same lists, so they cannot drift.

RoleTemplates (all built-in member rules are explicit – no wildcards – and ⊆ tenant ceiling; unit-tested):

| Template | Levels | hubRules | memberRules |
|---|---|---|---|
| `platform-manage` | Global | 6 platform groups + `observability.matrspace.com`: `*` on `*` | – |
| `platform-view` | Global | same groups: get/list/watch on `*` | – |
| `cluster-view` | Global, Cluster | `observability.matrspace.com` `metrics` get (cluster-level checks happen in `matr-cluster-<c>`, §11.3) | `NonSensitiveRead` get/list/watch + `pods/log` get |
| `cluster-manage` | Cluster | `clusters` get (split by name, C8); `clusterreports` get/list/watch; `memberclusterrolebindings` all verbs; `memberclusterroles` `bind` | – |
| `cluster-members-view` | Cluster | `clusters` get (split by name); `memberclusterrolebindings` get/list/watch | – |
| `workspace-view` | Workspace | `workspaces` get (split by name); `projects`, `workspacerolebindings` get/list/watch | – |
| `workspace-manage` | Workspace | `projects` create/update/patch/delete; `workspacerolebindings` all; `workspaceroles` `bind`; `projectrolebindings` all; `projectroles` `bind` | – |
| `project-view` | Workspace, Project | `projects` get (split by name for Project level); `projectrolebindings` get/list/watch | – |
| `project-manage` | Project | `projects` get/update/patch (split); `projectrolebindings` all; `projectroles` `bind` | – |
| `env-view` | Global, Workspace, Project | – | namespaced non-sensitive read: the part of `ceiling.HubNonSensitive` that `ceiling.Namespaced` covers (`pods`, `pods/log` get, `services`, `endpoints`, `configmaps`, `events`, `persistentvolumeclaims`, `serviceaccounts`, `resourcequotas`, `limitranges`, `replicationcontrollers`, apps/*, batch/*, autoscaling, `ingresses`, `networkpolicies`, `poddisruptionbudgets`, `endpointslices`, `events.k8s.io/events`, `metrics.k8s.io/pods`), `namespaces` get. `replicationcontrollers` and `metrics.k8s.io/pods` added by DR K-106 (2026-12-11): alpha bound the built-in `view` here, which has `replicationcontrollers` and, with metrics-server installed, `metrics.k8s.io/pods` through aggregation |
| `env-edit` | Global, Workspace, Project | – | env-view ∪ 8 verbs on workloads/services/configmaps/**secrets**/pvc/jobs/cronjobs/ingresses/hpa/pdb, `deployments/scale`, `statefulsets/scale`, `replicasets/scale`, get+create on `pods/exec`,`pods/attach`,`pods/portforward` (§9.2: get and create together), `serviceaccounts` create/update/patch/delete |
| `env-admin` | Global, Workspace, Project | – | env-edit ∪ `roles`,`rolebindings` all verbs, `networkpolicies` write |

Roles:

| Kind / name | templates | extras |
|---|---|---|
| GlobalRole `platform-admin` | platform-manage, cluster-view | `bindClusterAdmin: true` |
| GlobalRole `platform-viewer` | platform-view, cluster-view | – |
| MemberClusterRole `admin` | cluster-manage, cluster-view | `bindClusterAdmin: true` |
| MemberClusterRole `viewer` | cluster-view, cluster-members-view | – |
| WorkspaceRole `admin` | workspace-manage, workspace-view, project-view, env-admin | `globalRoleSubjects: [platform-admin]` |
| WorkspaceRole `viewer` | workspace-view, project-view, env-view | – |
| WorkspaceRole `member` | workspace-view | – |
| ProjectRole `admin` | project-manage, project-view, env-admin | – |
| ProjectRole `developer` | project-view, env-edit | – |
| ProjectRole `viewer` | project-view, env-view | – |

Note on `globalRoleSubjects`: on Hub-type clusters a platform admin cannot get namespaced writes through a CRB (guard 2/3, RFC 0002 §13.3 ②). alpha.1 gave platform admins `admin` in every env namespace; keeping that without breaking §10.3 ("每个（租户角色 × 命名空间）至多一个 RoleBinding，绑定的是平台组") is done by adding `matr:global:platform-admin` as a *second subject* of the existing `matr:workspace:admin` RoleBinding. No extra RoleBindings, groups only, passes guard 2. This is an addition to §10.3, flagged.

Static (chart, not compiled): `matr:hub:authenticated` = get/list/watch on `globalroles, memberclusterroles, workspaceroles, projectroles, roletemplates` bound to group `matr:authenticated`; `matr:hub:self-service-tokens` = `iam.matrspace.com accesstokens create` bound in `matr-identity` to `matr:authenticated` (permission point for PAT issuance, §11.1 "授权服务器的自有端点").

---

## 6. Compiler library `internal/rbac/compile` (pure, no client)

Input `Snapshot`: templates, four role kinds, four binding kinds, Groups, Workspaces, Projects (+status), NamespaceClaims, Clusters. Output is deterministic (sorted; golden-file tested).

### 6.1 Flatten (`func Flatten(kind, role, templates) (Flat, []Problem)`)
1. `T = role.spec.templates ∪ {t | (kind, role.name) ∈ t.spec.aggregateTo}`; missing names → Problem `TemplateNotFound` (compile the rest: RBAC is additive, missing = fewer permissions).
2. Drop t whose `levels` ∌ level(kind) → Problem `TemplateLevelMismatch`.
3. `hub = canonical(∪ t.hubRules)`, `member = canonical(∪ t.memberRules)`. `canonical`: sort each slice field, dedupe identical rules, merge rules with equal (apiGroups, resources, resourceNames, nonResourceURLs) by verb union, sort rules by JSON.
4. Re-validate CEL constraints in Go (defence in depth; same predicates as §3.1).
5. **Scope-object split** (C8, §10.1): for level Workspace, rules on `tenant.matrspace.com/workspaces`; Project → `tenant.matrspace.com/projects`; Cluster → `cluster.matrspace.com/clusters`. Those resources are removed from `hub` (splitting multi-resource rules) and returned as `ScopeObjectRules` (later emitted with `resourceNames: [<object>]`).

### 6.2 Classify member rules per cluster (`func Classify(level, flat, profile) Placement`)
`profile ∈ {Hub, Full, Restricted}` (Restricted unsupported in v0.3.0 → treated as "not delivered").
- Workspace/Project: `Covers(ceiling.Namespaced, member)` → `TenantRoles`; else `Undeliverable(ExceedsTenantCeiling)`.
- Global/Cluster: if `member` read-only (verbs ⊆ {get,list,watch}) and no `Sensitive` resource and `Covers(ceiling.All, member)` → `TenantCluster` (all profiles; C7); else if profile == Full → `SystemAdmin`; else `Undeliverable(NotReadOnlyOnHub)`.
- `bindClusterAdmin`: Full → `SystemAdmin` CRB to `cluster-admin`; Hub → `Undeliverable(ClusterAdminNotOnHub)` reported (§9.5).
- `Covers` = `k8s.io/component-helpers/auth/rbac/validation.Covers` (new dep, §17); fallback: copy the ~80-line function with attribution if the dep is rejected.

### 6.3 In-use set and subjects
A (level, scope, role) is *in use* iff ∃ binding of that kind in that scope with ≥1 subject and an existing role, or (WorkspaceRole r with `globalRoleSubjects` g and ∃ GRB to g). "只为被绑定过的（作用域, 角色）生成绑定" (§10.3).

### 6.4 Hub products (`func RenderHub(s Snapshot) []client.Object`)
For each role with ≥1 in-use scope: ClusterRole `matr:hub:role:<level>:<role>` (main hub rules; omitted if empty). Then:
- GlobalRole in use → CRB `matr:hub:global:<r>` (subject group `matr:global:<r>`).
- MCRB in `matr-cluster-<c>` (status.clusterUID == Cluster.uid) → RB `matr:hub:cluster:<r>` in `matr-cluster-<c>` (+ `matr-capi-<c>` if that namespace exists, rules per RFC 0004 §24#7 when C line provides the template) and ClusterRole+CRB `matr:hub:cluster:<c>:<r>` with split rules `resourceNames:[c]`.
- WRB in `matr-ws-<ws>` → RB `matr:hub:workspace:<r>` in `matr-ws-<ws>` and in `matr-proj-<uid>` of every project of ws; ClusterRole+CRB `matr:hub:workspace:<ws>:<r>` (split rules, `resourceNames:[ws]`).
- PRB in `matr-proj-<uid>` → RB `matr:hub:project:<r>` there; Role+RB `matr:hub:project:<p>:<r>` in `matr-ws-<ws>` (split rules, `resourceNames:[p]`).
- Hub group shards (§10): union of all in-use groups over all scopes + `matr:authenticated`, sharded (§10.2).
All objects: label `iam.matrspace.com/compiled: hub`; bindings subject `{kind: Group, apiGroup: rbac.authorization.k8s.io, name}`.

### 6.5 Member products (`func RenderCluster(s Snapshot, c Cluster) ClusterProducts`)
Let `E(c)` = environments with a claim on `c` whose `spec.cluster.uid == c.uid` and whose Project env `clusterUID == c.uid` (else `EnvironmentsConfirmed=False/ClusterUIDChanged`, not rendered, §10.2), and whose workspace currently authorises `c` (else rendered as *disabled*, §10.5 #3 / H-3 #18).
- `tenant.roles`: ClusterRole `matr:role:<level>:<r>` for every in-use role placed `TenantRoles`/`TenantCluster` relevant to `c` (global roles always; cluster roles bound for `c`; ws/project roles in use by a ws/project with an env in `E(c)`).
- `tenant.cluster`: CRB `matr:global:<r>` / `matr:cluster:<r>` (subject `matr:cluster:<c>:<r>`) for placement `TenantCluster`.
- `system.admin` (Full only): ClusterRoles+CRBs for `SystemAdmin` placements and `matr:admin:*` → `cluster-admin`.
- `tenant.ws.<ws>.0` (one bucket in v0.3.0, §16): per env namespace n in `E(c)` of ws:
  - `Namespace n` labels `matrspace.com/owner=<claim UID>`, `matrspace.com/workspace`, `matrspace.com/project`, `matrspace.com/environment`, `matrspace.com/project-environment=true` (alpha.1 compat), `pod-security.kubernetes.io/enforce=baseline`, `pod-security.kubernetes.io/warn=restricted`; annotation `matrspace.com/project-uid`; plus `matrspace.com/deletion: Requested` when deleting (policy Delete).
  - RB `matr:workspace:<r>` per in-use ws role r (subjects: `matr:workspace:<ws>:<r>` + `matr:global:<g>` for g ∈ `globalRoleSubjects` with an existing GRB).
  - RB `matr:project:<r>` per in-use project role.
  - Disabled envs are **omitted** (tenant syncer then disables per RFC 0002 §6.5).
- `system.impersonation`: member group shards (§10) with subjects = configured member impersonators; on Hub-type clusters additionally RB `matr:impersonator:console:environment` in every env namespace of `E(c)` (subject `matr-system/matr-impersonator-console`; the MCP area contributes its own via `ImpersonationContributor`).
- Budgets: `roleBindings = Σ_env (in-use ws roles + in-use project roles) + (Hub ? |E| : 0)`; `groupNames = |shard names|`. Ratio ≥ 0.8 → `NearLimit`; ≥ 1.0 → `Exhausted` (§10.3).

---

## 7. Controllers (`matr-controller-manager`)

All registered in `internal/controllers/manager.go`; leader-elected (existing).

### 7.1 `internal/controllers/iam/builtin.go` – `BuiltinCatalog` runnable
Applies §5 on start and every 10 min (`LeaderElection: true`).

### 7.2 `internal/controllers/rbac/hub_compiler.go` – `HubCompiler`
- Key: singleton `hub`. Watches all §6 inputs; enqueue debounced (`RateLimiter` + 200 ms `AddAfter`).
- Client: dedicated `client.Client` whose transport uses `tokens.Source` for `matr-platform/matr-rbac-compiler` (flag `--rbac-compiler-identity`). Static check: only `internal/controllers/rbac` may construct it (extend `hack/verify-identity-headers.sh`-style grep: `hack/verify-identities.sh`).
- Reconcile: `RenderHub` → SSA each object (field manager `matr-rbac-compiler`, `force: true`); list objects with label `iam.matrspace.com/compiled=hub` (ClusterRole, ClusterRoleBinding, Role, RoleBinding cluster-wide) → delete those not desired. Order: create/update ClusterRoles/Roles → bindings → shards; delete bindings → roles (narrow before widen, RFC 0002 §6.8 spirit).
- Writes role `status` (via controller-manager identity), RoleTemplate `Ready`.
- MCRB `status.clusterUID`: written by `internal/controllers/iam/binding_status.go` (sets on first reconcile, never changes; `SubjectsResolved`).

### 7.3 `internal/controllers/tenant/workspace_controller.go` (extend)
- Namespace `matr-ws-<ws>`: labels `matrspace.com/workspace`, `tenant.matrspace.com/scope=workspace`, and `clusters.tenant.matrspace.com/<name>=<uid>` for each authorised cluster: `A = spec.clusters ∪ ({hub} if spec.clusters empty)`, where the hub counts only while `allowNewEnvironments(hub)` evaluates true (RFC 0002 §13.3: unset ⇒ true iff no non-Hub Cluster exists). Unknown names → `status.clusters[].authorized=false, reason NotFound`.
- Finalizer `tenant.matrspace.com/workspace` extended into name retention (§10.2): on delete → delete all Projects in `matr-ws-<ws>` → renderer drops `tenant.ws.<ws>.*` BDs → wait until no BD `tenant.ws.<ws>.*` exists in any `matr-cluster-*` (agent removed its finalizer = "上报已删除") **or** `now - deletionTimestamp > --name-retention` (default `360h`, = agent max offline 15 d, RFC 0002 §4.4) → delete `matr-ws-<ws>` → remove finalizer.

### 7.4 `internal/controllers/tenant/project_controller.go` (rewrite)
Per Project:
1. Ensure hub namespace `matr-proj-<uid>` (labels `matrspace.com/workspace`, `matrspace.com/project`, `tenant.matrspace.com/scope=project`; annotation `matrspace.com/project-uid`); `status.hubNamespace`.
2. For each env: compute namespace (`EnvironmentNamespace`, unchanged), resolve Cluster (`uid`, `clusterID`); first time record `status.environments[].clusterUID`; mismatch later → `EnvironmentsConfirmed=False/ClusterUIDChanged`, env `Failed` (to re-confirm: remove the env and add it again; §10.2 "待确认").
3. Refuse *new* envs when the cluster's `GroupListBudget` or `RoleBindingBudget` is `Exhausted` (env `Failed`, reason `BudgetExhausted`).
4. Create `NamespaceClaim <clusterID>.<ns>` (direct `Create`, not cache); `AlreadyExists` with a different `spec.project.uid` → `NamespacesClaimed=False/Conflict`, env `Failed`; same project → ok. Claim with matching name but `spec.cluster.uid != cluster.uid` → residue: delete it (only if its project no longer exists) then retry (§10.2/§10.5 #1).
5. Env phase from the shard BD status on that cluster: `Ready` when `status.appliedGeneration ≥` the BD generation that first contained it and the namespace is not in `failures`; `Disabled` when cluster de-authorised.
6. No namespace/RoleBinding writes anymore (remove `ensureBindings`, the `bind` RBAC on `admin;view`).
7. Removal of an env from spec or project deletion: record `tenant.matrspace.com/removal-generations` annotation `<cluster>=<BD generation without it>`; when every listed BD reports `appliedGeneration ≥` that value (or retention elapsed) → delete the claims; for project deletion then delete `matr-proj-<uid>` and drop finalizer `tenant.matrspace.com/project`. With `environmentDeletionPolicy: Delete` the renderer keeps the namespace in the shard with `matrspace.com/deletion: Requested` until it appears in `status.namespaces.deleted[]`.

### 7.5 `internal/controllers/tenant/render_controller.go` – `ClusterRenderer`
- Key: platform Cluster name. Any change to roles/templates/global bindings enqueues all clusters; ws/project/claim/WRB/PRB changes enqueue clusters where the ws/project has claims; MCRB enqueues its cluster.
- `RenderCluster` → for each BD name: `generated.Publish(ctx, cl, "matr-cluster-<c>", name, class, objs)` (§8.1); BDs not produced any more (e.g. a ws without envs on c) are deleted (agent finalizer handles cleanup).
- Writes `Cluster.status.rbac` + budget conditions; role `status.undeliveredClusters`.
- Skips clusters with `deletionTimestamp` or empty `spec.clusterID`.

### 7.6 `internal/controllers/iam/user_controller.go` (extend)
Finalizer `iam.matrspace.com/user-cleanup`: on delete remove the user from every binding's subjects (delete binding when empty), from `Group.spec.members`, delete the user's AccessTokens (`iam.matrspace.com/owner-uid` selector) and local password Secret. No 15-day hold: under (u2) member clusters never bind users, so "下发过相关绑定的集群" is the empty set (§10.2 interpretation, flagged); the hub-side residue (bindings by name) is what lets a recreated same-name user inherit grants, and that is removed here.

### 7.7 `internal/controllers/iam/accesstoken_gc.go`
Deletes AccessTokens with `expiresAt + 24h < now` (flag `--accesstoken-gc-grace`).

### 7.8 In-process hub agent: `internal/controllers/hubagent`
Runs the generic applier (§8.2) for BDs in `matr-cluster-<hub>` with identities obtained by `tokens.Source`: `System` → `matr-system/matr-applier-system`, `Tenant` → `matr-system/matr-applier-tenant` (RFC 0002 §13.1–§13.2). Writes BD status and removes the agent finalizer after cleanup.

---

## 8. Delivery and member-side apply

### 8.1 Publisher `internal/delivery/generated` (shared with B line; minimal contract)
`func Publish(ctx, c client.Client, ns, name string, class Class, objs []*unstructured.Unstructured) (digest string, changed bool, err error)`:
1. Canonical form: sort by (kind, namespace, name); `json.Marshal` of each object map (Go sorts map keys); concatenate into a JSON array; `digest = "sha256:" + hex(sha256(bytes))`.
2. gzip; split into parts ≤ 900 KiB, ≤ 5 parts (else error `ContentTooLarge`, renderer sets condition, nothing published) (RFC 0002 §6.4).
3. Immutable ConfigMap `bdc-<first 20 hex of part digest>`, `binaryData["content.json.gz"]`, ownerRef → BD.
4. Update BD `spec.source.generated`, `spec.epoch` from `HubEpoch/current`.
5. Keep ConfigMaps of the applied digest and the in-flight digest; GC older ones (RFC 0002 §6.4 "保留两版").

### 8.2 Applier core `internal/agent/applier` (shared with B line; used by `hubagent` and `matr-agent`)
- Fetch parts, verify each part digest and the whole digest; decode.
- Class options fixed (RFC 0002 §6.3 table): System → SSA `force=true`; Tenant → `force=false`; field managers `matr-agent/system.<use>`, `matr-agent/tenant.roles`, `matr-agent/tenant.cluster`, `matr-agent/tenant.ws.<ws>`.
- Set `delivery.matrspace.com/owner` on every applied object.
- Inventory for pruning: B-line local inventory (`matr-agent-inventory-<n>`) when available; interim = label selector `delivery.matrspace.com/owner=<source>` **and** name prefix `matr:` (RBAC) or namespace-owner match (namespaces).
- Order (RFC 0002 §6.5): ClusterRole → Namespace → (ResourceQuota, NetworkPolicy: none in v0.3.0) → RoleBinding → ClusterRoleBinding; within each step deletions/narrowings before additions.
- Status per §3.4.

### 8.3 Tenant syncer `internal/agent/tenantsync` (replace `Noop`)
Implements RFC 0002 §6.5 "应用语义" exactly:
- Merge all buckets of one workspace → desired set.
- Namespace rules table (absent → create with owner label; owner == claim UID → SSA platform keys only (`matrspace.com/*`, `pod-security.kubernetes.io/*`); owner ≠ → `Conflict` (no apply/disable/delete); no owner label → `Conflict` unless import marker (deferred) or the alpha.1 migration rule §8.6).
- Removed namespace → delete its platform RBs (inventory), set `matrspace.com/state=disabled`, remove `matrspace.com/owner`; annotated `matrspace.com/deletion: Requested` → patch annotation onto live namespace then delete it; report `status.namespaces.deleting/deleted` (≤200 each).
- `NamespacesForGroups(groups)` (used by `/query`, B line): index `group → namespaces` from applied RoleBindings with owner label.

### 8.4 Agent-side group filter `internal/agent/groupset`
- `type Filter interface{ Filter(groups []string) (kept, dropped []string) }`, backed by an informer on ClusterRoles with label `iam.matrspace.com/impersonator-groups=member` (cluster-scoped `list/watch` by `matr-agent-cache` on members; by the gateway cache for the hub's in-process agent). Union of `rules[].resourceNames` where `resources ∋ groups` and `verbs ∋ impersonate:user-info`.
- `impersonation.Proxy` gains `Groups groupset.Filter` and `MaxGroups int` (256): after `Verify`, reject `len(claims.Groups) > MaxGroups` (403, §6.6 step 6), then `kept, dropped := Filter(claims.Groups)`; log `assertion groups dropped` with `jti` and dropped names (audit warning, §10.4); impersonate with `kept`. Every group must already start with `matr:` (existing check in `Verifier`).

### 8.5 Agent chart (`charts/matr-agent`, Full profile; B line deploys the agent, this area provides the RBAC pieces)
- SAs `matr-applier-system` (ClusterRoleBinding `cluster-admin`, Full, RFC 0002 §7.2), `matr-applier-tenant` (CRB → `matr:agent:tenant-ceiling`), `matr-impersonator-console` (static `identity` + `ceiling` ClusterRoles as in today's hub chart, full ceiling = all resources 8 verbs + discovery `nonResourceURLs`, App. B.2 / spike `manifests/member/02-ceiling.yaml`).
- `matr:agent:tenant-ceiling` (aggregated, label `agent.matrspace.com/tenant-ceiling=true`) + `matr:agent:tenant-ceiling:builtin` generated from `internal/rbac/ceiling` (B.9 + `namespaces delete`, C6).
- `matr-agent` Role: `serviceaccounts/token` create with `resourceNames: [matr-applier-system, matr-applier-tenant, matr-impersonator-console, matr-agent-cache]`.
- VAPs §13.6–§13.9 (guards 1, 3, §10.5 #6, scope-read).

### 8.6 alpha.1 migration (hub only, removed in v0.6)
Tenant syncer: a live namespace without `matrspace.com/owner` but with annotation `matrspace.com/project-uid == content project UID` and label `matrspace.com/project-environment=true` is adopted (owner label added). Hub-side: Helm upgrade deletes the old static `matr:global:*` ClusterRoles/CRBs and `matr:impersonator:groups:platform`; the compiler recreates equivalents under new names within seconds (document a brief 403 window during upgrade; "预览版之间不承诺升级", 13.1 #13).

---

## 9. Platform identities and RBAC (chart `charts/matrspace`)

| SA (namespace) | New/changed rules | Why |
|---|---|---|
| `matr-rbac-compiler` (`matr-platform`, new; `automountServiceAccountToken: false`) | ClusterRole `matr:rbac-compiler`: `rbac.authorization.k8s.io` `clusterroles, clusterrolebindings, roles, rolebindings`: get/list/watch/create/update/patch/delete; the 6 platform groups + `observability.matrspace.com`: `*` on `*`; `authentication.k8s.io groups`: `impersonate:user-info` (no names) | Holds every rule it writes → passes RBAC escalation checks without `escalate` (C3). `impersonate:user-info` on groups alone cannot impersonate anything (no `users`, no `impersonate-on`) |
| `matr-applier-system` (`matr-system` on hub, new) | ClusterRole `matr:applier-system:hub`: clusterroles/clusterrolebindings/rolebindings CRUD; `groups` `impersonate:user-info`; `clusterroles` `bind` `resourceNames: [matr:impersonator:console:environment]` | Hub-type `system.impersonation` only (no `system.admin` on Hub, RFC 0002 §13.3 ①). Narrow role instead of `cluster-admin` |
| `matr-applier-tenant` (`matr-system` on hub, new) | CRB → `matr:agent:tenant-ceiling` (same generated ClusterRoles as agent chart) | RFC 0002 §7.1 |
| `matr-controller-manager` | + `serviceaccounts/token` create: Role in `matr-platform` `resourceNames:[matr-rbac-compiler]`, Role in `matr-system` `resourceNames:[matr-applier-system, matr-applier-tenant]`; + `namespaceclaims` CRUD; + `bundledeployments`, `bundledeployments/status` CRUD, `bundledeployments/finalizers` update; + `configmaps` create/get/list/watch/delete (cluster-wide, needed for dynamic `matr-cluster-*`); + all four binding kinds & `groups`: get/list/watch/update/patch/delete (user cleanup), `*/status` update/patch on roles/bindings/roletemplates; + `accesstokens` list/watch/delete in `matr-identity`; + `hubepochs` get/create; − `clusterroles bind admin;view;matr:impersonator:console:environment`; − direct `rolebindings` CRUD | §7 |
| `matr-apiserver` (gateway) | + `clusterroles` get/list/watch (label-selected cache; §9.1 "读 hub 上已应用的组清单"); + `users` patch (only `lastInteractiveLoginTime`, VAP-enforced); + Role in `matr-identity`: `accesstokens` create/delete/get/list/watch; + `hubepochs` get/list/watch | §9.1 table rows `users`, `accesstokens`, `ClusterRole` |

ResourceQuota `matr-identity/matr-identity-accesstokens`: `count/accesstokens.iam.matrspace.com: {{ .Values.accessTokens.quota }}` (§8.1 style hard cap; requires kube-controller-manager's quota controller, H-6).

Removed from chart: `templates/platform-roles.yaml` (whole file); in `impersonation.yaml` the `matr:impersonator:groups:platform` ClusterRole/CRB. Kept: impersonator identity/ceiling ClusterRoles, `matr:impersonator:console:environment`.

---

## 10. Impersonator group lists and sharding (§9.2 "组限名", §10.3, §10.4; D-3/D-4)

- Content (member, cluster c): `matr:authenticated` ∪ in-use `matr:global:*` ∪ in-use `matr:cluster:<c>:*` ∪ in-use groups of workspaces/projects with an env in `E(c)`. Content (hub): all in-use groups of all scopes.
- Sharding: shard `platform` = `matr:authenticated` + global + cluster groups; shard `ws:<ws>` per workspace (workspace + project groups); if a shard exceeds `--group-shard-max-names` (1,000) or 256 KiB serialized, split into `ws:<ws>` (first 1,000 sorted), `ws:<ws>:1`, `ws:<ws>:2`… Deterministic: sorted names, fixed chunking.
- Each shard: one ClusterRole (`rules: [{apiGroups: [authentication.k8s.io], resources: [groups], verbs: [impersonate:user-info], resourceNames: [...]}]`) + one CRB with subjects = all impersonators of that side (`--hub-impersonators`, `--member-impersonators`, default console only; MCP area appends `-mcp`).
- Budget: total names per cluster ≤ `--group-list-budget` (5,000); `GroupListBudget` condition.
- Ordering vs. bindings: new groups may reach the gateway before the shard is applied; gateway/agent intersection drops them (§10.4 "少带组只会让新权限晚一点生效"). Removed groups: compiler removes the binding first, shard later (narrow first).

---

## 11. Gateway: group expansion, trimming, limits (§4.2 steps 3, 4, 10, 11; §10.4; §6.9)

### 11.1 Index `internal/authz/expand`
- Inputs (gateway's controller-runtime cache, `cmd/matr-apiserver/hub.go` `init()` must register informers for all): User, Group, GlobalRole/MemberClusterRole/WorkspaceRole/ProjectRole (existence only), the four binding kinds, Workspace, Project, NamespaceClaim, Cluster, ClusterRole (cache `ByObject` with label selector `iam.matrspace.com/impersonator-groups in (hub,member)`), AccessToken (namespace `matr-identity`), HubEpoch.
- Rebuild an immutable `snapshot` on any event (debounce 100 ms; `atomic.Pointer`); `generation` counter.
- `snapshot` maps: `userGroups[user] → []Group` (members; externalGroups when identities exist), `subjectGrants[subjectKey] → []grant{level, cluster, ws, project, role}`, `nsScope[hub ns] → scope`, `clusterEnvs[clusterUID] → {ws set, (ws,proj) set}` (from claims), `clusterByName`, `hubApplied set`, `memberApplied set` (hub cluster only).
- Freshness (§8.3, H-8 "安静期的信号"): `SetWatchErrorHandler` on each informer records the time of the first unrecovered watch error; if any informer above is unsynced or has had an unrecovered error for > `--cache-max-staleness` (60 s) → `ErrStale` → authenticators return error → 503. Shared helper with the auth-server's revocation cache.

### 11.2 Full expansion (authentication time)
`Full(user) = {matr:authenticated} ∪ {group(g) | g ∈ grants(User:user) ∪ grants(Group:x) for x ∈ userGroups[user]}`, where a grant counts only if the role exists, the binding and its scope object are not being deleted, and for MCRB `status.clusterUID == Cluster.uid`. Replaces `authserver.Directory.Groups`/`GlobalRoles` (both removed; `Directory` keeps `User`, `PasswordHash`). Groups never start with `system:` by construction; `identity.WithAuthentication` keeps rejecting them.

### 11.3 Trim (`func (s *snapshot) Trim(full []string, t Target, r *identity.Restriction) []string`)

| Target | Keep (§10.4 + C8) |
|---|---|
| member cluster c (uid u) | `matr:authenticated`; all `matr:global:*`; `matr:cluster:<c>:*`; `matr:workspace:<w>:*` with w ∈ clusterEnvs[u].ws; `matr:project:<w>:<p>:*` with (w,p) ∈ clusterEnvs[u].projects |
| hub ns `matr-cluster-<c>` / `matr-capi-<c>` | authenticated, global, `matr:cluster:<c>:*` |
| hub ns `matr-ws-<w>` | authenticated, global, `matr:workspace:<w>:*`, `matr:project:<w>:*:*` |
| hub ns `matr-proj-<uid>` (p ∈ w) | authenticated, global, `matr:workspace:<w>:*`, `matr:project:<w>:<p>:*` |
| hub other ns (incl. `matr-identity`) | authenticated, global |
| hub cluster-scoped, `tenant.matrspace.com/workspaces` with name w | authenticated, global, `matr:workspace:<w>:*` |
| hub cluster-scoped, `cluster.matrspace.com/clusters` with name c | authenticated, global, `matr:cluster:<c>:*` |
| hub cluster-scoped, anything else | authenticated, global |

PAT restriction (§6.3 "只保留所选作用域的组与 matr:authenticated，不带平台级组"): if `r != nil`: drop `matr:global:*`; keep `matr:workspace/project` only for w ∈ r.Workspaces; keep `matr:cluster:<c>:*` only for c ∈ r.Clusters.

Then (hub targets only) intersect with `hubApplied`. Then limits: `len > --group-hard-limit (256)` → 403 `Forbidden`, message `"request would carry %d platform groups for %s (limit %d); ask an administrator to grant a workspace- or platform-level role instead of many per-project roles"`; `len > --group-soft-limit (100)` → audit field `groupsOverSoftLimit=true` (+ console hint via response header `Matr-Warning: groups-over-soft-limit`). Dropped-by-intersection names → audit field `groupsDropped`.

### 11.4 Hard-constraint-2-preserving types
`expand.TargetGroups` (unexported fields; constructor only in `expand`): `{groups []string; dropped []string; target Target}`. Signatures change:
- `hubproxy.SetImpersonation(h http.Header, id *identity.Identity, tg expand.TargetGroups, path string)` – writes `Impersonate-Group` from `tg`, adds `Impersonate-Extra-matrspace.com%2Fscope` when `id.Scope() != ""`.
- `authserver.AssertionIssuer.IssueClusterAssertion(ctx, subject *identity.Identity, groups expand.TargetGroups, audience assertion.ClusterID, binding assertion.RequestBinding)`; sets `Claims.Scope`; after signing rejects tokens > `--assertion-max-bytes` (65,536) with the same 403 text.

### 11.5 Filter chain changes (`cmd/matr-apiserver/hub.go` `authed(...)`; `internal/gateway/filters`)
Order (outer→inner): `WithRequestInfo` (step 4; `k8s.io/apiserver/pkg/endpoints/request.RequestInfoFactory{APIPrefixes: {"api","apis"}, GrouplessAPIPrefixes: {"api"}}` on the path with `/clusters/{name}` stripped; stored with `request.WithRequestInfo`) → `WithClusterResolution` (step 3 for `/clusters/{name}`: resolves `clusterctx.Resolved{Name, ID, UID, Type}` once; moves the lookup out of `clusterproxy`) → `WithCSRF` → `identity.WithAuthentication(authn.Chain{PAT, Session})` (step 7; if `Authorization: Bearer` is present only the bearer authenticators run, cookies are ignored and no session renewal happens) → `TrackIdentity` → `WithCredentialRules` (step 10, §12.4) → `WithGroupExpansion` (step 11: builds `Target` from RequestInfo/Resolved, calls Trim/limits, stores `TargetGroups` in context) → handler.

### 11.6 Long connections (§6.9) `internal/gateway/longconn`
`Registry.Track(r *http.Request, id *identity.Identity) (ctx, done)` for watch (`watch=true` / `?watch` RequestInfo verb `watch`) and log follow (`follow=true`) on `/apis` and `/clusters`; records `(userUID, sessionID, sha256(sorted Full groups))`. On every snapshot generation change (and every 5 s) recompute the user's Full hash; mismatch, user disabled/deleted, or AccessToken deleted → cancel ctx (connection closes). Max lifetime 60 min (§6.9 table) enforced here too; `cmax` claim set on assertions for these requests.

### 11.7 `/oauth/userinfo` extension
Accept session or PAT. Add (derived from `Full` via `names.Parse`):
```json
"memberships": {"global":["platform-admin"],
  "clusters":[{"name":"host","roles":["viewer"]}],
  "workspaces":[{"name":"shop","roles":["admin"]}],
  "projects":[{"workspace":"shop","name":"storefront","roles":["developer"]}]},
"credential":"session|pat", "scope":"", "restriction":null
```
It is a view of the caller's own grants, not an authorisation decision (§11.1 "授权服务器的自有端点").

---

## 12. API tokens (§6.1, §6.3, §6.10, §8.4) – `internal/authserver/pat.go`

### 12.1 Wire format and hashing
- Token: `matr_pat_<id>_<secret>`; `<id>` = 16 random bytes, base32 lowercase no padding (26 chars); `<secret>` = 32 random bytes, base32 lowercase no padding (52 chars). Regex `^matr_pat_([a-z2-7]{26})_([a-z2-7]{52})$`. Only `crypto/rand`, `encoding/base32` (stdlib).
- Object: `AccessToken` `matr-identity/pat-<id>`.
- `secretHash = "sha256:" + hex(SHA-256("matrspace-pat-v1\x00" + id + "\x00" + secret))` (high-entropy secret → no KDF needed; domain-separated). Compare with `subtle.ConstantTimeCompare`.

### 12.2 Authenticator (`func (p *PAT) Authenticator() identity.Authenticator`)
Bearer header → regex → cache `Get(pat-<id>)` (no apiserver read) → checks in order, any failure ⇒ "not my credential" (401, no oracle): hash match; `expiresAt > now`; `HubEpoch/current.spec.sequence ≤ spec.hubEpochSequence` (else restored-from-backup, §7.4); owner User exists, not disabled, not deleting, `uid == spec.owner.uid`; owner `lastInteractiveLoginTime` within `--pat-inactivity-suspension` (720 h; nil ⇒ suspended) (§8.4); expansion snapshot fresh (else error ⇒ 503). Result: `User{Name: matr:user:<owner>, UID}`, `Credential: pat`, `Scope: spec.scope.operation`, `Restriction{Workspaces, Clusters}` (nil when both empty), `AuthTime: creationTimestamp`. Never logs the token; audit records `accessToken: pat-<id>`.

Accepted on `/apis`, `/clusters`, `/oauth/userinfo` now (and `/query`, `/ext`, `/registration/v1`, `/ops/v1` when those handlers exist, §6.1 matrix); rejected elsewhere (`/mcp`: MCP area must not mount it).

### 12.3 Endpoints (gateway self endpoints under `/oauth/`, no channel; §3.2 last row, §11.1)
| Method & path | Auth | Behaviour |
|---|---|---|
| `POST /oauth/tokens/personal` | session only (+ CSRF); PAT/other → 403 `PersonalTokensCannotIssueTokens` (§6.3) | Reauth: §6.10 `Matr-Reauth` (op digest over method/path/body) if the auth-server provides it; else fallback `now - session.AuthTime ≤ --fresh-auth-window` (5 m), otherwise 401 `{"reason":"FreshLoginRequired"}` (C13). SAR: `create accesstokens.iam.matrspace.com` ns `matr-identity` for the user as the hub would see it (user `matr:proxy`, trimmed groups for `matr-identity`, extras incl. `matrspace.com/user`) – permission point bound to `matr:authenticated` by default (§5). Count owner's tokens < `--pat-max-per-user` (50). Body `{"description":"…","expiresInDays":90,"scope":{"operation":"read","workspaces":[],"clusters":[]}}`; `operation` required (no default, §6.3); `expiresInDays` 1..`maxTTL` (365), default 90. Create AccessToken (gateway identity); quota exceeded → 503 `TokenQuotaExceeded`. Response 201 `Cache-Control: no-store`: `{"name":"pat-<id>","token":"matr_pat_…","expiresAt":"…","scope":{…},"description":"…"}` |
| `GET /oauth/tokens/personal` | session or PAT | Own tokens from cache: `[{name, description, scope, createdAt, expiresAt, suspended}]`. `?owner=<user>` requires SAR `list accesstokens` in `matr-identity` (platform admin) |
| `DELETE /oauth/tokens/personal/{name}` | session or PAT (own token only for PAT) | Own → delete. Other's → SAR `delete accesstokens` name `{name}` in `matr-identity`. 204 |
| `GET /.well-known/matrspace/ingress-ca.crt` | none | Serves `--ingress-ca-file` (PEM) for kubeconfig generation; 404 if unset |
| `GET /login?prompt=login&then=…` | – | Forces the login form even with a valid session (needed for the fallback); on success the old session ID is revoked (in-memory today; revocation list from the auth-server area) |

Also on successful interactive login: gateway patches `User.spec.lastInteractiveLoginTime` if older than 1 h.

### 12.4 Credential rules (step 10, `filters.WithCredentialRules`)
For `cred == pat`:
- `scope == read`: allow only RequestInfo verbs `get|list|watch` on resource requests and `GET` on non-resource URLs; additionally allow `create` on `authentication.k8s.io/selfsubjectreviews`, `authorization.k8s.io/selfsubjectaccessreviews|selfsubjectrulesreviews` (read-only by nature); reject any `pods/exec|attach|portforward`, `*/proxy` subresource and every upgrade request → 403 `Forbidden "read-only personal access token"`.
- PAT on `/oauth/tokens/personal` POST → 403 (above).
The admission policy §13.8 is the second enforcement point (§6.3 "网关与准入两处").

### 12.5 kubectl (exit criterion #2)
```yaml
apiVersion: v1
kind: Config
clusters:
- name: matrspace-<cluster>
  cluster: {server: "https://<hub ingress>/clusters/<cluster>", certificate-authority-data: <base64 of ingress CA>}
users:
- name: matrspace-<user>
  user: {token: "matr_pat_<id>_<secret>"}
contexts:
- name: matrspace-<cluster>
  context: {cluster: matrspace-<cluster>, user: matrspace-<user>, namespace: <first env namespace on that cluster>}
current-context: matrspace-<cluster>
```
Path prefix in `server` is supported by client-go (discovery → `/clusters/<c>/api`, `/apis`, `/openapi/v3`, all allowed by the impersonator `nonResourceURLs`). `kubectl --as` → 400 (hard constraint 1, H-2 §17#1; document). `kubectl auth whoami` shows `matr:proxy` with extra `matrspace.com/user` (D-2; document). exec/attach/port-forward depend on B-line upgrade support (alpha.1 returns 501).

### 12.6 hubproxy hardening
`/apis/iam.matrspace.com/*/…/accesstokens|revocations|oauthgrants|oauthauthorizationcodes|oauthpkcechallenges[...]` (any namespace, incl. all-namespace lists) → 403 `"identity state is managed through /oauth endpoints"` (§14 namespace table: `matr-identity` "只有网关").

---

## 13. Admission policies (ValidatingAdmissionPolicy only, no webhooks, §10.5)

New hub chart template `templates/admission-tenancy.yaml` (+ agent chart `templates/guards.yaml`). All `failurePolicy: Fail`, binding `validationActions: [Deny]`, `reason: Forbidden` on every validation (verified in v05: omitting `reason` yields 422). CEL must be null-safe (`has()` guards; verify in envtest).

| # | Name | Match | Rule | Ref |
|---|---|---|---|---|
| 13.1 | `matr-iam-bind-escalation` | `iam` `globalrolebindings, memberclusterrolebindings, workspacerolebindings, projectrolebindings` CREATE/UPDATE | Pass if subjects unchanged on UPDATE, or `roleGroup in request.userInfo.groups`, or `authorizer.group('iam.matrspace.com').resource(<kind>roles)[.namespace(object.metadata.namespace)].name(object.spec.roleRef.name).check('bind').allowed()`. `roleGroup`: GRB `matr:global:<r>`; MCRB `matr:cluster:<ns label cluster.matrspace.com/name>:<r>`; WRB `matr:workspace:<ns label matrspace.com/workspace>:<r>`; PRB `matr:project:<ws label>:<project label>:<r>`. Never denies on "lacks group" (§10.1 last bullet) | §10.1; port spike `manifests/hub/05-iam.yaml` `v05-iam-bind-escalation` |
| 13.2 | `matr-iam-binding-placement` | same, CREATE | namespace label `tenant.matrspace.com/scope` == `workspace` / `project` / `cluster` for WRB / PRB / MCRB | named here |
| 13.3 | `matr-tenant-project-references` | `tenant` `projects` CREATE/UPDATE; paramKind ConfigMap `matr-platform/matr-reserved-namespaces` (`data.names`, `data.prefixes`, comma-separated; chart default prefixes `cilium` to keep alpha.1 behaviour) | (a) every env namespace (explicit or `<ws>-<project>-<env>` with ws from ns label) is a DNS label ≤63 and not `kube-*`, `matr-*`, `default`, not in params; (b) every env that is new or changed cluster vs `oldObject` has `'clusters.tenant.matrspace.com/' + e.cluster in namespaceObject.metadata.labels` | §10.5 #2, #3 |
| 13.4 | `matr-tenant-claims` | `tenant` `namespaceclaims` CREATE/UPDATE/DELETE | `request.userInfo.username == 'system:serviceaccount:matr-platform:matr-controller-manager'`; CREATE: `!object.spec.imported` (import deferred) | §10.5 #1, #4 |
| 13.5 | `matr-iam-user-gateway-fields` | `iam` `users` CREATE/UPDATE | `spec.lastInteractiveLoginTime` (and later `spec.identities`) unchanged unless username is `system:serviceaccount:matr-platform:matr-apiserver` (use CEL optionals `object.spec.?lastInteractiveLoginTime`) | §8.4 |
| 13.6 | `matr-guard-tenant-namespaces` (guard 1) | matchConditions username == `system:serviceaccount:matr-system:matr-applier-tenant`; `namespaces` + all namespaced resources CREATE/UPDATE/DELETE | namespaced writes only in ns with `matrspace.com/owner`; Namespace CREATE must carry owner; UPDATE cannot change a non-empty owner to another value, cannot add owner to an existing unowned ns; reserved names (`kube-*`, `matr-system`, `default`, params) never carry owner; `pod-security.kubernetes.io/enforce ∈ {baseline, restricted}` unless ns annotation `matrspace.com/allow-privileged: "true"`; DELETE only if `oldObject` has owner and annotation `matrspace.com/deletion: Requested` | RFC 0002 §7.2 guard 1, C6 |
| 13.7 | `matr-guard-tenant-bindings` (guard 2) | RFC 0002 App. B.7 verbatim | | Hub + (restricted, deferred) |
| 13.8 | `matr-scope-read-deny-write` | all groups/resources CREATE/UPDATE/DELETE, `excludeResourceRules` for the three self-review resources; matchConditions `has(request.userInfo.extra) && 'matrspace.com/scope' in request.userInfo.extra` | `request.userInfo.extra['matrspace.com/scope'] != ['read']` | §6.3; RFC 0002 §7.2 table row 1 |
| 13.9 | `matr-guard-tenant-roles` (guard 3) | username == applier-tenant; `clusterroles` CREATE/UPDATE | name starts `matr:`; no `aggregationRule`; no label prefixed `rbac.authorization.k8s.io/aggregate-to-` or `agent.matrspace.com/tenant-ceiling`; rules: no `*` in verbs/resources/apiGroups, no `escalate`/`bind`/`impersonate*`; names `matr:role:global:*`/`matr:role:cluster:*` only get/list/watch and none of the Sensitive resources | RFC 0002 §7.2 guard 3, C7 |
| 13.10 | `matr-guard-platform-user-writes` (guard 5, hub only) | matchConditions username starts `matr:` **and** `extra['matrspace.com/path'] == ['member']` (C5); all resources CREATE/UPDATE/DELETE except self-reviews | `request.namespace != '' && namespaceObject != null && has(namespaceObject.metadata.labels) && 'matrspace.com/owner' in namespaceObject.metadata.labels` | RFC 0002 §7.2 guard 5, §13.3 ④ |
| 13.11 | `matr-guard-managed-objects` (§10.5 #6) | RBAC 4 kinds + `namespaces` CREATE/UPDATE/DELETE; matchConditions username ∉ {applier-system, applier-tenant, matr-installer, `kube-system:generic-garbage-collector`, `kube-system:namespace-controller`} | RBAC: neither `object` nor `oldObject` carries `delivery.matrspace.com/owner`; namespaces: `matrspace.com/owner`, `matrspace.com/state` and `pod-security.kubernetes.io/*` labels unchanged | §10.5 #6 |
| 13.12 | `matr-iam-compiled-objects` (hub only) | RBAC 4 kinds; objects or oldObjects with label `iam.matrspace.com/compiled` | writer ∈ {`matr-platform:matr-rbac-compiler`, GC, namespace-controller} | C3 replacement of §10.3 "聚合标签受保护" |
| existing | `matr-member-path-deny-platform-write` | unchanged | | §9.5 |

Not in this area: the §6.10 reauth white-list policy (auth-server area). Note for that area: member-management operations on admin-type roles (`workspacerolebindings` with `roleRef` admin, etc.) are on the §6.10 list and will then require reauth from the console.

---

## 14. Flags and chart values

Gateway (`cmd/matr-apiserver`): `--group-soft-limit=100`, `--group-hard-limit=256`, `--assertion-max-bytes=65536`, `--cache-max-staleness=60s`, `--pat-default-ttl=2160h`, `--pat-max-ttl=8760h`, `--pat-inactivity-suspension=720h`, `--pat-max-per-user=50`, `--fresh-auth-window=5m`, `--ingress-ca-file=`, `--hub-impersonators=matr-platform/matr-hub-impersonator-console` (for nothing but logging/self-check symmetry).

Controller-manager: `--rbac-compiler-identity=matr-platform/matr-rbac-compiler`, `--applier-system-identity=matr-system/matr-applier-system`, `--applier-tenant-identity=matr-system/matr-applier-tenant`, `--hub-impersonators=matr-platform/matr-hub-impersonator-console`, `--member-impersonators=matr-system/matr-impersonator-console`, `--rolebinding-budget=20000`, `--group-list-budget=5000`, `--group-shard-max-names=1000`, `--budget-warn-ratio=0.8`, `--name-retention=360h`, `--accesstoken-gc-grace=24h`.

`charts/matrspace/values.yaml` (+ `values.schema.json`):
```yaml
rbac:
  create: true
  budgets: {roleBindingsPerCluster: 20000, groupNamesPerCluster: 5000, groupShardMaxNames: 1000, warnRatio: 0.8}
  groups: {softLimit: 100, hardLimit: 256}        # D-4 temporary values, retest per D-3
tenancy:
  reservedNamespaces: {names: [], prefixes: ["cilium"]}
  nameRetention: 360h
accessTokens:
  defaultTTL: 2160h
  maxTTL: 8760h
  inactivitySuspension: 720h
  maxPerUser: 50
  quota: 10000
  freshAuthWindow: 5m
ingress:
  caBundle: ""        # PEM; install.sh passes --set-file ingress.caBundle=/etc/matrspace/pki/ca.crt
```
`hack/release/install.sh` (F line touch): add the `--set-file`.

---

## 15. Console (D line implements; A line provides APIs)

| File | Change |
|---|---|
| `console/apps/shell/src/api/iam.ts` (new) | Types + resource descriptors for the four role kinds, four binding kinds, `Group`; `bindingName(role, kind, subject) = "<role>.<u|g>.<subject>"` (one binding per (subject, role), no read-modify-write races) |
| `console/apps/shell/src/api/tokens.ts` (new) | `issueToken`, `listTokens`, `revokeToken`; handles `FreshLoginRequired`/`ReauthRequired` → store form in `sessionStorage` (never the token), redirect `/login?prompt=login&then=/console/account/tokens?resume=1`, resubmit |
| `console/apps/shell/src/routes/members-tab.tsx` (new, reused) | List bindings in a namespace grouped by role; add (kind User/Group free-text name, role select from `GET …/workspaceroles` – readable by `matr:authenticated`); remove subject (delete the per-subject binding); shows `SubjectsResolved=False` |
| `routes/workspace-detail.tsx`, `project-detail.tsx`, `cluster-detail.tsx` | "成员 / Members" tab: ns `matr-ws-<ws>` / `project.status.hubNamespace` / `matr-cluster-<c>` |
| `routes/users.tsx` | Show global roles; grant/revoke (GRB `<user>-<role>`, same name as `matrctl`) for platform admins |
| `routes/access-tokens.tsx` (new, route `/account/tokens`) | List/create/revoke; operation radio defaults **read** (§6.3 "界面默认选 read") with a note that kubectl writes need `write`; one-time token display + copy; "Download kubeconfig" (§12.5) choosing clusters from the user's projects' environments, CA from `/.well-known/matrspace/ingress-ca.crt` |
| `session/session.tsx`, `layout/sidebar.tsx`, `routes/workspaces.tsx` | Use `userinfo.memberships`: non-platform users see "my workspaces/projects" (no cluster-wide lists); hide platform-only nav when `memberships.global` empty; `WORKSPACE_NAME_MAX = 40` (C10) |
| `routes/resource/list.tsx`, `routes/resource/namespaces.ts` | Namespace picker from the current project's environments when cluster-wide namespace list is 403 |
| `i18n/messages.ts` | zh/en strings |
| `apps/shell/e2e/tenant.spec.ts` (Playwright) | tenant login → workspace → project → add member → issue token → kubeconfig download content check |

---

## 16. Explicitly deferred (v0.6 unless noted)

| Item | Why safe to defer | Ref |
|---|---|---|
| `WorkspaceQuota`, ResourceQuota rendering, "无份额的环境 Pod 数限为 0", usage roll-up | No phase-one exit criterion; phase-two GPU quota (11.4 phase 2 #4) builds on it. v0.3.0 renders no ResourceQuota (documented: environments are unlimited) | §10.6 |
| Default NetworkPolicy in tenant content | Not required by criteria | RFC 0002 §6.5 |
| `PlatformServiceAccount`, OAuthClient client-credentials, PSA PATs, PSA binding subjects | No credentials before the full OAuth server | §6.3, C1 |
| `matrctl login` exec plugin (auth code + PKCE, device flow, DPoP, refresh, `--fresh`) | PAT covers criterion #2; cheap once the auth-server area ships the OAuth server for MCP (#3) – stretch for v0.3.0 | §6.3 |
| Direct mode tokens | design 11.3 phase 2 | §6.7 |
| Restricted agent profile (incl. C4 fixed shards) | Full profile is the default | RFC 0002 §7.2 |
| Namespace import (`imported: true`, "允许导入" annotation) | VAP denies it in v0.3.0 | §10.5 #4 |
| Tenant-defined roles | post-1.0 (H-2 §17#2) | §10.1 |
| Upstream group mapping in expansion | only if auth-server area lands `User.spec.identities` in v0.3.0 | §8.4 |
| Extension RoleTemplates + RFC 0003 §7.6 VAP | extension framework is v0.6 | RFC 0003 §7.6 |
| Tenant shard bucket doubling (>1 MiB per ws per cluster) | unreachable at v0.3 scale; renderer fails closed with `ContentTooLarge` | RFC 0002 §6.5 |
| `system.guards` delivery, "超出字节预算时只下发收窄" | guards static in charts (C16); byte budget is B line §5.5 | RFC 0002 §6.3, §6.5 |
| Workspace cluster selectors (labels/ClusterSet) | explicit names suffice | RFC 0002 §6.6 |
| kubectl against hub `/apis` (aggregated discovery filtering) | criterion #2 is about `/clusters/{name}` | §4.1 |
| Console "租户视角" dashboards | design 11.3 D line phase 2 | |
| Group-limit retest on reference hardware | needs owner's hardware baseline (D-3, FU-001) | §16 |
| 1.0: per-cluster sharded reconciles at 500 clusters, scale tests of budgets | design 9 / phase 3 | §10.3 |

---

## 17. Dependencies

Go (root module):
- **New**: `k8s.io/component-helpers v0.37.2` (only `auth/rbac/validation.Covers`; Apache-2.0; same k8s release train; add to R-8 notices automatically via `hack/release/notices.py`). Fallback: vendored copy of `Covers` with attribution.
- Already present and used: `k8s.io/apiserver` (`endpoints/request.RequestInfoFactory`), `k8s.io/api/rbac/v1`, `sigs.k8s.io/controller-runtime` (SSA via `client.Apply`), stdlib `crypto/rand`, `crypto/sha256`, `encoding/base32`, `compress/gzip`.
- No JOSE/OIDC library is introduced here (PAT is opaque, §6.1).

Console: none new.

Cross-area:
| Needed from | What | If late |
|---|---|---|
| B line | `BundleDeployment`/`HubEpoch` fields (§3.4), publisher/applier core (§8.1–8.2), agent pull + tunnel + agent chart for Managed clusters | A line implements §3.4 fields + §8.1/§8.2 minimal (System/Tenant only); criterion #6 still needs B's agent |
| Auth server area | §6.10 reauth (`Matr-Reauth`), independent auth origin (H-2), revocation list (§8.3), `User.spec.identities` | PAT issuance uses the fresh-login fallback (C13) |
| MCP area | `matr-*-impersonator-mcp` SAs; appends them to `--hub-impersonators/--member-impersonators` | shards bind console only |
| Observability area | access proxy doing SAR on `observability.matrspace.com/metrics` in `matr-cluster-<c>` / `matr-proj-<uid>` | rules exist but unused |
| C/F line | `install.sh` `--set-file ingress.caBundle`; lab VM for a plain kubeadm "managed" cluster | kubeconfig download lacks CA data |

---

## 18. Spike code to port

| From | To | Notes |
|---|---|---|
| `spike/05-impersonation:spikes/05-impersonation/manifests/hub/05-iam.yaml` (`v05-iam-bind-escalation`, roles admin/developer/operator/binder layout) | `charts/matrspace/templates/admission-tenancy.yaml` (13.1); envtest fixtures `internal/rbac/compile/testdata` | generalise from PRB to the 4 kinds |
| `…/manifests/hub/06-iam-main.yaml` (`matr:hub-impersonator:groups:iam` shard shape) | §10 shard renderer golden files | |
| `…/manifests/member/02-ceiling.yaml`, `…/manifests/hub/04-hubtype-ceiling.yaml`, `…/manifests/member/01-identity.yaml` | agent chart impersonator ClusterRoles (§8.5); hub chart unchanged | discovery `nonResourceURLs` list incl. `/version/` |
| `…/scripts/t-kubectl.sh` (23-step kubectl workflow) | `hack/kubectl-workflow.sh` (`--server`, `--token-file`, `--namespace`); exec/attach/port-forward steps gated by `--with-upgrade` until B line lands upgrades | criterion #2 kubectl side |
| `…/pkg/difftest/difftest.go` (random RBAC × request generator, RequestInfoFactory attribute parsing) | `test/e2e/parity/` generator for the session-vs-PAT parity matrix and the trim-equivalence property test | |
| `…/scripts/mac/envtest.sh` (envtest flags for constrained impersonation, SA issuer) | `internal/envtestutil` (`StartWithImpersonation(t)`) | |
| `spike/02-ocm-vs-agent:spikes/02-ocm-vs-agent/tools/gen-tenant-mw.py` + `scripts/15-tenant-scale.sh` (2,000-namespace tenant content) | `internal/rbac/compile` benchmark `BenchmarkRenderCluster2000` and V-R5 size check (`tenant.roles` + shard bytes) | RFC 0002 §6.4 capacity estimate |

---

## 19. Test plan

### 19.1 Unit (each CI run, `make test`)
- `internal/rbac/names`: round-trip, segment validation, length ≤ 200 B.
- `internal/rbac/compile`: golden files for the built-in catalog (hub objects, per-profile member products, shards); property: every built-in member rule ⊆ tenant ceiling, and global/cluster `TenantCluster` placements are read-only/non-sensitive (guard 3 parity); scope-object split; in-use computation; budget arithmetic; determinism (render twice → identical digest).
- `internal/authz/expand`: trim table (all rows of §11.3), PAT restriction, MCRB stale `clusterUID`, deleting scopes, limits/messages; quick-check property "trim never removes a group that has a binding applicable to the target" over random models.
- `internal/authserver/pat.go`: format/regex, hash domain separation, constant-time path, expiry, epoch, owner UID mismatch, disabled owner, suspension, staleness → 503; issuance validation (operation required, TTL bounds, per-user cap, PAT cannot issue).
- `filters.WithCredentialRules`: verbs, self-reviews allowed, upgrade/exec rejected for read.
- `hubproxy`: identity-state resources 403; `Impersonate-Group` = TargetGroups; scope extra.
- `impersonation.Proxy`: hard limit 256 → 403; intersection drops + logs.
- `tenantsync`: every row of RFC 0002 §6.5 namespace table; removal → disabled; explicit deletion; alpha.1 adoption rule.
- `generated.Publish`: canonical digest stability, part splitting, two-version GC.
- Console: vitest for members tab, token flow incl. fresh-login resume, kubeconfig generator.

### 19.2 envtest (k8s 1.37 assets, `MATR_REQUIRE_ENVTEST=1` in CI)
- RBAC escalation: `matr-rbac-compiler` token can SSA all hub products of the catalog; a template with a rule outside the allowed groups fails to apply (and the compiler reports `InvalidRules` before trying).
- VAP suite (13.1–13.12): each rule with allow/deny cases, as the relevant SA or impersonated user (`matr:proxy` + extras + groups); 13.1 three paths (has group / has `bind` / neither) for all four kinds; 13.3 reserved, unauthorised cluster, existing env after de-authorisation allowed; 13.6/13.9 as `matr-applier-tenant`; 13.10 `path=hub` passes, `path=member` on unowned ns denied; 13.8 `scope=read` write denied, self-review allowed.
- **Trim equivalence** (§15 "裁剪前后裁决一致（属性测试）"): random model → compile hub RBAC into envtest → for N=500 random hub requests, SAR with Full groups == SAR with Trimmed groups.
- Hub `/apis` end-to-end with constrained impersonation (port `scripts/mac/envtest.sh` flags): tenant can GET own Workspace, cannot list workspaces, can manage members only in own scope (§15 "绑定的防提权与项目隔离": project A admin binding in project B, binding admin without group/bind → denied).
- Controllers: Workspace label sync & retention timeout; Project claims conflict (two Projects racing for one ns → exactly one `Ready`, other `NamespacesClaimed=False/Conflict`, §15 row "两个 Project 并发抢同一个命名空间"); ClusterRenderer BD content; user cleanup.

### 19.3 kind e2e (`test/e2e`, tag `e2e`, `make kind-up && make test-e2e`; nightly + PR label)
- `tenancy_single_test.go` (matr-hub only, hub cluster `host`): users alice (ws `shop` admin), bob (project `storefront` developer), carol (ws `other` admin); admin creates ws via `/apis`, alice creates project + binds bob via `/apis` with session; bob issues a PAT (`write`) → **parity matrix**: for each of {alice, bob, carol} × ~150 requests (generated from difftest: verbs × kinds × {own env ns, other ws env ns, kube-system, cluster-scoped}) send via session (curl + cookie + CSRF, console-equivalent) and via kubectl/PAT; assert identical allow/deny (status class), 100% (§15 "11.4 阶段一第 2 条…经会话与经访问令牌的对照").
- `hack/kubectl-workflow.sh` with bob's PAT on `/clusters/host`: all non-upgrade steps PASS.
- PAT scopes: `read` PAT write → 403 at gateway; same write via a request forged with `scope=read` extra directly at apiserver (test-only impersonator token) → 403 by VAP 13.8; `workspace:shop` PAT on `other` → 403, assertion contains no `matr:global:*` (decode in in-process agent debug log) (§15 "个人访问令牌的范围").
- Group-list lag (§15 "组清单滞后"): pause `hubagent` System apply (test flag `--debug-pause-system-apply`), grant bob a new project role → old permissions keep working, audit shows `groupsDropped`; unpause → new permission works.
- Long connection: bob watches pods; remove his binding → watch closed within 10 s.
- Revocation: delete PAT → next request 401; disable user → 401.
- `tenancy_multicluster_test.go` (needs B-line agent on `matr-member-1` registered as `Managed`, Full): ws `shop` authorised for `member-1`; env on member-1 → `tenant.roles`, `tenant.cluster`, `tenant.ws.shop.0`, `system.impersonation` Ready; namespace has owner label; parity matrix on `/clusters/member-1`; budget conditions present; **criterion #6**. Name non-reuse (nightly, §15): stop the member agent, delete ws `shop`, recreate `shop` → creation denied until agent reconnects and cleans up (or retention elapsed with `--name-retention=2m` in test).

### 19.4 Lab VMs (`hack/lab`, offline install, per R-3 procedure)
1. `make release` → bundle; `lab.sh restore ubuntu2404-off1 clean --start`; copy; `sha256sum -c`; `sudo ./install.sh --yes`.
2. `hack/smoke-hub.sh` (updated: platform admin writes in env ns now via `WorkspaceRole admin` `globalRoleSubjects`; namespace deletion via `environmentDeletionPolicy: Delete`).
3. New `hack/smoke-tenancy.sh --url https://<vm>:30443 --admin-password-file /etc/matrspace/admin-password --cacert /etc/matrspace/pki/ca.crt`: creates users via `matrctl user create` on the VM, then everything through the gateway: ws/project/bindings, fresh login, PAT issuance, kubeconfig with CA from `/.well-known/matrspace/ingress-ca.crt`, bundled `kubectl` parity subset (~40 requests) and `hack/kubectl-workflow.sh`, negative cases, cleanup, `uninstall.sh --kubeconfig --purge` path unaffected.
4. Repeat on `rocky9-1` and `debian13-1` clean snapshots (one fresh install + one rerun/update each).
5. Criterion #6 on the lab: second VM with a plain kubeadm cluster + B-line agent (`--net offline`); run the multi-cluster parity subset. Owner F/B lines provide the VM recipe; tenancy provides the script steps.

### 19.5 Performance (record only; §15 performance table)
- Gateway: P95 added latency of expansion+trim < 0.5 ms at 2,000 projects / 10,000 bindings (benchmark).
- `RenderCluster` for 2,000 env namespaces × 6 roles < 2 s; gzip bytes recorded for V-R5 (RFC 0002 §6.4).

---

## 20. Work items (order)

| ID | Title | Size | Depends on | Main files |
|---|---|---|---|---|
| T1 | API types, CRD validations, names package, built-in catalog | M | – | `api/iam/v1alpha1/*`, `api/tenant/v1alpha1/*`, `api/cluster/v1alpha1/cluster_types.go`, `internal/rbac/names`, `internal/rbac/builtin`, `internal/rbac/ceiling`, `config/crd/bases/*` |
| T2 | Compiler library (flatten, classify, hub/member render, shards, budgets) | L | T1 | `internal/rbac/compile/*`, `go.mod` |
| T3 | Hub compiler controller, `matr-rbac-compiler` identity, role/binding status, builtin applier | M | T2 | `internal/controllers/rbac/hub_compiler.go`, `internal/controllers/iam/{builtin,binding_status}.go`, `internal/controllers/manager.go`, `charts/matrspace/templates/rbac-compiler.yaml` |
| T4 | Tenant controllers: workspace labels/retention, project hub ns/claims/env status, user cleanup, token GC | M | T1 | `internal/controllers/tenant/{workspace,project}_controller.go`, `internal/controllers/iam/{user_controller,accesstoken_gc}.go` |
| T5 | Generated-content publisher + ClusterRenderer (tenant.*, system.impersonation, system.admin, budgets) | L | T2, T4, B-line BD types | `internal/delivery/generated`, `internal/controllers/tenant/render_controller.go`, `api/delivery/v1alpha1/bundledeployment_types.go` |
| T6 | Applier core + tenantsync + hub in-process agent + applier identities | L | T5 | `internal/agent/applier`, `internal/agent/tenantsync`, `internal/controllers/hubagent`, `charts/matrspace/templates/appliers.yaml` |
| T7 | Gateway expansion index, trim/intersect/limits, filter steps 3/4/10/11, longconn, userinfo memberships, hubproxy/clusterproxy/assertion changes | L | T1, T3 | `internal/authz/expand`, `internal/gateway/filters/{requestinfo,cluster,credential,groups}.go`, `internal/gateway/longconn`, `internal/gateway/{hubproxy,clusterproxy,identity}`, `internal/authserver/{directory,assertions,local}.go`, `internal/assertion/assertion.go`, `cmd/matr-apiserver/hub.go` |
| T8 | PAT: issuance/list/revoke endpoints, authenticator, fresh-login fallback, CA endpoint, login-time write | M | T1, T7 | `internal/authserver/pat.go`, `internal/authserver/local.go`, `charts/matrspace/templates/apiserver-rbac.yaml` |
| T9 | Agent-side group filter + agent chart RBAC/guards/ceiling | M | T2, B-line agent | `internal/agent/groupset`, `internal/agent/impersonation/proxy.go`, `charts/matr-agent/templates/{appliers,tenant-ceiling,guards,impersonation}.yaml` |
| T10 | Admission policies + chart values/schema + removal of static roles | M | T1 | `charts/matrspace/templates/admission-tenancy.yaml`, `impersonation.yaml`, `platform-roles.yaml` (delete), `values.yaml`, `values.schema.json`, `files/controller-manager-rules.yaml` |
| T11 | Console: members tabs, tokens page, kubeconfig, tenant navigation | L | T7, T8 | `console/apps/shell/src/{api/iam.ts,api/tokens.ts,routes/*}` |
| T12 | Tests: envtest suites, kind parity e2e, kubectl workflow, smoke-tenancy, lab runs | L | T3–T11 | `internal/**/_test.go`, `test/e2e/{tenancy_single,tenancy_multicluster}_test.go`, `test/e2e/parity`, `hack/{kubectl-workflow,smoke-tenancy}.sh`, `hack/smoke-hub.sh` |
| T13 | Docs (criterion #9): tenancy model, roles catalogue, kubectl with PAT, known differences (`whoami` placeholder, `--as` rejected, no ResourceQuota) | S | T8, T11 | `website/` docs, `docs/releases/v0.3.0.md` |

Critical path for criterion #2 (single cluster): T1 → T2 → T3 → T4 → T5 → T6 → T7 → T8 → T10 → T12. Criterion #6 additionally needs T9 + B-line agent.

---

## 21. Risks

1. **B-line coupling** (BD types, publisher/applier, agent, tunnel): criterion #6 cannot pass without the B-line agent; mitigated by implementing §3.4/§8.1/§8.2 minimal on the A side for the hub and proving the same code in `matr-agent`.
2. **Reauth not available** → PAT issuance on the fresh-login fallback (C13) is weaker than §6.10 against stolen cookies; must be replaced before plugins (v0.6).
3. **Group limits are temporary** (D-4 256/100, D-3 retest pending, FU-001); users with many per-project roles can hit 403 – error text tells the admin to use workspace/global roles.
4. **Managed clusters < 1.36 or with the ConstrainedImpersonation gate off** have no proxy at all (D-1 (b)); criterion #6 must use a ≥1.36 managed cluster (7.1 纳管档 includes 1.35).
5. **Deliberate deviations** (C3 hub flatten, C5 guard-5 condition, C7 global/cluster routing, C8 named-scope trimming, C15 channel-less shards, C16 static guards, `globalRoleSubjects`) need to be written back into RFC 0001/0002 by dated notes (H-11 post-finalisation change rules).
6. **Upgrade from alpha.1**: static CRBs renamed → short 403 window; env namespace adoption relies on alpha.1 annotations; no upgrade promise (13.1 #13).
7. **Compiler identity power**: `matr-rbac-compiler` holds `*` on all platform API groups; its token is only minted by `matr-controller-manager`, which already is hub-critical; static check restricts its use to `internal/controllers/rbac`.
8. **Quota controller dependency**: `count/accesstokens` requires kube-controller-manager's quota controller (H-6); envtest lacks it – tests use a stand-in as in the v04 prototype.
9. **Informer freshness signal** is approximated by watch-error tracking; quiet-period detection remains H-8 "随实现写定".
10. **Single leader** runs compiler, renderer and the hub applier; large catalogues at 500 clusters need per-cluster sharded reconciles (1.0).
