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

package oci

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry"
	"oras.land/oras-go/v2/registry/remote/errcode"
)

// MaxMetadataBytes 是按描述符取回 manifest、index 等 JSON 的上限。描述符可能来自不受信的回退索引，
// 不设上限时一个写着巨大 size 的描述符就能让进程读入任意多的数据。
const MaxMetadataBytes = 4 << 20

// ReferrersReport 分别记下经 Referrers API、回退标签与 layout 前驱各找到了什么（RFC 0003 §4.6 的“发现”）。
type ReferrersReport struct {
	// Subject 是被查询的制品。
	Subject digest.Digest `json:"subject"`
	// APIAvailable 表示远端仓库的 Referrers API 应答了这次查询；layout 恒为假。
	APIAvailable bool `json:"apiAvailable"`
	// APIError 是 API 不可用的原因（404、内容类型不对等）。
	APIError string `json:"apiError,omitempty"`
	// API 是经 Referrers API 找到的 referrer。
	API []ocispec.Descriptor `json:"api,omitempty"`
	// FallbackTag 是回退标签 sha256-<hex>；layout 为空。
	FallbackTag string `json:"fallbackTag,omitempty"`
	// Fallback 是经回退标签的索引找到的 referrer。
	Fallback []ocispec.Descriptor `json:"fallback,omitempty"`
	// FallbackError 是 API 已经应答、回退标签的索引内容不对时的原因（超过上限、不是合法 JSON 等）；
	// 这时 Fallback 为空。传输错误不记在这里，Discover 直接报错。
	FallbackError string `json:"fallbackError,omitempty"`
	// Layout 是 layout 里按前驱找到的 referrer。
	Layout []ocispec.Descriptor `json:"layout,omitempty"`
}

// All 合并各条路找到的 referrer，按 digest 去重，保持先 API、再回退标签、再 layout 的顺序。
func (r ReferrersReport) All() []ocispec.Descriptor {
	seen := map[digest.Digest]bool{}
	var out []ocispec.Descriptor
	for _, l := range [][]ocispec.Descriptor{r.API, r.Fallback, r.Layout} {
		for _, d := range l {
			if !seen[d.Digest] {
				seen[d.Digest] = true
				out = append(out, d)
			}
		}
	}
	return out
}

// Source 说明 referrer 是从哪几条路找到的，如 "referrers-api+fallback-tag"；都没有时是 "none"。
func (r ReferrersReport) Source() string {
	var s []string
	if len(r.API) > 0 {
		s = append(s, "referrers-api")
	}
	if len(r.Fallback) > 0 {
		s = append(s, "fallback-tag")
	}
	if len(r.Layout) > 0 {
		s = append(s, "layout")
	}
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, "+")
}

// FallbackTagFor 返回 subject 的回退标签 sha256-<hex>。
func FallbackTagFor(subject digest.Digest) string {
	return strings.Replace(subject.String(), ":", "-", 1)
}

// Discover 查找仓库 r 里以 subject 为 subject 的全部 referrer。远端仓库两条路都查、结果合并：
// 有 Referrers API 的仓库（zot、Harbor）走 API，没有的（distribution）由客户端维护回退标签，
// 经别的工具复制过来的内容可能只在其中一处（验证 10 §5.2、§5.9）。layout 按前驱查。
//
// API 已经应答时，回退标签的索引内容不对（超过上限、不是合法 JSON 等）只记进 FallbackError、照样返回：
// 在有 API 的仓库里 sha256-<hex> 只是普通标签，能往仓库推送的人都能写，一个坏索引不应让这个制品的验签
// 与复制都失败。取的过程出了传输错误（连接、认证、限流、5xx）仍然报错，由调用方重试：回退索引里可能有
// API 里没有的签名（验证 10 §5.9），不能因为一次故障就当作没有。API 不可用时回退标签是唯一的来源，
// 读不出来就报错。不存在（NOT_FOUND、NAME_UNKNOWN）不算出错。
func (e Endpoint) Discover(ctx context.Context, r string, subject ocispec.Descriptor) (ReferrersReport, error) {
	rep := ReferrersReport{Subject: subject.Digest}
	if e.state == nil {
		return rep, ErrEndpointNotInitialized
	}
	if e.IsLayout() {
		t, err := e.Repo(r)
		if err != nil {
			return rep, err
		}
		refs, err := registry.Referrers(ctx, t.(*layoutRepo), subject, "")
		if err != nil {
			return rep, fmt.Errorf("oci: list referrers in layout: %w", err)
		}
		rep.Layout = refs
		return rep, nil
	}
	rep.FallbackTag = FallbackTagFor(subject.Digest)

	// 1. Referrers API（强制只走 API，由 oras-go 处理认证范围与分页）。
	api, err := e.newRemote(r)
	if err != nil {
		return rep, err
	}
	if err := api.SetReferrersCapability(true); err != nil {
		return rep, err
	}
	err = api.Referrers(ctx, subject, "", func(refs []ocispec.Descriptor) error {
		rep.API = append(rep.API, refs...)
		return nil
	})
	switch {
	case err == nil:
		rep.APIAvailable = true
	case apiUnavailable(err):
		rep.APIError = err.Error()
	default:
		return rep, fmt.Errorf("oci: referrers API of %s: %w", e.RepoRef(r), err)
	}

	// 2. 回退标签（强制只走标签）。
	fb, err := e.newRemote(r)
	if err != nil {
		return rep, err
	}
	if err := fb.SetReferrersCapability(false); err != nil {
		return rep, err
	}
	err = fb.Referrers(ctx, subject, "", func(refs []ocispec.Descriptor) error {
		rep.Fallback = append(rep.Fallback, refs...)
		return nil
	})
	if err != nil && !errors.Is(err, errdef.ErrNotFound) && !isNameUnknown(err) {
		err = fmt.Errorf("oci: fallback tag %s of %s: %w", rep.FallbackTag, e.RepoRef(r), err)
		if !rep.APIAvailable || transient(err) {
			return rep, err
		}
		rep.Fallback = nil
		rep.FallbackError = err.Error()
	}
	return rep, nil
}

// ProbeReferrersAPI 探测远端仓库 r 是否提供 Referrers API（应答 200 且内容是 OCI index），并记下结果，
// 之后 Repo(r) 打开的仓库按它推送 referrer。仓库要已经存在（至少推过 subject）：不存在的仓库有的实现
// 一律回 404，会被误判为没有 API（验证 10 §5.2）。layout 端点返回 false。
func (e Endpoint) ProbeReferrersAPI(ctx context.Context, r string, subject ocispec.Descriptor) (bool, error) {
	if e.state == nil {
		return false, ErrEndpointNotInitialized
	}
	if e.IsLayout() {
		return false, nil
	}
	if ok, known := e.referrersCapability(r); known {
		return ok, nil
	}
	rr, err := e.newRemote(r)
	if err != nil {
		return false, err
	}
	if err := rr.SetReferrersCapability(true); err != nil {
		return false, err
	}
	err = rr.Referrers(ctx, subject, "", func([]ocispec.Descriptor) error { return nil })
	var ok bool
	switch {
	case err == nil:
		ok = true
	case isNameUnknown(err):
		return false, fmt.Errorf("oci: probe referrers API of %s before the repository exists: %w", e.RepoRef(r), err)
	case apiUnavailable(err):
		ok = false
	default:
		return false, fmt.Errorf("oci: probe referrers API of %s: %w", e.RepoRef(r), err)
	}
	e.setReferrersCapability(r, ok)
	return ok, nil
}

// apiUnavailable 判断 Referrers API 的错误是不是“没有这个接口”：oras-go 把 404 与内容类型不对归为
// ErrUnsupported；有的仓库对不认识的路径回 400、405，也按没有接口处理。认证失败、限流、5xx 与网络错误
// 不在其列，交给调用方报错，免得把一次故障当成“没有签名”。
func apiUnavailable(err error) bool {
	if errors.Is(err, errdef.ErrUnsupported) {
		return true
	}
	var er *errcode.ErrorResponse
	if errors.As(err, &er) {
		switch er.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
			return false
		}
		return er.StatusCode >= 400 && er.StatusCode < 500
	}
	return false
}

// transient 判断错误是不是取的过程本身出了问题（连接中断、超时、认证、限流、5xx、调用方取消），
// 而不是取到的内容不对：前者重试可能就好了。
func transient(err error) bool {
	var er *errcode.ErrorResponse
	if errors.As(err, &er) {
		switch er.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusRequestTimeout, http.StatusTooManyRequests:
			return true
		}
		return er.StatusCode >= 500
	}
	var ne net.Error
	return errors.As(err, &ne) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// isNameUnknown 判断错误是不是“仓库不存在”（NAME_UNKNOWN）。
func isNameUnknown(err error) bool {
	var er *errcode.ErrorResponse
	if errors.As(err, &er) {
		for _, e := range er.Errors {
			if e.Code == errcode.ErrorCodeNameUnknown {
				return true
			}
		}
	}
	return false
}

// Tags 按字典序列出仓库的标签，滤掉回退标签 sha256-<hex>（验证 10 §5.5：只有回退标签的仓库里，
// 标签列表里有它们）。
func Tags(ctx context.Context, t registry.TagLister) ([]string, error) {
	var out []string
	err := t.Tags(ctx, "", func(tags []string) error {
		for _, tag := range tags {
			if !FallbackTagRE.MatchString(tag) {
				out = append(out, tag)
			}
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// FetchJSON 按描述符取回内容（oras-go 按 digest 与大小核对），超过 MaxMetadataBytes 的拒绝；
// v 不为 nil 时解码进 v。返回原始字节。
func FetchJSON(ctx context.Context, f content.Fetcher, d ocispec.Descriptor, v any) ([]byte, error) {
	if d.Size < 0 || d.Size > MaxMetadataBytes {
		return nil, fmt.Errorf("oci: %s is %d bytes, over the %d-byte metadata limit", d.Digest, d.Size, MaxMetadataBytes)
	}
	b, err := content.FetchAll(ctx, f, d)
	if err != nil {
		return nil, err
	}
	if v != nil {
		if err := json.Unmarshal(b, v); err != nil {
			return b, fmt.Errorf("oci: decode %s: %w", d.Digest, err)
		}
	}
	return b, nil
}
