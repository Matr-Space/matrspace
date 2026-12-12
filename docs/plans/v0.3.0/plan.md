# v0.3.0 integrated implementation plan (synthesis of the five subsystem specs)

| | |
|---|---|
| Milestone | v0.3.0 = design 11.4 "阶段一" exit (preview, `v1alpha1`, no upgrade promise, 13.1 #13) |
| Baseline | `main` @ `17e93d2` (v0.3.0-alpha.1 + public-release fixes) |
| Inputs | [`multicluster.md`](multicluster.md) (MC-00…17), [`tenancy.md`](tenancy.md) (T1…13), [`longconn.md`](longconn.md) (W1…15, here "LC-W*"), [`mcp.md`](mcp.md) (W0…14, here "MCP-W*"), [`supplychain.md`](supplychain.md) (SC-W01…17); `docs/validations/decisions-2026-12-10.md` (R-1…R-8, follow-ups 1–13); design 00 §4.1, §11.3–11.6; RFC 0001–0004 (finalized 2026-12-06) |
| Size unit | person-days (pd): S = 2, M = 4, L = 8, XL = 13 (longconn spec's scale) |
| Status | Written read-only against `17e93d2`. All resolutions, gaps and spec-level choices below were recorded on 2026-12-10 as decisions K-1…K-103 in [`docs/validations/decisions-2026-12-10-v0.3.md`](../../validations/decisions-2026-12-10-v0.3.md) (P0.0); where this plan and that record differ, the record wins (e.g. toolchain go1.27.5 instead of go1.27.4, K-1; build names, K-69; `/query` details, K-59 and [`query.md`](query.md)). §12 (follow-up streams X1–X4, added 2026-12-11 and revised 2026-12-12 against `aa4572f`, with the four X specs [`lifecycle.md`](lifecycle.md), [`observability.md`](observability.md), [`components.md`](components.md), [`gpu.md`](gpu.md)) and the status notes under §6 were recorded through X0.0 as decisions XK-1…XK-46, L-1…L-29, OB-1…OB-13, X3-D1…X3-D15, GX-1…GX-15 and XD-1…XD-11 in [`docs/validations/decisions-2026-12-11-v0.3-x.md`](../../validations/decisions-2026-12-11-v0.3-x.md), which also freezes the §12.2 interfaces; precedence there: the 2026-12-10 record > that supplement > §12 > the X specs, except where the supplement explicitly amends a K entry (K-7, and item ③ of K-39: the CAPI/provider reauth rows move to v0.6 with RFC 0004 §21's `/apis` rows, so the K39 row's "CAPI/provider rows with X1" no longer holds). The supplement's own XK-47…XK-49 supersede, without editing this text: §12.1 XK37, XK39 and XK40; the P2.1 `registration.Handlers.HostPools` part and the P3.4 row of §12.2.4; the `/registration/v1/hostpools/{p}/enrollment-tokens` entry of the §12.2.3 endpoints row (name reserved for v0.6, not served in v0.3.0); and the X1-4c row of §12.3 with its two collision-check notes (now scope `cmd/matrctl/host_enroll.go` + tests, deps X1-4a and X1-13 (hook), ≈ 3 pd, so §12.6 has P2.1 +1.5, X1 ≈ 150, total ≈ 314) |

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

> **Status note, 2026-12-11** (consistency check of the X specs; schedule and evidence in §12). The table above is unchanged. These notes amend its last column for the state after Batch 6 (§12.3):
> - **1**: X1 is scheduled in lanes across Batches 1–5, with its lab gates at Checkpoints 5 and 6. Only a partial X1 draft exists (§12.0). The proof is lab Gates A–C (1 hub + 3 host VMs, ≤ 4 running) on Ubuntu 24.04, Rocky 9 and Debian 13. **Alma 9 cannot be proven** (no VM), so the best reachable status is "met on three of the four tier-1 OS" (design 7.2), which is still **unmet** by the letter of the criterion.
> - **4**: The delivery vehicle is X3 (Component bundles, Batches 1–3). The metrics half is X2 (fixed GPU queries, console GPU panel). The GPU stack is X4, which has **no spec yet**. There is no GPU host, so the only evidence possible is synthetic: dcgm-exporter 4.8/4.9 exposition in kind (X2 G1/G2) and X4's delivery mechanics. **Stays unmet.**
> - **7**: X2 over X3. Expected **met at Checkpoint 5**, by kind (kube-network-policies, all three paths including MCP) plus lab session L5-a (offline hub with Cilium 1.20.5 and two real managed members). Recorded limits: the CNI must enforce NetworkPolicy; in phase one only platform and cluster admins read metrics (OB-5, §12.1 XK17).
> - **8**: The member half comes from X1 `StageArtifacts` (pinned import of `host-images/<k8s>`). It is proven by Gate A with the hub VM powered off. Expected **met at Checkpoint 5** on the three OS that have VMs.
> - **3**: Unchanged. X2.7 adds mis-delivery rows for `/ext/-/observability/*` and `/agent/v1/metrics/write`. **9**: X pages land in Batch 6 (XD.6). **2, 5, 6**: Unchanged.
> - **Release naming** (§12.7 XD-6): `v0.3.0-beta.1` after Batch 4, as before; `v0.3.0-beta.2` after Checkpoint 6. `v0.3.0` stays untagged until there is evidence on Alma 9 and on a GPU host.

> **Status note, 2026-12-12** (second consistency check: the final X1 spec [`lifecycle.md`](lifecycle.md) and the X4 spec [`gpu.md`](gpu.md) against §2, §3, §12 and `components.md`/`observability.md`; conflicts XK25–XK46 and the full X schedule are in §12). The table above is unchanged. These notes replace the 2026-12-11 notes for criteria 1, 4 and 8:
> - **1** (X1, ≈ 151 pd incl. the new X1-19; lanes now concrete items X1-1…X1-19, §12.3). Evidence: L5-b Gates A–C (lifecycle §13.4) on Ubuntu 24.04, Rocky 9 and Debian 13, each with a hub VM `<xhub>` and three host VMs `<xh1>`…`<xh3>` on `matr-offline` (4 VMs, the `hack/lab` cap), at Checkpoint 5 and again on the RC at Checkpoint 6. What these gates **cannot** show, and is reported as such: **Alma 9** (no VM, no image: criterion 1 stays formally unmet, XD-6); the `ExternalLB` half of RFC 0004 §22.2's endpoint rotation (no load balancer, and an LB on the hub or a host fails the §8.6.1 endpoint check by design); §22.2's "另入网 1 台主机" next to a 3-CP cluster (5 VMs; Gate B scales a reclaimed host instead); and §22.2's threshold of 5 consecutive green nights per path on each of the three OS, which needs ≥ 15 nights at one OS per night after X1-17 exists (Batch 5). Best reachable status at Checkpoint 6: "met on three of the four tier-1 OS, `KubeVIPARP` only, N nights", still **unmet** by the letter.
> - **4** (X4 spec now exists, ≈ 46 pd; X2 metrics; X3 vehicle). Evidence possible here: S0–S3 of gpu §10 (the real stack on GPU-less kind and lab clusters; the detection chain with the PCI device simulated through NFD's local source; the real Ubuntu precompiled and Rocky repo-built driver containers on the lab kernels up to module load; `matr-gpusim` feeding X2 and the console). **Real-hardware acceptance cannot run in this lab** (no GPU host): the procedure, thresholds and the `hami` → `nvidia-device-plugin` fallback rule are pre-registered (gpu §13, GX-13). Criterion 4 stays **unmet** until the owner's acceptance report exists. Per RFC 0004 §19 the Rocky driver repo and the GPU node preflight are C-line deliverables (XK43); self-built GPU hosts get the `GPU` preflight tier through X1-19.
> - **8** (members): X1 `StageArtifacts` imports `host-images/<k8s>` pinned, under canonical tag names **and** digest names (L-26), with no containerd mirror for system images (L-4). Proof: Gate A9 with the hub VM powered off (delete all `kube-system`/`matr-system` Pods, stop static-Pod containers, reboot each host, then a forced image-GC window), zero `PullImage` in containerd/kubelet journals, on the three OS. Open risk with a pre-decided test: whether containerd 2.3.8's CRI resolves `matr-agent@sha256:…` against an image imported by tag only (kind K0 at Checkpoint 2; the double naming is implemented regardless). The etcd tuple moves to `3.6.17-0` (RFC 0004 §8.2 A) through P3.8 so the hub and members match (XK33). Component images (X3/X4) are outside criterion 8 (X3 R5). Expected **met on three OS at Checkpoint 5**; Alma 9 not provable. The hub half is unchanged (P1.8, P4.2, Checkpoint 4).
> - **7**: unchanged from the 2026-12-11 note, except that L5-a now runs with 4 VMs and also carries X4's lab rows (§12.4).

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

---

## 12. Follow-up streams X1–X4: work items and batch placement

Added 2026-12-11; revised 2026-12-12 by a second consistency check after the final X1 spec ([`lifecycle.md`](lifecycle.md)) and the X4 spec ([`gpu.md`](gpu.md)) were written. This section is the result of checking the follow-up specs against §2 and §3, against `components.md` and `observability.md`, and against each other. Like the rest of this plan it is read-only: every name is a proposal and is recorded through X0.0. Precedence: the decision record `decisions-2026-12-10-v0.3.md` (K-1…K-103) > this section > the X specs. Where an X spec and this section differ, this section records the resolution and wins.

### 12.0 Inputs and their state

| Stream | Spec | State on 2026-12-12 | Size claimed | How this section uses it |
|---|---|---|---|---|
| X1 C-line lifecycle | [`lifecycle.md`](lifecycle.md) (final; supersedes an earlier partial draft that is not in the repository) | complete: decisions L-1…L-29, items X1-1…X1-18 with files, unit/envtest/kind tests, lab Gates A–C | 150 pd (142 must; 138 after the first cut) | Items kept in their batches, amended by XK25–XK33 and XK37–XK46; X1-19 added (XK27). The 2026-12-11 "lanes" are replaced by items |
| X2 observability-min | [`observability.md`](observability.md) | complete (X2.0–X2.13) | ≈50 pd | Items kept as amended on 2026-12-11 (≈45 pd) |
| X3 Component bundles | [`components.md`](components.md) | complete (X3-W0–W10) | ≈43 pd | Items kept, plus X3-W11, X3-W12 (2026-12-11) and the X4 requests AM-1…AM-3 (XK30, XK35, XK36), XK29, XK34 |
| X4 GPU | [`gpu.md`](gpu.md) (X4.0 is done) | complete: decisions GX-1…GX-15, items X4.1–X4.9, simulation levels S0–S3, pre-registered owner acceptance | ≈46 pd + ≈3 pd of requests | Items kept, amended by XK26, XK27, XK30–XK32, XK35, XK36, XK42, XK43; §12.2.6 now points at the spec |

Baseline facts on 2026-12-12 (checked against the repository):
- `main` is `aa4572f`. Merged: P0.0 (the K-1…K-103 decision record), P0.5a (including `EnrollmentSubject{Kind: Agent|Host; ClusterID; HostID}` with its CEL rule), and P0.2 (seams). P0.2 merged **without** `wire_observability.go` and `wire_host.go`, so X0.1 is now required, not a fallback. P0.2's route table already mounts `/host/v1/` → `Handlers.Machine` and `/ext/-/observability/` → `Handlers.Observability`, and `/registration/v1/` → `Handlers.Registration`.
- Still in flight: P0.1b (`internal/timescale`, the `mk/*.mk` pattern), P0.3 (owns `.golangci.yml` in Batch 0), P0.4, P0.5b, P0.6, P0.7, P0.8.
- Repository facts used below:
  - `.golangci.yml` has depguard rule `kernel`: files `**/internal/**` must not import `matrspace.com/matrspace/providers` ("内核不引用系统扩展", design 3.2, RFC 0004 §17.7).
  - The only caller of `internal/hostops` is `cmd/matr-hostagent/main.go`. `hostops.Status` is `Pass|Warn|Fail|Info|Unsupported`.
  - `cmd/matrctl/host.go` is a P0.2 placeholder group with `ssh-credential` and `enroll-command`.
  - `internal/controllers/all/all.go` holds one blank import per controller package.
- Lab (`hack/lab/README.md`):
  - Existing VMs: `ubuntu2404-1`, `rocky9-1` and `debian13-1` on NAT, and `ubuntu2404-off1` offline. All are 2 vCPU / 4096 MiB / 40 GiB.
  - `lab.sh create <name> <os> --net offline [--cpus] [--memory] [--disk]` makes more VMs from the pinned base images. At most 4 run at once (`MATR_LAB_MAX_RUNNING`).
  - Server: 16 vCPU; the memory convention is 30 GB (about 61 GiB physical); about 450 GB is free on `/`.
  - `matr-offline` is 10.70.2.0/24, with no gateway and no DNS.
  - Every other VM below is a placeholder: `<xhub>` and `<xh1>`…`<xh3>` per OS (L5-b), `<m-ubuntu>`, `<m-rocky>` and `<m-debian>` (the L5-a members). Each is created, and named, with `lab.sh create` the first time it is used. Nothing else is assumed about the lab.

X decisions go into the supplement X0.0. Requests to Batch-0 items that are still in flight are worded "if not merged yet; otherwise the fallback applies".

### 12.1 Conflicts and resolutions

The rules are those of §1: finalized RFC text wins. Where the RFC is silent, the more least-privilege or more uniform option wins. Every resolution is recorded as a decision (DR) in X0.0.

| # | Conflict | Where | Resolution (basis) |
|---|---|---|---|
| XK1 | **Image registry value.** X2's charts use `global.imageRegistry` = `<host>/<prefix>` and append `/images/…`. X3 injects `matrspace.imageRegistry` = `<host>/<prefix>/images` and `matrspace.imagePullSecrets` (contract rules 3, 5). X1's generator templates images "to `<hub registry>/matrspace/images/…@sha256`" | X2 §5, §7; X3 §5.4, §6.5; X1 §0 #2 | **`matrspace.imageRegistry` and `matrspace.imagePullSecrets`.** RFC 0003 §3.6 names this key, and §12.3 #4 requires the phase-2 rewrite form. Every extension chart (X1, X2, X4) renders `{{ .Values.matrspace.imageRegistry }}/<canonical host>/<path>@<digest>`. The value `""` gives the canonical name, for dev installs only. The kernel chart keeps its own `global.imageRegistry` (SC §13 step 10), because it is not an extension chart |
| XK2 | **How a built-in is registered.** X2 §7 adds the Go file `internal/delivery/builtin/observability.go`. X3-D1 makes the list signed release data and rejects a Go table | X2.6; X3-D1 | **X3-D1.** X2.6 becomes rows in `hack/release/components.yaml`; there is no Go file |
| XK3 | **One extension with two sides.** `observability` has a hub-side release (`observability`, the backend) and a member-side release (`observability-cluster`, vmagent), as RFC 0003 §5.12 provides. An X3 row carries one `side`, and row names must be unique | X2 §7, OB-7; X3 §5.2 | The row key becomes **(name, side)**. A `Bundle` exists only for materialized rows (§12.2.2): at most one per name, and its name is the extension name. X3-W4 validation is amended |
| XK4 | **Three hub-side install mechanisms for one stage-1 contract.** X1 L-3 runs the Helm CLI from `matrctl hub lifecycle install`. X2 §9 runs `helm upgrade --install` from `lib/observability.sh`. X3 runs the Helm 4 SDK in the hubagent, off by default | X1 L-3; X2 §9; X3 §8 | **One engine.** RFC 0004 §17.2 step 7 and RFC 0003 §12.3 #1 both say "用 Helm 4 SDK", and X3-D7 fixes the field managers.<br>• X3's Helm code moves to `internal/delivery/helmx` (§12.2.1). It serves the agent, the hubagent and a new hidden `matrctl hub extension install` (X3-W11).<br>• Manifest rows gain `bootstrap: true`, meaning "installed on the hub at install time by that command".<br>• X1 gets no command of its own: its L-2 webhook-certificate hook registers through `bootstrap.Register` (XK28, 2026-12-12; this replaces the 2026-12-11 "`hub lifecycle install` wrapper").<br>• No extension install path uses the Helm CLI. The kernel chart keeps SC §13 step 10 |
| XK5 | **The hub's own collector.** X2 §7 targets every cluster including the Hub. X3-D8 keeps the hub installer off by default, so a Hub BD would wait in `Held/InstallerUnavailable` | X2 §7; X3-D8, R6 | **Keep X3-D8** (least privilege; K31 "no cluster-admin on the hub").<br>• The cluster-side `observability` row is `bootstrap: true`, so the hub gets `observability-cluster` in `matr-ext-observability-cluster` at install. The row's targets are `{members: true, hub: false}`.<br>• If an admin turns on `delivery.hubInstaller.enabled` and `includeHub`, the hubagent upgrades the same release in place. Release identity (RFC 0003 §5.12) and field manager (X3-D7) are unchanged.<br>• X4 rows follow the same rule: the GPU stack goes on the hub cluster only with the hub installer on, which is documented |
| XK6 | **Generated passwords.** X2's charts use `lookup` + `randAlphaNum` to keep generated passwords across upgrades. X3 contract rule 9 forbids depending on `lookup`, and X3-D14 forbids per-chart exceptions | X2 §5.1, §5.2; X3 §5.4 | **No `lookup` in any platform extension chart.**<br>• `observability-cluster`: the vmagent `-httpAuth` password is random per render. No client uses it, and vmagent re-reads `file://` passwords (X2 §1).<br>• `observability`: X2's bootstrap pre-hook creates `observability-backend-auth` and `observability-admin-keys` if they are absent (§12.2.1 `bootstrap.Register`). The chart refers to them through `auth.existingSecret`. The dev make target creates them with `kubectl` first |
| XK7 | **Image roles.** X2 tags both images `hub-extension:observability`. X3 adds `component:<name>`. SC §4.3 allows only {`hub-system`, `member-system`, `hub-extension:<name>`} | X2 §9; X3 §5.3; SC §4.3 | X3-W4 extends the role set with `component:<name>`: images that a materialized row references, pulled from each cluster's registry.<br>• VictoriaMetrics: `hub-extension:observability`.<br>• vmagent: `component:observability` plus `hub-extension:observability`, because it also runs on the hub through bootstrap.<br>• `cluster-lifecycle` images keep the roles in SC §4.3 |
| XK8 | **Which charts get packaged.** X2 asks for a new `hack/release/charts.list`; X3's release tool packages each row's `chartDir` from `components.yaml` | X2 §9, §11; X3-W9 | **`components.yaml` is the only list.** Each distinct `chartDir` is packaged once, and `charts.list` is not created. X1's generated `charts/cluster-lifecycle` is a row with `bootstrap: true`, `side: hub` |
| XK9 | **Pull-secret name.** X2 copies `matr-registry-reader` into its namespaces; X3 uses `matr-registry-pull` | X2 §9; X3 §4.4 | **`matr-registry-pull`** in every extension namespace, injected through `matrspace.imagePullSecrets`. On members it is built from `matr-registry`. Bootstrap and hubagent installs copy it from `matr-platform/matr-registry-reader` |
| XK10 | **Who creates the release namespace**: X2's glue (`lib/observability.sh` step 1) or the engine (X3 §7.3 step 7) | X2 §9; X3 §7.3 | **Always the engine**: server-side apply with field manager `matr-extension`, PSA from the row's `podSecurity`, label `extension.matrspace.com/name`. The glue only prepares the host |
| XK11 | **`delivery.matrspace.com/owner` vs hub guard 13.11.** `matr-guard-managed-objects` is static on the hub (K27). Bootstrap installs run as the hub admin, whom 13.11 does not exempt. X3's post-renderer would put the owner label on chart RBAC objects, and 13.11 would then deny them | X3 §7.5 step 4; tenancy 13.11 | The post-renderer adds `delivery.matrspace.com/owner=component.<b>` only for BD-driven applies, which run as the exempt `matr-installer`. Bootstrap installs carry `extension.matrspace.com/name` only. X3-W11's envtest loads the hub VAPs and checks that 13.11 admits a namespace CREATE carrying PSA labels and compares labels only on UPDATE |
| XK12 | **Gateway seams.** X2 needs `wire_observability.go` and X1 needs `wire_host.go`; P0.2's in-flight `wiringList()` has neither | X2 §11; X1 §3.2 | P0.2 merged without them (2026-12-12), so **X0.1 (Batch 1) is required**. It adds the two stubs, their two `wiringList()` entries placed **before** `machineWiring()`, and two `hubDeps` fields (`hostPlane`, `metricsWrite http.Handler`). P2.1's `wire_machine.go` passes these fields to `machine.Options.{Host, MetricsWrite}` (XK13, XK37). No item owns `hub.go` after Batch 0 |
| XK13 | **Machine-plane hooks requested twice.** X2 wants `machine.Options.MetricsWrite` and `machine.ClusterFrom(r)`. X1 wants an exported `machine.Authenticator{Kind…}`, `ConnTracker.CloseIdentity` and `/host/v1` handlers | X2 §11; X1 §3.2 | **One P2.1 amendment** (§12.2.4):<br>• `machine.IdentityFrom(ctx) (Identity, bool)` with `Kind ∈ {agent, host}` (MC-06 `Identity`);<br>• `Options.MetricsWrite http.Handler` at `POST /agent/v1/metrics/write`: agent kind only, nil → 404, 4 MiB body limit on that path;<br>• `Options.Host http.Handler` for `/host/v1/*`;<br>• one `Authenticator` per kind;<br>• `ConnTracker.CloseIdentity(kind, id)`.<br>X2's `ClusterFrom` becomes an adapter in `wire_observability.go` |
| XK14 | **Cluster resolution type.** X2 uses `gateway.ResolvedCluster` from `constraints.go`; §3.3 uses `clusterctx.Resolved` from P2.8's `WithClusterResolution` | X2 §4.5 | `clusterctx.Resolved`, adapted in `wire_observability.go` |
| XK15 | **Agent extension points.** X2.8 asks for an "extra runnables" hook in the manager and an "extra objects" hook in the install renderer; X3 asks for `registerPart`; P3.5 adds `query_rbac.go`. X3-W7, X2.8 and P3.5 would all edit the same agent files | X2 §11; X3 §9.1; P3.5 | **P2.5 amendment**: `install.RegisterPart(name, func(Params) ([]*unstructured.Unstructured, error))` and `agent.RegisterRunnable(name, func(Deps) (manager.Runnable, error))`, both called from `init()` in new files. `Deps` exposes the local client, the hub mTLS `*http.Client`, the hub base URL and identity readiness. Files that still need edits get one owner per batch (§12.2.5) |
| XK16 | **depguard.** K7 lets the agent import only `internal/requestinfo` and `internal/proxyhdr` among the gateway-side packages. X2 needs `internal/observability/relay`; X3 needs the supply-chain and delivery libraries | K7; X2 §4; X3 §7 | K7 becomes an allowlist: the agent may import `internal/{requestinfo,proxyhdr,observability/relay}`, `internal/delivery/{content,helmx,componentname}` and `internal/supplychain/{oci,sigverify,trust}`. X2.1, which owns `.golangci.yml` in Batch 1, adds the rows |
| XK17 | **Who may read metrics.** Tenancy's catalog gives `cluster-view` (platform-viewer, cluster viewer) `observability…/metrics get`; X2 OB-5 limits phase one to platform admins and cluster admins | tenancy §5; X2 OB-5 | **OB-5**: design 4.1 and RFC 0001 §11.3 say "阶段一只对平台管理员与集群管理员开放". P0.6 takes the catalog edit if it has not merged; otherwise X2.5 edits `internal/rbac/builtin/catalog.yaml` in Batch 3 and regenerates the P1.3 goldens (§2.7). Release note: viewers lose metrics |
| XK18 | **Names missing from §3.5.** X3 says `matr-system/matr-installer` and BD `component.<b>` are in §3.5; they are not, and neither are any X1 or X2 names | X3 §3; X1; X2 | Added in §12.2.3 |
| XK19 | **Shared row files.** Several X items edit `hack/release/{images.lock,upstream.sha256,components.yaml,versions.env}` in the same batch | X1-10, X2.11, X3-W9, X4 | New merge rule in §12.2.5: append-only rows, with digests re-resolved by `fetch-upstream.sh --update` |
| XK20 | **Batch-3 content controller.** P3.2 "replaces P2.7's stub source" while X3-W6 edits `clustercontent_controller.go` and `setup.go` | P3.2; X3-W6 | P3.2 replaces the stub **inside `internal/mcpceiling`** and does not edit `internal/controllers/delivery/**`, which X3-W6 owns in Batch 3 |
| XK21 | **SelfBuilt members pulling component images.** X3 injects the hub registry for SelfBuilt clusters and needs P3.3's agent push to pass registry and trust parameters. X1 L-4 gives members no containerd mirror | X3 §1.1, §6.5; X1 L-4 | L-4 stands for system images. In addition:<br>• X1's `ApplyNodeConfig` writes a **registry host entry** (not a mirror): `/etc/containerd/certs.d/<hub registry>/hosts.toml` with the platform root as `ca`, in the SC §12.3 format.<br>• P3.3's `selfbuilt.go` passes `install.Params.{Registry,Trust}`: hub registry, platform root, reader credentials, and the signers from the verified manifest.<br>• Both edits are X1-16 in Batch 5, when nobody owns `selfbuilt.go` |
| XK22 | **GPU test namespace.** X2's GPU test puts the synthetic exporter in `matr-ext-gpu-cluster` on member-1. RFC 0003 §5.12 uses the `-cluster` namespace only on the hub | X2 §10.3 G1 | Members use `matr-ext-<X4 name>`. The test takes the namespace from X4's row; any `matr-*` namespace is scraped (OB-8) |
| XK23 | **Row limit.** X3-D15 allows at most 8 rows per release, but bootstrap-only rows create no BD and no values Secret | X3-D15 | The limit counts materialized rows only |
| XK24 | **Decision files.** X2.0 → `decisions-<date>-observability.md`; X3-W0 → `decisions-<date>-x3.md`; X1 → "through P0.0", which is already committed | X2.0; X3-W0; X1 §2 | **One supplement**, `docs/validations/decisions-<date>-v0.3-x.md` (X0.0). It covers X1 L-1…L-29, X2 OB-1…OB-13, X3-D1…D15, X4 GX-1…GX-15, XK1–XK46 and §12.7 |

**Second check (2026-12-12): the final X1 spec and the X4 spec.** Same rules. "lc" = `lifecycle.md`, "gpu" = `gpu.md`, "comp" = `components.md`, "obs" = `observability.md`.

| # | Conflict | Where | Resolution (basis) |
|---|---|---|---|
| XK25 | **Kernel packages importing the extension's Go types.** lc §9.10 has `internal/hostagent/**` import `providers/host/api/v1alpha1`. lc §7.2–§7.3 has `hostregistration` and `hostplane` index `Host.spec.hostID`, `spec.identity.*` and read `HostPool` approval. The repo's depguard rule `kernel` forbids `**/internal/**` → `providers` | lc §7.2, §7.3, §9.10; `.golangci.yml`; design 3.2; RFC 0004 §17.7 | The rule stands: the hub kernel must build and run without the extension (RFC 0002 §11.6: without it `/host/*` is 404 and host Enrollments are not processed).<br>• Hub-kernel packages `internal/controllers/{hostregistration,lifecycle}` and `internal/gateway/hostplane` read `Host`, `HostPool` and CAPI `Cluster` as `unstructured.Unstructured`, the way P3.3 already reads `HostCluster` (MC-14). GVKs and field paths live in one kernel file, `internal/registration/hostref/hostref.go` (X1-4a). Field indexes on `spec.hostID`, `spec.identity.machineID`, `spec.identity.productUUID` and each MAC are registered on unstructured `Host`.<br>• The host agent is a host-side artifact, not part of the extension (RFC 0004 §17.7 "不含…主机 agent"), and it is the only client of `HostTask` (RFC 0004 §5.5). It gets one depguard exception: `**/internal/hostagent/**` may import `matrspace.com/matrspace/providers/host/api/...` and nothing else under `providers`.<br>• `internal/hostops/**` (including `gpucheck`) stays free of `providers`. `cmd/**` is not covered by the rule, so `matrctl host …` and `bootstrap_lifecycle.go` may import `providers/host/**`.<br>• Rows go in through P0.3 if it has not merged; otherwise X2.1 adds them in Batch 1 together with the XK16 rows |
| XK26 | **Two preflight contracts.** lc §9.4 defines `preflight.Check{ID(); Profiles(); Run(ctx, *Env) Result}` with `Pass\|Warn\|Reject\|Fixable\|Skipped\|Error`, and X1-2 refactors the existing `hostops.Check{Name(); Run}` / `Pass\|Warn\|Fail\|Info\|Unsupported` in Batch 1. gpu §7.1 (X4.3, Batch 2) codes against the old interface | lc §9.4, X1-2; gpu §7.1, §7.2; RFC 0004 §6.1 (dispositions 拒绝/告警/可修复, tiers `Install`, `Upgrade`, `GPU`, `ControlPlane`, `Hub`) | **X1's contract**, because it uses the RFC's vocabulary.<br>• `gpucheck` implements `preflight.Check` with IDs `G-01`…`G-06` and profile `GPU`. gpu's `Fail` maps to `Reject`. `Info` maps to `Pass` with a reason, and "not applicable" maps to `Skipped`.<br>• `matrctl gpu preflight -o json` prints `[]preflight.Result` and exits with 2 on any `Reject`.<br>• X1-2 defines the constants `ProfileGPU` and `ProfileHub`. X1-1's `PreflightProfile` enum includes `GPU`.<br>• X4.3 depends on X1-2 |
| XK27 | **GPU tier on self-built hosts** (gpu AM-8). RFC 0004 §6.1 has tier `GPU`. §19 says "阶段一 C 线交付…GPU 节点预检，检查项清单由 E 线提供". §8.1 requires a containerd config that enables the drop-in directory for the GPU container toolkit. lc has none of the three | gpu §7.3, §15 AM-8; lc §9.7.3, §9.7.6 | Taken; required by RFC text.<br>(a) X1-3b's `/etc/containerd/config.toml` carries `imports = ["/etc/containerd/conf.d/*.toml"]` (RFC 0004 §8.1; 0 pd). Neither `Reset` nor `ApplyNodeConfig` removes `/etc/containerd/conf.d/*` or `/etc/kubernetes/node-feature-discovery/features.d/*`; they are not on the §11.2 whitelist anyway.<br>(b) New item **X1-19** (Batch 3, 1 pd). The GPU declaration is the Host label `hosts.matrspace.com/gpu: "true"`, so X1-1's API is not reopened. The provider adds tier `GPU` to the `Preflight` ops of labelled hosts. The host agent runs `gpucheck` under that tier, and G-03's artifact lookup uses the `StageArtifacts` manifest and registry client. Results merge into `Host.status.preflight` |
| XK28 | **`hub lifecycle install` wrapper and `cluster prepare-selfbuilt`.** Plan XK4, the 2026-12-11 lane C (`cmd/matrctl/{cluster_selfbuilt,hub_lifecycle}.go`) and XI.5 ("X1 step 10b") assume a wrapper. lc L-3 and AM-2 drop it | lc L-3, §3.3 AM-2, §7.6 | **lc.** There is one engine and one command (§12.2.1): `matrctl hub extension install` installs every `bootstrap: true` row, `cluster-lifecycle` included, and X1's hook registers from `init()` (§12.2.5).<br>• X1's commands are `matrctl host …`. X1-13 owns `cmd/matrctl/host.go`, the P0.2 placeholder, from Batch 3, plus new `host_*.go` and `bootstrap_lifecycle.go` (the blank import of `providers/host/bootstrap`).<br>• `cmd/matrctl/cluster.go` stays with X3-W7.<br>• XI.5 runs a single `hub extension install` |
| XK29 | **Bootstrap hook order.** §12.2.1 step 3 runs "hook, EnsureNamespace, ApplyCRDs, InstallOrUpgrade". X1's hook writes webhook-certificate Secrets into the release namespace and edits CRD `caBundle`s. X2's hook (XK6) writes Secrets into `matr-ext-observability`. Both need the namespace first | lc §3.2 (X3-W11 row), §8.2; obs XK6 | Order: **`EnsureNamespace` → hook → `ApplyCRDs` → `InstallOrUpgrade`.**<br>• The hook gets the admin `client.Client`, which can read `matr-pki-server` and `matr-pki`.<br>• `in.CRDs` and `in.Values` are mutable.<br>• X1's own `EnsureNamespace` fallback call is dropped.<br>• X3-W11's envtest asserts the order |
| XK30 | **Row fields: `roles`, digest filling, runtime and own images.** lc §11.1's row carries `roles: [hub-extension:cluster-lifecycle]` and fills chart `images.*.digest` "from images.lock" inside `hack/tools/release/**`. comp §5.3 pins digests through `images[]{ref, valuesPath}` and derives `component:<name>`. SC §4.3 keeps roles in images.lock column 5. gpu AM-3 asks for entries without `valuesPath`, own-image refs and a per-image `package` | lc §8.1, §11.1; comp §5.3; SC §4.3; gpu §4.3, AM-3 | **images.lock column 5 is the only place roles are declared** (SC §4.3), so rows carry no `roles`.<br>X3-W9's release tool:<br>(a) fills digests only through `images[].valuesPath`;<br>(b) accepts runtime entries without `valuesPath`, refs to own images listed in `hack/release/images.own` (XK31), and a per-image `package` such as `gpu:rocky9` (AM-3, +0.5 pd);<br>(c) **checks** that every image a row references carries the role the row implies, and fails the build if one is missing. `side: hub` implies `hub-extension:<name>`; a materialized row implies `component:<name>`; `side: cluster` with `bootstrap` implies both (XK7).<br>X1's row lists four images: the three CAPI controllers and `matr-host-provider`, each with `valuesPath: images.<key>.digest` |
| XK31 | **Own images and per-variant packages.** X1 adds `matr-host-provider` (lc §4.1). X4 adds `gpu-driver-repo-rocky9`, plus `matr-gpusim` for dev only. P2.11's tool builds a fixed list. gpu AM-4 asks for an append-only `images.own`, for images.lock column 4 as `<category>[:<variant>]`, for one package per (category, variant), and for `licenses/nvidia/` | lc §4.1, §11.1; gpu §6.1, §15 AM-4, AM-5 | **AM-4 is taken by P2.11** (Batch 2, +1 pd).<br>• X1-10 appends `matr-host-provider` to `images.own`: same `hack/images/Dockerfile`, `BINARY=matr-host-provider`, role `hub-extension:cluster-lifecycle`.<br>• X4.7 appends `gpu-driver-repo-rocky9`, because its context, the repo tree, is built by X4.7's `prebuild.d` script.<br>• `matr-gpusim` is built only by `mk/gpu.mk` dev targets, and `hack/verify-binaries` lists it as dev-only (AM-5).<br>Fallback: X1-10, the sole Batch-4 owner of `hack/tools/release/**`, implements (a)–(d) for both streams in Batch 4, so the three `gpu*` packages still exist at Checkpoint 4. gpu's "X4.7 in Batch 5" fallback is dropped |
| XK32 | **Pre-packaging generators and `build.sh`.** X1-10 must run `make lifecycle-chart`, because the generated chart parts are git-ignored. X4.7 must run `build-driver-repos.sh`. Both are in Batch 4, where `build.sh` is unowned, which makes two editors | lc §8.1, §11.1; gpu §6.2, X4.7 | **P3.8 (Batch 3, +0.25 pd)** adds a loop over `hack/release/prebuild.d/*.sh` that runs before `matr-release assemble`, in lexical order. Each script is idempotent and writes only under its own stream's paths.<br>• X1-10 adds `prebuild.d/20-lifecycle-chart.sh`.<br>• X4.7 adds `prebuild.d/30-gpu-driver-repos.sh`.<br>Fallback: X4.7 is the sole Batch-4 editor of `build.sh` and adds the loop; X1-10 then depends on it |
| XK33 | **The etcd value in the tuple.** lc L-6 changes `ETCD_IMAGE_TAG` from `3.6.8-0` to `3.6.17-0` for members and the hub (RFC 0004 §8.2 A: the 1.36 tuple pins a 3.6.x patch ≥ 3.6.11). §12.2.5 allows only appends, and no Batch-4 X item may change the `beta.1` hub | lc L-6, §11.1, §3.2 (P3.8 row) | **P3.8 makes the value change and the images.lock row swap** (Batch 3, +0.25 pd). P4.1's kubeadm config sets `etcd.local.imageTag` from the tuple (+0.25 pd). `beta.1`'s hub then already meets §8.2 A, and the `host-images` pack carries the same etcd. Fallback: the change lands with XI.5 in Batch 5, never in Batch 4. No member is built in the lab before Batch 5 |
| XK34 | **Dev-row gate vs K-69 naming.** comp §5.2 accepts `e2e-*` rows only when the version's prerelease starts with `dev.` or `e2e.`, and comp §13.4 builds `v0.3.0-dev.N`. K-69 forbids such names, because they sort above `v0.3.0-beta.1` and then trip the K-103 anti-downgrade check. It prescribes `v0.3.0-alpha.1.<n>`, `v0.3.0-beta.<k>.<n>` and `v0.3.0-rc.<k>.<n>`. gpu S3 and the X lab runs need dev rows in builds named that way | comp §5.2, §13.4; K-69, K-103 | **The gate keys on a signed manifest field, not on the version.**<br>• `Manifest.DevBuild bool` (`devBuild`) is written only by `make release-dev`.<br>• `Validate` rejects `e2e-*` rows unless `devBuild` is set.<br>• `LoadVerified` rejects a `devBuild` manifest unless the verifying roots are dev roots (build tag `matrdevroots` or `MATR_DEV_TRUST_ROOTS`, SC §3.3), so production binaries never accept one.<br>• Every dev and lab build is named per K-69.<br>X3-W4 implements the check and X3-W9 writes the field (0 pd) |
| XK35 | **Opt-in targeting of a privileged row** (gpu AM-2). comp §5.1 has `BuiltinTargets{members, hub}`, and the override's default `clusterSelector` is `{}`, which selects every member | gpu GX-3, AM-2; comp §5.1, §6.2 | **Taken** (least privilege): `BuiltinTargets.MemberSelector *metav1.LabelSelector`. The override default becomes `row.memberSelector ?? {}` (X3-W4, X3-W5; +0.5 pd). The `gpu` row selects `gpu.matrspace.com/enabled: "true"` |
| XK36 | **Platform values for subcharts** (gpu AM-1). Subcharts cannot read the parent's top-level `matrspace` | gpu §5.2–§5.4, AM-1; plan §12.2.1 | **Taken.** `helmx.PlatformValues` also emits the same block as `global.matrspace` (X3-W3, +0.25 pd). Row values, `Bundle.spec.helm.values` CEL and `hub extension install --set` reject both `matrspace` and `global.matrspace`. Wrapper templates keep using `.Values.matrspace.*` (XK1). RFC 0003 §3.6 gets a dated note (XD.6) |
| XK37 | **Host-pool token route.** lc asks P2.1 for `registration.Handlers.HostPools http.Handler` on top of XK13 | lc §3.2 (P2.1 row), §7.3 | Added to the P2.1 amendment (+0.25 pd). Fallback: X1-4c adds a new file, `internal/gateway/registration/hostpools.go`, in Batch 3, when the package is unowned |
| XK38 | **P1.1 details for hosts.** Role `matr:controller-manager:pki` must keep `matr-ca-host` in its `resourceNames`. P1.1's Enrollment-`decision` VAP (console channel + reauth) must match only `matr-cluster-*`, because host Enrollments in `matr-hosts` are governed by X1's H5 | lc §3.2 (P1.1 row), §10.4 H5 | Added to the P1.1 amendment. Fallback: X1-12 edits `charts/matrspace/templates/{multicluster-rbac,admission-multicluster}.yaml` in Batch 3. Neither file has a Batch-3 owner |
| XK39 | **Reauth on host enrollment tokens.** lc §7.3 applies `admission.requireReauth` (K-39) to `POST /registration/v1/hostpools/{p}/enrollment-tokens`, but P3.4's list of covered operations does not name it | lc §7.3; K-39 | P3.4 adds `hostpools/enrollmenttokens create` to its covered list (0 pd, same batch). X1-4c calls P3.4's exported gateway check. If P3.4 slips, K-39's fallback applies here as well |
| XK40 | **`hostAgentSHA256` before XI.5.** X1-4c's token response (Batch 3) reads `matr-release.hostAgentSHA256`, which XI.5 adds in Batch 5 | lc §7.3, §11.3 item 7 | If the key is absent, the endpoint omits `hostAgentDigest` and `matrctl host enroll-command` refuses with a message naming the missing key. No digest is ever guessed. Kind tests seed the key |
| XK41 | **Nightly jobs.** X1 (`test/lifecycle/kind`), X2, X3 and X4 (`test/gpu/e2e`) each need the kind nightly. P4.3 owns `ci.yaml`, `Makefile` and `hack/lab/*` in Batch 4 | lc §13.3, §13.4.5; gpu §12.3; plan §12.2.4 (P4.3 row) | P4.3 amendment: the nightly job runs `make test-e2e-components test-e2e-observability test-lifecycle-kind test-gpu-e2e`. Each target is defined in its stream's `mk/*.mk`. Fallback: X1-17 adds `.github/workflows/x-nightly.yaml` for all four in Batch 5. The lab nightly (X1-17) runs from the lab server's cron, one OS per night, never while kind runs |
| XK42 | **Lab capacity for X4.** gpu §12.4 wants 4 VMs: hub, Ubuntu, Rocky and Debian members. The 2026-12-11 L5-a used 3 VMs, with the hub on `ubuntu2404-off1`, which has 40 GiB. Nobody has measured the `gpu*` package sizes | gpu §12.4; lab README | **One combined L5-a session with 4 VMs** (§12.4). The hub is L5-b's Ubuntu `<xhub>` (4 vCPU / 8 GiB / `--disk 128`, restored to `clean` between sessions). The members are three new VMs, `<m-ubuntu>`, `<m-rocky>` and `<m-debian>`, created with `--net offline`. qcow2 grows on demand; the measured sizes go into the report |
| XK43 | **Which line owns the GPU host work.** RFC 0004 §19 and design 11.3 say the C line delivers the Rocky driver repo and the GPU node preflight, with the E line supplying the check list. gpu assigns X4.3 and X4.7 to the E line | RFC 0004 §19; design 11.3; gpu §16 | Accountability follows the RFC: the C-line lead reviews and accepts X4.3, X4.7 and X1-19, and §8's line accounting moves their ≈ 10 pd to C. The staffing stays with the E line, to protect X1's critical path. This is a non-technical decision (DR) |
| XK44 | **Batch-1 compile break.** X1-2 refactors `hostops.Preflight`/`ProbeSystem`. Their only caller, `cmd/matr-hostagent/main.go`, belongs to X1-3b in Batch 2 | lc X1-2, X1-3b; repo | X1-2 also owns a minimal adapter edit of `cmd/matr-hostagent/main.go` in Batch 1. X1-3b rewrites the file in Batch 2 |
| XK45 | **Registration files edited by several items in one batch.** `internal/controllers/all/all.go` gets new lines from P2.6 (`rbac`), P2.7 (`hubagent`) and X1-4a in Batch 2, and from X1-11 in Batch 3. `cmd/matrctl/host.go` is needed by X1-13 and X1-4c in Batch 3 | lc §3.3 AM-4; plan P2.6, P2.7 | `all.go` is append-only: one import line per new package, and conflicts are resolved by keeping both lines (§12.2.5). For `host.go`, X1-13 first lands a sub-command hook `addHostCommand(func() *cobra.Command)`, and X1-4c's `host_enroll.go` registers through it from `init()`. This is an intra-stream order |
| XK46 | **Hub URL for the SSH bootstrapper.** lc §8.7 step 6 runs `matr-hostagent install --hub-url <externalURL>`, but no source for that URL is defined. The extension's values carry only `provider.hubAddresses`, and `matr-release` (SC §12.5) has no URL key | lc §8.1, §8.7; K-44 | The chart value `provider.hubURL` is set by XI.5's `--set cluster-lifecycle.provider.hubURL=<install --external-url>`, which is the same value as the kernel's `apiserver.externalURL` (K-44). The `matr-host-ssh-bootstrap` Deployment gets the flag `--hub-url`. An empty value means the provider refuses SSH enrollment with condition `HubURLUnset`; it never guesses. X1-8 adds the value and X1-9 the flag (0 pd) |

### 12.2 Contract amendments

#### 12.2.1 One stage-1 release engine (X3-W3, X3-W11)

```go
// internal/delivery/helmx: moved out of internal/agent/component. Imported by internal/agent/component,
// internal/controllers/hubagent and internal/delivery/bootstrap. Helm SDK v4.3.3; kube.ManagedFieldsManager = "matr-helm" (X3-D7).
type Release struct{ Extension, Name, Namespace, PodSecurity string } // names from componentname.Release (RFC 0003 §5.12)
type Options struct {
    Config        func(ctx context.Context) (*rest.Config, error) // matr-installer (agent, hubagent) or the hub admin kubeconfig (bootstrap)
    OwnerBD       string // "component.<b>" for BD-driven applies; "" for bootstrap: no delivery.matrspace.com/owner label (XK11)
    ImageRegistry string // = values matrspace.imageRegistry; the post-renderer pattern of X3 §7.5 rule 3
    ForceConflicts, RollbackOnFailure bool
    Timeout       time.Duration
    Wait          kube.WaitStrategy
}
func PlatformValues(ext string, c ClusterFacts, registry string, pullSecret bool, psa string) map[string]any // X3 §6.5 "matrspace" block, also emitted as global.matrspace (XK36); byte-identical for every caller
func EnsureNamespace(ctx context.Context, c client.Client, r Release, pullSecret []byte) error              // X3 §7.3 step 7 (XK9, XK10)
func ApplyCRDs(ctx context.Context, c client.Client, ext string, crds []*unstructured.Unstructured) error   // SSA matr-extension, annotation stage1:<ext>, stored-version guard
func InstallOrUpgrade(ctx context.Context, r Release, ch *chart.Chart, vals map[string]any, o Options) (Result, error) // X3 §7.4–§7.5
func Uninstall(ctx context.Context, r Release, o Options) error

// internal/delivery/bootstrap (X3-W11)
type Inputs struct{ CRDs []*unstructured.Unstructured; Values map[string]any } // both mutable by the hook (XK29)
type Hook func(ctx context.Context, c client.Client, r helmx.Release, in *Inputs) error // c = hub admin client (reads matr-pki-server, matr-pki)
func Register(extension string, pre Hook) // from init() in each stream's own package: cluster-lifecycle (X1: webhook certs + caBundle, L-2), observability (X2: backend credentials, XK6)
func Install(ctx context.Context, m *manifest.Manifest, src oci.Endpoint, cfg *rest.Config, only []string, set map[string]map[string]any) error
```

**`matrctl hub extension install|uninstall`** (hidden; `cmd/matrctl/hub_extension.go`). Usage:

```
matrctl hub extension install [--dir PKG | --from-release] [--only NAME,…] [--set NAME.KEY=VALUE]… [--kubeconfig F]
matrctl hub extension uninstall NAME
```

1. The command loads the manifest with `manifest.LoadVerified`, using the embedded roots.
2. It takes every row with `bootstrap: true`, in `priority` and `dependsOn` order, and picks the release from the row's side:
   - `side: hub` → release `<b>` in `matr-ext-<b>`;
   - `side: cluster` → release `<b>-cluster` in `matr-ext-<b>-cluster`.
3. For each row it runs, in this order (XK29), `EnsureNamespace`, the extension's hook, `ApplyCRDs` and `InstallOrUpgrade`. `PlatformValues` gets cluster type `Hub`.
4. `--set` must not touch the `matrspace` or `global.matrspace` keys (XK36).
5. Reruns are idempotent. A rerun is how `install.sh` upgrades these releases.

#### 12.2.2 Release-manifest row (X3 §5.1; implemented by X3-W4)

`BuiltinBundle` gains three fields:
- `Bootstrap bool \`json:"bootstrap,omitempty"\`` (XK4);
- `Targets.MemberSelector *metav1.LabelSelector \`json:"memberSelector,omitempty"\`` (XK35);
- the manifest itself gains `DevBuild bool \`json:"devBuild,omitempty"\`` (XK34).

Validation additions:
- The pair (name, side) is unique.
- A row with `bootstrap` and `side: hub` is never materialized.
- Rows without `bootstrap` number at most 8 (XK23), with at most one per name.
- A row with `side: cluster` and `bootstrap: true` is materialized for members only (`targets.hub` must be false).
- The role `component:<name>` is allowed (XK7).
- `memberSelector` is only valid with `targets.members: true`.
- `e2e-*` rows are allowed only when `devBuild` is set. A `devBuild` manifest verifies only against dev roots (XK34).
- Row values may not set `matrspace` or `global.matrspace` (XK36).

Pipeline input (`hack/release/components.yaml`, X3-W9):
- Rows carry `images[]{ref, valuesPath?, package?}`.
- Roles come only from images.lock column 5. The release tool checks the roles a row implies (XK30).
- Own images come from `hack/release/images.own` (XK31).

v0.3.0 rows (final on 2026-12-12):

| name | side | bootstrap | materialized for | podSecurity | images (valuesPath) | added by |
|---|---|---|---|---|---|---|
| `cluster-lifecycle` | hub | yes | — (release `cluster-lifecycle` in `matr-ext-cluster-lifecycle`) | restricted | `cluster-api-controller`, `kubeadm-bootstrap-controller`, `kubeadm-control-plane-controller` v1.15.0, `matr-host-provider` (`images.{clusterAPI,kubeadmBootstrap,kubeadmControlPlane,hostProvider}.digest`); priority 10 | X1-10 (Batch 4) |
| `observability` | hub | yes | — | restricted | VictoriaMetrics v1.158.0 | X2.6 (Batch 5) |
| `observability` | cluster | yes (the hub) | members, `defaultEnabled: true` | restricted | vmagent v1.158.0 | X2.6 (Batch 5) |
| `gpu` | cluster | no | members selected by `memberSelector {gpu.matrspace.com/enabled: "true"}` or an admin override; `defaultEnabled: false`; the Hub only with the hub installer and `includeHub` (XK5); `timeout: 20m`; `compatibility.kubernetesVersions: ">=1.36.0-0 <1.38.0-0"` | privileged | gpu §4.1 table: GPU Operator v26.7.3 operands, NFD 0.20.1, HAMi v2.11.1, kube-scheduler per minor, certgen, plus runtime entries (dcgm load image, precompiled Ubuntu driver tags) and the `gpu:rocky9` variant images | X4.1 (Batch 4) |
| `e2e-probe`, `e2e-probe-hub`, the dev `bootstrap` variant for C16 | cluster / hub | dev only | dev manifests only (`devBuild`) | baseline | pause | X3-W9 (Batch 3) |
| `e2e-gpu-sim` | cluster | no | dev manifests only (`devBuild`); `defaultEnabled: false` | privileged | `matr-gpusim` (dev image) | X4.8 (Batch 4) |

Materialized rows in a dev manifest: `e2e-probe`, `e2e-probe-hub`, `e2e-gpu-sim`, `observability` (cluster), `gpu`. That is 5, within the limit of 8.

#### 12.2.3 Names (additions to §3.5)

| Thing | Name |
|---|---|
| identities | **Members**: `matr-system/matr-installer`, with CRB `matr:installer` → `cluster-admin` (Full) and Role/RB `matr:agent:installer-token`.<br>**Hub**: the same SA, only when `delivery.hubInstaller.enabled`, with CRB `matr:installer:hub` and Role/RB `matr:controller-manager:installer-token`.<br>**X1 hosts** (RFC 0002 §11.4): SA `matr-hosts/host-<hostID>` (M1). Its token is bound to Secret `host-<hostID>-identity`. ClusterRole/CRB `matr:host:<hostID>`, Role/RB `matr-hosts/matr:host:<hostID>`, Role/RB `matr-hosts/matr:gateway-token:<hostID>` (subject `matr-apiserver`), Lease `matr-hosts/<Host name>`.<br>**X1 extension**: SAs `matr-ext-cluster-lifecycle/{matr-host-provider, matr-host-ssh-bootstrap}` and the upstream `capi-manager`, `capi-kubeadm-bootstrap-manager`, `capi-kubeadm-control-plane-manager`.<br>**X2**: `observability-cluster-vmagent` in each vmagent namespace |
| BDs, Secrets | BD `component.<b>` (X4: `component.gpu`); values Secret `bdv-<b>-<12 hex>` in `matr-cluster-<c>`; `matr-system/{matr-registry,matr-trust}` on members; `matr-registry-pull` in each extension namespace; `matr-ext-observability/{observability-backend-auth,observability-admin-keys}`; X1: host token hash Secrets `matr-registration/ht-<id10>` (type `matrspace.com/host-enrollment-token`), SSH credentials `matr-host-bootstrap/<host>-ssh`, webhook certificates `matr-ext-cluster-lifecycle/<svc>-cert` |
| namespaces | hub side `matr-ext-<b>`; the hub cluster's member side `matr-ext-<b>-cluster`; members `matr-ext-<b>` (X4: `matr-ext-gpu`, Hub `matr-ext-gpu-cluster`); X1: `matr-hosts`, `matr-host-bootstrap` (both protected, kernel template `lifecycle-hosts.yaml`), `matr-capi-<c>` (label `lifecycle.matrspace.com/managed: "true"`), `matr-ext-cluster-lifecycle` |
| ConfigMaps | `matr-platform/matr-builtin-bundles` (admin overrides); `matr-platform/matr-release` (SC §12.5, read by X3; XI.5 adds key `hostAgentSHA256`, lc §11.3); X1: `matr-host-provider-addons` (gzip Cilium member manifest) |
| CRDs and kinds (X1, group `infrastructure.cluster.x-k8s.io/v1alpha1`) | installed: `Host` (`hst`), `HostPool` (`hpl`), `HostAction` (`hac`), `HostCluster`, `HostMachine`, `HostMachineTemplate`, `HostTask`; not installed in v0.3.0: `HostClusterTemplate`, `HostRemediation`, `HostRemediationTemplate` |
| field managers | `matr-helm` (Helm SSA for every platform release); `matr-extension` (CRDs, extension namespaces, X1 webhook certificates); `matr-builtin-bundles` (Bundle materializer); `matr-content-controller` (BDs, Bundle status); X1: `matr-host-provider`, `matr-host-ssh-bootstrap`, `matr-lifecycle-controller` |
| labels and annotations | `extension.matrspace.com/{name, installation-uid=stage1:<b>, state}`; `delivery.matrspace.com/{bundle, builtin, side, pod-security, release-version, manifest-digest, owner, bundledeployment}`; Pod annotations `observability.matrspace.com/{scrape,port}` (X4 dcgm-exporter: `"true"`, `"9400"`); X1: `cluster.matrspace.com/{host-identity, bootstrap-grant}`, annotation `cluster.matrspace.com/bootstrap-grant-expires`, `hosts.matrspace.com/{mode, pool, host, host-id, enrollment-only, gpu}` (`gpu` from XK27), `registration.matrspace.com/{kind=host, failures, consumed-by}`, `access.lifecycle.matrspace.com/*`, `lifecycle.matrspace.com/managed`, Machine pre-drain hook `pre-drain.delete.hook.machine.cluster.x-k8s.io/matr-host-provider`; X4: Cluster label `gpu.matrspace.com/enabled: "true"` |
| endpoints | `/agent/v1/metrics/write` (agent certificate only); `/host/v1/{bootstrap,enroll,enroll/{pool}/{name},renew,info,time,trust,hub/…}` (`/host/v1/{recover,uploads/*}` → 404 in v0.3.0); `/registration/v1/hostpools/{p}/enrollment-tokens`; `/ext/-/observability/{query,query/{id},access}` |
| ports and Services | gateway `:9440`: hub metrics relay, plain HTTP, Service `matr-platform/matr-metrics-relay` (OB-3). Agent `:9440`: Service `matr-system/matr-agent-metrics`. X4: `gpu-driver-repo-rocky9` ClusterIP `:8080` in `matr-ext-gpu` |
| tokens, audiences | `mht1.<pool>.<id10>.<secret43>` for host enrollment (joins the K-3 registry; scanning regex in `token/doc.go`); projected-token audience `matrspace.com/metrics-relay` |
| Enrollment names | `matr-hosts/host-initial-<hex10>`, `matr-hosts/host-renewal-<hex10>` (lc §6.7) |
| series identity | `cluster_id` = the immutable cluster ID; no name label (OB-9) |
| policies and roles | VAP `matr-bundle-writers`. X1 kernel VAPs H1–H5, R1, R2, X1–X3, A1 in `lifecycle-hosts.yaml`/`lifecycle-exceptions.yaml`; X1 extension VAPs P1–P10 in `charts/cluster-lifecycle/templates/admission.yaml` (lc §10.4).<br>Roles: `matr:controller-manager:delivery`, `observability:gateway-backend-auth`; X1 kernel ClusterRoles `matr:controller-manager:hosts`, `matr:apiserver:hosts`, Role `matr-platform/matr:hosts:release-read`, exception roles `matr:ext:cluster-lifecycle:{secrets-read,grants,public}`, `matr:ext:host-provider`, `matr:ext:ssh-bootstrap`; aggregated `matr:host-provider:capi`; per-claim grant `matr-capi-<c>/matr:bootstrap-grant:<Host name>`.<br>ClusterRole `observability-cluster:vmagent`, chart-owned and deliberately without the `matr:` prefix |
| X4 objects | ClusterPolicy `cluster-policy`; NVIDIADriver `matr-ubuntu2404`, `matr-rocky9`; NetworkPolicies `gpu-dcgm-exporter-ingress`, `gpu-driver-repo-ingress`, `gpu-device-plugin-ingress`; dev row `e2e-gpu-sim` (release `e2e-gpu-sim-cluster`, namespace `matr-ext-e2e-gpu-sim`) |
| packages and own images | X4: `matrspace-gpu-<v>-amd64`, `matrspace-gpu-ubuntu24.04-<v>-amd64`, `matrspace-gpu-rocky9-<v>-amd64` (`Package{Category: gpu, Variant}`), image `registry.matrspace.invalid/matrspace/gpu-driver-repo-rocky9`, dev image `…/matr-gpusim`; X1: image `…/matr-host-provider`, artifact kind `host-agent` (repo `host/agent`), plain `bin/matr-hostagent` in the base package |
| binaries and commands | `matr-hostagent` (`run`, `preflight`, `install`, `allow-downgrade`, `version`); `matr-host-provider` (`--mode=controllers\|ssh-bootstrap`); `matr-reposerver` (X4.5); `matrctl host {ssh-credential, enroll-command, approve-control-plane, prepare-cluster, cluster-template, action, allow-fixes}`; `matrctl gpu preflight`; `matrctl hub extension {install,uninstall}` (hidden) |
| preflight IDs | RFC 0004 §6.2 IDs (`K-0x`, `O-0x`, `S-0x`, `C-0x`, `N-xx`, `I-0x`, `T-0x`, `D-0x`, `R-01`); GPU `G-01`…`G-06` (check names `gpu.device`, `gpu.driver-path`, `gpu.driver-artifacts`, `gpu.preinstalled-driver`, `gpu.containerd-dropin`, `gpu.kernel-conflicts`) under tier `GPU` (XK26) |

#### 12.2.4 Amendments to plan items

| Item | Amendment | pd | Fallback if not taken |
|---|---|---|---|
| P0.2 (merged 2026-12-12) | stubs `wire_observability.go`, `wire_host.go` (XK12) | — | **X0.1 (Batch 1), required** |
| P0.3 (in flight) | depguard rows of XK16 and XK25 | +0.25 | X2.1 in Batch 1 |
| P0.5a (merged) | `EnrollmentFacts.Host *HostEnrollmentFacts`, `EnrollmentStatus.HostName`, the Initial-host CEL rule (lc §6.7); `ReportAgent.{RegistryEndpoint, TrustSigners}` (X3 §4.3) | — | X1-1 and X3-W1 in Batch 1 (separate files; generated code regenerated) |
| P0.6 (in flight) | OB-5 catalog change (XK17) | +0.5 | X2.5 in Batch 3 |
| P1.1 | skip `Host` Enrollments (predicate); export `ValidateCSR` and `VerifyRenewalProof`; `token/doc.go` lists `mht1.` and its scanning regex; `matr:controller-manager:pki` keeps `matr-ca-host`; the Enrollment-`decision` VAP matches only `matr-cluster-*` (XK38) | +0.75 | X1-4a adds the predicate line in P1.1's `setup.go` and copies the helpers (Batch 2); `token/host.go` lands in Batch 2; X1-12 edits the two chart files (Batch 3) |
| P1.8 | L-26: `ImportImages` names every image twice (tag and digest), both pinned, with the post-check `crictl inspecti <repo>@<digest>`; osrepo variants cover the lab minors (`rocky9.8`, `ubuntu24.04`, `debian13`) | +0.5 | X1-3b edits `internal/hostops/images.go` in Batch 2 (P1.8 is finished) |
| P2.1 | the XK13 hooks, plus `registration.Handlers.HostPools` (XK37); `wire_machine.go` reads `hubDeps.{hostPlane, metricsWrite}` (XK12) | +1.75 | X2.5 adds `internal/gateway/machine/options_metrics.go`; X1-4b re-implements the 40-line chain check over `pki.VerifyMachineChain`; X1-4c adds `internal/gateway/registration/hostpools.go` |
| P2.5 | the XK15 registries; `enroll.Options{PathPrefix, Kind}`; `hubclock` and `hubclient` take `PathPrefix`; `hubclient` accepts a caller-supplied static RESTMapper (lc §3.2) | +1.75 | X3-W7 and X2.8 edit `manager.go` in different batches; X1-3b forks the three clients under `internal/hostagent/hub` (~300 lines) |
| P2.11 | the base package carries plain `bin/matr-hostagent` in the root-signed inner `SHA256SUMS`; file layers get `com.matrspace.file.sha256`; artifact kind `host-agent` (repo `host/agent`); **AM-4** (XK31): `hack/release/images.own`, images.lock column 4 `<category>[:<variant>]`, one package per (category, variant), `licenses/nvidia/` from `hack/release/gpu/licenses.list` | +2 | X1-10 in Batch 4 (sole owner of `hack/tools/release/**`) for both streams |
| P3.2 | ordering rule XK20 | 0 | — |
| P3.4 | `hostpools/enrollmenttokens create` in the list of reauth-covered operations (XK39) | 0 | K-39 fallback |
| P3.5 | agent chart and parity rows go through X3-W7, the Batch-3 agent integrator | 0 | — |
| P3.8 | `prebuild.d` loop in `build.sh` (XK32); `ETCD_IMAGE_TAG=3.6.17-0` with the images.lock row swap (XK33); new tuple keys `CLUSTER_API_VERSION=v1.15.0`, `KUBE_VIP_VERSION=v1.3.2` | +0.75 | X4.7 adds the loop (Batch 4); the etcd change moves to Batch 5 (XI.5); X1-10 appends the keys (Batch 4) |
| P3.C | rows from X2 §5.3: `observability.*` with **`enabled: false` by default** (XD-5), port 9440, flags. Rows from X3 §6.8: `delivery.*`, controller-manager args. Rows from lc §10.5: `lifecycle.{enabled:false, hostCertificateValidity, bootstrapGrantTTL, hostSSHTokenTTL, hubAddresses}`, gateway `--host-plane`, controller-manager `--host-registration`, `--host-certificate-validity`, `--bootstrap-grant-ttl`, `--host-ssh-token-ttl` | +1.5 | XC.5 (Batch 5) |
| P4.1 | kubeadm config sets `etcd.local.imageTag` from the tuple (XK33). **Nothing else**: X install and smoke hooks go into Batch 5 (XI.5), so the `beta.1` gate never waits on an X stream | +0.25 | XI.5 |
| P4.2 | none | 0 | — |
| P4.3 | exclude `test/e2e/observability/**` from its `test/e2e/**`; the nightly job runs `make test-e2e-components test-e2e-observability test-lifecycle-kind test-gpu-e2e` (XK41); no lab slot needed (X1's lab nightly runs from the lab server's cron) | +0.5 | X2.9 moves to Batch 5; X1-17 adds `.github/workflows/x-nightly.yaml` |
| X3-W3 | AM-1: `global.matrspace` copy in `PlatformValues` (XK36) | +0.25 | X4.1 adds it in Batch 4 (the `helmx` file has no Batch-4 owner) |
| X3-W4, X3-W5 | AM-2: `memberSelector` (XK35); `devBuild` gate (XK34); `bootstrap` validation (§12.2.2) | +0.5 | X4.1 edits `builtin.go`/`overrides.go` in Batch 4; until then the docs require a `clusterSelector` whenever `gpu` is enabled |
| X3-W9 | AM-3 and the role check (XK30); writes `devBuild` | +0.5 | X4.2 edits `hack/tools/release/builtin.go` in Batch 5 |
| X3-W11 | hook order and admin client (XK29) | 0 | — |
| X2.4 | keep the vmagent Pod label `app.kubernetes.io/instance: observability-cluster` stable (gpu AM-6) | 0 | gpu chart test C-7 renders X2's chart and fails on drift |
| X2.10 | export the GPU panel so X4.9 can extend it; keep the `cluster.gpu.*` mock ids (gpu AM-7) | 0 | D-line serial: X4.9 edits the file after X2.10 |

#### 12.2.5 Merge rules (additions to §2.7)

- **Append-only row files**: `hack/release/{images.lock,upstream.sha256,components.yaml,components.dev.yaml,images.own}`, the tuple keys in `versions.env`, and the osrepo package lists in `hack/release/osrepo/*`.
  - Each item adds only its own rows.
  - On a rebase conflict, keep both sides, run `hack/release/fetch-upstream.sh --update` to re-resolve digests, then `make verify`.
  - Never edit a digest by hand.
  - The one value change, `ETCD_IMAGE_TAG`, belongs to P3.8 (XK33).
- **Append-only registration lines**:
  - `internal/controllers/all/all.go` (one blank import per new controller package);
  - `hack/release/prebuild.d/` (one script per stream, XK32).
  - On a conflict, keep both.
- **Generated files**: `licenses/` (`notices.py`) joins the regenerate-don't-merge list of §2.7. So does `providers/host/config/crd/bases/*`. `charts/cluster-lifecycle/{templates/zz_capi-*.yaml,crds/*,files/cilium-member.yaml.gz}` are git-ignored and are produced by `prebuild.d/20-lifecycle-chart.sh`.
- **depguard**: the allowlist of XK16 plus the `internal/hostagent/**` → `providers/host/api/...` exception of XK25. The hostagent rule also bars `internal/gateway/**` and `internal/controllers/**`.
- **Agent shared files** have one owner per batch: X3-W7 in Batch 3 (it applies P3.5's rows), X2.8 in Batch 4. The files are:
  - `internal/agent/install/params.go`;
  - `internal/agent/{pull,report}/*`;
  - `internal/agent/apply/inventory.go`;
  - `charts/matr-agent/{values.yaml,values.schema.json,ci/*}`;
  - `hack/verify-agent-manifests.sh`.
  New behaviour arrives as new files registered through XK15.
- **`cmd/matrctl`**: one file per command group.
  - `host.go` and `host_*.go` belong to X1 from Batch 3 (XK28, XK45).
  - `gpu.go` belongs to X4.6.
  - `hub_extension.go` belongs to X3-W11.
  - `hub_extension_observability.go` belongs to X2.11.
  - `bootstrap_lifecycle.go` belongs to X1-13.
- **Integration after Batch 4**:
  - XI.5 owns `hack/release/bundle/{install.sh,uninstall.sh,README.md}` and `hack/smoke-hub.sh`. It calls the stream scripts `hack/smoke-observability.sh` (X2.11) and `hack/smoke-lifecycle.sh` (X1-14);
  - XC.5 owns the shared kernel chart files;
  - XD.6 owns the `website/**` navigation and the notes in `docs/rfcs/*` and `docs/design/*`.
- **Bootstrap hooks** live in each stream's own package and register from `init()`:
  - `providers/host/bootstrap` (X1-13);
  - `internal/observability/bootstraphook` (X2.11).
  Each stream imports its package into `matrctl` with its own new file. Nobody edits `internal/delivery/bootstrap/*` except X3-W11.
- **Console**: the D line stays serial: P3.7 → X2.10 → X4.9.

#### 12.2.6 X4 interfaces (fixed 2026-12-11, met by [`gpu.md`](gpu.md))

| # | Interface | Where gpu meets it |
|---|---|---|
| 1 | Charts follow X3 §5.4, with CR images rendered from `matrspace.imageRegistry` and pinned by digest (contract rule 8) | gpu §5.4 patch set; chart tests C-4, C-5. The one recorded exception is the precompiled Ubuntu driver tags inside `NVIDIADriver matr-ubuntu2404` (GX-5, the RFC 0003 §3.6 `split` case) |
| 2 | Rows in `components.yaml` with `package: gpu`, `podSecurity: privileged`, `defaultEnabled: false`, namespace `matr-ext-<name>`; `Resolved=False/ArtifactNotInRegistry` when `gpu` is not imported | gpu §4.3 (one row `gpu`, GX-1; XK35 `memberSelector`) |
| 3 | dcgm-exporter Pods carry the scrape annotations in a `matr-*` namespace; 4.8/4.9 metric names | gpu GX-8, §9 |
| 4 | The hub cluster only with the hub installer on (XK5) | gpu GX-3 |
| 5 | Agent memory with a GPU-Operator-sized chart is measured before X4 merges (X3 R2) | gpu §12.3 K1 (kind), §12.4 L-X4-3 (lab) |
| 6 | GPU node preflight in X1's catalogue | XK26, XK27: `gpucheck` implements X1's `preflight.Check`; X1-19 registers it under tier `GPU` |

### 12.3 Work items by batch

Sizes are in pd (S = 2, M = 4, L = 8, XL = 13). "Files" are exclusive within the batch under §2.7 and §12.2.5. Every item of the four X specs appears exactly once below; X2.0, X3-W0 and X4.0 are folded into X0.0 (X4.0's spec is done), and X2.13 is folded into XD.6. Spec sections: lc = `lifecycle.md`, obs = `observability.md`, comp = `components.md`, gpu = `gpu.md`.

**Batch 1 (alongside P1.x)**

| ID | Stream | Scope | Files | Size | Deps |
|---|---|---|---|---|---|
| X0.0 | all | Decision supplement: XK1–XK46, L-1…L-29, OB-1…OB-13, X3-D1…D15, GX-1…GX-15, §12.7; freeze of the §12.2 interfaces | `docs/validations/decisions-<date>-v0.3-x.md` | S (2, orchestrator) | P0.0 |
| X0.1 | X1, X2 | Gateway stubs (required, XK12): two wire files, two `wiringList()` entries before `machineWiring()`, `hubDeps.{hostPlane, metricsWrite}` | `cmd/matr-apiserver/{wire_observability.go,wire_host.go,hub.go}` | 1 | P0.2 |
| X2.1 | X2 | Backend client, write proxy; depguard rows of XK16 and XK25 if P0.3 did not take them | `internal/observability/{doc.go,backend/*,write/*}`, `.golangci.yml` | M | P0.3 |
| X2.2 | X2 | Catalog and the `/ext/-/observability` handler (adapter types per XK14) | `internal/observability/{catalog,query}/*` | M | P0.1 |
| X2.3 | X2 | Metrics relay | `internal/observability/relay/*` | S | P0.1 |
| X2.4 | X2 | Both charts per XK1, XK6 and XK10; chart verifier; dev target; stable vmagent instance label (gpu AM-6) | `charts/observability/**`, `charts/observability-cluster/**`, `hack/verify-observability-charts.sh`, `mk/observability.mk` | M | P0.1 |
| X3-W1 | X3 | API: Bundle, BD Component fields, ClusterReport agent fields, CEL (rejects `matrspace` and `global.matrspace` in values, XK36) | `api/delivery/v1alpha1/{bundle_types,bundledeployment_types,component_types}.go`, `api/cluster/v1alpha1/clusterreport_types.go`, `internal/controllers/crds/delivery_cel_test.go` (+ generated) | 3 | P0.5a |
| X3-W2 | X3 | Agent trust and registry config, chart fetch, verifier | `internal/agent/trust/*`, `internal/agent/component/{registry,fetch,verify}.go` | 3 | P0.8 |
| X3-W3 (1→2) | X3 | Component engine with the Helm code in `internal/delivery/helmx` (XK4); `global.matrspace` copy (AM-1, XK36); R-8 regeneration for the Helm dependencies | `internal/agent/component/{engine,values,namespace,crds,postrender,drift,health,status}.go` + envtest, `internal/delivery/{helmx,componentname}/*`, `hack/verify-agent-identities.sh`, `mk/components.mk`, go.mod | L (8.25) | X3-W1, X3-W2 |
| X1-1 | X1 | API of lc §6 with CEL, printer columns, identity digest (§6.8); `PreflightProfile` includes `GPU` (XK26); Enrollment additions of lc §6.7; `make generate` | `providers/host/api/v1alpha1/**`, `providers/host/config/crd/bases/*` (generated), `api/cluster/v1alpha1/enrollment_types.go` (+ generated) | L (8) | P0.5a, P0.1 |
| X1-2 | X1 | Preflight catalogue (lc §9.4) and remediation (§9.5) with the RFC 0004 §6.1 vocabulary; `ProfileGPU`, `ProfileHub`; refactor of `hostops.Preflight`/`ProbeSystem`; adapter edit of the host-agent entry (XK44) | `internal/hostops/preflight/*`, `internal/hostops/remedy/*`, `internal/hostops/{preflight,sysinfo,doc}.go`, `cmd/matr-hostagent/main.go` (adapter only) | L+ (10) | P0.1 |
| X1-3a | X1 | Agent config, state, journal, install manifest (lc §9.2) | `internal/hostagent/{config,state,journal,inventory}/*` | M (4) | P0.1 |
| X1-5a | X1 | CABPK adapter, kubeadm runner, kube-vip manifest, Cilium adapter (lc §9.6, §9.8); goldens provisional until X1-14's K2 | `internal/hostops/{kubeadm,kubevip,cni}/*` | L (8) | P0.1 |
| X1-5b | X1 | `Reset` whitelist cleanup and residue scan (lc §9.7.6); never touches `/etc/containerd/conf.d/*` or NFD `features.d` (XK27) | `internal/hostops/cleanup/*` | M (4) | X1-3a, X1-5a |

*Collision check:*
- `internal/hostops`: P1.8 owns `{images.go,registry/*}`. X1-2, X1-5a and X1-5b own the other files, including `doc.go`, which P1.8 must not edit.
- `api/cluster/v1alpha1`: X3-W1 owns `clusterreport_types.go` and X1-1 owns `enrollment_types.go`. These are separate files, and generated code is regenerated. P0.5a is merged.
- Single owners: `.golangci.yml` belongs to X2.1 only, and only if P0.3 has merged without the rows. `hub.go` belongs to X0.1 only. `cmd/matr-hostagent/main.go` belongs to X1-2 only.
- P1.1's `internal/{controllers/registration,registration/token}/*` are not touched.
- Every other X path is a new directory.

**Batch 2 (alongside P2.x)**

| ID | Stream | Scope | Files | Size | Deps |
|---|---|---|---|---|---|
| X3-W3 (cont.) | X3 | Engine envtest green | as Batch 1 | — | — |
| X3-W4 | X3 | `builtinBundles` with `bootstrap`, the (name, side) key, the `component:<name>` role, `memberSelector` (AM-2, XK35), the `devBuild` gate (XK34) | `internal/supplychain/manifest/builtin.go` + edits to `{types,validate}.go` | 3.25 | P1.8 |
| X3-W5 | X3 | Resolver, overrides (default selector = `memberSelector`), targeting, per-cluster render, revision | `internal/delivery/builtin/*`, `internal/delivery/render/component/*` | 3.25 | X3-W1, X3-W4 |
| X1-4a | X1 | `hostregistration` controller (lc §7.2) over unstructured `Host`/`HostPool` with `hostref` GVKs and indexes (XK25); `token/host.go` (lc §7.1); P1.1 predicate fallback | `internal/controllers/hostregistration/*`, `internal/registration/{token/host.go,hostref/*}`, `internal/controllers/all/all.go` (+1 line), fallback: 1 line in `internal/controllers/registration/setup.go` | L+ (10) | P1.1, P0.7, X1-1 |
| X1-3b | X1 | Agent core (lc §9.3), ops (§9.7 except cleanup), runtime install with containerd `imports` (XK27), `install` subcommand (§9.9); L-26 fallback; kind **K0** (`TestImportedDigestRefResolves`) | `internal/hostagent/{hub,agent,tasks,ops}/*`, `internal/hostops/runtime/*`, `cmd/matr-hostagent/**`, `test/lifecycle/kind/k0/**`, fallback `internal/hostops/images.go` | XL (13) | P2.5 (+XK15), P1.8, X1-2, X1-3a, X1-5a, X1-5b |
| X1-6 | X1 | Provider: task writer, Host/HostAction/enrollment linkage, keep-ready loop, hub-side preflight, claim, HostMachine bootstrap/deletion/reservation/reclaim (lc §8.4–§8.5); manager modes (§8.3) | `providers/host/controllers/{manager,host_controller,hostaction_controller,enrollment_controller,hostmachine_controller,hostremediation_controller}.go`, `providers/host/{tasks,claim,preflight}/*`, `providers/host/cmd/manager/*` | XL (13; 2 engineers) | X1-1 |
| X1-7 | X1 | HostCluster checks, endpoint probe, addons (Cilium, Corefile), `CNIReady`, VIP check and handover (lc §8.6) | `providers/host/controllers/hostcluster_controller.go`, `providers/host/{addons,viphandover}/*` | L (8) | X1-1, X1-6 (task writer API) |
| X1-8 | X1 | Chart generator, hand-written chart parts, extension VAPs P1–P10, `mk/lifecycle.mk` (lc §8.1, §8.8, §10.4) | `hack/tools/gen-lifecycle/*`, `hack/release/lifecycle/**`, `charts/cluster-lifecycle/**`, `mk/lifecycle.mk` | L (8) | X1-1, X3-W3 (Helm v4.3.3 in go.mod) |
| X4.3 | X4 | `internal/hostops/gpucheck` G-01…G-06 implementing X1's `preflight.Check` (XK26); fixtures; TOML module if needed (R-8) | `internal/hostops/gpucheck/**`, go.mod | M (4) | X1-2 |
| X4.4 | X4 | `matr-gpusim` (fake device plugin, fake dcgm-exporter 4.9/4.8, pod-resources mapping) + goldens + dev image + `mk/gpu.mk` dev targets; test-only `k8s.io/kubelet` with its depguard row | `test/gpusim/**`, `mk/gpu.mk`, `.golangci.yml` (1 rule), go.mod | M+ (5) | P0.1 |
| X4.5 | X4 | `cmd/matr-reposerver` + `hack/images/gpu-driver-repo.Dockerfile` | `cmd/matr-reposerver/**`, `hack/images/gpu-driver-repo.Dockerfile` | S (2) | P0.1 |

*Collision check:*
- `internal/controllers/all/all.go` gets append-only lines from P2.6 (`rbac`), P2.7 (`hubagent`) and X1-4a (§12.2.5).
- `internal/controllers/registration/setup.go` (X1-4a fallback) and `internal/registration/{token/host.go,hostref/*}` sit in P1.1's area; P1.1 is finished.
- `internal/supplychain/manifest/{types,validate}.go` belong to X3-W4 only.
- `internal/hostops`: X1-3b owns `runtime/*` (plus the `images.go` fallback) and X4.3 owns `gpucheck/**`. No P2 item owns anything there.
- `providers/host/controllers/*`: X1-6 and X1-7 own different files.
- `.golangci.yml` belongs to X4.4 only.
- `hack/tools/release/**` belongs to P2.11 only. X1-8 uses `hack/tools/gen-lifecycle/*`.
- `hack/images/`: P0.1's `Dockerfile` is untouched.
- `internal/agent/*`: P2.5 owns its named subpackages and X3-W3 owns `component`. X1-3b only imports `internal/agent/{enroll,hubclock,hubclient}`.
- `cmd/matr-hostagent/**` belongs to X1-3b only.

**Batch 3 (alongside P3.x)**

| ID | Stream | Scope | Files | Size | Deps |
|---|---|---|---|---|---|
| X2.5 | X2 | Hub SAR authorizer via `selfsar`; options; wiring (query handler, hub relay `:9440`, machine write mount via XK13); kernel Service template; OB-5 fallback | `internal/observability/{access/*,options.go}`, `cmd/matr-apiserver/wire_observability.go`, `charts/matrspace/templates/observability.yaml`; fallback `internal/rbac/builtin/catalog.yaml`, `internal/gateway/machine/options_metrics.go` | M | P2.1, P2.6, P2.8, X0.1, X2.1–X2.3 |
| X3-W6 | X3 | Bundle materializer (skips bootstrap-only rows), `components.Sync`, Bundle status loop, values-Secret GC, VAP, `delivery.yaml` | as comp §14; XK20 | 6 | P2.7, X3-W5 |
| X3-W7 | X3 | Agent wiring through XK15; Batch-3 agent integrator | as 2026-12-11 (`internal/agent/pull/component.go`, `component_runnable.go`, `install/component_part.go`, agent chart templates and values, `hack/verify-agent-manifests.sh`, `cmd/matrctl/{cluster.go,cluster_trust.go}`) | 6 | P2.5 (+XK15), P1.5, X3-W3 |
| X3-W8 | X3 | Hubagent Component engine; `templates/installer.yaml` | as comp §14 | 3 | P2.7, X3-W3, X3-W6 |
| X3-W9 | X3 | Release tool: rows with `bootstrap`, digest pinning through `valuesPath`, runtime and own-image entries and per-image `package` (AM-3), the role check (XK30), `devBuild` (XK34), dev probe chart | `hack/tools/release/builtin.go` + call sites, `hack/release/{components.yaml,components.dev.yaml}` (production list still empty), `hack/release/devcharts/**` | 2.5 | P2.11, X3-W4 |
| X3-W11 | X3 | `internal/delivery/bootstrap`, hidden `matrctl hub extension install\|uninstall` with the XK29 order; envtest with the hub VAPs (XK11) | `internal/delivery/bootstrap/*`, `cmd/matrctl/hub_extension.go` | 3 | X3-W3, X3-W4, P2.11 |
| X3-W10 | X3 | kind C1–C16 and the lab script | as comp §14 + C16 | 6 | X3-W6…W9, X3-W11 |
| X1-4b | X1 | Gateway host plane: authenticator, endpoints, `/host/v1/info`, hub proxy (lc §7.3, §7.4), mounted through `machine.Options.Host` | `internal/gateway/hostplane/{auth,handlers,info,hubproxy}.go`, `cmd/matr-apiserver/wire_host.go` | L (8) | P2.1 (+XK13), X0.1, X1-4a |
| X1-13 | X1 | `matrctl host …` except `enroll-command` (lc §7.6) with the `addHostCommand` hook (XK45); bootstrap hook (§8.2); blank import | `cmd/matrctl/host.go`, `cmd/matrctl/host_{credential,cluster,action,approve}.go`, `cmd/matrctl/bootstrap_lifecycle.go`, `providers/host/bootstrap/*` | M+ (6) | X3-W11, X1-8 |
| X1-4c | X1 | Script enrollment: host-pool token endpoint (reauth per XK39, `hostAgentSHA256` per XK40) and `host enroll-command`. **First cut** (design 11.6 #2) | `internal/gateway/hostplane/tokens.go`, `cmd/matrctl/host_enroll.go`; fallback `internal/gateway/registration/hostpools.go` | M (4) | P2.8, P3.4, X1-4b, X1-13 (hook) |
| X1-9 | X1 | SSH bootstrapper (lc §8.7) | `providers/host/sshbootstrap/*` | M+ (6) | X1-3b, X1-4a, X1-6 |
| X1-11 | X1 | `lifecycle` kernel controller over unstructured CAPI `Cluster` (lc §7.5, XK25) | `internal/controllers/lifecycle/*`, `internal/controllers/all/all.go` (+1 line) | S (2) | X1-1 |
| X1-12 | X1 | Kernel templates (lc §10.1–§10.4); envtest admission matrix and two-layer test; XK38 fallback | `charts/matrspace/templates/{lifecycle-hosts,lifecycle-exceptions}.yaml`, `test/lifecycle/envtest/**`; fallback `charts/matrspace/templates/{multicluster-rbac,admission-multicluster}.yaml` | M (4) | X1-4a, X1-8 |
| X1-14 | X1 | kind K1 (chart on a real hub through `hub extension install`) and K2 (CABPK golden capture, which freezes X1-5a's allowlists); `hack/smoke-lifecycle.sh` (lc §11.3 item 6) | `test/lifecycle/kind/{k1,k2}/**`, `test/lifecycle/capture-cabpk/*`, `internal/hostops/kubeadm/testdata/cabpk-v1.15/*`, `hack/smoke-lifecycle.sh` | M (4) | X1-8, X1-13, X3-W11, P0.7 |
| X1-15 | X1 | kind hostsim K3 and the `matrhostsim` tag (L-18). **Should; cut first.** Spills into Batch 4 when the C line is full, because its files have no Batch-4 owner | `test/lifecycle/kind/hostsim/**`, `internal/hostagent/hostsim_*.go` | L (8) | X1-3b, X1-6, X1-7, X1-9, P3.3 |
| X1-19 | X1 | GPU tier on self-built hosts (XK27): Host label `hosts.matrspace.com/gpu`, provider adds tier `GPU`, the agent runs `gpucheck` | `internal/hostops/preflight/gpu.go`, `providers/host/controllers/host_gpu.go` | 1 | X4.3, X1-6 |
| X4.6 | X4 | Manifest `GPUDriverInfo` + validation; `matrctl gpu preflight` printing `[]preflight.Result` (XK26) | `internal/supplychain/manifest/gpudriver.go` (+ tests), 1 field in `types.go`, 1 call in `validate.go`, `cmd/matrctl/gpu.go` | M (4) | P1.8, P2.11, X3-W4, X4.3 |

*Collision check:*
- `cmd/matrctl`: every file has one owner. P3.1 owns `oauth.go`. X3-W7 owns `cluster.go` and `cluster_trust.go`. X3-W11 owns `hub_extension.go`. X1-13 owns `host.go`, `host_{credential,cluster,action,approve}.go` and `bootstrap_lifecycle.go`. X1-4c owns `host_enroll.go`, which registers through X1-13's hook. X4.6 owns `gpu.go`.
- `cmd/matr-apiserver`: P3.1, P3.4 and P3.5 own their wire files. X2.5 owns `wire_observability.go` and X1-4b owns `wire_host.go`.
- `internal/gateway`:
  - P3.1, P3.4 and P3.5 own their packages.
  - `hostplane/*` is split between X1-4b and X1-4c by file.
  - The fallbacks `registration/hostpools.go` (X1-4c) and `machine/options_metrics.go` (X2.5) are new files in packages whose owner, P2.1, is finished.
- `charts/matrspace/templates`: P3.C owns the shared files and its own new ones. X2.5, X3-W6, X3-W8 and X1-12 add new files. X1-12's fallback edits P1.1's two templates, which have no Batch-3 owner.
- Single owners in this batch: `internal/supplychain/manifest/{types,validate}.go` (X4.6), `hack/tools/release/builtin.go` (X3-W9), `internal/controllers/cluster/selfbuilt.go` and `registration/selfbuilt_approval.go` (P3.3, as in 2026-12-11), `internal/controllers/delivery/**` (X3-W6, with P3.2 following XK20).
- `hack/release`: P3.8's files are disjoint from X3-W9's `components*.yaml` and `devcharts/**`.
- `internal/controllers/all/all.go` gets one appended line from X1-11.
- `test/lifecycle/**` is split by subdirectory among X1-12, X1-14 and X1-15. `test/e2e/**` belongs to X3-W10 here, and `test/security/**` to P3.6.
- `providers/host/**`: X1-9 owns `sshbootstrap/*`, X1-13 owns `bootstrap/*` and X1-19 owns `controllers/host_gpu.go`. X1-6 and X1-7 are finished.
- `internal/hostops/preflight/gpu.go` (X1-19) and `internal/hostops/kubeadm/testdata/…` (X1-14) are new files in packages whose owners are finished.
- `internal/agent/*` belongs to X3-W7 (per §12.2.5) and to P3.5 (`query/*`, `install/query_rbac.go`).

**Batch 4 (alongside P4.x; no X item is on the `beta.1` path)**

Merge rule for this batch (XD-10): the items that add release data (X1-10, X2.11, X4.1, X4.7, X4.8) merge **after** the Checkpoint-4 RC commit is fixed, because K-69 rebuilds `beta.1` from that commit. `beta.1`'s artifacts are therefore exactly what Checkpoint 4 tested. Their Checkpoint-4 rows run on dev builds of the merged tree.

| ID | Stream | Scope | Files | Size | Deps |
|---|---|---|---|---|---|
| X2.7 | X2 | Security rows A, C, E | `test/security/observability/**` | M | P3.6, X2.5 |
| X2.8 | X2 | Agent relay via XK15, flag file, `matr-agent-metrics` Service, parity; Batch-4 agent integrator | `internal/agent/observability_relay.go`, `cmd/matr-agent/observability.go`, `internal/agent/install/metricsrelay.go`, `charts/matr-agent/templates/metrics-relay.yaml`, `hack/verify-agent-manifests.sh` | S | P2.5 (+XK15), X2.3 |
| X2.9 | X2 | kind e2e (F1 … R1); G1 uses X4's member namespace `matr-ext-gpu` (XK22) | `test/e2e/observability/**` (P4.3 carve-out) | L | X2.5, X2.8, X3-W10 |
| X2.10 | X2 | Console module "基础监控" (D line after P3.7); GPU panel exported for X4.9 (AM-7) | as obs §13 | M | P3.7, X2.2 |
| X2.11 | X2 | Image rows with the XK7 roles; license pin; bootstrap hook (XK6); host-preparation lib; smoke script | `hack/release/{images.lock,upstream.sha256}` (append), `internal/observability/bootstraphook/*`, `cmd/matrctl/hub_extension_observability.go`, `hack/release/bundle/lib/observability.sh`, `hack/smoke-observability.sh` | 3 | P3.8, X3-W11 |
| X1-10 | X1 | Release rows and artifacts (lc §11.1): `cluster-lifecycle` row with its four `images[]` (XK30); CAPI, kube-vip and `matr-host-provider` images.lock rows; `images.own` row `matr-host-provider` (XK31); `prebuild.d/20-lifecycle-chart.sh` (XK32); osrepo package lists of lc §9.5; host-agent artifact if P2.11 did not take it; the AM-4 fallback; R-8 notices | `hack/release/{images.lock,upstream.sha256,components.yaml,images.own,versions.env}` (append; tuple keys only), `hack/release/osrepo/*` (append), `hack/release/prebuild.d/20-lifecycle-chart.sh`, `hack/tools/release/**`, `licenses/` (regenerated) | M+ (6) | P2.11, P3.8, X1-8, X3-W9 |
| X1-15 (spill-over) | X1 | see Batch 3 | see Batch 3 | — | — |
| X4.1 | X4 | Chart `charts/gpu` (vendored + patched GPU Operator v26.7.3 / NFD 0.20.1 / HAMi v2.11.1; gates; wrapper templates), `vendor.sh`, patches, `kernels.yaml`, `licenses.list`, `hack/verify-gpu-chart.sh`, row `gpu`, images.lock/upstream.sha256 rows, tuple keys `GPU_OPERATOR_VERSION`, `HAMI_VERSION`, `NVIDIA_DRIVER_VERSION`; chart tests C-1…C-12; envtest with the X3 engine | `charts/gpu/**`, `hack/release/gpu/{vendor.sh,patches/**,kernels.yaml,licenses.list}`, `hack/verify-gpu-chart.sh`, `test/gpu/chart/**`, appends to `hack/release/{components.yaml,images.lock,upstream.sha256,versions.env}` | L+ (10) | X3-W3 (+AM-1), X3-W9 (+AM-3), X3-W10, X2.4, X0.0 |
| X4.7 | X4 | Rocky driver repo pipeline (inspect, resolve/lock, fetch with vendor signature check, `createrepo_c`, repo image), `GPUDriverInfo` emission, `images.own` row `gpu-driver-repo-rocky9`, `prebuild.d/30-gpu-driver-repos.sh` | `hack/release/gpu/{build-driver-repos.sh,driver-repo/**}`, `hack/release/prebuild.d/30-gpu-driver-repos.sh`, `hack/release/images.own` (append); fallback `hack/release/build.sh` (the loop, XK32) | M+ (5) | P3.8, X4.5, X4.6, X4.1 (`kernels.yaml`) |
| X4.8 | X4 | Dev chart and row `e2e-gpu-sim`; `test/gpu/simnode`; kind K1–K5 and N1–N5 (gpu §12.3) | `hack/release/devcharts/e2e-gpu-sim/**`, `hack/release/components.dev.yaml` (append), `test/gpu/{simnode,e2e}/**` | M+ (6) | X4.4, X4.1, X3-W10, X2.5, X2.8 (K3 only), P3.6 (N4 harness), P4.3 (`e2e/real` harness; K3's console row may slip to X4.2) |

*Collision check:*
- The P4.x files are disjoint from the X files:
  - P4.1 owns `hack/release/bundle/{install.sh,uninstall.sh,README.md}`. X2.11's `bundle/lib/observability.sh` is a new file.
  - P4.2 owns `hack/{smoke-hub,smoke-tenancy,smoke-multicluster,kubectl-workflow}.sh`. `hack/smoke-{observability,lifecycle}.sh` are separate files.
  - P4.3 owns `test/e2e/**` (minus `observability/**`), `Makefile`, `ci.yaml` and `hack/lab/*`. The X tests live in `test/{gpu,lifecycle,security/observability}/**` and `test/e2e/observability/**`, and the X targets live in `mk/*.mk`.
  - P4.4 owns `website/**` and `docs/rfcs/*`. P4.5 owns `trust/roots` and `keys`.
- `hack/tools/release/**` belongs to X1-10 only.
- `hack/release/build.sh` has no editor if P3.8 took XK32; otherwise X4.7 is its only editor.
- Row files and `prebuild.d/` are append-only (§12.2.5). `hack/release/gpu/` is split by file between X4.1 and X4.7. `licenses/` is regenerated.
- `internal/agent/*` belongs to X2.8 (§12.2.5). `test/gpu/**` is split between X4.1 (`chart/**`) and X4.8 (`simnode/**`, `e2e/**`).
- Production `components.yaml` after Batch 4 contains `cluster-lifecycle` (bootstrap; nothing installs it before XI.5) and `gpu` (`defaultEnabled: false`). **`beta.1` installs no X component and keeps `/ext/-/observability/` at 501** (XD-5).

**Batch 5 (X integration; ≈ 2–2.5 weeks after `v0.3.0-beta.1`)**

| ID | Stream | Scope | Files | Size | Deps |
|---|---|---|---|---|---|
| X2.6 | X2 | The two `observability` rows of §12.2.2 | `hack/release/components.yaml` (append) | 1 | X3-W9, X2.4 |
| XI.5 | all | **Install integrator.** In `install.sh`, after the kernel step:<br>• `matrctl hub extension install --dir .` for every bootstrap row, with `--set cluster-lifecycle.provider.hubAddresses=<HUB_IP>,<registry host>`, `--set cluster-lifecycle.provider.hubURL=<external URL>` (XK46) and, after the host preparation of `lib/observability.sh`, `--set observability.storage.localPV.node=$(hostname)`;<br>• kernel `helm upgrade` with `lifecycle.enabled=true` and `lifecycle.hubAddresses`;<br>• `--no-observability` and `--no-lifecycle` skip their rows and kernel values;<br>• `install.env` records `HUB_IP` and `REGISTRY_ADDRESS`;<br>• `matr-release` gains `hostAgentSHA256` from the verified inner `SHA256SUMS`;<br>• the etcd tuple change if P3.8 did not take it (XK33).<br>`uninstall.sh` runs in reverse order and refuses, unless `--force`, while a CAPI `Cluster` or a non-Retired `Host` exists (lc §11.3 item 5). The self-check calls `hack/smoke-observability.sh` and `hack/smoke-lifecycle.sh` | `hack/release/bundle/{install.sh,uninstall.sh,README.md}`, `hack/smoke-hub.sh` | M+ (5) | P4.1, P4.2, X2.6, X2.11, X3-W11, X1-10, X1-13, X1-14 |
| XC.5 | X1, X2, X3 | Kernel chart rows that P3.C did not take (`observability.*`, `delivery.*`, `lifecycle.*`, the flags); the `observability.enabled` default flips to `true` | `charts/matrspace/{values.yaml,values.schema.json,ci/*}`, `templates/{apiserver-deployment,controller-manager-deployment}.yaml` | 1 | P3.C |
| X1-16 | X1 | XK21: `ApplyNodeConfig.registryHost`; `selfbuilt.go` passes `install.Params.{Registry,Trust}` | `internal/controllers/cluster/selfbuilt.go`, `internal/hostagent/ops/nodeconfig_registry.go`, `providers/host/controllers/hostcluster_registry.go` | S (2) | P3.3, X3-W7 |
| X1-17 | X1 | Lab driver and nightly script (lc §13.4.5); XK41 fallback workflow | `test/lifecycle/lab/**`; fallback `.github/workflows/x-nightly.yaml` | M+ (6) | XI.5, X1-10 |
| X1-18 (5→6) | X1 | Gates A–C on Ubuntu 24.04, Rocky 9 and Debian 13 (L5-b); report with raw evidence | `docs/validations/x1-lifecycle.md` | L (8) | X1-17, XC.5 |
| X2.12 | X2 | Lab script, L5-a rows L-X2-1…3, report | `hack/lab/e2e-observability.sh`, `docs/validations/x2-observability.md` | 3 | XI.5, X2.9 |
| X3-W12 | X3 | X3 §13.4 run inside L5-a; report | `docs/validations/x3-components.md` | 1 | XI.5 |
| X4.9 | X4 | Console GPU node table, panel visibility "nodes or series", mock fixtures, Playwright; updates X2.10's GPU-panel expectation (D line after X2.10) | `console/apps/shell/src/modules/monitoring/{gpu-nodes.tsx,gpu-nodes.test.tsx}`, edits `gpu-panel.tsx`, `console/apps/shell/src/{api/mock-gateway.ts,i18n/messages.ts}`, `console/apps/shell/e2e/{monitoring-gpu.spec.ts,monitoring.spec.ts}` | S+ (3) | X2.10, P3.7 |
| X4.2 | X4 | Lab script and L5-a rows L-X4-1…8; owner acceptance script, Playwright check, report template (gpu §13); GPU docs content handed to XD.6 | `hack/lab/e2e-gpu.sh`, `hack/gpu/{acceptance.sh,acceptance-report.md.tmpl,console-check.spec.ts}`, `docs/validations/x4-gpu-lab.md` | M+ (6) | XI.5, X4.1, X4.7, X4.8, X4.9 |

*Collision check:*
- New files with one owner each: `hack/lab/e2e-{observability,gpu}.sh` (P4.3 is finished), `docs/validations/x*.md` (one per stream) and `test/lifecycle/lab/**` (X1-17).
- Single owners in this batch: `components.yaml` (X2.6 appends), `selfbuilt.go` (X1-16), the console (X4.9, D line), `install.sh` and `hack/smoke-hub.sh` (XI.5).

**Batch 6 (`v0.3.0` gate; ≈ 1.5 weeks)**

| ID | Stream | Scope | Files | Size | Deps |
|---|---|---|---|---|---|
| XD.6 | all | **Docs.**<br>• Website pages: X2 (obs X2.13 content); X3 (built-in components, member registry and trust, troubleshooting); X1 (hosts, enrollment, self-built clusters, preflight IDs and fixes, reclaim); X4 (enable `gpu`, NVIDIA terms, supported OS and kernels, `matrctl gpu preflight`, fallback mode, limits); plus navigation.<br>• Dated notes:<br>  – RFC 0001 §3.1, §4.1, §11.3;<br>  – RFC 0002 §5.1, §6.1–§6.3, §6.7, §7.1, §7.3, §11.2 (L-21);<br>  – RFC 0003 §3.6 (`global.matrspace`, XK36), §12.3;<br>  – RFC 0004 §5.6 (L-4), §9.3 (L-9), §17.2 (Helm 4 SDK through `matrctl hub extension`, no cert-manager), §19 (G-01…G-06 filled);<br>  – design 3.3, 4.9 C, 4.10, 7.3, §5 | `website/**`, `docs/rfcs/*` (notes only), `docs/design/00-overall-design.md` (notes only) | M | all X |
| XG.6 | all | **Release gate.** RC built with the owner keys; Checkpoint 6 runs; gate report; release notes; tag decision (XD-6, XD-11) | `docs/validations/v0.3.0-gate.md`, `docs/releases/v0.3.0-*.md`, X0.0 supplement (appended) | 3 | XD.6, P4.5, X1-18, X2.12, X3-W12, X4.2 |
| X1-18, X4.2 (cont.) | X1, X4 | Reruns on the RC (§12.4 Checkpoint 6). Owner acceptance only if the owner provides a GPU host; the owner commits `docs/validations/x4-gpu-acceptance.md` | as Batch 5 | — | — |

### 12.4 Checkpoints and lab proofs

**Additions to Checkpoints 1–4.** These run on CI and kind only, and they do not gate `beta.1`.

- **Checkpoint 1**:
  - X2.1–X2.4: unit tests (`FuzzRewrite`, the decompression bomb, catalog static checks with metricsql v0.87.6) and the chart verifier.
  - X3-W1: CEL tests. X3-W2: unit tests. X3-W3: `go build ./... && go vet ./...` with Helm v4.3.3, and a clean R-8 license scan.
  - X1 (lc §13.1):
    - X1-1 CEL and identity-digest tests.
    - X1-2 catalogue tests: the ID set equals RFC 0004 §6.2's host-local IDs; D-01 is evaluated per filesystem; the O-01 table.
    - X1-3a crash-point and journal tests. X1-5a adapter rejections, against provisional goldens. X1-5b Reentry/Reclaim plans.
  - depguard green with the XK25 exception: `internal/hostagent` may import `providers/host/api`, while the kernel packages may not.
- **Checkpoint 2**:
  - X3-W3 engine envtest (install, upgrade, `RolledBack`, CRD stored-version guard, uninstall keeps the CRD and the namespace, drift, `HelmPending`).
  - X3-W4/X3-W5 unit tests, including the §12.2.2 vectors, `devBuild` and `memberSelector`.
  - X1 (lc §13.2):
    - `hostregistration` envtest: 100 Initial Enrollments on one token give exactly 1 `Issued`; the `Denied` reasons; the 9 identity objects; grant GC while the provider is stopped.
    - Provider envtest: every RFC 0004 §4.3 transition, the claim race, the §4.4 invariants, the reservation timer, `HostAction` rejections.
    - Generator goldens and `make verify-lifecycle-chart`.
  - **kind K0** (L-26, X1-3b): does containerd 2.3.8's CRI resolve `<repo>@<digest>` for an image imported by tag only? The result is recorded, and it decides lc R1. The double naming ships either way.
  - X4.3/X4.4/X4.5 unit tests (≥ 20 `gpucheck` fixtures emitting `preflight.Result`; gpusim goldens; reposerver); license scan.
- **Checkpoint 3**:
  - X2.5 envtest access matrix.
  - X3: kind C1–C16, nightly. X3-W11 envtest with the hub VAPs (XK11) and the XK29 hook order.
  - X1:
    - X1-12 admission matrix (lc §10.4) and the gateway two-layer test.
    - X1-14 kind K1: `matrctl hub extension install --only cluster-lifecycle` on a kind hub with P0.7's PKI; 5 Deployments Available; webhooks answer; KCP with `replicas: 2` is rejected (F-6 checked on v1.15.0); idempotent rerun.
    - X1-14 kind K2: CABPK goldens captured, X1-5a allowlists frozen.
    - X1-15 K3 hostsim, if kept.
  - X4.6 unit tests and `matrctl gpu preflight` against a dev package fixture (exit code 2 on `Reject`).
  - Optional lab: X3 §13.4 steps 1–5 with the pre-`install.sh` glue.
- **Checkpoint 4** (on dev builds of the tree after the RC cut, XD-10):
  - X2 kind rows F1, A2', A5', A12, B2–B6, C3, D1–D6, E1, G1–G2 and R1, nightly. X2.7 rows on CI. Console mock Playwright.
  - X4: chart tests C-1…C-12 and the engine envtest; kind K1, K2, K4, K5 and N2–N5 nightly; K3 and N1 as soon as X2.8 has merged. K1 also records the agent's `memory.peak` (X3 R2) and proves on kind that the HAMi webhook does not affect non-GPU Pods.
  - `make release-dev RELEASE_VERSION=v0.3.0-alpha.1.<n>` (K-69; `devBuild`). The bundle contains the X1, X2, X3 and X4 rows and charts, `matr-host-provider`, and the three `gpu*` packages. `fetch-upstream.sh --verify` accepts the appended rows. The role check (XK30) passes.

**Checkpoint 5 (new; X integration, after XI.5).** At most 4 VMs run at once, all on `matr-offline`. kind shares the server, so the kind nightly runs outside the lab windows. Lab bundles are dev builds named `v0.3.0-beta.1.<n>` with `devBuild` (K-69, XK34).

- **L5-a: one combined session with 4 VMs** (XK42). It proves criterion 7, X3's mechanism with real charts on three member OS, and X4 S0–S3.
  - Topology:
    - Hub: L5-b's Ubuntu `<xhub>` (4 vCPU / 8 GiB / `--disk 128`; restored to `clean`).
    - Managed members: `<m-ubuntu>`, `<m-rocky>` and `<m-debian>` (2 vCPU / 4 GiB each), each a kubeadm 1.36 single node with Cilium 1.20.5 built from the bundle's host binaries (the Checkpoint 3 L1 procedure).
    - Totals: 10 vCPU and 20 GiB. The members' disk is set from the measured `gpu*` package sizes, and the value is recorded in the report.
  - Order:
    1. `install.sh` (XI.5) with observability on. Then `matrctl mirror push --packages gpu,gpu-ubuntu24.04,gpu-rocky9 --to hub` and an offline `mirror verify` (L-X4-1).
    2. Join the members with `--registry-*` and `--trust-from`. vmagent arrives as the `observability` Component; this is X3's proof with a real chart (comp §13.4 steps 3–5).
    3. X2 L-X2-1, the D rows under Cilium, the E1 write spoof, and the A rows: a browser over `ssh -L`, and the PAT matrix with `kubectl get --raw`.
    4. X4 L-X4-2 (`matrctl gpu preflight` on each member), L-X4-3 S0 (with the agent's `memory.peak`) and L-X4-4 S1 on each member. Then L-X4-5 S2 on the Ubuntu and Rocky members: the precompiled pull by tag; the Rocky repo install of kernel-devel, gcc and the rest for `5.14.0-687.10.1.el9_8.0.1.x86_64`; the module build; failure at module load. The last log lines are recorded. Last, L-X4-6 S3 with `e2e-gpu-sim` on the Ubuntu member, including a console screenshot and N1 under Cilium.
    5. Hub-down block: stop the hub VM. Delete the probe Deployment on a member (comp step 6). Delete the NFD worker and operator Pods on the Rocky member (L-X4-7). Both come back from the node's image store with no pull. Start the hub VM again.
    6. Stop one member's agent for 10 min and check that vmagent buffered (X2 R1). Reboot the hub and check that the data persisted.
    7. Removal: disable the probe (comp step 7) and the `gpu` row (L-X4-8). Both uninstall; CRDs and namespaces are kept.
  - Reports: `x2-observability.md` (X2.12), `x3-components.md` (X3-W12), `x4-gpu-lab.md` (X4.2). Time: about 3 days.
- **L5-b: 4 VMs per OS, run once each on Ubuntu 24.04, Rocky 9 and Debian 13.** It proves criterion 1 on three OS and criterion 8 for members (lc §13.4).
  - Topology: `<xhub>` (4/8/128) and `<xh1>`…`<xh3>` (2 vCPU / 4096 MiB / `--disk 128`, L-15). VIP `10.70.2.5` (outside DHCP .10–.99 and .100–.254). Member pod CIDR `10.245.0.0/16`, service CIDR `10.120.0.0/16`. Names come from the hub's `/etc/hosts` and `--hub-dial`.
  - **Gate A** (A1–A10): offline install including the lifecycle self-check; SSH enrollment of 2 hosts and script enrollment of 1; a 3-CP `KubeVIPARP` cluster; auto-registration (P3.3); access through `/clusters/x1`; the system-image audit with zero egress capture; Corefile stability (RFC 0004 §23 V5); **A9, criterion 8**: hub VM powered off, Pods deleted, static-Pod containers stopped, every host rebooted, a forced image-GC window, zero `PullImage`; A10 reconnect.
  - **Gate B** (B1–B7): KCP 3→1 with VIP handover (outage ≤ 5 s measured), release-reservation and confirm-reclaim with an empty residue scan, MD 0→1→0 on a reclaimed host, KCP 1→3, same-host reentry, cluster deletion.
  - **Gate C**: every row of lc §13.4.4 that a VM can carry, on `<xh3>`, restoring `clean` after each destructive case. The unit-only rows are listed in the report.
  - Optional step A-X (after X1-16): the `observability` Component lands on the SelfBuilt cluster and its series appear (XK21).
  - Optional step A-G (after X1-19): with `hosts.matrspace.com/gpu=true` on `<xh3>`, the `GPU` tier reports G-01 `Warn` (no device), G-02 path, and G-03 coverage for the lab kernel. This shows the wiring only.
  - Time: about 2 days per OS (Gate A+B ≈ 1 day, Gate C ≈ 1 day). Report: `x1-lifecycle.md` (X1-18).
- **kind**: the nightly runs `make test-e2e-components test-e2e-observability test-lifecycle-kind test-gpu-e2e` (XK41).
- **Lab nightly** (X1-17): one OS per night, Gates A+B, from the lab server's cron, never while kind runs. Raw evidence goes under `test/lifecycle/lab/out/<date>-<os>/`, which is not committed.
- **Evidence rule**: every row in `docs/validations/x*.md` carries its raw output. A row without output is not reported.

**Checkpoint 6 (new; the `v0.3.0` gate).**
1. Build the RC with the owner keys (P4.5). Per K-69 it is a `v0.3.0-beta.1.<n>` candidate, rebuilt as `v0.3.0-beta.2` (XD-6).
2. Re-run L5-a on clean snapshots: X4 L-X4-1…5, 7 and 8 only, because S3 needs dev rows, which an RC does not carry. Re-run L5-b on the three OS.
3. Require 3 consecutive green kind nights. Report the X1 lab-nightly count per OS; RFC 0004 §22.2's threshold of 5 per OS is not waited for (XD-11). The Alma 9 weekly run is impossible (no VM).
4. Re-run the Checkpoint 4 release checks on the RC.
5. Run `hack/verify-website-offline.sh`.
6. Owner acceptance (gpu §13), only if the owner provides a GPU host. Otherwise criterion 4 is reported unmet.
7. Make the tag decision (XD-6, XD-11).

### 12.5 What can and cannot be proven

| Criterion | Provable with the lab and kind | Not provable (stated, not faked) |
|---|---|---|
| 1 | Offline install; SSH and script enrollment; a 3-CP `KubeVIPARP` HA build; auto-registration; KCP 3→1→3 and worker 0→1→0 with reservation, reclaim and same-host reentry; the preflight rejections that a VM can carry (Gate C) and the rest through unit tests; zero egress. All on Ubuntu 24.04, Rocky 9 and Debian 13 | **Alma 9** (no VM): **the criterion stays formally unmet**. `ExternalLB` end to end: there is no load balancer, and an LB on the hub or on a host fails the endpoint check by design. RFC 0004 §22.2's "另入网 1 台主机" alongside a 3-CP cluster needs 5 VMs. §22.2's 5 consecutive green nights per OS need ≥ 15 nights after Batch 5. The unit-only preflight rows of lc §13.4.4 (K-02, K-03, K-04 absent config, K-06, O-04, O-05, S-02, I-02, D-03, T-02) on real hosts. Block wipe (deferred, L-22) |
| 4 | Packaging, signing, mirroring and offline install of the GPU stack on three distros; digest pinning (C-4, C-5); GPU-less clusters unaffected; the detection wiring NFD → operator labels → operand placement, with the PCI device simulated (S1); OS-specific driver selection and offline driver artifacts on the real lab kernels up to module load (S2); `nvidia.com/gpu` → allocatable → `ClusterReport` → hub, and usage series → X2 → console for cluster admins only (S3, with fakes); the G-checks' logic and the G-01 Warn, G-02 and G-04 negatives on real VMs | Real GPU detection, driver load, the toolkit with a working driver, HAMi scheduling and allocation, `hami` versus fallback compatibility, real dcgm values and labels, G-01 Pass, G-06 Secure Boot on real firmware, Alma 9 GPU nodes: **unmet** until the owner's acceptance report (gpu §13, GX-13) |
| 7 | All three paths (console, kubectl/PAT, MCP); no bypass with real Cilium; write spoofing over real agent mTLS; name reuse (kind); zero egress; three real member OS | Members whose CNI does not enforce NetworkPolicy (only the credential layers can be shown); 500 clusters; browsers beyond Chrome and Firefox on macOS |
| 8 (members) | With the hub VM powered off: deleted Pods, stopped static Pods, host reboots and a forced GC window all recover with zero pulls, on three OS (Gate A9); the K0 answer on digest references | Alma 9. Component images are outside criterion 8 (X3 R5) |
| X3 mechanism | C1–C16 on kind; managed members on Ubuntu, Rocky and Debian pulling from zot with real charts (vmagent; the GPU stack); agent memory with the probe, observability and `gpu` charts | Harbor as a member registry (validation 10 only); Restricted profile (deferred); the SelfBuilt registry path is covered only by optional step A-X |

### 12.6 Size and calendar

| Stream | Spec estimate (pd) | After §12.1 (pd) | Why it changed |
|---|---|---|---|
| X0: decisions, seams, integrators, gate | — | ≈ 16 | X0.0 2, X0.1 1, XI.5 5 (+1 for the lifecycle steps), XC.5 1, XD.6 4, XG.6 3 |
| Plan-item amendments (§12.2.4, P rows) | — | ≈ 10.5 | P0.3 0.25, P0.6 0.5, P1.1 0.75, P1.8 0.5, P2.1 1.75, P2.5 1.75, P2.11 2, P3.8 0.75, P3.C 1.5, P4.1 0.25, P4.3 0.5 |
| X1 | 150 (142 must) | ≈ 151 (143 must) | +1 for X1-19 (XK27). Cuts in order: X1-15 (8), X1-4c (4) → 139 |
| X2 | ≈ 50 | ≈ 45 | unchanged from 2026-12-11 |
| X3 | ≈ 43 | ≈ 47.25 | +3 X3-W11, +1 X3-W12 (2026-12-11); +0.25 AM-1, +0.5 AM-2/XK34, +0.5 AM-3/XK30 |
| X4 | ≈ 46 (+≈ 3 requests) | ≈ 45 still to do | X4.0 (1) done; request costs are counted in the X3 and P rows |
| **Total** | | **≈ 315** | was ≈ 278–288 on 2026-12-11 |

- **Calendar.** Batches 0–4 stay at ≈ 13–14 weeks. The X items stay off the P-item critical path: their install hooks wait for Batch 5, and their release-data merges wait for the RC cut (XD-10).
- **X1 load per batch** with 3 C-line engineers:

  | Batch | X1 load | Fit |
  |---|---|---|
  | 1 | 34 pd | fits in ≈ 3 weeks |
  | 2 | 52 pd | exactly the capacity of ≈ 3.5 weeks |
  | 3 | 35 pd must, plus X1-15 (8) | X1-15 spills into Batch 4 or is cut |
  | 4 | 6 pd | — |
  | 5–6 | 16 pd plus lab time | — |

  The critical path is X1-1 → X1-6 → X1-9/X1-13 → X1-10 → XI.5 → X1-17 → X1-18.
- **X4 load**: Batch 2 11 pd, Batch 3 4, Batch 4 21 (two E-line engineers), Batch 5 9.
- **Batch 5** takes ≈ 2–2.5 weeks. XI.5 needs ≈ 1 week. The lab sessions are serial, because of the 4-VM cap: L5-a ≈ 3 days, and L5-b ≈ 2 days per OS ≈ 6 days.
- **Batch 6** takes ≈ 1.5 weeks.
- The Checkpoint 6 gate therefore falls at **≈ 18–19 weeks**. Waiting for RFC 0004 §22.2's 15-night threshold would make it ≈ 20–21 weeks, which is not recommended (XD-11).
- **Staffing**:
  - X1: the C line, 3 engineers.
  - X3: 2 engineers from the E line.
  - X2: 2 engineers (A line + platform-ext).
  - X4: 1 E-line engineer from Batch 2 and a second from Batch 4. Accountability for X4.3, X4.7 and X1-19 sits with the C line (XK43).

### 12.7 Decisions to record in X0.0 (owner-delegated: "负责人授权编排者代定")

- **XD-1**: XK1–XK46 as resolved in §12.1.
- **XD-2**: X1 L-1…L-29 as in lc §2, with the changes of XK4/XK28 (no wrapper command; Helm 4 SDK through `matrctl hub extension install`) and XK33 (the etcd value goes through P3.8). Also XK21 (registry host entry on member nodes), XK25 (no `providers` import in hub-kernel packages; the host-agent exception) and XK27 (containerd `imports`; the `GPU` tier through X1-19).
- **XD-3**: X2 OB-1…OB-13, with two changes: OB-12's hub half becomes the normal path (XK5), and the §7 Go registration becomes rows (XK2).
- **XD-4**: X3-D1…D15, with these changes: D1 is extended by `bootstrap` (XK4), `memberSelector` (XK35) and `devBuild` (XK34); D15 counts materialized rows only (XK23); the platform values are also emitted under `global.matrspace` (XK36).
- **XD-5**: `beta.1` exposes no metrics surface. `observability.enabled` defaults to `false` in the kernel chart until XC.5, and the observability rows enter the production `components.yaml` in Batch 5 (X2.6).
- **XD-6**: Release naming:
  - `v0.3.0-beta.1` after Batch 4, unchanged (K-69);
  - `v0.3.0-beta.2` after Checkpoint 6, built from a `v0.3.0-beta.1.<n>` candidate (K-69);
  - **`v0.3.0` stays untagged until there is evidence on Alma 9 (criterion 1) and on a GPU host (criterion 4).** This follows R-1's reasoning and §0 item 1.

  Rewriting criteria 1 or 4 to fit the available lab is not recommended; it would itself need an H-11 decision.
- **XD-7** (satisfied 2026-12-11): the X4 spec exists. X4 items sit in Batches 2–5 (§12.3).
- **XD-8** (satisfied 2026-12-12): the X1 spec is complete. Its items replace the lanes. Any X1 file outside §12.3 needs an amendment to this section.
- **XD-9**: X4 GX-1…GX-15 as in gpu §2, with three changes: the preflight contract is X1's (XK26); AM-4 is taken by P2.11, with the fallback moved to X1-10 in Batch 4 (XK31); and the C line is accountable for the GPU host work, per RFC 0004 §19 (XK43). The GX-13 verdict rule is pre-registered and is not reinterpreted after results are seen.
- **XD-10**: In Batch 4, X items that add release data merge only after the Checkpoint-4 RC commit is fixed. `beta.1` therefore equals what was tested.
- **XD-11**: Checkpoint 6 does not wait for RFC 0004 §22.2's threshold of 5 consecutive green nights per OS. The gate report states the nights reached per OS and per path. "Criterion 1 met on three OS" is claimed only once the threshold is reached, which may come after `beta.2`. Lowering the threshold is not recommended (H-11).
