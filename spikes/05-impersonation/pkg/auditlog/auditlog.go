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

// Package auditlog 在 kube-apiserver 的审计日志（JSON 行）里按 auditID 查事件，只输出验证要看的字段。
package auditlog

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
)

// Event 是审计事件里验证要看的字段。
type Event struct {
	AuditID          string            `json:"auditID"`
	Stage            string            `json:"stage"`
	Verb             string            `json:"verb"`
	RequestURI       string            `json:"requestURI"`
	User             map[string]any    `json:"user"`
	ImpersonatedUser map[string]any    `json:"impersonatedUser,omitempty"`
	ResponseStatus   map[string]any    `json:"responseStatus,omitempty"`
	Annotations      map[string]string `json:"annotations,omitempty"`
	AuthnMetadata    map[string]any    `json:"authenticationMetadata,omitempty"`
}

// Find 返回 auditID 等于（或以 prefix 开头的）全部事件。
func Find(path, id string, prefix bool) ([]Event, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if !strings.Contains(string(line), id) {
			continue
		}
		var e Event
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		if e.AuditID == id || (prefix && strings.HasPrefix(e.AuditID, id)) {
			out = append(out, e)
		}
	}
	return out, sc.Err()
}

// Main 是 audit 子命令。
func Main(fs *flag.FlagSet, args []string) error {
	file := fs.String("file", "audit.log", "审计日志")
	id := fs.String("id", "", "auditID")
	prefix := fs.Bool("prefix", false, "按前缀匹配")
	_ = fs.Parse(args)
	evs, err := Find(*file, *id, *prefix)
	if err != nil {
		return err
	}
	for _, e := range evs {
		b, _ := json.Marshal(e)
		fmt.Println(string(b))
	}
	if len(evs) == 0 {
		return fmt.Errorf("没有 auditID 为 %s 的事件", *id)
	}
	return nil
}
