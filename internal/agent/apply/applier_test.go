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
	"errors"
	"fmt"
	"slices"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestConflictManagers(t *testing.T) {
	conflict := func(msgs ...string) error {
		var causes []metav1.StatusCause
		for _, m := range msgs {
			causes = append(causes, metav1.StatusCause{Type: metav1.CauseTypeFieldManagerConflict, Message: m, Field: ".subjects"})
		}
		causes = append(causes, metav1.StatusCause{Type: metav1.CauseTypeFieldValueInvalid, Message: "unrelated"})
		e := apierrors.NewApplyConflict(causes, "Apply failed")
		return fmt.Errorf("wrapped: %w", e)
	}
	cases := []struct {
		err      error
		want     []string
		platform bool
	}{
		{conflict(`conflict with "kubectl-edit" using rbac.authorization.k8s.io/v1`), []string{"kubectl-edit"}, false},
		{conflict(`conflict with "matr-agent/tenant.ws.a"`, `conflict with "kubectl-edit" using v1`), []string{"matr-agent/tenant.ws.a", "kubectl-edit"}, true},
		{conflict(`conflict with "x"`, `conflict with "x" using v1`), []string{"x"}, false},
		{conflict(`something else`), []string{""}, true},
		{apierrors.NewConflict(schema.GroupResource{Resource: "rolebindings"}, "x", errors.New("rv")), nil, false},
		{errors.New("plain"), nil, false},
	}
	for i, c := range cases {
		got := conflictManagers(c.err)
		if !slices.Equal(got, c.want) {
			t.Errorf("case %d: managers = %q, want %q", i, got, c.want)
		}
		if p := slices.ContainsFunc(got, platformManager); p != c.platform {
			t.Errorf("case %d: platform = %v, want %v", i, p, c.platform)
		}
	}
}
