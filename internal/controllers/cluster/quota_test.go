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

package cluster

import (
	"testing"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
)

// 配额里 Enrollment 的上限就是 API 包里的 MaxEnrollmentsPerCluster：网关按它给续期留余量，两边各写一个数会
// 悄悄错开（检查点 1 的复核 S4/S7）。留给续期的余量必须小于上限，网关的门槛才有意义。
func TestEnrollmentQuotaMatchesAPI(t *testing.T) {
	q, ok := objectQuota()[EnrollmentQuotaResource]
	if !ok {
		t.Fatalf("objectQuota has no %s", EnrollmentQuotaResource)
	}
	if q.Value() != clusterv1alpha1.MaxEnrollmentsPerCluster {
		t.Fatalf("%s = %s, want %d", EnrollmentQuotaResource, q.String(), clusterv1alpha1.MaxEnrollmentsPerCluster)
	}
	reserved, limit := clusterv1alpha1.RenewalReservedEnrollments, clusterv1alpha1.MaxEnrollmentsPerCluster
	if reserved <= 0 || reserved >= limit {
		t.Fatalf("RenewalReservedEnrollments = %d, want within (0, %d)", reserved, limit)
	}
}
