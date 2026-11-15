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

package auditlog

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
)

// gwRecord 是网关审计记录里关联要用的字段。
type gwRecord struct {
	RID       string `json:"rid"`
	JTI       string `json:"jti"`
	Cluster   string `json:"cluster"`
	Route     string `json:"route"`
	Channel   string `json:"channel"`
	MCPClient string `json:"mcpClient"`
	MCPTool   string `json:"mcpTool"`
	MCPCall   string `json:"mcpCall"`
	Ext       string `json:"ext"`
	Method    string `json:"method"`
	URI       string `json:"uri"`
	Status    int    `json:"status"`
	UpAudit   string `json:"upstreamAuditID"`
}

// loadAll 读整个审计日志，按 auditID 建索引。
func loadAll(path string) (map[string][]Event, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string][]Event{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var e Event
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		out[e.AuditID] = append(out[e.AuditID], e)
	}
	return out, sc.Err()
}

func extraOf(e Event) map[string]any {
	if e.ImpersonatedUser == nil {
		return nil
	}
	m, _ := e.ImpersonatedUser["extra"].(map[string]any)
	return m
}

func first(m map[string]any, k string) string {
	vs, _ := m[k].([]any)
	if len(vs) == 0 {
		return ""
	}
	s, _ := vs[0].(string)
	return s
}

// CorrelateMain 是 correlate 子命令：把网关审计（JSONL）里每个下游请求的 jti，与 kube-apiserver 审计事件的
// auditID 对上，并核对附加信息里的通道、客户端、工具、扩展是否到达（RFC 0001 §3.3 候选 A）。
func CorrelateMain(fs *flag.FlagSet, args []string) error {
	gw := fs.String("gateway", "gateway-audit.jsonl", "网关审计")
	logs := fs.String("logs", "", "集群名=审计日志路径，逗号分隔")
	out := fs.String("out", "", "逐条结果（JSON）")
	_ = fs.Parse(args)
	idx := map[string]map[string][]Event{}
	for _, p := range strings.Split(*logs, ",") {
		name, path, ok := strings.Cut(p, "=")
		if !ok {
			continue
		}
		m, err := loadAll(path)
		if err != nil {
			return err
		}
		idx[name] = m
	}
	f, err := os.Open(*gw)
	if err != nil {
		return err
	}
	defer f.Close()
	type row struct {
		gwRecord
		Found         bool   `json:"found"`
		Stages        string `json:"stages"`
		UpMatches     bool   `json:"upstreamAuditIDMatches"`
		ExtraChannel  string `json:"extraChannel"`
		ExtraClient   string `json:"extraClient,omitempty"`
		ExtraTool     string `json:"extraTool,omitempty"`
		ExtraExt      string `json:"extraExtension,omitempty"`
		ImpUser       string `json:"impersonatedUser"`
		Requestor     string `json:"user"`
		Constraint    string `json:"impersonationConstraint,omitempty"`
		RequestURIEnd bool   `json:"requestURIMatches"`
	}
	var rows []row
	stats := map[string]int{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var g gwRecord
		if json.Unmarshal(sc.Bytes(), &g) != nil || g.JTI == "" {
			continue
		}
		m, ok := idx[g.Cluster]
		if !ok {
			continue
		}
		r := row{gwRecord: g}
		evs := m[g.JTI]
		r.Found = len(evs) > 0
		r.UpMatches = g.UpAudit == g.JTI
		var stages []string
		for _, e := range evs {
			stages = append(stages, e.Stage)
			if e.ImpersonatedUser != nil {
				ex := extraOf(e)
				r.ExtraChannel, r.ExtraClient, r.ExtraTool, r.ExtraExt = first(ex, "matrspace.com/channel"), first(ex, "matrspace.com/mcp-client"), first(ex, "matrspace.com/mcp-tool"), first(ex, "matrspace.com/extension")
				r.ImpUser, _ = e.ImpersonatedUser["username"].(string)
			}
			if e.User != nil {
				r.Requestor, _ = e.User["username"].(string)
			}
			if e.AuthnMetadata != nil {
				if ic, ok := e.AuthnMetadata["impersonationConstraint"].(string); ok {
					r.Constraint = ic
				}
			}
			// 网关的 URI 带 /clusters/<名> 前缀，审计里的 requestURI 不带。
			want := g.URI
			if g.Route == "member" {
				want = strings.TrimPrefix(g.URI, "/clusters/"+g.Cluster)
			}
			if e.RequestURI == want {
				r.RequestURIEnd = true
			}
		}
		sort.Strings(stages)
		r.Stages = strings.Join(stages, "+")
		key := g.Cluster + "/" + g.Channel
		stats[key+"/total"]++
		if r.Found {
			stats[key+"/found"]++
		}
		if r.RequestURIEnd {
			stats[key+"/uri-match"]++
		}
		if r.UpMatches {
			stats[key+"/response-audit-id-match"]++
		}
		if r.ExtraChannel == g.Channel {
			stats[key+"/extra-channel-ok"]++
		}
		if g.Channel == "mcp" && r.ExtraClient == g.MCPClient && r.ExtraTool == g.MCPTool {
			stats[key+"/extra-client-tool-ok"]++
		}
		if g.Ext != "" && r.ExtraExt == g.Ext {
			stats[key+"/extra-extension-ok"]++
		}
		rows = append(rows, r)
	}
	keys := make([]string, 0, len(stats))
	for k := range stats {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("%-48s %d\n", k, stats[k])
	}
	for _, r := range rows {
		if !r.Found {
			fmt.Printf("未找到：%s %s %s jti=%s status=%d\n", r.Cluster, r.Method, r.URI, r.JTI, r.Status)
		}
	}
	if *out != "" {
		b, _ := json.MarshalIndent(map[string]any{"stats": stats, "rows": rows}, "", " ")
		return os.WriteFile(*out, b, 0o644)
	}
	return nil
}
