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

package apply

import (
	"encoding/json"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// OwnsLabel 报告字段管理者 manager 以 server-side apply 拥有对象 m 的标签 key（据 metadata.managedFields）。
//
// 这是“这个标签的现值是不是本来源写的”的判据：server-side apply 只在取值相同时让几个管理者共同拥有一个字段；
// 别人用 update 改了值，字段归改的人；别人用 apply 强制改了值，字段也归他。所以本来源仍拥有它，现值就是本来源
// 写的值。tenantsync 用它判断内容里删掉的命名空间是不是还归本来源，不看清单里的内容（那在应用之前就先写成了
// 新一版，上一次没做完时不是集群里的样子）。
func OwnsLabel(m metav1.Object, manager, key string) bool {
	return ownedMetadataKeys(m.GetManagedFields(), manager, "labels")[key]
}

// ownedMetadataKeys 返回 manager 以 apply 拥有的 metadata.<field> 里的键（field 为 labels 或 annotations）。
// managedFields 是 apiserver 写的，读不懂的条目跳过：少认一个键只会让调用方按“不归本来源”处理。
func ownedMetadataKeys(entries []metav1.ManagedFieldsEntry, manager, field string) map[string]bool {
	out := map[string]bool{}
	for _, e := range entries {
		if e.Manager != manager || e.Operation != metav1.ManagedFieldsOperationApply || e.Subresource != "" || e.FieldsV1 == nil {
			continue
		}
		var root, meta, keys map[string]json.RawMessage
		if json.Unmarshal(e.FieldsV1.GetRawBytes(), &root) != nil || json.Unmarshal(root["f:metadata"], &meta) != nil ||
			json.Unmarshal(meta["f:"+field], &keys) != nil {
			continue
		}
		for k := range keys {
			if name, ok := strings.CutPrefix(k, "f:"); ok {
				out[name] = true
			}
		}
	}
	return out
}
