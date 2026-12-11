# v0.3.0 integrated implementation plan (synthesis of the five subsystem specs)

| | |
|---|---|
| Milestone | v0.3.0 = design 11.4 "阶段一" exit (preview, `v1alpha1`, no upgrade promise, 13.1 #13) |
| Baseline | `main` @ `17e93d2` (v0.3.0-alpha.1 + public-release fixes) |
| Inputs | [`multicluster.md`](multicluster.md) (MC-00…17), [`tenancy.md`](tenancy.md) (T1…13), [`longconn.md`](longconn.md) (W1…15, here "LC-W*"), [`mcp.md`](mcp.md) (W0…14, here "MCP-W*"), [`supplychain.md`](supplychain.md) (SC-W01…17); `docs/validations/decisions-2026-12-10.md` (R-1…R-8, follow-ups 1–13); design 00 §4.1, §11.3–11.6; RFC 0001–0004 (finalized 2026-12-06) |
| Size unit | person-days (pd): S = 2, M = 4, L = 8, XL = 13 (longconn spec's scale) |
| Status | Written read-only against `17e93d2`. All resolutions, gaps and spec-level choices below were recorded on 2026-12-10 as decisions K-1…K-103 in [`docs/validations/decisions-2026-12-10-v0.3.md`](../../validations/decisions-2026-12-10-v0.3.md) (P0.0); where this plan and that record differ, the record wins (e.g. toolchain go1.27.5 instead of go1.27.4, K-1; build names, K-69; `/query` details, K-59 and [`query.md`](query.md)) |

---

## 0. Executive summary

1. **The five specs together cover exit criteria 2, 3, 5, 6, 9 fully and 8 for the hub only.** Criteria **1** (3-host HA self-built cluster + auto-registration + node scaling on every tier-1 OS), **4** (GPU) and **7** (metrics isolation) have **no spec**; criterion 8 for member clusters and criterion 1's "auto-register" half depend on the missing C-line (host provider / host agent) work. They are carried as follow-up streams X1–X4 (§7). Per decision R-1's reasoning, do not tag `v0.3.0` until all nine criteria hold. Tag `v0.3.0-beta.1` after Batch 4.
2. **58 cross-spec conflicts were found** (§2). Most are naming or shape clashes between two or three specs that touch the same contract: the assertion issuer signature, the hub/cluster proxy transports, the generated-content and applier packages, impersonator group-shard names, guard delivery, reauth, ingress CA distribution, install.sh and the chart. One is a real wire-format collision: the multicluster recovery token and the MCP refresh token both use the prefix `mrt1.`. Resolved: the recovery token becomes `mrc1.`. Each conflict is resolved against the RFC text, and §3 gives the canonical Go signatures.
3. **The specs leave gaps the RFCs mark "v0.3"** (§4). The two that matter: `/query` pushdown, whose differential test is the regression test for hard constraint 4 and therefore part of criterion 3 (RFC 0001 §15 row 12), and §6.10 per-operation reauth (RFC 0001 §15 row 38). Three specs depend on reauth and each invented a different fallback. Smaller gaps: a hard-constraint suite for the console paths, filter views, assertion algorithm alignment (ES256, RFC 0001 §6.1) and R-5 token binding. These are added as items P3.4, P3.5, P3.6 and P0.4, plus a one-off seams refactor (P0.2).
4. **The plan has five batches (0–4).** Items inside a batch touch disjoint files. Generated files are merged by regenerating them, under the rules in §2.7. Each batch ends with a checkpoint on CI/envtest, on the kind multi-cluster environment and on the lab VMs.
5. **Size.** Batches 0–4 come to about 420 pd: about 340 pd from the five specs after de-duplication, plus about 80 pd for gaps, seams and integration. The critical path is about 13 weeks with 8–10 parallel engineers. Follow-up streams X1–X4 (C-line lifecycle, Component bundles, observability-min, GPU) add about 180–230 pd and can run in parallel from Batch 1. Full v0.3.0 is then about 17–19 weeks.

---

## 1. Method

- All five spec files were read in full. Each claimed code fact used for a resolution was re-checked against `main` (file names such as `internal/agent/tenantsync`, `internal/agent/pull` and `internal/controllers/iam/mcpaccesspolicy_controller.go` already exist as stubs; `HubClusterName = "host"`; the chart's `matr:impersonator:groups:platform` and `matr:hub-impersonator:console:ceiling`; `apiserver.externalURL` exists and is empty; `go 1.26.0`). Each claimed RFC fact was re-checked against the RFC text: RFC 0001 §6.1 "算法一律 ES256", §10.3 shard name `matr:impersonator:<通道>:groups:<分片>`, §15 v0.3 rows, App. table of credential formats (`matr_pat_…`); RFC 0002 §6.3 `system.impersonation` / `system.guards` / `system.admin` rows, §7.2 Full-profile guard delivery, §13.3 Hub-type rules.
- Rule for resolutions. Finalized RFC text wins. Where the RFC is silent, the more least-privilege or more uniform option wins. Where an RFC is internally inconsistent, the resolution is recorded as a dated decision (H-11 procedure), drafted in P0.0 before any code that depends on it.

---

## 2. Cross-spec conflicts and their resolution

Columns: conflict → which specs → resolution (and RFC basis). "DR" = goes into the P0.0 decision record.

### 2.1 Toolchain, crypto, wire formats

| # | Conflict | Specs | Resolution |
|---|---|---|---|
| K1 | `go` directive: MC `1.27.3`, MCP `1.27.0`, SC `1.27.0`; each spec bumps the toolchain itself | MC-00, MCP-W0, SC-W01 | **One item, P0.1.** `go 1.27.3` in `go.mod`, `api/go.mod` and `go.work`. remotedialer v0.6.2's go.mod requires 1.27.3, and `go mod tidy` would raise the directive to that anyway. Toolchain `go1.27.4`, `GOTOOLCHAIN=local` (decision C-3). New dependencies are added by the item that first imports them (§2.7). The sigstore-go v1.3.0 fallback (SC) is no longer needed. |
| K2 | Assertion algorithm. The code uses EdDSA (R-4) and MC's `/agent/v1/jwks` publishes `kty: OKP`. RFC 0001 §6.1 and §7.1 say "一律 ES256" (`assertion` key: ES256). MCP C1 proposes ES256. | MC-06, MCP C1, R-4 | **Switch assertions to ES256 in P0.4**, before any remote agent exists, so there is no compatibility cost (v0.3 has no upgrade promise). Header `{"alg":"ES256","kid":"assertion-<hex12(sha256(SPKI))>","typ":"matr-assertion+jwt"}`. `matr-keys/matr-key-assertion` becomes P-256 PKCS#8. The agent JWKS is `{"version":<ms>,"keys":[{"kty":"EC","crv":"P-256","alg":"ES256","use":"sig","kid","x","y"}]}`. This partly supersedes R-4 (DR). Stdlib `crypto/ecdsa` only, so still no JOSE library in the assertion path. |
| K3 | `mrt1.` prefix used twice: MC recovery token `mrt1.<cluster>.<id>.<secret>` and MCP refresh token `mrt1.<kid>.<…>` (spike/04, validated in S2) | MC-05 §6, MCP 9.5 | Keep the refresh token as `mrt1.` (validated). **Rename the recovery token to `mrc1.<cluster>.<id10>.<secret43>`**; join stays `mjt1.`. New doc file `internal/registration/token/doc.go` lists all prefixes (`matr_pat_`, `mjt1.`, `mrc1.`, `mrt1.`) and publishes secret-scanning regexes in the docs (DR). |
| K4 | `IssueClusterAssertion` is changed three incompatible ways: LC adds `IssueOptions{MaxConnectionAge}`; MCP adds `IssueOptions{MCP, RequestID, DownstreamID}`; T7 adds `groups expand.TargetGroups` | LC-W6, MCP-W7, T7 | One signature, landed in P0.4 (§3.1). |
| K5 | jws verifier: `DisallowUnknownFields` and no `scope`/`mcp` value checks; RFC 0001 §6.6 says ignore unknown claims | MCP C2 | P0.4: ignore unknown claims and check known ones strictly (MCP 13.5 list). Golden vectors for upgrade `rth` (LC §3.2) are added in the same item. |
| K6 | Two `typ`/format tables for PAT: tenancy uses `matr_pat_<id26>_<secret52>` (base32); RFC only says `matr_pat_<标识>_<密文>` | T8 | Tenancy's format stands; it is compatible with the RFC. |

### 2.2 Gateway request path (hub proxy, cluster proxy, agent)

| # | Conflict | Specs | Resolution |
|---|---|---|---|
| K7 | Request parsing in three places: LC's new `internal/requestinfo`, tenancy's `filters.WithRequestInfo` with its own `RequestInfoFactory`, and MCP's writegate with another factory | LC-W1, T7 §11.5, MCP 13.6 | **`internal/requestinfo` is the only parser** (P0.3). Tenancy's filter stores `requestinfo.Parse(...)` with `request.WithRequestInfo`; MCP's writegate calls `requestinfo.Parse`. `.golangci.yml` depguard lets the agent import `internal/requestinfo` and `internal/proxyhdr` only. |
| K8 | Outbound headers. RFC 0001 §5.1 point 3 requires building them from a whitelist. LC builds that whitelist for clusterproxy and the agent; MCP's hub transport rejects identity headers but keeps cloning; MC's machine hub proxy "builds from blank" with its own list | LC-W2, MCP 13.3, MC-06 | **`internal/proxyhdr.Outbound` everywhere**: `/apis` hubproxy, MCP's bound hub transport, clusterproxy, agent impersonation, and the M1 machine hub proxy (which uses only `Accept, Accept-Encoding, Content-Type, User-Agent`). The RFC 0001 §5.1 test "outbound header set == whitelist" runs once per path (P3.6). |
| K9 | Cluster-proxy transport abstraction: MC-08 `TransportSelector.RoundTripper(id, upgrade)`; LC §3.4 `AgentTransport{BaseURL, RoundTripper, UpgradeRoundTripper}`; MCP 13.4 `clusterproxy.Transport.For(id, cluster, mcp, seq)` over a raw dialer | MC-08, LC-W4, MCP-W7 | **`AgentTransport` (LC §3.4) is the only abstraction.** Implementations: `NewLocalAgentTransport(tunnel.Dialer)` from LC, `inner.NewAgentTransport(pool)` from MC-07/08 (h2 pooled; upgrade = fresh `Dial` + inner TLS with ALPN `http/1.1` only, LC §2 #3), and `cmd/matr-apiserver/transports.go: selecting{hubID → local, else → remote}`. MCP's `Transport.For` becomes a signing `RoundTripper` over `AgentTransport.RoundTripper(c.ID)`. `/clusters` and MCP share one function, `clusterproxy.sign(ctx, id, tg, cluster, req, opts)` (RFC 0001 §5 "same forwarding code"). `TransportSelector` is dropped. |
| K10 | Hub proxy: tenancy `SetImpersonation(h, id, tg, path)`; MCP `SetImpersonation(h, id, PathHub, mcp)` plus `Transport.For(id, mcp, seq)` | T7 §11.4, MCP 13.3 | One signature (§3.2). Group trimming happens **per outbound request inside `Transport.RoundTrip`**: build the `expand.Target` from the outbound request's RequestInfo, so `/apis` and MCP `_platform` trim identically. |
| K11 | Long-connection registry: tenancy T7 §11.6 defines `internal/gateway/longconn.Registry.Track`; LC-W3 defines `Registry.Admit` in the same package. LC-W9 recomputes groups with `Directory.Groups` on GRB events; tenancy removes `Directory.Groups` | T7, LC-W3/W9 | **LC owns `internal/gateway/longconn`.** Tenancy's `Track` is dropped. The group-change trigger is `expand.Index.Subscribe(func(gen))` wired in `wire_authn.go`, recomputing `longconn.GroupsHash(index.Full(user))` and calling `CloseWhere(ErrGroupsChanged, …)`. `Entry` gains `Credential` and `CredentialID` (session ID / PAT id), so PAT deletion closes that PAT's streams with `ErrSessionRevoked` (4003). MCP's `subscriptions/listen` streams register with `Kind: "mcp-stream"`, `Cluster: "mcp"` so revocation closes them too. |
| K12 | Agent `impersonation.Proxy` edited by four specs: LC-W5 (upgrade transports, `cmax`), MC-12 (JWKS keyset, group intersection, probe), T9 (`groupset.Filter`, `MaxGroups`), MCP-W7 (mcp extras) | — | Single owner, P2.4, implementing all four in one change set. |
| K13 | Agent-side group filter: MC-12 `Groups func(ch)` from the applied `system.impersonation` content; tenancy `groupset.Filter` from an informer on labelled ClusterRoles, read by `matr-agent-cache` (an SA MC never creates) | MC-12, T9 §8.4 | Interface **`internal/agent/groupset.Filter`** with two implementations. `FromApplied`, for remote agents, reads `apply.AppliedImpersonationGroups(channel)`, the union of shard `resourceNames` for that channel from the last applied `system.impersonation`; it needs no extra RBAC. `FromClusterRoleCache`, for the gateway's in-process hub agent, uses the gateway's label-selected ClusterRole cache. Hard limit 256 → 403 before filtering. **No `matr-agent-cache` SA in v0.3.0** unless P3.5 (`/query`) adds it. |
| K14 | Self-check implemented twice: MC-12 (old `impersonate` verb check) and MCP-W11 `internal/impcheck` (six SAR checks); MCP runs member checks as `matr-agent-cache` | MC-12, MCP-W11 | **`internal/impcheck` only** (P2.4). The remote agent runs it as `matr-agent` (`subjectaccessreviews create` is already in MC-13's `matr:agent:self`). Results go to the new field `ClusterReport.status.capabilities.selfCheck[]` (P0.5a). |
| K15 | `ImpersonationReady`: the alpha controller writes reasons `VersionSupportsConstrainedImpersonation`/`VersionTooOld`; RFC 0001 §14 uses `Constrained`/`ConstrainedUnavailable`/`FallbackConfirmed`/`Misconfigured`. MC defines a probe for remote agents only; for Hub, "no scaffolding" | MC-04/12, MCP C9 | Reasons per RFC (alpha reasons removed). **The Hub type gets the same report pipeline**: the cluster controller creates the scaffolding subset {RB `matr:controller-manager`, SA `matr-agent`, RB `matr:agent`, RB `matr:gateway-token:agent`, Lease `agent`, `ClusterReport report`} in `matr-cluster-<hub>`. The gateway's in-process agent runs `report.Reporter` and `impersonation.Probe` with M1 tokens for `matr-cluster-<hub>/matr-agent`. There is one status path for every cluster type, and MCP's gate reads real reasons. |
| K16 | Self-endpoint access checks (join/recovery tokens, PAT `?owner=`, revoke): MC uses SAR `user=<real name>`; tenancy uses the hub view (`user=matr:proxy`, trimmed groups, extras) | MC-06, T8 §12.3 | **One helper, `internal/authz/selfsar.Check(ctx, id, tg, attrs)`**, with `user: matr:proxy`, the trimmed groups for the target namespace, and the same extras as impersonation. This is consistent with D-2 and H-7: hub RBAC never binds real user names. Not cached (RFC 0001 §15 row 59). |
| K17 | Credentials accepted on `/registration/v1/`: MC says session only (alpha); RFC 0001 §6.1/§4.1 accepts PAT on the path, but token issuance only from `session` with reauth or a fresh `oidc` | MC-06, T8 | (Amended 2026-12-11.) Authenticate with the shared `authn.Chain{PAT, Session}` from P2.8; MCP tokens are rejected (mis-delivery matrix, P3.6). The only v0.3.0 handlers, `clusters/{c}/join-tokens` and `clusters/{c}/recovery-tokens`, are credential-class (RFC 0001 §6.10: tokens cannot issue or extend credentials; §15 row 38): they accept only `session` plus a valid `Matr-Reauth` (K39), and a fresh `oidc` once `matrctl login` exists (v0.6). PATs of any scope get 403 `PersonalTokensCannotIssueTokens`, as for PAT issuance (T8). Later non-credential endpoints (e.g. listing unregistered agents) accept PATs per the §6.1 verifier matrix. |
| K18 | Hub console ceiling: alpha uses `resources:["*"]` on platform groups (MCP C4: exposes identity state). Tenancy adds a hubproxy 403 list; MCP adds explicit-list generation plus a VAP | MCP 14.4/14.5, T §12.6 | Both layers, from **one table** `internal/rbac/ceiling.KernelPlatformResources` and `IdentityStateResources` = {`accesstokens`, `revocations`, `oauthgrants`, `oauthauthorizationcodes`, `oauthpkcechallenges`}. Generated `charts/matrspace/files/hub-console-ceiling-rules.yaml` (excludes identity state); hubproxy 403; VAP `matr-identity-state-protect` (MCP 14.5 #2) **extended to `accesstokens`**. `internal/mcpceiling` imports the table and keeps no copy of its own. |
| K19 | `matr-scope-read-deny-write` VAP defined twice: tenancy 13.8 tests `extra['matrspace.com/scope'] != ['read']` without CONNECT; MCP 14.5 #1 tests `!('read' in …)` with CONNECT | T10, MCP-W9 | One definition, the MCP form (catches CONNECT, i.e. upgrade subresources). It lives in hub `admission-identity.yaml` and in member `system.guards`. |
| K20 | The PAT read-scope rule in the gateway rejects upgrades; LC lets token clients upgrade without Origin | T8 §12.4, LC-W7 | Compatible. Read PATs get 403 on upgrades at step 10. Write/admin PATs are allowed, with no Origin check (no cookie). Test both in P3.6. |

### 2.3 Delivery, RBAC compilation, member-side apply

| # | Conflict | Specs | Resolution |
|---|---|---|---|
| K21 | Generated-content package: MC `internal/delivery/content` (`Encode/Decode/Writer.Sync`, digest over canonical array sorted by (kind, ns, name)); tenancy `internal/delivery/generated.Publish` (same idea) | MC-09, T5 §8.1 | **`internal/delivery/content`** (P1.4). Canonical sort key **(apiGroup, kind, namespace, name)**: adding the group avoids `events` vs `events.k8s.io` collisions. Digest `sha256:` of the canonical array. Part digest = sha256 of uncompressed part bytes. ConfigMap `bdc-<20 hex of part digest>`, `immutable: true`, `binaryData["content.json.gz"]`, ownerRef → BD, label `delivery.matrspace.com/bundledeployment`. ≤5 parts × 900 KiB. Two versions are kept. `generated.Publish` is dropped. |
| K22 | Applier packages: MC `internal/agent/apply` + `internal/agent/pull`; tenancy `internal/agent/applier` + `internal/agent/tenantsync` (the latter already exists as a Noop) | MC-11, T6 §8.2–8.3 | **`internal/agent/apply`** holds the core (SSA, `Plan` narrow/widen, ordering, inventory, `AppliedImpersonationGroups`). **`internal/agent/tenantsync`** (existing package) implements RFC 0002 §6.5 namespace semantics on top of `apply`. **`internal/agent/pull`** (existing) holds the puller. Field managers: `matr-agent/<BD name>` for `system.*`, `tenant.roles` and `tenant.cluster`; `matr-agent/tenant.ws.<ws UID>` for workspace shards. Owner-label values: `system.<use>`, `tenant.roles`, `tenant.cluster`, `tenant.ws.<ws UID>`. Inventory: Secrets `matr-agent-inventory-<n>` on members and `matr-hubagent-inventory-<n>` in hub `matr-system`. Tenancy's "interim label-selector inventory" is dropped. |
| K23 | Who renders BundleDeployments: MC's content controller `internal/controllers/delivery/clustercontent_controller.go` plus a `tenant.Renderer` interface with a builtin renderer; tenancy's `internal/controllers/tenant/render_controller.go` `ClusterRenderer` writing `tenant.*`, `system.impersonation`, `system.admin` | MC-09, T5 | **One controller, the content controller (P2.7)**, renders every BD for every cluster, **Hub included** (profile `Hub`). It calls `system.Render(...)` (MC) and `tenant.Renderer` implemented by `internal/rbac/compile` through the adapter `internal/delivery/render/tenant/compiled.go`. Tenancy's `render_controller.go` is not created. Its status duties move: `Cluster.status.rbac` and budget conditions go to the content controller (field manager `matr-content-controller`); `role.status.undeliveredClusters` goes to the hub compiler. MC's builtin renderer survives only as a test fixture. The `Output` struct is extended (§3.4). |
| K24 | `system.impersonation` contents: MC (RFC 0002 §6.3) has identity + ceiling + group shards; tenancy C16/§8.5 has identity and ceiling static in the agent chart and only shards dynamic | MC-09, T §8.5 | **RFC wins.** `system.impersonation` on Managed/SelfBuilt carries `matr:impersonator:{console,mcp}:identity`, `matr:impersonator:console:ceiling`, `matr:impersonator:mcp:ceiling` (compiled with `mcpceiling.Compile(best(policies, c), MemberCluster)`), the group shards, and the CRBs to `matr-system/matr-impersonator-{console,mcp}`. The agent renderer (MC-13) creates only the SAs. On Hub, `system.impersonation` carries the member-side group shards plus RB `matr:impersonator:console:environment` in each env namespace (RFC 0002 §13.3 ③); hub identity/ceiling ClusterRoles stay in the chart, and the hub `matr:impersonator:mcp:ceiling` is SSA'd by the MCPAccessPolicy controller (MCP 15.1). |
| K25 | Group-shard names: RFC 0001 §10.3 `matr:impersonator:<通道>:groups:<分片>`; tenancy C15 channel-less `matr:impersonator:groups:*` and `matr:hub-impersonator:groups:*`; MC `matr:impersonator:console:groups:<分片>`; MCP binds mcp SAs to the alpha `matr:impersonator:groups:platform` (which tenancy deletes) | T §4/§10, MC-09, MCP 14.1 | **Per channel, per RFC.** Member: `matr:impersonator:<ch>:groups:<shard>`. Hub: `matr:hub-impersonator:<ch>:groups:<shard>`. `ch ∈ {console, mcp}`; `shard ∈ {platform, ws:<ws>, ws:<ws>:<n>}`. The `ws:` prefix prevents a workspace called `platform` colliding; that is the only deviation from the RFC example (DR). The CRB has the same name with subject = that channel's SA. Label `iam.matrspace.com/impersonator-groups: member\|hub`. The budget (5,000 names) is counted per channel. Tenancy C15 is rejected. MCP's binding to `…groups:platform` is replaced by the compiler's per-channel shards (flags `--hub-impersonators`, `--member-impersonators` take `channel=ns/name` pairs). |
| K26 | `system.admin` cluster-admin CRB name: MC `matr:global:platform-admin → cluster-admin`; tenancy `matr:admin:global:<role>`. Under tenancy, `matr:global:platform-admin` is already the CRB to `matr:role:global:platform-admin` (`tenant.cluster`) | MC-09, T §4 | **`matr:admin:global:<r>` and `matr:admin:cluster:<r>` → `cluster-admin`**. `matr:global:<r>` and `matr:cluster:<r>` are reserved for compiled roles (RFC 0001 §10.3 table). |
| K27 | Guard delivery: MC uses `system.guards` (RFC 0002 §6.3, §7.2 Full) named `matr-guard-platform-labels`, `matr-guard-tenant-writes`, `matr-guard-tenant-roles`; tenancy C16 makes guards static in `charts/matr-agent` with names `matr-guard-tenant-namespaces`, `matr-guard-tenant-roles`, `matr-guard-managed-objects` | MC-09, T §13 | **Managed/SelfBuilt (Full): `system.guards`**, as the RFC says (hub-updatable on Full is accepted by RFC 0002 §7.2). Content uses **tenancy's definitions and names** (13.6, 13.8 per K19, 13.9, 13.11; reserved-namespace params from a ConfigMap shipped in the same BD). **Hub: static in hub chart `admission-tenancy.yaml`** (guard 1, 2, 3, guard 5 with the `path=member` matchCondition, managed-objects). This is stricter than the RFC; the hub applier has no VAP rights (DR). The agent renderer ships no guards. The puller's System-before-Tenant ordering means guards exist before tenant content is applied. |
| K28 | Tenant ceiling `namespaces delete`: MC C24 leaves it out ("NamespaceDeletionUnsupported"); tenancy C6 adds it, gated by guard 1 (owner label + `matrspace.com/deletion: Requested`) | MC C24, T C6 | **Tenancy C6.** RFC 0002 §6.5 semantics require deletion, and App. B.9 is explicitly an "初值". Ceiling = B.9 + MC C23 read list + `namespaces delete`, generated from `internal/rbac/ceiling.TenantCeilingRules()` into the agent renderer (MC-13) and into hub `appliers.yaml` (DR). |
| K29 | Ceiling and non-sensitive lists in three places: MC `internal/rbac/ceiling.go` + `internal/rbac/nonsensitive.go` (+C23); tenancy package `internal/rbac/ceiling`; MCP `internal/mcpceiling.{KernelPlatformResources, HubNonSensitive}` | MC-09, T1, MCP-W10 | **One package, `internal/rbac/ceiling`** (P0.6): `Namespaced`, `NonSensitiveRead` (moved from chart helper `matrspace.nonSensitiveRead`), `Sensitive`, `TenantCeilingRules()`, `KernelPlatformResources`, `IdentityStateResources`, `HubNonSensitive`. `make generate` renders the chart helper and files; `verify-generate` diffs them. |
| K30 | Env-namespace owner value: MC C18 uses the interim `p-<projectUID>-<env>`; tenancy uses the NamespaceClaim UID | MC-09, T §3.2 | **NamespaceClaim UID** (both land in v0.3.0). The interim value is dropped. |
| K31 | Hub in-process applier: MC-16 "should"; tenancy T6 "must", with narrow hub role `matr:applier-system:hub` | MC-16, T6 | **Must; single owner P2.7.** Tenancy's narrow hub roles (no `cluster-admin` on the hub). MC-16 is merged into it. |
| K32 | Project controller edited by MC-09 (member path, `AllowsNewEnvironments`) and T4 (rewrite: claims, `matr-proj-<uid>`) | MC-09, T4 | **Single owner P2.6 (T4)**, which includes MC-09's member-path rules: env status from the shard BD, `ClusterNotAcceptingEnvironments`, `cluster.AllowsNewEnvironments`. Placement needs both the workspace authorization (VAP 13.3) and `AllowsNewEnvironments`. |
| K33 | Cluster type fields split across specs: MC `TenancySpec`, tenancy `ClusterTenancy`, tenancy `status.rbac` and budget conditions, MCP condition `MCPPolicyApplied` | MC-01, T §3.3, MCP 15.1 | **All in P0.5a (one file owner).** Names: `ClusterSpec.Tenancy *ClusterTenancy{AllowNewEnvironments *bool}` (no CRD default, H-2); `ClusterStatus.RBAC *ClusterRBACStatus`; conditions `RoleBindingBudget`, `GroupListBudget`, `ContentBudget`, `MCPPolicyApplied`, plus MC's list. |
| K34 | `BundleDeployment`/`HubEpoch` types: tenancy "A adds them if B hasn't" | T §3.4 | Owned by P0.5a (MC-01 shapes). Tenancy's clause is void. |
| K35 | The cluster-namespace guard VAP (MC `matr-cluster-namespace-guard`: only the controller-manager writes RBAC/BD/CM/Secrets in `matr-cluster-*`) would deny (a) the compiler's hub RBs `matr:hub:cluster:<role>` in `matr-cluster-<c>` (tenancy) and (b) the agent's finalizer-removal PATCH on BDs | MC-03, T §6.4, MC-11 | Add `matchConditions` exemptions. Allow `system:serviceaccount:matr-platform:matr-rbac-compiler` for rolebindings per operation (amended 2026-12-11): CREATE needs `object` to carry `iam.matrspace.com/compiled: hub`, UPDATE needs both `object` and `oldObject` to carry it, DELETE needs `oldObject` to carry it. "object OR oldObject" would let the compiler label a scaffolding RB (`matr:agent`, `matr:controller-manager`, `matr:gateway-token:agent`) and then delete it; OR is right for the protection rule 13.12, wrong for an exemption. VAP envtest adds two denials: the compiler adding the label to the `matr:agent` RB; the compiler deleting an unlabelled scaffolding RB. Allow `'system:serviceaccount:' + request.namespace + ':matr-agent'` for bundledeployments UPDATE; the content of that update is restricted by `matr-hub-agent-finalizer` (App. B.5). |
| K36 | controller-manager RBAC: tenancy wants cluster-wide `configmaps` CRUD; MC grants it per cluster namespace through RB `matr:controller-manager` → `matr:controller-manager:cluster-ns` | T §9, MC-03 | **MC's per-namespace RoleBinding** (least privilege). The content writer reads ConfigMaps through an uncached reader (`mgr.GetAPIReader()`), not a cluster-wide informer. |
| K37 | MCP ceiling delivery to members: MCP uses `sink.SetMCPCeiling(cluster, rules)`; MC's renderer says "MCP spec supplies it" | MCP 15.1, MC-09 | The content controller computes `mcpceiling.Compile(...)` itself, a pure function (K24). The MCPAccessPolicy controller sets `MCPPolicyApplied` from `system.impersonation` status: `appliedDigest == spec digest` and the policy generation is recorded in the BD annotation `iam.matrspace.com/mcp-policy=<name>@<gen>`. The sink interface is dropped. |
| K38 | Hub env-namespace exec rights: LC assumes the alpha's k8s `admin`/`view` RBs ("RBAC 不用改"); tenancy replaces them with compiled `env-edit`/`env-admin` | LC-W5, T §5 | Compatible. The catalog's `env-edit` includes `pods/exec|attach|portforward` `get`+`create` (RFC 0001 §9.2, D-5). Smoke and e2e must exec as `ProjectRole developer` or `admin`, not as platform-viewer. |

### 2.4 Identity, authentication, reauth

| # | Conflict | Specs | Resolution |
|---|---|---|---|
| K39 | Reauth (RFC 0001 §6.10; §15 row 38 is v0.3). MC: chart `admission.requireReauth` checking extra `matrspace.com/reauth`. Tenancy C13: fresh-login window `auth_time ≤ 5 m`, which §6.10 explicitly rejects. MCP 14.5 #3: `oauthclients`/`mcpaccesspolicies` writable only locally. Nobody implements `/oauth/reauth` (MCP returns 501) | MC-03/06, T8, MCP-W4/W9 | **New item P3.4: §6.10 steps 1–4 for `session`** (amended 2026-12-11; the DR K-39 is authoritative). (1) Challenge: at step 10 a list hit without `Matr-Reauth` gets 401 with a challenge (`typ: matr-reauth-challenge+jwt`, HMAC with key use `reauth`, 60 s) carrying the server-computed op digest (SHA-256 of method, path with query, raw body), a server-generated description, the session ID and the user UID. (2) The console navigates top-level to `/oauth/reauth` on the auth origin; it verifies the MAC and shows only that description, then asks the challenge's user for the password (no reuse of an auth-origin session; failures counted). (3) It issues `matr-reauth+jwt` bound to `sid`, `uid` and `op` (60 s) and returns it in the URL fragment to a fixed console callback. (4) The console retries with header `Matr-Reauth`; the gateway checks signature, expiry, session and user equal to the current request, the recomputed digest, then single use by creating a `Token` Revocation named by the hash of `jti`. Only then it adds extra `matrspace.com/reauth=true` on that one downstream request, hub side only; the hub console identity ClusterRole gains `userextras/matrspace.com/reauth` `resourceNames: ["true"]`, mcp and member identities never get it (§15 row 25). **List**: one Go table holds every §6.10 row whose resource exists on the v0.3.0 hub (all kernel CRDs: iam, ops, extension, delivery, tenant, cluster rows), credential-class rows flagged; every kernel CRD declares a risk level (CI check, undeclared = high). Field-change rows: the gateway fetches the current object as the caller; unknown = hit. The gateway's step-10 check and the hub VAP `matr-reauth-gated-writes` (params for unconditional rows, generated CEL for field rows; MCP 14.5 #3 merged into it) are generated from that table. **Credentials**: `session` as above; `pat` with scope `admin` may do non-credential rows without reauth; other PATs, and any PAT on a credential row, get 403 and are denied by the VAP; mcp channel never. Gateway self endpoints (PAT, join, recovery tokens) take `session` + `Matr-Reauth` only (K17). **Deviations** (DR K-39 ①–⑤): challenge carries `sid`/`uid` because console login stays on the main origin (K45); no `oidc`/`serviceaccount` credentials in v0.3.0; CAPI/provider rows with X1; ApprovalRequest plan-digest binding in v0.6; MC's two VAPs stay session-only (stricter). **Fallback if P3.4 slips:** `admission.requireReauth=false`, the 5-minute fresh-login window on gateway self endpoints (still session only), MCP's local-only rule unchanged, and a DR. Remove the fallback before the v0.6 plugin runtime. |
| K40 | Freshness signals: tenancy uses informer sync + watch-error tracking (60 s); MCP uses a revocation heartbeat (15 s write, 60 s stale) | T §11.1, MCP 10.3 | **One package, `internal/cachefresh`** (P1.7): `Tracker{Synced(), WatchErrorSince(), HeartbeatAge()}`. Revocation uses the heartbeat; the expansion index uses sync + watch-error; both map to 503 `Retry-After: 5` and metric `matr_identity_cache_stale{kind}`. |
| K41 | `Directory.Groups` is used by MCP's `MCPAuthenticator` and by LC-W9 but removed by tenancy | MCP 11.3, LC-W9, T §11.2 | `expand.Index.Full(user)` everywhere. MCP's authenticator receives the index. |
| K42 | Identity quota: tenancy `matr-identity/matr-identity-accesstokens` + chart `accessTokens.quota`; MCP `matr-identity/matr-identity-objects` + chart `identity.quota` | T §9/§14, MCP 6.6/17.2 | **One `ResourceQuota matr-identity-objects`** with `count/accesstokens.iam.matrspace.com: 10000` added. Chart key `identity.quota.{grants,authorizationCodes,pkceChallenges,revocations,accessTokens}`; `accessTokens.quota` removed. Template `identity-quota.yaml` (P3.C). |
| K43 | Ingress CA distribution: tenancy adds `--ingress-ca-file`, chart `ingress.caBundle`, install `--set-file` and `GET /.well-known/matrspace/ingress-ca.crt`; MC already publishes `matr-platform/matr-pki-public` (`root.pem`, `trust-bundle.json`) | T §12.3/§14, MC-02/05 | Keep the endpoint; drop the flag and the chart value. The gateway serves `root.pem` from its cached `matr-pki-public`. |
| K44 | External/auth URLs: MC uses `apiserver.externalURL` and `multicluster.agentImage`; MCP makes `externalURL` required and adds `apiserver.authURL` (required) | MC-06/14, MCP 17 | Chart `apiserver.externalURL` (required from P2.C on), `apiserver.authURL` (optional until P4.1 lands install support, required after), `multicluster.agentImage` (digest filled by install from `matr-release`). Gateway flags `--external-url`, `--auth-url`; controller-manager `--hub-external-url` and `--agent-image`. The join-token response `hubURL` = external URL. |
| K45 | Console login stays on the main origin. H-2 wants it on the auth origin with a one-time code; MCP only moves OAuth flows | MCP §8 | Defer the console-login migration to v0.6 (DR; it must land before the plugin runtime, alongside the full §6.10). v0.3.0 has two independent login surfaces: the console on the main origin, MCP/OAuth and reauth on the auth origin. |
| K46 | User cleanup (tenancy §7.6) skips the 15-day hold; RFC 0001 §10.2 interpretation | T | Accept with a DR (no member binds users under u2). |
| K47 | PSA subject kind, flattened hub roles, `matr:hub:` prefix, named-scope trimming, `globalRoleSubjects`, guard-5 `path=member` | T C1/C2/C3/C5/C7/C8 | Accepted as tenancy proposes. All are DRs with dated notes in RFC 0001 §10.1/§10.3/§10.4 and RFC 0002 §7.2/§13.3. |

### 2.5 PKI, install, release artifacts

| # | Conflict | Specs | Resolution |
|---|---|---|---|
| K48 | `matrctl pki init` (MC) writes Secrets and needs `--kubeconfig`; RFC 0004 §17.2 order (SC §13) issues PKI **before** containerd and kubeadm | MC-02, SC §13 | **Split.** `matrctl pki init --dir DIR [--ingress-dns/--ingress-ip]… [--auth-dns …] [--registry-dns/--registry-ip …]` is files only and pre-cluster. `matrctl pki publish --kubeconfig F --dir DIR` runs after kernel namespaces exist and writes `matr-pki/matr-ca-{agent,host,gateway}`, `matr-pki-server/{matr-ca-server, matr-ingress-tls, matr-registry-tls}`, `matr-pki-ext/matr-ca-ext` and ConfigMap `matr-pki/matr-root-ca`. `pki ingress-cert` and `pki registry-cert` stay as renewal commands (signed by the server intermediate). `pki import` serves Helm installs; `pki fingerprint` prints the SPKI pin. |
| K49 | `internal/pki/pki.go` edited by MC-02 (rewrite), SC-W10 (`IssueRegistry`) and MCP-W4 (auth SAN) | — | Single owner, P0.7, with `RegistryTemplate` and the auth SAN included. SC-W10 and MCP-W4 call it. |
| K50 | `hack/release/bundle/install.sh` edited by MC-02, MCP-W4 (`--auth-url`, openssl preflight), tenancy (`--set-file ingress.caBundle`, now void per K43) and SC-W13 (full rewrite) | — | **Single owner, P4.1 (SC-W13 rewrite)**, absorbing the MC and MCP deltas. Until then nobody touches install.sh; dev installs use `helm upgrade --set`. |
| K51 | Agent image on managed clusters: MC ships `images/matr-agent.tar` and runs `ctr import`; SC has no docker tars (everything is in the OCI layout `oci/`) | MC §3.2, SC §8 | No tar. Either `matrctl mirror push --to <member registry>/matrspace` then `matrctl cluster join --image <reg>/matrspace/images/registry.matrspace.invalid/matrspace/matr-agent@sha256:…`, or, on an offline member node, `matrctl hub package import-images --dir <pkg> --role member-system --pin` (pinned, criterion 8). The default image in `cluster join` is the canonical name plus the platform digest from the release manifest. |
| K52 | `hack/smoke-hub.sh` (the install self-check) changed by LC-W14 (exec 101, Origin, rollback), tenancy (platform admin via `globalRoleSubjects`, deletion policy), MCP (MCP segment), SC (system-image audit) | — | Single owner, P4.2. Until then each batch's kind checkpoint runs the spec-local Go e2e. |
| K53 | Two different "fingerprints" in install UX: `--ingress-fingerprint` (PKI SPKI pin, MC) and `--root-fingerprint` (release signing root, SC) | MC, SC | Keep both names. Docs and `install.sh --help` explain the difference; the summary prints both. |
| K54 | Default self-built Kubernetes version: alpha uses 1.36; G-2 re-picks per phase release; 1.38 is due 2026-12-16 | SC SC-9, MC §1.1 | Re-pick at the v0.3.0 freeze under the 7.1 rule. Managed-cluster test matrix: 1.36, 1.37, plus 1.38 if GA (MC §1.1). |

### 2.6 File-level contention (would break the "parallel batch" property)

| # | Hot file(s) | Touched by | Resolution |
|---|---|---|---|
| K55 | `cmd/matr-apiserver/hub.go` | MC-06, LC-W5/W9, T7, MCP-W4/W8 | P0.2 splits it into `hub.go` (shared `hubDeps` struct, cache, startup) plus `wire_authn.go`, `wire_hubproxy.go`, `wire_clusterproxy.go`, `wire_longconn.go`, `wire_agent_local.go`, `wire_machine.go`, `wire_mcp.go`, `wire_oauth.go`, `wire_query.go`, initially stubs. Each later item owns one `wire_*.go`. |
| K56 | `cmd/matrctl/commands.go` | MC-02/13, MCP-W12, SC-W07 | P0.2: `register(*cobra.Command)` from `init()` in each command file. `commands.go` keeps only the root and placeholders. |
| K57 | `internal/controllers/manager.go` | MC-04/05/09, T3/T4/T5/T6, MCP-W3/W10 | P0.2: `controllers.Register(name, setupFunc)` table. Each package has `setup.go`. |
| K58 | Chart shared templates (`values.yaml`, `values.schema.json`, `apiserver-deployment.yaml`, `controller-manager-deployment.yaml`, `apiserver-rbac.yaml`, `controller-manager-rbac.yaml`, `impersonation.yaml`, `admission.yaml`, `ci/full-values.yaml`) | every spec | New per-subsystem templates (`multicluster-rbac.yaml`, `admission-multicluster.yaml`, `admission-tenancy.yaml`, `admission-identity.yaml`, `rbac-compiler.yaml`, `appliers.yaml`, `oauth-clients.yaml`, `identity-quota.yaml`) are owned by their item. **The shared ones are edited only by one "chart integrator" item per batch** (P1.C … P3.C), which applies the value, flag and RBAC rows requested by that batch's items. |

### 2.7 Merge rules for unavoidable shared files

- `go.mod`, `go.sum`: each item adds its own modules with `go get`. On rebase conflict, re-run `go mod tidy`; never hand-edit. `make verify-gomod` gates.
- Generated files (`api/**/zz_generated.deepcopy.go`, `config/crd/bases/*`, `charts/matrspace/files/*.yaml`, chart helper generated from `internal/rbac/ceiling`): regenerate with `make generate`; `make verify-generate` gates.
- Console (`console/apps/shell/src/{router.tsx, layout/sidebar.tsx, i18n/messages.ts, api/mock-gateway.ts, resources/kinds.ts, routes/resource/detail.tsx}`) is one D-line stream with internal order (P1.9 → P2.12 → P3.7). It is not parallelized inside a batch.
- `.github/workflows/ci.yaml`, `Makefile`: owned by P0.1 in batch 0 and by P4.3 in batch 4. In between, items add `make` targets in new `mk/*.mk` include files, a pattern created by P0.1.

---

## 3. Canonical contracts (what P0.x lands so later batches compile against them)

### 3.1 Assertion issuance (`internal/authserver/authserver.go`)

```go
type IssueOptions struct {
    MaxConnectionAge time.Duration      // >0 only for requestinfo.Stream/Upgrade; ≤ assertion.MaxConnectionAgeLimit (24h) (LC-W6)
    MCP              *assertion.MCPClaims // required iff subject.Channel()==ChannelMCP, forbidden otherwise (MCP 13.4)
    RequestID, DownstreamID string      // default: requestid.Next(ctx) (MCP 13.4)
}
type AssertionIssuer interface {
    IssueClusterAssertion(ctx context.Context, subject *identity.Identity, groups expand.TargetGroups,
        audience assertion.ClusterID, binding assertion.RequestBinding, o IssueOptions) (assertion.Signed, error)
}
```
- Fills `Claims.Groups` from `groups` (T7 §11.4), `Scope` from subject extra (MCP), and `MaxConnectionAge`/`cmax` (LC). After signing, returns `ErrAssertionTooLarge` when the result exceeds `--assertion-max-bytes` (65,536). ES256 (K2).
- `internal/authz/expand/targetgroups.go` (P0.4): `type TargetGroups struct{ groups, dropped []string; target Target }` (unexported fields). Accessors: `Groups()`, `Dropped()`. `func FromContext(ctx) (TargetGroups, bool)`. A temporary `Untrimmed(id)` keeps the alpha behaviour until P2.8 installs `WithGroupExpansion`.
- `internal/gateway/identity`: `Identity.SessionID()`, `Identity.CredentialID()` (session ID or PAT id), `WithAuthenticationOptions(next, auth, ch, Options{Challenge})`, with `ErrUnavailable` → 503 (MCP-W6, LC-W6).

### 3.2 Hub proxy (`internal/gateway/hubproxy`)

```go
func SetImpersonation(h http.Header, id *identity.Identity, tg expand.TargetGroups, path assertion.Path, mcp *assertion.MCPClaims)
type Transport struct{ hub *url.URL; anon http.RoundTripper; tokens *tokens.Source; impersonators map[assertion.Channel]tokens.Identity; index *expand.Index; log logr.Logger }
func (t *Transport) For(id *identity.Identity, mcp *assertion.MCPClaims, seq func() (rid, downstream string)) http.RoundTripper
```
`RoundTrip` steps, in order:
1. Reject outbound `Impersonate-*`, `X-Remote-*`, `Authorization` and `Cookie`.
2. Classify the path (MCP 13.3: synthesized `/api`, filtered `/apis`, allowed groups, self-reviews).
3. Return 403 for identity-state resources (K18).
4. Set headers with `proxyhdr.Outbound`.
5. Trim groups with `index.TrimFor(id, targetOf(requestinfo.Parse(out)))`.
6. Call `SetImpersonation`.
7. Attach the channel's impersonator token.

If the request is a reauth-proven `/apis` write, set `matrspace.com/reauth=true` (P3.4). The `/apis` handler is `httputil.ReverseProxy{Transport: perRequest(t)}`. A `watch` is registered as `longconn.Stream`, with `DeadlineBody` at 60 min (LC-W9).

### 3.3 Cluster proxy (`internal/gateway/clusterproxy`)

```go
type AgentTransport interface {            // LC §3.4, verbatim
    BaseURL(id assertion.ClusterID) *url.URL
    RoundTripper(id assertion.ClusterID) http.RoundTripper        // local: plain h1 over tunnel; remote: inner TLS 1.3, h2, pooled per cluster
    UpgradeRoundTripper(id assertion.ClusterID) http.RoundTripper // fresh Dial, ALPN http/1.1 only, DisableKeepAlives
}
func NewLocalAgentTransport(d tunnel.Dialer) AgentTransport            // LC
// internal/tunnel/inner: func NewAgentTransport(p *Pool) *AgentTransport  (concrete type, satisfies clusterproxy.AgentTransport structurally,
//   so internal/tunnel never imports internal/gateway; MC-07/08; URI-SAN matr:agent:<id> check)
// cmd/matr-apiserver/transports.go: selecting{hubID: local, default: remote}
type Transport struct{ agents AgentTransport; assertions authserver.AssertionIssuer }      // MCP 13.4, now over AgentTransport
func (t *Transport) For(id *identity.Identity, c ResolvedCluster, mcp *assertion.MCPClaims, seq func() (string, string)) http.RoundTripper
```
The `/clusters/{name}` handler does the following:
1. Resolves the cluster once into `clusterctx.Resolved` (T7 `WithClusterResolution`).
2. Gates on `ImpersonationReady` and `ClusterIDConflict`, returning 503 (MC-08), and keeps the existing 503 + `Retry-After: 5` for a Cluster without `spec.clusterID` or being deleted (written down 2026-12-11: none of them may be served in the up-to-10 s window before the machine plane closes the session). `/query` uses the same gates except `ImpersonationReady` (query.md §6).
3. Classifies the request with `requestinfo.Classify`.
4. Handles proxy subresources: 403 for session credentials (hard constraint 5).
5. Admits Stream/Upgrade requests to `longconn`.
6. Signs through the shared `sign()`.
7. Maps errors: `ErrNoSession` → 503 + `Retry-After: 5`; `ErrDialFailed` → 502; `ErrSessionLost` → 503 before the 101, close code 4004 after it.

### 3.4 Delivery and rendering

```go
// internal/delivery/content
func Canonicalize(objs []*unstructured.Unstructured) ([]byte, error)          // sort (group, kind, ns, name); strip status + server metadata
func Encode(objs) (Encoded{Digest string; Parts []Part}, error); func Decode(src deliveryv1alpha1.GeneratedSource, fetch func(string) ([]byte, error)) ([]*unstructured.Unstructured, error)
type Writer struct{ Client client.Client; Reader client.Reader /*uncached*/ }
func (w *Writer) Sync(ctx, ns, bdName string, class deliveryv1alpha1.BundleClass, priority int32, objs []*unstructured.Unstructured) (digest string, changed bool, err error)

// internal/delivery/render/tenant
type Input struct{ Cluster *clusterv1alpha1.Cluster; Profile Profile /* Full | Hub */ ; Snapshot *compile.Snapshot }
type Output struct {
    Roles, ClusterBindings, AdminObjects []*unstructured.Unstructured   // tenant.roles / tenant.cluster / system.admin
    Workspaces []WorkspaceShard                                         // tenant.ws.<ws>.<bucket> (bucket 0 only in v0.3.0)
    ImpersonationGroups map[string][]string                             // shard → names (per-channel ClusterRoles emitted by system renderer, K25)
    HubEnvironmentBindings []*unstructured.Unstructured                 // Hub only: RB matr:impersonator:console:environment per env ns
    Budget BudgetStatus; Undelivered []UndeliveredRole
}
type Renderer interface{ Render(ctx context.Context, in Input) (Output, error) }   // impl: compiled.go over internal/rbac/compile
func Classify(rules []rbacv1.PolicyRule, ceiling []rbacv1.PolicyRule) Placement

// internal/delivery/render/system
func Render(c *clusterv1alpha1.Cluster, p Profile, t tenant.Output, mcp []rbacv1.PolicyRule) map[string][]*unstructured.Unstructured
//   keys: system.registration, system.impersonation, system.admin (Full), system.guards (Full), system.about
```

### 3.5 Names (single table, `internal/rbac/names` + `api/cluster/v1alpha1` constants)

| Thing | Name |
|---|---|
| groups | `matr:authenticated`, `matr:global:<r>`, `matr:cluster:<c>:<r>`, `matr:workspace:<ws>:<r>`, `matr:project:<ws>:<p>:<r>` (RFC 0001 §10.2) |
| member roles / CRBs / RBs | `matr:role:<level>:<r>`; CRB `matr:global:<r>`, `matr:cluster:<r>`; RB `matr:workspace:<r>`, `matr:project:<r>`; cluster-admin CRB `matr:admin:{global,cluster}:<r>` (K26) |
| hub compiled | `matr:hub:role:<level>:<r>`, `matr:hub:global:<r>`, `matr:hub:{cluster,workspace,project}:<r>`, scope-object grants `matr:hub:workspace:<ws>:<r>` / `matr:hub:cluster:<c>:<r>` / `matr:hub:project:<p>:<r>`; label `iam.matrspace.com/compiled: hub` |
| group shards | member `matr:impersonator:<ch>:groups:<shard>`, hub `matr:hub-impersonator:<ch>:groups:<shard>`, shard ∈ {`platform`, `ws:<ws>`, `ws:<ws>:<n>`} (K25) |
| impersonator SAs | hub: `matr-platform/matr-hub-impersonator-{console,mcp}`; member role: `matr-system/matr-impersonator-{console,mcp}` (hub and members) |
| platform identities | `matr-platform/{matr-apiserver, matr-controller-manager, matr-rbac-compiler}`; `matr-system/{matr-agent, matr-applier-system, matr-applier-tenant}` (members, and the same names in hub `matr-system` for the in-process applier); per cluster ns `matr-cluster-<c>/matr-agent` |
| BDs | `system.{registration,impersonation,admin,guards,about}`, `tenant.roles`, `tenant.cluster`, `tenant.ws.<ws>.<bucket>` in `matr-cluster-<c>` |
| ClusterRoles (hub chart) | `matr:agent`, `matr:gateway-token:agent`, `matr:controller-manager:cluster-ns`, `matr:rbac-compiler`, `matr:applier-system:hub`, `matr:agent:tenant-ceiling` (+`:builtin`), `matr:hub-impersonator:{console,mcp}:{identity,ceiling}`, `matr:impersonator:console:{identity,ceiling,environment,hub-read}`, `matr:impersonator:mcp:{identity,ceiling}` |
| hub namespaces | add `matr-pki`, `matr-pki-server`, `matr-pki-ext`, `matr-registration`, `matr-gateway-certs`; per cluster `matr-cluster-<c>`; per project `matr-proj-<uid>`; per workspace `matr-ws-<ws>` (existing); `matr-identity`, `matr-keys`, `matr-system` (existing) |
| headers | `Matr-Assertion`, `Audit-ID` (= jti), `Matr-Reauth` (P3.4), `Matr-Enroll-Time`, `Matr-Enroll-Signature`, `Matr-Time-T1`, `Matr-Warning: groups-over-soft-limit`, `WWW-Authenticate: Bearer resource_metadata=…` |
| WS close codes | 4001 max age, 4002 idle, 4003 revoked/disabled/groups-changed, 4004 cluster disconnected, 1001 shutdown (LC §5) |
| tokens | `matr_pat_<26>_<52>`, `mjt1.<cluster>.<id10>.<secret>`, `mrc1.…` (K3), `mrt1.<kid>.<…>` (refresh), `at+jwt` ES256 (oidc key), `matr-assertion+jwt` ES256, `matr-reauth+jwt` and `matr-reauth-challenge+jwt` HMAC (key use `reauth`, told apart by `typ`, K39) |
| endpoints | `/agent/v1/{bootstrap,enroll,enroll/{c}/{n},renew,info,jwks,trust,time,hub/…,tunnel}` (MC-06), `/registration/v1/clusters/{c}/{join,recovery}-tokens`, `/oauth/{authorize,reauth}` (auth origin), `/oauth/{token,revoke,jwks,userinfo,tokens/personal}`, `/.well-known/{oauth-authorization-server,openid-configuration,oauth-protected-resource[/mcp],matrspace/ingress-ca.crt}`, `/mcp`, `/query/…` (P3.5) |

---

## 4. Gaps not covered by any spec (added to the plan)

| # | Gap | Why it is in v0.3.0 | Plan item |
|---|---|---|---|
| G1 | `/query` pushdown, plus the hard-constraint-4 differential test (RFC 0001 §5.4, §15 rows 12 and 66; design 4.1 hard constraint 4, 11.3 B-line phase one "查询下推", not in the 11.6 trimmable list) | Criterion 3 requires the regression tests for all five hard constraints. A test of a non-existent path is vacuous, and MCP-HC4-02 explicitly waits on `/query` | **P3.5 (needs a 6th short spec written at P0.0)**. Minimal form:<br>• The agent's `internal/agent/query` (existing stub) holds informer caches for a fixed list: `pods, deployments, statefulsets, daemonsets, replicasets, jobs, services, configmaps(no data), events, namespaces`. Secrets are excluded. Identity is `matr-agent-cache` (cluster `get/list/watch` on the list only, plus `subjectaccessreviews create`).<br>• Per request: verify the assertion, then SAR for the assertion's user, groups and extras per (verb, group, resource, ns); cache by (sha256(groups), channel, gvr, ns) with a 10 s TTL. A grant held only by `resourceNames` or a selector → `409 UseAPIServer` (the console falls back to `/clusters`).<br>• Responses are re-serialized against the schema (hard constraint 5). One audit log line per query on the member.<br>• Gateway route `GET /query/v1/clusters/{c}/{group}/{version}/{resource}?namespace=&labelSelector=&limit=&continue=&sortBy=` over the same `AgentTransport` (path `/query/…` on the agent endpoint).<br>• Differential test: random RBAC × requests, `/query` vs `/clusters`, three-way outcome per §5.4 (port `spike/05:pkg/difftest`).<br>**Fallback (DR)**: if it slips, v0.3.0 ships `/query` = 404 for all credentials, the HC4 test asserts that no non-apiserver read path exists, RFC 0001 §15 row 12 moves to v0.6, and criterion 3 is reported as "met with the HC4 path absent". |
| G2 | Reauth §6.10 (RFC 0001 §15 row 38) | Three specs depend on it (K39) | **P3.4** (backend M+, console S, VAP/test M). |
| G3 | Hard-constraint suite for the **console paths** (`/apis`, `/clusters`): MCP's suite covers MCP and says "控制台路径的同名用例归网关规格", but no gateway spec exists | Criterion 3 | **P3.6**: extend `test/security` (MCP-W13 infrastructure) with HC1–HC5 for `/apis` and `/clusters`, the credential mis-delivery matrix rows for machine certs and PATs, and the outbound-header-set test. |
| G4 | Filter views ("只列出我能看到的命名空间 / 企业空间"; 11.6 says ws and ns views are not trimmable; §15 row 66 perf) | Phase-one A-line scope | **P2.8**, cheap on the expansion index. `GET /query/v1/filters/namespaces?cluster=<c>` returns env namespaces where the caller's trimmed groups hold a binding (all namespaces in the claim index if the caller has a global/cluster read role). `GET /query/v1/filters/workspaces` lists workspaces from the user's memberships. Perf row 66 is measured in P4.3. |
| G5 | Assertion algorithm alignment (K2) | RFC 0001 §6.1 | P0.4 |
| G6 | R-5 follow-up #1 (impersonator token binding, "A 线 v0.3.0 之前"). MCP and tenancy both defer; MC uses Secret-bound tokens for M1 | Follow-up deadline | **P2.1b (should, S)**. `tokens.Identity.Bound{Kind: Secret}` (MC C10) is reused for the hub-side impersonators in `matr-platform`: the gateway creates Secret `matr-apiserver-anchor-<pod>` with ownerRef → its own Pod (same namespace), and binds `matr-hub-impersonator-{console,mcp}` tokens to it. Tokens die with the Pod. Member-role impersonators in `matr-system` (cross-namespace, ownerRef impossible) stay unbound at 600 s (DR, RFC 0001 §9.1 note). |
| G7 | Wiring seams (K55–K58) | Parallelism | P0.2 |
| G8 | Decision records for every deviation, written **before** code | H-11 "要改先写决定" | P0.0 |
| G9 | CRDs installed by the controller (alpha deviation 8), `matrctl hub install` (follow-up #4) | Not an exit criterion | Deferred; DR. install.sh keeps server-side-applying the CRDs from the installer artifact (SC §13). Revisit with X1. |
| G10 | Gateway key rotation and multi-replica (follow-up #2) | Not an exit criterion; R-4 single replica | Deferred to v0.6 (DR). MC's peering code is ported and unit-tested but disabled (`--peer-bind-address` empty). |

---

## 5. Batches

Legend: **Files** are exclusive to the item within its batch, except generated files and go.mod (§2.7). "From" lists the source spec items merged into the plan item.

### Batch 0: Foundations, decisions and seams (≈57 pd; critical path ≈ 2.5 weeks)

P0.0 must land first. P0.1 must land before the others start, P0.2 right after it, and the rest then run in parallel.

| ID | From | Scope | Files (exclusive) | Size | Deps |
|---|---|---|---|---|---|
| P0.0 | new | Decision record for K1–K58, G1–G10 and every spec deviation listed in §9; dated notes queued for RFC 0001–0004; 6th mini-spec [`query.md`](query.md) for G1 | `docs/validations/decisions-2026-12-10-v0.3.md` (RFC notes are listed there, applied in P4.4), `docs/plans/v0.3.0/*` | S (orchestrator) | — |
| P0.1 | MC-00, MCP-W0 (toolchain part), SC-W01 | `go 1.27.3`, `go1.27.4`; `internal/timescale` (build tag `matrtesttime`) + `hack/verify-binaries` symbol check; `mk/*.mk` include pattern | `go.mod` (go line), `api/go.mod`, `go.work`, `.github/workflows/ci.yaml`, `hack/images/Dockerfile`, `hack/release/versions.env` (`GO_VERSION`), `Makefile`, `mk/`, `README.md`, `hack/README.md`, `internal/timescale/` | M | — |
| P0.2 | new (K55–K58) | Wiring seams, no behaviour change | `cmd/matr-apiserver/{hub.go,wire_*.go}`, `cmd/matrctl/commands.go` (+ `register`), `internal/controllers/manager.go` (+ `Register`), `internal/gateway/routes.go` (mount table: `/agent/v1/`, `/registration/v1/`, `/oauth/`, `/.well-known/`, `/mcp`, `/query/` → 501 stubs), `internal/gateway/server.go` (Options split into `options_*.go`) | M | P0.1 |
| P0.3 | LC-W1, LC-W2, LC-W8, MCP `requestid.BindSeq` | `internal/requestinfo`, `internal/proxyhdr`, local-tunnel `ErrSessionLost` contract, `BindSeq` | `internal/requestinfo/*`, `internal/proxyhdr/*`, `internal/tunnel/local/*`, `internal/requestid/*`, `.golangci.yml` | M+ (7) | P0.2 |
| P0.4 | LC-W6, MCP-W2, MCP-W7 (jws/assertion part), MCP-W6 (`WithAuthenticationOptions`), K2, K4 | ES256 assertions; `IssueOptions`; `TargetGroups` type; `SessionID`/`CredentialID`; `OnRevoke`; keys `oidc`, `authstate`, `authcode` + ring interfaces; jws unknown-claim policy + value checks; upgrade golden vectors | `internal/assertion/**`, `internal/authserver/{authserver.go,assertions.go,local.go,keyring.go}`, `internal/authserver/oauth/jwks.go` (new), `internal/gateway/identity/*`, `internal/authz/expand/targetgroups.go` | L (9) | P0.2 |
| P0.5a | MC-01, T §3.3 cluster fields, MCP `MCPPolicyApplied`, K14 `selfCheck` field | API: Cluster (spec-level `clusterID` rule C3, `ClusterTenancy`, `status.rbac`, conditions), Enrollment, ClusterReport, BundleDeployment subset, HubEpoch | `api/cluster/v1alpha1/*`, `api/delivery/v1alpha1/*`, `api/ops/v1alpha1/*` (+ generated) | M+ (5) | P0.1 |
| P0.5b | T1 (types), MCP-W1 | API: four role kinds, four binding kinds, RoleTemplate, Group, User fields, AccessToken, Workspace.clusters, Project deletion policy/status, NamespaceClaim; OAuthClient, MCPAccessPolicy, Revocation, OAuthGrant, OAuthAuthorizationCode, OAuthPKCEChallenge | `api/iam/v1alpha1/*`, `api/tenant/v1alpha1/*` (+ generated), `internal/controllers/crds/crds_test.go` | L− (7) | P0.1 |
| P0.6 | T1 (names, catalog, ceiling), MC-09 (`nonsensitive`, C23), MCP-W10 (tables) | `internal/rbac/names`, `internal/rbac/ceiling` (K29, K28 ceiling incl. `namespaces delete`), `internal/rbac/builtin/catalog.yaml`, generator `hack/tools/gen-rbac` → chart helper and `files/*.yaml` | `internal/rbac/{names,ceiling,builtin}/*`, `hack/tools/gen-rbac/*`, `charts/matrspace/files/{hub-console-ceiling-rules.yaml,tenant-ceiling-rules.yaml}` (generated, new) | M+ (5) | P0.1 |
| P0.7 | MC-02, SC-W10 (`RegistryTemplate`), MCP-W4 (auth SAN), K48 | Platform PKI (root re-sign `MaxPathLen 1`, 5 intermediates, templates, SPKI, TrustBundle); `matrctl pki init/publish/import/fingerprint/ingress-cert/registry-cert`; hub namespaces | `internal/pki/*`, `cmd/matrctl/pki.go`, `charts/matrspace/templates/namespaces.yaml` | L− (6) | P0.2 |
| P0.8 | SC-W02, SC-W03, SC-W04 | `internal/supplychain/{oci,sigverify,sign,trust}`; version trust-root fields; deps oras-go v2.7.1, sigstore-go v1.4.1 | `internal/supplychain/{oci,sigverify,sign,trust}/*`, `internal/version/*` | L+ (10) | P0.1 |

**Checkpoint 0.**
- **CI**: `make verify test` with `MATR_REQUIRE_ENVTEST=1` (envtest 1.37). New CRD CEL tests: MC C3 "delete then write `clusterID`" is rejected; tenancy name rules. `go test -race ./internal/tunnel/local/...`. Fuzz smoke for `requestinfo`. sigverify passes the validation-10 12-case matrix.
- **kind** (`make dev`, hub only): `helm upgrade` with the new images; `hack/smoke-hub.sh` (alpha version) 32/32. This proves the ES256 assertions, the seams and Go 1.27 are behaviour-neutral.
- **Lab**: `make release RELEASE_VERSION=v0.3.0-dev.0` (alpha pipeline, Go 1.27.4). `hack/lab/lab.sh restore ubuntu2404-off1 clean --start`; copy; `sudo ./install.sh --yes`. The built-in self-check must pass. This verifies the toolchain change on the offline build chain (MC risk "Go 1.27 升级").

### Batch 1: Engines, new packages with almost no gateway wiring (≈100 pd; ≈3 weeks)

| ID | From | Scope | Files (exclusive) | Size | Deps |
|---|---|---|---|---|---|
| P1.1 | MC-03, MC-04, MC-05, K3, K15, K35 | Hub admission + RBAC for multicluster; cluster controller (UUIDv4, conflict index, scaffolding incl. the Hub subset per K15, status/phase, deletion=Orphan, HubEpoch); registration controller (`mjt1`/`mrc1` tokens, Enrollment verify/approve/issue, Renewal proof, identity records, `matr-pki-public` publish, gateway tunnel cert) | `internal/controllers/cluster/*`, `internal/controllers/registration/*`, `internal/registration/token/*`, `charts/matrspace/templates/{admission-multicluster.yaml,multicluster-rbac.yaml}` | XL+ (21; 2 engineers) | P0.5a, P0.7 |
| P1.2 | MC-07 | Port `spike/03-tunnel:spikes/03-tunnel/{rdtunnel,inner}` → `internal/tunnel/remote` (server, connector, wsconn, peer) and `internal/tunnel/inner` (pool, server, `NewAgentTransport` per §3.3); 409 duplicate session; healthz probe; race regression tests; deps remotedialer v0.6.2, gorilla/websocket | `internal/tunnel/remote/*`, `internal/tunnel/inner/*`, `internal/tunnel/doc.go` | L | P0.3 |
| P1.3 | T2 | `internal/rbac/compile` (flatten, scope-object split, classify, hub/member render, per-channel shards K25, budgets); dep `k8s.io/component-helpers` (Covers) | `internal/rbac/compile/*` | L | P0.5b, P0.6 |
| P1.4 | MC-09 (content, system renderers, tenant interface), T5 §8.1 | `content` package (K21), `render/system` (registration, impersonation K24, admin K26, guards K27 with tenancy VAP bodies, about CRD asset), `render/tenant` interface + `Classify` | `internal/delivery/content/*`, `internal/delivery/render/system/**`, `internal/delivery/render/tenant/{renderer.go,classify.go}` | L | P0.5a, P0.6 |
| P1.5 | MC-11 (applier), T6 §8.2–8.3 | `internal/agent/apply` (SSA per identity, `Plan` narrow→widen, ordering, inventory Secrets, `AppliedImpersonationGroups`), `internal/agent/tenantsync` (RFC 0002 §6.5 table, alpha.1 adoption rule tenancy §8.6) | `internal/agent/apply/*`, `internal/agent/tenantsync/*` | L | P0.5a |
| P1.6 | LC-W3, LC-W7 | `internal/gateway/longconn` (registry with `Credential`/`CredentialID` K11, conn wrap, WS frame scanner + fuzz, DeadlineBody, metrics); filters: Origin check on cookie upgrades, 101 status | `internal/gateway/longconn/*`, `internal/gateway/filters/chain.go` | M+ (6) | P0.3, P0.4 |
| P1.7 | MCP-W3, MCP-W4, K40 | Revocation writer, informer index and heartbeat; identity GC controller; `internal/cachefresh`; auth origin (`--auth-url` **optional** until P4.1; `__Host-matr-authn`; `SafeAuthThen`) | `internal/authserver/{revocation,authorigin}/*`, `internal/cachefresh/*`, `internal/controllers/iam/identitygc_controller.go` | L (9) | P0.4, P0.5b |
| P1.8 | SC-W05, W06, W09, W10 | Release manifest (types, validate, LoadVerified, anti-downgrade); mirror push/verify; stage; `hostops.ImportImages` (pinned); `hostops/registry` (zot config, htpasswd, unit, certs.d) | `internal/supplychain/{manifest,mirror,stage}/*`, `internal/hostops/{images.go,registry/*}`, `test/e2e/systemimages/*` | XL+ (16; 2 engineers) | P0.7, P0.8 |
| P1.9 | LC-W12 → W11 → W13 (serial, D line) | SSAR-driven actions; rollback (kubectl `rollout undo` algorithm + resourceVersion), StatefulSet/Secret templates; generic browser (discovery v2 + Table) on the mock gateway | `console/**` (D-line stream) | XL (14; 2 engineers) | — |
| P1.C | integrator | Controller flags for P1.1 (`--agent-certificate-validity`, `--join-token-max-ttl` (gateway, later)); `admission.requireReauth` value (default `false` until P3.4); controller-manager RBAC rows from P1.1 markers | `charts/matrspace/{values.yaml,values.schema.json,ci/full-values.yaml}`, `templates/controller-manager-{deployment,rbac}.yaml` | S | P1.1 |

**Checkpoint 1.**
- **CI unit/envtest**:
  - P1.1: VAP allow/deny table; 100 concurrent Enrollments on one token → exactly one `Issued`; Manual approval stays in `AwaitingApproval`; Restricted is denied; `matr-pki-public` version is monotonic; Hub scaffolding subset.
  - P1.2: `go test -race -count=3 ./internal/tunnel/...` with all spike regression cases; non-`matr:gateway` certificate rejected.
  - P1.3: golden files for the built-in catalog; property "built-in member rules ⊆ tenant ceiling"; determinism.
  - P1.4: canonicalization stability; part split; `Decode` detects tampering.
  - P1.5: envtest — `Plan` never shows an intermediate state wider than old or new; namespace rule table; Conflict on an unowned namespace; disable instead of delete; explicit deletion.
  - P1.6: `FuzzFrameScanner`; close codes 4001–4004; `DeadlineBody` gives a clean EOF.
  - P1.7: heartbeat stale → 503.
  - P1.8: tamper cases; CI job `supplychain` (zot v2.1.24 + distribution 3.x, cosign v3.1.6 interop in both directions, zot retention/GC).
- **kind**: hub smoke 32/32 (new clusters get UUIDv4; the alpha `host` ID is kept). `matrctl pki init --dir` + `publish` against the kind hub creates the five intermediates and `matr-ingress-tls`.
- **Lab**: none mandatory. Optional: `hack/lab` run of `hostops.ImportImages` on `rocky9-1` to confirm the `ctr import --label` semantics (SC risk 5) before install.sh switches.

### Batch 2: Vertical wiring: gateway, agent, controllers (≈126 pd; ≈3.5 weeks)

| ID | From | Scope | Files (exclusive) | Size | Deps |
|---|---|---|---|---|---|
| P2.1 | MC-06 (+ G6 as P2.1b) | Listener (`ClientCAs` from `matr-pki-public`, `GetConfigForClient`, ingress hot reload from `matr-pki-server/matr-ingress-tls`, `ConnContext`, write-timeout wrap); `machine/{auth,conns,handlers,hubproxy}`; `/registration/v1` (uses `selfsar` K16 + `authn.Chain` K17 once P2.8 lands, session-only stub before; join/recovery-token handlers accept only `session`, plus `Matr-Reauth` once P3.4 lands (the K39 fallback before), PATs of any scope 403 `PersonalTokensCannotIssueTokens`); `tokens.Source` Secret binding (M1 + hub impersonator anchor) | `internal/gateway/machine/*`, `internal/gateway/registration/*`, `internal/tokens/*`, `internal/gateway/server.go`, `internal/gateway/options_tls.go`, `cmd/matr-apiserver/wire_machine.go` | L+ (10) | P1.1, P1.2 |
| P2.2 | LC-W4, MC-08, MCP-W7 (cluster part), LC-W9 | clusterproxy long-conn path, `AgentTransport` (§3.3) with local and remote implementations, selector, `ImpersonationReady` gating, error mapping, signing core `sign()` + `Transport.For`; long-connection flags and registry wiring | `internal/gateway/clusterproxy/*`, `internal/gateway/constraints.go`, `cmd/matr-apiserver/{transports.go,wire_clusterproxy.go,wire_longconn.go}`, `internal/gateway/options_longconn.go` | L+ (10) | P1.2, P1.6 |
| P2.3 | MCP-W7 (hub part), T §12.6, LC-W9 (`/apis` watch) | hubproxy `Transport`/`SetImpersonation` (§3.2), discovery filter, identity-state 403, `proxyhdr`, per-request trim hook (uses `expand.FromContext`/`Untrimmed` until P2.8) | `internal/gateway/hubproxy/*`, `cmd/matr-apiserver/wire_hubproxy.go` | M | P0.3, P0.4 |
| P2.4 | LC-W5, MC-12, T9 (code), MCP-W7 (agent part), MCP-W11 (package), K12–K15 | Agent impersonation proxy: HTTP/1.1 upgrade upstream (port `spike/05:pkg/common/common.go` `NewUpstream` H1), `cmax` required, mcp channel extras and no upgrade, JWKS keyset with rate-limited refresh, `groupset.Filter` (both implementations), hard limit 256, two-step constrained-impersonation probe, `internal/impcheck` | `internal/agent/impersonation/*`, `internal/agent/groupset/*`, `internal/impcheck/*`, `cmd/matr-apiserver/wire_agent_local.go` | XL (13) | P0.3, P0.4, P1.5 |
| P2.5 | MC-10, MC-13, MC-11 (puller), T9 (chart part via renderer), MCP 14.3 | Agent core (identity/hubstate/hubclock/hubclient/enroll/report/manager), puller (epoch, generation, deletion timestamp, digest-verified content, readiness gate, 10-min drift replay), install renderer (SAs `matr-agent`, `matr-impersonator-{console,mcp}`, `matr-applier-{system,tenant}`; tenant ceiling from `internal/rbac/ceiling`; Recreate Deployment), chart rewrite (`hub.ingressFingerprint`, no `caBundle`, Full only), `matrctl cluster join/recover`, helm-vs-renderer parity check | `internal/agent/{identity,hubstate,hubclock,hubclient,enroll,report,pull,endpoint,install}/*`, `internal/agent/manager.go`, `cmd/matr-agent/*`, `charts/matr-agent/**`, `cmd/matrctl/cluster.go`, `hack/verify-agent-manifests.sh`, `hack/tools/manifestdiff/*` | XL+ (16; 2 engineers) | P0.7, P1.2, P1.5 |
| P2.6 | T3, T4 (+ MC-09 member-path rules, K32) | Hub compiler controller (`matr-rbac-compiler` identity, SSA, prune, role/RoleTemplate status, undelivered clusters); built-in catalog applier; binding status (`clusterUID`); workspace controller (labels, authorised clusters, name retention); project controller rewrite (`matr-proj-<uid>`, NamespaceClaims, env status from shard BD, `AllowsNewEnvironments`, budgets gate); user cleanup; AccessToken GC | `internal/controllers/rbac/*`, `internal/controllers/iam/{builtin,binding_status,user_controller,accesstoken_gc}.go`, `internal/controllers/tenant/*`, `charts/matrspace/templates/rbac-compiler.yaml` | L | P1.3 |
| P2.7 | MC-09 (controller), T5 (renderer controller), T6/MC-16 (hubagent), K23/K24/K31/K37 | Content controller for all clusters incl. Hub; `compiled.go` adapter; MCP ceiling via `mcpceiling.Compile` (stub until P3.2: `default` policy rules from `internal/rbac/ceiling.HubNonSensitive`/kernel list); hubagent (in-process puller + applier with `matr-system/matr-applier-{system,tenant}` tokens, inventory `matr-hubagent-inventory-<n>`); `Cluster.status.rbac` + budget conditions | `internal/controllers/delivery/*`, `internal/controllers/hubagent/*`, `internal/delivery/render/tenant/compiled.go`, `charts/matrspace/templates/appliers.yaml` | L+ (12) | P1.3, P1.4, P1.5 |
| P2.8 | T7, T8, G4, K11/K16/K17/K41 | `internal/authz/expand` (index, Full, Trim, intersect with hub-applied shards, limits 100/256/64 KiB, freshness via `cachefresh`, `Subscribe`); filters: `WithRequestInfo` (over `requestinfo`), `WithClusterResolution`, `WithCredentialRules`, `WithGroupExpansion`; `authn.Chain{PAT,Session}`; PAT (issue/list/revoke, authenticator, `lastInteractiveLoginTime`, `/.well-known/matrspace/ingress-ca.crt` from `matr-pki-public`); userinfo memberships; `selfsar`; filter views; long-connection group/PAT triggers | `internal/authz/{expand,selfsar}/*`, `internal/gateway/filters/{requestinfo,cluster,credential,groups}.go`, `internal/authserver/{directory.go,pat.go,userinfo.go}`, `internal/gateway/filterviews/*`, `cmd/matr-apiserver/wire_authn.go` | XL (14) | P0.4, P1.6, P2.6 (compiled hub shards for intersection) |
| P2.9 | MCP-W5 | Authorization server (authelia v0.4.3): provider assembly, clients, stores (codes B, PKCE in etcd, families A, tx, quota gate), authorize (11a rewrite, empty-intersection `invalid_scope`, login, consent), token (C-5 grace), revoke, metadata; port `spike/04-authserver-lib` | `internal/authserver/oauth/**` (except `jwks.go` from P0.4), `cmd/matr-apiserver/wire_oauth.go` | XL (13) | P1.7 |
| P2.10 | MCP-W6 (rest) | at+jwt verifier, `MCPAuthenticator` (groups via `expand.Index.Full`), challenge, PRM | `internal/authserver/accesstoken/*`, `internal/gateway/mcp/{auth.go,prm.go}` | S+ (3) | P0.4, P1.7 |
| P2.11 | SC-W07, W08, W11 | `matrctl mirror push/verify/verify-blob`, `ext mirror`, hidden `hub package …`/`hub registry …`, `version --trust-roots`; release tool `hack/tools/release` (fetch-images, assemble, sbom, sign, manifest, checksums, keygen, tuple-md, verify); osrepo pipeline | `cmd/matrctl/{mirror,ext_mirror,hub_package,hub_registry}.go`, `hack/tools/release/**`, `hack/release/osrepo/*` | XL+ (16; 2 engineers) | P1.8 |
| P2.12 | LC-W10 (D line) | Terminal: `@xterm/xterm` 6.0.0, `@xterm/addon-fit` 0.11.0, SDK `exec.ts` (v5/v4, close codes, exit code), Pod terminal tab, mock WebSocket | `console/**` (D-line stream) | M | P1.9 |
| P2.C | integrator | Values/schema/args for P2.1 (`apiserver.tls.ingressSecret`, `--pki-public-configmap`, `--tunnel-cert-secret`, `--machine-conn-max-lifetime`, `--peer-*` off, `--join-token-max-ttl`), P2.2 (`apiserver.longConnections.*`), P2.8 (`rbac.*`, `tenancy.*`, PAT flags), K44 (`apiserver.externalURL` required, `authURL` optional, `multicluster.agentImage`); `apiserver-rbac.yaml` rows (MC-03/06 gateway rows, T8 rows, MCP-W3 `matr-identity` Role); `controller-manager-rbac.yaml` | `charts/matrspace/{values.yaml,values.schema.json,ci/*}`, `templates/{apiserver-deployment,apiserver-rbac,controller-manager-deployment,controller-manager-rbac}.yaml` | S+ (3) | batch 2 items |

**Checkpoint 2: first integrated slice.**

*kind single-cluster* (`matr-hub` v1.37, plus one round on v1.36):
- `test/e2e/longconn` with client-go WS and SPDY executors: exec, `exec -i`, attach tty, port-forward (WS tunnel + SPDY), `logs -f`, `watch`. 403 on `kube-system`. Deploy with `--exec-max-connection-age=1m --terminal-idle-timeout=30s --stream-max-connection-age=1m` and expect 4001/4002 and a clean watch end. 4003 after logout, after user disable, and after a PAT deletion.
- `test/e2e/tenancy_single_test.go`: users alice, bob and carol; parity matrix of about 150 requests per user, session vs PAT, compared by status class; 100 % equality is required.
- `hack/kubectl-workflow.sh --server …/clusters/host --token-file <bob PAT>`, all 23 steps including the upgrade steps.
- Group-list lag (pause the hubagent System apply) gives `groupsDropped` audit entries.
- `hack/smoke-hub.sh` (alpha) still 32/32, apart from the exec-501 assertion, which P2.2 removes in a test-only patch. This is the only exception to K52, and the line is deleted again by P4.2.

*kind multicluster* (`matr-hub` + `matr-member-1` + `matr-member-2`, `matrtesttime` images, V = 10 min):
- MC E1–E8, E10, E11, E13–E15, E17–E19.
- E12 (RBAC delivery to member-1, env namespace with owner = NamespaceClaim UID).
- `tenancy_multicluster_test.go` parity on `/clusters/member-1`.
- longconn e2e re-run with `MATR_E2E_CLUSTER=member-1` (the "switch cluster" server side).

*Lab*: build a dev bundle (alpha pipeline) and install it on `ubuntu2404-off1` with the old install.sh. Then `helm upgrade --set apiserver.externalURL=…`. Run the smoke checks. This is a regression of the single-node offline path with the new kernel.

### Batch 3: MCP, policy, multicluster completion, `/query`, reauth, security suite (≈87 pd; ≈2.5 weeks)

| ID | From | Scope | Files (exclusive) | Size | Deps |
|---|---|---|---|---|---|
| P3.1 | MCP-W8, W12, W11 (gate wiring) | `/mcp`: SDK v1.8.0 Stateless, upstream core read tools renamed `matr.*`, Provider over the bound transports (§3.2/§3.3), targets (`_platform` and clusters), write gate (via `requestinfo`), `matr.whoami`, audit and metrics, stream cap registered in longconn (K11), self-check gates; `matrctl oauth client …`, `oauth revoke`; deps go-sdk v1.8.0, kubernetes-mcp-server v0.1.3, jsonschema-go v0.4.3 (+ license regeneration, R-8) | `internal/gateway/mcp/{server,tools,provider,targets,writegate,strictjson,whoami,audit}.go`, `internal/gateway/mcp/catalog/*`, `cmd/matr-apiserver/wire_mcp.go`, `cmd/matrctl/oauth.go` | L+ (11) | P2.2, P2.3, P2.10 |
| P3.2 | MCP-W10, K37 | MCPAccessPolicy controller (default policy, per-target compile, invariants, SSA of hub ceilings, `MCPPolicyApplied` from BD status), `internal/mcpceiling` (imports `internal/rbac/ceiling` tables); replaces P2.7's stub source | `internal/controllers/iam/mcpaccesspolicy_controller.go`, `internal/mcpceiling/*` | M | P2.7 |
| P3.3 | MC-14 | Self-built auto-registration (CAPI Cluster watch, conflict annotation, `CNIReady`-triggered agent push through `<name>-kubeconfig`, kube-system UID check before auto-approval, re-push on version change). Envtest with fake CAPI/HostCluster CRDs; real proof waits for X1 | `internal/controllers/cluster/selfbuilt.go`, `internal/controllers/registration/selfbuilt_approval.go` (new file; hook from enrollment_controller via interface added in P1.1) | M | P2.5 |
| P3.4 | G2 / K39 | Reauth per §6.10 steps 1–4 (DR K-39): MAC'd challenge (`matr-reauth-challenge+jwt`: op digest, server description, `sid`, `uid`) on list hits at step 10; `/oauth/reauth` on the auth origin (verify challenge, show only its description, password of the challenge's user, failure counting); `matr-reauth+jwt` (key use `reauth`, HMAC, bound to `sid`/`uid`/`op`, 60 s) returned to a fixed console callback; `Matr-Reauth` verification (session, user, digest, single use via Revocation) in gateway self endpoints and `/apis` writes; extra `matrspace.com/reauth=true`. The §6.10 list table for all v0.3.0 hub resources with credential-class flags and per-CRD risk levels (CI check); `make generate` emits the VAP `matr-reauth-gated-writes`, its binding and params from the table; PAT rules (admin may do non-credential rows; credential rows 403). Tests: §15 row 38 for every row (no reauth, other op, other session, other user, expired, replay, PAT non-admin, admin PAT on a credential row, challenge description not taken from the request) | `internal/authserver/reauth/*`, `internal/authserver/authorigin/reauth.go`, `internal/gateway/reauth/*`, `internal/authz/reauthlist/*`, `charts/matrspace/files/reauth-policy.yaml` (generated), `cmd/matr-apiserver/wire_reauth.go` | L (8; console part in P3.7) | P1.7, P2.3, P2.8 |
| P3.5 | G1 | `/query` minimal + differential test (spec: [`query.md`](query.md), written in P0.0) | `internal/agent/query/*`, `internal/gateway/query/*`, `cmd/matr-apiserver/wire_query.go`, `internal/agent/install/query_rbac.go` (adds `matr-agent-cache`), `test/security/difftest/*` | XL+ (18; 2 engineers) | P2.2, P2.4, P2.5 |
| P3.6 | MCP-W13, G3 | `test/security` (adversary library, HC1–HC5 for `/mcp`, `/apis`, `/clusters`, the credential mis-delivery matrix incl. machine certs and PATs, among them admin-scope PAT → `POST /registration/v1/clusters/{c}/join-tokens` and `…/recovery-tokens` → 403 (K17), RFC 0001 §15 v0.3 rows owned by MCP and tenancy), envtest enhancements (SA issuer flags, quota stand-in, `StartWithImpersonation`), OAuth harness ported from S2 | `test/security/**` (except `difftest`), `internal/envtestutil/*`, `internal/authserver/oauth/oauthtest/*`, `internal/gateway/constraints_test.go` | XL (14; 2 engineers) | P2.*, P3.1 |
| P3.7 | MC-15, T11, P3.4 UI (D line, serial) | Cluster list/wizard/approval/revoke/recovery; members tabs, global-role grants, access-token page + kubeconfig download, tenant navigation from memberships, `WORKSPACE_NAME_MAX = 40`; reauth dialog | `console/**` (D-line stream) | XL (12) | P2.1, P2.8, P3.4 |
| P3.8 | SC-W12 | `build.sh`/`fetch-upstream.sh`/Makefile release targets rewritten for OCI-layout packages, 4.10 naming, root-signed inner and outer `SHA256SUMS`, `release-dev`, repro check, 5-column `images.lock`, zot notices | `hack/release/{build.sh,fetch-upstream.sh,images.lock,notices.py,upstream.sha256,versions.env}`, `mk/release.mk` | M | P2.11 |
| P3.C | T10, MCP-W9, SC-W17, K18/K19/K25/K42 | Hub chart consolidation:<br>• new `admission-tenancy.yaml` (13.1–13.7, 13.9–13.12, hub guards per K27) and `admission-identity.yaml` (scope-read K19, identity-state K18, reauth-gated from P3.4's generated `files/reauth-policy.yaml`, mcpaccesspolicy-invariants);<br>• `impersonation.yaml`: mcp SAs/identity/empty ceilings, `reauth` extra on hub identities, static group list removed, hub console ceiling from the generated file;<br>• `platform-roles.yaml` deleted; `oauth-clients.yaml`; `identity-quota.yaml`;<br>• values (`mcp.*`, `identity.quota.*`, image digests `*.image.digest`), schema;<br>• `hack/verify-charts.sh` (Cilium `useDigest:false` render test) | `charts/matrspace/templates/{admission-tenancy,admission-identity,impersonation,oauth-clients,identity-quota}.yaml`, delete `platform-roles.yaml`, `charts/matrspace/{values.yaml,values.schema.json}`, `hack/verify-charts.sh`, `hack/release/bundle/cilium-values.yaml` | L (8) | P2.*, P3.1, P3.2, P3.4 |

**Checkpoint 3.**
- **CI envtest**:
  - `test/security` HC1–HC5 on three paths; credential mis-delivery matrix.
  - RFC 0001 §15 v0.3 rows: extras pinned by RBAC, self-check, placeholder name, Hub type, one-time auth code and refresh rotation (3-replica harness), scope intersection (three rows), revocation lag, request binding, `selfsubject*reviews` named writes, group limit with the trim-equivalence property, PAT scopes, bind escalation and project isolation, reauth (row 38).
  - `/query` differential: about 500 random requests, `/query` vs `/clusters`, three-way outcome.
- **kind** (nightly job `make test-e2e-multicluster test-e2e`):
  - Full MC E1–E19 (incl. E9 tcpdump has no `Matr-Assertion`/`eyJ`; E16 with a 1 h outbound cut and agent Pod deletion).
  - MCP e2e with the Go SDK reference client (headless login and consent on the auth origin): `matr.whoami` and `matr.pods_list` against `host` and `member-1`; a Secret read gives `isError`.
  - Name non-reuse (tenancy, `--name-retention=2m`).
- **Lab (manual, pre-install.sh)**:
  - L1: `ubuntu2404-off1` hub (dev bundle + `helm upgrade --set apiserver.authURL=https://auth.example.test:30443 …`) and `debian13-1` running a plain kubeadm 1.36 single node from the bundle's binaries. Agent image via `matrctl hub package import-images --role member-system --pin` on the member. Console join, approval and Connected within 5 min. E11/E12 manual versions.
  - MCP client conformance (MCP 19.4), Claude Code 2.1.325, Codex CLI 0.169.0, Gemini CLI 0.68.0, through `ssh -L 30443:<vm>:30443` with both names in the dev machine's hosts file and `NODE_EXTRA_CA_CERTS`. At least 2 of 3 must reach 5/5 on criteria 1–4.
  - L4 browser check (no client-certificate picker) in Chrome and Firefox on macOS.

### Batch 4: Release integration and acceptance (≈52 pd; ≈2 weeks)

| ID | From | Scope | Files (exclusive) | Size | Deps |
|---|---|---|---|---|---|
| P4.1 | SC-W13, MC-02 (install part), MCP-W4 (install part), K48/K50/K51 | `install.sh`/`uninstall.sh` in RFC 0004 §17.2 order:<br>• verify package (`hub package verify`, `--root-fingerprint`, anti-downgrade);<br>• preflight (+ port 5000, + openssl, + disk);<br>• host prep;<br>• `pki init --dir` (ingress, auth, registry SANs; `--external-url`/`--auth-url`, IP-only entry gives a clear error unless `--auth-url` is given);<br>• zot + `mirror push --to hub`;<br>• host binaries; pinned image import; kubeadm; Cilium;<br>• CRDs + kernel (`pki publish`, digests, `apiserver.authURL`, `matr-release`, `matr-registry-reader`);<br>• self-check;<br>• existing-cluster mode via `mirror push`. | `hack/release/bundle/{install.sh,uninstall.sh,README.md}` | M+ (6) | P3.8, P3.C |
| P4.2 | LC-W14 (smoke), T12 (smoke), MCP-W14 (smoke), SC §14.3 | One self-check suite run by `install.sh`:<br>• `hack/smoke-hub.sh`: the alpha checks plus WS/SPDY 101, Origin 403, unsupported upgrade 400, rollback, StatefulSet, Secret, PAT parity subset, MCP segment (auth origin login → PKCE → token → `/mcp`), system-image audit;<br>• `hack/smoke-tenancy.sh`, `hack/smoke-multicluster.sh`, `hack/kubectl-workflow.sh`;<br>• `tools/check-system-images.sh` (installer artifact) | `hack/{smoke-hub,smoke-tenancy,smoke-multicluster,kubectl-workflow}.sh`, `hack/release/bundle/tools/check-system-images.sh` | M+ (6) | P4.1 |
| P4.3 | MC-17, T12, LC-W14, MCP-W14, SC-W16 | CI kind job (`.github/workflows/ci.yaml`: E1, E7, E8, E11, E18 + longconn + tenancy single); nightly kind full suite; `test/mcpclients` (spike/11 mock LLMs + drivers against a real hub); `hack/lab/{e2e-supplychain.sh,e2e-install.sh}` (follow-up #8 nightly install e2e); perf rows (RFC 0001 §15 rows 65, 66, 68; tenancy §19.5) | `test/e2e/**`, `test/mcpclients/**`, `test/integration/**`, `.github/workflows/ci.yaml`, `Makefile`, `hack/lab/*` | XL++ (28; 3 engineers) | P4.1, P4.2 |
| P4.4 | T13, LC-W15, SC-W15, MCP docs, MC §8 | Criterion 9 docs:<br>• website pages: install, supply-chain, mirror, registry, tenancy and roles, kubectl with PAT, MCP clients, terminal/rollback/all-resources, multicluster join;<br>• `docs/releases/v0.3.0-beta.1.md` with the tuple table from the manifest;<br>• `SECURITY.md` signing fingerprints;<br>• `hack/verify-website-offline.sh`;<br>• dated RFC notes from P0.0 applied | `website/**`, `docs/releases/*`, `SECURITY.md`, `hack/verify-website-offline.sh`, `docs/rfcs/*` | L (10) | all |
| P4.5 | SC-W14 | Key ceremony (owner custody, F-1); commit `matrspace-root-2026.pub` and `hack/release/keys/matrspace-release-2026.pub`; RC signing | `internal/supplychain/trust/roots/*`, `hack/release/keys/*` | S (owner) | P0.8 |

**Checkpoint 4: release gate for `v0.3.0-beta.1`.**
1. `make release RELEASE_VERSION=v0.3.0-rc.N RELEASE_KEYS=<owner dir>`; reproducibility check.
2. Lab, on clean snapshots of `ubuntu2404-off1`, `rocky9-1` and `debian13-1`:
   1. Trust bootstrap: `openssl dgst -verify` with the `.pub` taken from the repo.
   2. `sudo ./install.sh --yes --root-fingerprint <F> --external-url https://hub.example.test:30443 --auth-url https://auth.example.test:30443`. The self-check (P4.2) must be green.
   3. A rerun (update path).
   4. `uninstall.sh` followed by a reinstall.
3. `hack/lab/e2e-supplychain.sh` steps 1–7 (SC §17.4): `mirror push --packages all` to zot on a second offline VM (Rocky 9) and to distribution, then offline `mirror verify` on a third offline VM (Debian 13) with zero egress. Negative cases. Criterion-8 hub proxy (registry stopped, Pods deleted, reboot, 0 `PullImage`, also under GC thresholds).
4. MC L1 and L2 (managed `debian13-1`, cut for 1 h, both VMs rebooted).
5. MCP client conformance against the installed hub (≥2 clients 5/5).
6. Longconn browser checklist (LC W14 §4.6) and Playwright `e2e/real/*`.
7. `make test-e2e` (kind) green for 3 consecutive nights.

---

## 6. Exit criteria (design 11.4 阶段一)

| # | Criterion | Satisfied by | Status after Batch 4 |
|---|---|---|---|
| 1 | Offline: hub, then a 3-host HA cluster auto-registered as a member, plus node scaling, on all tier-1 OS; preflight blocks bad hosts | SC (artifacts, osrepo, registry), MC-14/P3.3 (auto-register on `CNIReady`), P0.7 (host intermediate CA) | **Unmet.** Needs X1 (C-line host provider and host agent). Alma 9 has no VM (owner resource, follow-up #7) |
| 2 | Console create/scale/rollback/logs/terminal/delete for Deployment, StatefulSet, Service, ConfigMap/Secret; generic browser; single and switched cluster; console vs kubectl parity | P1.9, P2.12 (console); P2.2, P2.4, P1.6 (long connections); P2.8 (PAT, parity); P2.1/P2.5/P2.7 (member clusters); checkpoint 2 (single) and 3 (member) | **Met** at checkpoint 3 (kind) / 4 (lab) |
| 3 | ≥2 supported external clients via OAuth, read-only MCP as the user; 4.1 five hard-constraint regression tests pass | P1.7, P2.9, P2.10, P3.1, P3.2, P3.6; HC4 via P3.5 | **Met** if P3.5 lands; otherwise "met with HC4 path absent" under a DR (G1 fallback) |
| 4 | GPU nodes auto-detected; cluster admin sees GPU usage in the console | — | **Unmet.** Needs X3 (Component bundles) + X4 (GPU) + X2 (metrics) |
| 5 | One command mirrors all artifacts of the version (incl. host binaries and offline OS repos) to another registry; offline signature verification passes | P0.8, P1.8, P2.11, P3.8, P4.1, P4.3 (lab steps 4–6) | **Met.** The host-agent variant of RFC 0004 §22.1 follows with X1 |
| 6 | Manage a non-platform cluster in the 7.1 managed tier; proxy access and RBAC compilation work | P1.1, P1.2, P2.1, P2.2, P2.4, P2.5, P2.6, P2.7; kind E1–E19; lab L1 on 1.36 (kind 1.37, 1.38 if GA) | **Met** (Full profile only; Restricted deferred, DR) |
| 7 | No bypass entry to the metrics backend; tenants cannot read other tenants' or clusters' metrics via console, kubectl or MCP | Tenancy's hub rules on `observability.matrspace.com/metrics` (P2.6); MCP excludes observability (P3.2) | **Unmet.** No metrics backend or access proxy exists. Needs X2. (With no backend the criterion is vacuous, and that would break criterion 4) |
| 8 | Hub down → self-built cluster system Pods restart or reschedule without pulling | P1.8 (`ImportImages` pinned), P3.C (digest/`IfNotPresent` discipline), P4.2 audit, lab hub-proxy proof | **Partially met** (hub-node proof only). The member-cluster proof needs X1's host agent `StageArtifacts` |
| 9 | Install and ops docs packaged with the version | P4.4 (+ `docs:<version>` artifact via SC) | **Met** |

---

## 7. Unmet after Batch 4: follow-up streams (start in parallel from Batch 1)

| Stream | Covers | Minimal scope (RFC basis) | Reuses from this plan | Size | Must-have before |
|---|---|---|---|---|---|
| **X1 C-line lifecycle** (spec to write: `lifecycle.md`) | Criteria 1, 8 (members) | RFC 0004 minimal:<br>• `HostCluster`/`HostNodePool`/`Host` CRDs, the `cluster-lifecycle` system extension (CAPI v1.15 core + CABPK/KCP) installed by the hub bootstrap per §17.2 step 8 (taken over as "固定内置 Bundle" until v0.6);<br>• host agent `matr-hostagent`: enrollment via `/host/v1/*` on MC-06's machine plane (kind `host`, host intermediate from P0.7), `StageArtifacts` from the hub registry via SC `stage.StageImages` + `hostops.ImportImages`;<br>• preflight decision table (§6.2, O-0x remediation from the osrepo via `stage.ExtractOSRepo`);<br>• kubeadm init/join HA with kube-vip ARP;<br>• `CNIReady` → P3.3 auto-registration;<br>• node scale-out/in;<br>• `matrctl` creating `matr-capi-<name>` + RoleBinding `matr:cluster-controller:kubeconfig` (MC-14 contract);<br>• nightly install e2e on Ubuntu, Rocky and Debian, plus an Alma 9 weekly once the owner provides a VM | P0.7, P1.8, P2.1 (machine auth), P2.11, P3.3, SC host artifacts | 90–120 pd (C line, 2 engineers) | `v0.3.0` |
| **X2 observability-min** (spec to write) | Criterion 7 (and the metrics for 4) | Design 4.1 "可观测访问代理" phase-one form:<br>• VictoriaMetrics single (hub) + vmagent per member as a built-in Component bundle;<br>• backend namespace default-deny NetworkPolicy (Cilium enforces);<br>• write path through a per-cluster credential (agent identity) with the cluster label overwritten;<br>• gateway `/ext/-/observability/query/{fixed-query-id}` with no user PromQL;<br>• SAR on `observability.matrspace.com/metrics` in `matr-cluster-<c>` (rules already compiled by P2.6) for platform and cluster admins only;<br>• console "cluster metrics" page;<br>• tests: no Service exposure, tenant SAR denied on console, kubectl (`/clusters` cannot reach backend Pods: namespace not in any env + proxy subresource rule) and MCP (excluded group) | P2.6 hub rules, P2.2 proxy rules, X3 | 30–40 pd (A + platform-ext) | `v0.3.0` |
| **X3 Component bundles** (MC deferred them "to the first spec that needs it") | Prereq of X2, X4 | RFC 0002 §6.2–§6.4/§7.3 minimal:<br>• `BundleDeployment.spec.class: Component` with `source.oci` (chart by digest from the hub registry);<br>• `matr-installer` identity (Full: cluster-admin);<br>• Helm 4 SDK (v4.3.x, 7.5) in `matr-agent`;<br>• local signature verification through SC's `internal/supplychain/sigverify` (one verifier, RFC 0002 §7.3);<br>• fixed built-in Bundles rendered by the content controller; Hub variant through hubagent | P1.4, P1.5, P2.5, P2.7, P0.8 | 20–25 pd (B line) | X2, X4 |
| **X4 GPU** (spec to write, E line) | Criterion 4 | Design 4.9 C:<br>• NVIDIA GPU operator (driver container; Rocky driver local repo from the `gpu` package) + NFD in `hami` mode (sharing off), as Component bundles;<br>• GPU node preflight;<br>• `gpu` optional package in SC's manifest (`matrspace-gpu-v0.3.0-amd64`);<br>• console "GPU usage" for cluster admins via X2 fixed queries;<br>• lab: needs a GPU host (**owner resource**) | X2, X3, SC | 30–40 pd (E line) | `v0.3.0` |
| X5 owner-only | Alma 9 VM; reference hardware (D-3 group limits retest, token-endpoint P99); Windows (E-5); V-R3 full browser matrix (Windows 11, smart card); legal opinion on osrepo redistribution (13.2 #5); public OCI registry decision (SC F-3); key custody (SC F-1); security mailbox (follow-up #11) | — | — | owner | listed per item |

**Release naming.** After Batch 4, tag **`v0.3.0-beta.1`** (criteria 2, 3, 5, 6, 9 and 8-hub met). Tag `v0.3.0` only after X1–X4 pass the same lab gate, consistent with R-1's rule that the version name must match the exit criteria.

---

## 8. Size estimate

| Batch | pd | Calendar (critical path) | Longest items |
|---|---|---|---|
| 0 Foundations | 57 | 2.5 weeks | P0.4 (9), P0.8 (10) |
| 1 Engines | 100 | 3 weeks | P1.1 (21, 2 eng), P1.8 (16, 2 eng) |
| 2 Wiring | 126 | 3.5 weeks | P2.5 (16), P2.11 (16), P2.8 (14), P2.9 (13), P2.4 (13) |
| 3 MCP / query / security | 87 | 2.5 weeks | P3.5 (18), P3.6 (14), P3.7 (12) |
| 4 Release | 52 | 2 weeks | P4.3 (28, 3 eng) |
| **Total 0–4** | **≈422** (±15 %) | **≈13–14 weeks** with 8–10 engineers | |
| X1–X4 follow-ups | ≈170–225 | in parallel from Batch 1 (C/E lines) → full v0.3.0 at ≈17–19 weeks | X1 |

- **By origin**: MC ≈ 88 (MC-16 merged), tenancy ≈ 62, longconn ≈ 46, MCP ≈ 68, supply chain ≈ 64 (≈ 328 after de-dup of toolchain, delivery, applier, group filter and self-check), plus gaps and integration ≈ 92 (P0.0/P0.2 8, P3.4 8+2, P3.5 18, P3.6 console-path 6, G4 2, G6 2, chart integrators 15, P4.2/P4.4 cross-spec 10, contingency for merged items ≈ 20).
- **By line (10 engineers, 11.2)**: A ≈ 152 (P0.4, P0.6, P1.3, P1.7, P2.3, P2.6, P2.8, P2.9, P3.4, P3.6 and parts of P3.1); B ≈ 120 (P1.1, P1.2, P1.4, P1.5, P2.1, P2.2, P2.4, P2.5, P2.7, P3.3, P3.5); D ≈ 46 (console stream); E ≈ 30 (P2.10, P3.1, P3.2, MCP tests); F ≈ 75 (P0.1, P0.8, P1.8, P2.11, P3.8, P4.1–P4.3). Line F (1 engineer in 11.2) is overloaded by about 2×; per 11.2, add people to F first or move P1.8 and P2.11 to the C line, which is otherwise idle until X1 starts.
- **Critical path**: P0.1 → P0.2 → P0.7 → P1.1 → P2.1 → P2.5 → (P2.7) → P3.5/P3.6 → P4.1 → P4.3. The B line is the bottleneck, as MC's spec also notes.

---

## 9. Decision records to write in P0.0 (owner-delegated; "负责人授权编排者代定")

**Cross-spec (this plan).**
- K2: ES256 assertions; partly supersedes R-4.
- K3: `mrc1.` recovery prefix; token prefix registry.
- K24/K27: RFC-conformant `system.impersonation`/`system.guards` on Full; static hub guards.
- K25: per-channel shards with the `ws:` shard prefix.
- K26: `matr:admin:*` cluster-admin bindings.
- K28: `namespaces delete` in the tenant ceiling.
- K15: Hub-type report scaffolding.
- K39: reauth per RFC 0001 §6.10 steps 1–4 (MAC'd challenge, credential bound to session, user and op digest, the full list for v0.3.0 hub resources) plus fallback; deviations listed in the DR.
- K43: ingress CA endpoint from `matr-pki-public`.
- K45: console login stays on the main origin until v0.6.
- K48: `pki init`/`publish` split.
- G1: `/query` scope plus fallback.
- G6: R-5 partial (hub-side anchored tokens).
- G9: CRDs still installed by install.sh.
- G10: single gateway replica and no key rotation in v0.3.0.

**From the specs** (confirmed, deduplicated):
- MC: C5 root re-sign (users re-import `ca.crt`; release note); C12 role names; C13 `TunnelReachable` from `ClusterReport`; C14 cluster name in the join token; C16 no `status.profile`; C22 ServerAuth on the gateway tunnel cert; C23 ceiling read extension; the H-11 deferrals of RFC 0002 §16 phase-one rows (restricted profile, recovery path one, local signature verification until X3, Component/Extension until X3, byte-budget narrowing, `Cleanup` deletion, `system.agent`, peering disabled, About API "should").
- Tenancy: C1, C2, C3, C5, C7, C8, C17, `globalRoleSubjects`, user cleanup, `matr-identity` for AccessTokens, NamespaceClaim name `<clusterID>.<ns>`, Full profile only for Managed.
- Longconn: §2 #1 (ReverseProxy, not UpgradeAwareHandler: RFC 0001 §4.3 note), #3 (inner TLS h1 for upgrades: RFC 0002 §9.5 note), #4 idle definition, #5 `cmax` mandatory, #6 EOF on stream expiry, #8 the 128 limit counts long connections only, #9 flags rather than a settings object, #10/#11 console still polls and has no kubectl web terminal.
- MCP: C2, C4, C8 tool rename, C15 narrowed extras, `mcp:write` not issued, `/oauth/reauth` covered by K39.
- Supply chain: SC-1 … SC-11 (SC-9: v0.3.0 ships K8s 1.36 only and no 1.35 set or kube-proxy image; amd64 only; TrustRoot/Catalog objects not written).

**Owner-only (not invented)**: key ceremony and custody (SC F-1); fingerprint publication (F-2); public OCI registry (F-3); legal opinion on osrepo (F-4); Alma 9 VM; GPU lab host; D-3 reference hardware; E-5 Windows; V-R3 Windows/smart-card environment; security mailbox; trademark search (G-4).

---

## 10. Explicitly deferred to v0.6 / 1.0 (consolidated; details in each spec)

- **v0.6**:
  - Restricted agent profile (with fixed hashed shards, tenancy C4) and guards 2/4/5/7 on members; recovery path one (`/agent/v1/recover`); intermediate/root CA rotation; user-provided ingress cert; cert-manager.
  - Batched rollout; `system.agent`; `Cleanup` deletion; recovery fencing/adoption; ClusterProfile; support bundles; label-watch drift correction; bucket doubling; ResourceQuota/WorkspaceQuota; default NetworkPolicy.
  - PlatformServiceAccount; `matrctl login` (OIDC + DPoP); direct-mode tokens; namespace import; MCP write (`mcp:write`, MRTR confirm, handles); `matr.tools.*` on by default; the extension framework and `/ext` streaming; console watch instead of polling; kubectl web terminal.
  - Console login on the auth origin (before the plugin runtime); reauth for `oidc` and `serviceaccount` credentials and the ApprovalRequest plan-digest binding; key rotation and multi-replica gateway with peering and rebalance; non-interactive traffic classes.
  - arm64; K8s 1.35 host set + kube-proxy image; `mirror export`/resume/catalog-driven `ext mirror`; version-manifest API; zot sync for a 3-CP hub; TrustRoot/Catalog `matrspace` objects.
- **1.0**: 500-cluster scale (sharded reconciles, V-R1/V-R4/V-R5 formal runs); HSM/KMS keys; SLSA, signed SBOM attestations, VEX; terminal input recording (evaluate); long-connection rebalancing across replicas.

---

## 11. Top risks for the integrated plan

1. **B-line bottleneck.** P1.1, P2.1, P2.5 and P2.7 are serial and large. Mitigation: two engineers on P1.1 and P2.5; P1.4/P1.5 (delivery) by A+B jointly since tenancy wrote half of it.
2. **F-line overload** (§8): about 75 pd on a line with one engineer. Move supply-chain items to the C line until X1 needs it.
3. **Batch-2 integration risk.** Four specs meet in the gateway request path (K4, K9–K13). The canonical signatures in §3 must be frozen at the end of Batch 0. Any later change needs an amendment to P0.0.
4. **Dependency growth.** go.mod goes from about 180 to more than 600 modules (MCP: authelia, go-sdk, kubernetes-mcp-server; SC: oras, sigstore; MC: remotedialer). R-8 license regeneration and manual review of non-permissive licenses must run at every batch checkpoint, not only at release.
5. **`/query` (P3.5) was the last spec to be written** ([`query.md`](query.md), added in P0.0). If P3.5 is not merged and green by checkpoint 3, take the G1 fallback (decision K-59, `query.md` §10) and say so in a dated decision.
6. **Second hostname for the auth origin** (MCP risk). Single-IP lab installs need hosts-file names. `install.sh` must fail clearly in that case (P4.1); the lab procedure uses `hub.example.test` / `auth.example.test`.
7. **Unverified upstream behaviour**: V-R3 (browser client-cert picker on the shared 443), `ctr import --label` pinning, zot retention on referrers, cosign interop with the Go signer. Each is gated by a named check (checkpoint 3 L4, checkpoint 1 optional lab, the `supplychain` CI job). Each fallback is pre-decided in its spec.
8. **Exit-criteria honesty.** Do not tag `v0.3.0` while criteria 1, 4 and 7 are unmet. The beta tag plus X1–X4 is the path.
