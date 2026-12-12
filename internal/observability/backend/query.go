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

package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	// ClusterIDLabel 是每条序列上标识集群的标签：写入时由 write 包盖上，查询时作 extra_label 过滤。
	// 值是不可变的集群 ID，不存集群名（决定 OB-9：集群名删除后可以复用）。
	ClusterIDLabel = "cluster_id"

	// maxExprBytes 是查询表达式的上限。表达式只来自编译进网关的固定目录，远小于它；这里只防调用方
	// 传错东西。
	maxExprBytes = 16 << 10
)

// 结果类型（Prometheus 查询 API 的 resultType）。
const (
	ResultMatrix = "matrix"
	ResultVector = "vector"
	ResultScalar = "scalar"
)

// Result 是一次查询的结果，已按类型解码；不保留后端的原始字节（硬约束 5：响应由网关按自己的格式
// 重新序列化）。
type Result struct {
	// Type 是 ResultMatrix（区间查询）、ResultVector（即时查询）或 ResultScalar。scalar 解码成一条
	// 没有标签、只有一个点的序列。resultType 为 string 或别的值时整个响应按 ErrBadResponse 拒绝。
	Type string
	// Series 是结果序列，顺序同后端。
	Series []Series
	// Warnings 是后端给的警告（例如结果被截断），可能为空。
	Warnings []string
}

// Series 是一条序列。Metric 是后端返回的全部标签，调用方只挑自己目录里列出的标签往外给。
type Series struct {
	Metric map[string]string
	Points []Point
}

// Point 是一个点。
type Point struct {
	// TimestampMillis 是 Unix 毫秒（查询 API 的时间戳是秒，带至多三位小数）。
	TimestampMillis int64
	// Value 是后端给的数值文本，已确认能被 strconv.ParseFloat 解析（包括 NaN、+Inf、-Inf）。
	Value string
}

// Time 返回点的时间。
func (p Point) Time() time.Time { return time.UnixMilli(p.TimestampMillis) }

// QueryRange 执行区间查询（POST /api/v1/query_range）。expr 来自固定目录，clusterID 是已解析、
// 已授权的集群 ID，不能为空。
func (c *Client) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration, clusterID string) (*Result, error) {
	if step <= 0 {
		return nil, errors.New("observability backend: step must be positive")
	}
	if end.Before(start) {
		return nil, errors.New("observability backend: end is before start")
	}
	form := url.Values{
		"start": {formatTime(start)},
		"end":   {formatTime(end)},
		"step":  {strconv.FormatFloat(step.Seconds(), 'f', -1, 64)},
	}
	return c.query(ctx, c.queryRangeURL, expr, clusterID, form)
}

// Query 执行即时查询（POST /api/v1/query）。at 为零值时由后端取当前时间。
func (c *Client) Query(ctx context.Context, expr string, at time.Time, clusterID string) (*Result, error) {
	form := url.Values{}
	if !at.IsZero() {
		form.Set("time", formatTime(at))
	}
	return c.query(ctx, c.queryURL, expr, clusterID, form)
}

func formatTime(t time.Time) string {
	ms := t.UnixMilli()
	if ms%1000 == 0 {
		return strconv.FormatInt(ms/1000, 10)
	}
	return strconv.FormatFloat(float64(ms)/1000, 'f', 3, 64)
}

func (c *Client) query(ctx context.Context, endpoint, expr, clusterID string, form url.Values) (*Result, error) {
	if expr == "" || len(expr) > maxExprBytes {
		return nil, fmt.Errorf("observability backend: query expression must be 1..%d bytes", maxExprBytes)
	}
	// 集群 ID 的字符集同 Cluster 的 spec.clusterID（DNS 标签）。这里再查一遍：extra_label 是后端按
	// “名=值”切开的参数，值里不该有能改变解析的字符；空值则意味着没有集群过滤，绝不能发出去。
	if errs := validation.IsDNS1123Label(clusterID); len(errs) > 0 {
		return nil, fmt.Errorf("observability backend: invalid cluster ID %q: %s", clusterID, strings.Join(errs, "; "))
	}
	authz, err := c.authorization(ctx)
	if err != nil {
		return nil, err
	}
	timeout := c.queryTimeout
	if dl, ok := ctx.Deadline(); ok {
		// 截止时间是真实时钟上的，用 time.Until 而不是 c.now。
		if rest := time.Until(dl); rest < timeout {
			timeout = rest
		}
	}
	if timeout <= 0 {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, context.DeadlineExceeded)
	}
	form.Set("query", expr)
	form.Set("extra_label", ClusterIDLabel+"="+clusterID)
	// 后端的 timeout 取整到秒、至少 1 秒；网关这边的截止时间不变，先到的一方停下。
	form.Set("timeout", strconv.FormatInt(int64(math.Ceil(timeout.Seconds())), 10)+"s")

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("observability backend: build query request: %w", err)
	}
	req.Header = http.Header{
		"Content-Type":  {"application/x-www-form-urlencoded"},
		"Accept":        {"application/json"},
		"Authorization": {authz},
		"User-Agent":    {""},
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read response: %w", ErrUnavailable, err)
	}
	if len(body) > MaxResponseBytes {
		return nil, ErrResponseTooLarge
	}
	if resp.StatusCode != http.StatusOK {
		c.noteStatus(resp.StatusCode)
		return nil, statusError(resp.StatusCode, body)
	}
	return decodeResult(body)
}

// apiResponse 是 Prometheus 查询 API 的响应外层。未知字段（VictoriaMetrics 的 stats、isPartial 等）
// 忽略。
type apiResponse struct {
	Status    string          `json:"status"`
	Data      json.RawMessage `json:"data"`
	ErrorType string          `json:"errorType"`
	Error     string          `json:"error"`
	Warnings  []string        `json:"warnings"`
}

type apiData struct {
	ResultType string          `json:"resultType"`
	Result     json.RawMessage `json:"result"`
}

type apiSeries struct {
	Metric map[string]string `json:"metric"`
	Value  *Point            `json:"value"`
	Values []Point           `json:"values"`
}

func statusError(code int, body []byte) error {
	var r apiResponse
	if json.Unmarshal(body, &r) == nil && (r.Error != "" || r.ErrorType != "") {
		return &StatusError{Code: code, ErrorType: sanitize([]byte(r.ErrorType)), Message: sanitize([]byte(r.Error))}
	}
	return &StatusError{Code: code, Message: sanitize(body)}
}

func decodeResult(body []byte) (*Result, error) {
	var r apiResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadResponse, err)
	}
	if r.Status != "success" {
		return nil, fmt.Errorf("%w: status %q (%s: %s)", ErrBadResponse, sanitize([]byte(r.Status)),
			sanitize([]byte(r.ErrorType)), sanitize([]byte(r.Error)))
	}
	var d apiData
	if err := strictUnmarshal(r.Data, &d); err != nil {
		return nil, fmt.Errorf("%w: data: %w", ErrBadResponse, err)
	}
	res := &Result{Type: d.ResultType, Warnings: r.Warnings}
	switch d.ResultType {
	case ResultMatrix, ResultVector:
		var ss []apiSeries
		if err := strictUnmarshal(d.Result, &ss); err != nil {
			return nil, fmt.Errorf("%w: result: %w", ErrBadResponse, err)
		}
		res.Series = make([]Series, 0, len(ss))
		for i, s := range ss {
			out := Series{Metric: s.Metric}
			if out.Metric == nil {
				out.Metric = map[string]string{}
			}
			switch {
			case d.ResultType == ResultMatrix && s.Value == nil:
				out.Points = s.Values
			case d.ResultType == ResultVector && s.Values == nil && s.Value != nil:
				out.Points = []Point{*s.Value}
			default:
				return nil, fmt.Errorf("%w: series %d does not match result type %q", ErrBadResponse, i, d.ResultType)
			}
			res.Series = append(res.Series, out)
		}
	case ResultScalar:
		var p Point
		if err := strictUnmarshal(d.Result, &p); err != nil {
			return nil, fmt.Errorf("%w: result: %w", ErrBadResponse, err)
		}
		res.Series = []Series{{Metric: map[string]string{}, Points: []Point{p}}}
	default:
		return nil, fmt.Errorf("%w: unsupported result type %q", ErrBadResponse, sanitize([]byte(d.ResultType)))
	}
	return res, nil
}

// strictUnmarshal 要求 raw 存在且不是 null：缺了 data 或 result 的响应不当成空结果。
func strictUnmarshal(raw json.RawMessage, v any) error {
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return errors.New("missing")
	}
	return json.Unmarshal(raw, v)
}

// UnmarshalJSON 解码查询 API 的点 [<Unix 秒>, "<数值>"]：恰好两项，第一项是数字，第二项是能被
// strconv.ParseFloat 解析的字符串。
func (p *Point) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	if len(raw) != 2 {
		return fmt.Errorf("point must have 2 elements, got %d", len(raw))
	}
	var ts json.Number
	if err := json.Unmarshal(raw[0], &ts); err != nil {
		return fmt.Errorf("point timestamp: %w", err)
	}
	sec, err := ts.Float64()
	if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) || math.Abs(sec) > 1e15 {
		return fmt.Errorf("point timestamp %q is not a finite number", ts.String())
	}
	var v string
	if err := json.Unmarshal(raw[1], &v); err != nil {
		return fmt.Errorf("point value: %w", err)
	}
	// 溢出也算能解析：ParseFloat 对超范围的值返回 ±Inf 与 ErrRange。
	if _, err := strconv.ParseFloat(v, 64); err != nil && !errors.Is(err, strconv.ErrRange) {
		return fmt.Errorf("point value %q is not a number", sanitize([]byte(v)))
	}
	p.TimestampMillis = int64(math.Round(sec * 1000))
	p.Value = v
	return nil
}
