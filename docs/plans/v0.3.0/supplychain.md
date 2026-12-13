# Implementation spec — Supply chain for v0.3.0 (signing, SBOM, version manifest, mirror, built-in registry)

| | |
|---|---|
| Milestone | v0.3.0 = phase-one exit (design 11.4 "阶段一") |
| Exit criteria owned here | **5** (one command mirrors all artifacts incl. host binaries and offline OS repo to another registry; offline signature verification passes), **8** (hub down → self-built cluster system Pods never need an image pull), **9** (install & ops docs packaged with the version) |
| Also unblocks | 1 (host artifacts + osrepo served by the hub registry to host agents), follow-ups #4 (built-in registry) and #6 (signing + SBOM) and #13 (upstream binary notices) of decisions-2026-12-10 |
| Normative sources | design 4.10, 10.3 ("离线制品校验"), 10.4, 10.5, 10.6, 11.3 F-line, 11.4; RFC 0003 §3.1–3.2, §4.1–4.6, §12.4, §14.1, §17 (validation 10); RFC 0004 §5.4, §5.5, §7.1–7.4, §17.2, §22.1; RFC 0002 §4.3, §7.3; validation 10 report (§5–7); decisions H-6, C-3, G-2, T-1, T-2, R-3, R-6, R-8 |
| Starting point | v0.3.0-alpha.1 (`hack/release/*`): docker-archive tars + plain binaries, unsigned in-package `SHA256SUMS` as the only check, `ctr import` without pin label, no registry, `matrctl mirror` / `ext mirror` are placeholders |
| Upstream facts re-checked 2026-12-10 (Go module proxy `.info`/`.mod`) | sigstore-go v1.4.1 (2026-11-22, `go 1.27.0`); v1.3.0 (`go 1.25.8`); oras-go v2.7.1 (2026-12-08, `go 1.26.0`); zot v2.1.24 (2026-12-06); syft v1.57.2 (2026-11-16); cosign v3.1.6; containerd v2.3.8 `client/import.go` + `cmd/ctr/commands/images/import.go` (naming via `io.containerd.image.name`, `--label`, `--local`, stdin `-`); oras-go v2.7.1 `content/oci` (`Tag` accepts any non-empty reference) ; sigstore-go v1.4.1 `ExpiringKey.ValidAtTime` (zero start/end = unbounded); zot v2.1.24 `examples/` (`accessControl`, `retention.deleteReferrers/deleteUntagged`, htpasswd) |

Everything marked **[decide]** is a choice this spec recommends; per the owner's standing delegation it is recorded as "负责人授权编排者代定" in the next decisions file (proposed IDs SC-1…SC-11, §2). Facts/resources that only the owner can provide are listed as follow-ups, not invented.

---

## 0. Minimal subset in one page

v0.3.0 ships, for linux/amd64 only:

1. **Two keys, no transparency log** (SC-1): an offline **project root key** (ECDSA P-256) signs only the *release manifest* and the `SHA256SUMS` files; a **release artifact key** (ECDSA P-256) signs every OCI artifact (cosign v3 bundle referrer, DSSE in-toto, predicate `https://sigstore.dev/cosign/sign/v1`). Root public keys are compiled into `matrctl` and `matr-hostagent` (`go:embed`), fingerprints published out-of-band. Verification = sigstore-go, `WithCurrentTime()` with *unbounded* keys (release verification never expires — design 4.10 "供应链不可撤回").
2. **Signed release manifest** (`release.matrspace.com/v1alpha1 ReleaseManifest`, JSON) stored as an OCI artifact `<prefix>/release/manifest:<version>`; lists every artifact digest (images, charts, host binaries, system image pack, host agent, osrepo, tools, installer, docs, licenses), SBOM digests, the version tuple (10.4), package list (4.10 naming) and the trust/policy lists the RFCs require (populated where they exist in v0.3).
3. **Every package is an OCI image layout** (`oci/` dir, one shared blob store, ref names `<repo>:<tag>`); outer files `matrspace-base-v0.3.0-amd64.tar`, `matrspace-osrepo-<distro><minor>-v0.3.0-amd64.tar` (+gpu if E-line releases it) per 4.10 naming. Install reads everything from `oci/` through `matrctl`, verifying against the signed manifest.
4. **SBOM**: syft v1.57.2 at *build* time, SPDX 2.3 JSON, one per image / host-binary set / own binary / osrepo, pushed as OCI referrers (`artifactType: application/spdx+json`); digests listed in the signed manifest. Nothing is generated at install; install/verify only checks presence and digests (offline).
5. **`matrctl mirror push`** — one command copies all packages (base + every osrepo + gpu) from package dirs or a registry to any registry (or an OCI layout), digest-preserving, with all referrers (signatures, SBOMs), writing fallback tags when the target has no Referrers API (validation 10 algorithm, ported from `spike/10-oci-signing`). **`matrctl mirror verify`** — offline: root-signed manifest → per-artifact digest graph (deep re-hash) → artifact signatures → SBOM presence → completeness per package. **`matrctl ext mirror`** minimal form (RFC 0003 §14.1) shares the copy code.
6. **Built-in registry**: zot v2.1.24 as systemd `matr-registry` on the hub host (registry long-term form **(a)**, SC-7), TLS, htpasswd (`matr-import` rw on `matrspace/**`, `matr-reader` ro), retention never deletes platform content. `install.sh` populates it with `matrctl mirror push` (the criterion-5 code path runs at every install).
7. **Criterion 8**: every system image is imported into containerd with label `io.cri-containerd.pinned=pinned` under its canonical name; system workloads reference canonical name (+digest) with `IfNotPresent`; a verifier asserts it. Hub-side proof now; member-cluster proof when criterion 1 (host agent `StageArtifacts`) lands — the host agent uses the same `hostops.ImportImages`.
8. **Docs** (criterion 9): new supply-chain/mirror/registry pages, packaged in `docs/` *and* as the `docs:<version>` artifact (so they travel with a mirror), with an automated offline-readability check.

Deferred (details §18): arm64; K8s 1.35 host set + kube-proxy image (RFC 0004 §7.1, needed only for phase-2 upgrades); `matrctl mirror export` to a full offline package, resume of partial blobs, catalog-driven `ext mirror`, auto-verify after ext mirror (RFC 0003 §14.1 phase 2); per-cluster node pull credentials and containerd mirror config for extension/business images; zot sync between hub control-plane nodes; HSM/KMS keys; upstream keyless signature verification at fetch; SLSA provenance; version-manifest API (10.3, phase 2); TrustRoot/Catalog `matrspace` objects (CRD specs are still empty).

---

## 1. Gaps in the current code and contradictions with the RFCs (flagged)

| # | Where | RFC / design says | Code says | Resolution in this spec |
|---|---|---|---|---|
| C1 | `go.mod` `go 1.26.0`, `hack/release/versions.env` `GO_VERSION=1.26.1`, CI `GOTOOLCHAIN: local` with 1.26.1 | decision C-3 / design 7.5: go1.27.4; validation 10 §7: sigstore-go v1.4.x needs Go 1.27.0 | still 1.26 ("Go 升到 1.27 的仓库与 CI 改动另做", 13.1 #36) | **Prereq SC-W01**: bump to `go 1.27.0` + toolchain go1.27.4 (other v0.3.0 areas — authelia, remotedialer — need it too). If the bump slips, pin **sigstore-go v1.3.0** (validation 10 §5.7: identical results; `pkg/verify/errors.go` value→pointer error types — use `errors.As` against both) and move to v1.4.1 with the bump. |
| C2 | `hack/release/build.sh` names `matrspace-<ver>-linux-amd64.tar.gz` | 4.10: `matrspace-<类别>[-<变体>]-<平台版本>-<架构>` | alpha naming | v0.3.0 uses `matrspace-base-v0.3.0-amd64` etc. |
| C3 | package contents `images/*.tar` (docker save), `k8s/`, `charts/` plain | 4.10 "包内以 OCI layout 存放制品"; RFC 0004 §7.1/§7.2 host artifacts as OCI artifacts with platform artifactTypes | plain files | single OCI layout `oci/` (§8) |
| C4 | `install.sh` step 1 `sha256sum -c SHA256SUMS` (file inside the package) | 4.10 "验签公钥不取自被校验的包"; 10.3 "离线包自带签名与 SBOM，安装前校验" | anchor is the package itself | root-signed manifest + root-signed inner/outer `SHA256SUMS`, root key compiled into `matrctl`, fingerprint check (§3.4, §13) |
| C5 | `install.sh import_images`: `ctr images import` without labels | RFC 0004 §7.4 / App. A #22: system images get `io.cri-containerd.pinned=pinned` | not pinned → kubelet image GC may delete them → criterion 8 fails under disk pressure | `hostops.ImportImages` with pin label (§14) |
| C6 | `install.sh images push` via docker/podman/nerdctl, 3 kernel images only | 4.10 acceptance 1: "签名、SBOM 与关联制品随镜像一并到达" | drops referrers, misses upstream images/charts/host artifacts | replaced by `matrctl mirror push` (alias kept) |
| C7 | `cmd/matrctl/commands.go`: `mirror`, `ext mirror` placeholders; `mirror` help says "或导出为离线包" | RFC 0003 §14.1: `ext mirror` minimal form + shared copy code in phase 1 (F-line) | not implemented | implemented; `export` deferred, `--to oci-layout:` covers the layout export validated in validation 10 |
| C8 | `hack/release/images.lock` records multi-arch **index** digests, but `docker save --platform linux/amd64` stores only the amd64 manifest | 4.10 "制品按 digest 校验" | the pinned digest is not the stored object | lock gains a platform-manifest digest column; manifest records both (§9.2) |
| C9 | charts installed by tag (`global.imageRegistry=registry.matrspace.invalid/matrspace`, `image.digest` empty) | 4.10 digests; RFC 0003 §12.3 rule 4 (digest form for future-extension components) | tags | install sets `image.digest` from the signed manifest for every MatrSpace image (§13) |
| C10 | alpha ships only K8s 1.36 binaries/images, no kube-proxy image | RFC 0004 §7.1: base carries 1.36 **and** 1.35 sets + kube-proxy image (T-1 consequence) | — | **[decide] SC-9**: v0.3.0 ships 1.36 only; 1.35 set + kube-proxy image move to v0.6 with the upgrade path (RFC 0004 §7.1 itself says the kube-proxy need arises only on cross-minor rollout; phase-1 install/scale never rewrites kubeadm-config). Record as deviation; update RFC 0004 §7.1 via the H-11 procedure. |
| C11 | `hack/images/Dockerfile` TODO; Makefile builds single-arch | 4.10 "自有二进制与镜像从第一天起 amd64 / arm64 双架构" | amd64 only (R-3) | **[decide]** keep amd64-only in v0.3.0 (no exit criterion needs arm64; 7.4 no arm64 commitment); arm64 to v0.6. Deviation recorded. |
| C12 | `internal/pki` signs the ingress cert directly with the root CA | RFC 0002 §4.3 / design 4.6: registry cert from the **server intermediate CA**, Secret `matr-pki-server/matr-registry-tls`, 1 y | no intermediates (follow-up #4, PKI spec) | `matrctl pki registry-cert` signs with the server intermediate if present, else the alpha root CA; same output contract (§12.3) |
| C13 | RFC 0004 §7.2 names `…host.binaries.v1+tar`, `…host.images.v1+oci-layout` ("示意，具体名字随离线包流水线定（F 线）") | — | — | final names in §4.2 (system image pack = OCI **index** with children in the same repo, no tarball-in-a-blob — dedups with the images); write back into 4.10/RFC 0004 §7.2 |
| C14 | RFC 0004 §17.2 order: verify → preflight → PKI → registry → containerd → kubeadm | install.sh: containerd → kubeadm → kernel | — | new install.sh follows the RFC order (§13) |
| C15 | `api/extension/v1alpha1/trustroot_types.go` spec is empty | RFC 0004 §17.2 step 8 pre-provisions TrustRoot/Catalog `matrspace` "阶段一的内核已带这两个 CRD 时" | CRD has no fields | not written in v0.3.0 (allowed: "还不带时，改由阶段二的内核升级流程"); verified manifest is recorded on disk + ConfigMap `matr-platform/matr-release` as the phase-2 input |
| C16 | design 1.8 "社区通道（公共仓库）" | — | no public OCI registry; GitHub Release only | publishing to a public registry is a new external action → **owner decision** (follow-up F-3). `mirror push --from <registry>` works once it exists. |
| C17 | RFC 0003 §12.4 base contains "系统扩展的扩展包；Catalog `matrspace` 的目录索引" | — | no extension framework in phase 1 | manifest/pipeline accept `kind: extension` (OCI index, RFC 0003 §3.1) — content depends on the lifecycle spec; catalog index deferred to v0.6 |
| C18 | RFC 0003 §4.2/§4.5: `keys[].notAfter` blocks new installs after expiry (`WithCurrentTime`) | design 4.10: mirrored releases stay installable/verifiable forever | — | not a contradiction but two policies: **release verification** ignores validity windows (unbounded keys); **extension TrustRoot `matrspace`** (phase 2) applies `notBefore/notAfter` copied from the manifest's `signers` entry (§3.5) |

---

## 2. Decisions to record (SC-1 … SC-11)

| ID | Decision (recommended) | Rejected options |
|---|---|---|
| SC-1 | Key model: (1) project root key `matrspace-root-2026`, ECDSA P-256, offline, signs only release manifests + `SHA256SUMS`; (2) release artifact key `matrspace-release-2026`, ECDSA P-256, signs every OCI artifact and is the public key of TrustRoot `matrspace` (RFC 0003 §4.2). No Rekor/Fulcio/TSA (RFC 0003 §4.5, validation 10 §5.6). Key files in cosign's encrypted format (`ENCRYPTED SIGSTORE PRIVATE KEY`, scrypt+secretbox via `go-securesystemslib/encrypted`) so `cosign` can use them as a fallback signer. | Root signs everything (root used ~50×/release, larger blast radius); keyless (needs network at verify, TUF root); Ed25519 (fine in sigstore-go but zot imagetrust/cosign interop for P-256 is the validated path) |
| SC-2 | Signature formats: OCI = cosign v3 bundle referrer exactly as validation 10 (DSSE in-toto, predicate `https://sigstore.dev/cosign/sign/v1`, `artifactType application/vnd.dev.sigstore.bundle.v0.3+json`, empty config, one layer, annotations `dev.sigstore.bundle.content=dsse-envelope`, `dev.sigstore.bundle.predicateType=…`). Blobs (`SHA256SUMS`) = sigstore bundle with `messageSignature` (+ raw DER signature `SHA256SUMS.sig` for `openssl dgst` users). Signer = own Go code (`sigstore-go/pkg/sign`, port of spike `sign.go`) **with a mandatory cosign v3.1.6 interop test**; if interop fails, fall back to cosign CLI + `cosign signing-config create` (validation 10 §5.6). | cosign CLI as the only signer (extra tool in pipeline; `matrctl ext publish` needs a Go signer in phase 2 anyway) |
| SC-3 | Release manifest = JSON `ReleaseManifest` (schema §5) as OCI artifact `release/manifest:<version>`, root-signed referrer; "版本清单的 digest" (RFC 0004 §5.4, §5.5) = the OCI **manifest digest** of this artifact. | detached `manifest.json` + `.sig` files (second verification path; doesn't travel through registries) |
| SC-4 | Package = one OCI image layout per package (shared blob store; ref name `<repo>:<tag>`), plus a few plain files; outer `.tar` (no outer gzip: blobs already compressed, host files stored `+gzip`). | `.tar.gz` (re-compresses compressed data); one layout per repo (duplicates blobs); keeping docker-archive tars next to a layout (2× size) |
| SC-5 | Registry/layout paths and artifactTypes as §4 (finalizes RFC 0004 §7.2 "示意"); prefix default `matrspace`. | RFC 0004 §7.2 placeholder `+oci-layout` tarball for the system image pack |
| SC-6 | SBOM: syft v1.57.2 (Apache-2.0) at build time, SPDX 2.3 JSON, per artifact, as OCI referrers; digests in the signed manifest; SBOMs are not separately signed in v0.3.0 (covered by the manifest). | CycloneDX (fine, but one format suffices; SPDX aligns with RFC 0003 `license` SPDX expressions); trivy; generating at install (needs scanners on hosts; pointless offline) |
| SC-7 | Hub registry long-term form **(a)** (design 4.10 table, "阶段一内定"): zot as systemd on each hub control-plane node (v0.3.0: one); later instances kept in sync by zot sync (validation 10: sync carries children + referrers); address `<hub-address>:5000` fixed at init. | (b) in-cluster workload: needs a migration from the bootstrap systemd instance and makes the registry depend on the cluster it is supposed to bootstrap/recover |
| SC-8 | Image naming: upstream images keep canonical upstream names; own images canonical `registry.matrspace.invalid/matrspace/<name>` (kept from R-3: never resolvable on the internet). Registry mapping `<prefix>/images/<canonical host>/<path>`. System images imported under canonical names, pinned. | rewriting all images to the hub registry name (breaks criterion 8 when the hub is down unless also imported, and couples node config to the hub) |
| SC-9 | v0.3.0 base ships K8s 1.36 only (no 1.35 set, no kube-proxy image), amd64 only (C10, C11). | ship RFC 0004 §7.1 full set now (+~500 MB, unused until v0.6) |
| SC-10 | osrepo build: EL = vendor-signed RPMs + our `createrepo_c` metadata, `gpgcheck=1` with the host's vendor key; Debian/Ubuntu = vendor-signed `InRelease` + `Packages` from the archive snapshot at the freeze timestamp + only the needed `.deb`s, `signed-by=<host vendor keyring>`, `check-valid-until=no`. Both satisfy "离线软件源强制开启包签名校验" (4.10, RFC 0004 §6.2 O-04) with the **vendor's** signatures; repo metadata digests in the signed manifest. | our own key signing `Release` (adds a third key, hosts would need our apt key installed); `[trusted=yes]` (disables apt verification, violates O-04) |
| SC-11 | Anti-downgrade (4.10): semver compare (`golang.org/x/mod/semver`, prerelease < release) against the highest accepted version in a local state file; explicit `--allow-downgrade` (root, local) only. Mirror never enforces it (mirroring old versions is legitimate). | monotonic counter in the manifest (redundant with semver) |

---

## 3. Key and trust model

### 3.1 Keys

| Key | ID | Alg | Signs | Public key lives in | Validity |
|---|---|---|---|---|---|
| Project root | `matrspace-root-2026` | ECDSA P-256 / SHA-256 | `release/manifest:<v>` (referrer), inner `SHA256SUMS` of every package, outer release `SHA256SUMS` | `internal/supplychain/trust/roots/matrspace-root-2026.pub` (embedded in `matrctl`, `matr-hostagent`); fingerprint in `SECURITY.md`, website `docs/supply-chain.html`, release notes | unbounded |
| Release artifact | `matrspace-release-2026` | ECDSA P-256 / SHA-256 | every OCI artifact in the manifest (images incl. upstream ones, charts, host artifacts, tools, installer, docs, licenses, osrepo, extension packages later) | `ReleaseManifest.signers.artifacts[]` (root-signed); becomes TrustRoot `matrspace` in phase 2 (RFC 0003 §4.2, RFC 0004 §17.2 step 8) | unbounded for release verification; optional `notBefore/notAfter` fields apply only to the extension TrustRoot semantics (RFC 0003 §4.5) |

Fingerprint = `sha256:` + lowercase hex of SHA-256 over the SubjectPublicKeyInfo DER (same definition as RFC 0002 §4.3 "钉住的指纹"). Reproducible with `openssl pkey -pubin -in k.pub -outform DER | sha256sum`.

### 3.2 Ceremony (owner action; F-1 follow-up)

1. Offline machine; `go run ./hack/tools/release keygen --id matrspace-root-2026 --out <dir>` → `matrspace-root-2026.key` (encrypted, passphrase from TTY twice), `.pub`, prints fingerprint. Same for `matrspace-release-2026`.
2. Two offline copies of each encrypted key (owner custody; passphrases stored separately). **The orchestrator does not hold or invent custody** — owner provides/approves custody (facts and resources are not invented).
3. Commit `.pub` of the root to `internal/supplychain/trust/roots/`; release key `.pub` to `hack/release/keys/matrspace-release-2026.pub` (input to the manifest). Publish both fingerprints (SECURITY.md "发布签名" section, website, release notes).
4. Release builds read keys from `RELEASE_KEYS=<dir>` and passphrases from `MATR_ROOT_KEY_PASSWORD_FILE` / `MATR_RELEASE_KEY_PASSWORD_FILE` or a TTY prompt. `build.sh` refuses to sign unless the root public key derived from the private key equals one embedded root (prevents signing with a stray key).

### 3.3 Dev/CI keys

`make release-dev` generates ephemeral keys under `bin/release/dev-keys/`. Embedded roots can be extended **only** in dev builds: `internal/supplychain/trust` has `var devTrustRootsAllowed = ""` set via `-ldflags -X matrspace.com/matrspace/internal/supplychain/trust.devTrustRootsAllowed=true` by the dev Makefile path; then `--dev-trust-root <pem>` / `MATRCTL_DEV_TRUST_ROOT` is honoured (logged as a warning on every use). `build.sh` asserts `matrctl version -o json | jq .devTrustRootsAllowed == false` for release builds. Add `DevTrustRootsAllowed bool` and `TrustRoots []string` (fingerprints) to `internal/version` JSON output of `matrctl`/`matr-hostagent` (`matrctl version --trust-roots`).

### 3.4 Trust bootstrap (what the user verifies before trusting `matrctl`)

The only complete first-install path (documented in install.html, release notes): verify the downloaded `.tar` against the root-signed outer `SHA256SUMS` with a root public key obtained **independently** (repo file / website / SECURITY.md fingerprint):

- `openssl dgst -sha256 -verify matrspace-root-2026.pub -signature SHA256SUMS.sig SHA256SUMS && sha256sum -c --ignore-missing SHA256SUMS`, or
- an already-trusted `matrctl release`-era binary: `matrctl mirror verify-blob --bundle SHA256SUMS.sigstore.json SHA256SUMS` (subcommand of `mirror`, see §11), or
- cosign v3 (`cosign verify-blob --key … --bundle …` with tlog checks disabled; exact flags recorded after the interop test).

Inside the package, `matrctl hub package verify` then covers every byte (oci/ via the manifest, plain files via the root-signed inner `SHA256SUMS`) and prints the embedded root fingerprint; `install.sh --root-fingerprint sha256:<hex>` makes the comparison non-interactive, interactive runs ask for confirmation, `--yes` without it logs a warning.

### 3.5 Verification parameters (single code path, `internal/supplychain/sigverify`)

- Materials: `root.NewTrustedPublicKeyMaterial(func(string)…{ return root.NewExpiringKey(verifier, time.Time{}, time.Time{}) })`, one material per key, try each (spike `verify.go` behaviour; key hints not used for selection).
- Options: `verify.WithCurrentTime()`; policy `verify.WithArtifactDigest("sha256", subjectDigestBytes)` + `verify.WithKey()`.
- Bundle parse: `bundle.NewBundle(pb)` **without** `AllowCertificateChain()` (decision H-6). For release verification reject any non-`publicKey` verification material.
- After sigstore-go succeeds: DSSE `payloadType == application/vnd.in-toto+json`, statement `predicateType == https://sigstore.dev/cosign/sign/v1` (validation 10 §5.6: attestations by the same key otherwise pass; RFC 0003 §4.4, RFC 0002 §7.3). For `messageSignature` bundles (blobs only) the digest must equal SHA-256 of the blob.
- Referrer shape: manifest `artifactType` (or, if empty in a fallback index entry, the fetched manifest's) = sigstore bundle type; `subject.digest == subject`; exactly one layer, size ≤ 1 MiB.
- CA-type material, identity (`identities[]`, controller-side match, anchored regex), EKU codeSigning check: ported now (same package, RFC 0003 §4.2) but only used by phase-2 extension code; unit-tested now with the spike PKI fixtures.
- Errors: `ErrSignatureUnavailable` (no bundle referrer found via API, fallback tag, or layout predecessors), `ErrSignatureInvalid` (bundles found, none valid) — names match RFC 0002 §7.3 reason strings.

### 3.6 Rotation / compromise (documented, not automated in v0.3.0)

- Planned root rotation: ship a `matrctl` embedding old+new roots ≥ one minor ahead; manifests during the overlap carry two root signatures (referrers stack, RFC 0003 §4.7 "补签").
- Release key rotation: next manifest lists the new key; older releases keep verifying (their own manifest lists their key).
- Compromise: security advisory (10.5) + new `matrctl` without the compromised root. Already-mirrored releases remain verifiable by the old `matrctl` — inherent to 4.10's "不可撤回"; stated explicitly in docs.

---

## 4. Artifact model

### 4.1 Repository layout (registry `<host>/<prefix>/…`, layout ref name `<repo>:<tag>`; default prefix `matrspace`)

| Artifact kind | Repository (relative to prefix) | Tag | OCI object |
|---|---|---|---|
| `release-manifest` | `release/manifest` | `<version>` (e.g. `v0.3.0`) | image manifest, artifactType `application/vnd.matrspace.release.manifest.v1`, 1 layer `application/vnd.matrspace.release.manifest.v1+json` |
| `image` | `images/<canonical host>/<path>` e.g. `images/registry.k8s.io/kube-apiserver`, `images/quay.io/cilium/cilium`, `images/registry.matrspace.invalid/matrspace/matr-apiserver` | upstream tag / `<version>` | the **linux/amd64 platform manifest** (upstream digest unchanged) |
| `host-images` (system image pack, per K8s version) | `host/images` | `<version>-<k8s>-<arch>` e.g. `v0.3.0-v1.36.8-amd64` | OCI **index**, artifactType `application/vnd.matrspace.host.images.v1`; `manifests[]` = the member-system image manifests (children stored in the same repo), each with annotation `io.containerd.image.name=<canonical ref>` |
| `host-binaries` | `host/binaries` | `<k8s>-<arch>` e.g. `v1.36.8-amd64` | image manifest, artifactType `application/vnd.matrspace.host.binaries.v1`, empty config, one layer per file: kubeadm, kubelet, kubectl (`application/vnd.matrspace.host.file.v1+gzip`), `containerd.tar.gz`, `cni-plugins.tgz`, `crictl.tar.gz`, `etcd.tar.gz`(etcdctl/etcdutl; RFC 0004 §7.1) (`application/vnd.matrspace.host.archive.v1.tar+gzip`), runc (`…host.file.v1+gzip`) |
| `host-agent` | `host/agent` | `<version>-<arch>` | as above: `matr-hostagent` (+ `install-hostagent.sh` when the lifecycle spec provides it) |
| `osrepo` | `host/osrepo` | `<distro><minor>-<version>-<arch>` e.g. `rocky9.7-v0.3.0-amd64`, `ubuntu24.04-v0.3.0-amd64`, `debian13-v0.3.0-amd64` | image manifest, artifactType `application/vnd.matrspace.host.osrepo.v1`, 1 layer `application/vnd.matrspace.host.osrepo.v1.tar+gzip` |
| `tool` | `tools/matrctl`, `tools/helm`, `tools/zot` | `<tool version>-<arch>` | image manifest, artifactType `application/vnd.matrspace.tool.v1`, 1 file layer |
| `chart` | `charts/<chart name>` (`matrspace`, `matr-agent`, `cilium`, + other specs' charts) | chart version (no `v`) | standard Helm OCI (`application/vnd.cncf.helm.config.v1+json`, `application/vnd.cncf.helm.chart.content.v1.tar+gzip`) — `helm pull oci://<host>/<prefix>/charts/matrspace --version 0.3.0` works (repo basename = chart name) |
| `installer` | `installer` | `<version>-<arch>` | 1 layer `application/vnd.matrspace.installer.v1.tar+gzip`: `install.sh`, `uninstall.sh`, `systemd/`, `manifests/crds/`, `manifests/cilium-values.yaml`, `tools/smoke-hub.sh`, `README.md`, `VERSION`, `versions.env` |
| `docs` | `docs` | `<version>` | 1 layer `application/vnd.matrspace.docs.v1.tar+gzip` (static site, = plain `docs/`) |
| `licenses` | `licenses` | `<version>-<arch>` | layers `application/vnd.matrspace.licenses.v1.tar+gzip` (`licenses/`) and same type for `sources/` (runc + libseccomp sources, R-8) |
| `extension` (when other specs ship one, e.g. `cluster-lifecycle`) | `extensions/<name>` | extension version | RFC 0003 §3.1 index |
| referrers | same repo as subject | none (fallback tag `sha256-<hex>` only on registries without Referrers API) | signatures: §3.5; SBOMs: §7 |

Common annotations on every artifact we build: `org.opencontainers.image.created=<SOURCE_DATE_EPOCH RFC3339>`, `org.opencontainers.image.version`, `org.opencontainers.image.source=https://github.com/Matr-Space/matrspace`, `org.opencontainers.image.revision=<commit>`; file layers: `org.opencontainers.image.title=<file name>`, `com.matrspace.file.mode=0755`, `com.matrspace.file.uncompressed-size=<bytes>` (extraction bomb guard).

### 4.2 Constants (Go, `internal/supplychain/oci/types.go`)

```go
const (
    ArtifactTypeReleaseManifest = "application/vnd.matrspace.release.manifest.v1"
    MediaTypeReleaseManifest    = "application/vnd.matrspace.release.manifest.v1+json"
    ArtifactTypeHostImages      = "application/vnd.matrspace.host.images.v1"
    ArtifactTypeHostBinaries    = "application/vnd.matrspace.host.binaries.v1"
    ArtifactTypeHostAgent       = "application/vnd.matrspace.host.agent.v1"
    ArtifactTypeOSRepo          = "application/vnd.matrspace.host.osrepo.v1"
    MediaTypeOSRepoLayer        = "application/vnd.matrspace.host.osrepo.v1.tar+gzip"
    MediaTypeHostFileGzip       = "application/vnd.matrspace.host.file.v1+gzip"
    MediaTypeHostArchive        = "application/vnd.matrspace.host.archive.v1.tar+gzip"
    ArtifactTypeTool            = "application/vnd.matrspace.tool.v1"
    ArtifactTypeInstaller       = "application/vnd.matrspace.installer.v1"
    MediaTypeInstallerLayer     = "application/vnd.matrspace.installer.v1.tar+gzip"
    ArtifactTypeDocs            = "application/vnd.matrspace.docs.v1"
    MediaTypeDocsLayer          = "application/vnd.matrspace.docs.v1.tar+gzip"
    ArtifactTypeLicenses        = "application/vnd.matrspace.licenses.v1"
    MediaTypeLicensesLayer      = "application/vnd.matrspace.licenses.v1.tar+gzip"
    ArtifactTypeSigstoreBundle  = "application/vnd.dev.sigstore.bundle.v0.3+json"
    ArtifactTypeSPDX            = "application/spdx+json"
    MediaTypeSPDX               = "application/spdx+json"
    MediaTypeHelmConfig         = "application/vnd.cncf.helm.config.v1+json"
    MediaTypeHelmChart          = "application/vnd.cncf.helm.chart.content.v1.tar+gzip"
    MediaTypeEmpty              = "application/vnd.oci.empty.v1+json"
    CosignSignPredicateType     = "https://sigstore.dev/cosign/sign/v1"
    AnnotationContainerdName    = "io.containerd.image.name"
    AnnotationFileMode          = "com.matrspace.file.mode"
    AnnotationUncompressedSize  = "com.matrspace.file.uncompressed-size"
    AnnotationSBOMScope         = "com.matrspace.sbom.scope" // image | console-npm | host-files | osrepo
    LabelPinned                 = "io.cri-containerd.pinned=pinned"
)
var FallbackTagRE = regexp.MustCompile(`^sha256-[0-9a-f]{64}$`) // from spike repo.go
```
Extension constants (`application/vnd.matrspace.extension.v1`, parts, catalog) are ported verbatim from spike `types.go` for `ext mirror` tests.

### 4.3 Image naming and roles

`images.lock` (C8) becomes 5 columns: `<canonical ref> <index digest> <linux/amd64 manifest digest> <package> <roles>`; roles ⊆ {`hub-system`, `member-system`, `hub-extension:<name>`}:

- `hub-system` = imported into containerd on hub nodes at install: kube-apiserver, kube-controller-manager, kube-scheduler, etcd, coredns, pause, cilium, operator-generic, cilium-envoy, matr-apiserver, matr-controller-manager.
- `member-system` = members of `host/images:<v>-<k8s>-<arch>`: control plane ×3, etcd, coredns, pause, cilium ×3, matr-agent, kube-vip (if the lifecycle spec adds it; RFC 0004 §9.3).
- `hub-extension:cluster-lifecycle` (lifecycle spec adds rows): pulled from the hub registry by digest (RFC 0003 §12.3 rule 4) with the reader pull secret (§12.5); also pinned-imported on hub nodes when the lifecycle spec wants them to survive registry outages (recommended).

The fetch step verifies that `<platform digest>` is listed under `<index digest>` with platform `linux/amd64`.

---

## 5. Release manifest

### 5.1 Go types (`internal/supplychain/manifest/types.go`)

```go
const (
    APIVersion = "release.matrspace.com/v1alpha1"
    Kind       = "ReleaseManifest"
)

type Manifest struct {
    APIVersion string     `json:"apiVersion"`
    Kind       string     `json:"kind"`
    Version    string     `json:"version"`  // semver with "v", e.g. v0.3.0, v0.3.0-rc.1
    Commit     string     `json:"commit"`   // 40 hex; "-dirty" forbidden in signed releases
    Created    string     `json:"created"`  // RFC3339 UTC = SOURCE_DATE_EPOCH
    Channel    string     `json:"channel"`  // "community" (design 1.8); "subscription" reserved
    Tuple      map[string]string `json:"tuple"` // version tuple (10.4); keys below; json sorts map keys
    Signers    Signers    `json:"signers"`
    Packages   []Package  `json:"packages"`
    Artifacts  []Artifact `json:"artifacts"`
    Policy     Policy     `json:"policy"`
}
type Signers struct{ Artifacts []PublicKey `json:"artifacts"` }
type PublicKey struct {
    ID          string     `json:"id"`          // matrspace-release-2026
    Algorithm   string     `json:"algorithm"`   // ecdsa-p256-sha256
    PEM         string     `json:"pem"`
    Fingerprint string     `json:"fingerprint"` // sha256:<hex SPKI>
    Uses        []string   `json:"uses"`        // ["artifacts","extensions"]
    NotBefore   *time.Time `json:"notBefore,omitempty"` // extension TrustRoot only (RFC 0003 §4.5)
    NotAfter    *time.Time `json:"notAfter,omitempty"`
}
type Package struct {
    Name     string `json:"name"`              // matrspace-base-v0.3.0-amd64
    Category string `json:"category"`          // base | osrepo | gpu | extensions | model(reserved)
    Variant  string `json:"variant,omitempty"` // rocky9.7
    Arch     string `json:"arch"`              // amd64
    Required bool   `json:"required"`          // base: true
}
type Artifact struct {
    Name         string   `json:"name"`         // unique: "image/kube-apiserver", "host-binaries/v1.36.8", "chart/matrspace", "osrepo/rocky9.7"
    Kind         string   `json:"kind"`         // release-manifest excluded; image|host-images|host-binaries|host-agent|osrepo|tool|chart|installer|docs|licenses|extension
    Package      string   `json:"package"`
    Repository   string   `json:"repository"`   // relative to prefix
    Tag          string   `json:"tag"`
    Digest       string   `json:"digest"`
    MediaType    string   `json:"mediaType"`
    ArtifactType string   `json:"artifactType,omitempty"`
    Size         int64    `json:"size"`
    Platform     string   `json:"platform,omitempty"` // linux/amd64
    Roles        []string `json:"roles,omitempty"`
    Image        *ImageInfo      `json:"image,omitempty"`
    HostImages   *HostImagesInfo `json:"hostImages,omitempty"`
    OSRepo       *OSRepoInfo     `json:"osrepo,omitempty"`
    SBOMs        []SBOMRef       `json:"sboms,omitempty"`
}
type ImageInfo struct {
    Canonical           string `json:"canonical"`                     // registry.k8s.io/kube-apiserver:v1.36.8
    UpstreamIndexDigest string `json:"upstreamIndexDigest,omitempty"` // provenance (images.lock col 2)
}
type HostImagesInfo struct {
    Kubernetes string   `json:"kubernetes"` // v1.36.8
    Images     []string `json:"images"`     // artifact names, each must be kind=image with role member-system
}
type OSRepoInfo struct {
    Distro    string       `json:"distro"`    // ubuntu | debian | rocky | almalinux
    VersionID string       `json:"versionID"` // 24.04 | 13 | 9.7
    Format    string       `json:"format"`    // deb | rpm
    Metadata  []FileDigest `json:"metadata"`  // repodata/repomd.xml or dists/<suite>/InRelease, sha256
    VendorKeyring string   `json:"vendorKeyring"` // host path used for signature checks, e.g. /etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky-9
    Packages  []string     `json:"packages"`  // name=version list, for O-03 matching and humans
}
type FileDigest struct{ Path, Digest string }
type SBOMRef struct {
    Digest string `json:"digest"` // referrer manifest digest (subject = artifact digest)
    Format string `json:"format"` // spdx-json@2.3
    Scope  string `json:"scope"`  // image | console-npm | host-files | osrepo
}
type Policy struct { // fields the RFCs require the signed version manifest to carry (4.10; RFC 0003 §3.8, §12.1; RFC 0001 §14; RFC 0004 §17.7)
    FirstPartyExtensionNames []string          `json:"firstPartyExtensionNames"` // v0.3.0: ["cluster-lifecycle"] (+ names other specs reserve)
    ProtectedNamespaces      []string          `json:"protectedNamespaces"`      // RFC 0001 §14 table, "扩展可否点名 = 否" rows
    SystemExtensions         []json.RawMessage `json:"systemExtensions"`         // v0.3.0: [] (exceptions/instance lists arrive with the phase-2 extension controller; schema owned by RFC 0003 §12.1 / RFC 0004 §17.7)
}
```

Tuple keys (from `versions.env`, re-picked at the freeze date per G-2; alpha values only as the starting point): `kubernetes`, `containerd`, `runc`, `cniPlugins`, `crictl`, `etcd`, `coredns`, `pause`, `cilium`, `helm`, `zot`, `go`, plus keys owned by other specs when they add components (`clusterAPI`, `certManager`, `kubeVIP`, `gpuOperator`, `hami`). The website/release notes render the tuple table from the manifest (`hack/tools/release tuple-md`) — 10.4 "版本元组与兼容矩阵随每个版本对所有人公开".

### 5.2 Validation (`manifest.Validate`, strict JSON decode with `DisallowUnknownFields`)

- exact apiVersion/kind; `semver.IsValid(Version)`; commit 40 hex.
- artifacts: unique `Name`; unique (`Repository`,`Tag`); `Digest` `^sha256:[0-9a-f]{64}$`; `Repository` matches distribution-spec path grammar; `Package` ∈ packages; exactly one `base` package with `Required`.
- `image` ⇒ `Image.Canonical` non-empty and its tag == `Tag`; `host-images` ⇒ each referenced name exists with role `member-system`; `osrepo` ⇒ `OSRepo` set and package category `osrepo` whose variant == `<distro><versionID>`.
- SBOM required for kinds `image`, `host-binaries`, `host-agent`, `tool`, `osrepo`; optional for others.
- `Signers.Artifacts` non-empty; every PEM parses as ECDSA P-256; fingerprint matches.
- size cap of the manifest layer: 4 MiB.

### 5.3 Example (abridged)

```json
{
  "apiVersion": "release.matrspace.com/v1alpha1", "kind": "ReleaseManifest",
  "version": "v0.3.0", "commit": "<40hex>", "created": "2027-02-..T..Z", "channel": "community",
  "tuple": {"kubernetes": "v1.36.x", "containerd": "2.3.x", "cilium": "1.20.x", "zot": "v2.1.24", "go": "1.27.4", "...": "..."},
  "signers": {"artifacts": [{"id": "matrspace-release-2026", "algorithm": "ecdsa-p256-sha256",
     "pem": "-----BEGIN PUBLIC KEY-----...", "fingerprint": "sha256:...", "uses": ["artifacts", "extensions"]}]},
  "packages": [
    {"name": "matrspace-base-v0.3.0-amd64", "category": "base", "arch": "amd64", "required": true},
    {"name": "matrspace-osrepo-rocky9.7-v0.3.0-amd64", "category": "osrepo", "variant": "rocky9.7", "arch": "amd64", "required": false}],
  "artifacts": [
    {"name": "image/kube-apiserver", "kind": "image", "package": "matrspace-base-v0.3.0-amd64",
     "repository": "images/registry.k8s.io/kube-apiserver", "tag": "v1.36.x",
     "digest": "sha256:<amd64 manifest>", "mediaType": "application/vnd.oci.image.manifest.v1+json", "size": 2187,
     "platform": "linux/amd64", "roles": ["hub-system", "member-system"],
     "image": {"canonical": "registry.k8s.io/kube-apiserver:v1.36.x", "upstreamIndexDigest": "sha256:<index>"},
     "sboms": [{"digest": "sha256:...", "format": "spdx-json@2.3", "scope": "image"}]},
    {"name": "host-images/v1.36.x", "kind": "host-images", "repository": "host/images", "tag": "v0.3.0-v1.36.x-amd64", "...": "...",
     "hostImages": {"kubernetes": "v1.36.x", "images": ["image/kube-apiserver", "image/pause", "image/matr-agent", "..."]}},
    {"name": "osrepo/rocky9.7", "kind": "osrepo", "package": "matrspace-osrepo-rocky9.7-v0.3.0-amd64",
     "repository": "host/osrepo", "tag": "rocky9.7-v0.3.0-amd64", "...": "...",
     "osrepo": {"distro": "rocky", "versionID": "9.7", "format": "rpm",
       "metadata": [{"path": "repodata/repomd.xml", "digest": "sha256:..."}],
       "vendorKeyring": "/etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky-9", "packages": ["chrony-..."]}}],
  "policy": {"firstPartyExtensionNames": ["cluster-lifecycle"], "protectedNamespaces": ["matr-platform", "matr-keys", "..."], "systemExtensions": []}
}
```

### 5.4 Loading (`manifest.LoadVerified`)

```go
func LoadVerified(ctx context.Context, ep oci.Endpoint, ref string /* tag or sha256:… */, roots []trust.PublicKey) (*Manifest, ocispec.Descriptor, error)
```
1. Resolve `release/manifest:<ref>` (or by digest). Require image-manifest media type, `artifactType == ArtifactTypeReleaseManifest`, one layer of `MediaTypeReleaseManifest`.
2. `oci.Discover` referrers (API → fallback tag → layout predecessors, results merged, spike `repo.go`), verify with **root** materials (§3.5). Fail → `ErrSignatureUnavailable` / `ErrSignatureInvalid`.
3. Fetch layer (oras verifies digest+size), strict decode, `Validate`.

### 5.5 Anti-downgrade (`manifest.CheckDowngrade`)

State files: hub host `/var/lib/matrspace/release-state.json` (`{"highestVersion","manifestDigest","acceptedAt"}`, 0600 root), host agent: its own state file (RFC 0004 §5.8; the C-line embeds the same struct). Rule: `semver.Compare(new, highest) >= 0` passes (equal = reinstall); lower fails unless `--allow-downgrade` given locally (4.10: "管理员显式放行…以本地命令执行"). Hosts installed with alpha.1 have no state → treated as none. `mirror push/verify` never check it.

---

## 6. Signatures — producer side (`internal/supplychain/sign`, port of spike `internal/oci/sign.go`)

```go
type Signer interface{ crypto.Signer }                       // loaded key
func LoadKey(path string, passphrase []byte) (*Keypair, error) // cosign encrypted PEM (ENCRYPTED SIGSTORE PRIVATE KEY) or unencrypted PKCS#8 (dev only)
func GenerateKey(id string, passphrase []byte) (privPEM, pubPEM []byte, fingerprint string, err error)
// SignArtifact signs subject (any manifest/index in repo) and pushes the referrer into target; returns the referrer descriptor.
func SignArtifact(ctx context.Context, target oras.Target, subject ocispec.Descriptor, kp *Keypair) (ocispec.Descriptor, error)
// SignBlob returns a sigstore bundle (messageSignature) and the raw DER signature.
func SignBlob(data []byte, kp *Keypair) (bundleJSON, derSig []byte, err error)
```
`SignArtifact` = spike `SignIndex` generalized: in-toto Statement v1 `{"_type":"https://in-toto.io/Statement/v1","subject":[{"digest":{"sha256":<subject hex>}}],"predicateType":CosignSignPredicateType,"predicate":{}}` → `sign.Bundle(&sign.DSSEData{Data: stmt, PayloadType: "application/vnd.in-toto+json"}, kp, sign.BundleOptions{})` (no Fulcio/Rekor/TSA providers) → `protojson.Marshal` → referrer manifest as in §3.5 / SC-2 (title annotation `sha256-<layer hex>.sigstore.json`, `org.opencontainers.image.created` from `SOURCE_DATE_EPOCH`). Keypair hint = base64(SHA-256(SPKI)) (spike `loadKeypair`).

Interop test (CI, mandatory): cosign v3.1.6 verifies our referrer on a zot instance; our verifier accepts a cosign-v3.1.6-produced signature made with `--signing-config` without services (validation 10 §5.6 recipe). If either direction fails, switch the pipeline signer to cosign CLI (SC-2 fallback) and keep the Go signer behind `matrctl ext publish` work in v0.6.

---

## 7. SBOM

| Subject | How (build time) | Scope annotation |
|---|---|---|
| every `image` artifact (upstream + own) | export the single image to a temp OCI layout (oras copy), `syft scan oci-dir:<tmp> -o spdx-json@2.3=<f> --source-name <canonical repo> --source-version <tag>` | `image` |
| `matr-apiserver` (extra) | `syft scan dir:console --select-catalogers +javascript -o spdx-json@2.3` over `pnpm-lock.yaml` (the built bundle carries no package metadata) | `console-npm` |
| `host-binaries`, `host-agent`, `tool/*` | stage files to a temp dir (archives extracted), `syft scan dir:<tmp>` (Go build-info cataloger finds modules; static C libs in runc are covered by `licenses/SOURCES.md`, not by the SBOM — documented limitation) | `host-files` |
| `osrepo/*` | `syft scan dir:<repo dir>` (rpm archive cataloger); for `.deb` archives, if syft yields no packages, `hack/tools/release osrepo-sbom` writes SPDX from the `Packages` stanzas (name, version, arch, SHA256, Homepage) | `osrepo` |

Environment: `SYFT_CHECK_FOR_APP_UPDATE=false`; no enrichment flags (no network lookups). Pin `SYFT_VERSION=v1.57.2` in `versions.env`; release tarball + checksum per build-host platform in `upstream.sha256` (fetched by `fetch-upstream.sh`, not redistributed).

Attach: referrer manifest `artifactType: application/spdx+json`, empty config, one layer `application/spdx+json` (title `<name>.spdx.json`), `subject` = artifact; annotation `com.matrspace.sbom.scope`. Its digest goes into `Artifact.SBOMs`. Release page additionally gets `matrspace-sbom-v0.3.0.tar` (all SPDX files, named by artifact) for humans/scanners (10.5 "每个发布附 SBOM"). `matrctl mirror verify --sbom-out <dir>` extracts SBOMs from any registry/layout offline.

Not in v0.3.0: CycloneDX, VEX/CSAF, SBOM attestations (signed DSSE) — integrity is via the root-signed manifest.

---

## 8. Package format

```
matrspace-base-v0.3.0-amd64/
  install.sh  uninstall.sh  README.md  VERSION  LICENSE
  bin/matrctl                     # plain copy; must equal tools/matrctl file in oci/ (checked)
  oci/                            # OCI image layout: oci-layout, index.json (ref names "<repo>:<tag>", sorted), blobs/sha256/...
  docs/                           # plain static site (criterion 9, offline-readable) == docs artifact
  licenses/  sources/runc/        # plain (R-8) == licenses artifact
  SHA256SUMS  SHA256SUMS.sigstore.json   # every plain file outside oci/, root-signed (messageSignature)
matrspace-osrepo-<distro><minor>-v0.3.0-amd64/
  README.md  VERSION  oci/ (release manifest copy + its root signature + osrepo artifact + SBOM + signature)
  licenses/osrepo-packages.md     # per-package license list (10.6)
  SHA256SUMS  SHA256SUMS.sigstore.json
release page / bin/release/out/:
  matrspace-base-v0.3.0-amd64.tar  matrspace-osrepo-*-v0.3.0-amd64.tar  [matrspace-gpu-v0.3.0-amd64.tar]
  matrspace-website-v0.3.0.tar.gz  matrspace-sbom-v0.3.0.tar
  SHA256SUMS  SHA256SUMS.sigstore.json  SHA256SUMS.sig  matrspace-root-2026.pub (convenience; not an independent anchor)
```
- Every package's `oci/` carries the same `release/manifest:<v>` + root signature (same digest), so each package is self-verifying and `mirror push` can check that all sources come from one build (identical manifest digest).
- `index.json` rewritten at the end of assembly sorted by `org.opencontainers.image.ref.name` (oras appends in tag-map order).
- Outer tar: sorted entries, mtime = `SOURCE_DATE_EPOCH`, 0:0 (existing `tar_c`).
- osrepo variants for v0.3.0 (7.2 "受测小版本": latest + previous EL minors, confirm at freeze): `ubuntu24.04`, `debian13`, `rocky9.<latest>`, `rocky9.<prev>`, `almalinux9.<latest>`, `almalinux9.<prev>`. Content = the C-line's remediation package list (RFC 0004 §6.2 "Remediate: 安装离线软件源里的包"; initial list `chrony` for T-03), files `hack/release/osrepo/<distro>.packages`.

---

## 9. Release pipeline

### 9.1 Tooling

New Go program `hack/tools/release` (package main in the root module, built with `go run`/`go build -o bin/matr-release`; not shipped). Subcommands:

| Subcommand | Does |
|---|---|
| `keygen --id --out` | §3.2 |
| `fetch-images --lock hack/release/images.lock --out <cache>/oci [--mirror registry.k8s.io=k8s.m.daocloud.io,…]` | oras-go: resolve index by digest at the (possibly mirrored) upstream, assert col-3 platform digest is the `linux/amd64` child, `CopyGraph` only that manifest into a cache layout, tag `images/<canonical>:<tag>`. Replaces `docker pull/save` in `fetch-upstream.sh`. Anonymous pulls. |
| `assemble --version --cache --stage <dir>` | builds the package layouts: copies images; builds own image layouts (see 9.3); constructs host-binaries/host-agent/tools/installer/docs/licenses artifacts deterministically (port spike `build.go` `pushBlob/pushManifest/singleLayerArtifact/tarGz/chart`: sorted tar entries, mtime=`SOURCE_DATE_EPOCH`, uid/gid 0, gzip without name/mtime); Helm OCI charts from `helm package` tgz; system image pack index per K8s version |
| `sbom --stage --syft <bin>` | §7; pushes SBOM referrers |
| `sign --stage --key <release key>` | `SignArtifact` for every artifact (not SBOMs, not signatures) |
| `manifest --stage --version --root-key --release-pub` | builds `ReleaseManifest` from versions.env + stage content, validates, pushes `release/manifest:<v>` into every package layout, root-signs it |
| `osrepo --distro --version-id --list --snapshot <ts> --out` | §9.4 |
| `checksums --dir --root-key` | writes `SHA256SUMS` (+ `.sigstore.json`, `.sig`) |
| `tuple-md` | release-notes/website table from the manifest |
| `verify --stage` | runs `mirror.Verify` (deep) on every package layout — gates the build |

### 9.2 Inputs (`hack/release/`)

- `versions.env`: add `ZOT_VERSION=v2.1.24`, `ETCD_VERSION=v3.6.8` (etcdctl/etcdutl tarball; keep in sync with the kubeadm etcd image tag), `SYFT_VERSION=v1.57.2`, `COSIGN_VERSION=v3.1.6` (CI interop only), `GO_VERSION=1.27.4` (C1), `OSREPO_SNAPSHOT=<freeze timestamp>`, `RELEASE_KEY_ID=matrspace-release-2026`, `ROOT_KEY_ID=matrspace-root-2026`. All versions re-picked at the v0.3.0 freeze date (G-2); K8s/Cilium re-picked by the 7.1 rule.
- `images.lock`: 5 columns (§4.3).
- `upstream.sha256`: + zot binary, etcd tarball, syft tarballs (build-host platforms), zot `LICENSE` (R-8 licenses); `fetch-upstream.sh --update` regenerates after matching upstream checksum files (same double-check as today).
- `osrepo/<distro>.packages`, `osrepo/base-images.lock` (digest-pinned `ubuntu:24.04`, `debian:13`, `rockylinux/rockylinux:9.x`, `almalinux:9.x` build containers).
- `keys/matrspace-release-2026.pub`.

### 9.3 Own images

`docker buildx build --platform linux/amd64 --provenance=false --sbom=false --output type=oci,dest=<stage>/build/<name>,tar=false,rewrite-timestamp=true` with `SOURCE_DATE_EPOCH` (reproducible). BuildKit's own SBOM/provenance attestations are disabled so the image digest is the plain manifest and SBOMs come uniformly from syft. The resulting manifest is copied into the package layout as `images/registry.matrspace.invalid/matrspace/<name>:<version>`. `make images` (dev) unchanged.

### 9.4 osrepo build (SC-10; runs in digest-pinned distro containers, network at build time only)

- EL (rocky/almalinux, per minor): container of that minor; `dnf download --resolve --destdir pkgs $(cat list)`; `rpm --import <vendor key>` then `rpm --checksig pkgs/*.rpm` must report a valid vendor signature for every file (fail otherwise); `createrepo_c pkgs`; metadata digest = sha256(`repodata/repomd.xml`). Host-side repo file (written by hostops at install time, removed after): `[matrspace-osrepo] baseurl=file:///var/lib/matrspace/osrepo/<id> gpgcheck=1 repo_gpgcheck=0 gpgkey=file://<vendorKeyring> enabled=0` + `dnf --disablerepo='*' --enablerepo=matrspace-osrepo install …`.
- Debian/Ubuntu: fetch `dists/<suite>{,-updates,-security}/InRelease` and the `Packages.xz` for the needed components from the vendor snapshot service at `OSREPO_SNAPSHOT` (snapshot.ubuntu.com / snapshot.debian.org; mirror rewrite allowed, content checked by InRelease signature `gpgv --keyring <vendor keyring>` at build), resolve deps in a clean container pinned to the same snapshot (`apt-get install --download-only`), copy each `.deb` to its `Filename:` path under `pool/`, verify its SHA256 against `Packages`. Host source line: `deb [signed-by=<vendor keyring> check-valid-until=no] file:/var/lib/matrspace/osrepo/<id> <suite> <components>` (vendor keyring: `/usr/share/keyrings/ubuntu-archive-keyring.gpg`, `/usr/share/keyrings/debian-archive-keyring.gpg`). metadata digests = sha256 of each `InRelease`.
- Licenses: `licenses/osrepo-packages.md` from `rpm -qp --qf '%{NAME} %{VERSION} %{LICENSE}'` / `copyright` files (10.6).
- Installing from osrepo on hosts (O-03/O-04 remediation) is the C-line's `hostops.Remediate`; this spec only delivers `stage.ExtractOSRepo` (§10) and the repo-file renderers.

### 9.5 `build.sh` flow (rewritten)

```
make release RELEASE_VERSION=v0.3.0 RELEASE_KEYS=<dir>      # make release-fetch first
 1 checks: clean tree (no -dirty for non-dev), keys present, root key ∈ embedded roots, tools pinned
 2 console build; notices (R-8, + zot); build-linux (5 binaries incl. matr-hostagent) with release ldflags (no dev roots)
 3 buildx own images → OCI (9.3)
 4 matr-release assemble → stage layouts (base, osrepo-*, [gpu])
 5 matr-release sbom → sign → manifest (root) → verify (deep)
 6 plain files (install.sh…, bin/matrctl, docs, licenses, sources) → inner SHA256SUMS (root-signed)
 7 tar each package; website tar; sbom tar; outer SHA256SUMS + .sigstore.json + .sig (root)
 8 reproducibility check (optional flag --check-repro): second build in a clean dir must give identical digests for all non-signature, non-SBOM artifacts
make release-dev   # same with ephemeral keys + dev-roots-enabled binaries; used by CI/kind e2e
```

---

## 10. Go packages (new/changed) and what to port

| Package / file | Contents | Ported from (`git show spike/10-oci-signing:<path>`) |
|---|---|---|
| `internal/supplychain/oci/types.go` | §4.2 constants | `spikes/10-oci-signing/internal/oci/types.go` |
| `internal/supplychain/oci/endpoint.go` | `type Endpoint struct{ Registry, Prefix, Layout string; PlainHTTP bool; CAPool *x509.CertPool; Credential auth.CredentialFunc; UserAgent string }`; `ParseEndpoint(s string, o EndpointOptions) (Endpoint, error)` accepting `oci-layout:<dir>`, a package dir (has `oci/`), or `<host[:port]>/<prefix>`; `Repo(repo) (Target, *remote.Repository, error)`; layout = **one shared** `oci.Store`, wrapped so `Resolve/Tag/Tags` operate on `<repo>:<tag>` ref names; remote: `retry.NewTransport`, TLS from `CAPool`, `auth.Client` with `credentials` from `--*-username/--*-password-file` or a docker `config.json` (`oras-go/v2/registry/remote/credentials`), `SkipReferrersGC=true` | `repo.go` (`Endpoint`, `Repo`, `httpClient`, `baseTransport` **minus** `OCISIGN_*` env and `dialMap`) |
| `internal/supplychain/oci/discover.go` | `Discover` (API → fallback tag → layout predecessors; merged; spike `ReferrersReport`), `ProbeReferrersAPI` (200 + `Content-Type: application/vnd.oci.image.index.v1+json`), `Tags` (filters `FallbackTagRE`), `FetchJSON` | `repo.go` |
| `internal/supplychain/oci/copy.go` | `CopyArtifact(ctx, src, dst Endpoint, srcRepo, dstRepo string, desc ocispec.Descriptor, tag string, o CopyOptions) (CopyReport, error)`: `oras.CopyGraph` (+`MountFrom` for registry→same-registry repos), tag, probe dst Referrers API once per dst repo **after** the first push into it (spike rationale: missing repos 404 on some registries), `SetReferrersCapability(probed)`, recursive referrers copy with seen-set; `MirrorRepository(...)` for `ext mirror` (all tags minus fallback tags, or `--tag` list) | `mirror.go` (`Mirror`, `mirrorReferrers`) |
| `internal/supplychain/oci/build.go` | deterministic artifact constructors used by the release tool and tests | `build.go` (`pushBlob`, `emptyConfig`, `pushManifest`, `singleLayerArtifact`, `tarGz`, `chart`, `BuildExtension`, `BuildCatalog` for tests) |
| `internal/supplychain/sigverify/verify.go` | `type Material` (keys \| CAs+identities), `VerifyBundle(ctx, t content.Fetcher, subject, referrer ocispec.Descriptor, m Material, o Options) (Result, error)`, `VerifySubject(ctx, ep, repo, subject, m, o) (Result, error)` (discover + try all), `VerifyBlob(bundleJSON, data []byte, m)`; predicate check; controller identity + EKU checks (phase-2 users) | `verify.go` (`TrustRoot.materials`, `matchIdentity`, `ekuString`, `certSANs`, `VerifyIndex` split into discovery/verification) |
| `internal/supplychain/sigverify/testdata/pki` | generator for the 9 cert classes | `pki.go` |
| `internal/supplychain/sign/sign.go` | §6 | `sign.go` |
| `internal/supplychain/trust/trust.go` + `roots/*.pub` | `Roots() []PublicKey` (embedded), `Fingerprint(pub)`, `WithDevRoots(paths)` gated by `devTrustRootsAllowed` | new |
| `internal/supplychain/manifest/{types,validate,load,downgrade}.go` | §5 | new |
| `internal/supplychain/mirror/{push,verify,report}.go` | §11.2 algorithms; JSON report types | new (`compare.go` → test helper) |
| `internal/supplychain/stage/{extract,images,osrepo}.go` | `ExtractFiles(ctx, ep, a manifest.Artifact, dstDir string) ([]File, error)` — layer → files; tar entries sanitized (no abs paths, no `..`, no links escaping, regular files/dirs only), per-file and total size caps from `com.matrspace.file.uncompressed-size`, temp+rename; `StageImages(ctx, ep, man, hostImagesName, dir string) (ImageSet, error)` — copies the pack graph into a local layout `dir/<digest>/oci` (host agent dir per RFC 0004 §7.3: `/var/lib/matr-hostagent/artifacts/<digest>`); `ExtractOSRepo` | new |
| `internal/hostops/images.go` | `ImportImages(ctx, src content.ReadOnlyStorage, imgs []ImageRef, o ImportOptions) error` (§14.1) | new |
| `internal/hostops/registry/` | `RenderZotConfig`, `Htpasswd` (bcrypt, `golang.org/x/crypto/bcrypt`, cost 10), `RenderUnit`, `Install`, `WaitReady`, `RenderContainerdHostsTOML` (§12) | new |
| `internal/pki` | `IssueRegistry(dir string, req Request, now time.Time)` — same as `IssueIngress` but output `registry.{crt,key}`; issuer = server intermediate if `server-ca.{crt,key}` exist (PKI spec), else root | extend |
| `internal/version` | `TrustRoots`, `DevTrustRootsAllowed` in `Info` for matrctl/hostagent | extend |
| `cmd/matrctl/mirror.go`, `ext_mirror.go`, `hub_package.go`, `hub_registry.go`, `pki.go` | §11 commands | replace placeholders |
| `hack/tools/release/` | §9.1 | new |

Rule (RFC 0002 §7.3, RFC 0003 §4.4): **one** verification package (`sigverify`) is used by matrctl, matr-hostagent, and later by the extension controller and `matr-installer`.

---

## 11. `matrctl` commands

### 11.1 Surface

```
matrctl mirror push   --to <dst> [--from <src>]... [--version v0.3.0] [--packages present|all|<name,...>]
                      [--to-username U --to-password-file F | --to-docker-config F] [--to-ca-file F] [--to-plain-http]
                      [--from-username …  --from-password-file … --from-ca-file … --from-plain-http]
                      [--parallel 4] [--overwrite-tags] [--skip-verify] [--report <file.json>] [-o text|json]
matrctl mirror verify --from <src> [--version v | --manifest-digest sha256:…] [--packages all|present|<list>]
                      [--shallow] [--strict-tags] [--sbom-out <dir>] [--report <file>] [auth/TLS flags] [-o text|json]
matrctl mirror verify-blob --bundle <f.sigstore.json> <file>          # root-signed blobs, e.g. SHA256SUMS
matrctl ext mirror    --from <src>/<repo> --to <dst>/<repo> [--tag t]... [auth/TLS flags]     # RFC 0003 §14.1 minimal form
matrctl pki registry-cert --out /etc/matrspace/pki --dns … --ip …
matrctl version [--trust-roots]
# hidden plumbing for install.sh until `matrctl hub install` exists (stable flags; Hidden: true):
matrctl hub package verify        --dir <pkg> [--root-fingerprint sha256:…] [--allow-downgrade] [--record] [--state-file …] [--out /etc/matrspace/release]
matrctl hub package extract       --dir <pkg> --artifact <name> --out <dir>
matrctl hub package digest        --dir <pkg> --artifact <name>
matrctl hub package import-images --dir <pkg> --role hub-system [--pin=true] [--ctr /usr/local/bin/ctr] [--namespace k8s.io]
matrctl hub registry setup        --address <host:port> --zot <bin> --tls-cert … --tls-key … --ca-file … [--data-dir /var/lib/matrspace/registry] [--config-dir /etc/matrspace/registry]
matrctl hub registry pull-secret  --namespace <ns> [--name matr-registry-reader]
```
`<src>/<dst>` grammar: `oci-layout:<dir>` | `<dir>` (package dir, uses `<dir>/oci`) | `<host>[:port]/<prefix>`; `--to hub` on the hub host expands to `REGISTRY_ADDRESS`/prefix/CA/`matr-import` creds from `/etc/matrspace/install.env`. Default `--from` = the package dir containing the running `matrctl` if it has `oci/`. Exit codes: 0 ok, 1 verification/copy failure (report lists each), 2 usage, 3 not implemented (existing), 4 environment (unreachable registry, auth). Placement respects decision H-5 (no new top-level groups; plumbing under `hub`).

### 11.2 Algorithms (`internal/supplychain/mirror`)

**Push**
1. For each source: find `release/manifest` tags (non-fallback). Exactly one version across sources unless `--version`. `LoadVerified` from the first source; every other source that has a manifest must have the **same manifest digest** (otherwise "packages from different builds", exit 1).
2. Scope = `--packages` (`present` default: packages whose artifacts are found in some source; `all`: every package in the manifest, missing → exit 1 before copying).
3. For each artifact in scope (errgroup, `--parallel`): locate a source with `Exists(desc)`; `CopyArtifact(src, dst, a.Repository, prefix+"/"+a.Repository, desc, a.Tag)`. Tag conflict on dst (tag → other digest): error unless `--overwrite-tags`. Already-present nodes are skipped by `CopyGraph` (idempotent re-runs).
4. Copy `release/manifest` artifact and its referrers **last** (commit point: a reader that sees the manifest finds everything).
5. Unless `--skip-verify`: `Verify(dst, shallow)`.
6. Report: per artifact {digest, dstRepo, bytesUploaded, nodesSkipped, referrersCopied, referrerSourceAtSrc, dstReferrersAPI (bool), fallbackTagWritten}, totals, duration.

**Verify** (works on registry or layout; no network other than the given endpoint)
1. `LoadVerified` (root).
2. Scope packages (`all` default for verify: "全部制品" means a missing package is a failure).
3. Per artifact: fetch top manifest/index by descriptor (digest+size checked); walk successors; blobs: deep (default) = stream-read through a digest verifier; `--shallow` = `Exists`/HEAD.
4. Signature: `sigverify.VerifySubject(dst, repo, desc, signers.artifacts)` → ≥1 valid.
5. SBOM: every `SBOMs[].Digest` among discovered referrers; fetch layer; JSON has `"spdxVersion":"SPDX-2.3"`.
6. `host-images`: child digests == listed image artifact digests; `osrepo`: unpack only `Metadata[].Path` from the layer stream and compare digests (proves the repo metadata matches what the manifest signed).
7. Tag check: `Resolve(tag) == digest` → warning, error with `--strict-tags` (tags are never trusted for resolution).
8. Exit 0 only if every artifact in scope passes.

**ext mirror** = `MirrorRepository` (spike `Mirror`: tags minus fallback tags, `CopyGraph`, probe, referrers recursion). No verification in the minimal form (RFC 0003 §14.1 puts auto-verify in phase 2).

---

## 12. Built-in registry (zot) on the hub

### 12.1 Binary and service

- Artifact `tools/zot:v2.1.24-amd64` = upstream `zot-linux-amd64` (full build; validation 10 tested the full build; UI/search not enabled). License Apache-2.0 → `licenses/zot-LICENSE` + notices (follow-up #13 covers its embedded Go deps).
- System user/group `matr-registry` (`useradd --system --no-create-home --shell /usr/sbin/nologin`).
- Paths: `/usr/local/bin/zot` 0755; `/etc/matrspace/registry/{config.json,htpasswd,tls.crt,tls.key,ca.crt}` (root:matr-registry 0640; key 0640); `/etc/matrspace/registry/users/{matr-import,matr-reader}.password` (root 0600); data `/var/lib/matrspace/registry` (matr-registry 0750).
- Unit `/etc/systemd/system/matr-registry.service`:
```
[Unit]
Description=MatrSpace built-in registry (zot)
After=network-online.target
Wants=network-online.target
[Service]
User=matr-registry
Group=matr-registry
ExecStart=/usr/local/bin/zot serve /etc/matrspace/registry/config.json
Restart=always
RestartSec=5
LimitNOFILE=1048576
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadWritePaths=/var/lib/matrspace/registry
[Install]
WantedBy=multi-user.target
```
- Readiness: `GET https://<addr>/v2/` → 401 without credentials and 200 with `matr-reader` (CA = `ca.crt`), 60 × 1 s.

### 12.2 Config (`hostops/registry.RenderZotConfig`; field names per zot v2.1.24 `examples/config-policy.json`, `config-retention.json`, `config-tls.json`, `config-docker-compat.json`)

```json
{
  "distSpecVersion": "1.1.1",
  "storage": {
    "rootDirectory": "/var/lib/matrspace/registry",
    "dedupe": true,
    "gc": true, "gcDelay": "1h", "gcInterval": "24h",
    "retention": {"dryRun": false, "delay": "24h", "policies": [
      {"repositories": ["matrspace/**"], "deleteReferrers": false, "deleteUntagged": false},
      {"repositories": ["**"], "deleteReferrers": false, "deleteUntagged": false}
    ]}
  },
  "http": {
    "address": "0.0.0.0", "port": "5000", "realm": "matrspace",
    "tls": {"cert": "/etc/matrspace/registry/tls.crt", "key": "/etc/matrspace/registry/tls.key"},
    "auth": {"htpasswd": {"path": "/etc/matrspace/registry/htpasswd"}},
    "accessControl": {
      "repositories": {
        "matrspace/**": {"policies": [
          {"users": ["matr-import"], "actions": ["read", "create", "update"]},
          {"users": ["matr-reader"], "actions": ["read"]}],
          "defaultPolicy": []},
        "**": {"policies": [], "defaultPolicy": []}
      },
      "adminPolicy": {"users": [], "actions": []}
    },
    "compat": ["docker2s2"]
  },
  "log": {"level": "info"}
}
```
- `http.compat: ["docker2s2"]` added by DR K-108 (2026-12-13, checkpoint 1): without it zot v2.1.24 accepts only OCI manifests and indexes and answers 415 to a docker schema 2 manifest or docker manifest list PUT. Upstream images keep their upstream manifests and digests (K-100), and several pinned in `hack/release/images.lock` (coredns, etcd) are docker manifest lists with docker schema 2 children, so `mirror push` of the release into the built-in registry failed. With the key zot stores both media types as-is (no conversion, digest unchanged); authentication, `accessControl` and retention are unaffected. Pinned by the golden file and `test/integration/supplychain` (real zot, rendered config unmodified).
- No `delete` on platform paths (1.8 "已发布的公共制品不删除"); retention never deletes untagged children or referrers (closes validation 10 §8's untested GC gap — tested in §17.2). `matrspace-internal/supportbundles/**` and `matrspace-backups/etcd/**` paths (RFC 0002 §14, RFC 0004 §13.1) are added by the specs that introduce those writers; not in v0.3.0.
- No legacy bearer mode (research 12 #22: bypasses `accessControl`).
- Port 5000/TCP added to the hub preflight port list; hosts must reach it (firewall: the C-03 remediation of the host-prep spec opens it).

### 12.3 Address, TLS, trust

- `--registry-address` (install flag) default `<external-url host>:5000` (fixed at init, design 4.6; recorded `REGISTRY_ADDRESS=` in `/etc/matrspace/install.env`).
- Cert: `matrctl pki registry-cert --out /etc/matrspace/pki --dns <host if DNS> --ip <host if IP> --dns localhost --ip 127.0.0.1` → copied to `/etc/matrspace/registry/tls.*`; same pair into Secret `matr-pki-server/matr-registry-tls` when the PKI spec creates that namespace (RFC 0002 §4.3). 1-year validity; renewal in v0.3.0 is `matrctl pki registry-cert` + `systemctl restart matr-registry` (documented; automated by the PKI spec's renewal timer).
- containerd on hub nodes trusts it (needed for `hub-extension:*` images pulled by digest): `/etc/containerd/certs.d/<host>:<port>/hosts.toml` with `server = "https://<host>:<port>"` and `[host."https://<host>:<port>"] capabilities=["pull","resolve"] ca="/etc/containerd/certs.d/<host>:<port>/ca.crt"`; confirm `config_path` in containerd's CRI images registry section includes `/etc/containerd/certs.d` (default config of containerd 2.3).

### 12.4 Population

Install step: `matrctl mirror push --from <pkg> --to <addr>/matrspace --to-username matr-import --to-password-file …/matr-import.password --to-ca-file …/ca.crt` then `matrctl mirror verify --from <addr>/matrspace --version <v> --packages present --shallow`. osrepo/gpu packages are imported later with the same command (`--to hub`), as 4.10 describes ("再用 matrctl 把对应的软件源包导入仓库").

### 12.5 In-cluster handles (created by install after the kernel namespace exists)

- ConfigMap `matr-platform/matr-release`: `version`, `manifestDigest`, `registryAddress`, `registryPrefix` (`matrspace`), `registryCA` (PEM), `rootFingerprints` (comma-separated). This is "hub 导入离线包时已验签的版本清单的 digest" (RFC 0004 §5.4) for the provider/enroll-command; consumers always re-verify from the registry.
- Secret `matr-platform/matr-registry-reader` (`kubernetes.io/dockerconfigjson`, `matr-reader`). Who may read it (host-agent credential delivery, extension pull secrets) is defined by the lifecycle/B-line specs with `resourceNames`-scoped RBAC; `matrctl hub registry pull-secret --namespace <ns>` copies it where a chart needs `imagePullSecrets`.

### 12.6 Not in v0.3.0

Per-cluster node read credentials and node `hosts.toml` mirrors (only needed for extension/business images, phase 2); zot sync between hub nodes (phase-2 3-CP hub); mTLS client auth; registry backup (4.6 "待定").

---

## 13. `install.sh` / `uninstall.sh` changes

Fresh host (order per RFC 0004 §17.2; plain files used: `install.sh`, `bin/matrctl`, `oci/`; everything else extracted from `oci/` via matrctl):

| Step | Action |
|---|---|
| 1 校验离线包 | `bin/matrctl hub package verify --dir . --record --out /etc/matrspace/release [--root-fingerprint $F] [--allow-downgrade]`: inner `SHA256SUMS` root signature + plain-file digests; `LoadVerified`; deep `mirror.Verify --packages present` on `oci/`; `bin/matrctl` == `tools/matrctl` file; `install.sh` == installer artifact's copy; anti-downgrade; prints root fingerprint; interactive confirmation unless `--root-fingerprint` matches or `--yes` (warning). Replaces `sha256sum -c`. |
| 2 预检 | as alpha + port 5000 + `/var/lib` ≥ 15 GiB + 2 × size(`oci/`) (registry copy + containerd content) |
| 3 准备主机 | as alpha |
| 4 证书 | `matrctl pki ingress-cert` (as alpha) + `matrctl pki registry-cert` |
| 5 内置仓库 | `matrctl hub package extract --artifact tool/zot --out $T`; `matrctl hub registry setup …`; `matrctl mirror push --to hub`; shallow verify |
| 6 运行时与二进制 | `matrctl hub package extract --artifact host-binaries/v1.36.x --out $T/hb` → same installs as alpha; `tool/helm` → `/usr/local/bin/helm`; `bin/matrctl` → `/usr/local/bin/matrctl`; containerd config + `certs.d` (§12.3) |
| 7 导入系统镜像 | `matrctl hub package import-images --dir . --role hub-system --pin` (replaces `ctr import` of tars and the `images.txt` check) |
| 8 kubeadm init | unchanged (`imagePullPolicy: Never`) |
| 9 Cilium | chart from `chart/cilium` (extract) with existing values (tags + `IfNotPresent`, matching imported canonical names) |
| 10 内核 | CRDs from `installer` artifact; `helm upgrade --install matrspace …/matrspace-<ver>.tgz --set global.imageRegistry=registry.matrspace.invalid/matrspace --set apiserver.image.digest=$(matrctl hub package digest --artifact image/matr-apiserver) --set controllerManager.image.digest=…`; ConfigMap `matr-release`, Secret `matr-registry-reader` |
| 11 检查 | smoke as alpha + `hack`-free system-image audit (§14.3, `tools/check-system-images.sh` inside installer) |
| 12 完成 | summary prints registry address, reader password file, root fingerprint |

Reinstall (`INSTALL_STATE=complete`): steps 1, 5 (idempotent: config re-render + restart, incremental push), 7, 10, 11.

Existing cluster (`--kubeconfig`): step 1; then `matrctl mirror push --to <--registry host/prefix> [--registry-username/--registry-password-file/--registry-ca-file]` unless `--skip-push`; kernel with `global.imageRegistry=<host>/<prefix>/images/registry.matrspace.invalid/matrspace` + digests (+ `global.imagePullSecrets` if credentials given: Secret created in `matr-platform`). `./install.sh images push --registry X` remains as an alias of `matrctl mirror push --to X` (deprecated wording in `--help`).

New flags: `--root-fingerprint`, `--allow-downgrade`, `--registry-address` (fresh host), `--registry-username`, `--registry-password-file`, `--registry-ca-file`, `--skip-push` (existing cluster), `--osrepo <pkgdir>` (fresh host: when the C-line preflight reports a missing remediable dependency, extract the matching `osrepo/<distro><versionID>` and let `hostops.Remediate` install from it; removed afterwards).

`uninstall.sh` (fresh host): `systemctl disable --now matr-registry`, remove unit, `/usr/local/bin/zot`, `/etc/containerd/certs.d/<addr>`, `/var/lib/matrspace/registry` (reproducible from packages; printed before deletion); `/etc/matrspace/registry` and `/var/lib/matrspace/release-state.json` kept unless `--purge` (state kept so anti-downgrade survives a plain uninstall; `--allow-downgrade` overrides).

---

## 14. Criterion 8 — no pulls when the hub is down

### 14.1 Import (`internal/hostops/images.go`)

```go
type ImageRef struct{ Canonical string; Desc ocispec.Descriptor } // platform manifest
type ImportOptions struct{ Ctr, Namespace, Platform, Address string; Pin bool } // /usr/local/bin/ctr, k8s.io, linux/amd64, /run/containerd/containerd.sock
func ImportImages(ctx context.Context, src content.ReadOnlyStorage, imgs []ImageRef, o ImportOptions) error
```
1. Stream (io.Pipe) a minimal OCI layout tar: `oci-layout` (`{"imageLayoutVersion":"1.0.0"}`), `index.json` whose `manifests[]` = the image manifests with annotations `io.containerd.image.name=<canonical>` and `org.opencontainers.image.ref.name=<tag>`, and `blobs/sha256/<hex>` for each reachable manifest/config/layer (dedup).
2. `ctr -n k8s.io images import --local --platform linux/amd64 --label io.cri-containerd.pinned=pinned -` (stdin). containerd v2.3.8 source: `client.Import` names images from `io.containerd.image.name` first (`imageName()`), `--label` → `WithImageLabels` on every imported image, `-` = stdin, `--local` path unpacks for the platform.
3. Post-check per image: `ctr -n k8s.io images ls name==<canonical>` target digest == `Desc.Digest` and labels contain the pin; CRI view: `crictl images -o json` has `"pinned": true`. Already-present images are re-labelled by the same import (image `Update` with labels).

Used by: `matrctl hub package import-images` (hub, from `oci/`), and by the host agent's `StageArtifacts` (C-line) after `stage.StageImages` from the registry (RFC 0004 §7.3 steps 1–5, §7.4).

### 14.2 Reference discipline (all system workloads)

- kubeadm static pods & CoreDNS: `imageRepository: registry.k8s.io`, tags from the tuple, `imagePullPolicy: IfNotPresent` (kubeadm default) — names equal the imported canonical names.
- containerd `sandbox` = `registry.k8s.io/pause:<tag>` (already in alpha).
- Cilium: `useDigest: false`, `pullPolicy: IfNotPresent` (alpha values) — the chart's default `@sha256:<index>` would *not* match the imported platform manifest and would trigger pulls; keep `useDigest: false` (or set the platform digest) and add a unit test on the rendered values.
- MatrSpace charts (`matrspace`, `matr-agent`): canonical registry + **platform digest** from the manifest (CRI repo-digest of the imported image matches `registry.matrspace.invalid/matrspace/<name>@<digest>`).
- kubelet image GC: pinned images are skipped (RFC 0004 App. A #22).

### 14.3 Audit (`test/e2e/systemimages` Go helper + `tools/check-system-images.sh` in the installer artifact)

For every Pod in `kube-system`, `matr-system`, `matr-platform` (and `matr-ext-cluster-lifecycle` when present): `imagePullPolicy != Always`; image ref resolves (by name or `name@digest`) to an artifact with role `hub-system`/`member-system` in the recorded manifest; `crictl images -o json` on the node shows that image `pinned: true`. Fails the install self-check and the e2e.

---

## 15. Criterion 9 — docs

- New pages (Chinese, `website/docs/`): `supply-chain.html` (keys, fingerprints, trust bootstrap §3.4 with openssl/matrctl/cosign commands, manifest schema, SBOM retrieval), `mirror.html` (`mirror push/verify`, `ext mirror`; supported targets from validation 10: zot ≥ v2.1.21, Harbor ≥ 2.15 **only via matrctl** (Harbor replication drops signatures), distribution (fallback tags), zot sync optional; Helm pulls chart sub-artifacts by digest only), `registry.html` (built-in registry ops: service, users/passwords, cert renewal, disk, ports, uninstall). Update `install.html` (verification step, `--root-fingerprint`, port 5000, `--osrepo`, existing-cluster `mirror push`), `download.html` (assets, signatures, fingerprint), `docs/releases/v0.3.0.md` + `website/releases/v0.3.0.html` (tuple table from the manifest).
- `SECURITY.md`: "发布签名" section with both fingerprints and the verification commands.
- Packaging: plain `docs/` in the base package **and** `docs:<version>` artifact (4.10 acceptance 1 lists docs among mirrored artifacts).
- Offline readability check `hack/verify-website-offline.sh` (added to `make verify`): built site must not load any `http(s)://` resource (`src=`, `<link href>` for stylesheets/icons, CSS `url(`, `@import`, `fetch(`); external `<a href>` links are allowed.

---

## 16. Dependencies

Go modules (root `go.mod`; all Apache-2.0 unless noted; run the CI license scan, 10.6):

| Module | Version | Why |
|---|---|---|
| `oras.land/oras-go/v2` | v2.7.1 (validated v2.7.0) | OCI client, layout store, copy, referrers, fallback tags |
| `github.com/sigstore/sigstore-go` | v1.4.1 (needs Go 1.27, C1) / fallback v1.3.0 | bundle sign/verify |
| `github.com/sigstore/sigstore` | as required by sigstore-go (v1.11.4 for v1.4.1) | `cryptoutils`, `signature` |
| `github.com/sigstore/protobuf-specs` | as required | bundle protobuf |
| `github.com/opencontainers/image-spec` v1.1.1, `github.com/opencontainers/go-digest` v1.0.0 | — | types |
| `google.golang.org/protobuf` | already indirect | `protojson` |
| `github.com/secure-systems-lab/go-securesystemslib` (MIT) | transitive of sigstore-go | cosign-format encrypted keys |
| `golang.org/x/crypto` (BSD-3) | — | bcrypt for htpasswd |
| `golang.org/x/mod` (BSD-3) | transitive | `semver` |

Transitives to watch in the license scan: `github.com/go-jose/go-jose/v4`, `github.com/theupdateframework/go-tuf/v2`, `github.com/in-toto/*`, `github.com/digitorus/*`, `github.com/cyberphone/json-canonicalization`, `github.com/ProtonMail/go-crypto`, `github.com/cloudflare/circl` (all permissive per their repos; verify in CI). `matrctl`/`matr-hostagent` size grows (sigstore-go + protobuf) — acceptable.

Build/test-only tools (pinned with checksums, not redistributed): syft v1.57.2, cosign v3.1.6 (CI interop), distribution registry 3.x binary (integration + lab fallback-tag target), `createrepo_c`/`dnf`/`apt` inside pinned distro containers. Redistributed new binary: zot v2.1.24 (Apache-2.0).

---

## 17. Test plan

### 17.1 Unit (`go test ./internal/supplychain/... ./internal/hostops/... ./cmd/matrctl/...`)

- `oci`: layout adapter (`<repo>:<tag>` resolve/tag/list isolation across repos; referrers via predecessors); `FallbackTagRE` filtering; `ProbeReferrersAPI` vs an in-process registry with and without `/referrers` (wrap `github.com/google/go-containerregistry/pkg/registry` — already a transitive dep — and return 404 for `/referrers/`); `CopyArtifact` layout→API-registry→no-API-registry→layout chain preserving digests and finding signatures in each (spike matrix ② in miniature); idempotent re-run uploads 0 bytes; tag-conflict error.
- `sign`/`sigverify`: the validation 10 §5.3 12 cases (key, two keys first wrong, wrong key, `notAfter` passed with `WithCurrentTime` (extension policy) vs unbounded (release policy), CA root+intermediate SAN, CA vs key-only package, wrong SAN) + §5.7 EKU table (codeSigning ok; serverAuth rejected by sigstore-go; no-EKU & anyEKU rejected by our check) + attestation-not-signature + `AllowCertificateChain` never used + subject mismatch + oversized bundle; blob bundle and raw DER verify with `crypto/ecdsa`.
- `manifest`: strict decode rejects unknown field; every `Validate` rule; `LoadVerified` happy path and each error type; `CheckDowngrade` table (`v0.3.0-alpha.1 < v0.3.0-rc.1 < v0.3.0 < v0.3.1`, equal ok, lower blocked, override).
- `mirror`: Push commit ordering (inject failure before manifest copy → dst has no `release/manifest` tag → Verify fails with "manifest missing"); Verify tamper cases on a layout: flipped byte in a layer blob (deep fails, shallow passes — documents the difference), deleted SBOM referrer, signature by an unlisted key, manifest signed by a non-root key, missing osrepo package with `--packages all`, tag moved (warning / `--strict-tags` error), host-images child mismatch, osrepo metadata digest mismatch.
- `stage`: tar sanitization (absolute, `..`, symlink escape, device node, size bomb) rejected; modes applied.
- `hostops`: import tar content (only reachable blobs; annotations), `ctr` argv via fake exec; zot config golden file; htpasswd verifies with bcrypt; unit file golden; hosts.toml golden.
- `trust`: embedded roots parse; fingerprint equals the openssl pipeline value in a golden file; dev roots ignored unless the ldflag is set.
- `cmd/matrctl`: flag parsing/help/exit codes; `version --trust-roots`.

### 17.2 Integration (new CI job `supplychain`, GitHub ubuntu-24.04 runner with docker; `go test -tags integration ./test/integration/supplychain/...`)

- Start zot v2.1.24 (binary, TLS via test CA, htpasswd users as §12.2) and distribution 3.x (no Referrers API) — both pinned by checksum/digest.
- `make release-dev` mini fixture (a few small images + host-binaries + osrepo stub + docs) → `mirror push` to zot and to distribution → `mirror verify` (deep) on both → `ext mirror` of a synthetic extension index (spike `BuildExtension`) zot→distribution→zot.
- cosign v3.1.6 interop both directions (§6).
- zot retention/GC: config with `gcDelay: 1m`, `gcInterval: 1m`, retention delay `1m` → wait 4 min → every child and referrer under `matrspace/**` still present; separately confirm that without our retention policy untagged children would be candidates (documents why the policy exists).
- zot imagetrust (informational, validation 10 ⑥): upload release pub key, push a new signature → `IsTrusted:true` via search API (not a gate; platform never relies on it).
- Harbor 2.15 (nightly on the lab server only; validation 10 setup): `mirror push/verify`.

### 17.3 kind e2e (`test/e2e`, existing kind env)

`make release-dev` → `install.sh --kubeconfig <kind hub> --registry localhost:5001/matrspace` (kind's local registry is `registry:2` → fallback-tag path) → `matrctl mirror verify --from localhost:5001/matrspace --packages present` passes; kernel Pods run with `@sha256` refs equal to the manifest digests; smoke 32/32.

### 17.4 Lab VMs (`hack/lab`, offline network `matr-offline`, ≤ 4 VMs; new script `hack/lab/e2e-supplychain.sh` wrapping these steps)

Setup: `lab.sh create <VM-B> rocky9 --net offline`, `lab.sh create <VM-C> debian13 --net offline` (two new offline VMs, named when created; keep `ubuntu2404-off1`); snapshots `clean`. Copy RC artifacts (production-signed `v0.3.0-rc.N`) through the jump host.

1. **Trust bootstrap** (VM-A `ubuntu2404-off1`): `openssl dgst -sha256 -verify matrspace-root-2026.pub -signature SHA256SUMS.sig SHA256SUMS` with the `.pub` from the repo (not the release page); `sha256sum -c --ignore-missing SHA256SUMS`.
2. **Hub install** (VM-A): `sudo ./install.sh --yes --root-fingerprint <published>`; assert registry up, `matrctl mirror verify --from <A>:5000/matrspace --packages present` = 0, ConfigMap `matr-release` digest == manifest digest, audit §14.3 passes. Import osrepo packages: `sudo matrctl mirror push --from ./matrspace-osrepo-* --to hub`.
3. **Second registry** (VM-B, offline Rocky 9): from the same base package, `sudo bin/matrctl hub registry setup …` (standalone; self-signed cert via `matrctl pki registry-cert --out /tmp/pkiB`) on :5000, and distribution 3.x binary on :5001 (fallback tags).
4. **Criterion 5 command** (VM-A, one command each): `sudo matrctl mirror push --from ./matrspace-base-v0.3.0-amd64 --from ./matrspace-osrepo-ubuntu24.04-… --from …rocky9.x… --from …almalinux9.x… --from …debian13… --to <B>:5000/mirror --to-ca-file caB.crt --to-username … --to-password-file … --packages all`; repeat `--from <A>:5000/matrspace` (registry→registry); repeat to `<B>:5001/mirror` (distribution).
5. **Offline verification** (VM-C, offline Debian 13, nothing but `matrctl` copied in and checked against `SHA256SUMS`): `matrctl mirror verify --from <B>:5000/mirror --version v0.3.0 --packages all --from-ca-file caB.crt …` = 0; same against `<B>:5001/mirror`. Zero egress: `tcpdump -nn -i any 'not (host <B> and tcp port (5000 or 5001))'` during verify captures nothing; libvirt-side capture per 10.2 rule.
6. **Negatives** (VM-C reports non-zero with the right reason): overwrite one blob file under `/var/lib/matrspace/registry` on B (deep verify fails); delete one signature referrer via the registry API (`SignatureUnavailable`); re-tag `images/registry.k8s.io/kube-apiserver:<tag>` to another digest (warning; `--strict-tags` fails; digest verification still passes); verify with a dev `matrctl` whose roots differ (`SignatureInvalid` on the manifest); `hub package verify` of an older signed RC on VM-A (refused; `--allow-downgrade` passes).
7. **Criterion 8, hub-only proxy (available now)** on VM-A: record T0; `systemctl stop matr-registry`; `kubectl delete pod --all -n kube-system -n matr-platform`; `systemctl restart kubelet containerd`; reboot; all Pods Ready ≤ 5 min; `kubectl get events -A --field-selector reason=Pulling` empty; `journalctl -u containerd --since T0 | grep -c PullImage` = 0. Repeat with kubelet `imageGCHighThresholdPercent`/`imageGCLowThresholdPercent` set to trigger GC (temporarily, via `/var/lib/kubelet/config.yaml` + restart) → pinned images survive, still 0 pulls.
8. **Criterion 8 full + RFC 0004 §22.1 (when the lifecycle/host-agent specs land)**: build the 3-host cluster (criterion 1) with hub registry address pointing at VM-B's mirror for one run (host agent `StageArtifacts` from the second registry, offline) and at the hub registry for another; then power off the hub VM, delete system/CNI Pods on each node and reboot one node: all recover, 0 pulls (same assertions), also under GC thresholds.
9. Nightly wiring (follow-up #8): steps 1–7 scripted, Ubuntu/Rocky/Debian nightly, Alma weekly (no Alma VM yet — follow-up #7).

### 17.5 Exit-criteria acceptance mapping

| Criterion | Evidence |
|---|---|
| 5 | §17.4 steps 4–6 green on zot and distribution targets (+ Harbor nightly), `--packages all` including every osrepo package; report JSON archived with the release; host-agent variant (step 8) when available |
| 8 | §17.4 step 7 (hub) now, step 8 (members) before tagging v0.3.0; audit §14.3 in every install |
| 9 | `docs/` + `docs:<v>` present and verified (`mirror verify` covers the docs artifact); `hack/verify-website-offline.sh` in `make verify`; pages listed in §15 exist |

---

## 18. Explicitly deferred

| Item | To | Why / source |
|---|---|---|
| arm64 images/binaries/packages | v0.6 | C11; 7.4 |
| K8s previous-minor host set (1.35) + kube-proxy image | v0.6 (with upgrades) | C10, SC-9; RFC 0004 §7.1 |
| `matrctl mirror export` (registry → full offline package incl. installer), resumable blob uploads, catalog-driven `ext mirror`, auto-verify after `ext mirror` | v0.6 (F-line) | RFC 0003 §14.1 "完整形态" |
| `matrctl ext publish/verify/trust import`, TrustRoot/Catalog `matrspace` objects, catalog index in base, extension-signature CA path in production | v0.6 (A-line) | RFC 0003 §14.1, §4.2; C15, C17 |
| Version-manifest API (running state) | v0.6 | 10.3, 11.3 F-line phase 2 |
| Node `hosts.toml` mirrors + per-cluster read credentials; extension/business image pulls; Spegel/per-cluster cache decision | v0.6 | 4.10 "阶段二前决定" |
| zot sync across hub control-plane nodes; registry in backup set decision | v0.6 (3-CP hub) | SC-7; 4.6 |
| HSM/PKCS#11/KMS keys; key-rotation tooling | 1.0 | §3.6 |
| Verifying upstream keyless signatures (registry.k8s.io, Cilium, GitHub binaries) at fetch time | v0.6 | build-time hardening, not an exit criterion |
| SLSA provenance, signed SBOM attestations, CycloneDX, VEX/CSAF advisories | 1.0 | 10.5 |
| Model package, subscription channel registry | after 1.0 / 1.0 | 4.10, 1.8 |

---

## 19. Work breakdown

| ID | Title | Size | Depends | Main files |
|---|---|---|---|---|
| SC-W01 | Go 1.27.4 bump (C-3) or sigstore-go v1.3.0 pin; add modules | S | — | `go.mod`, `go.sum`, `hack/release/versions.env`, `.github/workflows/ci.yaml`, `hack/README.md` |
| SC-W02 | `internal/supplychain/oci` (port repo/mirror/build/types) | M | W01 | `internal/supplychain/oci/*.go` |
| SC-W03 | `sigverify` + `sign` (+ encrypted keys) | M | W01 | `internal/supplychain/{sigverify,sign}/*.go` |
| SC-W04 | `trust` (embedded roots, fingerprints, dev roots) + version info | S | W01 | `internal/supplychain/trust/*`, `internal/version/version.go` |
| SC-W05 | `manifest` (types, validate, load, downgrade) | M | W02, W03, W04 | `internal/supplychain/manifest/*.go` |
| SC-W06 | `mirror` push/verify + `stage` | M | W05 | `internal/supplychain/{mirror,stage}/*.go` |
| SC-W07 | matrctl commands (mirror, ext mirror, hub package/registry, pki registry-cert, version) | M | W06, W09, W10 | `cmd/matrctl/{commands,mirror,ext_mirror,hub_package,hub_registry,user}.go` |
| SC-W08 | Release tool (`hack/tools/release`): fetch-images, assemble, sbom, sign, manifest, checksums, keygen, tuple-md | L | W03, W05, W06 | `hack/tools/release/*.go` |
| SC-W09 | `hostops.ImportImages` (pinned) + criterion-8 audit helper | M | W05 | `internal/hostops/images.go`, `test/e2e/systemimages/` |
| SC-W10 | Built-in registry: zot pin, `hostops/registry`, `pki.IssueRegistry`, containerd certs.d | M | W01 | `internal/hostops/registry/*`, `internal/pki/pki.go`, `hack/release/{versions.env,upstream.sha256,fetch-upstream.sh}` |
| SC-W11 | osrepo pipeline (EL + deb snapshot), osrepo SBOM/licenses | M | W08 | `hack/tools/release/osrepo*.go`, `hack/release/osrepo/*` |
| SC-W12 | `build.sh`/`fetch-upstream.sh`/Makefile rewrite (package format, naming, SHA256SUMS signing, release-dev, repro check, notices for zot) | M | W08, W11 | `hack/release/build.sh`, `hack/release/fetch-upstream.sh`, `hack/release/images.lock`, `hack/release/notices.py`, `Makefile` |
| SC-W13 | `install.sh`/`uninstall.sh`/bundle README changes | M | W07, W09, W10, W12 | `hack/release/bundle/{install.sh,uninstall.sh,README.md}` |
| SC-W14 | Key ceremony + publication (owner custody) | S | W04 | `internal/supplychain/trust/roots/*.pub`, `hack/release/keys/*.pub`, `SECURITY.md`, `website/docs/supply-chain.html` |
| SC-W15 | Docs (criterion 9) + offline check | S | W07, W13 | `website/docs/*.html`, `website/download.html`, `docs/releases/v0.3.0.md`, `hack/verify-website-offline.sh`, `Makefile` |
| SC-W16 | Tests: integration CI job, cosign interop, zot GC, kind e2e, lab script | L | W06, W13 | `test/integration/supplychain/*`, `.github/workflows/ci.yaml`, `test/e2e/*`, `hack/lab/e2e-supplychain.sh` |
| SC-W17 | Chart/value discipline for criterion 8 (digests, Cilium `useDigest:false` test) | S | W09 | `charts/*/values.yaml` tests, `hack/release/bundle/cilium-values.yaml`, `hack/verify-charts.sh` |

---

## 20. Risks

1. Go 1.27 bump not landed → sigstore-go v1.4.x unusable; fallback v1.3.0 is validated (C1).
2. Our Go signer was not part of validation 10's matrix (cosign CLI signed there); the mandatory interop test decides (SC-2 fallback).
3. zot retention/GC behaviour on referrers and index children untested by validation 10 (§8); integration test gates it; worst case set `"gc": false` for v0.3.0.
4. zot htpasswd/accessControl hot reload and systemd behaviour unverified (design §14 item 4); v0.3.0 restarts the service on every config change, no reliance on hot reload.
5. `ctr import` naming/label semantics confirmed by source reading only; lab verification in W09 before install.sh switches over.
6. Root key custody and passphrases are owner resources (F-1); a lost root blocks future releases until a new `matrctl` with a new root ships; compromise handling is manual (§3.6).
7. Deb snapshot approach depends on snapshot.ubuntu.com / snapshot.debian.org availability from the build network (mirror rewrite allowed; content checked by vendor InRelease signature); `check-valid-until=no` must be accepted by apt 2.7+/3.x (verify on lab VMs).
8. syft `.deb` archive cataloging uncertain → fallback generator (§7).
9. Install time and disk grow (deep verify ~1.5 GB re-hash, registry copy, containerd copy): preflight disk threshold raised; measure on lab VMs.
10. Criterion 8's member-cluster proof and RFC 0004 §22.1's host-agent variant depend on other v0.3.0 areas (host agent, provider); only the hub proxy test is possible until then.
11. Package size: zot full binary + layout overhead (estimate at first build; switch to `zot-linux-amd64-minimal` only if sync stays unused through v0.6 — not recommended because SC-7 needs sync later).
12. bcrypt per request in zot htpasswd auth may slow large pushes (cost 10 chosen; measure on the hub VM).
13. Publishing to a public OCI registry (community channel, design 1.8) needs an owner decision (C16, F-3); until then GitHub Release tarballs are the only source.
14. License scan may flag a sigstore transitive dependency outside the CNCF allowlist; resolve before merge.

## 21. Follow-ups for the owner (not invented)

| # | Item |
|---|---|
| F-1 | Run/approve the key ceremony and keep custody of both private keys and passphrases (§3.2) |
| F-2 | Confirm publishing the root fingerprint on SECURITY.md/website (content change on already-public channels) |
| F-3 | Decide whether to publish release artifacts to a public OCI registry (community channel) |
| F-4 | Legal opinion on redistributing distro packages in osrepo (13.2 #5) — releases proceed per 13.1 #30 |
