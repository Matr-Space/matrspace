/*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package mirror 是 matrctl mirror push 与 mirror verify 的算法（实现规格 supplychain §11.2，出口标准第 5 条）。
//
// Push 把一个版本的全部制品（基础包、离线软件源包、GPU 包）从离线包目录或仓库复制到另一个仓库或 OCI
// layout：digest 不变，签名与 SBOM 等 referrer 一并复制，目标没有 Referrers API 时写回退标签。版本清单
// 最后复制，是提交点：读者看到清单时，它列出的制品都已在目标里。
//
// Verify 只连给定的端点，离线完成：根公钥验清单 → 按清单逐个制品核对 digest（默认深度，逐个 blob 重算）
// → 发版公钥验每个制品的签名 → SBOM 在场且是 SPDX 2.3 → 系统镜像包的子项、离线软件源的元数据与清单
// 一致 → 标签指向清单里的 digest（标签从不用于解析，只报告）。
//
// 两者都不做防降级检查：搬运、校验旧版本是正当的（决定 K-103）。
package mirror

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"

	"github.com/opencontainers/go-digest"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote/errcode"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
	"matrspace.com/matrspace/internal/supplychain/stage"
)

// 问题的原因，写进报告（matrctl 按它们定退出码：Unreachable 是环境问题，退出码 4；其余是校验或复制
// 失败，退出码 1，实现规格 supplychain §11.1）。
const (
	ReasonMissing                = "Missing"
	ReasonDigestMismatch         = "DigestMismatch"
	ReasonMalformed              = "Malformed"
	ReasonSignatureUnavailable   = sigverify.ReasonSignatureUnavailable
	ReasonSignatureInvalid       = sigverify.ReasonSignatureInvalid
	ReasonSBOMMissing            = "SBOMMissing"
	ReasonSBOMInvalid            = "SBOMInvalid"
	ReasonHostImagesMismatch     = "HostImagesMismatch"
	ReasonOSRepoMetadataMismatch = "OSRepoMetadataMismatch"
	ReasonTagMismatch            = "TagMismatch"
	ReasonTagConflict            = "TagConflict"
	ReasonUnreachable            = "Unreachable"
	ReasonFailed                 = "Failed"
)

// Problem 是一条失败或告警。
type Problem struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

func problem(err error) Problem { return Problem{Reason: Reason(err), Message: err.Error()} }

// SBOMReport 是一份 SBOM 的核对结果。
type SBOMReport struct {
	Digest digest.Digest `json:"digest"`
	Scope  string        `json:"scope"`
	Found  bool          `json:"found"`
	// File 是 --sbom-out 写出的文件。
	File string `json:"file,omitempty"`
}

// ArtifactReport 是一个制品的核对结果。
type ArtifactReport struct {
	Name       string        `json:"name"`
	Kind       string        `json:"kind"`
	Package    string        `json:"package"`
	Repository string        `json:"repository"`
	Tag        string        `json:"tag"`
	Digest     digest.Digest `json:"digest"`
	Verified   bool          `json:"verified"`
	Problems   []Problem     `json:"problems,omitempty"`
	Warnings   []Problem     `json:"warnings,omitempty"`
	// SignatureSource 是签名从哪几条路找到的（referrers-api、fallback-tag、layout）。
	SignatureSource string `json:"signatureSource,omitempty"`
	// SignedBy 是验过签名的发版公钥标识。
	SignedBy []string     `json:"signedBy,omitempty"`
	SBOMs    []SBOMReport `json:"sboms,omitempty"`
	// Manifests、Blobs、BytesHashed 是走过的图：深度核对时 BytesHashed 是重算过的字节数。
	Manifests   int   `json:"manifests"`
	Blobs       int   `json:"blobs"`
	BytesHashed int64 `json:"bytesHashed"`
}

// VerifyReport 是一次 Verify 的结果。
type VerifyReport struct {
	Endpoint       string        `json:"endpoint"`
	Version        string        `json:"version,omitempty"`
	ManifestDigest digest.Digest `json:"manifestDigest,omitempty"`
	// RootFingerprints 是验过版本清单的根公钥指纹；DevRoots 表示其中有开发根。
	RootFingerprints []string `json:"rootFingerprints,omitempty"`
	DevRoots         bool     `json:"devRoots,omitempty"`
	// Mode 是 deep 或 shallow。
	Mode      string           `json:"mode"`
	Packages  []string         `json:"packages,omitempty"`
	Artifacts []ArtifactReport `json:"artifacts,omitempty"`
	// Problems 是不属于某个制品的失败（取不到或验不过版本清单、包不在场等）。
	Problems []Problem `json:"problems,omitempty"`
	OK       bool      `json:"ok"`
	Failed   int       `json:"failed"`
	Warnings int       `json:"warnings"`
	// DurationMillis 是耗时。
	DurationMillis int64 `json:"durationMillis"`
}

// Environmental 表示失败里有环境问题（仓库不可达、认证、限流）：matrctl 的退出码 4。
func (r *VerifyReport) Environmental() bool {
	if r == nil {
		return false
	}
	for _, p := range r.Problems {
		if p.Reason == ReasonUnreachable {
			return true
		}
	}
	for _, a := range r.Artifacts {
		for _, p := range a.Problems {
			if p.Reason == ReasonUnreachable {
				return true
			}
		}
	}
	return false
}

// PushedArtifact 是一个制品的复制结果（实现规格 supplychain §11.2 Push 第 6 步）。
type PushedArtifact struct {
	Name    string        `json:"name"`
	Package string        `json:"package,omitempty"`
	Digest  digest.Digest `json:"digest"`
	// Source 是从哪个端点复制的，Target 是目标仓库。
	Source string `json:"source"`
	Target string `json:"target"`
	Tag    string `json:"tag"`
	// BytesUploaded 是实际传输的字节数（重复运行时为 0）；NodesCopied、NodesSkipped、NodesMounted 是节点数。
	BytesUploaded int64 `json:"bytesUploaded"`
	NodesCopied   int   `json:"nodesCopied"`
	NodesSkipped  int   `json:"nodesSkipped"`
	NodesMounted  int   `json:"nodesMounted"`
	// ReferrersCopied 是复制的签名、SBOM 等 referrer 数；ReferrerSourceAtSource 是在源里找到它们的路。
	ReferrersCopied        int    `json:"referrersCopied"`
	ReferrerSourceAtSource string `json:"referrerSourceAtSource,omitempty"`
	// TargetReferrersAPI 是目标仓库的 Referrers API 能力（layout 为空）；FallbackTagWritten 表示目标没有
	// API、referrer 经回退标签索引。
	TargetReferrersAPI *bool  `json:"targetReferrersAPI,omitempty"`
	FallbackTagWritten bool   `json:"fallbackTagWritten"`
	Reason             string `json:"reason,omitempty"`
	Error              string `json:"error,omitempty"`
}

// PushReport 是一次 Push 的结果。
type PushReport struct {
	Version        string           `json:"version,omitempty"`
	ManifestDigest digest.Digest    `json:"manifestDigest,omitempty"`
	Sources        []string         `json:"sources"`
	Target         string           `json:"target"`
	Packages       []string         `json:"packages,omitempty"`
	Artifacts      []PushedArtifact `json:"artifacts,omitempty"`
	// Manifest 是版本清单的复制结果；有制品复制失败时不复制清单，为空。
	Manifest      *PushedArtifact `json:"manifest,omitempty"`
	BytesUploaded int64           `json:"bytesUploaded"`
	Failed        int             `json:"failed"`
	// Problems 是不属于某个制品的失败（清单、范围）。
	Problems []Problem `json:"problems,omitempty"`
	// Verify 是推送之后对目标的浅层核对；--skip-verify 时为空。
	Verify         *VerifyReport `json:"verify,omitempty"`
	OK             bool          `json:"ok"`
	DurationMillis int64         `json:"durationMillis"`
}

// Environmental 表示失败里有环境问题。
func (r *PushReport) Environmental() bool {
	if r == nil {
		return false
	}
	for _, p := range r.Problems {
		if p.Reason == ReasonUnreachable {
			return true
		}
	}
	for _, a := range r.Artifacts {
		if a.Reason == ReasonUnreachable {
			return true
		}
	}
	if r.Manifest != nil && r.Manifest.Reason == ReasonUnreachable {
		return true
	}
	return r.Verify.Environmental()
}

// Reason 给错误归类，返回 Reason* 之一。
func Reason(err error) string {
	if err == nil {
		return ""
	}
	var se *sbomError
	if errors.As(err, &se) {
		return se.reason
	}
	switch {
	case errors.Is(err, sigverify.ErrSignatureInvalid):
		return ReasonSignatureInvalid
	case errors.Is(err, sigverify.ErrSignatureUnavailable):
		return ReasonSignatureUnavailable
	case errors.Is(err, stage.ErrHostImagesMismatch):
		return ReasonHostImagesMismatch
	case errors.Is(err, stage.ErrOSRepoMetadataMismatch):
		return ReasonOSRepoMetadataMismatch
	case errors.Is(err, stage.ErrContentMismatch), errors.Is(err, content.ErrMismatchedDigest),
		errors.Is(err, content.ErrTrailingData), errors.Is(err, content.ErrInvalidDescriptorSize):
		return ReasonDigestMismatch
	case errors.Is(err, stage.ErrMissing), errors.Is(err, manifest.ErrNotFound), errors.Is(err, errdef.ErrNotFound),
		errors.Is(err, ErrNoManifest), errors.Is(err, ErrIncomplete), status(err) == http.StatusNotFound:
		return ReasonMissing
	case errors.Is(err, stage.ErrMalformed), errors.Is(err, manifest.ErrMalformed), errors.Is(err, manifest.ErrInvalid),
		errors.Is(err, manifest.ErrVersionMismatch), errors.Is(err, stage.ErrSizeLimit), errors.Is(err, stage.ErrUnsafeEntry):
		return ReasonMalformed
	case errors.Is(err, oci.ErrTagConflict):
		return ReasonTagConflict
	case transient(err):
		return ReasonUnreachable
	}
	return ReasonFailed
}

func status(err error) int {
	var er *errcode.ErrorResponse
	if errors.As(err, &er) {
		return er.StatusCode
	}
	return 0
}

// transient 判断错误是不是环境问题：连接、超时、认证、限流、5xx、调用方取消。
func transient(err error) bool {
	switch s := status(err); {
	case s == http.StatusUnauthorized, s == http.StatusForbidden, s == http.StatusRequestTimeout, s == http.StatusTooManyRequests:
		return true
	case s >= 500:
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
