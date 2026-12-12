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

package query

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"matrspace.com/matrspace/internal/observability/catalog"
)

// 参数名。
const (
	paramCluster = "cluster"
	paramStart   = "start"
	paramEnd     = "end"
	paramStep    = "step"
	paramTime    = "time"
)

var (
	// 各路由接受的参数（obs §4.5 的表）。query/{id} 在访问检查之前只按并集核对，查到查询的类别之后
	// 再按类别核对（区间查询不收 time，即时查询不收 start、end、step）。
	accessParams  = []string{paramCluster}
	queryParams   = []string{paramCluster, paramStart, paramEnd, paramStep, paramTime}
	rangeParams   = []string{paramCluster, paramStart, paramEnd, paramStep}
	instantParams = []string{paramCluster, paramTime}
)

const (
	// maxRawQuery 是查询串的上限。合法的请求不到 100 字节；再长的只可能是探测或误用。
	maxRawQuery = 1024
	// maxClusterName 是集群名的上限（Cluster 的 CEL 规则：集群名是不超过 50 个字符的 DNS 标签，
	// 因为它要拼进 matr-cluster-<名>）。
	maxClusterName = 50

	// maxFutureSkew 是 end、time 允许超过当前时间的量，容忍客户端与网关的时钟差。
	maxFutureSkew = 60 * time.Second
	// targetPoints 是区间查询自动步长的目标点数：步长至少取跨度的 1/240，控制台的图不需要更密。
	targetPoints = 240
	// stepGranularity 是自动步长的取整粒度，与采集间隔相同。
	stepGranularity = 30 * time.Second
	// maxStep 是步长上限。
	maxStep = time.Hour
)

// paramError 是参数不合要求，处理器回 400。消息里引用的客户端输入都截短过。
type paramError struct{ msg string }

func (e *paramError) Error() string { return e.msg }

func badParam(format string, args ...any) error {
	return &paramError{msg: fmt.Sprintf(format, args...)}
}

// parseParams 按白名单解析查询串：每个参数至多出现一次，不认识的参数一律拒绝。
func parseParams(raw string, allowed []string) (map[string]string, error) {
	if len(raw) > maxRawQuery {
		return nil, badParam("query string is longer than %d bytes", maxRawQuery)
	}
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return nil, badParam("malformed query string")
	}
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	// 按名字排序后逐个核对，多处不合要求时报哪一处是确定的。
	slices.Sort(keys)
	out := make(map[string]string, len(vals))
	for _, k := range keys {
		if !slices.Contains(allowed, k) {
			return nil, badParam("unsupported parameter %q", clip(k, 64))
		}
		if v := vals[k]; len(v) != 1 {
			return nil, badParam("parameter %q must be given exactly once", k)
		}
		out[k] = vals[k][0]
	}
	return out, nil
}

// onlyParams 确认 p 里的参数都在 allowed 里（按查询类别的二次核对）。
func onlyParams(p map[string]string, allowed []string, kind catalog.Kind) error {
	keys := make([]string, 0, len(p))
	for k := range p {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if !slices.Contains(allowed, k) {
			return badParam("parameter %q does not apply to %s queries", k, kind)
		}
	}
	return nil
}

var clusterNamePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// clusterName 取出并校验必填的集群名。
func clusterName(p map[string]string) (string, error) {
	name, ok := p[paramCluster]
	if !ok {
		return "", badParam("parameter %q is required", paramCluster)
	}
	if len(name) > maxClusterName || !clusterNamePattern.MatchString(name) {
		return "", badParam("parameter %q must be a cluster name (a DNS label of at most %d characters)", paramCluster, maxClusterName)
	}
	return name, nil
}

// window 是一次查询的时间参数，都已校验过。
type window struct {
	// 区间查询：start < end，end-start 不超过查询的 MaxRange，step 在 [MinStep, 1h]。
	start, end time.Time
	step       time.Duration
	// 即时查询的求值时间。
	at time.Time
}

// 时间参数只收十进制的 Unix 秒（obs §4.5），不收 RFC 3339、小数与符号：控制台只发整数，越窄越好核对。
var (
	unixSecondsPattern = regexp.MustCompile(`^[0-9]{1,11}$`)
	stepPattern        = regexp.MustCompile(`^[0-9]{1,5}$`)
)

func parseUnix(p map[string]string, name string) (time.Time, bool, error) {
	s, ok := p[name]
	if !ok {
		return time.Time{}, false, nil
	}
	if !unixSecondsPattern.MatchString(s) {
		return time.Time{}, false, badParam("parameter %q must be a Unix time in whole seconds", name)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}, false, badParam("parameter %q must be a Unix time in whole seconds", name)
	}
	return time.Unix(n, 0), true, nil
}

// rangeWindow 校验区间查询的时间参数并算出步长（obs §4.5 第 8 步）：
//
//   - end 缺省为当前时间，不得晚于当前时间 60 秒以上；
//   - start 缺省为 end 减去查询的 DefaultRange（早于保留期时截到保留期起点）；给出时不得早于保留期；
//   - start < end，end-start 不超过 MaxRange；
//   - 步长 = max(MinStep, 跨度/240 向上取整到 30 秒, 调用者给的 step)，不得超过 1 小时。
func rangeWindow(q catalog.FixedQuery, p map[string]string, now time.Time, retention time.Duration) (window, error) {
	oldest := now.Add(-retention)
	end, ok, err := parseUnix(p, paramEnd)
	if err != nil {
		return window{}, err
	}
	if !ok {
		end = now
	}
	if end.After(now.Add(maxFutureSkew)) {
		return window{}, badParam("parameter %q is in the future", paramEnd)
	}
	if !end.After(oldest) {
		return window{}, badParam("parameter %q is older than the retention period (%s)", paramEnd, formatDuration(retention))
	}
	start, ok, err := parseUnix(p, paramStart)
	if err != nil {
		return window{}, err
	}
	switch {
	case ok && start.Before(oldest):
		return window{}, badParam("parameter %q is older than the retention period (%s)", paramStart, formatDuration(retention))
	case !ok:
		start = end.Add(-q.DefaultRange)
		if start.Before(oldest) {
			// 只截缺省值；调用者明确给出的 start 不改，直接拒绝（上面）。
			start = time.Unix(oldest.Unix()+1, 0)
		}
	}
	if !start.Before(end) {
		return window{}, badParam("parameter %q must be earlier than %q", paramStart, paramEnd)
	}
	span := end.Sub(start)
	if span > q.MaxRange {
		return window{}, badParam("the time range must not exceed %s", formatDuration(q.MaxRange))
	}
	step := max(q.MinStep, autoStep(span))
	if s, ok := p[paramStep]; ok {
		if !stepPattern.MatchString(s) {
			return window{}, badParam("parameter %q must be a whole number of seconds", paramStep)
		}
		n, _ := strconv.Atoi(s) // 正则已限定为至多 5 位数字
		if n <= 0 {
			return window{}, badParam("parameter %q must be positive", paramStep)
		}
		step = max(step, time.Duration(n)*time.Second)
	}
	if step > maxStep {
		return window{}, badParam("parameter %q must not exceed %s", paramStep, formatDuration(maxStep))
	}
	return window{start: start, end: end, step: step}, nil
}

// autoStep 是跨度的 1/240 向上取整到 30 秒。
func autoStep(span time.Duration) time.Duration {
	per := (span + targetPoints - 1) / targetPoints
	n := int64((per + stepGranularity - 1) / stepGranularity) // 向上取整的 30 秒个数
	return time.Duration(n) * stepGranularity
}

// instantWindow 校验即时查询的 time：缺省为当前时间，不得晚于当前时间 60 秒以上，不得早于保留期。
func instantWindow(p map[string]string, now time.Time, retention time.Duration) (window, error) {
	at, ok, err := parseUnix(p, paramTime)
	if err != nil {
		return window{}, err
	}
	if !ok {
		at = now
	}
	if at.After(now.Add(maxFutureSkew)) {
		return window{}, badParam("parameter %q is in the future", paramTime)
	}
	if at.Before(now.Add(-retention)) {
		return window{}, badParam("parameter %q is older than the retention period (%s)", paramTime, formatDuration(retention))
	}
	return window{at: at}, nil
}

// formatDuration 把整秒的时长写成 1h、168h、30s 这样的短形式（目录与错误消息里用）。
func formatDuration(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	default:
		return strconv.FormatInt(int64(d/time.Second), 10) + "s"
	}
}

// clip 把 s 截到至多 n 字节，不切开 UTF-8 字符；无效的 UTF-8 留给 encoding/json 替换。
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := n
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i]
}
